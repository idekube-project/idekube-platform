package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/worker"
)

type incrementalCluster struct {
	noopCluster
	mu           sync.RWMutex
	targets      map[string]worker.SidecarTarget
	peers        []string
	peersSynced  bool
	onPeerChange func()

	fullScans  atomic.Int64
	lookups    atomic.Int64
	lookupByID sync.Map // workspaceID -> *atomic.Int64
	fullScanCh chan struct{}
	lookupCh   chan string
}

func newIncrementalCluster(peers []string) *incrementalCluster {
	return &incrementalCluster{
		targets:     map[string]worker.SidecarTarget{},
		peers:       slices.Clone(peers),
		peersSynced: true,
		fullScanCh:  make(chan struct{}, 64),
		lookupCh:    make(chan string, 256),
	}
}

func (c *incrementalCluster) Watched() bool { return true }

func (c *incrementalCluster) setTarget(t worker.SidecarTarget) {
	c.mu.Lock()
	c.targets[t.Workspace] = t
	c.mu.Unlock()
}

func (c *incrementalCluster) deleteTarget(id string) {
	c.mu.Lock()
	delete(c.targets, id)
	c.mu.Unlock()
}

func (c *incrementalCluster) setPeers(peers []string) {
	c.mu.Lock()
	c.peers = slices.Clone(peers)
	cb := c.onPeerChange
	c.mu.Unlock()
	if cb != nil {
		cb()
	}
}

func (c *incrementalCluster) OnSidecarPeersChanged(fn func()) {
	c.mu.Lock()
	c.onPeerChange = fn
	c.mu.Unlock()
}

func (c *incrementalCluster) SidecarPeers() ([]string, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return slices.Clone(c.peers), c.peersSynced
}

func (c *incrementalCluster) Sidecars() ([]worker.SidecarTarget, error) {
	c.fullScans.Add(1)
	select {
	case c.fullScanCh <- struct{}{}:
	default:
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]worker.SidecarTarget, 0, len(c.targets))
	for _, t := range c.targets {
		out = append(out, t)
	}
	return out, nil
}

func (c *incrementalCluster) Sidecar(workspaceID string) (worker.SidecarTarget, bool, error) {
	c.lookups.Add(1)
	v, _ := c.lookupByID.LoadOrStore(workspaceID, &atomic.Int64{})
	v.(*atomic.Int64).Add(1)
	select {
	case c.lookupCh <- workspaceID:
	default:
	}
	c.mu.RLock()
	t, ok := c.targets[workspaceID]
	c.mu.RUnlock()
	return t, ok, nil
}

func (c *incrementalCluster) lookupsFor(id string) int64 {
	v, ok := c.lookupByID.Load(id)
	if !ok {
		return 0
	}
	return v.(*atomic.Int64).Load()
}

func findWorkspaceForOwner(owner string, peers []string, start int) string {
	for i := start; ; i++ {
		id := fmt.Sprintf("ws-shard-%05d", i)
		if sidecarOwner(id, peers) == owner {
			return id
		}
	}
}

