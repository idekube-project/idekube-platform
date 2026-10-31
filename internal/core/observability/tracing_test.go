package observability

import (
	"context"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	collectortrace "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/grpc"
)

type fakeCollector struct {
	collectortrace.UnimplementedTraceServiceServer
	mu       sync.Mutex
	requests []*collectortrace.ExportTraceServiceRequest
}

func (c *fakeCollector) Export(_ context.Context, request *collectortrace.ExportTraceServiceRequest) (*collectortrace.ExportTraceServiceResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.requests = append(c.requests, request)
	return &collectortrace.ExportTraceServiceResponse{}, nil
}

func startCollector(t *testing.T) (*fakeCollector, string) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	collector := &fakeCollector{}
	server := grpc.NewServer()
	collectortrace.RegisterTraceServiceServer(server, collector)
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	return collector, listener.Addr().String()
}

func TestTracingExportsSpansOverOTLPWhenEnabled(t *testing.T) {
	collector, addr := startCollector(t)
	ctx := context.Background()
	tracing, err := NewTracing(ctx, TracingConfig{Enabled: true, OTLPEndpoint: "http://" + addr, SampleRatio: 1, ServiceName: "idekube-platform", Component: "server"})
	if err != nil {
		t.Fatal(err)
	}
	spanCtx, span := tracing.Tracer("test").Start(ctx, "operation")
	if !span.SpanContext().IsSampled() {
		t.Fatal("span is not sampled at ratio 1")
	}
	carrier := propagation.HeaderCarrier(http.Header{})
	tracing.Propagator().Inject(spanCtx, carrier)
	if got := carrier.Get("traceparent"); got == "" || got[3:35] != span.SpanContext().TraceID().String() {
		t.Errorf("traceparent = %q, trace %s", got, span.SpanContext().TraceID())
	}
	span.End()

	shutdownCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := tracing.Shutdown(shutdownCtx); err != nil {
		t.Fatal(err)
	}
	collector.mu.Lock()
	defer collector.mu.Unlock()
	if len(collector.requests) == 0 {
		t.Fatal("collector received no spans")
	}
	resource := collector.requests[0].GetResourceSpans()[0]
	attrs := map[string]string{}
	for _, kv := range resource.GetResource().GetAttributes() {
		attrs[kv.GetKey()] = kv.GetValue().GetStringValue()
	}
	if attrs["service.name"] != "idekube-platform" || attrs["idekube.component"] != "server" || attrs["service.version"] == "" {
		t.Errorf("resource attributes = %v", attrs)
	}
	if name := resource.GetScopeSpans()[0].GetSpans()[0].GetName(); name != "operation" {
		t.Errorf("span name = %q", name)
	}
}

// NFR-PORT-002: disabled tracing records nothing and never dials the configured endpoint.
func TestTracingDisabledIsNoopWithoutNetwork(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var accepted atomic.Int32
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			accepted.Add(1)
			_ = conn.Close()
		}
	}()

	tracing, err := NewTracing(context.Background(), TracingConfig{OTLPEndpoint: listener.Addr().String(), SampleRatio: 1, ServiceName: "idekube-platform", Component: "server"})
	if err != nil {
		t.Fatal(err)
	}
	for _, tracer := range []trace.Tracer{tracing.Tracer("test"), tracing.TracerProvider().Tracer("test")} {
		_, span := tracer.Start(context.Background(), "operation")
		if span.IsRecording() || span.SpanContext().IsValid() {
			t.Error("disabled tracing produced a recording span")
		}
		span.End()
	}
	if err := tracing.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	if accepted.Load() != 0 {
		t.Errorf("disabled tracing opened %d connections", accepted.Load())
	}
}

func TestTracingConfigValidation(t *testing.T) {
	valid := TracingConfig{Enabled: true, OTLPEndpoint: "otel-collector:4317", SampleRatio: 0.1, ServiceName: "idekube-platform", Component: "server"}
	tracing, err := NewTracing(context.Background(), valid)
	if err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
	if err := tracing.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	tests := map[string]func(*TracingConfig){
		"missing service name":  func(c *TracingConfig) { c.ServiceName = "" },
		"missing component":     func(c *TracingConfig) { c.Component = "" },
		"ratio above one":       func(c *TracingConfig) { c.SampleRatio = 1.5 },
		"negative ratio":        func(c *TracingConfig) { c.SampleRatio = -0.1 },
		"enabled without host":  func(c *TracingConfig) { c.OTLPEndpoint = "" },
		"endpoint without port": func(c *TracingConfig) { c.OTLPEndpoint = "otel-collector" },
		"unsupported scheme":    func(c *TracingConfig) { c.OTLPEndpoint = "grpc://otel-collector:4317" },
	}
	for name, mutate := range tests {
		t.Run(name, func(t *testing.T) {
			config := valid
			mutate(&config)
			if _, err := NewTracing(context.Background(), config); err == nil {
				t.Error("NewTracing accepted the config")
			}
		})
	}
}
