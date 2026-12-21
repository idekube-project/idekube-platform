package agent

import (
	"context"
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
	"github.com/idekube-project/idekube-platform/backend/worker/sidecar"
)

func TestSidecarOwnerRendezvousBalanceOrderInvarianceAndMinimalChurn(t *testing.T) {
	t.Parallel()

	if got := sidecarOwner("ws-1", nil); got != "" {
		t.Fatalf("sidecarOwner(nil) = %q, want empty", got)
	}
	if got := sidecarOwner("ws-1", []string{"peer-a"}); got != "peer-a" {
		t.Fatalf("sidecarOwner(single) = %q, want peer-a", got)
	}

	const totalWorkspaces = 3000
	peers3 := []string{"uid-agent-a", "uid-agent-b", "uid-agent-c"}
	peers3Permuted := []string{"uid-agent-c", "uid-agent-a", "uid-agent-b", "uid-agent-a"}

	counts := map[string]int{}
	owner3 := make([]string, totalWorkspaces)
	for i := range totalWorkspaces {
		ws := fmt.Sprintf("ws-%05d", i)
		o := sidecarOwner(ws, peers3)
		if o2 := sidecarOwner(ws, peers3Permuted); o != o2 {
			t.Fatalf("order/duplicate sensitivity for %s: %q vs %q", ws, o, o2)
		}
		owner3[i] = o
		counts[o]++
	}
	for _, p := range peers3 {
		share := float64(counts[p]) / float64(totalWorkspaces)
		if share < 0.29 || share > 0.38 {
			t.Fatalf("unbalanced Rendezvous share for %s: %d/%d (%.2f%%)", p, counts[p], totalWorkspaces, share*100)
		}
	}

	// Removing 1 of 3 peers must move ONLY the departed peer's ~1/3 workspaces
	// and NEVER reassign any workspace already owned by the 2 surviving peers.
	peers2 := []string{"uid-agent-a", "uid-agent-b"}
	moved := 0
	redistributed := map[string]int{}
	for i := range totalWorkspaces {
		ws := fmt.Sprintf("ws-%05d", i)
		next := sidecarOwner(ws, peers2)
		if owner3[i] != "uid-agent-c" {
			if next != owner3[i] {
				t.Fatalf("unnecessary churn for surviving owner on %s: %q -> %q", ws, owner3[i], next)
			}
		} else {
			moved++
			redistributed[next]++
		}
	}
	if moved != counts["uid-agent-c"] {
		t.Fatalf("moved = %d, want exact departed shard %d", moved, counts["uid-agent-c"])
	}
	for _, p := range peers2 {
		share := float64(redistributed[p]) / float64(moved)
		if share < 0.42 || share > 0.58 {
			t.Fatalf("uneven failover redistribution to %s: %d/%d (%.2f%%)", p, redistributed[p], moved, share*100)
		}
	}

	// Adding a 4th peer must move ONLY ~1/4 of workspaces, and exclusively to the new peer.
	peers4 := []string{"uid-agent-a", "uid-agent-b", "uid-agent-c", "uid-agent-d"}
	movedToNew := 0
	for i := range totalWorkspaces {
		ws := fmt.Sprintf("ws-%05d", i)
		next := sidecarOwner(ws, peers4)
		if next != owner3[i] {
			if next != "uid-agent-d" {
				t.Fatalf("peer join caused cross-reassignment on %s: %q -> %q", ws, owner3[i], next)
			}
			movedToNew++
		}
	}
	newShare := float64(movedToNew) / float64(totalWorkspaces)
	if newShare < 0.20 || newShare > 0.30 {
		t.Fatalf("4th peer join churn = %d/%d (%.2f%%), want ~25%%", movedToNew, totalWorkspaces, newShare*100)
	}
}

type shardedClusterHub struct {
	mu        sync.RWMutex
	targets   []worker.SidecarTarget
	peers     []string
	synced    bool
	listeners []func()
}

func newShardedClusterHub(peers []string) *shardedClusterHub {
	return &shardedClusterHub{peers: slices.Clone(peers), synced: true}
}

