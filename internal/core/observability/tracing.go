package observability

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"

	"github.com/idekube-project/idekube-platform/internal/version"
)

const (
	resourceComponentKey = attribute.Key("idekube.component")
	resourceGitCommitKey = attribute.Key("idekube.git_commit")
)

// TracingConfig configures span export. OTLPEndpoint is host:port (TLS) or an http:// (plaintext) or https:// URL.
type TracingConfig struct {
	Enabled      bool
	OTLPEndpoint string
	SampleRatio  float64
	ServiceName  string
	Component    string
}

func (c TracingConfig) validate() error {
	var problems []error
	if c.ServiceName == "" {
		problems = append(problems, errors.New("service name must not be empty"))
	}
	if c.Component == "" {
		problems = append(problems, errors.New("component must not be empty"))
	}
	if c.SampleRatio < 0 || c.SampleRatio > 1 {
		problems = append(problems, fmt.Errorf("sample ratio %v is outside [0, 1]", c.SampleRatio))
	}
	if c.Enabled && c.OTLPEndpoint == "" {
		problems = append(problems, errors.New("otlp endpoint must be set when tracing is enabled"))
	}
	if err := errors.Join(problems...); err != nil {
		return fmt.Errorf("observability: tracing config: %w", err)
	}
	return nil
}

// Tracing owns the process tracer provider; when disabled it is a no-op provider that never touches the network.
type Tracing struct {
	provider   trace.TracerProvider
	propagator propagation.TextMapPropagator
	shutdown   func(context.Context) error
}

func NewTracing(ctx context.Context, config TracingConfig) (*Tracing, error) {
	if err := config.validate(); err != nil {
		return nil, err
	}
	tracing := &Tracing{
		provider:   noop.NewTracerProvider(),
		propagator: propagation.TraceContext{},
		shutdown:   func(context.Context) error { return nil },
	}
	if !config.Enabled {
		return tracing, nil
	}
	endpoint, err := otlpEndpointOption(config.OTLPEndpoint)
	if err != nil {
		return nil, err
	}
	exporter, err := otlptracegrpc.New(ctx, endpoint)
	if err != nil {
		return nil, fmt.Errorf("observability: create otlp trace exporter: %w", err)
	}
	info := version.Get()
	provider := sdktrace.NewTracerProvider(
		sdktrace.WithBatcher(exporter),
		sdktrace.WithSampler(sdktrace.ParentBased(sdktrace.TraceIDRatioBased(config.SampleRatio))),
		sdktrace.WithResource(resource.NewWithAttributes(semconv.SchemaURL,
			semconv.ServiceName(config.ServiceName),
			semconv.ServiceVersion(info.GitVersion),
			resourceComponentKey.String(config.Component),
			resourceGitCommitKey.String(info.GitCommit),
		)),
	)
	tracing.provider = provider
	tracing.shutdown = provider.Shutdown
	return tracing, nil
}

func otlpEndpointOption(endpoint string) (otlptracegrpc.Option, error) {
	if !strings.Contains(endpoint, "://") {
		if _, _, err := net.SplitHostPort(endpoint); err != nil {
			return nil, fmt.Errorf("observability: otlp endpoint %q is not host:port: %w", endpoint, err)
		}
		return otlptracegrpc.WithEndpoint(endpoint), nil
	}
	parsed, err := url.Parse(endpoint)
	if err != nil {
		return nil, fmt.Errorf("observability: otlp endpoint %q: %w", endpoint, err)
	}
	if (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return nil, fmt.Errorf("observability: otlp endpoint %q must be host:port or an http(s)://host:port URL", endpoint)
	}
	return otlptracegrpc.WithEndpointURL(endpoint), nil
}

func (t *Tracing) Tracer(name string) trace.Tracer {
	return t.provider.Tracer(name)
}

// TracerProvider is for libraries that create their own tracers, such as the plugin call wrapper.
func (t *Tracing) TracerProvider() trace.TracerProvider {
	return t.provider
}

// Propagator carries the W3C traceparent header.
func (t *Tracing) Propagator() propagation.TextMapPropagator {
	return t.propagator
}

// Shutdown flushes pending spans until ctx expires; spans still unexported then are dropped.
func (t *Tracing) Shutdown(ctx context.Context) error {
	if err := t.shutdown(ctx); err != nil {
		return fmt.Errorf("observability: shut down tracing: %w", err)
	}
	return nil
}
