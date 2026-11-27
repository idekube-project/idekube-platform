package workspace

import (
	"testing"
	"time"

	"github.com/google/uuid"

	workers "github.com/idekube-project/idekube-platform/backend/modules/worker"
	"github.com/idekube-project/idekube-platform/backend/modules/workspace/store"
)

func TestIdleFromRow(t *testing.T) {
	t.Parallel()
	cfg := Settings{IdleTimeoutS: 3600, IdleTimeoutMaxS: 7200, TeamIdleTimeoutMaxS: 86400}

	plain := idleFromRow(cfg, nil)
	if plain.DefaultS != 3600 || plain.MaxS != 7200 || plain.StrictIdle || plain.DisconnectTimeoutS != 0 || plain.MaxRuntimeS != 0 {
		t.Fatalf("unexpected defaults: %+v", plain)
	}

	// Disconnect timeout is inactive when strict_idle is off, while preserved on Team.
	inactive := idleFromRow(cfg, &store.WorkspaceIdleLimit{
		IdleTimeoutS:       new(int32(1800)),
		IdleTimeoutMaxS:    new(int32(10800)),
		StrictIdle:         false,
		DisconnectTimeoutS: 300,
		MaxRuntimeS:        14400,
	})
	if inactive.DefaultS != 1800 || inactive.MaxS != 10800 {
		t.Fatalf("unexpected idle limits: %+v", inactive)
	}
	if inactive.StrictIdle || inactive.DisconnectTimeoutS != 0 {
		t.Fatalf("expected disconnect timeout inactive when strict_idle is false: %+v", inactive)
	}
	if inactive.Team.DisconnectTimeoutS != 300 || inactive.MaxRuntimeS != 14400 {
		t.Fatalf("unexpected team/max runtime fields: %+v", inactive)
	}

	// Strict idle activates disconnect timeout and ceiling still caps team max.
	strict := idleFromRow(Settings{IdleTimeoutS: 3600, IdleTimeoutMaxS: 7200, TeamIdleTimeoutMaxS: 3600}, &store.WorkspaceIdleLimit{
		IdleTimeoutS:       new(int32(7200)),
		IdleTimeoutMaxS:    new(int32(10800)),
		StrictIdle:         true,
		DisconnectTimeoutS: 600,
		MaxRuntimeS:        28800,
	})
	if strict.MaxS != 3600 || strict.DefaultS != 3600 {
		t.Fatalf("expected ceiling to cap max and default to 3600, got %+v", strict)
	}
	if !strict.StrictIdle || strict.DisconnectTimeoutS != 600 || strict.MaxRuntimeS != 28800 {
		t.Fatalf("unexpected strict idle values: %+v", strict)
	}
}

