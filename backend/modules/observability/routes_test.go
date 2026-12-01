package observability

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
)

func promSuccessBody(worker string, ts int64, val string) string {
	return fmt.Sprintf(`{"status":"success","data":{"result":[{"metric":{"worker":%q},"values":[[%d,%q]]}]}}`, worker, ts, val)
}

func TestPromHistoryCacheHitAndExpiry(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, promSuccessBody("local", 1700000000+int64(n), fmt.Sprintf("%d", n)))
	}))
	defer srv.Close()

	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	p := newPromHistory()
	p.client = srv.Client()
	p.now = func() time.Time { return now }

	s1, err := p.query(context.Background(), srv.URL, queries["cpu"], time.Hour)
	if err != nil {
		t.Fatalf("first query failed: %v", err)
	}
	if len(s1) != 1 || len(s1[0].Points) != 1 || s1[0].Points[0].Value != 1 {
		t.Fatalf("unexpected first result: %+v", s1)
	}

	// Fresh cache hit within 30s.
	now = now.Add(29 * time.Second)
	s2, err := p.query(context.Background(), srv.URL, queries["cpu"], time.Hour)
	if err != nil {
		t.Fatalf("cached query failed: %v", err)
	}
	if calls.Load() != 1 || s2[0].Points[0].Value != 1 {
		t.Fatalf("expected cache hit (1 call, value 1), got calls=%d val=%v", calls.Load(), s2[0].Points[0].Value)
	}

	// Different span is a separate cache key.
	if _, err := p.query(context.Background(), srv.URL, queries["cpu"], 6*time.Hour); err != nil {
		t.Fatalf("different span query failed: %v", err)
	}
	if calls.Load() != 2 {
		t.Fatalf("expected 2 calls after querying different span, got %d", calls.Load())
	}

	// At 30s, first key expires and refreshes.
	now = now.Add(time.Second)
	s3, err := p.query(context.Background(), srv.URL, queries["cpu"], time.Hour)
	if err != nil {
		t.Fatalf("refresh query failed: %v", err)
	}
	if calls.Load() != 3 || s3[0].Points[0].Value != 3 {
		t.Fatalf("expected refresh (3 calls, value 3), got calls=%d val=%v", calls.Load(), s3[0].Points[0].Value)
	}
}

func TestPromHistorySingleflightDeduplication(t *testing.T) {
	gate := make(chan struct{})
	started := make(chan struct{}, 1)
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			started <- struct{}{}
		}
		<-gate
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, promSuccessBody("local", 1700000000, "42"))
	}))
	defer srv.Close()

	p := newPromHistory()
	p.client = srv.Client()

	const callers = 16
	var wg sync.WaitGroup
	for range callers {
		wg.Go(func() {
			s, err := p.query(context.Background(), srv.URL, queries["memory"], time.Hour)
			if err != nil {
				t.Errorf("query failed: %v", err)
				return
			}
			if len(s) != 1 || len(s[0].Points) != 1 || s[0].Points[0].Value != 42 {
				t.Errorf("unexpected series: %+v", s)
			}
		})
	}
	<-started
	close(gate)
	wg.Wait()

	if got := calls.Load(); got != 1 {
		t.Fatalf("expected 1 upstream Prometheus call across %d concurrent requests, got %d", callers, got)
	}
}

func TestPromHistoryNon200StatusBeforeJSON(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(http.StatusBadGateway)
		_, _ = fmt.Fprint(w, "<html><head><title>502 Bad Gateway</title></head><body>nginx</body></html>")
	}))
	defer srv.Close()

	p := newPromHistory()
	p.client = srv.Client()

	_, err := p.query(context.Background(), srv.URL, queries["cpu"], time.Hour)
	if err == nil {
		t.Fatal("expected error on 502 HTML page")
	}
	apiErr, ok := errors.AsType[*apierr.Error](err)
	if !ok {
		t.Fatalf("expected *apierr.Error, got %T: %v", err, err)
	}
	if apiErr.Status != http.StatusBadGateway {
		t.Fatalf("expected status 502, got %d", apiErr.Status)
	}
	if apiErr.Code != "prometheus_unreachable" {
		t.Fatalf("expected code prometheus_unreachable, got %q", apiErr.Code)
	}
	if apiErr.RetryAfter != 30 || apiErr.GetHeaders().Get("Retry-After") != "30" {
		t.Fatalf("expected Retry-After 30, got RetryAfter=%d header=%q", apiErr.RetryAfter, apiErr.GetHeaders().Get("Retry-After"))
	}
	if !strings.Contains(apiErr.Message, "HTTP 502") {
		t.Fatalf("expected clear HTTP status error, got %q", apiErr.Message)
	}
	if strings.Contains(apiErr.Message, "invalid character") {
		t.Fatalf("expected status check before JSON decode, got JSON error: %q", apiErr.Message)
	}
}

