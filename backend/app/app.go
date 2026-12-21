// Package app assembles modules into the API server and runs it.
package app

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/audit"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/bus"
	"github.com/idekube-project/idekube-platform/backend/core/config"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/events"
	"github.com/idekube-project/idekube-platform/backend/core/guard"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	"github.com/idekube-project/idekube-platform/backend/core/logging"
	"github.com/idekube-project/idekube-platform/backend/core/metrics"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/notice"
	"github.com/idekube-project/idekube-platform/backend/core/objectstore"
	"github.com/idekube-project/idekube-platform/backend/core/ops"
	"github.com/idekube-project/idekube-platform/backend/core/ownership"
	"github.com/idekube-project/idekube-platform/backend/core/plugin"
	"github.com/idekube-project/idekube-platform/backend/core/reconcile"
	"github.com/idekube-project/idekube-platform/backend/core/safe"
	"github.com/idekube-project/idekube-platform/backend/core/security"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
	"github.com/idekube-project/idekube-platform/backend/migrations"
)

const (
	settingsRefresh = 30 * time.Second
	objectsRefresh  = 30 * time.Second
	objectsTimeout  = 5 * time.Second
	// How long a replica that stops still serves while load balancers
	// notice that it is not ready.
	settle       = 10 * time.Second
	drainTimeout = 25 * time.Second
	// How long the modules may take to end what they hold.
	stopTimeout = 5 * time.Second
	metaTopic   = "meta"
	// Topic published by modules/worker when worker capabilities change.
	workersTopic = "workers"
)

type App struct {
	Config               config.Config
	Deps                 *module.Deps
	ReadPool             *pgxpool.Pool
	Modules              []*module.Module
	API                  *api.API
	Reconcilers          []*reconcile.Reconciler
	Jobs                 *jobs.Runner
	metrics              *metrics.Metrics
	ops                  *ops.Server
	moduleChecks         []ops.DependencyCheck
	objectsLeaderManaged atomic.Bool
	log                  *slog.Logger
	metaCache            *metaCache
	settingsChanged      atomic.Bool
}

// Connect opens the database pool and the Valkey client.
func Connect(ctx context.Context, cfg config.Config) (*pgxpool.Pool, *bus.Bus, error) {
	if err := cfg.ValidateSecretKey(); err != nil {
		return nil, nil, err
	}
	pool, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return nil, nil, err
	}
	b, err := bus.Open(cfg.ValkeyURL, "idekube")
	if err != nil {
		pool.Close()
		return nil, nil, fmt.Errorf("valkey: %w", err)
	}
	return pool, b, nil
}

