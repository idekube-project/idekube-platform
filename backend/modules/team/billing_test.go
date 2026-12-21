package team

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/idekube-project/idekube-platform/backend/core/bus"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/events"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/ownership"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
	"github.com/idekube-project/idekube-platform/backend/modules/team/store"
)

func TestLowCreditNeedsAMeasuredRateToRecover(t *testing.T) {
	team := store.Team{CreditState: string(CreditLow)}
	billing := Billing{WarnHours: 24}
	for _, tc := range []struct {
		rate    *float64
		balance float64
		want    CreditState
	}{
		{nil, 1, CreditLow},
		{nil, 0, CreditExhausted},
		{new(0.0), 1, CreditOK},
		{new(1.0), 2, CreditLow},
		{new(1.0), 24, CreditOK},
	} {
		if got, _ := evaluateCreditState(team, Credit{Balance: tc.balance}, tc.rate, billing, time.Now()); got != tc.want {
			t.Errorf("balance=%v, rate=%v: got %s, want %s", tc.balance, tc.rate, got, tc.want)
		}
	}
}

func TestPlanCacheTTLCoalescingAndInvalidation(t *testing.T) {
	var clockMu sync.Mutex
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	advance := func(d time.Duration) {
		clockMu.Lock()
		now = now.Add(d)
		clockMu.Unlock()
	}

	planA := uuid.New()
	planB := uuid.New()
	shared := "shared"

	var (
		calls   atomic.Int32
		phase   atomic.Int32
		gateMu  sync.Mutex
		started chan struct{}
		release chan struct{}
	)

	teams := &Teams{}
	teams.planCache.now = func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}
	teams.planCache.load = func(_ context.Context, _ db.DBTX) ([]store.TeamPlan, error) {
		calls.Add(1)
		gateMu.Lock()
		st, rel := started, release
		gateMu.Unlock()
		if st != nil {
			select {
			case st <- struct{}{}:
			default:
			}
			<-rel
		}
		if phase.Load() == 0 {
			return []store.TeamPlan{{ID: planA, Name: "v1", DefaultFor: &shared}}, nil
		}
		return []store.TeamPlan{{ID: planB, Name: "v2", DefaultFor: &shared}}, nil
	}

	// Concurrent cold misses coalesce into one load.
	gateMu.Lock()
	started = make(chan struct{}, 1)
	release = make(chan struct{})
	gateMu.Unlock()

	const workers = 16
	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			book, err := teams.plans(t.Context(), nil)
			if err != nil {
				errs <- err
				return
			}
			got := book.of(teams, nil, false)
			if got == nil || got.ID != planA {
				errs <- fmt.Errorf("expected plan %s, got %v", planA, got)
			}
		})
	}
	<-started
	close(release)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("expected 1 coalesced load, got %d", got)
	}

	// Clear gates for subsequent calls.
	gateMu.Lock()
	started, release = nil, nil
	gateMu.Unlock()

	// Within the 30s TTL, reads hit the cache.
	advance(29 * time.Second)
	book, err := teams.plans(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := book.of(teams, nil, false); got == nil || got.Name != "v1" {
		t.Fatalf("expected cached v1, got %v", got)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("expected cache hit, got %d loads", got)
	}

	// Past the 30s TTL, reads refresh from the loader.
	phase.Store(1)
	advance(2 * time.Second)
	book, err = teams.plans(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := book.of(teams, nil, false); got == nil || got.Name != "v2" {
		t.Fatalf("expected refreshed v2, got %v", got)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("expected refresh after TTL, got %d loads", got)
	}

	// Rollback does not invalidate; Commit does.
	phase.Store(0)
	txRollback := db.Begin(nil)
	teams.invalidatePlansOnCommit(txRollback)
	txRollback.Rollback(t.Context())
	book, err = teams.plans(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := book.of(teams, nil, false); got == nil || got.Name != "v2" {
		t.Fatalf("rollback should not invalidate cache, got %v", got)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("expected still 2 loads after rollback, got %d", got)
	}

	txCommit := db.Begin(nil)
	teams.invalidatePlansOnCommit(txCommit)
	if err := txCommit.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	book, err = teams.plans(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := book.of(teams, nil, false); got == nil || got.Name != "v1" {
		t.Fatalf("commit should invalidate cache, got %v", got)
	}
	if got := calls.Load(); got != 3 {
		t.Fatalf("expected 3 loads after commit invalidation, got %d", got)
	}

	// An invalidation while a load is in flight must not let the stale load
	// populate the cache.
	teams.invalidatePlans()
	st := make(chan struct{}, 1)
	rel := make(chan struct{})
	gateMu.Lock()
	started, release = st, rel
	gateMu.Unlock()

	done := make(chan error, 1)
	go func() {
		_, err := teams.plans(t.Context(), nil)
		done <- err
	}()
	<-st
	// Switch to v2 and invalidate while the v1 load is still running.
	phase.Store(1)
	teams.invalidatePlans()
	gateMu.Lock()
	started, release = nil, nil
	gateMu.Unlock()
	close(rel)
	if err := <-done; err != nil {
		t.Fatal(err)
	}

	book, err = teams.plans(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := book.of(teams, nil, false); got == nil || got.Name != "v2" {
		t.Fatalf("stale in-flight load polluted cache: got %v", got)
	}
}

func TestPlanCacheBusInvalidation(t *testing.T) {
	if testing.Short() {
		t.Skip("extended test")
	}
	valkeyURL := cmp.Or(os.Getenv("IDEKUBE_TEST_VALKEY_URL"), "valkey://127.0.0.1:6379/15")
	ns := "test-team-plans-" + uuid.NewString()[:8]
	b1, err := bus.Open(valkeyURL, ns)
	if err != nil {
		t.Skipf("valkey unavailable: %v", err)
	}
	defer b1.Close()
	b2, err := bus.Open(valkeyURL, ns)
	if err != nil {
		t.Skipf("valkey unavailable: %v", err)
	}
	defer b2.Close()

	var version atomic.Int32
	version.Store(1)
	loader := func(_ context.Context, _ db.DBTX) ([]store.TeamPlan, error) {
		return []store.TeamPlan{{ID: uuid.New(), Name: fmt.Sprintf("v%d", version.Load())}}, nil
	}

	t1 := &Teams{d: &module.Deps{Bus: b1}}
	t1.planCache.load = loader
	t2 := &Teams{d: &module.Deps{Bus: b2}}
	t2.planCache.load = loader
	b2.Subscribe(plansTopic, func(context.Context) error {
		t2.invalidatePlans()
		return nil
	})

	listenCtx, cancel := context.WithCancel(t.Context())
	var listenWG sync.WaitGroup
	listenWG.Go(func() { b2.Listen(listenCtx) })
	t.Cleanup(func() {
		cancel()
		listenWG.Wait()
	})

	// Warm t2's cache with v1.
	book, err := t2.plans(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(book.byID) != 1 {
		t.Fatalf("expected 1 plan, got %d", len(book.byID))
	}

	// Publish invalidation from t1's OnCommit after switching to v2.
	version.Store(2)
	tx := db.Begin(nil)
	t1.invalidatePlansOnCommit(tx)
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		book, err := t2.plans(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range book.byID {
			if p.Name == "v2" {
				return
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("timed out waiting for bus invalidation on peer replica")
}

func openTestPool(t *testing.T) (*pgxpool.Pool, string) {
	t.Helper()
	baseURL := cmp.Or(os.Getenv("IDEKUBE_TEST_DATABASE_URL"), "postgresql://idekube:idekube@127.0.0.1:5432/idekube_test")
	schema := "team_test_" + strings.ReplaceAll(uuid.NewString()[:12], "-", "")

	adminPool, err := db.Open(t.Context(), baseURL)
	if err != nil {
		t.Skipf("postgres unavailable: %v", err)
	}
	if err := adminPool.Ping(t.Context()); err != nil {
		adminPool.Close()
		t.Skipf("postgres unavailable: %v", err)
	}
	if _, err := adminPool.Exec(t.Context(), "CREATE SCHEMA "+schema); err != nil {
		adminPool.Close()
		t.Fatalf("create schema: %v", err)
	}
	t.Cleanup(func() {
		_, _ = adminPool.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+schema+" CASCADE")
		adminPool.Close()
	})

	parsed, err := url.Parse(baseURL)
	if err != nil {
		t.Fatal(err)
	}
	q := parsed.Query()
	q.Set("search_path", schema)
	parsed.RawQuery = q.Encode()

	pool, err := db.Open(t.Context(), parsed.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool, schema
}

func execMigration(t *testing.T, pool *pgxpool.Pool, file string) {
	t.Helper()
	raw, err := migrations.ReadFile("migrations/" + file)
	if err != nil {
		t.Fatalf("read migration %s: %v", file, err)
	}
	up, _, _ := strings.Cut(string(raw), "-- +goose Down")
	up = strings.ReplaceAll(up, "-- +goose Up", "")
	up = strings.ReplaceAll(up, "-- +goose StatementBegin", "")
	up = strings.ReplaceAll(up, "-- +goose StatementEnd", "")
	if _, err := pool.Exec(t.Context(), up); err != nil {
		t.Fatalf("apply %s: %v", file, err)
	}
}

func TestBalanceTriggerBackfillAndMeterBatch(t *testing.T) {
	if testing.Short() {
		t.Skip("extended test")
	}
	pool, _ := openTestPool(t)
	ctx := t.Context()

	// Prerequisites from server/user migrations.
	_, err := pool.Exec(ctx, `
		CREATE FUNCTION touch_updated_at() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN NEW.updated_at := now(); RETURN NEW; END;
		$$;
		CREATE TABLE users (
			id uuid DEFAULT gen_random_uuid() PRIMARY KEY,
			username varchar(64) NOT NULL DEFAULT '',
			display_name varchar(128) NOT NULL DEFAULT '',
			email varchar(254),
			status varchar(16) NOT NULL DEFAULT 'active',
			avatar_version int NOT NULL DEFAULT 0
		);
		CREATE TABLE settings (
			name varchar(64) PRIMARY KEY,
			value jsonb DEFAULT '{}' NOT NULL,
			updated_at timestamptz DEFAULT now() NOT NULL
		);
		CREATE TABLE events (
			id varchar(256) PRIMARY KEY,
			type varchar(128) NOT NULL,
			published_at timestamptz DEFAULT now() NOT NULL
		);
	`)
	if err != nil {
		t.Fatalf("setup prereqs: %v", err)
	}

	for _, f := range []string{
		"00001_team.sql",
		"00002_credit_state.sql",
		"00003_invitations.sql",
		"00004_member_quota.sql",
		"00005_plans.sql",
	} {
		execMigration(t, pool, f)
	}

	// Seed pre-migration teams and ledger rows to verify backfill.
	var teamA, teamB, userA, userB uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO users (username) VALUES ('alice') RETURNING id`).Scan(&userA); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO users (username) VALUES ('bob') RETURNING id`).Scan(&userB); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO teams (name) VALUES ('alpha') RETURNING id`).Scan(&teamA); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO teams (name) VALUES ('beta') RETURNING id`).Scan(&teamB); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO team_members (team_id, user_id, role) VALUES ($1, $2, 'owner'), ($1, $3, 'member'), ($4, $2, 'owner')`,
		teamA, userA, userB, teamB); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO credit_ledger (team_id, kind, amount, note) VALUES ($1, 'grant', 5000, 'seed'), ($1, 'usage', -1250, 'prior')`, teamA); err != nil {
		t.Fatal(err)
	}

	// Apply migration 00006 and verify backfill, then 00007-00009 so store queries match.
	execMigration(t, pool, "00006_balance_and_indexes.sql")
	execMigration(t, pool, "00007_max_owned_teams.sql")
	execMigration(t, pool, "00008_credit_expiry.sql")
	execMigration(t, pool, "00009_billing_v2.sql")
	execMigration(t, pool, "00010_plan_unification.sql")
	execMigration(t, pool, "00011_indexes_and_metering.sql")
	execMigration(t, pool, "00012_billing_checkpoints.sql")

	q := store.New(pool)
	balA, err := q.Balance(ctx, teamA)
	if err != nil || balA != 3750 {
		t.Fatalf("backfilled balance A = %d, err = %v; want 3750", balA, err)
	}
	balB, err := q.Balance(ctx, teamB)
	if err != nil || balB != 0 {
		t.Fatalf("backfilled balance B = %d, err = %v; want 0", balB, err)
	}

	// INSERT via AddCredit, plus ON CONFLICT DO NOTHING duplicate key.
	initKey := "initial"
	if _, err := q.AddCredit(ctx, store.AddCreditParams{
		TeamID: teamA, At: time.Now(), Kind: "grant", Amount: 2000, Key: &initKey, Note: "init", ActorName: "system",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := q.AddCredit(ctx, store.AddCreditParams{
		TeamID: teamA, At: time.Now(), Kind: "grant", Amount: 2000, Key: &initKey, Note: "dup", ActorName: "system",
	}); err != nil {
		t.Fatal(err)
	}
	if bal, err := q.Balance(ctx, teamA); err != nil || bal != 5750 {
		t.Fatalf("after AddCredit + dup = %d, err = %v; want 5750", bal, err)
	}

	// INSERT + ON CONFLICT DO UPDATE via ChargeUsage.
	day := periodStart("day", time.Now())
	usageKey := "usage:" + day.Format(time.DateOnly)
	rawDetail, _ := json.Marshal(map[string]int64{"cpu_m": 500})
	if err := q.ChargeUsage(ctx, store.ChargeUsageParams{
		TeamID: teamA, Day: day, Amount: -500, Key: &usageKey, Detail: rawDetail,
	}); err != nil {
		t.Fatal(err)
	}
	if err := q.ChargeUsage(ctx, store.ChargeUsageParams{
		TeamID: teamA, Day: day, Amount: -250, Key: &usageKey, Detail: rawDetail,
	}); err != nil {
		t.Fatal(err)
	}
	if bal, err := q.Balance(ctx, teamA); err != nil || bal != 5000 {
		t.Fatalf("after ChargeUsage upsert = %d, err = %v; want 5000", bal, err)
	}

	// Direct UPDATE of amount and team_id, and DELETE of a ledger row.
	var ledgerID int64
	if err := pool.QueryRow(ctx, `INSERT INTO credit_ledger (team_id, kind, amount) VALUES ($1, 'grant', 1000) RETURNING id`, teamA).Scan(&ledgerID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE credit_ledger SET amount = 1500 WHERE id = $1`, ledgerID); err != nil {
		t.Fatal(err)
	}
	if bal, _ := q.Balance(ctx, teamA); bal != 6500 {
		t.Fatalf("after UPDATE amount = %d; want 6500", bal)
	}
	if _, err := pool.Exec(ctx, `UPDATE credit_ledger SET team_id = $1, amount = 1200 WHERE id = $2`, teamB, ledgerID); err != nil {
		t.Fatal(err)
	}
	if bal, _ := q.Balance(ctx, teamA); bal != 5000 {
		t.Fatalf("after UPDATE team_id A = %d; want 5000", bal)
	}
	if bal, _ := q.Balance(ctx, teamB); bal != 1200 {
		t.Fatalf("after UPDATE team_id B = %d; want 1200", bal)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM credit_ledger WHERE id = $1`, ledgerID); err != nil {
		t.Fatal(err)
	}
	if bal, _ := q.Balance(ctx, teamB); bal != 0 {
		t.Fatalf("after DELETE ledger row B = %d; want 0", bal)
	}

	// Verify CountAllMembers and ListTeams CTE.
	cnt, err := q.CountAllMembers(ctx, teamA)
	if err != nil || cnt != 2 {
		t.Fatalf("CountAllMembers(A) = %d, err = %v; want 2", cnt, err)
	}
	rows, err := q.ListTeams(ctx, store.ListTeamsParams{Actor: userA, Mine: true, Lim: 10, Off: 0})
	if err != nil || len(rows) != 2 {
		t.Fatalf("ListTeams len = %d, err = %v; want 2", len(rows), err)
	}
	if rows[0].Name != "alpha" || rows[0].Members != 2 || rows[1].Name != "beta" || rows[1].Members != 1 {
		t.Fatalf("unexpected ListTeams rows: %+v", rows)
	}

	// Verify meterBatch skips Ownership.Usage when !credit.exhausted(),
	// calls Ownership.Usage & Suspend when exhausted, and batches SetMetered.
	st := settings.NewStore(pool, "")
	if err := st.Register(Section); err != nil {
		t.Fatal(err)
	}
	if err := st.Register(BillingSection); err != nil {
		t.Fatal(err)
	}
	if err := st.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	if err := db.In(ctx, pool, func(tx *db.Tx) error {
		_, err := st.Update(ctx, tx, "billing", settings.Doc{
			"enforce": true,
			"prices":  map[string]any{"cpu_core": 4},
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.Reload(ctx); err != nil {
		t.Fatal(err)
	}

	var usageCallsForA, usageCallsForB, suspendCallsForB atomic.Int32
	own := &ownership.Registry{}
	own.Add(
		func(_ context.Context, _ *db.Tx, team uuid.UUID, _ *uuid.UUID) (map[string]int64, error) {
			if team == teamA {
				usageCallsForA.Add(1)
			}
			if team == teamB {
				usageCallsForB.Add(1)
			}
			return map[string]int64{"cpu_m": 1000}, nil
		},
		func(_ context.Context, _ *db.Tx, _ uuid.UUID, _ *uuid.UUID) (map[string]int64, error) {
			return map[string]int64{"cpu_m": 1000}, nil
		},
		nil,
		func(_ context.Context, _ *db.Tx, team uuid.UUID) error {
			if team == teamB {
				suspendCallsForB.Add(1)
			}
			return nil
		},
	)

	ev := events.New(nil)
	if err := ev.Declare("team", nil, []string{"team.credit_low", "team.credit_exhausted", "team.credit_frozen"}); err != nil {
		t.Fatal(err)
	}
	teams := &Teams{d: &module.Deps{
		Pool:      pool,
		Settings:  st,
		Ownership: own,
		Events:    ev,
	}}

	// Mark both teams due for metering (teamA has +5.0 credits; teamB has 0 credits).
	if _, err := pool.Exec(ctx, `UPDATE teams SET metered_at = now() - interval '15 minutes'`); err != nil {
		t.Fatal(err)
	}
	n, suspended, err := teams.meterBatch(ctx, time.Minute)
	if err != nil {
		t.Fatalf("meterBatch: %v", err)
	}
	if n != 2 || suspended != 1 {
		t.Fatalf("meterBatch got n=%d suspended=%d; want n=2 suspended=1", n, suspended)
	}
	if got := usageCallsForA.Load(); got != 0 {
		t.Fatalf("expected 0 Ownership.Usage calls for funded team A, got %d", got)
	}
	if got := usageCallsForB.Load(); got != 1 {
		t.Fatalf("expected 1 Ownership.Usage call for exhausted team B, got %d", got)
	}
	if got := suspendCallsForB.Load(); got != 1 {
		t.Fatalf("expected 1 Suspend call for exhausted team B, got %d", got)
	}

	// Verify deleting a team with credit_ledger rows succeeds cleanly via ON DELETE CASCADE.
	if err := q.DeleteTeam(ctx, teamA); err != nil {
		t.Fatalf("DeleteTeam with ledger rows failed: %v", err)
	}

	// Verify Down + Up migration symmetry.
	raw, err := migrations.ReadFile("migrations/00006_balance_and_indexes.sql")
	if err != nil {
		t.Fatal(err)
	}
	_, down, ok := strings.Cut(string(raw), "-- +goose Down")
	if !ok {
		t.Fatal("missing -- +goose Down in 00006_balance_and_indexes.sql")
	}
	if _, err := pool.Exec(ctx, down); err != nil {
		t.Fatalf("goose Down 00006 failed: %v", err)
	}
	execMigration(t, pool, "00006_balance_and_indexes.sql")
}

func TestMixedSliceAcceleratorBillingAndValidation(t *testing.T) {
	prices := Prices{
		GPU: 1.0,
		Accelerators: map[string]float64{
			"ascend-910b3-1-8": 2.0,
			"ascend-910b3-1-4": 4.0,
			"ascend-910b3-1-2": 7.5,
			"a100-1-4":         3.25,
		},
	}

	// Each slice class meters independently via gpu:<class>; unlisted classes fall back to GPU.
	cases := map[string]float64{
		Devices("ascend-910b3-1-8"): 2.0,
		Devices("ascend-910b3-1-4"): 4.0,
		Devices("ascend-910b3-1-2"): 7.5,
		Devices("a100-1-4"):         3.25,
		Devices("unlisted-tier"):    1.0,
	}
	for dim, want := range cases {
		if got := prices.of(dim); got != want {
			t.Errorf("Prices.of(%q) = %v, want %v", dim, got, want)
		}
	}

	// 15 minutes (0.25h) of 1x 1/2 (7.5/h) + 2x 1/8 (2.0/h each) = 1.875 + 1.0 = 2.875 credits.
	hours := 0.25
	costHalf := millis(1 * prices.of(Devices("ascend-910b3-1-2")) * hours)
	costEighth := millis(2 * prices.of(Devices("ascend-910b3-1-8")) * hours)
	if costHalf != 1875 || costEighth != 1000 {
		t.Fatalf("mixed slice millicredits = (%d, %d), want (1875, 1000)", costHalf, costEighth)
	}

	// Valid billing passes Validate(); negative, NaN, Inf, and empty class key are rejected.
	if err := (Billing{Prices: prices}).Validate(); err != nil {
		t.Fatalf("valid Billing rejected: %v", err)
	}
	for name, bad := range map[string]Billing{
		"negative slice price": {Prices: Prices{Accelerators: map[string]float64{"a100-1-4": -1}}},
		"NaN slice price":      {Prices: Prices{Accelerators: map[string]float64{"a100-1-4": math.NaN()}}},
		"+Inf slice price":     {Prices: Prices{Accelerators: map[string]float64{"a100-1-4": math.Inf(1)}}},
		"-Inf slice price":     {Prices: Prices{Accelerators: map[string]float64{"a100-1-4": math.Inf(-1)}}},
		"empty class key":      {Prices: Prices{Accelerators: map[string]float64{"  ": 2}}},
		"negative cpu price":   {Prices: Prices{CPUCore: -0.5}},
		"NaN gpu price":        {Prices: Prices{GPU: math.NaN()}},
	} {
		if err := bad.Validate(); err == nil {
			t.Errorf("%s: expected Validate() error, got nil", name)
		}
	}
}
