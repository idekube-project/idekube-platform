package analysis

import (
	"cmp"
	"context"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/idekube-project/idekube-platform/backend/core/bus"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/events"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
	"github.com/idekube-project/idekube-platform/backend/plugins/analysis/store"
)

func setupAnalysisInfra(t *testing.T) (*pgxpool.Pool, *bus.Bus) {
	t.Helper()
	baseURL := cmp.Or(os.Getenv("IDEKUBE_TEST_DATABASE_URL"), "postgresql://idekube:idekube@127.0.0.1:5432/idekube_test")
	valkeyURL := cmp.Or(os.Getenv("IDEKUBE_TEST_VALKEY_URL"), "valkey://127.0.0.1:6379/15")

	adminPool, err := pgxpool.New(t.Context(), baseURL)
	if err != nil {
		t.Skipf("postgres unavailable: %v", err)
	}
	if err := adminPool.Ping(t.Context()); err != nil {
		adminPool.Close()
		t.Skipf("postgres unavailable: %v", err)
	}
	b, err := bus.Open(valkeyURL, "test-analysis-"+strings.ReplaceAll(uuid.NewString(), "-", ""))
	if err != nil {
		adminPool.Close()
		t.Skipf("valkey unavailable: %v", err)
	}
	if err := b.Client.Do(t.Context(), b.Client.B().Ping().Build()).Error(); err != nil {
		b.Close()
		adminPool.Close()
		t.Skipf("valkey unavailable: %v", err)
	}
	t.Cleanup(b.Close)

	schema := "test_analysis_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if _, err := adminPool.Exec(t.Context(), "CREATE SCHEMA "+schema); err != nil {
		adminPool.Close()
		t.Fatalf("create schema: %v", err)
	}
	t.Cleanup(func() {
		_, _ = adminPool.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+schema+" CASCADE")
		adminPool.Close()
	})

	u, err := url.Parse(baseURL)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	pool, err := db.Open(t.Context(), u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)

	if _, err := pool.Exec(t.Context(), `
		CREATE TABLE users (id uuid PRIMARY KEY, username varchar(64) NOT NULL DEFAULT '');
		CREATE TABLE teams (id uuid PRIMARY KEY, name varchar(128) NOT NULL DEFAULT '');
		CREATE TABLE templates (id uuid PRIMARY KEY, name varchar(128) NOT NULL DEFAULT '');
		CREATE TABLE workspaces (
			id varchar(16) PRIMARY KEY,
			created_by uuid,
			team_id uuid,
			template_id uuid,
			phase varchar(32) NOT NULL DEFAULT 'stopped',
			last_active_at timestamptz
		);
	`); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"migrations/00001_analysis.sql", "migrations/00002_indexes.sql"} {
		raw, err := migrations.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		up, _, _ := strings.Cut(string(raw), "-- +goose Down")
		up = strings.TrimPrefix(up, "-- +goose Up")
		if _, err := pool.Exec(t.Context(), up); err != nil {
			t.Fatalf("apply %s: %v", name, err)
		}
	}
	return pool, b
}

func TestAnalysisStreamBatchingFallbackQueriesAndPrune(t *testing.T) {
	pool, b := setupAnalysisInfra(t)
	st := settings.NewStore(nil, "")
	if err := st.Register(Section); err != nil {
		t.Fatal(err)
	}
	userID := uuid.New()
	if _, err := pool.Exec(t.Context(), "INSERT INTO users (id, username) VALUES ($1, 'alice')", userID); err != nil {
		t.Fatal(err)
	}

	a := &Analysis{d: &module.Deps{Pool: pool, Bus: b, Settings: st}}
	now := time.Now().UTC().Truncate(24 * time.Hour)

	// Push events through Valkey Stream; DB must stay untouched until flush runs.
	for i := range 3 {
		if err := a.heard("login")(t.Context(), events.Event{
			ID: "login-" + string(rune('a'+i)), Type: "auth.login", At: now, Actor: &userID,
		}); err != nil {
			t.Fatalf("heard login: %v", err)
		}
	}
	if err := a.heard("start")(t.Context(), events.Event{
		ID: "start-1", Type: "workspace.running", At: now, Detail: map[string]any{"creator": userID.String()},
	}); err != nil {
		t.Fatalf("heard start: %v", err)
	}

	var preCount int64
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM analysis_events").Scan(&preCount); err != nil {
		t.Fatal(err)
	}
	if preCount != 0 {
		t.Fatalf("expected 0 DB rows before stream flush, got %d", preCount)
	}

	flushJob := &jobs.Job{Kind: eventFlushJob}
	if err := a.flush(t.Context(), flushJob); err != nil {
		t.Fatalf("flush: %v", err)
	}
	if res, ok := flushJob.Result.(map[string]int); !ok || res["flushed"] != 4 {
		t.Fatalf("flush result = %#v, want flushed=4", flushJob.Result)
	}

	// Fallback when Bus is nil writes directly to PostgreSQL.
	noBus := &Analysis{d: &module.Deps{Pool: pool, Settings: st}}
	if err := noBus.heard("login")(t.Context(), events.Event{
		ID: "login-direct", Type: "auth.login", At: now, Actor: &userID,
	}); err != nil {
		t.Fatalf("direct fallback failed: %v", err)
	}

	// Daily CTE query and PerPerson cursor query see all 5 events (4 logins, 1 start).
	days, err := store.New(pool).Daily(t.Context(), store.DailyParams{Since: date(now), Until: date(now)})
	if err != nil || len(days) != 1 {
		t.Fatalf("Daily = (%+v, %v)", days, err)
	}
	if days[0].ActiveUsers != 1 || days[0].Logins != 4 || days[0].Starts != 1 {
		t.Fatalf("Daily[0] = %+v, want active=1 logins=4 starts=1", days[0])
	}
	people, err := store.New(pool).PerPerson(t.Context(), store.PerPersonParams{
		Since: date(now), Until: date(now), AfterDay: date(time.Time{}), Lim: 100,
	})
	if err != nil || len(people) != 1 || people[0].Logins != 4 || people[0].Starts != 1 {
		t.Fatalf("PerPerson = (%+v, %v)", people, err)
	}

	// Batched prune deletes old rows and leaves today's rows intact.
	old := now.AddDate(-3, 0, 0)
	if err := store.New(pool).Event(t.Context(), store.EventParams{ID: "old-1", Day: date(old), UserID: &userID, Kind: "login"}); err != nil {
		t.Fatal(err)
	}
	pruneJob := &jobs.Job{Kind: "analysis.prune"}
	if err := a.prune(t.Context(), pruneJob); err != nil {
		t.Fatalf("prune: %v", err)
	}
	if res, ok := pruneJob.Result.(map[string]int64); !ok || res["deleted"] != 1 {
		t.Fatalf("prune result = %#v, want deleted=1", pruneJob.Result)
	}
}
