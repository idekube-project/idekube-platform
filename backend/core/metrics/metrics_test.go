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
)

func scrape(t *testing.T, h http.Handler) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/metrics", nil)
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

func TestHandlerStaleFallbackAndColdError(t *testing.T) {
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

	// Cold start with no snapshot returns 503.
	if rec := scrape(t, h); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 on cold failure, got %d", rec.Code)
	}

	// Populate snapshot.
	fail = false
	rec := scrape(t, h)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on healthy scrape, got %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `idekube_objects{kind="workspace",phase="running"} 7`) {
		t.Fatalf("missing expected metric:\n%s", rec.Body.String())
	}

	// Failure after fresh TTL but within 2m stale TTL serves stale snapshot with 200.
	fail = true
	now = now.Add(20 * time.Second)
	rec = scrape(t, h)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 serving stale snapshot at 20s, got %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `idekube_objects{kind="workspace",phase="running"} 7`) {
		t.Fatalf("expected stale metric in response:\n%s", rec.Body.String())
	}

	// Still within 2m boundary.
	now = now.Add(100 * time.Second) // total age = 2m
	if rec = scrape(t, h); rec.Code != http.StatusOK {
		t.Fatalf("expected 200 serving stale snapshot at 2m boundary, got %d", rec.Code)
	}

	// Beyond 2m stale window returns 503.
	now = now.Add(time.Second) // total age = 2m1s
	if rec = scrape(t, h); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 after stale TTL expired, got %d", rec.Code)
	}

	// Recovery refreshes the snapshot.
	fail = false
	counts = []Count{{Kind: "workspace", Phase: "running", N: 9}}
	rec = scrape(t, h)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on recovery, got %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `idekube_objects{kind="workspace",phase="running"} 9`) {
		t.Fatalf("expected recovered metric:\n%s", rec.Body.String())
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
	now = now.Add(10 * time.Second) // age = 20s
	if rec := scrape(t, h); rec.Code != http.StatusOK {
		t.Fatalf("expected 200 serving stale empty snapshot within 2m, got %d", rec.Code)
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
	h := m.Handler(func(context.Context) ([]Count, error) { return nil, nil })
	m.Observe("SCANNER_1", "unmatched", http.StatusMethodNotAllowed, time.Millisecond)
	m.Observe("SCANNER_2", "unmatched", http.StatusMethodNotAllowed, time.Millisecond)
	body := scrape(t, h).Body.String()
	if strings.Contains(body, "SCANNER_1") || strings.Contains(body, "SCANNER_2") {
		t.Fatalf("unnormalized method leaked into /metrics:\n%s", body)
	}
	if !strings.Contains(body, `idekube_http_requests_total{method="OTHER",route="unmatched",status="405"} 2`) {
		t.Fatalf("expected aggregated OTHER counter in /metrics:\n%s", body)
	}
}
