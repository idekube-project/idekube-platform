package bootstrap

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"go.opentelemetry.io/otel/trace"

	"github.com/idekube-project/idekube-platform/internal/config"
	"github.com/idekube-project/idekube-platform/internal/core/crypto"
	"github.com/idekube-project/idekube-platform/internal/core/observability"
	"github.com/idekube-project/idekube-platform/internal/core/observability/service"
	"github.com/idekube-project/idekube-platform/internal/core/plugin"
	sinkv1 "github.com/idekube-project/idekube-platform/internal/gen/idekube/plugin/audit/v1"
	"github.com/idekube-project/idekube-platform/internal/gen/idekube/plugin/audit/v1/auditv1plugin"
	cryptov1 "github.com/idekube-project/idekube-platform/internal/gen/idekube/plugin/crypto/v1"
	"github.com/idekube-project/idekube-platform/internal/gen/idekube/plugin/crypto/v1/cryptov1plugin"
	"github.com/idekube-project/idekube-platform/plugins/audit/stdout"
	"github.com/idekube-project/idekube-platform/plugins/crypto/file"
)

// The KeyProvider stays unready rather than failing the process while it cannot load keys; retries back off between
// these bounds.
const (
	keyLoadFirstBackoff = time.Second
	keyLoadMaxBackoff   = 30 * time.Second
)

var errExtensionPointUnknown = errors.New("plugin: extension point not hosted")

// PluginError is a plugin framework failure at startup or in config validate: an invalid plugins[] or
// observability.audit.sinks[] entry, or a required plugin that cannot start. The commands exit with code 3 for it.
type PluginError struct {
	// Host names the binary, and the process role when the failure happened at startup.
	Host string
	Err  error
}

func (e *PluginError) Error() string {
	return fmt.Sprintf("plugins of %s failed [%s]:\n  %s", e.Host, strings.Join(e.Reasons(), ", "), strings.ReplaceAll(e.Err.Error(), "\n", "\n  "))
}

func (e *PluginError) Unwrap() error {
	return e.Err
}

// Reasons lists the PLUGIN_* error reasons found in the failure.
func (e *PluginError) Reasons() []string {
	var reasons []string
	if errors.Is(e.Err, errExtensionPointUnknown) {
		reasons = append(reasons, plugin.ReasonExtensionPointUnknown)
	}
	for _, sentinel := range []error{plugin.ErrDuplicatePlugin, plugin.ErrPointSealed, plugin.ErrNotRegistered, plugin.ErrConfigInvalid,
		plugin.ErrCardinality, plugin.ErrPluginNotFound, plugin.ErrPluginUnavailable} {
		if reason := plugin.Reason(sentinel); errors.Is(e.Err, sentinel) && !slices.Contains(reasons, reason) {
			reasons = append(reasons, reason)
		}
	}
	return reasons
}

// points holds every extension point idekube-platform hosts with its builtins registered. config validate and the
// processes use this one registration list.
type points struct {
	keyProvider *plugin.Point[cryptov1.KeyProviderServer, cryptov1.KeyProviderClient]
	auditSink   *plugin.Point[sinkv1.AuditSinkServer, sinkv1.AuditSinkClient]
}

// newPoints registers the builtins; stdout is where the stdout audit sink writes. Validation needs no invokers.
func newPoints(invokers plugin.InvokerFactory, stdoutWriter io.Writer) (*points, error) {
	p := &points{
		keyProvider: plugin.NewPoint(cryptov1plugin.KeyProviderPointSpec(), cryptov1plugin.NewKeyProviderBinding(), invokers),
		auditSink:   plugin.NewPoint(auditv1plugin.AuditSinkPointSpec(), auditv1plugin.NewAuditSinkBinding(), invokers),
	}
	err := p.keyProvider.Register(plugin.Builtin[cryptov1.KeyProviderServer]{Name: file.Name, ConfigSchema: file.ConfigSchema(), New: file.New})
	if err != nil {
		return nil, err
	}
	err = p.auditSink.Register(plugin.Builtin[sinkv1.AuditSinkServer]{Name: stdout.Name, ConfigSchema: stdout.ConfigSchema(), New: stdout.New(stdoutWriter)})
	if err != nil {
		return nil, err
	}
	return p, nil
}

