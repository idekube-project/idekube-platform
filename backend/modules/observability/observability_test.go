package observability

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
)

func findMetric(t *testing.T, families []*dto.MetricFamily, name string, labels map[string]string) (float64, bool) {
	t.Helper()
	for _, f := range families {
		if f.GetName() != name {
			continue
		}
		for _, m := range f.GetMetric() {
			if len(m.GetLabel()) != len(labels) {
				continue
			}
			matched := true
			for _, lp := range m.GetLabel() {
				if labels[lp.GetName()] != lp.GetValue() {
					matched = false
					break
				}
			}
			if matched {
				switch f.GetType() {
				case dto.MetricType_COUNTER:
					return m.GetCounter().GetValue(), true
				default:
					return m.GetGauge().GetValue(), true
				}
			}
		}
	}
	return 0, false
}

func countFamilySeries(families []*dto.MetricFamily, name string) int {
	for _, f := range families {
		if f.GetName() == name {
			return len(f.GetMetric())
		}
	}
	return 0
}

func TestCollectorHandlesCollidingLabels(t *testing.T) {
	prefix := strings.Repeat("node-", 12)
	n1, n2 := prefix+"1", prefix+"2"
	for _, name := range []string{n1, n2} {
		label := SanitizeLabel(name, "n")
		if len(label) > 48 || SanitizeLabel(label, "n") != label {
			t.Fatalf("unstable node label: %q", label)
		}
	}
	if SanitizeLabel(n1, "n") == SanitizeLabel(n2, "n") {
		t.Fatal("node suffix lost to truncation")
	}
	c := NewCollector("test", func() bool { return true })
	c.SetLeaderSnapshot(Snapshot{
		At:         time.Now(),
		Workspaces: []DetailedWorkspaceMetrics{{Workspace: "ws"}, {Workspace: "ws"}},
		Volumes:    []DetailedVolumeMetrics{{Volume: "vol"}, {Volume: "vol"}},
		Nodes: []NodeMetrics{
			{Worker: "alpha", Node: n1}, {Worker: "alpha", Node: n2},
			{Worker: "alpha", Node: SanitizeLabel(n2, "n")},
		},
		ActivityTiers: []ActivityTierMetrics{
			{Worker: "alpha", Tier: TierIdleConnected, Workspaces: 1, MemoryMB: 4},
			{Worker: " alpha ", Tier: TierIdleConnected, Workspaces: 2, MemoryMB: 8},
		},
		Drift: []DriftMetric{
			{Worker: "alpha", Kind: DriftOrphanUnmountedPVC, Count: 2},
			{Worker: " alpha ", Kind: DriftOrphanUnmountedPVC, Count: 5},
		},
	})
	reg := prometheus.NewRegistry()
	reg.MustRegister(c)
	families, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	if got := countFamilySeries(families, "idekube_node_cpu_cores"); got != 2 {
		t.Fatalf("got %d node series, want 2", got)
	}
	if got, _ := findMetric(t, families, "idekube_workspaces_by_activity_tier", map[string]string{"worker": "alpha", "tier": TierIdleConnected}); got != 3 {
		t.Fatalf("got %.0f idle workspaces", got)
	}
	if got, _ := findMetric(t, families, "idekube_workspace_idle_memory_bytes", map[string]string{"worker": "alpha"}); got != 12<<20 {
		t.Fatalf("got %.0f bytes of idle memory", got)
	}
	if got, _ := findMetric(t, families, "idekube_state_drift_objects", map[string]string{"worker": "alpha", "kind": DriftOrphanUnmountedPVC}); got != 7 {
		t.Fatalf("got %.0f orphaned PVCs", got)
	}
}

