// Package trace configures OpenTelemetry distributed tracing with non-blocking
// OTLP export, W3C TraceContext propagation, and tail-sampling-friendly span
// attributes.
//
// When no OTLP endpoint is configured (Lite mode), tracing installs the W3C
// propagator with a no-op tracer provider so traceparent headers still round-trip
// at zero export overhead.
package trace

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	oteltrace "go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"

	"github.com/idekube-project/idekube-platform/backend/core/metrics"
)

const (
	defaultMaxQueueSize   = 2048
	defaultMaxExportBatch = 512
	defaultBatchTimeout   = 5 * time.Second
	defaultExportTimeout  = 5 * time.Second
	defaultShutdownWait   = 5 * time.Second
)

// Config controls OpenTelemetry initialization.
type Config struct {
	// OTLP collector endpoint (e.g. "otel-collector:4317" or "http://otel:4318").
	// Empty disables export (Lite mode) unless Exporter is explicitly supplied.
	Endpoint string
	// "grpc" (default) or "http".
	Protocol string
	Insecure bool
	// Head-sampling ratio in [0, 1].
	SampleRatio    float64
	ServiceName    string
	ServiceVersion string
	InstanceID     string

	// Bounded batcher parameters; drops spans when full and never blocks callers.
	MaxQueueSize   int
	MaxExportBatch int
	BatchTimeout   time.Duration
	ExportTimeout  time.Duration

	// Optional custom exporter for tests.
	Exporter sdktrace.SpanExporter
}

// Provider manages the lifecycle of the configured TracerProvider.
type Provider struct {
	tp      *sdktrace.TracerProvider
	enabled bool
}

// Enabled reports whether span export is active.
func (p *Provider) Enabled() bool {
	return p != nil && p.enabled
}

// Tracer returns an instrumentation tracer from p (or the global no-op tracer).
func (p *Provider) Tracer(name string) oteltrace.Tracer {
	if p == nil || p.tp == nil {
		return noop.NewTracerProvider().Tracer(name)
	}
	return p.tp.Tracer(name)
}

// Shutdown flushes pending spans within ctx (or a bounded default deadline)
// and releases exporter resources.
func (p *Provider) Shutdown(ctx context.Context) error {
	if p == nil || p.tp == nil {
		return nil
	}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, defaultShutdownWait)
		defer cancel()
	}
	return p.tp.Shutdown(ctx)
}

type countingExporter struct {
	inner sdktrace.SpanExporter
}

func (e countingExporter) ExportSpans(ctx context.Context, spans []sdktrace.ReadOnlySpan) error {
	err := e.inner.ExportSpans(ctx, spans)
	if err != nil {
		metrics.TraceExportErrors.Inc()
	}
	return err
}

func (e countingExporter) Shutdown(ctx context.Context) error {
	return e.inner.Shutdown(ctx)
}

