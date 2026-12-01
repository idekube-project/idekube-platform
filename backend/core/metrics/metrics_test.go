package metrics

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	oteltrace "go.opentelemetry.io/otel/trace"
)

func scrape(t *testing.T, h http.Handler) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/metrics", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func scrapeOpenMetrics(t *testing.T, h http.Handler) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/metrics", nil)
	req.Header.Set("Accept", "application/openmetrics-text;version=1.0.0;charset=utf-8")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestHandlerConcurrentScrapesAndCaching(t *testing.T) {
	m := New()
	var mu sync.Mutex
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	m.now = func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		mu.Lock()
		now = now.Add(d)
		mu.Unlock()
	}

	gate := make(chan struct{})
	started := make(chan struct{}, 1)
	var calls atomic.Int32
	var phase atomic.Int32

	h := m.Handler(func(context.Context) ([]Count, error) {
		n := calls.Add(1)
		if n == 1 {
			started <- struct{}{}
			<-gate
		}
		if phase.Load() == 0 {
			return []Count{
				{Kind: "workspace", Phase: "running", N: 3},
				{Kind: "job", Phase: "queued", N: 2},
			}, nil
		}
		return []Count{
			{Kind: "workspace", Phase: "stopped", N: 5},
		}, nil
	})

	const workers = 24
	errs := make(chan string, workers)
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			m.Observe(http.MethodGet, "/v1/workspaces", http.StatusOK, 5*time.Millisecond)
			rec := scrape(t, h)
			if rec.Code != http.StatusOK {
				errs <- "unexpected status: " + rec.Result().Status
				return
			}
			body := rec.Body.String()
			if !strings.Contains(body, `idekube_objects{kind="workspace",phase="running"} 3`) {
				errs <- "missing workspace running metric"
				return
			}
			if !strings.Contains(body, `idekube_objects{kind="job",phase="queued"} 2`) {
				errs <- "missing job queued metric"
				return
			}
		})
	}
	<-started
	close(gate)
	wg.Wait()
	close(errs)
	for msg := range errs {
		t.Error(msg)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("expected 1 count call across %d concurrent scrapes, got %d", workers, got)
	}

	// Within the 15s fresh TTL, scrapes hit the cache.
	advance(14 * time.Second)
	rec := scrape(t, h)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on cache hit, got %d", rec.Code)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("expected cache hit without calling count, got %d calls", got)
	}

	// Once fresh TTL expires, old labels disappear and new ones are served without racing.
	phase.Store(1)
	advance(time.Second)
	var refreshWG sync.WaitGroup
	for range workers {
		refreshWG.Go(func() {
			r := scrape(t, h)
			if r.Code != http.StatusOK {
				t.Errorf("expected 200 on refresh, got %d", r.Code)
			}
		})
	}
	refreshWG.Wait()
	if got := calls.Load(); got != 2 {
		t.Fatalf("expected 2 total count calls after TTL expiry, got %d", got)
	}
	rec = scrape(t, h)
	body := rec.Body.String()
	if !strings.Contains(body, `idekube_objects{kind="workspace",phase="stopped"} 5`) {
		t.Fatalf("expected refreshed metric in body:\n%s", body)
	}
	if strings.Contains(body, `phase="running"`) || strings.Contains(body, `kind="job"`) {
		t.Fatalf("expected stale labels to be replaced on refresh, got:\n%s", body)
	}
}

func TestHandlerNeverReturns503OnDBFailure(t *testing.T) {
	m := New()
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	m.now = func() time.Time { return now }

	fail := true
	counts := []Count{{Kind: "workspace", Phase: "running", N: 7}}
	h := m.Handler(func(context.Context) ([]Count, error) {
		if fail {
			return nil, errors.New("db unavailable")
		}
		return counts, nil
	})

	// Cold start failure must still return HTTP 200 with stale=1 and healthy process/HTTP metrics.
	m.Observe(http.MethodGet, "/v1/workspaces", http.StatusOK, 10*time.Millisecond)
	rec := scrape(t, h)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on cold DB failure, got %d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `idekube_metrics_collector_stale{collector="objects"} 1`) {
		t.Fatalf("expected stale=1 on cold DB failure:\n%s", body)
	}
	if !strings.Contains(body, `idekube_http_requests_total{method="GET",route="/v1/workspaces",status="200"} 1`) {
		t.Fatalf("expected HTTP metrics to remain served during DB outage:\n%s", body)
	}
	if !strings.Contains(body, `idekube_observability_collector_duration_seconds_count{collector="objects"} 1`) {
		t.Fatalf("expected collector duration observation:\n%s", body)
	}

	// Populate snapshot.
	fail = false
	rec = scrape(t, h)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on healthy scrape, got %d", rec.Code)
	}
	body = rec.Body.String()
	if !strings.Contains(body, `idekube_objects{kind="workspace",phase="running"} 7`) {
		t.Fatalf("missing expected metric:\n%s", body)
	}
	if !strings.Contains(body, `idekube_metrics_collector_stale{collector="objects"} 0`) {
		t.Fatalf("expected stale=0 after healthy scrape:\n%s", body)
	}

	// Failure even well beyond 2m must keep returning HTTP 200 with stale=1 and cached snapshot.
	fail = true
	now = now.Add(10 * time.Minute)
	rec = scrape(t, h)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 serving stale snapshot after 10m outage, got %d", rec.Code)
	}
	body = rec.Body.String()
	if !strings.Contains(body, `idekube_objects{kind="workspace",phase="running"} 7`) {
		t.Fatalf("expected cached stale metric in response:\n%s", body)
	}
	if !strings.Contains(body, `idekube_metrics_collector_stale{collector="objects"} 1`) {
		t.Fatalf("expected stale=1 after prolonged outage:\n%s", body)
	}

	// Recovery refreshes the snapshot and clears stale.
	fail = false
	counts = []Count{{Kind: "workspace", Phase: "running", N: 9}}
	rec = scrape(t, h)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on recovery, got %d", rec.Code)
	}
	body = rec.Body.String()
	if !strings.Contains(body, `idekube_objects{kind="workspace",phase="running"} 9`) {
		t.Fatalf("expected recovered metric:\n%s", body)
	}
	if !strings.Contains(body, `idekube_metrics_collector_stale{collector="objects"} 0`) {
		t.Fatalf("expected stale=0 after recovery:\n%s", body)
	}
}

