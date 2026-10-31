package db_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/idekube-project/idekube-platform/internal/core/db"
	"github.com/idekube-project/idekube-platform/internal/core/db/dbtest"
)

type tableAuditHook struct {
	err error
}

func (h tableAuditHook) OnGlobalScope(ctx context.Context, tx db.Tx, reason string, actor db.Actor) error {
	if h.err != nil {
		return h.err
	}
	_, err := tx.Exec(ctx, "INSERT INTO scope_audit (reason, actor) VALUES ($1, $2)", reason, string(actor.Type)+":"+actor.ID)
	return err
}

func scopedIDs(t *testing.T, repo db.Repository, scope db.TenantScope) string {
	t.Helper()
	var ids string
	err := repo.InTx(context.Background(), db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
		return repo.QueryRow(ctx, tx, scope, "SELECT coalesce(string_agg(w.id, ',' ORDER BY w.id), '') FROM widgets w WHERE {scope:w.team_id}").Scan(&ids)
	})
	if err != nil {
		t.Fatalf("scoped query: %v", err)
	}
	return ids
}

// AC-INV-TEN-001 / INV-TEN-008: scoped statements see only their teams; GlobalScope is audited in the same transaction.
func TestRepositoryScopesTenantQueries(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.Open(t, dbtest.SessionConfig())
	mustExec(t, pool, "CREATE TABLE widgets (id text PRIMARY KEY, team_id text NOT NULL)")
	mustExec(t, pool, "CREATE TABLE scope_audit (reason text NOT NULL, actor text NOT NULL)")
	mustExec(t, pool, "INSERT INTO widgets VALUES ('a1', 'a'), ('a2', 'a'), ('b1', 'b'), ('c1', 'c')")
	repo, err := db.NewRepository(pool, tableAuditHook{})
	if err != nil {
		t.Fatal(err)
	}
	global := db.GlobalScope("support case 7", db.Actor{Type: db.ActorUser, ID: "u1"})

	if got := scopedIDs(t, repo, db.TeamScope("a")); got != "a1,a2" {
		t.Errorf("TeamScope(a) = %s", got)
	}
	if got := scopedIDs(t, repo, db.SubtreeScope([]string{"a", "b"})); got != "a1,a2,b1" {
		t.Errorf("SubtreeScope(a, b) = %s", got)
	}
	if got := scopedIDs(t, repo, db.TeamScope("z")); got != "" {
		t.Errorf("TeamScope(z) = %s", got)
	}
	if got := scopedIDs(t, repo, global); got != "a1,a2,b1,c1" {
		t.Errorf("GlobalScope = %s", got)
	}
	if got := queryString(t, pool, "SELECT string_agg(reason || ' by ' || actor, ';') FROM scope_audit"); got != "support case 7 by USER:u1" {
		t.Errorf("audit rows = %s", got)
	}

	rollback := errors.New("rollback")
	err = repo.InTx(ctx, db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
		if _, err := repo.Exec(ctx, tx, global, "UPDATE widgets SET team_id = team_id WHERE {scope:team_id}"); err != nil {
			return err
		}
		return rollback
	})
	if !errors.Is(err, rollback) {
		t.Fatal(err)
	}
	if got := queryString(t, pool, "SELECT count(*)::text FROM scope_audit"); got != "1" {
		t.Errorf("audit rows after a rolled-back global query = %s; the audit must share the query's transaction", got)
	}

	err = repo.InTx(ctx, db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
		n, err := repo.Exec(ctx, tx, db.TeamScope("b"), "UPDATE widgets SET id = id || $1 WHERE {scope:team_id}", "x")
		if err == nil && n != 1 {
			t.Errorf("scoped update affected %d rows, want 1", n)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// INV-OBS-001: no unaudited global query runs.
func TestRepositoryGlobalScopeFailsClosed(t *testing.T) {
	pool := dbtest.Open(t, dbtest.SessionConfig())
	mustExec(t, pool, "CREATE TABLE widgets (id text PRIMARY KEY, team_id text NOT NULL)")
	mustExec(t, pool, "INSERT INTO widgets VALUES ('a1', 'a')")
	hookErr := errors.New("audit unavailable")
	repo, err := db.NewRepository(pool, tableAuditHook{err: hookErr})
	if err != nil {
		t.Fatal(err)
	}
	err = repo.InTx(context.Background(), db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
		_, err := repo.Exec(ctx, tx, db.GlobalScope("cleanup", db.Actor{Type: db.ActorSystem, ID: "system"}), "DELETE FROM widgets WHERE {scope:team_id}")
		return err
	})
	if !errors.Is(err, hookErr) {
		t.Fatalf("global delete with a failing audit = %v", err)
	}
	if got := queryString(t, pool, "SELECT count(*)::text FROM widgets"); got != "1" {
		t.Fatalf("rows left = %s, want 1", got)
	}
}

// INV-OBS-001: GlobalScope in a read-only transaction fails with a clear error before its audit or the query reaches
// PostgreSQL, instead of failing at the audit insert; scoped reads still run read-only.
func TestRepositoryGlobalScopeNeedsAReadWriteTransaction(t *testing.T) {
	pool := dbtest.Open(t, dbtest.SessionConfig())
	mustExec(t, pool, "CREATE TABLE widgets (id text PRIMARY KEY, team_id text NOT NULL)")
	mustExec(t, pool, "CREATE TABLE scope_audit (reason text NOT NULL, actor text NOT NULL)")
	mustExec(t, pool, "INSERT INTO widgets VALUES ('a1', 'a')")
	repo, err := db.NewRepository(pool, tableAuditHook{})
	if err != nil {
		t.Fatal(err)
	}
	var ids string
	err = repo.InTx(context.Background(), db.TxOptions{ReadOnly: true}, func(ctx context.Context, tx db.Tx) error {
		return repo.QueryRow(ctx, tx, db.GlobalScope("report", db.Actor{Type: db.ActorSystem, ID: "system"}),
			"SELECT string_agg(id, ',') FROM widgets WHERE {scope:team_id}").Scan(&ids)
	})
	var pgErr *pgconn.PgError
	if err == nil || errors.As(err, &pgErr) || !strings.Contains(err.Error(), "read-only transaction") {
		t.Fatalf("GlobalScope query in a read-only transaction = %v, want the access mode error before any statement", err)
	}
	if got := scopedIDsReadOnly(t, repo, db.TeamScope("a")); got != "a1" {
		t.Fatalf("TeamScope in a read-only transaction = %q", got)
	}
}

func scopedIDsReadOnly(t *testing.T, repo db.Repository, scope db.TenantScope) string {
	t.Helper()
	var ids string
	err := repo.InTx(context.Background(), db.TxOptions{ReadOnly: true}, func(ctx context.Context, tx db.Tx) error {
		return repo.QueryRow(ctx, tx, scope, "SELECT coalesce(string_agg(id, ','), '') FROM widgets WHERE {scope:team_id}").Scan(&ids)
	})
	if err != nil {
		t.Fatalf("scoped read-only query: %v", err)
	}
	return ids
}

// A scope marker that bypasses db.Repository is a syntax error, so unscoped execution fails closed.
func TestUnexpandedScopeMarkerIsRejectedByPostgreSQL(t *testing.T) {
	pool := dbtest.Open(t, dbtest.SessionConfig())
	mustExec(t, pool, "CREATE TABLE widgets (id text PRIMARY KEY, team_id text NOT NULL)")
	err := pool.InTx(context.Background(), db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
		rows, err := tx.Query(ctx, "SELECT id FROM widgets WHERE {scope:team_id}")
		if err != nil {
			return err
		}
		rows.Close()
		return rows.Err()
	})
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "42601" || !strings.Contains(pgErr.Message, "{") {
		t.Fatalf("raw marker query = %v, want a syntax error at the marker", err)
	}
}
