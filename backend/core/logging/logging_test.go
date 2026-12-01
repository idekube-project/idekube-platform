package logging

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"
	oteltrace "go.opentelemetry.io/otel/trace"
)

func decodeLines(t *testing.T, buf *bytes.Buffer) []map[string]any {
	t.Helper()
	raw := strings.TrimSpace(buf.String())
	if raw == "" {
		return nil
	}
	var out []map[string]any
	for line := range strings.SplitSeq(raw, "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("unmarshal log line %q: %v", line, err)
		}
		out = append(out, m)
	}
	return out
}

func TestStormRateLimiterEmitsSampleWithDroppedCount(t *testing.T) {
	var buf bytes.Buffer
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	nowFn := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		mu.Lock()
		now = now.Add(d)
		mu.Unlock()
	}

	h, err := NewHandler(&buf, "INFO", true, RateLimitConfig{
		Burst:  3,
		Window: time.Minute,
		Now:    nowFn,
	})
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}
	log := slog.New(h)

	beforeMetric := testutil.ToFloat64(RateLimited.WithLabelValues("ERROR", StreamApp))

	// Emit 100 identical errors within 1 second: 3 burst pass, 97 suppressed.
	for range 100 {
		log.Error("rate limiter unavailable", "error", "valkey down")
	}
	lines := decodeLines(t, &buf)
	if len(lines) != 3 {
		t.Fatalf("emitted %d lines during storm burst, want 3", len(lines))
	}
	for _, l := range lines {
		if l["stream"] != StreamApp {
			t.Fatalf("expected default stream=app, got %v", l["stream"])
		}
	}

	afterMetric := testutil.ToFloat64(RateLimited.WithLabelValues("ERROR", StreamApp))
	if delta := afterMetric - beforeMetric; delta != 97 {
		t.Fatalf("idekube_observability_log_rate_limited_total delta = %v, want 97", delta)
	}

	// Still within the 1m window: suppressed.
	advance(30 * time.Second)
	log.Error("rate limiter unavailable", "error", "valkey down")
	if got := len(decodeLines(t, &buf)); got != 3 {
		t.Fatalf("expected suppression before 1m window elapsed, got %d lines", got)
	}

	// After 1m window elapses: emit 1 sample with dropped=98.
	advance(31 * time.Second)
	log.Error("rate limiter unavailable", "error", "valkey down")
	lines = decodeLines(t, &buf)
	if len(lines) != 4 {
		t.Fatalf("expected 1 sample after window elapsed, got %d lines", len(lines))
	}
	if got := lines[3]["dropped"]; got != float64(98) {
		t.Fatalf("sample dropped = %v, want 98", got)
	}
}

func TestProtectedStreamsNeverRateLimited(t *testing.T) {
	var buf bytes.Buffer
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	h, err := NewHandler(&buf, "INFO", true, RateLimitConfig{
		Burst:  1,
		Window: time.Minute,
		Now:    func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}
	log := slog.New(h)

	auditCtx := WithStream(context.Background(), StreamAudit)
	secCtx := WithStream(context.Background(), StreamSecurity)
	for range 25 {
		log.WarnContext(auditCtx, "audit event")
		log.WarnContext(secCtx, "auth failure")
	}
	lines := decodeLines(t, &buf)
	if len(lines) != 50 {
		t.Fatalf("protected audit/security logs were suppressed: got %d lines, want 50", len(lines))
	}
}

func TestTraceRequestAndStreamCorrelation(t *testing.T) {
	var buf bytes.Buffer
	h, err := NewHandler(&buf, "INFO", true, RateLimitConfig{})
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}
	log := slog.New(h).With("logger", "access", "stream", StreamAccess)

	tid, _ := oteltrace.TraceIDFromHex("abcdef0123456789abcdef0123456789")
	sid, _ := oteltrace.SpanIDFromHex("1122334455667788")
	sc := oteltrace.NewSpanContext(oteltrace.SpanContextConfig{
		TraceID:    tid,
		SpanID:     sid,
		TraceFlags: oteltrace.FlagsSampled,
	})
	ctx := oteltrace.ContextWithSpanContext(WithRequest(context.Background(), "req-42"), sc)

	log.InfoContext(ctx, "request")
	lines := decodeLines(t, &buf)
	if len(lines) != 1 {
		t.Fatalf("got %d lines, want 1", len(lines))
	}
	line := lines[0]
	if line["request_id"] != "req-42" {
		t.Errorf("request_id = %v, want req-42", line["request_id"])
	}
	if line["trace_id"] != "abcdef0123456789abcdef0123456789" {
		t.Errorf("trace_id = %v", line["trace_id"])
	}
	if line["span_id"] != "1122334455667788" {
		t.Errorf("span_id = %v", line["span_id"])
	}
	if line["stream"] != StreamAccess {
		t.Errorf("stream = %v, want access", line["stream"])
	}
	if strings.Count(buf.String(), `"stream"`) != 1 {
		t.Errorf("duplicate stream field in JSON log: %s", buf.String())
	}
}

func TestTemporaryLevelOverrideAutoExpires(t *testing.T) {
	var mu sync.Mutex
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	nowFn := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	clockNow.Store(&nowFn)
	t.Cleanup(func() {
		ClearTemporaryLevel()
		clockNow.Store(nil)
	})

	var buf bytes.Buffer
	h, err := NewHandler(&buf, "INFO", true, RateLimitConfig{Now: nowFn})
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}
	log := slog.New(h)

	log.Debug("before override")
	if got := len(decodeLines(t, &buf)); got != 0 {
		t.Fatalf("debug should be suppressed at INFO, got %d lines", got)
	}

	if err := SetTemporaryLevel("DEBUG", 5*time.Minute); err != nil {
		t.Fatalf("SetTemporaryLevel: %v", err)
	}
	if lvl, _, ok := TemporaryLevel(); !ok || lvl != "DEBUG" {
		t.Fatalf("TemporaryLevel = (%q, %v), want (DEBUG, true)", lvl, ok)
	}
	log.Debug("during override")
	if got := len(decodeLines(t, &buf)); got != 1 {
		t.Fatalf("debug should emit during temporary override, got %d lines", got)
	}

	mu.Lock()
	now = now.Add(6 * time.Minute)
	mu.Unlock()

	if _, _, ok := TemporaryLevel(); ok {
		t.Fatal("expected temporary level override to auto-expire")
	}
	log.Debug("after expiry")
	if got := len(decodeLines(t, &buf)); got != 1 {
		t.Fatalf("debug should be suppressed after TTL expiry, got %d lines", got)
	}
}

func TestRateLimiterCapsDistinctKeys(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	rl := newRateLimiter(RateLimitConfig{
		Burst:      1,
		Window:     time.Minute,
		MaxBuckets: 8,
		Now:        func() time.Time { return now },
	})
	for i := range 200 {
		rl.allow(slog.LevelError, strings.Repeat("x", i+1))
	}
	if got := len(rl.buckets); got > 8 {
		t.Fatalf("bucket count = %d, exceeds MaxBuckets=8", got)
	}
}
