package team

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"

	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/events"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/ownership"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
	"github.com/idekube-project/idekube-platform/backend/modules/team/store"
)

func TestStorageOnlyTeamsEnterMeteredIdleAndBillAccurately(t *testing.T) {
	if testing.Short() {
		t.Skip("extended test")
	}
	pool := setupTeamTestDB(t)
	ctx := t.Context()

	st := settings.NewStore(pool, "")
	if err := st.Register(Section); err != nil {
		t.Fatal(err)
	}
	if err := st.Register(BillingSection); err != nil {
		t.Fatal(err)
	}
	if err := db.In(ctx, pool, func(tx *db.Tx) error {
		_, err := st.Update(ctx, tx, "billing", settings.Doc{
			"enforce": true,
			"prices": map[string]any{
				"cpu_core":    2.0,
				"storage_gib": 1.0,
			},
			"team_policy": map[string]any{"allowances": []any{}, "limits": []any{}},
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.Reload(ctx); err != nil {
		t.Fatal(err)
	}

	var clockMu sync.Mutex
	curTime := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	getTime := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return curTime
	}
	advance := func(d time.Duration) {
		clockMu.Lock()
		curTime = curTime.Add(d)
		clockMu.Unlock()
	}

	q := store.New(pool)
	tm, err := q.CreateTeam(ctx, store.CreateTeamParams{Name: "student-home"})
	if err != nil {
		t.Fatal(err)
	}
	// Fund 5_000.000 credits (5_000_000 millicredits = 100h of 50 GiB storage, well above default 24h warn_hours).
	const initialBalance int64 = 5_000_000
	if _, err := q.AddCredit(ctx, store.AddCreditParams{
		TeamID: tm.ID, At: getTime(), Kind: "grant", Amount: initialBalance, ActorName: "system",
	}); err != nil {
		t.Fatal(err)
	}

	var (
		storageMB       atomic.Int64
		settledCPUHours atomic.Int64 // scaled by 1000 (milli-vCPU-hours)
		billableCPUm    atomic.Int64
	)
	storageMB.Store(50 * 1024) // 50 GiB passive home PVC

	own := &ownership.Registry{}
	own.Add(
		func(_ context.Context, _ *db.Tx, teamID uuid.UUID, _ *uuid.UUID) (map[string]int64, error) {
			if teamID != tm.ID {
				return map[string]int64{}, nil
			}
			return map[string]int64{"storage_mb": storageMB.Load(), "cpu_m": billableCPUm.Load()}, nil
		},
		func(_ context.Context, _ *db.Tx, teamID uuid.UUID, _ *uuid.UUID) (map[string]int64, error) {
			if teamID != tm.ID {
				return map[string]int64{}, nil
			}
			// Also expose cpu_m in Billable to prove Settle suppresses double-billing.
			return map[string]int64{"storage_mb": storageMB.Load(), "cpu_m": billableCPUm.Load()}, nil
		},
		nil, nil,
	)
	own.AddSettlement(func(_ context.Context, _ *db.Tx, teamID uuid.UUID, _ time.Time) (map[string]float64, error) {
		if teamID != tm.ID {
			return map[string]float64{}, nil
		}
		milliHours := settledCPUHours.Swap(0)
		return map[string]float64{
			"cpu_m":     float64(milliHours), // unit is cpu_m * hours
			"memory_mb": 0,
			Traffic:     0,
		}, nil
	})

	ev := events.New(nil)
	if err := ev.Declare("team", nil, []string{"team.credit_low", "team.credit_exhausted", "team.credit_frozen"}); err != nil {
		t.Fatal(err)
	}

	reg := prometheus.NewRegistry()
	teams := &Teams{
		d: &module.Deps{
			Pool:      pool,
			Settings:  st,
			Ownership: own,
			Events:    ev,
			Metrics:   reg,
		},
		clock: getTime,
	}
	teams.registerMetrics()

	// Make team due by 1 minute.
	if _, err := pool.Exec(ctx, `UPDATE teams SET metered_at = $1, metered_idle = false WHERE id = $2`, getTime().Add(-time.Minute), tm.ID); err != nil {
		t.Fatal(err)
	}

	// Tick 1: bills 1m of 50 GiB storage (50 * 1.0 * 1/60 = 0.833 credits = 833 millicredits)
	// and transitions the storage-only team to metered_idle = true.
	n, _, err := teams.meterBatch(ctx, time.Minute)
	if err != nil || n != 1 {
		t.Fatalf("tick 1 meterBatch = (%d, %v), want (1, nil)", n, err)
	}
	afterTick1, err := q.GetTeam(ctx, tm.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !afterTick1.MeteredIdle {
		t.Fatal("storage-only team with 0 running compute must enter metered_idle=true")
	}
	if afterTick1.SettledAt == nil || !afterTick1.SettledAt.Equal(getTime()) {
		t.Fatalf("settled_at = %v, want %v", afterTick1.SettledAt, getTime())
	}
	if want := initialBalance - 833; afterTick1.BalanceMillis != want {
		t.Fatalf("balance after 1m storage = %d, want %d", afterTick1.BalanceMillis, want)
	}

	// Advance 1m: idle team must be skipped completely.
	advance(time.Minute)
	n, _, err = teams.meterBatch(ctx, time.Minute)
	if err != nil || n != 0 {
		t.Fatalf("1m tick for storage-only idle team = (%d, %v), want (0, nil)", n, err)
	}

	// Advance 14m (15m total since tick 1): idle team is metered and billed exact 15m of storage (12_500 millicredits).
	advance(14 * time.Minute)
	n, _, err = teams.meterBatch(ctx, time.Minute)
	if err != nil || n != 1 {
		t.Fatalf("15m tick for storage-only idle team = (%d, %v), want (1, nil)", n, err)
	}
	afterTick2, err := q.GetTeam(ctx, tm.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !afterTick2.MeteredIdle {
		t.Fatal("storage-only team should remain metered_idle=true after 15m storage billing")
	}
	if want := initialBalance - 833 - 12_500; afterTick2.BalanceMillis != want {
		t.Fatalf("balance after 15m storage = %d, want %d", afterTick2.BalanceMillis, want)
	}
	meteredAtTick2 := afterTick2.MeteredAt

	// Advance 10m and Admit compute: must wake team WITHOUT resetting metered_at so accrued 10m storage is preserved.
	advance(10 * time.Minute)
	if err := db.In(ctx, pool, func(tx *db.Tx) error {
		locked, err := teams.Lock(ctx, tx, tm.ID)
		if err != nil {
			return err
		}
		return teams.Admit(ctx, tx, locked, nil, true, Delta{Dimension: "cpu_m", N: 2000})
	}); err != nil {
		t.Fatalf("Admit compute on storage-only idle team: %v", err)
	}
	woken, err := q.GetTeam(ctx, tm.ID)
	if err != nil {
		t.Fatal(err)
	}
	if woken.MeteredIdle {
		t.Fatal("expected compute Admit to clear metered_idle")
	}
	if !woken.MeteredAt.Equal(meteredAtTick2) {
		t.Fatalf("compute Admit clobbered metered_at: got %v, want preserved %v", woken.MeteredAt, meteredAtTick2)
	}

	// Settle 1000 cpu_m-hours (1 vCPU-hour = 2.000 credits = 2000 millicredits) while Billable ALSO reports
	// cpu_m=4000; billing must charge exact 2000 millicredits for compute (zero double-billing) + 10m of 50 GiB storage (8333 millis).
	billableCPUm.Store(4000)
	settledCPUHours.Store(1000)
	n, _, err = teams.meterBatch(ctx, time.Minute)
	if err != nil || n != 1 {
		t.Fatalf("post-wake meterBatch = (%d, %v), want (1, nil)", n, err)
	}
	afterWake, err := q.GetTeam(ctx, tm.ID)
	if err != nil {
		t.Fatal(err)
	}
	if afterWake.MeteredIdle {
		t.Fatal("active compute team must stay metered_idle=false")
	}
	wantCharge := int64(2000 + 8333)
	if gotCharge := afterTick2.BalanceMillis - afterWake.BalanceMillis; gotCharge != wantCharge {
		t.Fatalf("post-wake charge = %d millicredits, want %d (2000 settled compute + 8333 accrued storage)", gotCharge, wantCharge)
	}
}

func TestParallelChunkedMeteringWithSettlementAndLagMetric(t *testing.T) {
	if testing.Short() {
		t.Skip("extended test")
	}
	pool := setupTeamTestDB(t)
	ctx := t.Context()

	st := settings.NewStore(pool, "")
	if err := st.Register(Section); err != nil {
		t.Fatal(err)
	}
	if err := st.Register(BillingSection); err != nil {
		t.Fatal(err)
	}
	if err := db.In(ctx, pool, func(tx *db.Tx) error {
		_, err := st.Update(ctx, tx, "billing", settings.Doc{
			"enforce": true,
			"prices": map[string]any{
				"cpu_core":    1.0,
				"gpu":         4.0,
				"network_gib": 1.0,
				"storage_gib": 0.5,
			},
			"team_policy": map[string]any{"allowances": []any{}, "limits": []any{}},
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.Reload(ctx); err != nil {
		t.Fatal(err)
	}

	var clockMu sync.Mutex
	curTime := time.Date(2026, 12, 1, 14, 0, 0, 0, time.UTC)
	getTime := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return curTime
	}
	advance := func(d time.Duration) {
		clockMu.Lock()
		curTime = curTime.Add(d)
		clockMu.Unlock()
	}
	now := getTime()
	q := store.New(pool)

	const teamCount = 25 // > meterChunk (5), exercises all 4 parallel workers
	ids := make([]uuid.UUID, teamCount)
	for i := range teamCount {
		tm, err := q.CreateTeam(ctx, store.CreateTeamParams{Name: fmt.Sprintf("chunk-team-%02d", i)})
		if err != nil {
			t.Fatal(err)
		}
		ids[i] = tm.ID
		if _, err := q.AddCredit(ctx, store.AddCreditParams{
			TeamID: tm.ID, At: now, Kind: "grant", Amount: 100_000, ActorName: "system",
		}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(ctx, `UPDATE teams SET metered_at = $1, metered_idle = false`, now.Add(-6*time.Minute)); err != nil {
		t.Fatal(err)
	}

	own := &ownership.Registry{}
	own.Add(
		func(_ context.Context, _ *db.Tx, _ uuid.UUID, _ *uuid.UUID) (map[string]int64, error) {
			return map[string]int64{"cpu_m": 2000, "storage_mb": 2048}, nil
		},
		func(_ context.Context, _ *db.Tx, _ uuid.UUID, _ *uuid.UUID) (map[string]int64, error) {
			// Intentionally return non-zero cpu_m, gpu:a100 and traffic in Billable to
			// verify settled dimensions suppress every compute/GPU/traffic fallback.
			return map[string]int64{
				"cpu_m":         2000,
				Devices("a100"): 2,
				Traffic:         1 << 20,
				"storage_mb":    2048, // 2 GiB
			}, nil
		},
		nil, nil,
	)
	own.AddSettlement(func(_ context.Context, _ *db.Tx, _ uuid.UUID, _ time.Time) (map[string]float64, error) {
		return map[string]float64{
			"cpu_m":         500, // 0.5 vCPU-h -> 500 millis
			"memory_mb":     0,
			Devices("a100"): 0.25,                  // 0.25 GPU-h * 4.0 -> 1000 millis
			Traffic:         float64(1<<30) / 3600, // 1 GiB * 1.0 -> 1000 millis
		}, nil
	})

	ev := events.New(nil)
	if err := ev.Declare("team", nil, []string{"team.credit_low", "team.credit_exhausted", "team.credit_frozen"}); err != nil {
		t.Fatal(err)
	}
	reg := prometheus.NewRegistry()
	teams := &Teams{
		d: &module.Deps{
			Pool:      pool,
			Settings:  st,
			Ownership: own,
			Events:    ev,
			Metrics:   reg,
		},
		clock: getTime,
	}
	teams.registerMetrics()

	job := &jobs.Job{}
	if err := teams.Meter(ctx, job); err != nil {
		t.Fatalf("Meter: %v", err)
	}
	// Expected per-team charge: 500 (cpu) + 1000 (gpu) + 1000 (1 GiB traffic) + 100 (2 GiB * 0.5 * 0.1h) = 2600 millis.
	for _, id := range ids {
		tm, err := q.GetTeam(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if want := int64(100_000 - 2600); tm.BalanceMillis != want {
			t.Fatalf("team %s balance = %d, want %d", id, tm.BalanceMillis, want)
		}
		if tm.SettledAt == nil || !tm.SettledAt.Equal(now) {
			t.Fatalf("team %s settled_at = %v, want %v", id, tm.SettledAt, now)
		}
	}

	lag, found := gatherGauge(t, reg, "idekube_billing_meter_lag_seconds")
	if !found || lag != 0 {
		t.Fatalf("idekube_billing_meter_lag_seconds after fresh metering = (%v, found=%v), want (0, true)", lag, found)
	}
	if ts := gaugeValue(t, teams.gcLastSuccess.WithLabelValues("team.meter")); ts != float64(now.Unix()) {
		t.Fatalf("gc_last_success{job=team.meter} = %v, want %v", ts, float64(now.Unix()))
	}

	// Advancing past meterLagTTL omits the stale cluster-scoped gauge on replicas
	// that did not win the latest team.meter lease.
	advance(meterLagTTL + time.Second)
	if _, stillPresent := gatherGauge(t, reg, "idekube_billing_meter_lag_seconds"); stillPresent {
		t.Fatal("expected idekube_billing_meter_lag_seconds to expire after TTL")
	}
}

func TestMeterSettleAndExhaustionSuspendRunsInSeparateTransactions(t *testing.T) {
	if testing.Short() {
		t.Skip("extended test")
	}
	pool := setupTeamTestDB(t)
	ctx := t.Context()

	st := settings.NewStore(pool, "")
	if err := st.Register(Section); err != nil {
		t.Fatal(err)
	}
	if err := st.Register(BillingSection); err != nil {
		t.Fatal(err)
	}
	if err := db.In(ctx, pool, func(tx *db.Tx) error {
		_, err := st.Update(ctx, tx, "billing", settings.Doc{
			"enforce":     true,
			"prices":      map[string]any{"cpu_core": 2.0},
			"team_policy": map[string]any{"allowances": []any{}, "limits": []any{}},
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.Reload(ctx); err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, 12, 1, 15, 0, 0, 0, time.UTC)
	q := store.New(pool)
	tmExhausted, err := q.CreateTeam(ctx, store.CreateTeamParams{Name: "exhausted"})
	if err != nil {
		t.Fatal(err)
	}
	tmToppedUp, err := q.CreateTeam(ctx, store.CreateTeamParams{Name: "topped-up"})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []uuid.UUID{tmExhausted.ID, tmToppedUp.ID} {
		if _, err := q.AddCredit(ctx, store.AddCreditParams{
			TeamID: id, At: now, Kind: "grant", Amount: 200, ActorName: "system",
		}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(ctx, `UPDATE teams SET metered_at = $1, metered_idle = false`, now.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}

	var (
		settleTxID    atomic.Int64
		suspendTxID   atomic.Int64
		suspendCounts sync.Map
	)

	own := &ownership.Registry{}
	own.Add(
		func(_ context.Context, _ *db.Tx, _ uuid.UUID, _ *uuid.UUID) (map[string]int64, error) {
			return map[string]int64{"cpu_m": 2000}, nil
		},
		func(_ context.Context, _ *db.Tx, _ uuid.UUID, _ *uuid.UUID) (map[string]int64, error) {
			return map[string]int64{"cpu_m": 2000}, nil
		},
		nil,
		func(ctx context.Context, tx *db.Tx, teamID uuid.UUID) error {
			var xid int64
			if err := tx.QueryRow(ctx, `SELECT pg_current_xact_id()::text::bigint`).Scan(&xid); err != nil {
				return err
			}
			suspendTxID.Store(xid)
			suspendCounts.Store(teamID, true)
			return nil
		},
	)
	own.AddSettlement(func(ctx context.Context, tx *db.Tx, teamID uuid.UUID, _ time.Time) (map[string]float64, error) {
		var xid int64
		if err := tx.QueryRow(ctx, `SELECT pg_current_xact_id()::text::bigint`).Scan(&xid); err != nil {
			return nil, err
		}
		settleTxID.Store(xid)
		// Once TX 1 commits for tmToppedUp, grant credit before TX 2 locks it so TX 2's
		// re-check must skip suspension.
		if teamID == tmToppedUp.ID {
			tx.OnCommit(func(cctx context.Context) {
				_, _ = store.New(pool).AddCredit(cctx, store.AddCreditParams{
					TeamID: tmToppedUp.ID, At: now, Kind: "grant", Amount: 10_000, ActorName: "system",
				})
			})
		}
		// 500 cpu_m-hours * 2.0 credits/vCPU-h = 1000 millicredits > 200 balance -> exhausted.
		return map[string]float64{"cpu_m": 500, "memory_mb": 0, Traffic: 0}, nil
	})

	ev := events.New(nil)
	if err := ev.Declare("team", nil, []string{"team.credit_low", "team.credit_exhausted", "team.credit_frozen"}); err != nil {
		t.Fatal(err)
	}
	teams := &Teams{
		d: &module.Deps{
			Pool:      pool,
			Settings:  st,
			Ownership: own,
			Events:    ev,
		},
		clock: func() time.Time { return now },
	}

	n, suspended, err := teams.meterBatch(ctx, time.Minute)
	if err != nil {
		t.Fatalf("meterBatch: %v", err)
	}
	if n != 2 || suspended != 1 {
		t.Fatalf("meterBatch = (n=%d, suspended=%d), want (2, 1)", n, suspended)
	}
	if settleTxID.Load() == 0 || suspendTxID.Load() == 0 || settleTxID.Load() == suspendTxID.Load() {
		t.Fatalf("expected Suspend to run in a separate tx after Settle: settleXid=%d suspendXid=%d",
			settleTxID.Load(), suspendTxID.Load())
	}
	if _, ok := suspendCounts.Load(tmExhausted.ID); !ok {
		t.Fatal("expected exhausted team to be suspended")
	}
	if _, ok := suspendCounts.Load(tmToppedUp.ID); ok {
		t.Fatal("expected team topped up between settlement and suspend tx NOT to be suspended")
	}
	gotExhausted, err := q.GetTeam(ctx, tmExhausted.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gotExhausted.MeteredIdle {
		t.Fatal("exhausted team must remain metered_idle=false")
	}
}

func gatherGauge(t *testing.T, reg *prometheus.Registry, name string) (float64, bool) {
	t.Helper()
	families, err := reg.Gather()
	if err != nil {
		t.Fatalf("gather metrics: %v", err)
	}
	for _, mf := range families {
		if mf.GetName() == name && len(mf.GetMetric()) > 0 {
			return mf.GetMetric()[0].GetGauge().GetValue(), true
		}
	}
	return 0, false
}

func gaugeValue(t *testing.T, m prometheus.Metric) float64 {
	t.Helper()
	var pb dto.Metric
	if err := m.Write(&pb); err != nil {
		t.Fatalf("read metric: %v", err)
	}
	return pb.GetGauge().GetValue()
}