// Init configures the global OpenTelemetry propagator and TracerProvider.
// When Endpoint is empty and Exporter is nil, it configures a no-op provider
// with W3C TraceContext + Baggage propagation active.
func Init(ctx context.Context, cfg Config) (*Provider, error) {
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(
		propagation.TraceContext{},
		propagation.Baggage{},
	))

	endpoint := strings.TrimSpace(cfg.Endpoint)
	if endpoint == "" && cfg.Exporter == nil {
		otel.SetTracerProvider(noop.NewTracerProvider())
		return &Provider{enabled: false}, nil
	}

	exp := cfg.Exporter
	if exp == nil {
		var err error
		exp, err = buildExporter(ctx, endpoint, cfg.Protocol, cfg.Insecure)
		if err != nil {
			return nil, err
		}
	}

	serviceName := strings.TrimSpace(cfg.ServiceName)
	if serviceName == "" {
		serviceName = "idekube-apiserver"
	}
	attrs := []attribute.KeyValue{
		attribute.String("service.name", serviceName),
	}
	if v := strings.TrimSpace(cfg.ServiceVersion); v != "" {
		attrs = append(attrs, attribute.String("service.version", v))
	}
	if id := strings.TrimSpace(cfg.InstanceID); id != "" {
		attrs = append(attrs, attribute.String("service.instance.id", id))
	}
	res := resource.NewSchemaless(attrs...)

	ratio := cfg.SampleRatio
	if ratio < 0 {
		ratio = 0
	} else if ratio > 1 {
		ratio = 1
	}

	maxQueue := cfg.MaxQueueSize
	if maxQueue <= 0 {
		maxQueue = defaultMaxQueueSize
	}
	maxBatch := cfg.MaxExportBatch
	if maxBatch <= 0 {
		maxBatch = defaultMaxExportBatch
	}
	if maxBatch > maxQueue {
		maxBatch = maxQueue
	}
	batchTimeout := cfg.BatchTimeout
	if batchTimeout <= 0 {
		batchTimeout = defaultBatchTimeout
	}
	exportTimeout := cfg.ExportTimeout
	if exportTimeout <= 0 {
		exportTimeout = defaultExportTimeout
	}

	// Never enable WithBlocking(): when the collector is down or saturated,
	// BatchSpanProcessor drops excess spans instead of stalling main business paths.
	bsp := sdktrace.NewBatchSpanProcessor(
		countingExporter{inner: exp},
		sdktrace.WithMaxQueueSize(maxQueue),
		sdktrace.WithMaxExportBatchSize(maxBatch),
		sdktrace.WithBatchTimeout(batchTimeout),
		sdktrace.WithExportTimeout(exportTimeout),
	)

	tp := sdktrace.NewTracerProvider(
		sdktrace.WithResource(res),
		sdktrace.WithSampler(sdktrace.ParentBased(sdktrace.TraceIDRatioBased(ratio))),
		sdktrace.WithSpanProcessor(bsp),
	)
	otel.SetTracerProvider(tp)
	return &Provider{tp: tp, enabled: true}, nil
}

func buildExporter(ctx context.Context, endpoint, protocol string, insecure bool) (sdktrace.SpanExporter, error) {
	switch strings.ToLower(strings.TrimSpace(protocol)) {
	case "", "grpc":
		var opts []otlptracegrpc.Option
		if strings.Contains(endpoint, "://") {
			opts = append(opts, otlptracegrpc.WithEndpointURL(endpoint))
		} else {
			opts = append(opts, otlptracegrpc.WithEndpoint(endpoint))
		}
		if insecure {
			opts = append(opts, otlptracegrpc.WithInsecure())
		}
		return otlptracegrpc.New(ctx, opts...)
	case "http":
		var opts []otlptracehttp.Option
		if strings.Contains(endpoint, "://") {
			opts = append(opts, otlptracehttp.WithEndpointURL(endpoint))
		} else {
			opts = append(opts, otlptracehttp.WithEndpoint(endpoint))
		}
		if insecure {
			opts = append(opts, otlptracehttp.WithInsecure())
		}
		return otlptracehttp.New(ctx, opts...)
	default:
		return nil, fmt.Errorf("unsupported OTLP protocol %q (want grpc or http)", protocol)
	}
}

// Tracer returns the named tracer from the global TracerProvider.
func Tracer(name string) oteltrace.Tracer {
	return otel.Tracer(name)
}

// Start creates a span on the global TracerProvider.
func Start(ctx context.Context, instrumentation, spanName string, opts ...oteltrace.SpanStartOption) (context.Context, oteltrace.Span) {
	return otel.Tracer(instrumentation).Start(ctx, spanName, opts...)
}

// TraceID returns the 32-hex trace ID from ctx, or "" if none is active.
func TraceID(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	sc := oteltrace.SpanContextFromContext(ctx)
	if !sc.IsValid() {
		return ""
	}
	return sc.TraceID().String()
}