func TestCollectorLeaderVsFollowerEmission(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

	leader := NewCollector("apiserver-0", nil)
	leader.now = func() time.Time { return now }
	leader.SetLeaderSnapshot(Snapshot{
		At: now,
		Workers: []WorkerMetrics{
			{Worker: "w1", Workspaces: 10, CPUm: 4000, MemoryMB: 8192, RxBps: 500, TxBps: 700, GPUMemMB: 2048},
		},
		Nodes: []NodeMetrics{
			{Worker: "w1", Node: "node-1", CPUm: 1500, MemoryMB: 4096, AllocatableCPUm: 4000, AllocatableMemoryMB: 8192, FsUsedMB: 20480, FsCapacityMB: 102400, GPUCount: 2, GPUUsed: 1, GPUBusyPercent: 65, GPUMemoryUsedMB: 4096, GPUMemoryTotalMB: 16384},
			{Worker: "w1", Node: "node-cpu", CPUm: 500, MemoryMB: 1024, AllocatableCPUm: 2000, AllocatableMemoryMB: 4096},
		},
		Drift: []DriftMetric{
			{Worker: "w1", Kind: DriftDBRunningK8sMissing, Count: 2},
			{Worker: "w1", Kind: DriftOrphanUnmountedPVC, Count: 7},
		},
	})

	follower := NewCollector("apiserver-1", nil)
	follower.now = func() time.Time { return now }
	follower.SetFollower()

	leaderReg := prometheus.NewRegistry()
	leaderReg.MustRegister(leader)
	lf, err := leaderReg.Gather()
	if err != nil {
		t.Fatalf("leader gather failed: %v", err)
	}
	if v, ok := findMetric(t, lf, "idekube_cluster_metrics_leader", map[string]string{"replica": "apiserver-0"}); !ok || v != 1 {
		t.Fatalf("leader gauge = (%v, %v), want (1, true)", v, ok)
	}
	if v, ok := findMetric(t, lf, "idekube_worker_workspaces", map[string]string{"worker": "w1"}); !ok || v != 10 {
		t.Fatalf("idekube_worker_workspaces = (%v, %v), want (10, true)", v, ok)
	}
	if v, ok := findMetric(t, lf, "idekube_node_gpu_busy_percent", map[string]string{"worker": "w1", "node": "node-1"}); !ok || v != 65 {
		t.Fatalf("idekube_node_gpu_busy_percent = (%v, %v), want (65, true)", v, ok)
	}
	if _, ok := findMetric(t, lf, "idekube_node_gpu_busy_percent", map[string]string{"worker": "w1", "node": "node-cpu"}); ok {
		t.Fatal("CPU-only node must not emit GPU metrics")
	}
	if v, ok := findMetric(t, lf, "idekube_state_drift_objects", map[string]string{"worker": "w1", "kind": DriftDBRunningK8sMissing}); !ok || v != 2 {
		t.Fatalf("drift db_running_k8s_missing = (%v, %v), want (2, true)", v, ok)
	}

	followerReg := prometheus.NewRegistry()
	followerReg.MustRegister(follower)
	ff, err := followerReg.Gather()
	if err != nil {
		t.Fatalf("follower gather failed: %v", err)
	}
	if v, ok := findMetric(t, ff, "idekube_cluster_metrics_leader", map[string]string{"replica": "apiserver-1"}); !ok || v != 0 {
		t.Fatalf("follower leader gauge = (%v, %v), want (0, true)", v, ok)
	}
	if len(ff) != 1 {
		t.Fatalf("follower must emit ONLY idekube_cluster_metrics_leader, got %d metric families", len(ff))
	}
}

func TestCollectorNonBlockingFastCollectAndStaleExpiry(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	getNow := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}

	c := NewCollector("apiserver-0", nil)
	c.now = getNow
	c.SetLeaderSnapshot(Snapshot{
		At:      now,
		Workers: []WorkerMetrics{{Worker: "w1", Workspaces: 5000, CPUm: 2000000, MemoryMB: 10485760}},
	})

	reg := prometheus.NewRegistry()
	reg.MustRegister(c)

	start := time.Now()
	var wg sync.WaitGroup
	for range 32 {
		wg.Go(func() {
			families, err := reg.Gather()
			if err != nil {
				t.Errorf("gather failed: %v", err)
				return
			}
			if v, ok := findMetric(t, families, "idekube_worker_workspaces", map[string]string{"worker": "w1"}); !ok || v != 5000 {
				t.Errorf("idekube_worker_workspaces = (%v, %v), want (5000, true)", v, ok)
			}
		})
	}
	wg.Wait()
	if elapsed := time.Since(start); elapsed > 200*time.Millisecond {
		t.Fatalf("32 concurrent lock-free Gather() calls took %v, expected fast in-memory reads", elapsed)
	}

	// Within stale TTL (2m), cached snapshot still served.
	mu.Lock()
	now = now.Add(90 * time.Second)
	mu.Unlock()
	families, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	if v, ok := findMetric(t, families, "idekube_worker_workspaces", map[string]string{"worker": "w1"}); !ok || v != 5000 {
		t.Fatalf("expected stale snapshot within 2m TTL, got (%v, %v)", v, ok)
	}

	// Past stale TTL (>2m), cluster gauges omitted while leader gauge still succeeds without error.
	mu.Lock()
	now = now.Add(time.Minute)
	mu.Unlock()
	families, err = reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := findMetric(t, families, "idekube_worker_workspaces", map[string]string{"worker": "w1"}); ok {
		t.Fatal("expired snapshot must not emit stale cluster gauges")
	}
	if v, ok := findMetric(t, families, "idekube_cluster_metrics_leader", map[string]string{"replica": "apiserver-0"}); !ok || v != 1 {
		t.Fatalf("leader gauge must remain emitted on stale snapshot, got (%v, %v)", v, ok)
	}
}