func TestPromHistoryStaleWhileErrorAndExpiry(t *testing.T) {
	var fail atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fail.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = fmt.Fprint(w, "<html>503 Service Temporarily Unavailable</html>")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, promSuccessBody("w1", 1700000000, "12.5"))
	}))
	defer srv.Close()

	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	p := newPromHistory()
	p.client = srv.Client()
	p.now = func() time.Time { return now }

	// Populate cache.
	s, err := p.query(context.Background(), srv.URL, queries["cpu"], time.Hour)
	if err != nil || len(s) != 1 || s[0].Points[0].Value != 12.5 {
		t.Fatalf("initial query failed: s=%+v err=%v", s, err)
	}

	// Prometheus fails after fresh TTL (30s) -> serve stale within 15m.
	fail.Store(true)
	now = now.Add(time.Minute)
	s, err = p.query(context.Background(), srv.URL, queries["cpu"], time.Hour)
	if err != nil {
		t.Fatalf("expected stale fallback instead of error, got: %v", err)
	}
	if len(s) != 1 || s[0].Points[0].Value != 12.5 {
		t.Fatalf("unexpected stale series: %+v", s)
	}

	// Still at exact 15m boundary -> serve stale.
	now = now.Add(14 * time.Minute)
	s, err = p.query(context.Background(), srv.URL, queries["cpu"], time.Hour)
	if err != nil {
		t.Fatalf("expected stale fallback at 15m boundary, got: %v", err)
	}
	if len(s) != 1 || s[0].Points[0].Value != 12.5 {
		t.Fatalf("unexpected stale series at boundary: %+v", s)
	}

	// Past 15m stale TTL -> return 502 prometheus_unreachable with Retry-After: 30.
	now = now.Add(time.Second)
	_, err = p.query(context.Background(), srv.URL, queries["cpu"], time.Hour)
	apiErr, ok := errors.AsType[*apierr.Error](err)
	if !ok || apiErr.Status != http.StatusBadGateway || apiErr.Code != "prometheus_unreachable" || apiErr.RetryAfter != 30 {
		t.Fatalf("expected 502 prometheus_unreachable RetryAfter=30 after stale expiry, got: %v", err)
	}
}

func TestPromHistoryCircuitBreakerLifecycle(t *testing.T) {
	var fail atomic.Bool
	fail.Store(true)
	var calls atomic.Int32
	var probeGate chan struct{}
	var probeStarted chan struct{}
	var mu sync.Mutex

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		mu.Lock()
		gate, started := probeGate, probeStarted
		mu.Unlock()
		if started != nil {
			select {
			case started <- struct{}{}:
			default:
			}
		}
		if gate != nil {
			<-gate
		}
		if fail.Load() {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, promSuccessBody("w1", 1700000000, "99"))
	}))
	defer srv.Close()

	var clockMu sync.Mutex
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	getNow := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		clockMu.Lock()
		now = now.Add(d)
		clockMu.Unlock()
	}

	p := newPromHistory()
	p.client = srv.Client()
	p.now = getNow

	// 3 consecutive failures open the circuit breaker.
	for i := range breakerThreshold {
		if _, err := p.query(context.Background(), srv.URL, queries["cpu"], time.Hour); err == nil {
			t.Fatalf("expected failure %d to error", i+1)
		}
	}
	if got := calls.Load(); got != 3 {
		t.Fatalf("expected 3 upstream calls to open breaker, got %d", got)
	}

	// While open (within 30s), calls fast-fail without hitting Prometheus.
	advance(10 * time.Second)
	_, err := p.query(context.Background(), srv.URL, queries["memory"], time.Hour)
	apiErr, ok := errors.AsType[*apierr.Error](err)
	if !ok || apiErr.Status != http.StatusBadGateway || apiErr.Code != "prometheus_unreachable" || apiErr.RetryAfter != 30 {
		t.Fatalf("expected 502 prometheus_unreachable RetryAfter=30 while circuit open, got %v", err)
	}
	if got := calls.Load(); got != 3 {
		t.Fatalf("expected no upstream call while circuit open, got %d calls", got)
	}

	// After 30s cooldown, half-open allows a single probe; concurrent other query is rejected.
	advance(20 * time.Second)
	gate := make(chan struct{})
	started := make(chan struct{}, 1)
	mu.Lock()
	probeGate, probeStarted = gate, started
	mu.Unlock()

	probeDone := make(chan error, 1)
	go func() {
		_, err := p.query(context.Background(), srv.URL, queries["cpu"], time.Hour)
		probeDone <- err
	}()
	<-started

	// Another query while probe is in flight must not hit Prometheus.
	if _, err := p.query(context.Background(), srv.URL, queries["memory"], time.Hour); err == nil {
		t.Fatal("expected second query during half-open probe to fail fast")
	}
	if got := calls.Load(); got != 4 {
		t.Fatalf("expected only 1 probe call (total 4), got %d", got)
	}

	// Probe fails -> breaker re-opens for another 30s.
	close(gate)
	if err := <-probeDone; err == nil {
		t.Fatal("expected failing probe to return error")
	}
	mu.Lock()
	probeGate, probeStarted = nil, nil
	mu.Unlock()

	advance(15 * time.Second)
	if _, err := p.query(context.Background(), srv.URL, queries["cpu"], time.Hour); err == nil {
		t.Fatal("expected circuit to remain open after failed probe")
	}
	if got := calls.Load(); got != 4 {
		t.Fatalf("expected no upstream call while re-opened, got %d", got)
	}

	// After another 15s (total 30s since failed probe), probe succeeds and closes breaker.
	fail.Store(false)
	advance(15 * time.Second)
	s, err := p.query(context.Background(), srv.URL, queries["cpu"], time.Hour)
	if err != nil {
		t.Fatalf("expected half-open probe to recover, got: %v", err)
	}
	if len(s) != 1 || s[0].Points[0].Value != 99 {
		t.Fatalf("unexpected recovered series: %+v", s)
	}

	// Circuit is now closed; other queries succeed normally.
	s, err = p.query(context.Background(), srv.URL, queries["memory"], time.Hour)
	if err != nil || len(s) != 1 || s[0].Points[0].Value != 99 {
		t.Fatalf("expected closed circuit to serve other queries, got s=%+v err=%v", s, err)
	}
	if got := calls.Load(); got != 6 {
		t.Fatalf("expected 6 total calls after recovery, got %d", got)
	}
}