func TestComputeLifecycle(t *testing.T) {
	t.Parallel()
	base := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	started := base.Add(-10 * time.Minute)
	disconnected := base.Add(-2 * time.Minute)

	// Stopped workspace: effective limits reported, all deadlines and disconnected_at nil.
	stopped := computeLifecycle(
		store.Workspace{Desired: "stopped", IdleTimeoutS: 3600, LastActiveAt: base, StartedAt: &started, DisconnectedAt: &disconnected},
		true,
		IdleOut{MaxS: 1800, StrictIdle: true, DisconnectTimeoutS: 300, MaxRuntimeS: 7200},
	)
	if stopped.EffectiveIdleTimeoutS != 1800 || stopped.DisconnectTimeoutS != 300 || stopped.EffectiveMaxRuntimeS != 7200 {
		t.Fatalf("unexpected stopped effective policy: %+v", stopped)
	}
	if stopped.IdleStopAt != nil || stopped.MaxRuntimeStopAt != nil || stopped.DisconnectedAt != nil {
		t.Fatalf("expected nil deadlines for stopped workspace: %+v", stopped)
	}

	// Running workspace capped by tighter team max_s.
	capped := computeLifecycle(
		store.Workspace{Desired: "running", IdleTimeoutS: 7200, LastActiveAt: base, StartedAt: &started},
		true,
		IdleOut{MaxS: 1800},
	)
	if capped.EffectiveIdleTimeoutS != 1800 {
		t.Fatalf("expected effective timeout 1800, got %d", capped.EffectiveIdleTimeoutS)
	}
	if capped.IdleStopAt == nil || !capped.IdleStopAt.Equal(base.Add(30*time.Minute)) {
		t.Fatalf("unexpected idle stop at: %v", capped.IdleStopAt)
	}

	// Strict idle with earlier disconnect deadline wins IdleStopAt.
	strict := computeLifecycle(
		store.Workspace{Desired: "running", IdleTimeoutS: 3600, LastActiveAt: base, StartedAt: &started, DisconnectedAt: &disconnected},
		true,
		IdleOut{MaxS: 3600, StrictIdle: true, DisconnectTimeoutS: 300, MaxRuntimeS: 3600},
	)
	wantDisconnectStop := disconnected.Add(5 * time.Minute)
	if strict.IdleStopAt == nil || !strict.IdleStopAt.Equal(wantDisconnectStop) {
		t.Fatalf("expected disconnect deadline %v, got %v", wantDisconnectStop, strict.IdleStopAt)
	}
	if strict.DisconnectedAt == nil || !strict.DisconnectedAt.Equal(disconnected) {
		t.Fatalf("expected disconnected_at %v, got %v", disconnected, strict.DisconnectedAt)
	}
	wantMaxStop := started.Add(time.Hour)
	if strict.MaxRuntimeStopAt == nil || !strict.MaxRuntimeStopAt.Equal(wantMaxStop) {
		t.Fatalf("expected max runtime stop %v, got %v", wantMaxStop, strict.MaxRuntimeStopAt)
	}

	// Strict idle with earlier inactivity deadline wins over later disconnect deadline.
	inactivityEarlier := computeLifecycle(
		store.Workspace{Desired: "running", IdleTimeoutS: 120, LastActiveAt: base.Add(-100 * time.Second), StartedAt: &started, DisconnectedAt: &base},
		true,
		IdleOut{MaxS: 3600, StrictIdle: true, DisconnectTimeoutS: 600},
	)
	wantIdleStop := base.Add(20 * time.Second)
	if inactivityEarlier.IdleStopAt == nil || !inactivityEarlier.IdleStopAt.Equal(wantIdleStop) {
		t.Fatalf("expected inactivity deadline %v, got %v", wantIdleStop, inactivityEarlier.IdleStopAt)
	}

	// Worker without domain: no idle/disconnect reclamation, but max runtime still applies.
	noDomain := computeLifecycle(
		store.Workspace{Desired: "running", IdleTimeoutS: 1800, LastActiveAt: base, StartedAt: &started, DisconnectedAt: &disconnected},
		false,
		IdleOut{MaxS: 1800, StrictIdle: true, DisconnectTimeoutS: 300, MaxRuntimeS: 3600},
	)
	if noDomain.EffectiveIdleTimeoutS != 0 || noDomain.DisconnectTimeoutS != 0 || noDomain.IdleStopAt != nil || noDomain.DisconnectedAt != nil {
		t.Fatalf("expected idle/disconnect disabled without worker domain: %+v", noDomain)
	}
	if noDomain.EffectiveMaxRuntimeS != 3600 || noDomain.MaxRuntimeStopAt == nil || !noDomain.MaxRuntimeStopAt.Equal(wantMaxStop) {
		t.Fatalf("expected max runtime active without worker domain: %+v", noDomain)
	}

	// Idle timeout 0 (never) with no team cap yields nil IdleStopAt unless disconnected.
	never := computeLifecycle(
		store.Workspace{Desired: "running", IdleTimeoutS: 0, LastActiveAt: base, StartedAt: &started},
		true,
		IdleOut{MaxS: 0, StrictIdle: true, DisconnectTimeoutS: 300},
	)
	if never.EffectiveIdleTimeoutS != 0 || never.IdleStopAt != nil {
		t.Fatalf("expected no idle stop while connected with timeout 0: %+v", never)
	}
}