func TestCollectorTopKTeamCapPersonalCollapseAndDroppedCounter(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

	reg := prometheus.NewRegistry()
	dropped := registerCounterVec(reg, prometheus.CounterOpts{
		Name: "idekube_observability_cardinality_dropped_total",
		Help: "test",
	}, []string{"metric", "reason"})

	c := NewCollector("apiserver-0", nil)
	c.now = func() time.Time { return now }
	c.onDrop = func(metric, reason string, delta float64) {
		dropped.WithLabelValues(metric, reason).Add(delta)
	}
	reg.MustRegister(c)

	var teams []TeamMetrics
	// 1,000 personal teams -> must collapse into a single __personal__ series.
	for i := range 1000 {
		teams = append(teams, TeamMetrics{
			Worker:     "w1",
			TeamKey:    uuid.NewString(),
			TeamName:   fmt.Sprintf("student-%d@univ.edu", i),
			Personal:   true,
			Workspaces: 1,
			CPUm:       100,
			MemoryMB:   256,
			HasVolume:  true,
			VolUsedMB:  10,
			VolCapMB:   100,
		})
	}
	// 80 shared course teams -> Top-50 kept + 30 folded into __other__.
	for i := range 80 {
		teams = append(teams, TeamMetrics{
			Worker:     "w1",
			TeamKey:    uuid.NewString(),
			TeamName:   fmt.Sprintf("course-%03d", i),
			Personal:   false,
			Workspaces: int64(i + 1),
			CPUm:       int64((i + 1) * 500),
			MemoryMB:   int64((i + 1) * 1024),
			HasVolume:  true,
			VolUsedMB:  int64((i + 1) * 100),
			VolCapMB:   int64((i + 1) * 500),
		})
	}

	c.SetLeaderSnapshot(Snapshot{At: now, Teams: teams})

	families, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}

	// 1 (__personal__) + 50 (Top-K shared) + 1 (__other__) = 52 series!
	if got := countFamilySeries(families, "idekube_team_workspaces"); got != 52 {
		t.Fatalf("idekube_team_workspaces series count = %d, want 52", got)
	}
	if v, ok := findMetric(t, families, "idekube_team_workspaces", map[string]string{"worker": "w1", "team": TeamPersonalLabel}); !ok || v != 1000 {
		t.Fatalf("__personal__ workspaces = (%v, %v), want (1000, true)", v, ok)
	}
	// Bottom 30 shared teams (i=0..29 -> workspaces 1..30) sum to 30*31/2 = 465.
	if v, ok := findMetric(t, families, "idekube_team_workspaces", map[string]string{"worker": "w1", "team": TeamOtherLabel}); !ok || v != 465 {
		t.Fatalf("__other__ workspaces = (%v, %v), want (465, true)", v, ok)
	}
	// Top team (i=79 -> course-079, workspaces=80) must be kept.
	if v, ok := findMetric(t, families, "idekube_team_workspaces", map[string]string{"worker": "w1", "team": "course-079"}); !ok || v != 80 {
		t.Fatalf("course-079 workspaces = (%v, %v), want (80, true)", v, ok)
	}
	// Worker aggregate preserves exact total (1000 + 80*81/2 = 4240).
	if v, ok := findMetric(t, families, "idekube_worker_workspaces", map[string]string{"worker": "w1"}); !ok || v != 4240 {
		t.Fatalf("idekube_worker_workspaces = (%v, %v), want (4240, true)", v, ok)
	}
	// Dropped counter must record 30 folded teams.
	if v, ok := findMetric(t, families, "idekube_observability_cardinality_dropped_total", map[string]string{"metric": "idekube_team_workspaces", "reason": "cap_exceeded"}); !ok || v != 30 {
		t.Fatalf("dropped counter for team_workspaces = (%v, %v), want (30, true)", v, ok)
	}
}

