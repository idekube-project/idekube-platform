package db_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/idekube-project/idekube-platform/internal/core/db"
	"github.com/idekube-project/idekube-platform/internal/core/db/dbtest"
)

func TestDBIdentitySeedAndGenerationFunction(t *testing.T) {
	pool := dbtest.Open(t, dbtest.SessionConfig())
	err := pool.InTx(context.Background(), db.TxOptions{ReadOnly: true}, func(ctx context.Context, tx db.Tx) error {
		var rows, id, generation, function int64
		var identityUnset, changeUnset, hold bool
		var evidence, volatility string
		if err := tx.QueryRow(ctx, `
			SELECT count(*) OVER (), id, generation,
			       system_identifier IS NULL AND timeline_id IS NULL AND database_oid IS NULL,
			       changed_at IS NULL AND change_reason IS NULL AND heartbeat_at IS NULL AND deletion_not_before IS NULL,
			       hold_deletions, evidence::text, idk_db_generation(),
			       (SELECT provolatile::text FROM pg_proc WHERE proname = 'idk_db_generation')
			  FROM db_identity`).Scan(&rows, &id, &generation, &identityUnset, &changeUnset, &hold, &evidence, &function, &volatility); err != nil {
			return err
		}
		if rows != 1 || id != 1 || generation != 1 || function != 1 {
			t.Errorf("rows %d, id %d, generation %d, idk_db_generation() %d; want one row with id 1 at generation 1", rows, id, generation, function)
		}
		if !identityUnset || !changeUnset || hold || evidence != "[]" {
			t.Errorf("seed row: identity unset %v, change unset %v, hold %v, evidence %s", identityUnset, changeUnset, hold, evidence)
		}
		if volatility != "s" {
			t.Errorf("idk_db_generation volatility %q, want STABLE", volatility)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestDBIdentityConstraints(t *testing.T) {
	pool := dbtest.Open(t, dbtest.SessionConfig())
	rejected := []string{
		"INSERT INTO db_identity (id) VALUES (2)",
		"INSERT INTO db_identity (id) VALUES (1)",
		"UPDATE db_identity SET change_reason = 'ROLLED_BACK'",
		"UPDATE db_identity SET generation = 0",
		"UPDATE db_identity SET hold_deletions = NULL",
	}
	for _, sql := range rejected {
		err := pool.InTx(context.Background(), db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
			_, err := tx.Exec(ctx, sql)
			return err
		})
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code[:2] != "23" {
			t.Errorf("%s: %v, want an integrity constraint violation", sql, err)
		}
	}
	rollback := errors.New("rollback")
	for _, reason := range []string{"IDENTITY_CHANGED", "POSITION_AHEAD", "EPOCH_REGRESSION", "DECLARED"} {
		err := pool.InTx(context.Background(), db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
			if _, err := tx.Exec(ctx, "UPDATE db_identity SET change_reason = $1, changed_at = now()", reason); err != nil {
				return err
			}
			return rollback
		})
		if !errors.Is(err, rollback) {
			t.Errorf("change_reason %s rejected: %v", reason, err)
		}
	}
}

// NFR-OPS-003: re-running every migration on a migrated database succeeds and keeps the seeded state.
func TestMigrationsAreIdempotent(t *testing.T) {
	pool := dbtest.Open(t, dbtest.SessionConfig())
	files, err := filepath.Glob(filepath.Join("migrations", "*.up.sql"))
	if err != nil || len(files) == 0 {
		t.Fatalf("migration files: %v %v", files, err)
	}
	sort.Strings(files)
	for _, file := range files {
		sql, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		mustExec(t, pool, string(sql))
	}
	if got := queryString(t, pool, "SELECT count(*)::text || ' ' || idk_db_generation()::text FROM db_identity"); got != "1 1" {
		t.Fatalf("db_identity after re-running migrations: %s", got)
	}
}