func TestPendingRequeueBackoff(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

	if got := pendingRequeue(nil, now); got != 15*time.Second {
		t.Fatalf("nil startedAt = %v, want 15s", got)
	}
	recent := now.Add(-10 * time.Second)
	if got := pendingRequeue(&recent, now); got != 15*time.Second {
		t.Fatalf("10s elapsed = %v, want 15s", got)
	}
	mid := now.Add(-45 * time.Second)
	if got := pendingRequeue(&mid, now); got != 30*time.Second {
		t.Fatalf("45s elapsed = %v, want 30s", got)
	}
	long := now.Add(-2 * time.Minute)
	if got := pendingRequeue(&long, now); got != 60*time.Second {
		t.Fatalf("2m elapsed = %v, want 60s", got)
	}
}

func TestBandwidthCapValidation(t *testing.T) {
	t.Parallel()
	i64 := func(v int64) *int64 { return &v }

	// Uncapped platform allows nil, 0, or arbitrary positive values.
	if got, err := resolveBandwidth(0, nil); err != nil || got != 0 {
		t.Fatalf("uncapped nil = (%d, %v), want (0, nil)", got, err)
	}
	if got, err := resolveBandwidth(0, i64(500)); err != nil || got != 500 {
		t.Fatalf("uncapped 500 = (%d, %v), want (500, nil)", got, err)
	}

	// Platform cap applies as default and rejects 0 (unlimited) or values above cap.
	if got, err := resolveBandwidth(100, nil); err != nil || got != 100 {
		t.Fatalf("capped nil = (%d, %v), want (100, nil)", got, err)
	}
	if got, err := resolveBandwidth(100, i64(50)); err != nil || got != 50 {
		t.Fatalf("capped 50 = (%d, %v), want (50, nil)", got, err)
	}
	if got, err := resolveBandwidth(100, i64(100)); err != nil || got != 100 {
		t.Fatalf("capped 100 = (%d, %v), want (100, nil)", got, err)
	}
	if _, err := resolveBandwidth(100, i64(0)); err == nil {
		t.Fatal("expected error when asking for 0 under platform cap")
	}
	if _, err := resolveBandwidth(100, i64(101)); err == nil {
		t.Fatal("expected error when asking for 101 under platform cap 100")
	}
}

func TestPlacementCacheAdjustAndEvict(t *testing.T) {
	t.Parallel()
	workerID := uuid.New()
	s := &Workspaces{
		read: map[uuid.UUID]revisionsRead{
			workerID: {at: time.Now()},
		},
		loadMap: map[uuid.UUID]workers.Load{
			workerID: {Count: 1, Running: 1, CPUm: 1000, MemoryMB: 2048, Devices: map[string]int64{"gpu": 1}},
		},
		loadAt: time.Now(),
	}

	s.adjustLoad(nil, workerID, 1, 1, 2000, 4096, map[string]int64{"gpu": 2})
	got := s.loadMap[workerID]
	if got.Count != 2 || got.Running != 2 || got.CPUm != 3000 || got.MemoryMB != 6144 || got.Devices["gpu"] != 3 {
		t.Fatalf("unexpected load after positive delta: %+v", got)
	}

	// Negative deltas clamp at zero and delete drained device entries.
	s.adjustLoad(nil, workerID, -5, -5, -9999, -9999, map[string]int64{"gpu": -5})
	got = s.loadMap[workerID]
	if got.Count != 0 || got.Running != 0 || got.CPUm != 0 || got.MemoryMB != 0 || len(got.Devices) != 0 {
		t.Fatalf("unexpected load after negative delta clamp: %+v", got)
	}

	s.forgetWorker(workerID)
	if _, ok := s.read[workerID]; ok {
		t.Fatal("expected worker evicted from revisions read map")
	}
	if _, ok := s.loadMap[workerID]; ok {
		t.Fatal("expected worker evicted from placement load cache")
	}
}