func (h *shardedClusterHub) setTargets(targets []worker.SidecarTarget) {
	h.mu.Lock()
	h.targets = slices.Clone(targets)
	listeners := slices.Clone(h.listeners)
	h.mu.Unlock()
	for _, fn := range listeners {
		fn()
	}
}

func (h *shardedClusterHub) setPeers(peers []string, synced bool) {
	h.mu.Lock()
	h.peers = slices.Clone(peers)
	h.synced = synced
	listeners := slices.Clone(h.listeners)
	h.mu.Unlock()
	for _, fn := range listeners {
		fn()
	}
}

func (h *shardedClusterHub) view() *shardedClusterView {
	return &shardedClusterView{hub: h}
}

type shardedClusterView struct {
	noopCluster
	hub *shardedClusterHub
}

func (v *shardedClusterView) Watched() bool { return true }

func (v *shardedClusterView) Sidecars() ([]worker.SidecarTarget, error) {
	v.hub.mu.RLock()
	defer v.hub.mu.RUnlock()
	return slices.Clone(v.hub.targets), nil
}

func (v *shardedClusterView) SidecarPeers() ([]string, bool) {
	v.hub.mu.RLock()
	defer v.hub.mu.RUnlock()
	return slices.Clone(v.hub.peers), v.hub.synced
}

func (v *shardedClusterView) OnSidecarPeersChanged(fn func()) {
	v.hub.mu.Lock()
	v.hub.listeners = append(v.hub.listeners, fn)
	v.hub.mu.Unlock()
}

func attachMockControlPlane(t *testing.T, a *Agent, revision *atomic.Int64) {
	t.Helper()
	_, clientConn := linkPair(t, func(_ context.Context, in *workerv1.Frame) (*workerv1.Frame, error) {
		if req := in.GetSidecar(); req != nil {
			return &workerv1.Frame{Body: &workerv1.Frame_SidecarConfig{SidecarConfig: &workerv1.SidecarConfig{
				Revision: revision.Load(),
				Env:      map[string]string{"WS": req.Workspace},
			}}}, nil
		}
		return nil, nil
	}, nil)
	a.attach(clientConn)
}

type mockSidecarFleet struct {
	mu      sync.Mutex
	revs    map[string]int64
	puts    map[string]int
	server  *httptest.Server
	address string
}

func newMockSidecarFleet(t *testing.T) *mockSidecarFleet {
	t.Helper()
	f := &mockSidecarFleet{
		revs: map[string]int64{},
		puts: map[string]int{},
	}
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer tok-")
		f.mu.Lock()
		defer f.mu.Unlock()
		switch r.Method {
		case http.MethodGet:
			_, _ = fmt.Fprintf(w, `{"revision":%d}`, f.revs[ws])
		case http.MethodPut:
			f.puts[ws]++
			f.revs[ws]++
			_, _ = fmt.Fprintf(w, `{"revision":%d}`, f.revs[ws])
		default:
			http.Error(w, "method", http.StatusMethodNotAllowed)
		}
	}))
	t.Cleanup(f.server.Close)
	f.address = strings.TrimPrefix(f.server.URL, "http://")
	return f
}

func (f *mockSidecarFleet) snapshot() (revs map[string]int64, puts map[string]int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	revs = make(map[string]int64, len(f.revs))
	for k, v := range f.revs {
		revs[k] = v
	}
	puts = make(map[string]int, len(f.puts))
	for k, v := range f.puts {
		puts[k] = v
	}
	return revs, puts
}

