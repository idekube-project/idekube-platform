package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"

	"github.com/idekube-project/idekube-platform/backend/worker"
)

func gatherMetricValue(t *testing.T, reg *prometheus.Registry, name string, want map[string]string) float64 {
	t.Helper()
	families, err := reg.Gather()
	if err != nil {
		t.Fatalf("gather metrics: %v", err)
	}
	for _, f := range families {
		if f.GetName() != name {
			continue
		}
		for _, m := range f.GetMetric() {
			if len(m.GetLabel()) != len(want) {
				continue
			}
			matched := true
			for _, lp := range m.GetLabel() {
				if want[lp.GetName()] != lp.GetValue() {
					matched = false
					break
				}
			}
			if !matched {
				continue
			}
			switch f.GetType() {
			case dto.MetricType_COUNTER:
				return m.GetCounter().GetValue()
			case dto.MetricType_GAUGE:
				return m.GetGauge().GetValue()
			}
		}
	}
	t.Fatalf("metric %s%v not found", name, want)
	return 0
}

func TestSidecarPushersClampingAndPoolScaling(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in           int
		wantPushers  int
		wantBgLimit  int
		wantMaxIdle  int
		wantReserved int
	}{
		{in: -10, wantPushers: 48, wantBgLimit: 36, wantMaxIdle: 256, wantReserved: 12},
		{in: 0, wantPushers: 48, wantBgLimit: 36, wantMaxIdle: 256, wantReserved: 12},
		{in: 1, wantPushers: 1, wantBgLimit: 1, wantMaxIdle: 256, wantReserved: 0},
		{in: 2, wantPushers: 2, wantBgLimit: 1, wantMaxIdle: 256, wantReserved: 1},
		{in: 4, wantPushers: 4, wantBgLimit: 1, wantMaxIdle: 256, wantReserved: 3},
		{in: 8, wantPushers: 8, wantBgLimit: 4, wantMaxIdle: 256, wantReserved: 4},
		{in: 16, wantPushers: 16, wantBgLimit: 12, wantMaxIdle: 256, wantReserved: 4},
		{in: 48, wantPushers: 48, wantBgLimit: 36, wantMaxIdle: 256, wantReserved: 12},
		{in: 96, wantPushers: 96, wantBgLimit: 72, wantMaxIdle: 384, wantReserved: 24},
		{in: 512, wantPushers: 512, wantBgLimit: 384, wantMaxIdle: 2048, wantReserved: 128},
		{in: 1000, wantPushers: 512, wantBgLimit: 384, wantMaxIdle: 2048, wantReserved: 128},
	}
	for _, tc := range cases {
		a := New(Options{Cluster: &noopCluster{}, SidecarPushers: tc.in, Log: slog.New(slog.DiscardHandler)})
		if a.SidecarPushers != tc.wantPushers {
			t.Errorf("SidecarPushers(%d) = %d, want %d", tc.in, a.SidecarPushers, tc.wantPushers)
		}
		if got := sidecarBgLimit(a.SidecarPushers); got != tc.wantBgLimit {
			t.Errorf("sidecarBgLimit(%d) = %d, want %d", a.SidecarPushers, got, tc.wantBgLimit)
		}
		if reserved := a.SidecarPushers - sidecarBgLimit(a.SidecarPushers); reserved != tc.wantReserved {
			t.Errorf("reserved(%d) = %d, want %d", a.SidecarPushers, reserved, tc.wantReserved)
		}
		tr, ok := a.sidecarMTLSHTTP.Transport.(*http.Transport)
		if !ok {
			t.Fatalf("sidecarMTLSHTTP transport is %T, want *http.Transport", a.sidecarMTLSHTTP.Transport)
		}
		if tr.MaxIdleConns != tc.wantMaxIdle {
			t.Errorf("MaxIdleConns(pushers=%d) = %d, want %d", a.SidecarPushers, tr.MaxIdleConns, tc.wantMaxIdle)
		}
	}
}