func TestCollectorDetailedHardCap(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

	reg := prometheus.NewRegistry()
	dropped := registerCounterVec(reg, prometheus.CounterOpts{
		Name: "idekube_observability_cardinality_dropped_total",
		Help: "test",
	}, []string{"metric", "reason"})

	detailed := false
	c := NewCollector("apiserver-0", func() bool { return detailed })
	c.now = func() time.Time { return now }
	c.SetCaps(Caps{MaxTopTeams: 50, MaxDetailedWorkspaces: 5, MaxDetailedVolumes: 4, MaxNodesPerWorker: 10})
	c.onDrop = func(metric, reason string, delta float64) {
		dropped.WithLabelValues(metric, reason).Add(delta)
	}
	reg.MustRegister(c)

	var ws []DetailedWorkspaceMetrics
	var vols []DetailedVolumeMetrics
	for i := range 12 {
		ws = append(ws, DetailedWorkspaceMetrics{
			Worker: "w1", Workspace: fmt.Sprintf("ws-%02d", i), TeamKey: TeamPersonalLabel, Personal: true,
			CPUm: int64((i + 1) * 100), MemoryMB: 256,
		})
	}
	for i := range 9 {
		vols = append(vols, DetailedVolumeMetrics{
			Worker: "w1", Volume: fmt.Sprintf("vol-%02d", i), TeamKey: TeamPersonalLabel, Personal: true,
			UsedMB: int64((i + 1) * 50), CapacityMB: 1024,
		})
	}
	c.SetLeaderSnapshot(Snapshot{At: now, Workspaces: ws, Volumes: vols, TotalWorkspaces: 12, TotalVolumes: 9})

	// Default off -> zero per-workspace or per-volume series.
	families, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	if countFamilySeries(families, "idekube_workspace_cpu_cores") != 0 || countFamilySeries(families, "idekube_volume_used_bytes") != 0 {
		t.Fatal("detailed metrics must be omitted when workspace_metrics is false")
	}

	// Enabled -> strictly capped at 5 workspaces and 4 volumes, dropped counts recorded.
	detailed = true
	families, err = reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	if got := countFamilySeries(families, "idekube_workspace_cpu_cores"); got != 5 {
		t.Fatalf("capped workspace series = %d, want 5", got)
	}
	if got := countFamilySeries(families, "idekube_volume_used_bytes"); got != 4 {
		t.Fatalf("capped volume series = %d, want 4", got)
	}
	if v, ok := findMetric(t, families, "idekube_observability_cardinality_dropped_total", map[string]string{"metric": "idekube_workspace_cpu_cores", "reason": "cap_exceeded"}); !ok || v != 7 {
		t.Fatalf("dropped workspace count = (%v, %v), want (7, true)", v, ok)
	}
	if v, ok := findMetric(t, families, "idekube_observability_cardinality_dropped_total", map[string]string{"metric": "idekube_volume_used_bytes", "reason": "cap_exceeded"}); !ok || v != 5 {
		t.Fatalf("dropped volume count = (%v, %v), want (5, true)", v, ok)
	}
}

