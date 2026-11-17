// Package bootstrap builds what every idekube-platform process shares, once per process: logging, metrics, health,
// tracing, the ops listener, the database and its migrations, the local audit log, the Auditor and its transaction
// runners, and the KeyProvider with the Envelope. The server and controller roles are assembled on top of a Process.
package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"sync"
	"sync/atomic"
	"syscall"

	"github.com/prometheus/client_golang/prometheus"
	"go.opentelemetry.io/otel"

	"github.com/idekube-project/idekube-platform/internal/apiserver"
	"github.com/idekube-project/idekube-platform/internal/config"
	"github.com/idekube-project/idekube-platform/internal/core/crypto"
	"github.com/idekube-project/idekube-platform/internal/core/db"
	"github.com/idekube-project/idekube-platform/internal/core/observability"
	"github.com/idekube-project/idekube-platform/internal/core/observability/service"
	"github.com/idekube-project/idekube-platform/internal/version"
)

const (
	ServiceName         = "idekube-platform"
	ComponentServer     = "server"
	ComponentController = "controller"
	ComponentAllInOne   = "all-in-one"
)

const (
	stateStarting int32 = iota
	stateRunning
	stateStopping
)

type Options struct {
	Config *config.PlatformConfig
	// Source is reloaded on SIGHUP to apply a changed observability.logging.level.
	Source *config.Source
	// Component is the process role: ComponentServer, ComponentController, or ComponentAllInOne.
	Component string
	// Instance names the process in logs and audit events; the commands pass the hostname (the pod name in Kubernetes).
	Instance string
	// AuditSinks makes the process host the audit.sink.v1 extension point, as the controller role does.
	AuditSinks bool
	// Stdout receives what the stdout audit sink writes; Stderr receives the logs.
	Stdout, Stderr io.Writer
}

func (o Options) validate() error {
	switch {
	case o.Config == nil || o.Source == nil:
		return errors.New("bootstrap: options need the configuration and its source")
	case o.Component != ComponentServer && o.Component != ComponentController && o.Component != ComponentAllInOne:
		return fmt.Errorf("bootstrap: unknown component %q", o.Component)
	case o.Instance == "":
		return errors.New("bootstrap: options need an instance name")
	case o.Stdout == nil || o.Stderr == nil:
		return errors.New("bootstrap: options need stdout and stderr")
	}
	return nil
}

// Process holds the shared collaborators of one process. New sets every exported field; they are read-only afterwards.
type Process struct {
	Config     *config.PlatformConfig
	Component  string
	Instance   string
	Logger     *slog.Logger
	Registry   *prometheus.Registry
	Health     *observability.Health
	Tracing    *observability.Tracing
	DB         *db.DB
	LocalAudit *observability.LocalAuditLog
	Auditor    *observability.OutboxAuditor
	// TxRunner opens the transactions of code that runs outside any transaction: the API server's RPC transactions and
	// the controller's jobs. It mirrors committed audit events to the local audit log and refuses to open a transaction
	// while the context carries an open one; db.NewBatchRunner takes TxRunner.Independent(), whose items commit alone.
	TxRunner *observability.AuditTxRunner
	// JoiningTxRunner is what modules and repositories get: inside a write RPC it joins that RPC's transaction, and
	// elsewhere it opens one through TxRunner.
	JoiningTxRunner db.TxRunner
	ScopeAudit      *observability.ScopeAuditHook
	Envelope        *crypto.Envelope
	// AuditSinks are the enabled audit.sink.v1 plugins, set when Options.AuditSinks is.
	AuditSinks []service.AuditSink
	// Evidence receives evidence that the database moved back in time from readers of outbox positions.
	Evidence db.EvidenceReporter

	source      *config.Source
	level       *slog.LevelVar
	state       atomic.Int32
	opsListener net.Listener
	ops         *apiserver.HTTPServer
	opsResult   chan error
	stop        context.CancelFunc
	background  sync.WaitGroup
	closers     []func(ctx context.Context) error
	closeOnce   sync.Once
	closeErr    error
}