func TestSidecarQueueHighPriorityJumpsAheadOfBackgroundAndHandlesLifecycle(t *testing.T) {
	t.Parallel()
	reg := prometheus.NewRegistry()
	metrics := newSidecarMetrics(reg)
	q := newSidecarQueue(16, metrics) // bgLimit = 12, reserved = 4

	const bgCount = 600
	const hiCount = 5
	targets := make([]worker.SidecarTarget, 0, bgCount+hiCount)
	for i := range bgCount {
		targets = append(targets, worker.SidecarTarget{
			Workspace: fmt.Sprintf("ws-bg-%04d", i),
			Container: fmt.Sprintf("c-bg-%04d", i),
			Starting:  false,
		})
	}
	for i := range hiCount {
		targets = append(targets, worker.SidecarTarget{
			Workspace: fmt.Sprintf("ws-hi-%02d", i),
			Container: fmt.Sprintf("c-hi-%02d", i),
			Starting:  true,
		})
	}
	q.enqueue(targets, func(worker.SidecarTarget) bool { return true })

	if got := gatherMetricValue(t, reg, "idekube_agent_sidecar_queue_depth", map[string]string{"priority": "starting"}); got != hiCount {
		t.Fatalf("starting queue depth = %v, want %d", got, hiCount)
	}
	if got := gatherMetricValue(t, reg, "idekube_agent_sidecar_queue_depth", map[string]string{"priority": "steady"}); got != bgCount {
		t.Fatalf("steady queue depth = %v, want %d", got, bgCount)
	}

	now := time.Now()
	// First hiCount pops MUST all be Starting targets, jumping ahead of all 600 background targets.
	var hiPopped []worker.SidecarTarget
	for i := range hiCount {
		tgt, wait, ok := q.pop(now)
		if !ok || wait != 0 {
			t.Fatalf("pop %d = (%+v, %v, %v), want ready starting target", i, tgt, wait, ok)
		}
		if !tgt.Starting {
			t.Fatalf("pop %d returned steady target %q before starting queue drained", i, tgt.Workspace)
		}
		hiPopped = append(hiPopped, tgt)
	}
	for _, tgt := range hiPopped {
		q.done(tgt, nil, now)
	}

	// Next pops may claim at most bgLimit (12) concurrent steady targets.
	var bgInFlight []worker.SidecarTarget
	bgInFlightIDs := make(map[string]bool, 12)
	for i := range 12 {
		tgt, wait, ok := q.pop(now)
		if !ok || wait != 0 || tgt.Starting {
			t.Fatalf("bg pop %d = (%+v, %v, %v), want steady target", i, tgt, wait, ok)
		}
		bgInFlight = append(bgInFlight, tgt)
		bgInFlightIDs[tgt.Workspace] = true
	}
	// 13th steady pop MUST be refused while 12 background pushes are in flight.
	if tgt, wait, ok := q.pop(now); ok || wait != 0 {
		t.Fatalf("13th steady pop while bgLimit full = (%+v, %v, %v), want (zero, 0, false)", tgt, wait, ok)
	}

	// Enqueueing a newly starting pod (and promoting an existing queued steady pod
	// that is not currently in flight) MUST pop immediately even while all 12
	// background slots are occupied.
	promoteIdx := -1
	for i := range bgCount {
		if !bgInFlightIDs[targets[i].Workspace] {
			promoteIdx = i
			break
		}
	}
	if promoteIdx < 0 {
		t.Fatal("failed to find queued non-in-flight background target to promote")
	}
	promoted := targets[promoteIdx]
	promoted.Starting = true
	targets[promoteIdx] = promoted
	targets = append(targets, worker.SidecarTarget{
		Workspace: "ws-urgent",
		Container: "c-urgent",
		Starting:  true,
	})
	q.enqueue(targets, func(tgt worker.SidecarTarget) bool {
		return tgt.Workspace == "ws-urgent" || tgt.Workspace == promoted.Workspace || strings.HasPrefix(tgt.Workspace, "ws-bg-")
	})

	urgentSeen := map[string]bool{}
	for range 2 {
		tgt, wait, ok := q.pop(now)
		if !ok || wait != 0 || !tgt.Starting {
			t.Fatalf("expected immediate starting pop while bg slots full, got (%+v, %v, %v)", tgt, wait, ok)
		}
		urgentSeen[tgt.Workspace] = true
		q.done(tgt, nil, now)
	}
	if !urgentSeen["ws-urgent"] || !urgentSeen[promoted.Workspace] {
		t.Fatalf("expected ws-urgent and promoted %s, got %v", promoted.Workspace, urgentSeen)
	}

	// Failing a target backs it off; replacing its container clears backoff immediately.
	failed := bgInFlight[0]
	q.done(failed, errors.New("dial timeout"), now)
	for _, tgt := range bgInFlight[1:] {
		q.done(tgt, nil, now)
	}
	// Clear remaining steady targets except the failed one to test backoff directly.
	q.enqueue([]worker.SidecarTarget{failed}, func(worker.SidecarTarget) bool { return true })
	if tgt, wait, ok := q.pop(now.Add(100 * time.Millisecond)); ok || wait <= 0 {
		t.Fatalf("backed-off target pop = (%+v, %v, %v), want (zero, >0, false)", tgt, wait, ok)
	}
	// Replacing container ID resets retry backoff immediately.
	restarted := failed
	restarted.Container = "c-restarted"
	restarted.Starting = true
	q.enqueue([]worker.SidecarTarget{restarted}, func(worker.SidecarTarget) bool { return true })
	if tgt, wait, ok := q.pop(now.Add(100 * time.Millisecond)); !ok || wait != 0 || tgt.Container != "c-restarted" || !tgt.Starting {
		t.Fatalf("restarted container pop = (%+v, %v, %v), want immediate c-restarted", tgt, wait, ok)
	}
	q.done(restarted, nil, now.Add(100*time.Millisecond))

	// Stopping all pods clears both tiers, retries, and drops queue depth to 0.
	q.enqueue(nil, func(worker.SidecarTarget) bool { return true })
	if got := gatherMetricValue(t, reg, "idekube_agent_sidecar_queue_depth", map[string]string{"priority": "starting"}); got != 0 {
		t.Fatalf("starting queue depth after stop = %v, want 0", got)
	}
	if got := gatherMetricValue(t, reg, "idekube_agent_sidecar_queue_depth", map[string]string{"priority": "steady"}); got != 0 {
		t.Fatalf("steady queue depth after stop = %v, want 0", got)
	}
}