// Assemble builds the modules and wires what they contribute. It does no
// I/O, so it also serves to describe the API without any backing service.
func Assemble(cfg config.Config, pool *pgxpool.Pool, b *bus.Bus, build func(*module.Deps) []*module.Module) (*App, error) {
	app := &App{Config: cfg, ReadPool: pool, metrics: metrics.New(), log: logging.For("app")}
	app.metrics.Registerer().MustRegister(guard.Metrics...)
	if err := db.RegisterPoolMetrics(app.metrics.Registerer(), "primary", pool); err != nil {
		return nil, fmt.Errorf("register primary db pool metrics: %w", err)
	}
	if b != nil {
		if err := bus.RegisterMetrics(app.metrics.Registerer()); err != nil {
			return nil, fmt.Errorf("register bus metrics: %w", err)
		}
	}
	store := settings.NewStore(pool, cfg.SettingsFile)
	signer := security.NewSigner(cfg.SecretKey, cfg.PreviousSecretKeys...)
	store.SetSigner(signer)
	store.OnReload(func(context.Context, []string) {
		app.invalidateMeta()
	})
	var publishSettings func(context.Context)
	if b != nil {
		publishSettings = b.PublishAfter(settings.Topic)
	}
	store.Publish = func(ctx context.Context) {
		app.settingsChanged.Store(true)
		app.invalidateMeta()
		if publishSettings != nil {
			publishSettings(ctx)
		}
	}
	errs := apierr.NewErrors()
	app.Jobs = jobs.New(pool, store, errs, cfg.Replica)
	if b != nil {
		app.Jobs.Publish = b.PublishAfter(jobs.Topic)
	}
	protect, err := guard.New(b, store)
	if err != nil {
		return nil, err
	}
	plugins := plugin.New(store)
	app.Deps = &module.Deps{
		Config: cfg, Pool: pool, Errors: errs, Bus: b, Settings: store, Signer: signer,
		Passwords: security.NewPasswords(security.DefaultArgon2),
		Ownership: &ownership.Registry{}, Jobs: app.Jobs, Guard: protect, Metrics: app.metrics.Registerer(),
		Plugins: plugins, Events: events.New(app.Jobs), Objects: objectstore.New(store),
		Notices: &notice.Registry{},
	}
	app.Deps.Audit = audit.New(app.Deps.Events)
	app.Modules = build(app.Deps)
	for _, section := range []settings.Entry{jobs.Section, guard.Section, api.Logging, plugins.Section, objectstore.Section} {
		if err := store.Register(section); err != nil {
			return nil, err
		}
	}
	store.OnUpdate(plugins.Section.Name(), plugins.Changed)
	app.Jobs.Register(jobs.Kind{Name: "jobs.prune", Every: time.Hour, Priority: jobs.PriorityLow, Run: app.Jobs.Prune})
	app.Jobs.Register(jobs.Kind{Name: "events.prune", Every: time.Hour, Priority: jobs.PriorityLow, Run: func(ctx context.Context, job *jobs.Job) error {
		var total int64
		for {
			var deleted int64
			err := db.In(ctx, pool, func(tx *db.Tx) error {
				var err error
				deleted, err = app.Deps.Events.PruneBatch(ctx, tx)
				return err
			})
			total += deleted
			job.Result = map[string]int64{"deleted": total}
			if err != nil || deleted < events.PruneBatchSize {
				return err
			}
		}
	}})
	// The plugin each job kind belongs to; built-in kinds belong to none.
	owners := map[string]string{}
	var granted []string
	var summaryFn func(context.Context) (any, error)
	for _, m := range app.Modules {
		if m.Plugin != nil {
			if err := ownsItsNames(m); err != nil {
				return nil, err
			}
			var owned plugin.Owned
			for _, section := range m.Settings {
				owned.Settings = append(owned.Settings, section.Name())
			}
			for _, permission := range m.Permissions {
				owned.Permissions = append(owned.Permissions, permission.Name)
			}
			plugins.Declare(m.Name, *m.Plugin, owned)
			for _, kind := range m.Jobs {
				owners[kind.Name] = m.Name
			}
		} else {
			plugins.Builtin(m.Name)
		}
		for _, section := range m.Settings {
			if err := store.Register(section); err != nil {
				return nil, err
			}
		}
		authz.Declare(m.Permissions...)
		authz.DeclareScopes(m.DomainScopes...)
		if err := errs.Declare(m.Constraints); err != nil {
			return nil, fmt.Errorf("module %s: %w", m.Name, err)
		}
		for role, permissions := range m.Grants {
			if !authz.IsBuiltin(role) {
				return nil, fmt.Errorf("module %s grants to %q, which is not a built-in role", m.Name, role)
			}
			authz.Grant(role, permissions...)
			granted = append(granted, permissions...)
		}
		app.Deps.Ownership.Add(m.Usage, m.Billable, m.Release, m.Suspend)
		app.Deps.Ownership.AddSettlement(m.Settle)
		if len(m.HealthChecks) > 0 {
			app.moduleChecks = append(app.moduleChecks, m.HealthChecks...)
		}
		if m.TelemetrySummary != nil {
			summaryFn = m.TelemetrySummary
		}
		for _, r := range m.Reconcilers {
			r.Bind(pool, errs)
			app.Reconcilers = append(app.Reconcilers, r)
		}
		for _, kind := range m.Jobs {
			app.Jobs.Register(kind)
		}
		if err := app.Deps.Events.Declare(m.Name, m.Actions, m.Events); err != nil {
			return nil, err
		}
		if err := app.Deps.Notices.Add(m.Name, m.Notices...); err != nil {
			return nil, err
		}
		for _, h := range app.Deps.Notices.Handlers(pool, m.Notices) {
			kind := app.Deps.Events.Subscribe(m.Name+".notice", h)
			app.Jobs.Register(kind)
			if m.Plugin != nil {
				owners[kind.Name] = m.Name
			}
		}
		for _, h := range m.Handlers {
			kind := app.Deps.Events.Subscribe(m.Name, h)
			app.Jobs.Register(kind)
			if m.Plugin != nil {
				owners[kind.Name] = m.Name
			}
		}
	}
	app.Jobs.Active = func(kind string) bool {
		owner, ok := owners[kind]
		return !ok || plugins.On(owner)
	}
	app.API = api.New(pool, store, errs, config.Version)
	app.API.SetBus(b)
	app.API.SetContextObserver(app.metrics.ObserveContext)
	app.API.AfterCommit(func(context.Context) {
		if app.settingsChanged.Swap(false) {
			app.invalidateMeta()
		}
	})
	for _, m := range app.Modules {
		if m.Routes == nil {
			continue
		}
		routes := app.API
		if m.Plugin != nil {
			routes = routes.Gated(plugins.Gate(m.Name))
			if m.Public != nil {
				routes = routes.OnMutate(func(ctx context.Context) {
					app.invalidateMeta()
					if b != nil {
						b.PublishAfter(metaTopic)(ctx)
					}
				})
			}
		}
		m.Routes(routes)
	}
	if b != nil {
		b.Subscribe(settings.Topic, func(ctx context.Context) error {
			var err error
			if pool != nil {
				err = store.Reload(ctx)
			}
			app.invalidateMeta()
			return err
		})
		b.Subscribe(workersTopic, func(context.Context) error {
			app.invalidateMeta()
			return nil
		})
		b.Subscribe(metaTopic, func(context.Context) error {
			app.invalidateMeta()
			return nil
		})
		for _, r := range app.Reconcilers {
			b.Subscribe(reconcile.Topic, r.Wake)
		}
		b.Subscribe(jobs.Topic, app.Jobs.Wake)
		b.Subscribe(jobs.CheckTopic, app.Jobs.Check)
	}
	if err := app.Deps.Events.Check(); err != nil {
		return nil, err
	}
	app.API.Enum("AuditAction", "What an audit record says was done.", app.Deps.Events.Actions())
	var permissions []string
	for _, p := range authz.Catalog() {
		permissions = append(permissions, p.Name)
	}
	app.API.Enum("PermissionName", "A permission some module declares.", permissions)
	tokenScopes := slices.Concat(authz.AllDomainScopes(), permissions)
	slices.Sort(tokenScopes)
	tokenScopes = slices.Compact(tokenScopes)
	app.API.Enum("TokenScope", "A capability an API token may restrict itself to.", tokenScopes)
	app.probes()
	app.ops = ops.New(ops.Options{
		Addr:         cfg.OpsAddr(),
		Metrics:      metrics.OpenMetricsHandler(app.metrics.Gatherer()),
		Readiness:    app.readinessCheck,
		Dependencies: app.dependencyChecks(),
		Summary:      summaryFn,
		PprofEnabled: cfg.PprofEnabled,
	})
	app.meta()
	for _, permission := range append(granted, app.API.Required()...) {
		if !authz.Known(permission) {
			return nil, fmt.Errorf("permission %q is granted or required but no module declares it", permission)
		}
	}
	for _, scope := range app.API.Scoped() {
		if scope != authz.AnyScope && !authz.IsDomainScope(scope) && !authz.Known(scope) {
			return nil, fmt.Errorf("scope %q is required by a route but no module declares it", scope)
		}
	}
	return app, nil
}

