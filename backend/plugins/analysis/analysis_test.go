package analysis

import (
	"cmp"
	"context"
	"fmt"
	"net/url"
	"os"
	"slices"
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
	t.Cleanup(func() {
		dctx, dcancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = b.Client.Do(dctx, b.Client.B().Del().Key(b.StreamKey(eventStream), b.Key("analysis", "flush", "armed")).Build()).Error()
		dcancel()
		b.Close()
	})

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
			last_active_at timestamptz,
			end_user_subject text NOT NULL DEFAULT ''
		);
	`); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"migrations/00001_analysis.sql", "migrations/00002_indexes.sql", "migrations/00003_subject.sql"} {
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

func streamLen(t *testing.T, b *bus.Bus, stream string) int64 {
	t.Helper()
	n, err := b.Client.Do(t.Context(), b.Client.B().Xlen().Key(b.StreamKey(stream)).Build()).AsInt64()
	if err != nil {
		t.Fatalf("XLEN %s: %v", stream, err)
	}
	return n
}

func TestAnalysisStreamMaxLenDefaultAndOverride(t *testing.T) {
	if got := (&Analysis{}).maxStreamLen(); got != eventStreamMaxLen {
		t.Fatalf("default maxStreamLen = %d, want %d", got, eventStreamMaxLen)
	}
	if got := (&Analysis{streamMaxLen: 5}).maxStreamLen(); got != 5 {
		t.Fatalf("override maxStreamLen = %d, want 5", got)
	}
}

func TestAnalysisFlushAfterUserDeletion(t *testing.T) {
	pool, b := setupAnalysisInfra(t)
	st := settings.NewStore(nil, "")
	if err := st.Register(Section); err != nil {
		t.Fatal(err)
	}
	a := &Analysis{d: &module.Deps{Pool: pool, Bus: b, Settings: st}}
	gone := uuid.New()
	event := events.Event{ID: "queued", Type: "auth.login", At: time.Now(), Actor: &gone}
	if err := a.heard("login")(t.Context(), event); err != nil {
		t.Fatal(err)
	}
	if err := a.flush(t.Context(), &jobs.Job{}); err != nil {
		t.Fatal(err)
	}
	direct := Analysis{d: &module.Deps{Pool: pool, Settings: st}}
	event.ID = "direct"
	if err := direct.heard("login")(t.Context(), event); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM analysis_events WHERE user_id IS NULL").Scan(&count); err != nil || count != 2 {
		t.Fatalf("events without active user = %d, %v", count, err)
	}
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
	if got := streamLen(t, b, eventStream); got != 4 {
		t.Fatalf("XLEN before flush = %d, want 4", got)
	}

	flushJob := &jobs.Job{Kind: eventFlushJob}
	if err := a.flush(t.Context(), flushJob); err != nil {
		t.Fatalf("flush: %v", err)
	}
	if res, ok := flushJob.Result.(map[string]int); !ok || res["flushed"] != 4 {
		t.Fatalf("flush result = %#v, want flushed=4", flushJob.Result)
	}
	if got := streamLen(t, b, eventStream); got != 0 {
		t.Fatalf("XLEN after flush = %d, want 0", got)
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

func TestAnalysisFlushReclaimsCrashedConsumerPendingEntries(t *testing.T) {
	pool, b := setupAnalysisInfra(t)
	st := settings.NewStore(nil, "")
	if err := st.Register(Section); err != nil {
		t.Fatal(err)
	}
	userID := uuid.New()
	if _, err := pool.Exec(t.Context(), "INSERT INTO users (id, username) VALUES ($1, 'bob')", userID); err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC().Truncate(24 * time.Hour)
	crashed := &Analysis{d: &module.Deps{Pool: pool, Bus: b, Settings: st}}
	crashed.d.Config.Replica = "replica-crashed"
	if err := crashed.heard("login")(t.Context(), events.Event{
		ID: "orphan-1", Type: "auth.login", At: now, Actor: &userID,
	}); err != nil {
		t.Fatalf("heard orphan-1: %v", err)
	}
	if err := crashed.heard("login")(t.Context(), events.Event{
		ID: "orphan-2", Type: "auth.login", At: now, Actor: &userID,
	}); err != nil {
		t.Fatalf("heard orphan-2: %v", err)
	}

	// Simulate replica-crashed reading both entries from the stream group and dying before persisting/acking.
	if err := b.StreamGroupCreate(t.Context(), eventStream, eventGroup, "0"); err != nil {
		t.Fatal(err)
	}
	read, err := b.StreamReadGroup(t.Context(), eventStream, eventGroup, "replica-crashed", ">", eventBatchSize, 0)
	if err != nil || len(read) != 2 {
		t.Fatalf("crashed consumer read = (%d, %v), want 2", len(read), err)
	}

	// Another surviving replica runs flush after the idle threshold and must reclaim + persist both entries.
	survivor := &Analysis{
		d:         &module.Deps{Pool: pool, Bus: b, Settings: st},
		claimIdle: 5 * time.Millisecond,
	}
	survivor.d.Config.Replica = "replica-survivor"
	time.Sleep(15 * time.Millisecond)

	job := &jobs.Job{Kind: eventFlushJob}
	if err := survivor.flush(t.Context(), job); err != nil {
		t.Fatalf("survivor flush: %v", err)
	}
	if res, ok := job.Result.(map[string]int); !ok || res["flushed"] != 2 {
		t.Fatalf("survivor flush result = %#v, want flushed=2", job.Result)
	}
	if got := streamLen(t, b, eventStream); got != 0 {
		t.Fatalf("XLEN after survivor flush = %d, want 0", got)
	}

	var count int64
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM analysis_events").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 2 {
		t.Fatalf("analysis_events count = %d, want 2", count)
	}

	// Subsequent flush must be a no-op (all reclaimed entries were ACKed).
	job2 := &jobs.Job{Kind: eventFlushJob}
	if err := survivor.flush(t.Context(), job2); err != nil {
		t.Fatalf("second flush: %v", err)
	}
	if res, ok := job2.Result.(map[string]int); !ok || res["flushed"] != 0 {
		t.Fatalf("second flush result = %#v, want flushed=0", job2.Result)
	}
}

func TestAnalysisStreamFullFallbackPreservesBacklog(t *testing.T) {
	pool, b := setupAnalysisInfra(t)
	st := settings.NewStore(nil, "")
	if err := st.Register(Section); err != nil {
		t.Fatal(err)
	}
	userID := uuid.New()
	if _, err := pool.Exec(t.Context(), "INSERT INTO users (id, username) VALUES ($1, 'carol')", userID); err != nil {
		t.Fatal(err)
	}

	listIDs := func() []string {
		t.Helper()
		rows, err := pool.Query(t.Context(), "SELECT id FROM analysis_events ORDER BY id")
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var ids []string
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				t.Fatal(err)
			}
			ids = append(ids, id)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return ids
	}

	a := &Analysis{
		d:            &module.Deps{Pool: pool, Bus: b, Settings: st},
		streamMaxLen: 3,
	}
	now := time.Now().UTC().Truncate(24 * time.Hour)

	// Fill the stream to its exact cap; PostgreSQL stays untouched while buffered.
	for i := 1; i <= 3; i++ {
		if err := a.heard("login")(t.Context(), events.Event{
			ID: fmt.Sprintf("backlog-%d", i), Type: "auth.login", At: now, Actor: &userID,
		}); err != nil {
			t.Fatalf("heard backlog-%d: %v", i, err)
		}
	}
	if got := streamLen(t, b, eventStream); got != 3 {
		t.Fatalf("XLEN at cap = %d, want 3", got)
	}
	if ids := listIDs(); len(ids) != 0 {
		t.Fatalf("DB rows before overflow = %v, want empty", ids)
	}

	// Overflow events must fall back directly to PostgreSQL without evicting
	// any unpersisted entries from the full stream.
	for i := 1; i <= 2; i++ {
		if err := a.heard("login")(t.Context(), events.Event{
			ID: fmt.Sprintf("overflow-%d", i), Type: "auth.login", At: now, Actor: &userID,
		}); err != nil {
			t.Fatalf("heard overflow-%d: %v", i, err)
		}
	}
	if got := streamLen(t, b, eventStream); got != 3 {
		t.Fatalf("XLEN after overflow = %d, want 3 (unpersisted backlog preserved)", got)
	}
	wantOverflow := []string{"overflow-1", "overflow-2"}
	if ids := listIDs(); !slices.Equal(ids, wantOverflow) {
		t.Fatalf("DB rows after overflow = %v, want %v", ids, wantOverflow)
	}

	// When both the stream is full and PostgreSQL fails, heard must propagate
	// the DB error so core/jobs retries instead of dropping the event silently.
	closedPool, err := pgxpool.New(t.Context(), "postgresql://127.0.0.1:1/skip")
	if err != nil {
		t.Fatal(err)
	}
	closedPool.Close()
	broken := &Analysis{
		d:            &module.Deps{Pool: closedPool, Bus: b, Settings: st},
		streamMaxLen: 3,
	}
	if err := broken.heard("login")(t.Context(), events.Event{
		ID: "overflow-pg-err", Type: "auth.login", At: now, Actor: &userID,
	}); err == nil {
		t.Fatal("heard on full stream with failed PostgreSQL = nil, want error")
	}
	if got := streamLen(t, b, eventStream); got != 3 {
		t.Fatalf("XLEN after double-fault = %d, want 3", got)
	}

	// Flushing persists the intact stream backlog and XDELs it so XLEN returns to 0.
	flushJob := &jobs.Job{Kind: eventFlushJob}
	if err := a.flush(t.Context(), flushJob); err != nil {
		t.Fatalf("flush: %v", err)
	}
	if res, ok := flushJob.Result.(map[string]int); !ok || res["flushed"] != 3 {
		t.Fatalf("flush result = %#v, want flushed=3", flushJob.Result)
	}
	if got := streamLen(t, b, eventStream); got != 0 {
		t.Fatalf("XLEN after flush = %d, want 0", got)
	}
	wantAll := []string{"backlog-1", "backlog-2", "backlog-3", "overflow-1", "overflow-2"}
	if ids := listIDs(); !slices.Equal(ids, wantAll) {
		t.Fatalf("DB rows after flush = %v, want %v", ids, wantAll)
	}

	// After XDEL drains the stream, new events buffer in Valkey again.
	if err := a.heard("start")(t.Context(), events.Event{
		ID: "after-drain-1", Type: "workspace.running", At: now, Detail: map[string]any{"creator": userID.String()},
	}); err != nil {
		t.Fatalf("heard after-drain-1: %v", err)
	}
	if got := streamLen(t, b, eventStream); got != 1 {
		t.Fatalf("XLEN after post-drain event = %d, want 1", got)
	}
	if ids := listIDs(); !slices.Equal(ids, wantAll) {
		t.Fatalf("DB rows before second flush = %v, want %v", ids, wantAll)
	}
	flushJob2 := &jobs.Job{Kind: eventFlushJob}
	if err := a.flush(t.Context(), flushJob2); err != nil {
		t.Fatalf("second flush: %v", err)
	}
	if res, ok := flushJob2.Result.(map[string]int); !ok || res["flushed"] != 1 {
		t.Fatalf("second flush result = %#v, want flushed=1", flushJob2.Result)
	}
	if got := streamLen(t, b, eventStream); got != 0 {
		t.Fatalf("XLEN after second flush = %d, want 0", got)
	}
	wantFinal := []string{"after-drain-1", "backlog-1", "backlog-2", "backlog-3", "overflow-1", "overflow-2"}
	if ids := listIDs(); !slices.Equal(ids, wantFinal) {
		t.Fatalf("DB rows after second flush = %v, want %v", ids, wantFinal)
	}
}

func TestAnalysisDistinctDelegatedSubjects(t *testing.T) {
	pool, b := setupAnalysisInfra(t)
	st := settings.NewStore(nil, "")
	if err := st.Register(Section); err != nil {
		t.Fatal(err)
	}
	svcID, realUserID := uuid.New(), uuid.New()
	teamID, tplID := uuid.New(), uuid.New()
	if _, err := pool.Exec(t.Context(), `INSERT INTO users (id, username) VALUES ($1, 'svc-lms'), ($2, 'bob')`, svcID, realUserID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO teams (id, name) VALUES ($1, 'cs101')`, teamID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO templates (id, name) VALUES ($1, 'python')`, tplID); err != nil {
		t.Fatal(err)
	}

	a := &Analysis{d: &module.Deps{Pool: pool, Bus: b, Settings: st}}
	now := time.Now().UTC().Truncate(24 * time.Hour)

	// One service account logs 3 distinct delegated students (plus 1 duplicate) via Valkey Stream
	// and 1 non-delegated user directly.
	for i, subj := range []string{"stu-1", "stu-2", "stu-1", "stu-3"} {
		if err := a.heard("login")(t.Context(), events.Event{
			ID: fmt.Sprintf("svc-login-%d", i), Type: "auth.login", At: now, Actor: &svcID,
			Detail: map[string]any{"subject": subj},
		}); err != nil {
			t.Fatalf("heard svc-login-%d: %v", i, err)
		}
	}
	if err := a.flush(t.Context(), &jobs.Job{Kind: eventFlushJob}); err != nil {
		t.Fatalf("flush: %v", err)
	}

	// Direct fallback with empty subject falls back to user_id::text (realUserID).
	noBus := &Analysis{d: &module.Deps{Pool: pool, Settings: st}}
	if err := noBus.heard("login")(t.Context(), events.Event{
		ID: "bob-login", Type: "auth.login", At: now, Actor: &realUserID,
	}); err != nil {
		t.Fatalf("heard bob-login: %v", err)
	}

	// Also insert analysis_minutes rows owned by the same svcID with 2 subjects (one overlapping stu-1, one new stu-4).
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO analysis_minutes (day, workspace_id, user_id, subject, team_id, template_id, running_minutes, active_minutes)
		VALUES
			($1, 'ws-1', $2, 'stu-1', $3, $4, 30, 15),
			($1, 'ws-2', $2, 'stu-4', $3, $4, 20, 10)
	`, date(now), svcID, teamID, tplID); err != nil {
		t.Fatal(err)
	}

	// Expect 5 distinct active users: stu-1, stu-2, stu-3, stu-4, and realUserID.
	days, err := store.New(pool).Daily(t.Context(), store.DailyParams{Since: date(now), Until: date(now)})
	if err != nil || len(days) != 1 {
		t.Fatalf("Daily = (%+v, %v)", days, err)
	}
	if days[0].ActiveUsers != 5 || days[0].Logins != 5 {
		t.Fatalf("Daily[0] = %+v, want active_users=5 logins=5", days[0])
	}
	totals, err := store.New(pool).Totals(t.Context(), store.TotalsParams{Since: date(now), Until: date(now)})
	if err != nil {
		t.Fatal(err)
	}
	if totals.ActiveUsers != 5 || totals.Workspaces != 2 {
		t.Fatalf("Totals = %+v, want active_users=5 workspaces=2", totals)
	}
	byTeam, err := store.New(pool).ByTeam(t.Context(), store.ByTeamParams{Since: date(now), Until: date(now), Lim: 10})
	if err != nil || len(byTeam) != 1 || byTeam[0].Users != 2 {
		t.Fatalf("ByTeam = (%+v, %v), want 1 team with 2 distinct subjects", byTeam, err)
	}
	byTpl, err := store.New(pool).ByTemplate(t.Context(), store.ByTemplateParams{Since: date(now), Until: date(now), Lim: 10})
	if err != nil || len(byTpl) != 1 || byTpl[0].Users != 2 {
		t.Fatalf("ByTemplate = (%+v, %v), want 1 template with 2 distinct subjects", byTpl, err)
	}

	// Count populates analysis_minutes.subject from workspaces.end_user_subject.
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO workspaces (id, created_by, team_id, template_id, phase, last_active_at, end_user_subject)
		VALUES ('ws-count', $1, $2, $3, 'running', now(), 'stu-5')
	`, svcID, teamID, tplID); err != nil {
		t.Fatal(err)
	}
	if err := store.New(pool).Count(t.Context(), store.CountParams{
		Day:   date(now),
		Step:  5,
		Since: now.Add(-time.Hour),
	}); err != nil {
		t.Fatalf("Count: %v", err)
	}
	var countedSubject string
	if err := pool.QueryRow(t.Context(), `SELECT subject FROM analysis_minutes WHERE workspace_id = 'ws-count'`).Scan(&countedSubject); err != nil {
		t.Fatal(err)
	}
	if countedSubject != "stu-5" {
		t.Fatalf("analysis_minutes.subject = %q, want stu-5", countedSubject)
	}
}