func TestSidecarReservedStartupSlotsAreNotStarvedByBlockedBackgroundPods(t *testing.T) {
	t.Parallel()
	const (
		totalPushers = 16
		wantBgLimit  = 12 // sidecarBgLimit(16) == 12, reserving 4 slots strictly for Starting
		bgTargets    = 24
		startTargets = 4
	)

	var (
		bgInFlight    atomic.Int32
		maxBgInFlight atomic.Int32
		bgBlocked     = make(chan struct{}, bgTargets)
	)
	hanging := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		cur := bgInFlight.Add(1)
		for {
			prev := maxBgInFlight.Load()
			if cur <= prev || maxBgInFlight.CompareAndSwap(prev, cur) {
				break
			}
		}
		defer bgInFlight.Add(-1)
		select {
		case bgBlocked <- struct{}{}:
		default:
		}
		<-r.Context().Done()
	}))
	t.Cleanup(hanging.Close)

	pushedStarting := make(chan string, startTargets*2)
	fast := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pushedStarting <- r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`{"revision":1}`))
	}))
	t.Cleanup(fast.Close)

	var targets []worker.SidecarTarget
	hangAddr := strings.TrimPrefix(hanging.URL, "http://")
	for i := range bgTargets {
		targets = append(targets, worker.SidecarTarget{
			Workspace: fmt.Sprintf("ws-bg-%02d", i),
			Container: fmt.Sprintf("c-bg-%02d", i),
			Address:   hangAddr,
			Token:     fmt.Sprintf("tok-bg-%02d", i),
			Starting:  false,
		})
	}

	reg := prometheus.NewRegistry()
	cluster := &poolCluster{targets: targets}
	a := New(Options{
		Cluster:        cluster,
		SidecarPushers: totalPushers,
		Metrics:        reg,
		Log:            slog.New(slog.DiscardHandler),
	})
	a.leading.Store(true)

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		a.pushToSidecars(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})

	// Fill every background slot with hanging steady pods.
	a.residecar <- struct{}{}
	deadline := time.After(2 * time.Second)
	for range wantBgLimit {
		select {
		case <-bgBlocked:
		case <-deadline:
			t.Fatalf("only %d/%d background slots entered in-flight", bgInFlight.Load(), wantBgLimit)
		}
	}
	// Briefly verify background concurrency stays capped at wantBgLimit (never consumes reserved slots).
	time.Sleep(40 * time.Millisecond)
	if got := maxBgInFlight.Load(); got > wantBgLimit {
		t.Fatalf("max concurrent background pushes = %d, exceeded bgLimit=%d", got, wantBgLimit)
	}

	// Now introduce startTargets newly starting pods while ALL 12 background slots are hung.
	fastAddr := strings.TrimPrefix(fast.URL, "http://")
	cluster.mu.Lock()
	for i := range startTargets {
		cluster.targets = append(cluster.targets, worker.SidecarTarget{
			Workspace: fmt.Sprintf("ws-start-%02d", i),
			Container: fmt.Sprintf("c-start-%02d", i),
			Address:   fastAddr,
			Token:     fmt.Sprintf("tok-start-%02d", i),
			Starting:  true,
		})
	}
	cluster.mu.Unlock()

	began := time.Now()
	a.residecar <- struct{}{}
	for i := range startTargets {
		select {
		case <-pushedStarting:
		case <-time.After(100 * time.Millisecond):
			t.Fatalf("only %d/%d starting pods pushed within 100ms while background slots hung (elapsed %v)", i, startTargets, time.Since(began))
		}
	}
	if elapsed := time.Since(began); elapsed >= 100*time.Millisecond {
		t.Fatalf("starting pods took %v (>= 100ms) while background slots hung", elapsed)
	}

	// Verify starting push metrics recorded cleanly and background concurrency remained capped.
	deadlineMetrics := time.Now().Add(time.Second)
	for time.Now().Before(deadlineMetrics) {
		if gatherMetricValue(t, reg, "idekube_agent_sidecar_pushes_total", map[string]string{"priority": "starting", "result": "ok"}) == startTargets {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := gatherMetricValue(t, reg, "idekube_agent_sidecar_pushes_total", map[string]string{"priority": "starting", "result": "ok"}); got != startTargets {
		t.Fatalf("starting ok metric = %v, want %d", got, startTargets)
	}
	if got := maxBgInFlight.Load(); got > wantBgLimit {
		t.Fatalf("max concurrent background pushes = %d, exceeded bgLimit=%d", got, wantBgLimit)
	}
}

func TestSidecarBackgroundProbeUsesTighterTimeoutThanStarting(t *testing.T) {
	t.Parallel()
	reg := prometheus.NewRegistry()
	a := New(Options{Cluster: &noopCluster{}, Metrics: reg, Log: slog.New(slog.DiscardHandler)})

	if got := a.sidecarProbeTimeout(false); got != 3*time.Second {
		t.Fatalf("default steady probe timeout = %v, want 3s", got)
	}
	if got := a.sidecarProbeTimeout(true); got != 5*time.Second {
		t.Fatalf("default starting probe timeout = %v, want 5s", got)
	}

	// Verify live enforcement: a slow /revision (300ms) fails the tighter steady
	// timeout (120ms) while succeeding for Starting (full sidecarCallTimeout 5s).
	a.sidecarBgProbeTimeout = 120 * time.Millisecond
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(300 * time.Millisecond):
			_, _ = w.Write([]byte(`{"revision":1}`))
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(slow.Close)
	addr := strings.TrimPrefix(slow.URL, "http://")

	bgStart := time.Now()
	err := a.pushTo(t.Context(), worker.SidecarTarget{
		Workspace: "ws-slow-bg", Container: "c-bg", Address: addr, Token: "tok", Starting: false,
	})
	if err == nil {
		t.Fatal("steady pushTo succeeded despite exceeding tighter bgProbeTimeout")
	}
	if elapsed := time.Since(bgStart); elapsed >= 300*time.Millisecond {
		t.Fatalf("steady pushTo took %v, expected abort near 120ms", elapsed)
	}

	if err := a.pushTo(t.Context(), worker.SidecarTarget{
		Workspace: "ws-slow-start", Container: "c-start", Address: addr, Token: "tok", Starting: true,
	}); err != nil {
		t.Fatalf("starting pushTo failed despite full sidecarCallTimeout: %v", err)
	}
}

func TestSidecarCustomPushersRunsConfiguredConcurrency(t *testing.T) {
	t.Parallel()
	const customPushers = 8
	var (
		inFlight atomic.Int32
		reached  = make(chan struct{})
		release  = make(chan struct{})
		once     sync.Once
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if inFlight.Add(1) == customPushers {
			once.Do(func() { close(reached) })
		}
		defer inFlight.Add(-1)
		select {
		case <-release:
		case <-r.Context().Done():
		}
		_, _ = w.Write([]byte(`{"revision":1}`))
	}))
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
		srv.Close()
	})

	addr := strings.TrimPrefix(srv.URL, "http://")
	targets := make([]worker.SidecarTarget, customPushers)
	for i := range customPushers {
		targets[i] = worker.SidecarTarget{
			Workspace: fmt.Sprintf("ws-conc-%d", i),
			Container: fmt.Sprintf("c-conc-%d", i),
			Address:   addr,
			Token:     "tok",
			Starting:  true,
		}
	}
	a := New(Options{Cluster: &poolCluster{targets: targets}, SidecarPushers: customPushers, Log: slog.New(slog.DiscardHandler)})
	a.leading.Store(true)

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		a.pushToSidecars(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})

	a.residecar <- struct{}{}
	select {
	case <-reached:
	case <-time.After(2 * time.Second):
		t.Fatalf("concurrency only reached %d, want %d", inFlight.Load(), customPushers)
	}
	close(release)
}