func TestPromHistoryCircuitBreakerResetsOnURLChange(t *testing.T) {
	broken := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer broken.Close()

	healthy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, promSuccessBody("new-prom", 1700000000, "7"))
	}))
	defer healthy.Close()

	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	p := newPromHistory()
	p.client = &http.Client{Timeout: 2 * time.Second}
	p.now = func() time.Time { return now }

	// Trip breaker on broken URL.
	for range breakerThreshold {
		_, _ = p.query(context.Background(), broken.URL, queries["cpu"], time.Hour)
	}

	// Immediately switch URL without advancing clock -> breaker resets and succeeds.
	s, err := p.query(context.Background(), healthy.URL, queries["cpu"], time.Hour)
	if err != nil {
		t.Fatalf("expected immediate recovery on URL change, got: %v", err)
	}
	if len(s) != 1 || s[0].Worker != "new-prom" || s[0].Points[0].Value != 7 {
		t.Fatalf("unexpected series from new URL: %+v", s)
	}
}

func TestPromHistoryTimeoutDegradesToStale(t *testing.T) {
	var slow atomic.Bool
	release := make(chan struct{})
	defer close(release)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if slow.Load() {
			select {
			case <-release:
			case <-r.Context().Done():
			}
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, promSuccessBody("w1", 1700000000, "5"))
	}))
	defer srv.Close()

	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	p := newPromHistory()
	p.client = &http.Client{Timeout: 50 * time.Millisecond}
	p.now = func() time.Time { return now }

	// Populate cache.
	s, err := p.query(context.Background(), srv.URL, queries["cpu"], time.Hour)
	if err != nil || len(s) != 1 || s[0].Points[0].Value != 5 {
		t.Fatalf("initial query failed: %+v %v", s, err)
	}

	// Slow Prometheus times out -> degrades gracefully to stale cache.
	slow.Store(true)
	now = now.Add(time.Minute)
	s, err = p.query(context.Background(), srv.URL, queries["cpu"], time.Hour)
	if err != nil {
		t.Fatalf("expected stale fallback on timeout, got: %v", err)
	}
	if len(s) != 1 || s[0].Points[0].Value != 5 {
		t.Fatalf("unexpected stale fallback result: %+v", s)
	}

	// Uncached query timing out returns 502 prometheus_unreachable with RetryAfter=30.
	_, err = p.query(context.Background(), srv.URL, queries["network"], time.Hour)
	apiErr, ok := errors.AsType[*apierr.Error](err)
	if !ok || apiErr.Status != http.StatusBadGateway || apiErr.Code != "prometheus_unreachable" || apiErr.RetryAfter != 30 {
		t.Fatalf("expected 502 prometheus_unreachable RetryAfter=30 on uncached timeout, got: %v", err)
	}
}

func TestObservabilityHistoryUnset(t *testing.T) {
	st := settings.NewStore(nil, "")
	if err := st.Register(Section); err != nil {
		t.Fatal(err)
	}
	o := &Observability{d: &module.Deps{Settings: st}, prom: newPromHistory()}
	_, err := o.history(context.Background(), queries["cpu"], time.Hour)
	apiErr, ok := errors.AsType[*apierr.Error](err)
	if !ok || apiErr.Status != http.StatusConflict || apiErr.Code != "prometheus_unset" {
		t.Fatalf("expected 409 prometheus_unset, got: %v", err)
	}
}

