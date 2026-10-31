package db_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/idekube-project/idekube-platform/internal/core/db"
	"github.com/idekube-project/idekube-platform/internal/core/db/dbtest"
)

// The caller may go away while the server commits, as a client that disconnects from a write RPC does: the commit is
// not canceled with the caller's context.
func TestCommitIsNotCanceledWithTheCaller(t *testing.T) {
	pool := dbtest.Open(t, dbtest.SessionConfig())
	mustExec(t, pool, "CREATE TABLE items (id int PRIMARY KEY)")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	err := pool.InTx(ctx, db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
		if _, err := tx.Exec(ctx, "INSERT INTO items VALUES (1)"); err != nil {
			return err
		}
		cancel()
		return nil
	})
	if err != nil {
		t.Fatalf("InTx after the caller went away: %v", err)
	}
	if got := queryString(t, pool, "SELECT count(*)::text FROM items"); got != "1" {
		t.Errorf("committed rows = %s, want 1", got)
	}
}

// A COMMIT that the server rejected certainly did not commit; one whose connection failed before the server answered
// is reported as ErrCommitOutcomeUnknown, so callers do not treat a write that may have committed as failed.
func TestCommitOutcome(t *testing.T) {
	pool := dbtest.Open(t, dbtest.SessionConfig())
	mustExec(t, pool, `
		CREATE TABLE uniq (id int, CONSTRAINT uniq_id UNIQUE (id) DEFERRABLE INITIALLY DEFERRED);
		CREATE TABLE slow (id int);
		CREATE FUNCTION slow_commit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN PERFORM pg_sleep(30); RETURN NULL; END $$;
		CREATE CONSTRAINT TRIGGER slow_commit AFTER INSERT ON slow DEFERRABLE INITIALLY DEFERRED
			FOR EACH ROW EXECUTE FUNCTION slow_commit()`)

	t.Run("rejected by the server", func(t *testing.T) {
		err := pool.InTx(context.Background(), db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
			_, err := tx.Exec(ctx, "INSERT INTO uniq VALUES (1), (1)")
			return err
		})
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "23505" || errors.Is(err, db.ErrCommitOutcomeUnknown) {
			t.Fatalf("InTx = %v, want the deferred unique violation as a known failure", err)
		}
	})

	t.Run("connection lost during the commit", func(t *testing.T) {
		terminated := make(chan error, 1)
		err := pool.InTx(context.Background(), db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
			var pid int
			if err := tx.QueryRow(ctx, "SELECT pg_backend_pid()").Scan(&pid); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "INSERT INTO slow VALUES (1)"); err != nil {
				return err
			}
			go func() { terminated <- terminateDuringCommit(pool, pid) }()
			return nil
		})
		if termErr := <-terminated; termErr != nil {
			t.Fatal(termErr)
		}
		if !errors.Is(err, db.ErrCommitOutcomeUnknown) {
			t.Fatalf("InTx = %v, want ErrCommitOutcomeUnknown", err)
		}
	})
}

// terminateDuringCommit terminates backend pid once it is running its COMMIT.
func terminateDuringCommit(pool *db.DB, pid int) error {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	for {
		var terminated bool
		err := pool.InTx(ctx, db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
			return tx.QueryRow(ctx, `
				SELECT coalesce(bool_or(pg_terminate_backend(pid)), false) FROM pg_stat_activity
				 WHERE pid = $1 AND state = 'active' AND query ILIKE 'commit%'`, pid).Scan(&terminated)
		})
		switch {
		case err != nil:
			return fmt.Errorf("terminate backend %d: %w", pid, err)
		case terminated:
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("backend %d never ran its commit: %w", pid, ctx.Err())
		case <-time.After(10 * time.Millisecond):
		}
	}
}