func TestSidecarMetricsBoundedCardinalityAndErrorCounting(t *testing.T) {
	t.Parallel()
	reg := prometheus.NewRegistry()
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	t.Cleanup(bad.Close)

	targets := []worker.SidecarTarget{
		{Workspace: "ws-err-steady", Container: "c-1", Address: strings.TrimPrefix(bad.URL, "http://"), Token: "tok", Starting: false},
	}
	a := New(Options{Cluster: &poolCluster{targets: targets}, SidecarPushers: 4, Metrics: reg, Log: slog.New(slog.DiscardHandler)})
	a.leading.Store(true)

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		a.pushToSidecars(ctx)
	}()

	a.residecar <- struct{}{}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if gatherMetricValue(t, reg, "idekube_agent_sidecar_pushes_total", map[string]string{"priority": "steady", "result": "error"}) >= 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := gatherMetricValue(t, reg, "idekube_agent_sidecar_pushes_total", map[string]string{"priority": "steady", "result": "error"}); got < 1 {
		t.Fatalf("steady error pushes = %v, want >= 1", got)
	}

	// Verify exact bounded label sets across all gathered agent sidecar metrics.
	families, err := reg.Gather()
	if err != nil {
		t.Fatalf("gather: %v", err)
	}
	totalSeries := 0
	for _, f := range families {
		switch f.GetName() {
		case "idekube_agent_sidecar_pushes_total":
			if len(f.GetMetric()) != 4 {
				t.Fatalf("pushes_total series = %d, want 4", len(f.GetMetric()))
			}
			totalSeries += len(f.GetMetric())
		case "idekube_agent_sidecar_queue_depth":
			if len(f.GetMetric()) != 2 {
				t.Fatalf("queue_depth series = %d, want 2", len(f.GetMetric()))
			}
			totalSeries += len(f.GetMetric())
		}
	}
	if totalSeries != 6 {
		t.Fatalf("sidecar metric series = %d, want 6", totalSeries)
	}

	// Demoting from leader clears pending queue depth back to 0.
	a.leading.Store(false)
	a.residecar <- struct{}{}
	deadline2 := time.Now().Add(time.Second)
	for time.Now().Before(deadline2) {
		if gatherMetricValue(t, reg, "idekube_agent_sidecar_queue_depth", map[string]string{"priority": "steady"}) == 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := gatherMetricValue(t, reg, "idekube_agent_sidecar_queue_depth", map[string]string{"priority": "steady"}); got != 0 {
		t.Fatalf("steady queue depth after demotion = %v, want 0", got)
	}

	cancel()
	<-done
}

