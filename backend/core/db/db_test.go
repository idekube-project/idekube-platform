package db

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestAFinishedTransactionTakesNoMoreStatements(t *testing.T) {
	for name, finish := range map[string]func(*Tx){
		"committed":   func(tx *Tx) { _ = tx.Commit(t.Context()) },
		"rolled back": func(tx *Tx) { tx.Rollback(t.Context()) },
	} {
		tx := Begin(nil)
		finish(tx)
		if _, err := tx.Exec(t.Context(), "SELECT 1"); !errors.Is(err, ErrFinished) {
			t.Errorf("%s: Exec got %v", name, err)
		}
		if _, err := tx.Query(t.Context(), "SELECT 1"); !errors.Is(err, ErrFinished) {
			t.Errorf("%s: Query got %v", name, err)
		}
		var n int
		if err := tx.QueryRow(t.Context(), "SELECT 1").Scan(&n); !errors.Is(err, ErrFinished) {
			t.Errorf("%s: QueryRow got %v", name, err)
		}

		rtx := BeginRead(nil, nil)
		finish(rtx)
		if _, err := rtx.Exec(t.Context(), "SELECT 1"); !errors.Is(err, ErrFinished) {
			t.Errorf("read %s: Exec got %v", name, err)
		}
		if _, err := rtx.Query(t.Context(), "SELECT 1"); !errors.Is(err, ErrFinished) {
			t.Errorf("read %s: Query got %v", name, err)
		}
		if err := rtx.QueryRow(t.Context(), "SELECT 1").Scan(&n); !errors.Is(err, ErrFinished) {
			t.Errorf("read %s: QueryRow got %v", name, err)
		}
		if err := tx.Commit(t.Context()); !errors.Is(err, ErrFinished) {
			t.Errorf("%s: second Commit got %v, want ErrFinished", name, err)
		}
		hookRan := false
		tx.OnCommit(func(context.Context) { hookRan = true })
		if err := tx.Commit(t.Context()); !errors.Is(err, ErrFinished) || hookRan {
			t.Errorf("%s: OnCommit+Commit on finished tx got err=%v hookRan=%v", name, err, hookRan)
		}
	}
}

func TestNeedsPrimaryTx(t *testing.T) {
	cases := []struct {
		name string
		sql  string
		want bool
	}{
		{"plain select", "SELECT id, updated_at, deleted_at FROM users WHERE id = $1", false},
		{"sqlc comment select", "-- name: GetUser :one\nSELECT * FROM users WHERE id = $1", false},
		{"block comment select", "/* outer /* inner */ */ SELECT 1", false},
		{"string literal for update", "SELECT 'FOR UPDATE' AS label, 'INSERT INTO x' FROM users", false},
		{"dollar quoted for update", "SELECT $$FOR UPDATE$$, $tag$DELETE FROM x$tag$ FROM users WHERE id = $1", false},
		{"readonly cte", "WITH minutes AS (SELECT day, count(*) FROM analysis_events GROUP BY day) SELECT * FROM minutes", false},
		{"values", "VALUES (1, 2)", false},
		{"insert returning", "INSERT INTO audit_logs (action) VALUES ($1) RETURNING id, at", true},
		{"update returning", "UPDATE users SET status = $2 WHERE id = $1 RETURNING *", true},
		{"delete returning", "DELETE FROM tokens WHERE id = $1 RETURNING id", true},
		{"mutating cte", "WITH cleared AS (DELETE FROM recovery_codes WHERE user_id = $1) INSERT INTO recovery_codes VALUES ($1)", true},
		{"select for update", "SELECT * FROM users WHERE id = $1 FOR UPDATE", true},
		{"select for update of", "SELECT * FROM workspaces w FOR UPDATE OF w SKIP LOCKED", true},
		{"select for no key update", "SELECT * FROM teams WHERE id = $1 FOR NO KEY UPDATE", true},
		{"select for share", "SELECT * FROM teams WHERE id = $1 FOR SHARE", true},
		{"select for key share", "SELECT * FROM teams WHERE id = $1 FOR KEY SHARE", true},
		{"advisory xact lock", "SELECT pg_advisory_xact_lock(hashtext($1))", true},
		{"try advisory lock", "SELECT pg_try_advisory_xact_lock(42)", true},
		{"nextval", "SELECT nextval('my_seq')", true},
		{"setval", "SELECT setval('my_seq', 10)", true},
	}
	for _, tc := range cases {
		if got := needsPrimaryTx(tc.sql); got != tc.want {
			t.Errorf("%s: needsPrimaryTx(%q) = %v, want %v", tc.name, tc.sql, got, tc.want)
		}
	}
}