func TestHandlerEmptySnapshotCached(t *testing.T) {
	m := New()
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	m.now = func() time.Time { return now }

	var calls atomic.Int32
	fail := false
	h := m.Handler(func(context.Context) ([]Count, error) {
		calls.Add(1)
		if fail {
			return nil, errors.New("db down")
		}
		return nil, nil
	})

	if rec := scrape(t, h); rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for empty snapshot, got %d", rec.Code)
	}
	now = now.Add(10 * time.Second)
	if rec := scrape(t, h); rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on cached empty snapshot, got %d", rec.Code)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("expected empty snapshot to be cached, got %d calls", got)
	}

	fail = true
	now = now.Add(10 * time.Second)
	if rec := scrape(t, h); rec.Code != http.StatusOK {
		t.Fatalf("expected 200 serving stale empty snapshot, got %d", rec.Code)
	}
}

func TestNormalizeMethodBoundsCardinality(t *testing.T) {
	for _, allowed := range []string{
		http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut,
		http.MethodPatch, http.MethodDelete, http.MethodOptions,
	} {
		if got := NormalizeMethod(allowed); got != allowed {
			t.Errorf("NormalizeMethod(%q) = %q, want %q", allowed, got, allowed)
		}
	}
	for _, bogus := range []string{"", "PROPFIND", "BREW", "get", "RANDOM-12345"} {
		if got := NormalizeMethod(bogus); got != "OTHER" {
			t.Errorf("NormalizeMethod(%q) = %q, want OTHER", bogus, got)
		}
	}

	m := New()
	h := m.Handler(nil)
	m.Observe("SCANNER_1", "__unmatched__", http.StatusMethodNotAllowed, time.Millisecond)
	m.Observe("SCANNER_2", "__unmatched__", http.StatusMethodNotAllowed, time.Millisecond)
	body := scrape(t, h).Body.String()
	if strings.Contains(body, "SCANNER_1") || strings.Contains(body, "SCANNER_2") {
		t.Fatalf("unnormalized method leaked into /metrics:\n%s", body)
	}
	if !strings.Contains(body, `idekube_http_requests_total{method="OTHER",route="__unmatched__",status="405"} 2`) {
		t.Fatalf("expected aggregated OTHER counter in /metrics:\n%s", body)
	}
}

func TestOpenMetricsExemplarAndSeriesEstimate(t *testing.T) {
	m := New()
	h := m.Handler(nil)

	tid, err := oteltrace.TraceIDFromHex("0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatalf("TraceIDFromHex: %v", err)
	}
	sid, err := oteltrace.SpanIDFromHex("0123456789abcdef")
	if err != nil {
		t.Fatalf("SpanIDFromHex: %v", err)
	}
	sc := oteltrace.NewSpanContext(oteltrace.SpanContextConfig{
		TraceID:    tid,
		SpanID:     sid,
		TraceFlags: oteltrace.FlagsSampled,
	})
	ctx := oteltrace.ContextWithSpanContext(context.Background(), sc)

	m.ObserveContext(ctx, http.MethodPost, "/v1/workspaces", http.StatusCreated, 42*time.Millisecond)

	// First OpenMetrics scrape emits the exemplar and updates ActiveSeriesEstimated.
	rec := scrapeOpenMetrics(t, h)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `trace_id="0123456789abcdef0123456789abcdef"`) {
		t.Fatalf("expected OpenMetrics trace_id exemplar in body:\n%s", body)
	}
	// Second scrape observes the non-zero ActiveSeriesEstimated populated on the first scrape.
	rec2 := scrape(t, h)
	if !strings.Contains(rec2.Body.String(), "idekube_observability_active_series_estimated ") {
		t.Fatalf("expected idekube_observability_active_series_estimated in body:\n%s", rec2.Body.String())
	}
}

func TestSetAndClearObjects(t *testing.T) {
	m := New()
	h := m.Handler(nil)

	m.SetObjects([]Count{{Kind: "workspace", Phase: "running", N: 12}}, false)
	body := scrape(t, h).Body.String()
	if !strings.Contains(body, `idekube_objects{kind="workspace",phase="running"} 12`) {
		t.Fatalf("expected SetObjects gauge:\n%s", body)
	}

	m.ClearObjects()
	body = scrape(t, h).Body.String()
	if strings.Contains(body, `idekube_objects{`) {
		t.Fatalf("expected ClearObjects to omit idekube_objects:\n%s", body)
	}
}