func TestSidecarConcurrentResidecarDoesNotDoublePush(t *testing.T) {
	t.Parallel()
	reg := prometheus.NewRegistry()
	var (
		hits        atomic.Int32
		entered     = make(chan struct{}, 2)
		release     = make(chan struct{})
		releaseOnce sync.Once
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := hits.Add(1)
		if n == 1 {
			entered <- struct{}{}
			select {
			case <-release:
			case <-r.Context().Done():
			}
		}
		_, _ = w.Write([]byte(`{"revision":2}`))
	}))
	t.Cleanup(func() {
		releaseOnce.Do(func() { close(release) })
		srv.Close()
	})

	cluster := &poolCluster{targets: []worker.SidecarTarget{{
		Workspace: "ws-burst",
		Container: "c-1",
		Address:   strings.TrimPrefix(srv.URL, "http://"),
		Token:     "tok",
		Starting:  true,
	}}}
	a := New(Options{Cluster: cluster, SidecarPushers: 4, Metrics: reg, Log: slog.New(slog.DiscardHandler)})
	a.leading.Store(true)

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		a.pushToSidecars(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})

	a.residecar <- struct{}{}
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for initial push to enter")
	}

	// Trigger multiple concurrent residecar signals while push #1 is in flight.
	for range 3 {
		a.residecar <- struct{}{}
		time.Sleep(15 * time.Millisecond)
	}
	releaseOnce.Do(func() { close(release) })

	// Wait for push #1 to record and confirm no redundant second push happens.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if gatherMetricValue(t, reg, "idekube_agent_sidecar_pushes_total", map[string]string{"priority": "starting", "result": "ok"}) == 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(80 * time.Millisecond)
	if got := hits.Load(); got != 1 {
		t.Fatalf("sidecar received %d requests after concurrent residecar, want 1", got)
	}
	if got := gatherMetricValue(t, reg, "idekube_agent_sidecar_pushes_total", map[string]string{"priority": "starting", "result": "ok"}); got != 1 {
		t.Fatalf("starting ok metric = %v, want 1", got)
	}
}