// SpanID returns the 16-hex span ID from ctx, or "" if none is active.
func SpanID(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	sc := oteltrace.SpanContextFromContext(ctx)
	if !sc.IsValid() {
		return ""
	}
	return sc.SpanID().String()
}

// IsSampled reports whether ctx holds a valid, sampled span context.
func IsSampled(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	sc := oteltrace.SpanContextFromContext(ctx)
	return sc.IsValid() && sc.IsSampled()
}

// InjectTraceparent serializes the active span context in ctx into a W3C
// traceparent header string (e.g. for worker link Frames or job metadata).
func InjectTraceparent(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	carrier := propagation.MapCarrier{}
	otel.GetTextMapPropagator().Inject(ctx, carrier)
	return carrier.Get("traceparent")
}

// ExtractTraceparent extracts a W3C traceparent string into ctx. Empty or
// invalid values leave ctx unchanged.
func ExtractTraceparent(ctx context.Context, traceparent string) context.Context {
	if ctx == nil || strings.TrimSpace(traceparent) == "" {
		return ctx
	}
	carrier := propagation.MapCarrier{"traceparent": strings.TrimSpace(traceparent)}
	return otel.GetTextMapPropagator().Extract(ctx, carrier)
}

// InjectHTTP injects W3C trace context headers into h.
func InjectHTTP(ctx context.Context, h http.Header) {
	if ctx == nil || h == nil {
		return
	}
	otel.GetTextMapPropagator().Inject(ctx, propagation.HeaderCarrier(h))
}

// ExtractHTTP extracts W3C trace context headers from h into ctx.
func ExtractHTTP(ctx context.Context, h http.Header) context.Context {
	if ctx == nil || h == nil {
		return ctx
	}
	return otel.GetTextMapPropagator().Extract(ctx, propagation.HeaderCarrier(h))
}

// MarkError records a sanitized error and tail-sampling hint on span.
// Never pass raw tokens, credentials, or secrets in code.
func MarkError(span oteltrace.Span, err error, code string) {
	if span == nil || err == nil {
		return
	}
	span.RecordError(err)
	msg := code
	if msg == "" {
		msg = "error"
	}
	span.SetStatus(codes.Error, msg)
	attrs := []attribute.KeyValue{
		attribute.Bool("idekube.tail.keep", true),
		attribute.Bool("idekube.tail.error", true),
	}
	if code != "" {
		attrs = append(attrs, attribute.String("idekube.error.code", code))
	}
	span.SetAttributes(attrs...)
}

// MarkSlow tags span for tail-sampling retention when took >= threshold.
func MarkSlow(span oteltrace.Span, threshold, took time.Duration) {
	if span == nil || threshold <= 0 || took < threshold {
		return
	}
	span.SetAttributes(
		attribute.Bool("idekube.tail.keep", true),
		attribute.Bool("idekube.tail.slow", true),
		attribute.Int64("idekube.duration_ms", took.Milliseconds()),
	)
}

// MarkTailPriority flags span for tail-sampling retention with a bounded reason
// (e.g. "xds_nack", "dead_job", "reconcile_failed", "drift").
func MarkTailPriority(span oteltrace.Span, reason string) {
	if span == nil || reason == "" {
		return
	}
	span.SetAttributes(
		attribute.Bool("idekube.tail.keep", true),
		attribute.String("idekube.tail.reason", reason),
	)
}

// SetResourceAttrs attaches safe, non-PII domain resource attributes to span.
func SetResourceAttrs(span oteltrace.Span, kind, phase, worker string) {
	if span == nil {
		return
	}
	var attrs []attribute.KeyValue
	if kind != "" {
		attrs = append(attrs, attribute.String("idekube.resource.kind", kind))
	}
	if phase != "" {
		attrs = append(attrs, attribute.String("idekube.resource.phase", phase))
	}
	if worker != "" {
		attrs = append(attrs, attribute.String("idekube.worker", worker))
	}
	if len(attrs) > 0 {
		span.SetAttributes(attrs...)
	}
}