func TestSidecarShardingActiveActiveZeroOverlap2And3Agents(t *testing.T) {
	for _, agentCount := range []int{2, 3} {
		t.Run(fmt.Sprintf("%d_agents", agentCount), func(t *testing.T) {
			fleet := newMockSidecarFleet(t)
			peers := make([]string, agentCount)
			for i := range agentCount {
				peers[i] = fmt.Sprintf("uid-agent-%d", i)
			}
			hub := newShardedClusterHub(peers)

			const wsCount = 60
			targets := make([]worker.SidecarTarget, wsCount)
			for i := range wsCount {
				id := fmt.Sprintf("ws-%03d", i)
				targets[i] = worker.SidecarTarget{
					Workspace:   id,
					Container:   "c-" + id,
					Address:     fleet.address,
					Token:       "tok-" + id,
					AccessToken: "acc-" + id,
					Starting:    true,
				}
			}
			hub.setTargets(targets)

			var wantRev atomic.Int64
			wantRev.Store(1)

			agents := make([]*Agent, agentCount)
			regs := make([]*prometheus.Registry, agentCount)
			ctx, cancel := context.WithCancel(t.Context())
			var wg sync.WaitGroup
			t.Cleanup(func() {
				cancel()
				wg.Wait()
			})

			for i := range agentCount {
				regs[i] = prometheus.NewRegistry()
				a := New(Options{
					Cluster:        hub.view(),
					Instance:       peers[i],
					Peers:          "agents-headless:9091",
					SidecarPushers: 12,
					Metrics:        regs[i],
					Log:            slog.New(slog.DiscardHandler),
				})
				if i == 0 {
					a.leading.Store(true)
				}
				attachMockControlPlane(t, a, &wantRev)
				agents[i] = a
				wg.Go(func() { a.pushToSidecars(ctx) })
				a.signalSidecars()
			}

			deadline := time.Now().Add(5 * time.Second)
			for time.Now().Before(deadline) {
				revs, _ := fleet.snapshot()
				if len(revs) == wsCount {
					allDone := true
					for _, tgt := range targets {
						if revs[tgt.Workspace] != 1 {
							allDone = false
							break
						}
					}
					if allDone {
						break
					}
				}
				time.Sleep(15 * time.Millisecond)
			}

			revs, puts := fleet.snapshot()
			for _, tgt := range targets {
				if revs[tgt.Workspace] != 1 {
					t.Fatalf("workspace %s revision = %d, want 1", tgt.Workspace, revs[tgt.Workspace])
				}
				if puts[tgt.Workspace] != 1 {
					t.Fatalf("workspace %s PUT count = %d, want exactly 1 (zero overlap)", tgt.Workspace, puts[tgt.Workspace])
				}
			}

			// Verify disjoint per-agent pushed sets matching Rendezvous ownership
			// and accurate idekube_agent_sidecar_shard_peers gauge on every agent.
			seenBy := map[string]string{}
			for i, a := range agents {
				if got := gatherMetricValue(t, regs[i], "idekube_agent_sidecar_shard_peers", nil); got != float64(agentCount) {
					t.Fatalf("agent %d shard_peers = %v, want %d", i, got, agentCount)
				}
				a.mu.Lock()
				pushed := make([]string, 0, len(a.pushed))
				for id := range a.pushed {
					pushed = append(pushed, id)
				}
				a.mu.Unlock()
				if len(pushed) == 0 {
					t.Fatalf("agent %d (leader=%v) pushed 0 workspaces; active-active sharding not working", i, a.leading.Load())
				}
				for _, id := range pushed {
					if prev, dup := seenBy[id]; dup {
						t.Fatalf("workspace %s pushed by both %s and %s", id, prev, a.Instance)
					}
					if wantOwner := sidecarOwner(id, peers); wantOwner != a.Instance {
						t.Fatalf("workspace %s pushed by %s, want Rendezvous owner %s", id, a.Instance, wantOwner)
					}
					seenBy[id] = a.Instance
				}
			}
			if len(seenBy) != wsCount {
				t.Fatalf("total pushed workspaces = %d, want %d", len(seenBy), wsCount)
			}
		})
	}
}