func TestSidecarPutStaleRevisionBacksOffAndCountsError(t *testing.T) {
	t.Parallel()
	reg := prometheus.NewRegistry()
	var (
		getHits atomic.Int32
		putHits atomic.Int32
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			getHits.Add(1)
			_, _ = w.Write([]byte(`{"revision":1}`))
		case http.MethodPut:
			putHits.Add(1)
			// Return HTTP 200 with a stale revision below cfg.Revision (5).
			_, _ = w.Write([]byte(`{"revision":1}`))
		default:
			http.Error(w, "method", http.StatusMethodNotAllowed)
		}
	}))
	t.Cleanup(srv.Close)

	target := worker.SidecarTarget{
		Workspace:   "ws-stale-rev",
		Container:   "c-1",
		Address:     strings.TrimPrefix(srv.URL, "http://"),
		Token:       "tok",
		AccessToken: "acc",
		Starting:    true,
	}
	a := New(Options{
		Cluster:        &poolCluster{targets: []worker.SidecarTarget{target}},
		SidecarPushers: 4,
		Metrics:        reg,
		Log:            slog.New(slog.DiscardHandler),
	})
	a.leading.Store(true)
	var wantRev atomic.Int64
	wantRev.Store(5)
	attachMockControlPlane(t, a, &wantRev)
	a.revisions.update(map[string]int64{target.Workspace: 5})

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		a.pushToSidecars(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})

	a.residecar <- struct{}{}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if gatherMetricValue(t, reg, "idekube_agent_sidecar_pushes_total", map[string]string{"priority": "starting", "result": "error"}) >= 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := gatherMetricValue(t, reg, "idekube_agent_sidecar_pushes_total", map[string]string{"priority": "starting", "result": "error"}); got != 1 {
		t.Fatalf("starting error pushes = %v, want 1", got)
	}
	if got := gatherMetricValue(t, reg, "idekube_agent_sidecar_pushes_total", map[string]string{"priority": "starting", "result": "ok"}); got != 0 {
		t.Fatalf("starting ok pushes = %v, want 0", got)
	}

	// Rapid residecar nudges during the initial 2s retry backoff must NOT storm PUT /config.
	for range 5 {
		a.residecar <- struct{}{}
		time.Sleep(25 * time.Millisecond)
	}
	if got := putHits.Load(); got != 1 {
		t.Fatalf("PUT /config calls during backoff = %d, want 1", got)
	}
	if got := getHits.Load(); got != 1 {
		t.Fatalf("GET /revision calls during backoff = %d, want 1", got)
	}
	a.mu.Lock()
	_, remembered := a.pushed[target.Workspace]
	a.mu.Unlock()
	if remembered {
		t.Fatal("stale revision was erroneously recorded in a.pushed")
	}
}