// ValidatePlugins checks every plugins[] and observability.audit.sinks[] entry against the builtin it names, as
// startup does, without constructing any plugin.
func ValidatePlugins(c *config.PlatformConfig) error {
	return validatePlugins(c, true, ServiceName)
}

func validatePlugins(c *config.PlatformConfig, auditSinks bool, host string) error {
	all, err := newPoints(nil, io.Discard)
	if err != nil {
		return err
	}
	keyProviders, problems, err := keyProviderEntries(c.Plugins)
	if err != nil {
		return err
	}
	problems = append(problems, all.keyProvider.Validate(keyProviders))
	if auditSinks {
		sinks, err := AuditSinkConfigs(c.Observability.Audit.Sinks)
		if err != nil {
			return err
		}
		problems = append(problems, all.auditSink.Validate(sinks))
	}
	if err := errors.Join(problems...); err != nil {
		return &PluginError{Host: host, Err: err}
	}
	return nil
}

// keyProviderEntries returns the plugins[] entries of the KeyProvider, and a problem for every other entry: the
// KeyProvider is the only extension point configured through plugins[] in this release.
func keyProviderEntries(entries []config.PluginConfig) ([]plugin.PluginConfig, []error, error) {
	converted, err := PluginConfigs(entries)
	if err != nil {
		return nil, nil, err
	}
	name := cryptov1plugin.KeyProviderPointSpec().Name
	var keyProviders []plugin.PluginConfig
	var problems []error
	for _, entry := range converted {
		if entry.ExtensionPoint != name {
			problems = append(problems, fmt.Errorf("%w: plugins[%d].extensionPoint: %q is not an extension point configured through plugins; use %s (audit sinks go under observability.audit.sinks)",
				errExtensionPointUnknown, entry.Index, entry.ExtensionPoint, name))
			continue
		}
		keyProviders = append(keyProviders, entry)
	}
	return keyProviders, problems, nil
}

// PluginConfigs converts the plugins list for the plugin framework; Index is the entry's position in plugins[].
func PluginConfigs(entries []config.PluginConfig) ([]plugin.PluginConfig, error) {
	converted := make([]plugin.PluginConfig, len(entries))
	for i, entry := range entries {
		settings, err := json.Marshal(entry.Config)
		if err != nil {
			return nil, fmt.Errorf("bootstrap: encode plugins[%d].config: %w", i, err)
		}
		converted[i] = plugin.PluginConfig{
			Index:          i,
			Name:           entry.Name,
			Type:           entry.Type,
			ExtensionPoint: entry.ExtensionPoint,
			Mode:           plugin.PluginMode(entry.Mode),
			Enabled:        entry.Enabled,
			Required:       entry.Required,
			Timeout:        entry.Timeout,
			External: plugin.ExternalPluginConfig{
				Command:  entry.External.Command,
				Endpoint: entry.External.Endpoint,
				TLS: plugin.PluginTLSConfig{
					CAFile:   entry.External.TLS.CAFile,
					CertFile: entry.External.TLS.CertFile,
					KeyFile:  entry.External.TLS.KeyFile,
				},
				StartupTimeout: entry.External.StartupTimeout,
			},
			Config: settings,
		}
	}
	return converted, nil
}

// AuditSinkConfigs converts observability.audit.sinks[] to builtin audit.sink.v1 entries. An enabled sink is required:
// a sink that cannot start would silently miss audit events, so it fails the process instead.
func AuditSinkConfigs(sinks []config.AuditSinkConfig) ([]plugin.PluginConfig, error) {
	converted := make([]plugin.PluginConfig, len(sinks))
	for i, sink := range sinks {
		path := "observability.audit.sinks[" + strconv.Itoa(i) + "]"
		settings, err := json.Marshal(sink.Config)
		if err != nil {
			return nil, fmt.Errorf("bootstrap: encode %s.config: %w", path, err)
		}
		converted[i] = plugin.PluginConfig{
			Index:          i,
			Path:           path,
			Name:           sink.Name,
			Type:           sink.Type,
			ExtensionPoint: auditv1plugin.AuditSinkPointSpec().Name,
			Mode:           plugin.PluginModeBuiltin,
			Enabled:        sink.Enabled,
			Required:       sink.Enabled,
			Config:         settings,
		}
	}
	return converted, nil
}