// New builds the process. A plugin failure is a *PluginError. On failure everything acquired so far is released.
func New(ctx context.Context, options Options) (_ *Process, err error) {
	if err := options.validate(); err != nil {
		return nil, err
	}
	c := options.Config
	level, err := SlogLevel(c.Observability.Logging.Level)
	if err != nil {
		return nil, err
	}
	levelVar := new(slog.LevelVar)
	levelVar.Set(level)
	logger := observability.NewLogger(options.Stderr, levelVar, options.Component)
	slog.SetDefault(logger)
	host := ServiceName + " " + options.Component
	if err := validatePlugins(c, options.AuditSinks, host); err != nil {
		return nil, err
	}

	lifetime, stop := context.WithCancel(context.WithoutCancel(ctx))
	p := &Process{
		Config:    c,
		Component: options.Component,
		Instance:  options.Instance,
		Logger:    logger,
		Registry:  observability.NewMetricsRegistry(),
		Evidence:  EvidenceLogger(logger),
		source:    options.Source,
		level:     levelVar,
		stop:      stop,
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, p.Close(context.WithoutCancel(ctx)))
		}
	}()
	p.watchReload(lifetime)
	if err := p.observe(ctx); err != nil {
		return nil, err
	}
	if err := p.buildPlugins(ctx, lifetime, options, host); err != nil {
		return nil, err
	}
	if err := p.serveOps(ctx, lifetime); err != nil {
		return nil, err
	}
	if err := p.openAudit(); err != nil {
		return nil, err
	}
	if err := p.openDatabase(ctx); err != nil {
		return nil, err
	}
	return p, nil
}

func (p *Process) observe(ctx context.Context) error {
	c := p.Config.Observability
	var err error
	if p.Health, err = observability.NewHealth(c.Health.CheckTimeout); err != nil {
		return err
	}
	if err := p.Health.RegisterReadinessCheck("startup", p.checkRunning); err != nil {
		return err
	}
	p.Tracing, err = observability.NewTracing(ctx, observability.TracingConfig{
		Enabled:      c.Tracing.Enabled,
		OTLPEndpoint: c.Tracing.OTLPEndpoint,
		SampleRatio:  c.Tracing.SampleRatio,
		ServiceName:  ServiceName,
		Component:    p.Component,
	})
	if err != nil {
		return err
	}
	p.onClose(func(ctx context.Context) error {
		ctx, cancel := context.WithTimeout(ctx, p.Config.Server.ShutdownTimeout)
		defer cancel()
		return p.Tracing.Shutdown(ctx)
	})
	logger := p.Logger
	otel.SetErrorHandler(otel.ErrorHandlerFunc(func(err error) {
		logger.Warn("OpenTelemetry reported an error", observability.FieldError, err)
	}))
	return nil
}

// serveOps starts /metrics, /healthz, and /readyz before the slow startup steps, so probes are answered during
// migrations; the startup readiness check fails until Run starts the roles.
func (p *Process) serveOps(ctx context.Context, lifetime context.Context) error {
	listen := p.Config.Observability.Metrics.Listen
	var err error
	if p.ops, err = apiserver.NewHTTPServer(HTTPConfig(listen, p.Config.Server), observability.NewOpsHandler(p.Registry, p.Health), p.Logger); err != nil {
		return err
	}
	if p.opsListener, err = new(net.ListenConfig).Listen(ctx, "tcp", listen); err != nil {
		return fmt.Errorf("bootstrap: listen for /metrics, /healthz, and /readyz on %s: %w", listen, err)
	}
	p.opsResult = make(chan error, 1)
	p.background.Go(func() {
		p.opsResult <- p.ops.Serve(lifetime, p.opsListener)
	})
	return nil
}

func (p *Process) openAudit() error {
	var err error
	auditConfig := LocalAuditLogConfig(p.Config.Observability.Audit.LocalFile, p.Component, p.Instance)
	if p.LocalAudit, err = observability.NewLocalAuditLog(auditConfig, p.Registry, p.Logger); err != nil {
		return err
	}
	p.onClose(func(ctx context.Context) error {
		ctx, cancel := context.WithTimeout(ctx, p.Config.Observability.Audit.LocalFile.AppendTimeout)
		defer cancel()
		return p.LocalAudit.Close(ctx)
	})
	return p.Health.RegisterReadinessCheck("audit-local-file", p.LocalAudit.CheckReady)
}

// HTTPConfig applies the server timeouts to a listener: the API listener and the ops listener share them.
func HTTPConfig(listen string, c config.ServerConfig) apiserver.HTTPConfig {
	return apiserver.HTTPConfig{
		Listen:            listen,
		ReadHeaderTimeout: c.ReadHeaderTimeout,
		IdleTimeout:       c.IdleTimeout,
		ShutdownTimeout:   c.ShutdownTimeout,
	}
}

// OpsAddr is the address of the /metrics, /healthz, and /readyz listener.
func (p *Process) OpsAddr() net.Addr {
	return p.opsListener.Addr()
}

func (p *Process) onClose(closer func(ctx context.Context) error) {
	p.closers = append(p.closers, closer)
}

func (p *Process) checkRunning(context.Context) error {
	switch p.state.Load() {
	case stateRunning:
		return nil
	case stateStopping:
		return errors.New("shutting down")
	}
	return errors.New("starting")
}