// ownsItsNames checks that what a plugin adds is named after it, so that
// plugins cannot collide and an administrator tells whose a name is: its job
// kinds <plugin>.*, its settings sections <plugin> or <plugin>_*, its
// permissions and domain scopes <plugin>:*.
func ownsItsNames(m *module.Module) error {
	for _, kind := range m.Jobs {
		if !strings.HasPrefix(kind.Name, m.Name+".") {
			return fmt.Errorf("plugin %s has job kind %q, not named %s.*", m.Name, kind.Name, m.Name)
		}
	}
	for _, section := range m.Settings {
		if name := section.Name(); name != m.Name && !strings.HasPrefix(name, m.Name+"_") {
			return fmt.Errorf("plugin %s has settings section %q, not named %s or %s_*", m.Name, name, m.Name, m.Name)
		}
	}
	for _, permission := range m.Permissions {
		if !strings.HasPrefix(permission.Name, m.Name+":") {
			return fmt.Errorf("plugin %s has permission %q, not named %s:*", m.Name, permission.Name, m.Name)
		}
	}
	for _, scope := range m.DomainScopes {
		if !strings.HasPrefix(scope.Name, m.Name+":") {
			return fmt.Errorf("plugin %s has domain scope %q, not named %s:*", m.Name, scope.Name, m.Name)
		}
	}
	for _, event := range slices.Concat(m.Actions, m.Events) {
		if !strings.HasPrefix(event, m.Name+".") {
			return fmt.Errorf("plugin %s publishes event %q, not named %s.*", m.Name, event, m.Name)
		}
	}
	return nil
}

