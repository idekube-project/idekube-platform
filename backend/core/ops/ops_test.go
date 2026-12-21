package ops

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	oteltrace "go.opentelemetry.io/otel/trace"

	"github.com/idekube-project/idekube-platform/backend/core/metrics"
)

func doGet(t *testing.T, h http.Handler, path string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, path, nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestHealthProbesLifecycleAndIsolation(t *testing.T) {
	t.Parallel()
	var dbErr atomic.Pointer[error]
	var dbCalls atomic.Int32

	s := New(Options{
		Readiness: func(context.Context) error {
			dbCalls.Add(1)
			if p := dbErr.Load(); p != nil {
				return *p
			}
			return nil
		},
	})

	// Before MarkStarted: liveness=200 (never touches DB!), startup=503, readiness=503.
	if rec := doGet(t, s.Handler(), "/healthz/liveness", nil); rec.Code != http.StatusOK {
		t.Fatalf("liveness = %d, want 200", rec.Code)
	}
	if dbCalls.Load() != 0 {
		t.Fatalf("liveness touched external dependency (%d calls)", dbCalls.Load())
	}
	if rec := doGet(t, s.Handler(), "/healthz/startup", nil); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("startup before MarkStarted = %d, want 503", rec.Code)
	}
	if rec := doGet(t, s.Handler(), "/healthz/readiness", nil); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("readiness before MarkStarted = %d, want 503", rec.Code)
	}

	// MarkStarted without SetReady: startup=200, readiness still 503.
	s.MarkStarted()
	if rec := doGet(t, s.Handler(), "/healthz/startup", nil); rec.Code != http.StatusOK {
		t.Fatalf("startup after MarkStarted = %d, want 200", rec.Code)
	}
	if rec := doGet(t, s.Handler(), "/healthz/readiness", nil); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("readiness before SetReady(true) = %d, want 503", rec.Code)
	}

	// Ready + DB healthy -> 200.
	s.SetReady(true)
	if rec := doGet(t, s.Handler(), "/healthz/readiness", nil); rec.Code != http.StatusOK {
		t.Fatalf("readiness when healthy = %d, want 200", rec.Code)
	}

	// DB error -> readiness=503, liveness STILL 200 without calling DB.
	boom := errors.New("postgres down")
	dbErr.Store(&boom)
	if rec := doGet(t, s.Handler(), "/healthz/readiness", nil); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("readiness on DB failure = %d, want 503", rec.Code)
	}
	callsBefore := dbCalls.Load()
	if rec := doGet(t, s.Handler(), "/healthz/liveness", nil); rec.Code != http.StatusOK {
		t.Fatalf("liveness on DB failure = %d, want 200", rec.Code)
	}
	if dbCalls.Load() != callsBefore {
		t.Fatal("liveness must never invoke readiness/DB check")
	}

	// Shutdown transition -> readiness immediately 503 without calling DB.
	dbErr.Store(nil)
	s.SetReady(false)
	if rec := doGet(t, s.Handler(), "/healthz/readiness", nil); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("readiness after SetReady(false) = %d, want 503", rec.Code)
	}
}

func TestDependenciesTTLCacheTimeoutAndDegradedStatus(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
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

	var pgCalls, valkeyCalls atomic.Int32
	var valkeyFail atomic.Bool

	s := New(Options{
		DepsCacheTTL: 5 * time.Second,
		DepsTimeout:  150 * time.Millisecond,
		Dependencies: []DependencyCheck{
			{
				Name: "postgres_primary",
				Check: func(context.Context) error {
					pgCalls.Add(1)
					return nil
				},
			},
			{
				Name: "valkey",
				Check: func(ctx context.Context) error {
					valkeyCalls.Add(1)
					if valkeyFail.Load() {
						<-ctx.Done()
						return ctx.Err()
					}
					return nil
				},
			},
		},
	})
	s.now = nowFn

	// First call executes checks.
	rec := doGet(t, s.Handler(), "/healthz/dependencies", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("healthy dependencies status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var resp DependenciesResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal deps: %v", err)
	}
	if resp.Status != "ok" || resp.Dependencies["postgres_primary"].Status != "ok" || resp.Dependencies["valkey"].Status != "ok" {
		t.Fatalf("unexpected deps response: %+v", resp)
	}
	if pgCalls.Load() != 1 || valkeyCalls.Load() != 1 {
		t.Fatalf("expected 1 call each, got pg=%d valkey=%d", pgCalls.Load(), valkeyCalls.Load())
	}

	// Within 5s TTL: cached result returned with advancing age_ms and zero extra probes.
	advance(2 * time.Second)
	rec = doGet(t, s.Handler(), "/healthz/dependencies", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("cached dependencies status = %d, want 200", rec.Code)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal cached deps: %v", err)
	}
	if resp.AgeMs != 2000 {
		t.Fatalf("cached age_ms = %d, want 2000", resp.AgeMs)
	}
	if pgCalls.Load() != 1 || valkeyCalls.Load() != 1 {
		t.Fatalf("cache miss within TTL: pg=%d valkey=%d", pgCalls.Load(), valkeyCalls.Load())
	}

	// Past 5s TTL with hanging Valkey: bounded by DepsTimeout and returns 503 degraded JSON.
	valkeyFail.Store(true)
	advance(4 * time.Second)
	start := time.Now()
	rec = doGet(t, s.Handler(), "/healthz/dependencies", nil)
	if took := time.Since(start); took > time.Second {
		t.Fatalf("hanging dependency took %v, exceeded timeout budget", took)
	}
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("degraded dependencies status = %d, want 503", rec.Code)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal degraded deps: %v", err)
	}
	if resp.Status != "degraded" || resp.Dependencies["valkey"].Status != "error" || resp.Dependencies["postgres_primary"].Status != "ok" {
		t.Fatalf("unexpected degraded response: %+v", resp)
	}
}