// buildPlugins builds the KeyProvider, the Envelope, and, when hosted, the audit sinks, and starts loading the keys.
func (p *Process) buildPlugins(ctx context.Context, lifetime context.Context, options Options, host string) error {
	invokers, err := plugin.NewInvokerFactory(p.Registry, p.Tracing.TracerProvider(), p.Logger, plugin.DefaultInvokerOptions())
	if err != nil {
		return err
	}
	all, err := newPoints(invokers, options.Stdout)
	if err != nil {
		return err
	}
	if p.Envelope, err = buildEnvelope(ctx, all, p.Config, p.Registry, host); err != nil {
		return err
	}
	if options.AuditSinks {
		if p.AuditSinks, err = buildAuditSinks(ctx, all, p.Config.Observability.Audit.Sinks); err != nil {
			return &PluginError{Host: host, Err: err}
		}
	}
	if err := p.Health.RegisterReadinessCheck("crypto-keys", func(context.Context) error { return p.Envelope.Ready() }); err != nil {
		return err
	}
	if err := p.Health.RegisterInformationalCheck("crypto-key-provider", p.Envelope.CheckProvider); err != nil {
		return err
	}
	p.background.Go(func() { p.loadKeys(lifetime) })
	return nil
}

// NewEnvelope builds the KeyProvider from plugins[] and the Envelope on it without loading the keys, for an operator
// subcommand that checks the KeyProvider outside a process. A plugin failure is a *PluginError.
func NewEnvelope(ctx context.Context, c *config.PlatformConfig, host string, registerer prometheus.Registerer, tracerProvider trace.TracerProvider,
	logger *slog.Logger) (*crypto.Envelope, error) {
	invokers, err := plugin.NewInvokerFactory(registerer, tracerProvider, logger, plugin.DefaultInvokerOptions())
	if err != nil {
		return nil, err
	}
	all, err := newPoints(invokers, io.Discard)
	if err != nil {
		return nil, err
	}
	return buildEnvelope(ctx, all, c, registerer, host)
}

func buildEnvelope(ctx context.Context, all *points, c *config.PlatformConfig, registerer prometheus.Registerer, host string) (*crypto.Envelope, error) {
	keyProviders, problems, err := keyProviderEntries(c.Plugins)
	if err != nil {
		return nil, err
	}
	if err := errors.Join(problems...); err != nil {
		return nil, &PluginError{Host: host, Err: err}
	}
	if err := all.keyProvider.Build(ctx, keyProviders); err != nil {
		return nil, &PluginError{Host: host, Err: err}
	}
	keyProvider, err := all.keyProvider.One()
	if err != nil {
		return nil, &PluginError{Host: host, Err: err}
	}
	return crypto.New(keyProvider, crypto.Config{DEKCacheTTL: c.Crypto.DEKCacheTTL}, registerer)
}

func buildAuditSinks(ctx context.Context, all *points, configured []config.AuditSinkConfig) ([]service.AuditSink, error) {
	entries, err := AuditSinkConfigs(configured)
	if err != nil {
		return nil, err
	}
	if err := all.auditSink.Build(ctx, entries); err != nil {
		return nil, err
	}
	clients := all.auditSink.All()
	sinks := make([]service.AuditSink, 0, len(clients))
	for _, name := range slices.Sorted(maps.Keys(clients)) {
		sinks = append(sinks, service.AuditSink{Name: name, Client: clients[name]})
	}
	return sinks, nil
}

// loadKeys retries until the startup key check succeeds: until then the process is not ready, and once it is, a
// KeyProvider outage no longer affects readiness.
func (p *Process) loadKeys(ctx context.Context) {
	backoff := keyLoadFirstBackoff
	for {
		err := p.Envelope.LoadKeys(ctx)
		if err == nil {
			p.Logger.InfoContext(ctx, "loaded the encryption keys from the KeyProvider")
			return
		}
		if ctx.Err() != nil {
			return
		}
		p.Logger.ErrorContext(ctx, "loading the encryption keys from the KeyProvider failed; the process stays unready and retries",
			"backoff", backoff, observability.FieldError, err)
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		backoff = min(2*backoff, keyLoadMaxBackoff)
	}
}