var (
	// Bounds for lightweight probe and static document handlers registered on Mux.
	rawHandlerReadTimeout  = 10 * time.Second
	rawHandlerWriteTimeout = 30 * time.Second
)

func boundRawHandler(w http.ResponseWriter) func() {
	rc := http.NewResponseController(w)
	now := time.Now()
	_ = rc.SetReadDeadline(now.Add(rawHandlerReadTimeout))
	_ = rc.SetWriteDeadline(now.Add(rawHandlerWriteTimeout))
	return func() {
		// Flush buffered bytes under the write deadline, then clear both
		// deadlines so keep-alive connections are not poisoned for later requests.
		_ = rc.Flush()
		_ = rc.SetReadDeadline(time.Time{})
		_ = rc.SetWriteDeadline(time.Time{})
	}
}

func (app *App) probes() {
	ok := func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
	}
	app.API.Mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		defer boundRawHandler(w)()
		ok(w)
	})
	// Whether this replica can serve. Valkey is left out: every replica
	// shares it, so failing on it would take them all out of service at once,
	// where only the requests that need it fail.
	app.API.Mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		defer boundRawHandler(w)()
		err := errors.New("shutting down")
		if app.ops != nil && app.ops.Ready() {
			ctx, cancel := context.WithTimeout(r.Context(), time.Second)
			defer cancel()
			err = app.Deps.Pool.Ping(ctx)
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusServiceUnavailable)
			return
		}
		ok(w)
	})
}

// Metrics returns the process metrics registry and collectors.
func (app *App) Metrics() *metrics.Metrics { return app.metrics }

// Ops returns the isolated internal operations HTTP server.
func (app *App) Ops() *ops.Server { return app.ops }

// OpsHandler returns the HTTP handler of the isolated ops plane (/metrics,
// /healthz/*, /internal/v1/telemetry/summary, and opt-in /debug/pprof/*).
func (app *App) OpsHandler() http.Handler { return app.ops.Handler() }

// SetObjectsLeaderManaged indicates that an external cluster-metrics leader loop
// drives RefreshObjects/ClearObjects, disabling App.Serve's fallback loop.
func (app *App) SetObjectsLeaderManaged(managed bool) { app.objectsLeaderManaged.Store(managed) }