func TestMetricsOpenMetricsExemplarsAndPprofGate(t *testing.T) {
	t.Parallel()
	m := metrics.New()
	tid, _ := oteltrace.TraceIDFromHex("11112222333344445555666677778888")
	sid, _ := oteltrace.SpanIDFromHex("1111222233334444")
	ctx := oteltrace.ContextWithSpanContext(context.Background(), oteltrace.NewSpanContext(oteltrace.SpanContextConfig{
		TraceID:    tid,
		SpanID:     sid,
		TraceFlags: oteltrace.FlagsSampled,
	}))
	m.ObserveContext(ctx, http.MethodGet, "/v1/workspaces", http.StatusOK, 12*time.Millisecond)

	// Pprof disabled by default.
	sOff := New(Options{Gatherer: m.Gatherer(), PprofEnabled: false})
	if rec := doGet(t, sOff.Handler(), "/debug/pprof/", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("pprof when disabled = %d, want 404", rec.Code)
	}

	rec := doGet(t, sOff.Handler(), "/metrics", map[string]string{
		"Accept": "application/openmetrics-text;version=1.0.0;charset=utf-8",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("/metrics status = %d, want 200", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `trace_id="11112222333344445555666677778888"`) {
		t.Fatalf("expected OpenMetrics exemplar on /metrics:\n%s", rec.Body.String())
	}

	// Pprof enabled serves index and profile endpoints.
	sOn := New(Options{Gatherer: m.Gatherer(), PprofEnabled: true})
	if rec := doGet(t, sOn.Handler(), "/debug/pprof/", nil); rec.Code != http.StatusOK {
		t.Fatalf("pprof index when enabled = %d, want 200", rec.Code)
	}
	if rec := doGet(t, sOn.Handler(), "/debug/pprof/goroutine", nil); rec.Code != http.StatusOK {
		t.Fatalf("pprof goroutine when enabled = %d, want 200", rec.Code)
	}
}

func TestTelemetrySummaryDefaultAndCustom(t *testing.T) {
	t.Parallel()
	s := New(Options{})
	s.MarkStarted()
	s.SetReady(true)

	rec := doGet(t, s.Handler(), "/internal/v1/telemetry/summary", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("default summary status = %d, want 200", rec.Code)
	}
	var def DefaultSummary
	if err := json.Unmarshal(rec.Body.Bytes(), &def); err != nil {
		t.Fatalf("unmarshal default summary: %v", err)
	}
	if def.Status != "ok" || !def.Started || !def.Ready || def.Goroutines <= 0 {
		t.Fatalf("unexpected default summary: %+v", def)
	}

	var calls atomic.Int32
	s.SetSummary(func(context.Context) (any, error) {
		calls.Add(1)
		return map[string]any{"workspaces_running": 42, "drift": 0}, nil
	})
	rec = doGet(t, s.Handler(), "/internal/v1/telemetry/summary", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"workspaces_running":42`) {
		t.Fatalf("custom summary = %d %s", rec.Code, rec.Body.String())
	}
	// Second immediate call hits cache.
	_ = doGet(t, s.Handler(), "/internal/v1/telemetry/summary", nil)
	if calls.Load() != 1 {
		t.Fatalf("expected summary cache hit, got %d calls", calls.Load())
	}
}

func TestStartAndGracefulShutdown(t *testing.T) {
	t.Parallel()
	s := New(Options{Addr: "127.0.0.1:0"})
	if err := s.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	s.MarkStarted()
	s.SetReady(true)

	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://"+s.Addr()+"/healthz/liveness", nil)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET /healthz/liveness: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("live status = %d, want 200", resp.StatusCode)
	}

	shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := s.Shutdown(shutCtx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	if s.Ready() {
		t.Fatal("expected server to be marked unready after Shutdown")
	}
	if s.State() != StateStopped {
		t.Fatalf("state after Shutdown = %v, want StateStopped", s.State())
	}
	// Ready cannot be set before MarkStarted or after Shutdown.
	fresh := New(Options{})
	fresh.SetReady(true)
	if fresh.Ready() || fresh.State() != StateStarting {
		t.Fatalf("SetReady(true) before MarkStarted mutated state to %v", fresh.State())
	}
	s.SetReady(true)
	if s.Ready() || s.State() != StateStopped {
		t.Fatalf("SetReady(true) after Shutdown mutated state to %v", s.State())
	}
}