func TestSidecarShardingImmediateFailoverAndPushedEvictionWithoutLeaseWait(t *testing.T) {
	fleet := newMockSidecarFleet(t)
	peers3 := []string{"uid-a", "uid-b", "uid-c"}
	hub := newShardedClusterHub(peers3)

	var targets []worker.SidecarTarget
	for i := range 30 {
		id := fmt.Sprintf("ws-init-%02d", i)
		targets = append(targets, worker.SidecarTarget{
			Workspace: id, Container: "c-" + id, Address: fleet.address,
			Token: "tok-" + id, AccessToken: "acc-" + id, Starting: true,
		})
	}
	hub.setTargets(targets)

	var wantRev atomic.Int64
	wantRev.Store(1)

	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	t.Cleanup(func() {
		cancel()
		wg.Wait()
	})

	agents := make(map[string]*Agent, 3)
	regs := make(map[string]*prometheus.Registry, 3)
	for i, id := range peers3 {
		reg := prometheus.NewRegistry()
		a := New(Options{
			Cluster: hub.view(), Instance: id, Peers: "agents-headless:9091",
			SidecarPushers: 12, Metrics: reg, Log: slog.New(slog.DiscardHandler),
		})
		if i == 0 {
			a.leading.Store(true)
		}
		attachMockControlPlane(t, a, &wantRev)
		agents[id] = a
		regs[id] = reg
		wg.Go(func() { a.pushToSidecars(ctx) })
		a.signalSidecars()
	}

	waitAllRev := func(wantTargets []worker.SidecarTarget, rev int64, timeout time.Duration) {
		t.Helper()
		deadline := time.Now().Add(timeout)
		for time.Now().Before(deadline) {
			revs, _ := fleet.snapshot()
			ok := true
			for _, tgt := range wantTargets {
				if revs[tgt.Workspace] != rev {
					ok = false
					break
				}
			}
			if ok {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("timed out after %v waiting for %d workspaces to reach revision %d", timeout, len(wantTargets), rev)
	}
	waitAllRev(targets, 1, 3*time.Second)

	// Drop peer uid-b from the active peer ring (simulating immediate Watch
	// notification on Pod unready/DeletionTimestamp) with NO leader change.
	agents["uid-b"].Leave()
	hub.setPeers([]string{"uid-a", "uid-c"}, true)

	// Add 30 newly starting workspaces (some of which would have hashed to uid-b)
	// and verify A + C take over immediately (<500ms, zero 18s Lease wait).
	var wave2 []worker.SidecarTarget
	for i := range 30 {
		id := fmt.Sprintf("ws-failover-%02d", i)
		wave2 = append(wave2, worker.SidecarTarget{
			Workspace: id, Container: "c-" + id, Address: fleet.address,
			Token: "tok-" + id, AccessToken: "acc-" + id, Starting: true,
		})
	}
	allTargets := append(slices.Clone(targets), wave2...)
	began := time.Now()
	hub.setTargets(allTargets)
	waitAllRev(wave2, 1, 500*time.Millisecond)
	if elapsed := time.Since(began); elapsed >= 500*time.Millisecond {
		t.Fatalf("failover wave took %v, want <500ms", elapsed)
	}

	// Verify A and C updated shard_peers to 2 and B dropped to 0.
	for _, id := range []string{"uid-a", "uid-c"} {
		if got := gatherMetricValue(t, regs[id], "idekube_agent_sidecar_shard_peers", nil); got != 2 {
			t.Fatalf("%s shard_peers = %v, want 2", id, got)
		}
	}
	if got := gatherMetricValue(t, regs["uid-b"], "idekube_agent_sidecar_shard_peers", nil); got != 0 {
		t.Fatalf("leaving uid-b shard_peers = %v, want 0", got)
	}

	// Bring a replacement peer uid-d online: A and C MUST evict a.pushed entries
	// for workspaces whose Rendezvous owner moved to uid-d.
	peersRejoined := []string{"uid-a", "uid-c", "uid-d"}
	hub.setPeers(peersRejoined, true)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		evicted := true
		for _, id := range []string{"uid-a", "uid-c"} {
			a := agents[id]
			a.mu.Lock()
			for ws := range a.pushed {
				if sidecarOwner(ws, peersRejoined) != id {
					evicted = false
				}
			}
			a.mu.Unlock()
		}
		if evicted && gatherMetricValue(t, regs["uid-a"], "idekube_agent_sidecar_shard_peers", nil) == 3 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	for _, id := range []string{"uid-a", "uid-c"} {
		a := agents[id]
		a.mu.Lock()
		for ws := range a.pushed {
			if owner := sidecarOwner(ws, peersRejoined); owner != id {
				a.mu.Unlock()
				t.Fatalf("%s failed to evict a.pushed[%s] after ownership moved to %s", id, ws, owner)
			}
		}
		a.mu.Unlock()
	}
}

func TestSidecarShardingRollingUpgradeMixedOldAndNewZeroOrphans(t *testing.T) {
	t.Run("new leader + old unsharded follower covers 100% with zero orphans", func(t *testing.T) {
		fleet := newMockSidecarFleet(t)
		// Old follower lacks idekube.io/sidecar-sharding: "v1", so SidecarPeers()
		// contains ONLY the upgraded leader.
		hub := newShardedClusterHub([]string{"uid-new-leader"})

		const wsCount = 30
		targets := make([]worker.SidecarTarget, wsCount)
		for i := range wsCount {
			id := fmt.Sprintf("ws-roll-%02d", i)
			targets[i] = worker.SidecarTarget{
				Workspace: id, Container: "c-" + id, Address: fleet.address,
				Token: "tok-" + id, AccessToken: "acc-" + id, Starting: true,
			}
		}
		hub.setTargets(targets)

		var wantRev atomic.Int64
		wantRev.Store(1)
		reg := prometheus.NewRegistry()
		newLeader := New(Options{
			Cluster: hub.view(), Instance: "uid-new-leader", Peers: "agents-headless:9091",
			SidecarPushers: 8, Metrics: reg, Log: slog.New(slog.DiscardHandler),
		})
		newLeader.leading.Store(true)
		attachMockControlPlane(t, newLeader, &wantRev)

		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() {
			defer close(done)
			newLeader.pushToSidecars(ctx)
		}()
		t.Cleanup(func() {
			cancel()
			<-done
		})
		newLeader.signalSidecars()

		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			revs, _ := fleet.snapshot()
			if len(revs) == wsCount {
				break
			}
			time.Sleep(15 * time.Millisecond)
		}
		revs, _ := fleet.snapshot()
		if len(revs) != wsCount {
			t.Fatalf("new leader covered only %d/%d workspaces during mixed rolling upgrade", len(revs), wsCount)
		}
		if got := gatherMetricValue(t, reg, "idekube_agent_sidecar_shard_peers", nil); got != 1 {
			t.Fatalf("shard_peers during mixed rolling upgrade = %v, want 1", got)
		}
	})

	t.Run("old leader + new follower dual push is safe and idempotent against real sidecar", func(t *testing.T) {
		sc := sidecar.New(sidecar.Options{
			Dir:        t.TempDir(),
			TasksDir:   t.TempDir(),
			Workspace:  "ws-idem",
			Token:      "acc-idem",
			AgentToken: "tok-idem",
			Listen:     "127.0.0.1:0",
			Log:        slog.New(slog.DiscardHandler),
		})
		scCtx, scCancel := context.WithCancel(t.Context())
		scDone := make(chan error, 1)
		go func() { scDone <- sc.Run(scCtx) }()
		t.Cleanup(func() {
			scCancel()
			if err := <-scDone; err != nil {
				t.Errorf("sidecar Run: %v", err)
			}
		})
		for deadline := time.Now().Add(5 * time.Second); sc.HTTPAddr() == ""; time.Sleep(10 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal("timed out waiting for sidecar HTTP listener")
			}
		}

		hub := newShardedClusterHub([]string{"uid-new-follower"})
		hub.setTargets([]worker.SidecarTarget{{
			Workspace: "ws-idem", Container: "c-idem", Address: sc.HTTPAddr(),
			Token: "tok-idem", AccessToken: "acc-idem", Starting: true,
		}})

		var wantRev atomic.Int64
		wantRev.Store(3)

		// Old leader runs standalone leader-only (Peers: "") while new follower
		// runs sharded with [uid-new-follower] — both push concurrently.
		oldLeader := New(Options{
			Cluster: hub.view(), Instance: "uid-old-leader", Peers: "",
			SidecarPushers: 4, Log: slog.New(slog.DiscardHandler),
		})
		oldLeader.leading.Store(true)
		attachMockControlPlane(t, oldLeader, &wantRev)

		newFollower := New(Options{
			Cluster: hub.view(), Instance: "uid-new-follower", Peers: "agents-headless:9091",
			SidecarPushers: 4, Log: slog.New(slog.DiscardHandler),
		})
		attachMockControlPlane(t, newFollower, &wantRev)

		ctx, cancel := context.WithCancel(t.Context())
		var wg sync.WaitGroup
		wg.Go(func() { oldLeader.pushToSidecars(ctx) })
		wg.Go(func() { newFollower.pushToSidecars(ctx) })
		t.Cleanup(func() {
			cancel()
			wg.Wait()
		})
		oldLeader.signalSidecars()
		newFollower.signalSidecars()

		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			oldLeader.mu.Lock()
			revOld := oldLeader.pushed["ws-idem"].revision
			oldLeader.mu.Unlock()
			newFollower.mu.Lock()
			revNew := newFollower.pushed["ws-idem"].revision
			newFollower.mu.Unlock()
			if revOld == 3 && revNew == 3 {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatal("old leader + new follower did not both converge cleanly to revision 3")
	})

	t.Run("RBAC forbidden or empty ring falls back cleanly to leader-only", func(t *testing.T) {
		hub := newShardedClusterHub(nil)
		hub.setPeers(nil, false) // simulates 403 Forbidden before chart RBAC upgrade
		var wantRev atomic.Int64
		wantRev.Store(1)

		leader := New(Options{Cluster: hub.view(), Instance: "uid-l", Peers: "agents-headless:9091", Log: slog.New(slog.DiscardHandler)})
		leader.leading.Store(true)
		attachMockControlPlane(t, leader, &wantRev)

		follower := New(Options{Cluster: hub.view(), Instance: "uid-f", Peers: "agents-headless:9091", Log: slog.New(slog.DiscardHandler)})
		attachMockControlPlane(t, follower, &wantRev)

		if own := leader.sidecarOwnership(); own.mode != ownershipAll || own.shardPeers != 1 {
			t.Fatalf("leader fallback ownership = %+v, want ownershipAll shardPeers=1", own)
		}
		if own := follower.sidecarOwnership(); own.active() || own.shardPeers != 0 {
			t.Fatalf("follower fallback ownership = %+v, want inactive", own)
		}

		// Synced empty ring (cold start before first readiness probe): leader still covers 100%.
		hub.setPeers(nil, true)
		if own := leader.sidecarOwnership(); own.mode != ownershipAll || own.shardPeers != 1 {
			t.Fatalf("leader empty-ring ownership = %+v, want ownershipAll shardPeers=1", own)
		}
		if own := follower.sidecarOwnership(); own.active() {
			t.Fatalf("follower empty-ring ownership = %+v, want inactive", own)
		}
	})
}

func TestSidecarShardingDisconnectedDrainingLeavingAndMaintenanceGuards(t *testing.T) {
	fleet := newMockSidecarFleet(t)
	hub := newShardedClusterHub([]string{"uid-a", "uid-b"})
	targets := make([]worker.SidecarTarget, 20)
	for i := range 20 {
		id := fmt.Sprintf("ws-guard-%02d", i)
		targets[i] = worker.SidecarTarget{
			Workspace: id, Container: "c-" + id, Address: fleet.address,
			Token: "tok-" + id, AccessToken: "acc-" + id, Starting: true,
		}
	}
	hub.setTargets(targets)

	var wantRev atomic.Int64
	wantRev.Store(1)

	reg := prometheus.NewRegistry()
	a := New(Options{
		Cluster: hub.view(), Instance: "uid-a", Peers: "agents-headless:9091",
		SidecarPushers: 4, Metrics: reg, Log: slog.New(slog.DiscardHandler),
	})
	a.leading.Store(true)

	// 1. Disconnected agent (a.link() == nil) MUST NOT push its shard even if
	// it is still listed in SidecarPeers().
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
	a.signalSidecars()
	time.Sleep(80 * time.Millisecond)
	revs, _ := fleet.snapshot()
	if len(revs) != 0 {
		t.Fatalf("disconnected sharded agent pushed %d workspaces, want 0", len(revs))
	}

	// 2. Link loss while peer holds a link IMMEDIATELY fails Ready() (no 20s
	// linkGrace blackhole), whereas full control-plane restart keeps Ready() OK.
	attachMockControlPlane(t, a, &wantRev)
	var peerUp atomic.Bool
	peerUp.Store(true)
	a.askPeers = func() bool { return peerUp.Load() }

	// Wait for initial connected push of uid-a's shard.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if gatherMetricValue(t, reg, "idekube_agent_sidecar_shard_peers", nil) == 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := a.Ready(); err != nil {
		t.Fatalf("connected agent Ready() = %v, want nil", err)
	}

	// Disconnect while peer still linked -> Ready() fails immediately, shard_peers drops to 0.
	a.attach(nil)
	if err := a.Ready(); err == nil {
		t.Fatal("disconnected agent stayed Ready() while peer holds active link")
	}
	deadline2 := time.Now().Add(time.Second)
	for time.Now().Before(deadline2) {
		if gatherMetricValue(t, reg, "idekube_agent_sidecar_shard_peers", nil) == 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := gatherMetricValue(t, reg, "idekube_agent_sidecar_shard_peers", nil); got != 0 {
		t.Fatalf("disconnected agent shard_peers = %v, want 0", got)
	}

	// Simulate full control-plane restart (no peer holds a link): Ready() stays OK for cached Envoy sessions.
	peerUp.Store(false)
	a.standing.mu.Lock()
	a.standing.asked = time.Time{}
	a.standing.mu.Unlock()
	if err := a.Ready(); err != nil {
		t.Fatalf("Ready() failed when NO peer holds a link (control-plane restart): %v", err)
	}

	// 3. Reconnect, then test cluster-wide worker draining vs per-pod Leave():
	// - Cluster-wide worker draining keeps Ready() == nil so volume-archival
	//   transfer jobs still reach the agent Service on :8081, while pausing sidecar pushes.
	// - Per-pod Leave() (SIGTERM shutdown) fails Ready() immediately and stops pushing.
	attachMockControlPlane(t, a, &wantRev)
	a.opMode.Store(int32(modeDraining))
	if err := a.Ready(); err != nil {
		t.Fatalf("draining agent Ready() = %v, want nil so volume-archival transfers reach :8081", err)
	}
	if own := a.sidecarOwnership(); own.active() {
		t.Fatalf("draining agent ownership = %+v, want inactive", own)
	}
	a.opMode.Store(int32(modeNormal))

	leaving := New(Options{
		Cluster: hub.view(), Instance: "uid-b", Peers: "agents-headless:9091",
		SidecarPushers: 4, Log: slog.New(slog.DiscardHandler),
	})
	attachMockControlPlane(t, leaving, &wantRev)
	if err := leaving.Ready(); err != nil {
		t.Fatalf("connected leaving test agent Ready() = %v, want nil", err)
	}
	leaving.Leave()
	if err := leaving.Ready(); err == nil {
		t.Fatal("leaving agent reported Ready() == nil")
	}
	if own := leaving.sidecarOwnership(); own.active() {
		t.Fatalf("leaving agent ownership = %+v, want inactive", own)
	}

	// 4. Maintenance hold blocks pushing on EVERY agent (leader AND follower).
	follower := New(Options{
		Cluster: hub.view(), Instance: "uid-b", Peers: "agents-headless:9091",
		SidecarPushers: 4, Log: slog.New(slog.DiscardHandler),
	})
	attachMockControlPlane(t, follower, &wantRev)
	for _, ag := range []*Agent{a, follower} {
		ag.mu.Lock()
		ag.memory.Maintenance = worker.ManualMaintenance
		ag.memory.HoldKind = worker.HoldManual
		ag.opMode.Store(int32(modeManualHold))
		ag.mu.Unlock()
		if own := ag.sidecarOwnership(); own.active() {
			t.Fatalf("agent %s (leader=%v) active during maintenance: %+v", ag.Instance, ag.leading.Load(), own)
		}
	}
	// Direct pushTo under maintenance must never call PUT /config even if held == 0.
	fleetMaint := newMockSidecarFleet(t)
	if err := follower.pushTo(t.Context(), worker.SidecarTarget{
		Workspace: "ws-maint", Container: "c-maint", Address: fleetMaint.address,
		Token: "tok-ws-maint", AccessToken: "acc-ws-maint", Starting: true,
	}); err != nil {
		t.Fatalf("pushTo in maintenance returned error: %v", err)
	}
	_, maintPuts := fleetMaint.snapshot()
	if maintPuts["ws-maint"] != 0 {
		t.Fatalf("pushTo in maintenance executed %d PUT /config calls, want 0", maintPuts["ws-maint"])
	}
}