func TestCollectorSharedStorageDeduplication(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

	c := NewCollector("apiserver-0", nil)
	c.now = func() time.Time { return now }
	c.SetLeaderSnapshot(Snapshot{
		At: now,
		Storage: []StorageClassMetrics{
			// Nominal DB rows for shared NFS class (e.g. 7482 PVCs nominal = 149 TiB, 183 mounted).
			{Worker: "w1", StorageClass: "sfs-turbo", NominalMB: 150000000, MountedMB: 3660000, UnmountedMB: 146340000},
			// Two shared physical observations of the same 20 TiB / 413 GiB SFS Turbo backend -> must MAX, never SUM!
			{Worker: "w1", StorageClass: "sfs-turbo", Shared: true, PhysicalUsedMB: 422912, PhysicalCapacityMB: 20971520, HasPhysical: true},
			{Worker: "w1", StorageClass: "sfs-turbo", Shared: true, PhysicalUsedMB: 422900, PhysicalCapacityMB: 20971520, HasPhysical: true},
			// Two dedicated RWO block PVCs -> must SUM!
			{Worker: "w1", StorageClass: "ebs-ssd", NominalMB: 20480, MountedMB: 20480, UnmountedMB: 0},
			{Worker: "w1", StorageClass: "ebs-ssd", Shared: false, PhysicalUsedMB: 3000, PhysicalCapacityMB: 10240, HasPhysical: true},
			{Worker: "w1", StorageClass: "ebs-ssd", Shared: false, PhysicalUsedMB: 4500, PhysicalCapacityMB: 10240, HasPhysical: true},
		},
	})

	reg := prometheus.NewRegistry()
	reg.MustRegister(c)
	families, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	const mb = 1 << 20
	if v, ok := findMetric(t, families, "idekube_storage_bytes", map[string]string{"worker": "w1", "storage_class": "sfs-turbo", "kind": StoragePhysicalUsed}); !ok || v != 422912*mb {
		t.Fatalf("shared physical_used = (%v, %v), want (%v, true)", v, ok, float64(422912*mb))
	}
	if v, ok := findMetric(t, families, "idekube_storage_bytes", map[string]string{"worker": "w1", "storage_class": "sfs-turbo", "kind": StoragePhysicalCapacity}); !ok || v != 20971520*mb {
		t.Fatalf("shared physical_capacity = (%v, %v), want (%v, true)", v, ok, float64(20971520*mb))
	}
	if v, ok := findMetric(t, families, "idekube_storage_bytes", map[string]string{"worker": "w1", "storage_class": "sfs-turbo", "kind": StorageUnmountedRequested}); !ok || v != 146340000*mb {
		t.Fatalf("shared unmounted_requested = (%v, %v), want (%v, true)", v, ok, float64(146340000*mb))
	}
	if v, ok := findMetric(t, families, "idekube_storage_bytes", map[string]string{"worker": "w1", "storage_class": "ebs-ssd", "kind": StoragePhysicalUsed}); !ok || v != 7500*mb {
		t.Fatalf("RWO physical_used = (%v, %v), want (%v, true)", v, ok, float64(7500*mb))
	}
}

func TestActivityTierClassificationAndIdleMemory(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	old := now.Add(-20 * time.Minute)
	recent := now.Add(-2 * time.Minute)
	disc := now.Add(-10 * time.Minute)

	cases := []struct {
		name           string
		lastActive     time.Time
		disconnectedAt *time.Time
		rx, tx, cpu    int64
		gpu            int32
		want           string
	}{
		{"interactive browser", recent, nil, 0, 0, 10, 0, TierInteractiveActive},
		{"reconnected browser after disconnect", recent, &disc, 0, 0, 10, 0, TierInteractiveActive},
		{"headless outbound AI agent", old, &disc, 200, 1500, 15, 0, TierAgentOutboundActive},
		{"offline GPU training", old, &disc, 0, 0, 20, 45, TierComputeActive},
		{"offline CPU batch", old, &disc, 10, 10, 250, 0, TierComputeActive},
		{"open tab doing nothing", old, nil, 0, 0, 5, 0, TierIdleConnected},
		{"disconnected zombie", old, &disc, 0, 0, 5, 0, TierIdleZombie},
	}
	for _, tc := range cases {
		if got := ClassifyActivityTier(tc.lastActive, tc.disconnectedAt, tc.rx, tc.tx, tc.cpu, tc.gpu, now); got != tc.want {
			t.Errorf("%s: ClassifyActivityTier() = %q, want %q", tc.name, got, tc.want)
		}
	}

	c := NewCollector("apiserver-0", nil)
	c.now = func() time.Time { return now }
	c.SetLeaderSnapshot(Snapshot{
		At: now,
		ActivityTiers: []ActivityTierMetrics{
			{Worker: "w1", Tier: TierInteractiveActive, Workspaces: 50, MemoryMB: 50000},
			{Worker: "w1", Tier: TierAgentOutboundActive, Workspaces: 120, MemoryMB: 120000},
			{Worker: "w1", Tier: TierIdleConnected, Workspaces: 30, MemoryMB: 30720},
			{Worker: "w1", Tier: TierIdleZombie, Workspaces: 40, MemoryMB: 40960},
		},
	})
	reg := prometheus.NewRegistry()
	reg.MustRegister(c)
	families, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	if v, ok := findMetric(t, families, "idekube_workspaces_by_activity_tier", map[string]string{"worker": "w1", "tier": TierAgentOutboundActive}); !ok || v != 120 {
		t.Fatalf("agent_outbound_active = (%v, %v), want (120, true)", v, ok)
	}
	const mb = 1 << 20
	wantIdle := float64((30720 + 40960) * mb)
	if v, ok := findMetric(t, families, "idekube_workspace_idle_memory_bytes", map[string]string{"worker": "w1"}); !ok || v != wantIdle {
		t.Fatalf("idle_memory_bytes = (%v, %v), want (%v, true)", v, ok, wantIdle)
	}
}