// RefreshObjects updates cached idekube_objects counts asynchronously so
// /metrics scrapes never execute database queries.
func (app *App) RefreshObjects(ctx context.Context) {
	if app.Deps.Pool == nil {
		return
	}
	start := time.Now()
	rctx, cancel := context.WithTimeout(ctx, objectsTimeout)
	defer cancel()
	counts, err := app.count(rctx)
	took := time.Since(start)
	if err != nil {
		app.metrics.RecordCollector("objects", true, took)
		if ctx.Err() == nil {
			app.log.Warn("counting objects failed, serving stale metrics", "error", err)
		}
		return
	}
	app.metrics.SetObjects(counts, false)
	app.metrics.RecordCollector("objects", false, took)
}

// ClearObjects clears cached idekube_objects when this replica steps down from
// cluster-metrics leadership so followers do not duplicate cluster gauges.
func (app *App) ClearObjects() {
	app.metrics.ClearObjects()
}

func (app *App) refreshObjectsLoop(ctx context.Context) {
	run := func() {
		_ = safe.Do("app.objects", func() error {
			app.RefreshObjects(ctx)
			return nil
		})
	}
	run()
	ticker := time.NewTicker(objectsRefresh)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			run()
		}
	}
}

func (app *App) readinessCheck(ctx context.Context) error {
	if app.Deps.Pool == nil {
		return nil
	}
	return app.Deps.Pool.Ping(ctx)
}

func (app *App) dependencyChecks() []ops.DependencyCheck {
	var checks []ops.DependencyCheck
	if app.Deps.Pool != nil {
		checks = append(checks, ops.DependencyCheck{
			Name:  "postgres_primary",
			Check: func(ctx context.Context) error { return app.Deps.Pool.Ping(ctx) },
		})
	}
	if app.ReadPool != nil && app.ReadPool != app.Deps.Pool {
		readPool := app.ReadPool
		checks = append(checks, ops.DependencyCheck{
			Name:  "postgres_read",
			Check: func(ctx context.Context) error { return readPool.Ping(ctx) },
		})
	}
	if app.Deps.Bus != nil {
		checks = append(checks, ops.DependencyCheck{
			Name:  "valkey",
			Check: func(ctx context.Context) error { return app.Deps.Bus.Ping(ctx) },
		})
	}
	if app.Deps.Objects != nil {
		checks = append(checks, ops.DependencyCheck{
			Name: "object_store",
			Check: func(ctx context.Context) error {
				if objectstore.Section.Of(app.Deps.Settings).Endpoint == "" {
					return nil
				}
				return app.Deps.Objects.Check(ctx)
			},
		})
	}
	checks = append(checks, app.moduleChecks...)
	return checks
}

func (app *App) count(ctx context.Context) ([]metrics.Count, error) {
	var counts []metrics.Count
	for _, r := range app.Reconcilers {
		phases, err := r.Count(ctx)
		if err != nil {
			return nil, err
		}
		for phase, n := range phases {
			counts = append(counts, metrics.Count{Kind: r.Kind, Phase: phase, N: n})
		}
	}
	statuses, err := app.Jobs.Count(ctx)
	for status, n := range statuses {
		counts = append(counts, metrics.Count{Kind: "job", Phase: status, N: n})
	}
	return counts, err
}

func (app *App) httpServer() *http.Server {
	return &http.Server{
		Addr:              net.JoinHostPort(app.Config.Host, strconv.Itoa(app.Config.Port)),
		Handler:           app.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		// Bodies have their own deadline per operation (Huma, api.HandleFunc,
		// raw handlers) so long-lived worker WebSockets and streams stay open;
		// idle keep-alives do not linger.
		IdleTimeout:    2 * time.Minute,
		MaxHeaderBytes: 64 << 10,
	}
}

// Handler serves the API and legacy business-port probes (/healthz, /readyz).
func (app *App) Handler() http.Handler {
	return app.API.Handler(app.metrics.Observe, app.Deps.Guard)
}

