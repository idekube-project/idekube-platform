package workspace

import (
	"context"
	"fmt"
	"math"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
	"go.opentelemetry.io/otel/trace"

	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/events"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/modules/team"
	"github.com/idekube-project/idekube-platform/backend/modules/workspace/store"
	"github.com/idekube-project/idekube-platform/backend/worker"
)

func TestUsageSessionsLifecycleAndOrphanFreeSettlement(t *testing.T) {
	pool, s, _ := setupWorkspaceLockDB(t)
	ctx := t.Context()

	userID, teamID, workerID := uuid.New(), uuid.New(), uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO users (id, username) VALUES ($1, 'alice')`, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO teams (id, name) VALUES ($1, 'lab')`, teamID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO workers (id, name, seen_at) VALUES ($1, 'w1', now())`, workerID); err != nil {
		t.Fatal(err)
	}

	specJSON := `{"name":"base","image":"ubuntu:24.04","resources":{"cpu_m":2000,"memory_mb":4096}}`
	t0 := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	if _, err := pool.Exec(ctx, `
		INSERT INTO workspaces (id, team_id, created_by, name, worker_id, spec, cpu_m, memory_mb, gpu, accelerator, accelerators, desired, phase, started_at, last_active_at, end_user_subject)
		VALUES ('ws-sess', $1, $2, 'dev', $3, $4::jsonb, 2000, 4096, 1, 'a100', '[{"class":"a100","count":1}]'::jsonb, 'running', 'running', $5, $5, 'student-7')
	`, teamID, userID, workerID, specJSON, t0); err != nil {
		t.Fatal(err)
	}

	ws, err := store.New(pool).GetWorkspace(ctx, "ws-sess")
	if err != nil {
		t.Fatal(err)
	}

	// 1. Opening the same session twice is idempotent.
	if err := db.In(ctx, pool, func(tx *db.Tx) error {
		if err := openUsageSession(ctx, tx, ws.Workspace, t0); err != nil {
			return err
		}
		return openUsageSession(ctx, tx, ws.Workspace, t0)
	}); err != nil {
		t.Fatalf("openUsageSession: %v", err)
	}
	sessions, err := store.New(pool).ListWorkspaceUsageSessions(ctx, "ws-sess")
	if err != nil || len(sessions) != 1 {
		t.Fatalf("sessions after duplicate open = %d (err=%v), want 1", len(sessions), err)
	}
	if sessions[0].EndUserSubject != "student-7" {
		t.Fatalf("end_user_subject = %q, want student-7", sessions[0].EndUserSubject)
	}

	// 2. Mid-run checkpoint at t0 + 30m settles exact 0.5h.
	t1 := t0.Add(30 * time.Minute)
	var settled map[string]float64
	if err := db.In(ctx, pool, func(tx *db.Tx) error {
		var serr error
		settled, serr = s.settle(ctx, tx, teamID, t1)
		return serr
	}); err != nil {
		t.Fatalf("settle mid-run: %v", err)
	}
	if math.Abs(settled["cpu_m"]-1000) > 1e-6 || math.Abs(settled["memory_mb"]-2048) > 1e-6 || math.Abs(settled[team.Devices("a100")]-0.5) > 1e-6 {
		t.Fatalf("mid-run settled = %+v, want cpu_m=1000 memory_mb=2048 gpu:a100=0.5", settled)
	}

	// 3. Close session #1 at t0 + 45m, open resized session #2 (4000m CPU, 0 GPU) for a
	// short 36-second burst (0.01h), close it, AND delete the workspace row BEFORE settle runs!
	t2 := t0.Add(45 * time.Minute)
	t3 := t2.Add(36 * time.Second)
	if err := db.In(ctx, pool, func(tx *db.Tx) error {
		if err := closeUsageSession(ctx, tx, "ws-sess", t2, "starting"); err != nil {
			return err
		}
		ws2 := ws.Workspace
		ws2.Generation++
		ws2.Claims++
		ws2.CPUm = 4000
		ws2.MemoryMB = 8192
		ws2.GPU = 0
		ws2.Accelerator = ""
		ws2.Accelerators = []byte("[]")
		if err := openUsageSession(ctx, tx, ws2, t2); err != nil {
			return err
		}
		if err := closeUsageSession(ctx, tx, "ws-sess", t3, "stopped"); err != nil {
			return err
		}
		return s.finalize(ctx, tx, "ws-sess")
	}); err != nil {
		t.Fatalf("short run + delete: %v", err)
	}

	// 4. Settle AFTER workspace deletion must still settle session #1's remaining 15m (0.25h)
	// AND session #2's 36s (0.01h) without losing either row.
	if err := db.In(ctx, pool, func(tx *db.Tx) error {
		var serr error
		settled, serr = s.settle(ctx, tx, teamID, t3.Add(time.Minute))
		return serr
	}); err != nil {
		t.Fatalf("post-delete settle: %v", err)
	}
	wantCPU := 2000*0.25 + 4000*0.01 // 540
	wantMem := 4096*0.25 + 8192*0.01 // 1105.92
	wantGPU := 1 * 0.25              // 0.25
	if math.Abs(settled["cpu_m"]-wantCPU) > 1e-4 || math.Abs(settled["memory_mb"]-wantMem) > 1e-4 || math.Abs(settled[team.Devices("a100")]-wantGPU) > 1e-4 {
		t.Fatalf("post-delete settled = %+v, want cpu_m=%v memory_mb=%v gpu:a100=%v", settled, wantCPU, wantMem, wantGPU)
	}

	// 5. Subsequent settle returns zero (no double-settlement).
	if err := db.In(ctx, pool, func(tx *db.Tx) error {
		var serr error
		settled, serr = s.settle(ctx, tx, teamID, t3.Add(2*time.Minute))
		return serr
	}); err != nil {
		t.Fatalf("idempotent settle: %v", err)
	}
	if settled["cpu_m"] != 0 || settled["memory_mb"] != 0 || settled[team.Traffic] != 0 {
		t.Fatalf("expected zero on re-settle, got %+v", settled)
	}

	// 6. markUnreachable closes open usage sessions so unreachable workers never over-bill.
	if _, err := pool.Exec(ctx, `UPDATE workers SET seen_at = now() - interval '10 minutes' WHERE id = $1`, workerID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO workspaces (id, team_id, created_by, name, worker_id, spec, cpu_m, memory_mb, desired, phase, started_at, last_active_at)
		VALUES ('ws-unreach', $1, $2, 'stale', $3, $4::jsonb, 1000, 2048, 'running', 'running', $5, $5)
	`, teamID, userID, workerID, specJSON, t0); err != nil {
		t.Fatal(err)
	}
	wsUnreach, err := store.New(pool).GetWorkspace(ctx, "ws-unreach")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.In(ctx, pool, func(tx *db.Tx) error {
		return openUsageSession(ctx, tx, wsUnreach.Workspace, t0)
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.markUnreachable(ctx, nil); err != nil {
		t.Fatalf("markUnreachable: %v", err)
	}
	unreachSessions, err := store.New(pool).ListWorkspaceUsageSessions(ctx, "ws-unreach")
	if err != nil || len(unreachSessions) != 1 || unreachSessions[0].StoppedAt == nil || unreachSessions[0].CloseReason != "unreachable" {
		t.Fatalf("expected unreachable session closed, got %+v (err=%v)", unreachSessions, err)
	}
}

func TestMeterReportMonotonicTrafficAndCrossWorkerIsolation(t *testing.T) {
	pool, s, _ := setupWorkspaceLockDB(t)
	ctx := t.Context()

	userID, teamID, workerA, workerB := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO users (id, username) VALUES ($1, 'alice')`, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO teams (id, name) VALUES ($1, 'lab')`, teamID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO workers (id, name, seen_at) VALUES ($1, 'wa', now()), ($2, 'wb', now())`, workerA, workerB); err != nil {
		t.Fatal(err)
	}
	specJSON := `{"name":"base","image":"ubuntu:24.04","resources":{"cpu_m":1000,"memory_mb":1024}}`
	if _, err := pool.Exec(ctx, `
		INSERT INTO workspaces (id, team_id, created_by, name, worker_id, spec, cpu_m, memory_mb, desired, phase)
		VALUES ('ws-a', $1, $2, 'a', $3, $4::jsonb, 1000, 1024, 'running', 'running')
	`, teamID, userID, workerA, specJSON); err != nil {
		t.Fatal(err)
	}

	// 1. Report with duplicate (ws-a, pod-1) rows in one batch deduplicates cleanly.
	if _, err := s.meterReport(ctx, workerA, &workerv1.MeterReport{
		Boot: "boot-1", Sequence: 1,
		Workspaces: []*workerv1.WorkspaceMeter{
			{Id: "ws-a", PodUid: "pod-1", NetworkRxBytesTotal: 1000, NetworkTxBytesTotal: 500},
			{Id: "ws-a", PodUid: "pod-1", NetworkRxBytesTotal: 3600, NetworkTxBytesTotal: 1800},
		},
	}); err != nil {
		t.Fatalf("meterReport batch 1: %v", err)
	}

	// 2. Spoofed report from workerB targeting workerA's workspace is ignored.
	if _, err := s.meterReport(ctx, workerB, &workerv1.MeterReport{
		Boot: "evil", Sequence: 99,
		Workspaces: []*workerv1.WorkspaceMeter{
			{Id: "ws-a", PodUid: "pod-1", NetworkRxBytesTotal: 999999999, NetworkTxBytesTotal: 999999999},
		},
	}); err != nil {
		t.Fatalf("meterReport cross-worker: %v", err)
	}

	// 3. Replayed / regressed counters do not shrink totals.
	if _, err := s.meterReport(ctx, workerA, &workerv1.MeterReport{
		Boot: "boot-1", Sequence: 2,
		Workspaces: []*workerv1.WorkspaceMeter{
			{Id: "ws-a", PodUid: "pod-1", NetworkRxBytesTotal: 100, NetworkTxBytesTotal: 50},
		},
	}); err != nil {
		t.Fatalf("meterReport regressed: %v", err)
	}

	// Settle: 3600 + 1800 = 5400 bytes -> 5400/3600 = 1.5 traffic unit-hours.
	var settled map[string]float64
	if err := db.In(ctx, pool, func(tx *db.Tx) error {
		var err error
		settled, err = s.settle(ctx, tx, teamID, time.Now())
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if math.Abs(settled[team.Traffic]-1.5) > 1e-9 {
		t.Fatalf("first traffic settle = %v, want 1.5 (5400/3600)", settled[team.Traffic])
	}

	// 4. Pod restart (new pod_uid) starts from 0 and accumulates independently alongside pod-1 growth.
	if _, err := s.meterReport(ctx, workerA, &workerv1.MeterReport{
		Boot: "boot-1", Sequence: 3,
		Workspaces: []*workerv1.WorkspaceMeter{
			{Id: "ws-a", PodUid: "pod-1", NetworkRxBytesTotal: 7200, NetworkTxBytesTotal: 1800}, // +3600
			{Id: "ws-a", PodUid: "pod-2", NetworkRxBytesTotal: 1800, NetworkTxBytesTotal: 1800}, // +3600
		},
	}); err != nil {
		t.Fatalf("meterReport pod-2: %v", err)
	}
	if err := db.In(ctx, pool, func(tx *db.Tx) error {
		var err error
		settled, err = s.settle(ctx, tx, teamID, time.Now())
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if math.Abs(settled[team.Traffic]-2.0) > 1e-9 {
		t.Fatalf("second traffic settle = %v, want 2.0 (7200/3600)", settled[team.Traffic])
	}

	// 5. Legacy Usage fallback works before worker advertises meter.v1 (and ignores same-timestamp replays),
	// then becomes a no-op once meter.v1 is advertised.
	usageMsg := &workerv1.Usage{
		At: 1700000000,
		Workspaces: []*workerv1.WorkspaceUsage{
			{Id: "ws-a", NetworkRxBytes: 1800, NetworkTxBytes: 1800},
		},
	}
	if err := s.RecordUsageTraffic(ctx, workerA, usageMsg); err != nil {
		t.Fatalf("RecordUsageTraffic first: %v", err)
	}
	if err := s.RecordUsageTraffic(ctx, workerA, usageMsg); err != nil {
		t.Fatalf("RecordUsageTraffic replay: %v", err)
	}
	if err := db.In(ctx, pool, func(tx *db.Tx) error {
		var err error
		settled, err = s.settle(ctx, tx, teamID, time.Now())
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if math.Abs(settled[team.Traffic]-1.0) > 1e-9 {
		t.Fatalf("fallback traffic settle = %v, want 1.0 (3600/3600)", settled[team.Traffic])
	}

	s.Reconciler.Bind(pool, nil)
	s.volumes.Reconciler.Bind(pool, nil)
	detach := s.workers.Registry.Attach(workerA, "agent-1", nil, []string{worker.Workspace}, []worker.Feature{worker.Meter})
	defer detach()
	if err := s.RecordUsageTraffic(ctx, workerA, &workerv1.Usage{
		At: 1700000060,
		Workspaces: []*workerv1.WorkspaceUsage{
			{Id: "ws-a", NetworkRxBytes: 36000, NetworkTxBytes: 36000},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.In(ctx, pool, func(tx *db.Tx) error {
		var err error
		settled, err = s.settle(ctx, tx, teamID, time.Now())
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if settled[team.Traffic] != 0 {
		t.Fatalf("fallback must skip workers advertising meter.v1, got %v", settled[team.Traffic])
	}
}

func TestLegacyTrafficSaturatesAndSettlesAcrossPods(t *testing.T) {
	pool, s, _ := setupWorkspaceLockDB(t)
	ctx := t.Context()
	on, owner := uuid.New(), uuid.New()
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{"INSERT INTO teams (id, name) VALUES ($1, 'lab')", []any{owner}},
		{"INSERT INTO workers (id, name) VALUES ($1, 'worker')", []any{on}},
		{`INSERT INTO workspaces (id,team_id,name,worker_id,spec,cpu_m,memory_mb,desired,phase)
		  VALUES ('meter', $1, 'meter', $2, '{}', 1000, 1024, 'running','running')`, []any{owner, on}},
	} {
		if _, err := pool.Exec(ctx, q.sql, q.args...); err != nil {
			t.Fatal(err)
		}
	}
	row := TrafficSample{WorkspaceID: "meter", RxBytes: math.MaxInt64, TxBytes: math.MaxInt64}
	for _, at := range []int64{1, 2} {
		if err := s.RecordTraffic(ctx, on, at, []TrafficSample{row, row}); err != nil {
			t.Fatal(err)
		}
	}
	for _, want := range []float64{2 * float64(math.MaxInt64), 0} {
		got, err := store.New(pool).SettleTrafficMeters(ctx, owner)
		if err != nil || got != want {
			t.Fatalf("settlement = %v, %v, want %v", got, err, want)
		}
	}
}

func TestVersionOnSubjectPersistenceAndMetrics(t *testing.T) {
	pool, s, _ := setupWorkspaceLockDB(t)
	ctx := t.Context()

	userID, teamID, workerID, tmplID := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO users (id, username) VALUES ($1, 'svc')`, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO teams (id, name) VALUES ($1, 'cs101')`, teamID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO team_members (team_id, user_id, role) VALUES ($1, $2, 'owner')`, teamID, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO workers (id, name, seen_at) VALUES ($1, 'w1', now())`, workerID); err != nil {
		t.Fatal(err)
	}
	specJSON := `{"name":"py","image":"ubuntu:24.04","resources":{"cpu_m":500,"memory_mb":512}}`
	if _, err := pool.Exec(ctx, `
		INSERT INTO templates (id, team_id, name, visibility, enabled, created_by)
		VALUES ($1, $2, 'py', 'public', true, $3)
	`, tmplID, teamID, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO template_revisions (template_id, number, source, spec, name, status, author_id, submitted_at, reviewed_at)
		VALUES ($1, 1, 'name: py', $2::jsonb, 'py', 'approved', $3, now(), now())
	`, tmplID, specJSON, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE templates SET published = 1 WHERE id = $1`, tmplID); err != nil {
		t.Fatal(err)
	}

	q := store.New(pool)
	// Empty worker VersionOn must return "".
	vEmpty, err := q.VersionOn(ctx, workerID)
	if err != nil || vEmpty != "" {
		t.Fatalf("empty VersionOn = (%q, %v), want (\"\", nil)", vEmpty, err)
	}

	// Create workspace with delegated principal Subject + Group.
	actor := &authz.Principal{
		ID:               userID,
		Username:         "svc",
		DelegatedSubject: true,
		Subject:          "student-42",
		Group:            "cs101-fall",
	}
	var created Workspace
	if err := db.In(ctx, pool, func(tx *db.Tx) error {
		var cerr error
		created, cerr = s.create(ctx, tx, actor, teamID, WorkspaceCreate{
			Name:       "lab-1",
			TemplateID: tmplID,
		})
		return cerr
	}); err != nil {
		t.Fatalf("create with delegated subject: %v", err)
	}
	if created.Workspace.EndUserSubject != "student-42" || created.Workspace.GroupSlug != "cs101-fall" {
		t.Fatalf("subject/group = (%q, %q), want (student-42, cs101-fall)", created.Workspace.EndUserSubject, created.Workspace.GroupSlug)
	}
	if created.Workspace.Phase != "starting" || created.Workspace.Generation != 1 {
		t.Fatalf("created phase/gen = (%q, %d), want (starting, 1)", created.Workspace.Phase, created.Workspace.Generation)
	}
	wsOut, err := out(created)
	if err != nil {
		t.Fatal(err)
	}
	if wsOut.EndUserSubject != "student-42" || wsOut.GroupSlug != "cs101-fall" {
		t.Fatalf("WorkspaceOut subject/group = (%q, %q), want (student-42, cs101-fall)", wsOut.EndUserSubject, wsOut.GroupSlug)
	}

	// VersionOn is deterministic and changes when generation changes.
	v1, err := q.VersionOn(ctx, workerID)
	if err != nil || v1 == "" {
		t.Fatalf("VersionOn after create = (%q, %v), want non-empty", v1, err)
	}
	v1Again, err := q.VersionOn(ctx, workerID)
	if err != nil || v1 != v1Again {
		t.Fatalf("VersionOn not deterministic: %q != %q", v1, v1Again)
	}
	if _, err := pool.Exec(ctx, `UPDATE workspaces SET generation = generation + 1 WHERE id = $1`, created.Workspace.ID); err != nil {
		t.Fatal(err)
	}
	v2, err := q.VersionOn(ctx, workerID)
	if err != nil || v2 == v1 {
		t.Fatalf("VersionOn did not change after generation bump: v1=%q v2=%q err=%v", v1, v2, err)
	}

	// Metrics: ObserveStartupPhase with sampled trace context, TTL-expiring queue depth, idle reaper counter, and markVolumesUsed.
	var clockMu sync.Mutex
	curTime := time.Date(2026, 12, 1, 16, 0, 0, 0, time.UTC)
	s.clock = func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return curTime
	}
	advance := func(d time.Duration) {
		clockMu.Lock()
		curTime = curTime.Add(d)
		clockMu.Unlock()
	}

	sc := trace.NewSpanContext(trace.SpanContextConfig{
		TraceID:    trace.TraceID{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16},
		SpanID:     trace.SpanID{1, 2, 3, 4, 5, 6, 7, 8},
		TraceFlags: trace.FlagsSampled,
	})
	s.ObserveStartupPhase(trace.ContextWithSpanContext(ctx, sc), "w1", PhaseContainerReady, 2500*time.Millisecond)
	s.refreshStartQueueDepth(ctx)
	reg := s.d.Metrics.(*prometheus.Registry)
	if got := gatherWorkerQueueDepth(t, reg); got["w1"] != 1 {
		t.Fatalf("idekube_workspace_start_queue_depth = %v, want w1=1", got)
	}
	// Replacing snapshot removes deleted workers cleanly; advancing past TTL omits all stale series.
	s.metrics.startQueueDepth.Replace(map[string]float64{"w2": 3})
	if got := gatherWorkerQueueDepth(t, reg); len(got) != 1 || got["w2"] != 3 {
		t.Fatalf("replaced queue depth = %v, want only w2=3", got)
	}
	advance(startQueueDepthTTL + time.Second)
	if got := gatherWorkerQueueDepth(t, reg); len(got) != 0 {
		t.Fatalf("expired queue depth = %v, want empty after TTL", got)
	}

	s.recordIdleReaperAction("stop", ReasonIdle, "ok")
	if got := readMetric(t, s.metrics.idleReaperActions.WithLabelValues("stop", ReasonIdle, "ok")).GetCounter().GetValue(); got != 1 {
		t.Fatalf("idle_reaper_actions_total = %v, want 1", got)
	}
	if err := s.markVolumesUsed(ctx, nil); err != nil {
		t.Fatalf("markVolumesUsed: %v", err)
	}
	if ts := readMetric(t, s.metrics.gcLastSuccess.WithLabelValues("workspace.mark_volumes_used")).GetGauge().GetValue(); ts <= 0 {
		t.Fatalf("gc_last_success{job=workspace.mark_volumes_used} = %v, want > 0", ts)
	}

	// Verify startup phase histogram recorded 1 observation with trace_id exemplar.
	obs := s.metrics.startupPhase.WithLabelValues("w1", PhaseContainerReady).(prometheus.Metric)
	hist := readMetric(t, obs).GetHistogram()
	if hist.GetSampleCount() != 1 {
		t.Fatalf("startup_phase_duration sample_count = %d, want 1", hist.GetSampleCount())
	}

	// WithMemo deduplicates repeated MemoLoad calls within one scope.
	memoCtx := WithMemo(ctx)
	calls := 0
	for range 3 {
		val, err := MemoLoad(memoCtx, "k", func() (int, error) {
			calls++
			return 42, nil
		})
		if err != nil || val != 42 {
			t.Fatalf("MemoLoad = (%d, %v), want (42, nil)", val, err)
		}
	}
	if calls != 1 {
		t.Fatalf("MemoLoad called loader %d times, want 1", calls)
	}
}

// TestMeterExhaustionSuspendAndConcurrentWorkspaceStopsNoDeadlock verifies the
// global lock order (teams ->) workspaces -> workspace_usage_sessions by running
// team.Meter (Settle TX + exhaustion Suspend TX) concurrently with workspace
// stop/changed transitions on the same team's workspaces.
func TestMeterExhaustionSuspendAndConcurrentWorkspaceStopsNoDeadlock(t *testing.T) {
	pool, s, tm := setupWorkspaceLockDB(t)
	ctx := t.Context()

	// Wire workspace usage, billable, settle, and suspend hooks into Ownership as app.go does.
	mod := s.Module()
	s.d.Ownership.Add(mod.Usage, mod.Billable, mod.Release, mod.Suspend)
	s.d.Ownership.AddSettlement(mod.Settle)

	if err := db.In(ctx, pool, func(tx *db.Tx) error {
		_, err := s.d.Settings.Update(ctx, tx, team.BillingSection.Name(), settings.Doc{
			"enforce": true,
			"prices":  map[string]any{"cpu_core": 2.0},
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.d.Settings.Reload(ctx); err != nil {
		t.Fatal(err)
	}

	userID, teamID, workerID := uuid.New(), uuid.New(), uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO users (id, username) VALUES ($1, 'alice')`, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO teams (id, name, balance_millis, metered_at, metered_idle)
		VALUES ($1, 'course', 100, now() - interval '5 minutes', false)
	`, teamID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO workers (id, name, seen_at) VALUES ($1, 'w1', now())`, workerID); err != nil {
		t.Fatal(err)
	}

	const count = 16
	specJSON := `{"name":"base","image":"ubuntu:24.04","resources":{"cpu_m":2000,"memory_mb":4096}}`
	started := time.Now().Add(-10 * time.Minute)
	ids := make([]string, count)
	for i := range count {
		id := fmt.Sprintf("ws-dl-%02d", i)
		ids[i] = id
		if _, err := pool.Exec(ctx, `
			INSERT INTO workspaces (id, team_id, created_by, name, worker_id, spec, cpu_m, memory_mb, desired, phase, started_at, last_active_at)
			VALUES ($1, $2, $3, $4, $5, $6::jsonb, 2000, 4096, 'running', 'running', $7, $7)
		`, id, teamID, userID, id, workerID, specJSON, started); err != nil {
			t.Fatal(err)
		}
		ws, err := store.New(pool).GetWorkspace(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if err := db.In(ctx, pool, func(tx *db.Tx) error {
			return openUsageSession(ctx, tx, ws.Workspace, started)
		}); err != nil {
			t.Fatal(err)
		}
	}

	var wg sync.WaitGroup
	errCh := make(chan error, 2)
	wg.Go(func() {
		errCh <- tm.Meter(ctx, &jobs.Job{})
	})
	wg.Go(func() {
		for _, id := range ids {
			if err := db.In(ctx, pool, func(tx *db.Tx) error {
				ws, err := read(ctx, tx, id, true)
				if err != nil {
					return err
				}
				_, err = s.stop(ctx, tx, nil, ws, ReasonIdle)
				return err
			}); err != nil {
				errCh <- err
				return
			}
		}
		errCh <- nil
	})
	wg.Wait()
	close(errCh)
	for err := range errCh {
		if err != nil {
			t.Fatalf("concurrent Meter(Settle+Suspend) vs workspace stop failed (deadlock?): %v", err)
		}
	}

	// Every workspace must be stopped and zero open usage sessions may remain.
	var openSessions int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM workspace_usage_sessions WHERE team_id = $1 AND stopped_at IS NULL`, teamID).Scan(&openSessions); err != nil {
		t.Fatal(err)
	}
	if openSessions != 0 {
		t.Fatalf("open usage sessions after concurrent suspend+stop = %d, want 0", openSessions)
	}
}

func TestWorkspaceRunningEventPropagatesEndUserSubject(t *testing.T) {
	pool, s, _ := setupWorkspaceLockDB(t)
	ctx := t.Context()

	runner := jobs.New(pool, s.d.Settings, nil, "test")
	ev := events.New(runner)
	if err := ev.Declare("workspace", nil, []string{"workspace.running", "workspace.failed"}); err != nil {
		t.Fatal(err)
	}
	gotByTarget := map[string]events.Event{}
	kind := ev.Subscribe("capture", events.Handler{
		On: "workspace.running",
		Run: func(_ context.Context, e events.Event) error {
			gotByTarget[e.Target] = e
			return nil
		},
	})
	runner.Register(kind)
	s.d.Events = ev

	userID, teamID, workerID := uuid.New(), uuid.New(), uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO users (id, username) VALUES ($1, 'lms-svc')`, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO teams (id, name) VALUES ($1, 'course-101')`, teamID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO workers (id, name, seen_at) VALUES ($1, 'w1', now())`, workerID); err != nil {
		t.Fatal(err)
	}

	specJSON := `{"name":"base","image":"ubuntu:24.04","resources":{"cpu_m":1000,"memory_mb":1024}}`
	started := time.Now().UTC().Truncate(time.Microsecond)
	for _, row := range []struct {
		id      string
		subject string
	}{
		{id: "ws-subj-1", subject: "stu-42"},
		{id: "ws-subj-empty", subject: ""},
	} {
		if _, err := pool.Exec(ctx, `
			INSERT INTO workspaces (id, team_id, created_by, name, worker_id, spec, cpu_m, memory_mb, desired, phase, started_at, last_active_at, end_user_subject)
			VALUES ($1, $2, $3, $1, $4, $5::jsonb, 1000, 1024, 'running', 'running', $6, $6, $7)
		`, row.id, teamID, userID, workerID, specJSON, started, row.subject); err != nil {
			t.Fatal(err)
		}
		if err := db.In(ctx, pool, func(tx *db.Tx) error {
			return s.changed(ctx, tx, row.id, "starting", "running")
		}); err != nil {
			t.Fatalf("changed(%s): %v", row.id, err)
		}
	}

	rows, err := pool.Query(ctx, `SELECT payload FROM jobs WHERE kind = $1 ORDER BY id`, kind.Name)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var payload []byte
		if err := rows.Scan(&payload); err != nil {
			t.Fatal(err)
		}
		if err := kind.Run(ctx, &jobs.Job{Payload: payload}); err != nil {
			t.Fatalf("dispatch %s: %v", kind.Name, err)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}

	delegated, ok := gotByTarget["ws-subj-1"]
	if !ok {
		t.Fatal("missing workspace.running event for ws-subj-1")
	}
	if got, _ := delegated.Detail["subject"].(string); got != "stu-42" {
		t.Fatalf("delegated workspace.running event detail = %+v, want subject=stu-42", delegated.Detail)
	}

	plain, ok := gotByTarget["ws-subj-empty"]
	if !ok {
		t.Fatal("missing workspace.running event for ws-subj-empty")
	}
	if _, hasSubject := plain.Detail["subject"]; hasSubject {
		t.Fatalf("non-delegated workspace.running event unexpectedly included subject: %+v", plain.Detail)
	}
}

func gatherWorkerQueueDepth(t *testing.T, reg *prometheus.Registry) map[string]float64 {
	t.Helper()
	families, err := reg.Gather()
	if err != nil {
		t.Fatalf("gather metrics: %v", err)
	}
	out := map[string]float64{}
	for _, mf := range families {
		if mf.GetName() != "idekube_workspace_start_queue_depth" {
			continue
		}
		for _, m := range mf.GetMetric() {
			for _, lp := range m.GetLabel() {
				if lp.GetName() == "worker" {
					out[lp.GetValue()] = m.GetGauge().GetValue()
				}
			}
		}
	}
	return out
}

func readMetric(t *testing.T, m prometheus.Metric) *dto.Metric {
	t.Helper()
	var pb dto.Metric
	if err := m.Write(&pb); err != nil {
		t.Fatalf("read metric: %v", err)
	}
	return &pb
}