func TestVolumeChangeFilter(t *testing.T) {
	t.Parallel()
	t0 := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

	// < 1% change within 4 minutes -> SKIP write.
	if ShouldUpdateVolume(t0, t0.Add(time.Minute), 5000, 10000, 5050, 10000, "sfs", "sfs", true, true, false, 90) {
		t.Fatal("expected <1% change within 4m to be skipped")
	}
	// Out-of-order older sample -> SKIP write.
	if ShouldUpdateVolume(t0, t0.Add(-time.Second), 5000, 10000, 9500, 10000, "sfs", "sfs", true, true, false, 90) {
		t.Fatal("expected out-of-order older sample to be skipped")
	}
	// >= 1% change within 4 minutes -> WRITE.
	if !ShouldUpdateVolume(t0, t0.Add(time.Minute), 5000, 10000, 5100, 10000, "sfs", "sfs", true, true, false, 90) {
		t.Fatal("expected >=1% change to trigger write")
	}
	// After >4 minutes with 0 change -> WRITE (heartbeat refresh before 5m fresh expiry).
	if !ShouldUpdateVolume(t0, t0.Add(4*time.Minute+time.Second), 5000, 10000, 5000, 10000, "sfs", "sfs", true, true, false, 90) {
		t.Fatal("expected >4m heartbeat refresh to trigger write")
	}
	// Crossing volume-full threshold (89.5% -> 90.0%, only 0.5% delta!) -> MUST WRITE so alert fires!
	if !ShouldUpdateVolume(t0, t0.Add(time.Minute), 8950, 10000, 9000, 10000, "ebs", "ebs", false, false, false, 90) {
		t.Fatal("expected alert-threshold crossing up to bypass <1% filter")
	}
	// Crossing alert-clear hysteresis threshold (85.2% -> 84.8%, only 0.4% delta!) -> MUST WRITE so alert clears!
	if !ShouldUpdateVolume(t0, t0.Add(time.Minute), 8520, 10000, 8480, 10000, "ebs", "ebs", false, false, true, 90) {
		t.Fatal("expected alert-clear threshold crossing down to bypass <1% filter")
	}
	// Metadata change (shared flag) -> WRITE.
	if !ShouldUpdateVolume(t0, t0.Add(time.Minute), 5000, 10000, 5000, 10000, "sfs", "sfs", false, true, false, 90) {
		t.Fatal("expected shared flag change to trigger write")
	}
}