// listenAPI binds the TLS and HTTP endpoints before readiness. The HTTP
// endpoint keeps serving existing reverse proxies and older bundled agents
// during the first rolling upgrade.
func listenAPI(ctx context.Context, cfg config.Config, addr string) ([]net.Listener, error) {
	var lc net.ListenConfig
	plain, err := lc.Listen(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	listeners := []net.Listener{plain}
	if cfg.TLSCertFile != "" || cfg.TLSKeyFile != "" {
		cert, err := tls.LoadX509KeyPair(cfg.TLSCertFile, cfg.TLSKeyFile)
		if err != nil {
			_ = plain.Close()
			return nil, fmt.Errorf("load API server TLS certificate: %w", err)
		}
		secure, err := lc.Listen(ctx, "tcp", net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.TLSPort)))
		if err != nil {
			_ = plain.Close()
			return nil, fmt.Errorf("listen for API server TLS: %w", err)
		}
		listeners = append(listeners, tls.NewListener(secure, &tls.Config{
			MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{cert},
		}))
	}
	return listeners, nil
}

// Serve runs the API, internal ops plane, and background work until ctx ends.
// It then reports not ready and goes on serving while load balancers notice;
// drains requests while work loops hand back what they run; has modules end
// what they hold, e.g. agents' links and leader leases; stops listening to the
// bus; and last shuts down the ops server.
func (app *App) Serve(ctx context.Context) error {
	if err := app.Config.ValidateSecretKey(); err != nil {
		return err
	}
	if app.ops != nil && app.Config.OpsAddr() != "" {
		if err := app.ops.Start(ctx); err != nil {
			return fmt.Errorf("start ops server: %w", err)
		}
		defer func() {
			shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := app.ops.Shutdown(shutCtx); err != nil {
				app.log.Warn("ops server shutdown failed", "error", err)
			}
		}()
	}
	store, b := app.Deps.Settings, app.Deps.Bus
	logging.Follow(func() string { return api.Logging.Of(store).Level })
	if err := store.Reload(ctx); err != nil {
		return err
	}
	if app.ops != nil {
		app.ops.MarkStarted()
	}

	background, stopListening := context.WithCancel(context.WithoutCancel(ctx))
	var listening sync.WaitGroup
	if b != nil {
		listening.Go(func() { b.Listen(background) })
	}
	listening.Go(func() { app.refresh(background) })
	working, stopWorking := context.WithCancel(background)
	var work sync.WaitGroup
	work.Go(func() { app.Jobs.Run(working) })
	for _, r := range app.Reconcilers {
		work.Go(func() { r.Run(working) })
	}
	for _, m := range app.Modules {
		if m.Start != nil {
			m.Start(working)
		}
	}
	if !app.objectsLeaderManaged.Load() {
		work.Go(func() { app.refreshObjectsLoop(working) })
	}

	server := app.httpServer()
	listeners, err := listenAPI(ctx, app.Config, server.Addr)
	if err == nil {
		failed := make(chan error, len(listeners))
		for _, ln := range listeners {
			go func() { failed <- server.Serve(ln) }()
		}
		if app.ops != nil {
			app.ops.SetReady(true)
		}
		app.log.Info("ready", "version", config.Version, "modules", len(app.Modules), "address", listeners[0].Addr().String(), "tls", len(listeners) > 1)

		select {
		case err = <-failed:
			_ = server.Close()
			if app.ops != nil {
				app.ops.SetReady(false)
			}
		case <-ctx.Done():
			if app.ops != nil {
				app.ops.SetReady(false)
			}
			time.Sleep(settle)
			stopWorking()
			drain, cancel := context.WithTimeout(context.WithoutCancel(ctx), drainTimeout)
			err = server.Shutdown(drain)
			cancel()
		}
	} else if app.ops != nil {
		app.ops.SetReady(false)
	}
	stopWorking()
	work.Wait()
	ending, cancel := context.WithTimeout(context.WithoutCancel(ctx), stopTimeout)
	defer cancel()
	for _, m := range slices.Backward(app.Modules) {
		if m.Stop != nil {
			m.Stop(ending)
		}
	}
	stopListening()
	listening.Wait()
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// refresh reloads the settings periodically, in case a change notice was lost.
func (app *App) refresh(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(settingsRefresh):
			if err := app.Deps.Settings.Reload(ctx); err != nil {
				if ctx.Err() == nil {
					app.log.Error("reloading settings failed", "error", err)
				}
			}
		}
	}
}