func TestHistoryQueryBuilderAndValidation(t *testing.T) {
	q, err := historyQuery("storage", "", "")
	if err != nil || !strings.Contains(q, `idekube_storage_bytes{kind="physical_used"}`) || !strings.Contains(q, "idekube_node_fs_used_bytes") || !strings.Contains(q, "idekube_volume_used_bytes") {
		t.Fatalf("storage query: %q, err=%v", q, err)
	}
	q, err = historyQuery("storage", "gpu-lab", "")
	if err != nil || !strings.Contains(q, `idekube_storage_bytes{worker="gpu-lab",kind="physical_used"}`) {
		t.Fatalf("worker storage query: %q, err=%v", q, err)
	}
	q, err = historyQuery("workspaces", "", "")
	if err != nil || !strings.Contains(q, "idekube_worker_workspaces") {
		t.Fatalf("workspaces query: %q, err=%v", q, err)
	}
	q, err = historyQuery("network", "gpu-lab", "")
	if err != nil || !strings.Contains(q, `idekube_worker_network_receive_bytes_per_second{worker="gpu-lab"}`) {
		t.Fatalf("worker network query: %q, err=%v", q, err)
	}
	q, err = historyQuery("gpu", "", "")
	if err != nil || !strings.Contains(q, "idekube_node_gpu_busy_percent") || !strings.Contains(q, "DCGM_FI_DEV_GPU_UTIL") {
		t.Fatalf("gpu query: %q, err=%v", q, err)
	}
	q, err = historyQuery("cpu", "gpu-lab", "node-01")
	if err != nil || !strings.Contains(q, `worker="gpu-lab"`) || !strings.Contains(q, `node="node-01"`) {
		t.Fatalf("node cpu query: %q, err=%v", q, err)
	}
	q, err = historyQuery("gpu", "gpu-lab", "node-01")
	if err != nil || !strings.Contains(q, `Hostname="node-01"`) {
		t.Fatalf("node gpu query: %q, err=%v", q, err)
	}
	if _, err := historyQuery("workspaces", "", "node-01"); err == nil {
		t.Fatal("expected error for per-node workspaces query")
	}
	if _, err := historyQuery("cpu", `bad"} or 1`, ""); err == nil {
		t.Fatal("expected error for unsafe worker label")
	}
	if _, err := historyQuery("cpu", "", `bad"}`); err == nil {
		t.Fatal("expected error for unsafe node label")
	}
	if _, err := historyQuery("cpu", strings.Repeat("a", maxWorkerLabelLen+1), ""); err == nil {
		t.Fatal("expected error for overlong worker label")
	}
	if _, err := historyQuery("cpu", "", strings.Repeat("n", maxNodeLabelLen+1)); err == nil {
		t.Fatal("expected error for overlong node label")
	}
}

func TestPromHistoryLRUCapAndNoRedirect(t *testing.T) {
	// Client must refuse HTTP redirects to prevent SSRF hops.
	redirectSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://169.254.169.254/latest/meta-data/", http.StatusFound)
	}))
	defer redirectSrv.Close()

	p := newPromHistory()
	if _, err := p.query(context.Background(), redirectSrv.URL, queries["cpu"], time.Hour); err == nil {
		t.Fatal("expected redirect response to fail rather than follow redirect")
	}

	// LRU cap bounds entries and evicts the least-recently-used key.
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	capped := newPromHistory()
	capped.maxEntries = 3
	for i := range 3 {
		k := historyKey{base: "http://prom", query: fmt.Sprintf("q%d", i), span: time.Hour}
		capped.store(k, []UsageSeries{{Worker: fmt.Sprintf("w%d", i)}}, now)
	}
	// Touch q0 so q1 becomes the least recently used entry.
	k0 := historyKey{base: "http://prom", query: "q0", span: time.Hour}
	if _, _, ok := capped.cached(k0, now, promFreshTTL); !ok {
		t.Fatal("expected q0 cache hit")
	}
	k3 := historyKey{base: "http://prom", query: "q3", span: time.Hour}
	capped.store(k3, []UsageSeries{{Worker: "w3"}}, now)
	if len(capped.entries) != 3 {
		t.Fatalf("entries len = %d, want 3", len(capped.entries))
	}
	k1 := historyKey{base: "http://prom", query: "q1", span: time.Hour}
	if _, ok := capped.entries[k1]; ok {
		t.Fatal("expected least recently used entry q1 to be evicted")
	}
	if _, ok := capped.entries[k0]; !ok {
		t.Fatal("expected recently touched entry q0 to remain cached")
	}
}