func TestTelemetrySummaryAndDuplicateRegistrationSafety(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

	// Pre-register shared meta-metrics (simulating Wave 2 core/metrics registering them first).
	reg := prometheus.NewRegistry()
	const help = "Metric observations folded or dropped by runtime cardinality caps"
	existingDrop := prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "idekube_observability_cardinality_dropped_total",
		Help: help,
	}, []string{"metric", "reason"})
	reg.MustRegister(existingDrop)

	reused := registerCounterVec(reg, prometheus.CounterOpts{
		Name: "idekube_observability_cardinality_dropped_total",
		Help: help,
	}, []string{"metric", "reason"})
	if reused != existingDrop {
		t.Fatal("registerCounterVec must reuse pre-registered CounterVec without panicking")
	}

	// Differing help strings still never panic and can be rebound via SetMetaMetrics.
	_ = registerCounterVec(reg, prometheus.CounterOpts{
		Name: "idekube_observability_cardinality_dropped_total",
		Help: "different help text",
	}, []string{"metric", "reason"})

	o := &Observability{
		replica:   "apiserver-0",
		collector: NewCollector("apiserver-0", nil),
	}
	o.SetMetaMetrics(existingDrop, nil, nil)
	o.collector.now = func() time.Time { return now }
	o.collector.SetLeaderSnapshot(Snapshot{
		At: now,
		WorkerOverview: []WorkerInfo{
			{Name: "w1", State: "active", Online: true},
		},
		Workers: []WorkerMetrics{
			{Worker: "w1", Workspaces: 5, CPUm: 2500, MemoryMB: 4096, RxBps: 100, TxBps: 200},
		},
		WorkspacesByPhase: map[string]int64{"running": 5, "stopped": 10},
		ActivityTiers: []ActivityTierMetrics{
			{Worker: "w1", Tier: TierInteractiveActive, Workspaces: 3, MemoryMB: 2048},
			{Worker: "w1", Tier: TierIdleZombie, Workspaces: 2, MemoryMB: 2048},
		},
		Storage: []StorageClassMetrics{
			{Worker: "w1", StorageClass: "sfs", Shared: true, NominalMB: 10000, MountedMB: 2000, UnmountedMB: 8000, PhysicalUsedMB: 500, PhysicalCapacityMB: 20000, HasPhysical: true},
		},
		Drift: []DriftMetric{
			{Worker: "w1", Kind: DriftOrphanUnmountedPVC, Count: 4},
		},
	})

	summary, err := o.Summary(context.Background())
	if err != nil {
		t.Fatalf("Summary returned error: %v", err)
	}
	raw, err := json.Marshal(summary)
	if err != nil {
		t.Fatalf("json.Marshal(summary) failed: %v", err)
	}
	if !summary.Leader || summary.WorkspacesByPhase["running"] != 5 || summary.Drift[DriftOrphanUnmountedPVC] != 4 || summary.IdleMemoryBytes != 2048*(1<<20) {
		t.Fatalf("unexpected summary payload: %s", string(raw))
	}
}

func TestSnapshotRefreshCoalescesUsage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		wake := make(chan struct{}, 1)
		var runs atomic.Int32
		go runSnapshots(ctx, wake, func() { runs.Add(1) })
		synctest.Wait()
		for range 100 {
			select {
			case wake <- struct{}{}:
			default:
			}
			synctest.Wait()
		}
		if runs := runs.Load(); runs != 1 {
			t.Fatalf("usage notifications triggered %d initial snapshots", runs)
		}
		time.Sleep(minRefreshInterval)
		synctest.Wait()
		if runs := runs.Load(); runs != 2 {
			t.Fatalf("got %d snapshots after coalescing, want 2", runs)
		}
		time.Sleep(snapshotInterval)
		synctest.Wait()
		if runs := runs.Load(); runs != 3 {
			t.Fatalf("got %d snapshots including periodic refresh, want 3", runs)
		}
	})
}

func TestUsageConversionSaturates(t *testing.T) {
	snap := Snapshot{
		Workers: []WorkerMetrics{{Worker: "w", MemoryMB: math.MaxInt64}},
		Storage: []StorageClassMetrics{{Worker: "w", PhysicalUsedMB: math.MaxInt64}},
		ActivityTiers: []ActivityTierMetrics{
			{Worker: "w", Tier: TierIdleConnected, MemoryMB: math.MaxInt64},
			{Worker: "w", Tier: TierIdleZombie, MemoryMB: math.MaxInt64},
		},
	}
	summary := buildTelemetrySummary(snap, "r", true, false)
	if summary.Workers[0].MemoryBytes != math.MaxInt64 || summary.Storage[0].PhysicalUsedBytes != math.MaxInt64 ||
		summary.IdleMemoryBytes != math.MaxInt64 || summary.Workers[0].IdleMemoryBytes != math.MaxInt64 {
		t.Fatalf("telemetry overflow: %+v", summary)
	}
	now := time.Now()
	if !ShouldUpdateVolume(now, now, 0, math.MaxInt64, math.MaxInt64, math.MaxInt64, "", "", false, false, false, 90) {
		t.Fatal("full volume was filtered out")
	}
}