func TestSidecarIncrementalSkipsFullScanAndNonOwnedLookups(t *testing.T) {
	t.Parallel()
	peers := []string{"uid-a", "uid-b"}
	fleet := newMockSidecarFleet(t)
	cluster := newIncrementalCluster(peers)

	ownedInit := findWorkspaceForOwner("uid-a", peers, 0)
	ownedNew := findWorkspaceForOwner("uid-a", peers, 100)
	foreign1 := findWorkspaceForOwner("uid-b", peers, 200)
	foreign2 := findWorkspaceForOwner("uid-b", peers, 300)

	cluster.setTarget(worker.SidecarTarget{
		Workspace: ownedInit, Container: "c-init", Address: fleet.address,
		Token: "tok-" + ownedInit, AccessToken: "acc-" + ownedInit, Starting: false,
	})
	cluster.setTarget(worker.SidecarTarget{
		Workspace: foreign1, Container: "c-f1", Address: fleet.address,
		Token: "tok-" + foreign1, AccessToken: "acc-" + foreign1, Starting: false,
	})

	var wantRev atomic.Int64
	wantRev.Store(1)

	reg := prometheus.NewRegistry()
	a := New(Options{
		Cluster:        cluster,
		Instance:       "uid-a",
		Peers:          "agents-headless:9091",
		SidecarPushers: 8,
		Metrics:        reg,
		Log:            slog.New(slog.DiscardHandler),
	})
	a.leading.Store(true)
	attachMockControlPlane(t, a, &wantRev)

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

	// Initial full sweep discovers ownedInit and pushes it to rev 1.
	select {
	case <-cluster.fullScanCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for initial full sweep")
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		revs, _ := fleet.snapshot()
		if revs[ownedInit] == 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if revs, _ := fleet.snapshot(); revs[ownedInit] != 1 {
		t.Fatalf("ownedInit rev = %d, want 1", revs[ownedInit])
	}
	initialScans := cluster.fullScans.Load()
	if initialScans != 1 {
		t.Fatalf("initial fullScans = %d, want 1", initialScans)
	}

	// 1. Foreign workspace Watch event MUST skip both Sidecars() and Sidecar(id).
	cluster.setTarget(worker.SidecarTarget{
		Workspace: foreign2, Container: "c-f2", Address: fleet.address,
		Token: "tok-" + foreign2, AccessToken: "acc-" + foreign2, Starting: true,
	})
	for range 10 {
		a.note(worker.Ref(worker.Workspace, foreign1))
		a.note(worker.Ref(worker.Workspace, foreign2))
	}
	time.Sleep(60 * time.Millisecond)
	if got := cluster.fullScans.Load(); got != initialScans {
		t.Fatalf("foreign Watch events triggered full scan: fullScans=%d, want %d", got, initialScans)
	}
	if got := cluster.lookups.Load(); got != 0 {
		t.Fatalf("foreign Watch events called Sidecar(id) %d times, want 0", got)
	}

	// 2. Owned newly starting workspace Watch event uses O(1) Sidecar(id) with zero full scan.
	cluster.setTarget(worker.SidecarTarget{
		Workspace: ownedNew, Container: "c-new", Address: fleet.address,
		Token: "tok-" + ownedNew, AccessToken: "acc-" + ownedNew, Starting: true,
	})
	began := time.Now()
	a.note(worker.Ref(worker.Workspace, ownedNew))
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		revs, _ := fleet.snapshot()
		if revs[ownedNew] == 1 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if elapsed := time.Since(began); elapsed > 500*time.Millisecond {
		t.Fatalf("incremental starting push took %v", elapsed)
	}
	if revs, _ := fleet.snapshot(); revs[ownedNew] != 1 {
		t.Fatalf("ownedNew rev = %d, want 1", revs[ownedNew])
	}
	if got := cluster.fullScans.Load(); got != initialScans {
		t.Fatalf("owned Watch event triggered full scan: fullScans=%d, want %d", got, initialScans)
	}
	if got := cluster.lookupsFor(ownedNew); got != 1 {
		t.Fatalf("Sidecar(%s) calls = %d, want 1", ownedNew, got)
	}

	// 3. Frame_Revisions changing 1 owned workspace out of 100 uses O(1) lookup, ZERO full scan.
	ready := make(chan struct{})
	close(ready)
	baseRevs := make(map[string]int64, 100)
	baseRevs[ownedInit] = 1
	baseRevs[ownedNew] = 1
	baseRevs[foreign1] = 1
	baseRevs[foreign2] = 1
	for i := range 96 {
		baseRevs[fmt.Sprintf("ws-steady-%03d", i)] = 1
	}
	// Seed initial revision map.
	if _, err := a.answer(t.Context(), ready, &workerv1.Frame{Body: &workerv1.Frame_Revisions{
		Revisions: &workerv1.Revisions{Workspaces: baseRevs},
	}}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	if got := cluster.fullScans.Load(); got != initialScans {
		t.Fatalf("small initial Frame_Revisions triggered full scan: %d", got)
	}
	lookupsBefore := cluster.lookups.Load()

	// Identical Frame_Revisions (zero diffs) must do zero lookups and zero full scans.
	sameRevs := make(map[string]int64, len(baseRevs))
	for k, v := range baseRevs {
		sameRevs[k] = v
	}
	if _, err := a.answer(t.Context(), ready, &workerv1.Frame{Body: &workerv1.Frame_Revisions{
		Revisions: &workerv1.Revisions{Workspaces: sameRevs},
	}}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	if got := cluster.lookups.Load(); got != lookupsBefore {
		t.Fatalf("identical Frame_Revisions caused %d lookups, want 0", got-lookupsBefore)
	}

	// Bump ONLY foreign1 -> zero lookups, zero full scans.
	foreignBump := make(map[string]int64, len(baseRevs))
	for k, v := range baseRevs {
		foreignBump[k] = v
	}
	foreignBump[foreign1] = 2
	if _, err := a.answer(t.Context(), ready, &workerv1.Frame{Body: &workerv1.Frame_Revisions{
		Revisions: &workerv1.Revisions{Workspaces: foreignBump},
	}}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	if got := cluster.lookups.Load(); got != lookupsBefore {
		t.Fatalf("foreign-only Frame_Revisions caused %d lookups, want 0", got-lookupsBefore)
	}
	if got := cluster.fullScans.Load(); got != initialScans {
		t.Fatalf("foreign-only Frame_Revisions caused full scan")
	}

	// Bump ONLY ownedInit to revision 2 -> single O(1) lookup, pushes rev 2, zero full scans.
	wantRev.Store(2)
	ownedBump := make(map[string]int64, len(foreignBump))
	for k, v := range foreignBump {
		ownedBump[k] = v
	}
	ownedBump[ownedInit] = 2
	if _, err := a.answer(t.Context(), ready, &workerv1.Frame{Body: &workerv1.Frame_Revisions{
		Revisions: &workerv1.Revisions{Workspaces: ownedBump},
	}}); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		revs, _ := fleet.snapshot()
		if revs[ownedInit] == 2 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if revs, _ := fleet.snapshot(); revs[ownedInit] != 2 {
		t.Fatalf("ownedInit rev after Frame_Revisions = %d, want 2", revs[ownedInit])
	}
	if got := cluster.lookups.Load() - lookupsBefore; got != 1 {
		t.Fatalf("single-workspace Frame_Revisions caused %d lookups, want 1", got)
	}
	if got := cluster.fullScans.Load(); got != initialScans {
		t.Fatalf("single-workspace Frame_Revisions triggered full scan: %d", got)
	}
}

func TestSidecarIncrementalDeletePrunesQueueAndPushed(t *testing.T) {
	t.Parallel()
	fleet := newMockSidecarFleet(t)
	badSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
	}))
	t.Cleanup(badSrv.Close)

	cluster := newIncrementalCluster([]string{"uid-a"})
	var wantRev atomic.Int64
	wantRev.Store(1)

	reg := prometheus.NewRegistry()
	a := New(Options{
		Cluster:        cluster,
		Instance:       "uid-a",
		Peers:          "agents-headless:9091",
		SidecarPushers: 4,
		Metrics:        reg,
		Log:            slog.New(slog.DiscardHandler),
	})
	a.leading.Store(true)
	attachMockControlPlane(t, a, &wantRev)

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

	// Wait for initial empty full sweep.
	select {
	case <-cluster.fullScanCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for initial sweep")
	}

	// Add one healthy pod and one failing pod via incremental Watch events.
	cluster.setTarget(worker.SidecarTarget{
		Workspace: "ws-ok", Container: "c-ok", Address: fleet.address,
		Token: "tok-ws-ok", AccessToken: "acc-ws-ok", Starting: true,
	})
	cluster.setTarget(worker.SidecarTarget{
		Workspace: "ws-fail", Container: "c-fail", Address: strings.TrimPrefix(badSrv.URL, "http://"),
		Token: "tok-ws-fail", AccessToken: "acc-ws-fail", Starting: true,
	})
	a.note(worker.Ref(worker.Workspace, "ws-ok"), worker.Ref(worker.Workspace, "ws-fail"))

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		a.mu.Lock()
		_, okPushed := a.pushed["ws-ok"]
		a.mu.Unlock()
		errCount := gatherMetricValue(t, reg, "idekube_agent_sidecar_pushes_total", map[string]string{"priority": "starting", "result": "error"})
		depth := gatherMetricValue(t, reg, "idekube_agent_sidecar_queue_depth", map[string]string{"priority": "starting"})
		if okPushed && errCount >= 1 && depth == 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if depth := gatherMetricValue(t, reg, "idekube_agent_sidecar_queue_depth", map[string]string{"priority": "starting"}); depth != 1 {
		t.Fatalf("starting queue depth with backed-off ws-fail = %v, want 1", depth)
	}

	// Delete both pods and notify incrementally: both must be pruned from queue + a.pushed with zero full scans.
	cluster.deleteTarget("ws-ok")
	cluster.deleteTarget("ws-fail")
	a.note(worker.Ref(worker.Workspace, "ws-ok"))
	a.note(worker.Ref(worker.Workspace, "ws-fail"))

	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		a.mu.Lock()
		_, stillPushed := a.pushed["ws-ok"]
		a.mu.Unlock()
		depth := gatherMetricValue(t, reg, "idekube_agent_sidecar_queue_depth", map[string]string{"priority": "starting"})
		if !stillPushed && depth == 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	a.mu.Lock()
	_, stillPushed := a.pushed["ws-ok"]
	a.mu.Unlock()
	if stillPushed {
		t.Fatal("deleted ws-ok was not pruned from a.pushed")
	}
	if depth := gatherMetricValue(t, reg, "idekube_agent_sidecar_queue_depth", map[string]string{"priority": "starting"}); depth != 0 {
		t.Fatalf("starting queue depth after deleting ws-fail = %v, want 0", depth)
	}
	if scans := cluster.fullScans.Load(); scans != 1 {
		t.Fatalf("fullScans = %d, want 1 (delete cleanup must stay incremental)", scans)
	}
}

func TestSidecarIncrementalRetryBackoffAndContainerRestart(t *testing.T) {
	t.Parallel()
	var (
		failMode atomic.Bool
		hits     atomic.Int32
	)
	failMode.Store(true)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		if failMode.Load() {
			http.Error(w, "not ready", http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte(`{"revision":1}`))
	}))
	t.Cleanup(srv.Close)

	cluster := newIncrementalCluster([]string{"uid-a"})
	reg := prometheus.NewRegistry()
	a := New(Options{
		Cluster:        cluster,
		Instance:       "uid-a",
		Peers:          "agents-headless:9091",
		SidecarPushers: 4,
		Metrics:        reg,
		Log:            slog.New(slog.DiscardHandler),
	})
	a.leading.Store(true)
	var wantRev atomic.Int64
	wantRev.Store(1)
	attachMockControlPlane(t, a, &wantRev)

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

	select {
	case <-cluster.fullScanCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for initial sweep")
	}

	// Introduce ws-retry solely via the incremental path.
	addr := strings.TrimPrefix(srv.URL, "http://")
	cluster.setTarget(worker.SidecarTarget{
		Workspace: "ws-retry", Container: "c-1", Address: addr, Token: "tok", AccessToken: "acc", Starting: true,
	})
	a.note(worker.Ref(worker.Workspace, "ws-retry"))

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if gatherMetricValue(t, reg, "idekube_agent_sidecar_pushes_total", map[string]string{"priority": "starting", "result": "error"}) >= 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := hits.Load(); got != 1 {
		t.Fatalf("initial failed attempts = %d, want 1", got)
	}
	// Target must still be queued (proving q.active was populated by incremental applyDelta).
	if depth := gatherMetricValue(t, reg, "idekube_agent_sidecar_queue_depth", map[string]string{"priority": "starting"}); depth != 1 {
		t.Fatalf("queue depth after incremental failure = %v, want 1 (q.active missing?)", depth)
	}

	// Repeated Watch nudges for the same container during 2s backoff must NOT storm the sidecar.
	for range 5 {
		a.note(worker.Ref(worker.Workspace, "ws-retry"))
		time.Sleep(20 * time.Millisecond)
	}
	if got := hits.Load(); got != 1 {
		t.Fatalf("hits during retry backoff = %d, want 1", got)
	}

	// Container restart (ContainerID changes c-1 -> c-2) must clear backoff and push immediately!
	failMode.Store(false)
	cluster.setTarget(worker.SidecarTarget{
		Workspace: "ws-retry", Container: "c-2", Address: addr, Token: "tok", AccessToken: "acc", Starting: true,
	})
	began := time.Now()
	a.note(worker.Ref(worker.Workspace, "ws-retry"))
	deadline = time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if gatherMetricValue(t, reg, "idekube_agent_sidecar_pushes_total", map[string]string{"priority": "starting", "result": "ok"}) == 1 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if got := gatherMetricValue(t, reg, "idekube_agent_sidecar_pushes_total", map[string]string{"priority": "starting", "result": "ok"}); got != 1 {
		t.Fatalf("restarted container did not clear backoff immediately (elapsed %v)", time.Since(began))
	}
	if scans := cluster.fullScans.Load(); scans != 1 {
		t.Fatalf("fullScans = %d, want 1", scans)
	}
}

