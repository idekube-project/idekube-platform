package workspace

import (
	"cmp"
	"context"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/module"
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

func TestForgetWorkerEvictsCaches(t *testing.T) {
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

	s.forgetWorker(workerID)
	if _, ok := s.read[workerID]; ok {
		t.Fatal("expected worker evicted from revisions read map")
	}
	if _, ok := s.loadMap[workerID]; ok {
		t.Fatal("expected worker evicted from placement load cache")
	}
}

func TestLoadsBypassCacheInActiveTx(t *testing.T) {
	if testing.Short() {
		t.Skip("extended test")
	}
	baseURL := cmp.Or(os.Getenv("IDEKUBE_TEST_DATABASE_URL"), "postgresql://idekube:idekube@127.0.0.1:5432/idekube_test")
	schemaName := "ws_load_test_" + strings.ReplaceAll(uuid.NewString()[:12], "-", "")
	admin, err := db.Open(t.Context(), baseURL)
	if err != nil {
		t.Skipf("postgres unavailable: %v", err)
	}
	if err := admin.Ping(t.Context()); err != nil {
		admin.Close()
		t.Skipf("postgres unavailable: %v", err)
	}
	if _, err := admin.Exec(t.Context(), "CREATE SCHEMA "+schemaName); err != nil {
		admin.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+schemaName+" CASCADE")
		admin.Close()
	})
	parsed, err := url.Parse(baseURL)
	if err != nil {
		t.Fatal(err)
	}
	q := parsed.Query()
	q.Set("search_path", schemaName)
	parsed.RawQuery = q.Encode()
	pool, err := db.Open(t.Context(), parsed.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)

	if _, err := pool.Exec(t.Context(), `
		CREATE TABLE workspaces (
			id varchar(16) PRIMARY KEY,
			worker_id uuid NOT NULL,
			desired varchar(16) NOT NULL,
			cpu_m integer NOT NULL DEFAULT 0,
			memory_mb integer NOT NULL DEFAULT 0,
			gpu integer NOT NULL DEFAULT 0,
			accelerator varchar(64) NOT NULL DEFAULT '',
			accelerators jsonb NOT NULL DEFAULT '[]'::jsonb,
			deleted_at timestamptz
		)`); err != nil {
		t.Fatal(err)
	}

	workerID := uuid.New()
	s := &Workspaces{
		d: &module.Deps{Pool: pool},
		loadMap: map[uuid.UUID]workers.Load{
			workerID: {Count: 99, Running: 99, CPUm: 99000, MemoryMB: 99000, Devices: map[string]int64{"a100": 99}},
		},
		loadAt: time.Now(),
	}

	tx := db.Begin(pool)
	defer tx.Rollback(t.Context())
	if _, err := tx.Exec(t.Context(), `
		INSERT INTO workspaces (id, worker_id, desired, cpu_m, memory_mb, gpu, accelerator, accelerators)
		VALUES ('ws-uncommitted', $1, 'running', 2000, 4096, 2, 'a100', '[{"class":"a100","count":2}]'::jsonb)
	`, workerID); err != nil {
		t.Fatal(err)
	}

	// Active tx must bypass the warm loadMap and see the uncommitted row via both loads and loadOne.
	all, err := s.loads(t.Context(), tx)
	if err != nil {
		t.Fatalf("loads(tx): %v", err)
	}
	got := all[workerID]
	if got.Count != 1 || got.Running != 1 || got.CPUm != 2000 || got.MemoryMB != 4096 || got.Devices["a100"] != 2 {
		t.Fatalf("loads(tx) = %+v, want Count=1 Running=1 CPUm=2000 MemoryMB=4096 a100=2", got)
	}

	one, err := s.loadOne(t.Context(), tx, workerID)
	if err != nil {
		t.Fatalf("loadOne(tx): %v", err)
	}
	if one.Count != 1 || one.Running != 1 || one.CPUm != 2000 || one.MemoryMB != 4096 || one.Devices["a100"] != 2 {
		t.Fatalf("loadOne(tx) = %+v, want Count=1 Running=1 CPUm=2000 MemoryMB=4096 a100=2", one)
	}

	// Shared cache must NOT have been mutated by the active tx read.
	s.loadMu.Lock()
	cached := s.loadMap[workerID]
	s.loadMu.Unlock()
	if cached.Count != 99 || cached.Devices["a100"] != 99 {
		t.Fatalf("active tx mutated shared loadMap: %+v", cached)
	}

	// Rolling back leaves DB empty; non-tx BeginRead refreshes shared cache without seeing rolled-back row.
	tx.Rollback(t.Context())
	s.loadMu.Lock()
	s.loadAt = time.Time{}
	s.loadMu.Unlock()

	readTx := db.BeginRead(pool, pool)
	defer readTx.Rollback(t.Context())
	after, err := s.loads(t.Context(), readTx)
	if err != nil {
		t.Fatalf("loads(readTx): %v", err)
	}
	if after[workerID].Count != 0 {
		t.Fatalf("rolled-back row leaked into non-tx loads: %+v", after[workerID])
	}
}
