package trace

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.opentelemetry.io/otel/attribute"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

type memExporter struct {
	mu    sync.Mutex
	spans []sdktrace.ReadOnlySpan
}

func (m *memExporter) ExportSpans(_ context.Context, spans []sdktrace.ReadOnlySpan) error {
	m.mu.Lock()
	m.spans = append(m.spans, spans...)
	m.mu.Unlock()
	return nil
}

func (m *memExporter) Shutdown(context.Context) error { return nil }

func (m *memExporter) snapshot() []sdktrace.ReadOnlySpan {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]sdktrace.ReadOnlySpan, len(m.spans))
	copy(out, m.spans)
	return out
}

type blockingExporter struct {
	gate   chan struct{}
	calls  atomic.Int32
	fail   bool
	closed atomic.Bool
}

func (e *blockingExporter) ExportSpans(ctx context.Context, _ []sdktrace.ReadOnlySpan) error {
	e.calls.Add(1)
	select {
	case <-e.gate:
	case <-ctx.Done():
		return ctx.Err()
	}
	if e.fail {
		return errors.New("collector unavailable")
	}
	return nil
}

func (e *blockingExporter) Shutdown(context.Context) error {
	e.closed.Store(true)
	return nil
}

func TestInitNoopWhenEndpointEmpty(t *testing.T) {
	p, err := Init(context.Background(), Config{})
	if err != nil {
		t.Fatalf("Init(empty) error = %v", err)
	}
	if p.Enabled() {
		t.Fatal("expected provider to be disabled when endpoint is empty")
	}
	// W3C traceparent extraction still works even in Lite/no-op mode.
	tp := "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"
	ctx := ExtractTraceparent(context.Background(), tp)
	if got := TraceID(ctx); got != "4bf92f3577b34da6a3ce929d0e0e4736" {
		t.Fatalf("TraceID = %q, want 4bf92f3577b34da6a3ce929d0e0e4736", got)
	}
	if got := SpanID(ctx); got != "00f067aa0ba902b7" {
		t.Fatalf("SpanID = %q, want 00f067aa0ba902b7", got)
	}
	if !IsSampled(ctx) {
		t.Fatal("expected extracted sampled traceparent to report IsSampled=true")
	}
	if got := InjectTraceparent(ctx); got != tp {
		t.Fatalf("InjectTraceparent = %q, want %q", got, tp)
	}
	if err := p.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown error = %v", err)
	}
}

func TestDropOnFullNeverBlocksMainPath(t *testing.T) {
	exp := &blockingExporter{gate: make(chan struct{}), fail: true}
	p, err := Init(context.Background(), Config{
		Exporter:       exp,
		SampleRatio:    1.0,
		ServiceName:    "idekube-test",
		MaxQueueSize:   16,
		MaxExportBatch: 8,
		BatchTimeout:   10 * time.Millisecond,
		ExportTimeout:  50 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("Init error = %v", err)
	}
	if !p.Enabled() {
		t.Fatal("expected provider enabled")
	}

	// Emit 2,000 spans while the exporter is completely stalled: must not block.
	start := time.Now()
	tr := p.Tracer("test")
	for range 2000 {
		_, span := tr.Start(context.Background(), "hot-request")
		span.End()
	}
	if took := time.Since(start); took > 500*time.Millisecond {
		t.Fatalf("emitting 2000 spans with stalled exporter took %v (blocked main path)", took)
	}

	close(exp.gate)
	shutCtx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_ = p.Shutdown(shutCtx)
	if !exp.closed.Load() {
		t.Fatal("expected exporter Shutdown to be called")
	}
}

func TestTailAttributesAndHTTPPropagation(t *testing.T) {
	rec := &memExporter{}
	p, err := Init(context.Background(), Config{
		Exporter:       rec,
		SampleRatio:    1.0,
		ServiceName:    "idekube-apiserver",
		ServiceVersion: "v1.2.3",
		InstanceID:     "apiserver-0",
		BatchTimeout:   10 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("Init error = %v", err)
	}

	ctx, span := Start(context.Background(), "idekube.api", "POST /v1/workspaces")
	SetResourceAttrs(span, "workspace", "starting", "local")
	MarkSlow(span, 100*time.Millisecond, 250*time.Millisecond)
	MarkError(span, errors.New("quota exceeded"), "quota_exceeded")
	MarkTailPriority(span, "reconcile_failed")

	hdr := http.Header{}
	InjectHTTP(ctx, hdr)
	if hdr.Get("Traceparent") == "" {
		t.Fatal("expected Traceparent header to be injected")
	}
	extracted := ExtractHTTP(context.Background(), hdr)
	if TraceID(extracted) != TraceID(ctx) {
		t.Fatalf("extracted trace ID = %q, want %q", TraceID(extracted), TraceID(ctx))
	}

	span.End()
	if err := p.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown error = %v", err)
	}

	spans := rec.snapshot()
	if len(spans) != 1 {
		t.Fatalf("got %d spans, want 1", len(spans))
	}
	attrs := map[attribute.Key]attribute.Value{}
	for _, kv := range spans[0].Attributes() {
		attrs[kv.Key] = kv.Value
	}
	if !attrs["idekube.tail.keep"].AsBool() || !attrs["idekube.tail.error"].AsBool() || !attrs["idekube.tail.slow"].AsBool() {
		t.Fatalf("missing tail-sampling attributes: %+v", attrs)
	}
	if attrs["idekube.error.code"].AsString() != "quota_exceeded" {
		t.Fatalf("error code = %q, want quota_exceeded", attrs["idekube.error.code"].AsString())
	}
	if attrs["idekube.resource.kind"].AsString() != "workspace" || attrs["idekube.worker"].AsString() != "local" {
		t.Fatalf("unexpected resource attrs: %+v", attrs)
	}
}

func TestUnsupportedProtocolRejected(t *testing.T) {
	if _, err := Init(context.Background(), Config{Endpoint: "localhost:4317", Protocol: "thrift"}); err == nil {
		t.Fatal("expected error for unsupported OTLP protocol")
	}
}

func TestConcurrentExtractInject(t *testing.T) {
	p, err := Init(context.Background(), Config{})
	if err != nil {
		t.Fatalf("Init: %v", err)
	}
	defer func() { _ = p.Shutdown(context.Background()) }()

	const tp = "00-0123456789abcdef0123456789abcdef-0123456789abcdef-01"
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			for range 100 {
				ctx := ExtractTraceparent(context.Background(), tp)
				if got := InjectTraceparent(ctx); got != tp {
					t.Errorf("round-trip traceparent = %q, want %q", got, tp)
				}
			}
		})
	}
	wg.Wait()
}