func TestSidecarDirtyOverflowAndPeerChangeTriggerFullSweep(t *testing.T) {
	t.Parallel()

	t.Run("dirty_set_overflow_falls_back_to_full_scan", func(t *testing.T) {
		t.Parallel()
		cluster := newIncrementalCluster([]string{"uid-a"})
		a := New(Options{
			Cluster:        cluster,
			Instance:       "uid-a",
			Peers:          "agents-headless:9091",
			SidecarPushers: 4,
			Log:            slog.New(slog.DiscardHandler),
		})
		a.leading.Store(true)
		a.sidecarFullDebounce = 20 * time.Millisecond
		var wantRev atomic.Int64
		wantRev.Store(1)
		attachMockControlPlane(t, a, &wantRev)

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

		select {
		case <-cluster.fullScanCh:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for initial sweep")
		}
		time.Sleep(30 * time.Millisecond) // past debounce window

		// Queue maxDirtySidecars+1 distinct IDs in one batch -> must overflow to full Sidecars() scan.
		objs := make([]*workerv1.Object, maxDirtySidecars+1)
		for i := range objs {
			objs[i] = worker.Ref(worker.Workspace, fmt.Sprintf("ws-ovf-%04d", i))
		}
		a.note(objs...)

		select {
		case <-cluster.fullScanCh:
		case <-time.After(2 * time.Second):
			t.Fatal("dirty-set overflow did not fall back to full Sidecars() scan")
		}
		if lookups := cluster.lookups.Load(); lookups != 0 {
			t.Fatalf("overflow performed %d single lookups instead of full sweep", lookups)
		}

		// Frame_Revisions changing > maxDirtySidecars IDs must also fall back to full scan.
		time.Sleep(30 * time.Millisecond)
		ready := make(chan struct{})
		close(ready)
		revs := make(map[string]int64, maxDirtySidecars+5)
		for i := range maxDirtySidecars + 5 {
			revs[fmt.Sprintf("ws-rev-ovf-%04d", i)] = 1
		}
		if _, err := a.answer(t.Context(), ready, &workerv1.Frame{Body: &workerv1.Frame_Revisions{
			Revisions: &workerv1.Revisions{Workspaces: revs},
		}}); err != nil {
			t.Fatal(err)
		}
		select {
		case <-cluster.fullScanCh:
		case <-time.After(2 * time.Second):
			t.Fatal("large Frame_Revisions diff did not fall back to full Sidecars() scan")
		}
	})

	t.Run("peer_change_rebalances_and_coalesces_full_sweep_bursts", func(t *testing.T) {
		t.Parallel()
		fleet := newMockSidecarFleet(t)
		cluster := newIncrementalCluster([]string{"uid-a"})
		for i := range 20 {
			id := fmt.Sprintf("ws-peer-%02d", i)
			cluster.setTarget(worker.SidecarTarget{
				Workspace: id, Container: "c-" + id, Address: fleet.address,
				Token: "tok-" + id, AccessToken: "acc-" + id, Starting: false,
			})
		}
		var wantRev atomic.Int64
		wantRev.Store(1)

		a := New(Options{
			Cluster:        cluster,
			Instance:       "uid-a",
			Peers:          "agents-headless:9091",
			SidecarPushers: 8,
			Log:            slog.New(slog.DiscardHandler),
		})
		a.leading.Store(true)
		a.sidecarFullDebounce = 120 * time.Millisecond
		attachMockControlPlane(t, a, &wantRev)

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

		// Initial sweep pushes all 20 workspaces.
		select {
		case <-cluster.fullScanCh:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for initial sweep")
		}
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			a.mu.Lock()
			n := len(a.pushed)
			a.mu.Unlock()
			if n == 20 {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		time.Sleep(140 * time.Millisecond) // past debounce window

		// Burst 5 full-sweep triggers back-to-back as uid-b joins:
		// trigger #1 runs immediately, triggers #2..#5 coalesce into at most 1 trailing sweep.
		scansBefore := cluster.fullScans.Load()
		peers2 := []string{"uid-a", "uid-b"}
		cluster.setPeers(peers2) // triggers #1 (immediate)
		select {
		case <-cluster.fullScanCh:
		case <-time.After(2 * time.Second):
			t.Fatal("first peer change did not trigger immediate full sweep")
		}
		for range 4 {
			a.signalSidecars()
			time.Sleep(5 * time.Millisecond)
		}

		// Even while the trailing full-sweep debounce timer is pending, an incremental
		// starting pod owned by uid-a MUST push immediately (<80ms, not blocked by 120ms debounce!).
		urgentID := findWorkspaceForOwner("uid-a", peers2, 500)
		cluster.setTarget(worker.SidecarTarget{
			Workspace: urgentID, Container: "c-urgent", Address: fleet.address,
			Token: "tok-" + urgentID, AccessToken: "acc-" + urgentID, Starting: true,
		})
		beganUrgent := time.Now()
		a.note(worker.Ref(worker.Workspace, urgentID))
		deadline = time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			revs, _ := fleet.snapshot()
			if revs[urgentID] == 1 {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		if elapsed := time.Since(beganUrgent); elapsed >= 80*time.Millisecond {
			t.Fatalf("incremental starting pod during full-sweep debounce took %v, want <80ms", elapsed)
		}

		// Wait for trailing coalesced full sweep to complete.
		select {
		case <-cluster.fullScanCh:
		case <-time.After(2 * time.Second):
			t.Fatal("trailing coalesced full sweep did not fire")
		}
		time.Sleep(40 * time.Millisecond)
		if delta := cluster.fullScans.Load() - scansBefore; delta != 2 {
			t.Fatalf("5 rapid full triggers ran %d full scans, want 2 (1 immediate + 1 coalesced)", delta)
		}

		// Verify peer rebalance evicted all uid-b-owned entries from uid-a's a.pushed.
		a.mu.Lock()
		for id := range a.pushed {
			if owner := sidecarOwner(id, peers2); owner != "uid-a" {
				a.mu.Unlock()
				t.Fatalf("uid-a retained a.pushed[%s] owned by %s after peer join", id, owner)
			}
		}
		a.mu.Unlock()
	})
}

func TestSidecarRevisionsDiffInitialAndDisappeared(t *testing.T) {
	t.Parallel()
	r := newRevisions()

	// Initial small population returns all IDs without overflow.
	initMap := map[string]int64{"w1": 1, "w2": 2, "w3": 3}
	changed, overflow := r.update(initMap)
	if overflow {
		t.Fatal("initial 3-workspace map unexpectedly overflowed")
	}
	slices.Sort(changed)
	if !slices.Equal(changed, []string{"w1", "w2", "w3"}) {
		t.Fatalf("initial changed = %v, want [w1 w2 w3]", changed)
	}

	// Identical map produces 0 diffs.
	changed, overflow = r.update(map[string]int64{"w1": 1, "w2": 2, "w3": 3})
	if overflow || len(changed) != 0 {
		t.Fatalf("identical map = (%v, %v), want (nil, false)", changed, overflow)
	}

	// Mixed update: w1 bumped, w2 unchanged, w3 disappeared, w4 added.
	changed, overflow = r.update(map[string]int64{"w1": 2, "w2": 2, "w4": 1})
	if overflow {
		t.Fatal("3-ID diff unexpectedly overflowed")
	}
	slices.Sort(changed)
	if !slices.Equal(changed, []string{"w1", "w3", "w4"}) {
		t.Fatalf("mixed diff = %v, want [w1 w3 w4]", changed)
	}

	// Exact boundary: maxDirtySidecars diffs does NOT overflow; maxDirtySidecars+1 DOES overflow.
	rExact := newRevisions()
	m512 := make(map[string]int64, maxDirtySidecars)
	for i := range maxDirtySidecars {
		m512[fmt.Sprintf("w-%04d", i)] = 1
	}
	changed, overflow = rExact.update(m512)
	if overflow || len(changed) != maxDirtySidecars {
		t.Fatalf("512-entry initial update = (%d, %v), want (%d, false)", len(changed), overflow, maxDirtySidecars)
	}

	rOvf := newRevisions()
	m513 := make(map[string]int64, maxDirtySidecars+1)
	for i := range maxDirtySidecars + 1 {
		m513[fmt.Sprintf("w-%04d", i)] = 1
	}
	changed, overflow = rOvf.update(m513)
	if !overflow || len(changed) != 0 {
		t.Fatalf("513-entry initial update = (%d, %v), want (0, true)", len(changed), overflow)
	}
}

func TestSidecarQueueApplyDeltaInvariants(t *testing.T) {
	t.Parallel()
	reg := prometheus.NewRegistry()
	q := newSidecarQueue(8, newSidecarMetrics(reg))
	now := time.Now()

	t1 := worker.SidecarTarget{Workspace: "ws-1", Container: "c-1", Address: "10.0.0.1:7070", Starting: true}
	q.applyDelta([]worker.SidecarTarget{t1}, nil, func(worker.SidecarTarget) bool { return true })

	popped, wait, ok := q.pop(now)
	if !ok || wait != 0 || popped != t1 {
		t.Fatalf("pop after applyDelta = (%+v, %v, %v)", popped, wait, ok)
	}
	// Fail push -> q.active[ws-1] MUST retain t1 so done re-enqueues with backoff.
	q.done(popped, errors.New("boom"), now)
	if _, wait, ok := q.pop(now.Add(100 * time.Millisecond)); ok || wait <= 0 {
		t.Fatalf("expected backoff after failure, got wait=%v ok=%v", wait, ok)
	}

	// Demote Starting -> Steady with same container: preserves backoff and moves tier high -> low.
	t1Steady := t1
	t1Steady.Starting = false
	q.applyDelta([]worker.SidecarTarget{t1Steady}, nil, func(worker.SidecarTarget) bool { return true })
	if got := gatherMetricValue(t, reg, "idekube_agent_sidecar_queue_depth", map[string]string{"priority": "starting"}); got != 0 {
		t.Fatalf("starting depth after demote = %v, want 0", got)
	}
	if got := gatherMetricValue(t, reg, "idekube_agent_sidecar_queue_depth", map[string]string{"priority": "steady"}); got != 1 {
		t.Fatalf("steady depth after demote = %v, want 1", got)
	}
	if _, wait, ok := q.pop(now.Add(100 * time.Millisecond)); ok || wait <= 0 {
		t.Fatalf("demote unexpectedly cleared backoff: wait=%v ok=%v", wait, ok)
	}

	// Container restart clears backoff and promotes back to high immediately.
	t2 := t1
	t2.Container = "c-2"
	q.applyDelta([]worker.SidecarTarget{t2}, nil, func(worker.SidecarTarget) bool { return true })
	popped2, wait, ok := q.pop(now.Add(100 * time.Millisecond))
	if !ok || wait != 0 || popped2.Container != "c-2" {
		t.Fatalf("restarted pop = (%+v, %v, %v), want c-2", popped2, wait, ok)
	}

	// Removing ws-1 while in flight prevents q.done(err) from re-enqueueing it.
	q.applyDelta(nil, []string{"ws-1"}, func(worker.SidecarTarget) bool { return true })
	q.done(popped2, errors.New("pod gone"), now.Add(200*time.Millisecond))
	q.mu.Lock()
	activeLen, highLen, lowLen, retryLen := len(q.active), len(q.high), len(q.low), len(q.retry)
	q.mu.Unlock()
	if activeLen != 0 || highLen != 0 || lowLen != 0 || retryLen != 0 {
		t.Fatalf("leaked queue state after remove+done: active=%d high=%d low=%d retry=%d", activeLen, highLen, lowLen, retryLen)
	}
}

func BenchmarkSidecarResidecar5000(b *testing.B) {
	const total = 5000
	peers := []string{"uid-agent-0", "uid-agent-1"}
	cluster := newIncrementalCluster(peers)

	var ownedID, foreignID string
	revsA := make(map[string]int64, total)
	revsB := make(map[string]int64, total)
	for i := range total {
		id := fmt.Sprintf("ws-%05d", i)
		tgt := worker.SidecarTarget{
			Workspace:    id,
			Address:      fmt.Sprintf("10.%d.%d.%d:7070", (i>>16)&255, (i>>8)&255, i&255),
			AgentAddress: fmt.Sprintf("10.%d.%d.%d:7071", (i>>16)&255, (i>>8)&255, i&255),
			MTLS:         true,
			Token:        "tok-" + id,
			AccessToken:  "acc-" + id,
			Container:    "containerd://" + id,
			Starting:     false,
		}
		cluster.setTarget(tgt)
		revsA[id] = 1
		revsB[id] = 1
		if ownedID == "" && sidecarOwner(id, peers) == "uid-agent-0" {
			ownedID = id
		}
		if foreignID == "" && sidecarOwner(id, peers) == "uid-agent-1" {
			foreignID = id
		}
	}
	revsB[ownedID] = 2

	a := New(Options{
		Cluster:        cluster,
		Instance:       "uid-agent-0",
		Peers:          "agents-headless:9091",
		SidecarPushers: 48,
		Log:            slog.New(slog.DiscardHandler),
	})
	a.leading.Store(true)
	a.revisions.update(revsA)
	a.mu.Lock()
	for id, tgt := range cluster.targets {
		if sidecarOwner(id, peers) == "uid-agent-0" {
			a.pushed[id] = configured{container: tgt.Container, revision: 1}
		}
	}
	a.mu.Unlock()

	q := newSidecarQueue(48, nil)
	syncer := newSidecarSyncer(a, q)
	own := sidecarOwnership{active: true, shardPeers: 2, peers: peers}
	syncer.runFullSweep(own)

	b.Run("FullScan_5000", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			syncer.runFullSweep(own)
		}
	})

	b.Run("Incremental_Owned_5000", func(b *testing.B) {
		dirty := []string{ownedID}
		b.ReportAllocs()
		for b.Loop() {
			syncer.runIncremental(own, dirty)
		}
	})

	b.Run("Incremental_Foreign_5000", func(b *testing.B) {
		dirty := []string{foreignID}
		b.ReportAllocs()
		for b.Loop() {
			syncer.runIncremental(own, dirty)
		}
	})

	b.Run("RevisionsDiff_1Of5000", func(b *testing.B) {
		r := newRevisions()
		r.update(revsA)
		toggle := false
		b.ReportAllocs()
		for b.Loop() {
			toggle = !toggle
			var changed []string
			var ovf bool
			if toggle {
				changed, ovf = r.update(revsB)
			} else {
				changed, ovf = r.update(revsA)
			}
			if ovf || len(changed) != 1 {
				b.Fatalf("unexpected diff: len=%d ovf=%v", len(changed), ovf)
			}
		}
	})
}