type queryRecorder struct {
	mu   sync.Mutex
	sqls []string
}

func (r *queryRecorder) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	r.mu.Lock()
	r.sqls = append(r.sqls, strings.TrimSpace(data.SQL))
	r.mu.Unlock()
	return ctx
}

func (r *queryRecorder) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func (r *queryRecorder) snapshot() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.sqls)
}

func (r *queryRecorder) reset() {
	r.mu.Lock()
	r.sqls = nil
	r.mu.Unlock()
}

func testDBURL() string {
	if u := os.Getenv("IDEKUBE_TEST_DATABASE_URL"); u != "" {
		return u
	}
	return "postgresql://idekube:idekube@127.0.0.1:5432/idekube_test"
}

func openTracedPool(t *testing.T, readOnly bool) (*pgxpool.Pool, *queryRecorder) {
	t.Helper()
	cfg, err := pgxpool.ParseConfig(testDBURL())
	if err != nil {
		t.Fatalf("parse url: %v", err)
	}
	cfg.MaxConns = 4
	for param, value := range Timeouts {
		if _, ok := cfg.ConnConfig.RuntimeParams[param]; !ok {
			cfg.ConnConfig.RuntimeParams[param] = value
		}
	}
	if readOnly {
		cfg.ConnConfig.RuntimeParams["default_transaction_read_only"] = "on"
	}
	rec := &queryRecorder{}
	cfg.ConnConfig.Tracer = rec
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Skipf("postgres unavailable: %v", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		t.Skipf("postgres unavailable: %v", err)
	}
	t.Cleanup(pool.Close)
	rec.reset()
	return pool, rec
}