// WithReadPool configures a separate read-replica pool for read-only API
// requests, /v1/meta, and /metrics counts. Passing nil falls back to the primary pool.
func (app *App) WithReadPool(pool *pgxpool.Pool) *App {
	if pool == nil {
		pool = app.Deps.Pool
	}
	app.ReadPool = pool
	app.API.SetReadPool(pool)
	app.Jobs.SetReadPool(pool)
	for _, r := range app.Reconcilers {
		r.SetReadPool(pool)
	}
	if pool != nil && pool != app.Deps.Pool {
		if err := db.RegisterPoolMetrics(app.metrics.Registerer(), "read", pool); err != nil {
			app.log.Warn("register read db pool metrics failed", "error", err)
		}
	}
	if app.ops != nil {
		app.ops.SetDependencies(app.dependencyChecks()...)
	}
	return app
}

func (app *App) readPool() *pgxpool.Pool {
	if app.ReadPool != nil {
		return app.ReadPool
	}
	return app.Deps.Pool
}

// Migrations are the modules' own migrations, in module order.
func (app *App) Migrations() []migrations.Set {
	var sets []migrations.Set
	for _, m := range app.Modules {
		if m.Migrations != nil {
			sets = append(sets, migrations.Set{Name: m.Name, FS: m.Migrations, Plugin: m.Plugin != nil})
		}
	}
	return sets
}

// Setup runs the modules' setup steps, in module order.
func (app *App) Setup(ctx context.Context) error {
	for _, m := range app.Modules {
		if m.Setup == nil {
			continue
		}
		if err := m.Setup(ctx); err != nil {
			return fmt.Errorf("setting up %s: %w", m.Name, err)
		}
	}
	return nil
}

// ResealResult records how many sealed rows one module re-encrypted.
type ResealResult struct {
	Module string
	Count  int
}

// Reseal runs settings resealing and every module's Reseal hook inside its own
// database transaction, re-encrypting rows sealed with previous secret keys (or
// legacy plaintext settings secrets) under the current key.
func (app *App) Reseal(ctx context.Context) ([]ResealResult, error) {
	if err := app.Config.ValidateSecretKey(); err != nil {
		return nil, err
	}
	var results []ResealResult
	if app.Deps.Pool != nil && app.Deps.Settings != nil {
		var n int
		err := db.In(ctx, app.Deps.Pool, func(tx *db.Tx) error {
			var err error
			n, err = app.Deps.Settings.Reseal(ctx, tx)
			return err
		})
		if err != nil {
			return results, fmt.Errorf("resealing settings: %w", err)
		}
		results = append(results, ResealResult{Module: "settings", Count: n})
	}
	for _, m := range app.Modules {
		if m.Reseal == nil {
			continue
		}
		var n int
		err := db.In(ctx, app.Deps.Pool, func(tx *db.Tx) error {
			var err error
			n, err = m.Reseal(ctx, tx)
			return err
		})
		if err != nil {
			return results, fmt.Errorf("resealing %s: %w", m.Name, err)
		}
		results = append(results, ResealResult{Module: m.Name, Count: n})
	}
	return results, nil
}

func (app *App) Close() {
	if app.Deps.Bus != nil {
		app.Deps.Bus.Close()
	}
	if app.ReadPool != nil && app.ReadPool != app.Deps.Pool {
		app.ReadPool.Close()
	}
	if app.Deps.Pool != nil {
		app.Deps.Pool.Close()
	}
}