// Role is one part of a process, such as the API server or the controller. Run returns when ctx ends, after its
// graceful shutdown.
type Role interface {
	Run(ctx context.Context) error
}

// Run runs the roles until ctx ends or one of them fails, then waits for all of them and closes the process. Readiness
// fails from the moment the roles are asked to stop.
func (p *Process) Run(ctx context.Context, roles ...Role) error {
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	errs := make([]error, len(roles))
	var wg sync.WaitGroup
	for i, role := range roles {
		wg.Go(func() {
			defer cancel()
			err := role.Run(runCtx)
			if err == nil && runCtx.Err() == nil {
				err = fmt.Errorf("bootstrap: %T stopped before shutdown", role)
			}
			errs[i] = err
		})
	}
	p.state.Store(stateRunning)
	info := version.Get()
	p.Logger.InfoContext(ctx, "started", "instance", p.Instance, "version", info.GitVersion, "commit", info.GitCommit,
		"ops_listen", p.OpsAddr().String())
	var opsErr error
	select {
	case <-runCtx.Done():
	case opsErr = <-p.opsResult:
		if opsErr == nil {
			opsErr = errors.New("bootstrap: the /metrics, /healthz, and /readyz listener stopped before shutdown")
		}
		cancel()
	}
	p.state.Store(stateStopping)
	p.Logger.InfoContext(ctx, "stopping", "reason", context.Cause(runCtx))
	wg.Wait()
	err := errors.Join(opsErr, errors.Join(errs...), p.Close(context.WithoutCancel(ctx)))
	if err == nil {
		p.Logger.InfoContext(ctx, "stopped")
	}
	return err
}

// Close stops the background work and releases what New acquired, newest first. It is idempotent.
func (p *Process) Close(ctx context.Context) error {
	p.closeOnce.Do(func() {
		p.state.Store(stateStopping)
		p.stop()
		p.background.Wait()
		var errs []error
		for i := len(p.closers) - 1; i >= 0; i-- {
			errs = append(errs, p.closers[i](ctx))
		}
		p.closeErr = errors.Join(errs...)
	})
	return p.closeErr
}

// watchReload registers for SIGHUP at once, so a SIGHUP during the slow startup steps does not terminate the process.
func (p *Process) watchReload(lifetime context.Context) {
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGHUP)
	p.background.Go(func() {
		defer signal.Stop(signals)
		for {
			select {
			case <-lifetime.Done():
				return
			case <-signals:
				p.ReloadLogLevel(lifetime)
			}
		}
	})
}

// ReloadLogLevel loads the configuration again from the same file, environment, and flags, and applies only
// observability.logging.level. An invalid configuration is logged and the current level stays.
func (p *Process) ReloadLogLevel(ctx context.Context) {
	current := p.level.Level()
	reloaded, err := config.Load(p.source)
	var next slog.Level
	if err == nil {
		next, err = SlogLevel(reloaded.Observability.Logging.Level)
	}
	if err != nil {
		p.Logger.ErrorContext(ctx, "configuration reload failed; keeping the current log level", "level", current.String(), observability.FieldError, err)
		return
	}
	if next == current {
		p.Logger.InfoContext(ctx, "configuration reloaded; log level unchanged", "level", current.String())
		return
	}
	p.Logger.InfoContext(ctx, "configuration reloaded; changing the log level", "from", current.String(), "to", next.String())
	p.level.Set(next)
}

// SlogLevel maps observability.logging.level to its slog level.
func SlogLevel(level config.LogLevel) (slog.Level, error) {
	switch level {
	case config.LogLevelDebug:
		return slog.LevelDebug, nil
	case config.LogLevelInfo:
		return slog.LevelInfo, nil
	case config.LogLevelWarn:
		return slog.LevelWarn, nil
	case config.LogLevelError:
		return slog.LevelError, nil
	}
	return 0, fmt.Errorf("bootstrap: unknown log level %q", level)
}

// loggingEvidenceReporter stands in until the database recovery state exists: it logs evidence that the database moved
// back in time, and the read that found it still fails.
type loggingEvidenceReporter struct {
	logger *slog.Logger
}

// EvidenceLogger is the EvidenceReporter of a process or an operator subcommand until the recovery state exists.
func EvidenceLogger(logger *slog.Logger) db.EvidenceReporter {
	return loggingEvidenceReporter{logger: logger}
}

func (r loggingEvidenceReporter) ReportEvidence(ctx context.Context, ev db.Evidence) error {
	r.logger.ErrorContext(ctx, "the database shows evidence of moving back in time", "kind", ev.Kind, "source", ev.Source,
		"detail", ev.Detail, "observed_generation", ev.ObservedGeneration)
	return nil
}