func TestOpenReadSetsReadOnlyRuntimeParam(t *testing.T) {
	if testing.Short() {
		t.Skip("extended test")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	pool, err := OpenRead(ctx, testDBURL())
	if err != nil {
		t.Skipf("postgres unavailable: %v", err)
	}
	defer pool.Close()
	if err := pool.Ping(ctx); err != nil {
		t.Skipf("postgres unavailable: %v", err)
	}
	var ro string
	if err := pool.QueryRow(ctx, "SHOW default_transaction_read_only").Scan(&ro); err != nil {
		t.Fatalf("SHOW default_transaction_read_only: %v", err)
	}
	if ro != "on" {
		t.Fatalf("default_transaction_read_only = %q, want on", ro)
	}
	var lockTimeout string
	if err := pool.QueryRow(ctx, "SHOW lock_timeout").Scan(&lockTimeout); err != nil {
		t.Fatalf("SHOW lock_timeout: %v", err)
	}
	if lockTimeout != Timeouts["lock_timeout"] {
		t.Fatalf("lock_timeout = %q, want %q", lockTimeout, Timeouts["lock_timeout"])
	}
}

func TestBeginReadAutocommitZeroBeginCommitAndFallbackToPrimary(t *testing.T) {
	if testing.Short() {
		t.Skip("extended test")
	}
	primary, primaryLog := openTracedPool(t, false)
	replica, replicaLog := openTracedPool(t, true)
	ctx := t.Context()

	// 1. Pure read via Query and QueryRow runs autocommit on readPool with zero BEGIN/COMMIT.
	tx := BeginRead(primary, replica)
	var v int
	if err := tx.QueryRow(ctx, "SELECT 42").Scan(&v); err != nil || v != 42 {
		t.Fatalf("QueryRow got (%d, %v)", v, err)
	}
	rows, err := tx.Query(ctx, "SELECT 7")
	if err != nil {
		t.Fatalf("Query: %v", err)
	}
	rows.Close()
	if tx.Active() {
		t.Fatal("expected read-only BeginRead to stay inactive (no primary tx)")
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("Commit: %v", err)
	}
	if got := primaryLog.snapshot(); len(got) != 0 {
		t.Fatalf("expected zero primary queries, got %v", got)
	}
	for _, q := range replicaLog.snapshot() {
		if strings.EqualFold(q, "begin") || strings.EqualFold(q, "commit") {
			t.Fatalf("unexpected transaction control statement on read pool: %q", q)
		}
	}
	if len(replicaLog.snapshot()) != 2 {
		t.Fatalf("expected 2 queries on read pool, got %v", replicaLog.snapshot())
	}

	// 2. Fallback to primary transaction on Exec (even after an earlier read) + OnCommit hook.
	primaryLog.reset()
	replicaLog.reset()
	tx = BeginRead(primary, replica)
	defer tx.Rollback(ctx)
	if err := tx.QueryRow(ctx, "SELECT 1").Scan(&v); err != nil {
		t.Fatalf("initial read: %v", err)
	}
	if _, err := tx.Exec(ctx, "CREATE TEMP TABLE IF NOT EXISTS db_read_fallback_test (x int) ON COMMIT DROP"); err != nil {
		t.Fatalf("Exec fallback: %v", err)
	}
	if !tx.Active() {
		t.Fatal("expected Exec to promote BeginRead to an active primary tx")
	}
	// Subsequent QueryRow must stay on the promoted primary tx, not replica.
	if err := tx.QueryRow(ctx, "SELECT count(*) FROM db_read_fallback_test").Scan(&v); err != nil {
		t.Fatalf("post-Exec QueryRow: %v", err)
	}
	hookRan := false
	tx.OnCommit(func(context.Context) { hookRan = true })
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("Commit: %v", err)
	}
	if !hookRan {
		t.Fatal("OnCommit hook did not run")
	}
	if got := replicaLog.snapshot(); len(got) != 1 {
		t.Fatalf("expected only initial read on replica, got %v", got)
	}
	pSQLs := primaryLog.snapshot()
	if len(pSQLs) < 4 || !strings.EqualFold(pSQLs[0], "begin") || !strings.EqualFold(pSQLs[len(pSQLs)-1], "commit") {
		t.Fatalf("expected BEGIN...COMMIT on primary, got %v", pSQLs)
	}

	// 3. Fallback to primary transaction on Nested savepoint.
	primaryLog.reset()
	replicaLog.reset()
	tx = BeginRead(primary, replica)
	defer tx.Rollback(ctx)
	nestedHook := false
	if err := tx.Nested(ctx, func(inner *Tx) error {
		inner.OnCommit(func(context.Context) { nestedHook = true })
		return inner.QueryRow(ctx, "SELECT 1").Scan(&v)
	}); err != nil {
		t.Fatalf("Nested: %v", err)
	}
	if !tx.Active() {
		t.Fatal("expected Nested to promote BeginRead to primary tx")
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("Commit after Nested: %v", err)
	}
	if !nestedHook {
		t.Fatal("nested OnCommit hook did not run")
	}
	if len(replicaLog.snapshot()) != 0 {
		t.Fatalf("expected zero replica queries on Nested, got %v", replicaLog.snapshot())
	}

	// 4. Fallback to primary transaction on QueryRow with FOR UPDATE (readPool has read-only default).
	primaryLog.reset()
	replicaLog.reset()
	tx = BeginRead(primary, replica)
	defer tx.Rollback(ctx)
	if err := tx.QueryRow(ctx, "SELECT pg_advisory_xact_lock(998877)").Scan(new(any)); err != nil {
		t.Fatalf("advisory lock via QueryRow: %v", err)
	}
	if !tx.Active() {
		t.Fatal("expected advisory lock QueryRow to promote to primary tx")
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("Commit after lock: %v", err)
	}
	if len(replicaLog.snapshot()) != 0 {
		t.Fatalf("expected zero replica queries for lock, got %v", replicaLog.snapshot())
	}

	// 5. OnCommit alone still runs on Commit and drops on Rollback.
	ran := 0
	tx = BeginRead(primary, replica)
	tx.OnCommit(func(context.Context) { ran++ })
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("Commit hook-only: %v", err)
	}
	if ran != 1 {
		t.Fatalf("hook ran %d times, want 1", ran)
	}
	tx = BeginRead(primary, replica)
	tx.OnCommit(func(context.Context) { ran++ })
	tx.Rollback(ctx)
	if ran != 1 {
		t.Fatalf("hook ran after Rollback: %d", ran)
	}
}
