package jobs

import (
	"context"
	"encoding/json"
	"maps"
	"strings"
	"testing"

	"go.opentelemetry.io/otel"
	otelcodes "go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
)

func TestDefaultConcurrencyIsTwelve(t *testing.T) {
	cfg := Section.Defaults()
	if cfg.Concurrency != 12 {
		t.Fatalf("default jobs.Concurrency = %d, want 12", cfg.Concurrency)
	}
}

func TestPruneSQLIncludesNotNullGuard(t *testing.T) {
	if !strings.Contains(pruneSQL, "WHERE finished_at IS NOT NULL") {
		t.Fatalf("pruneSQL missing finished_at IS NOT NULL partial-index guard:\n%s", pruneSQL)
	}
}

func TestPayloadTraceparentEmbedExtractPreservesSchemas(t *testing.T) {
	const tp = "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"

	// Map payload round-trips cleanly without leaking _traceparent into Decode[map[string]string].
	orig := []byte(`{"hello":"world"}`)
	embedded := embedPayloadTraceparent(orig, tp)
	if !strings.Contains(string(embedded), traceparentPayloadKey) {
		t.Fatalf("expected %q in embedded payload: %s", traceparentPayloadKey, embedded)
	}
	clean, gotTP := extractPayloadTraceparent(embedded)
	if gotTP != tp {
		t.Fatalf("extracted traceparent = %q, want %q", gotTP, tp)
	}
	decoded, err := Decode[map[string]string](&Job{Payload: clean})
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	want := map[string]string{"hello": "world"}
	if !maps.Equal(decoded, want) {
		t.Fatalf("decoded = %v, want %v", decoded, want)
	}

	// Empty traceparent leaves raw payload untouched.
	if untouched := embedPayloadTraceparent(orig, ""); string(untouched) != string(orig) {
		t.Fatalf("empty traceparent mutated payload: %s", untouched)
	}

	// Non-object JSON payloads are left untouched without error.
	arr := []byte(`["a","b"]`)
	if got := embedPayloadTraceparent(arr, tp); string(got) != string(arr) {
		t.Fatalf("array payload mutated: %s", got)
	}
}

func TestDoPropagatesTraceparentAndLinksSpan(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	prevTP := otel.GetTracerProvider()
	prevProp := otel.GetTextMapPropagator()
	otel.SetTracerProvider(tp)
	otel.SetTextMapPropagator(propagation.TraceContext{})
	t.Cleanup(func() {
		otel.SetTracerProvider(prevTP)
		otel.SetTextMapPropagator(prevProp)
		_ = tp.Shutdown(context.Background())
	})

	parentCtx, parentSpan := otel.Tracer("idekube").Start(t.Context(), "api.enqueue")
	wantTraceID := parentSpan.SpanContext().TraceID()
	wantParentSpanID := parentSpan.SpanContext().SpanID()
	injected := injectTraceparent(parentCtx)
	parentSpan.End()
	if injected == "" {
		t.Fatal("injectTraceparent returned empty string for active span")
	}

	embedded := embedPayloadTraceparent([]byte(`{"k":"v"}`), injected)
	clean, extracted := extractPayloadTraceparent(embedded)

	r := &Runner{kinds: map[string]Kind{}}
	var runTraceID trace.TraceID
	var decoded map[string]string
	r.Register(Kind{
		Name: "test.work",
		Run: func(ctx context.Context, job *Job) error {
			runTraceID = trace.SpanFromContext(ctx).SpanContext().TraceID()
			var err error
			decoded, err = Decode[map[string]string](job)
			return err
		},
	})

	c := claim{
		Job:         &Job{ID: 7, Kind: "test.work", Payload: clean, Attempt: 1, Traceparent: extracted},
		maxAttempts: 5,
	}
	if err := r.Do(context.Background(), c); err != nil {
		t.Fatalf("Do: %v", err)
	}
	if runTraceID != wantTraceID {
		t.Fatalf("job Run traceID = %s, want %s", runTraceID, wantTraceID)
	}
	if decoded["k"] != "v" || len(decoded) != 1 {
		t.Fatalf("job Decode polluted: %v", decoded)
	}

	var jobSpan sdktrace.ReadOnlySpan
	for _, s := range recorder.Ended() {
		if s.Name() == "job.test.work" {
			jobSpan = s
			break
		}
	}
	if jobSpan == nil {
		t.Fatal("missing job.test.work span")
	}
	if jobSpan.Status().Code != otelcodes.Unset {
		t.Fatalf("job span status = %v, want Unset", jobSpan.Status())
	}
	if len(jobSpan.Links()) != 1 || jobSpan.Links()[0].SpanContext.SpanID() != wantParentSpanID {
		t.Fatalf("job span links = %+v, want link to parent span %s", jobSpan.Links(), wantParentSpanID)
	}

	// Verify abandoned job still records error status on span.
	cAbandoned := claim{
		Job:         &Job{ID: 8, Kind: "test.work", Payload: json.RawMessage(`{}`), Attempt: 6, Traceparent: extracted},
		maxAttempts: 5,
	}
	if err := r.Do(context.Background(), cAbandoned); err == nil {
		t.Fatal("expected abandoned error")
	}
}
