package backup

import (
	"bytes"
	"cmp"
	"context"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/idekube-project/idekube-platform/backend/core/db"
)

func TestSnapshotRestoresStandaloneSequencesTriggersAndNonPublicSchema(t *testing.T) {
	baseURL := cmp.Or(os.Getenv("IDEKUBE_TEST_DATABASE_URL"), "postgresql://idekube:idekube@127.0.0.1:5432/idekube_test")
	adminPool, err := pgxpool.New(t.Context(), baseURL)
	if err != nil {
		t.Skipf("postgres unavailable: %v", err)
	}
	if err := adminPool.Ping(t.Context()); err != nil {
		adminPool.Close()
		t.Skipf("postgres unavailable: %v", err)
	}

	openSchema := func(schemaName string) *pgxpool.Pool {
		if _, err := adminPool.Exec(t.Context(), "CREATE SCHEMA "+schemaName); err != nil {
			t.Fatalf("create schema %s: %v", schemaName, err)
		}
		t.Cleanup(func() {
			_, _ = adminPool.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+schemaName+" CASCADE")
		})
		u, err := url.Parse(baseURL)
		if err != nil {
			t.Fatal(err)
		}
		q := u.Query()
		q.Set("search_path", schemaName)
		u.RawQuery = q.Encode()
		pool, err := db.Open(t.Context(), u.String())
		if err != nil {
			t.Fatalf("open schema %s: %v", schemaName, err)
		}
		t.Cleanup(pool.Close)
		return pool
	}
	t.Cleanup(adminPool.Close)

	ddl := `
		CREATE TABLE goose_db_version (id serial PRIMARY KEY, version_id bigint NOT NULL, is_applied boolean NOT NULL);
		INSERT INTO goose_db_version (version_id, is_applied) VALUES (1, true);
		CREATE SEQUENCE standalone_seq START 100;
		CREATE TABLE parents (id serial PRIMARY KEY, name text NOT NULL);
		CREATE TABLE children (
			id bigint PRIMARY KEY DEFAULT nextval('standalone_seq'),
			parent_id int NOT NULL REFERENCES parents (id),
			label text NOT NULL
		);
		CREATE TABLE trigger_log (n int NOT NULL);
		CREATE FUNCTION log_child_insert() RETURNS trigger AS $$
		BEGIN
			INSERT INTO trigger_log (n) VALUES (1);
			RETURN NEW;
		END;
		$$ LANGUAGE plpgsql;
		CREATE TRIGGER trg_children_after_insert AFTER INSERT ON children FOR EACH ROW EXECUTE FUNCTION log_child_insert();
	`

	srcSchema := "test_bkp_src_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	dstSchema := "test_bkp_dst_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	src := openSchema(srcSchema)
	dst := openSchema(dstSchema)
	if _, err := src.Exec(t.Context(), ddl); err != nil {
		t.Fatalf("seed src ddl: %v", err)
	}
	if _, err := dst.Exec(t.Context(), ddl); err != nil {
		t.Fatalf("seed dst ddl: %v", err)
	}

	// Insert rows in src; trigger writes 2 entries into trigger_log, standalone_seq advances to 101.
	if _, err := src.Exec(t.Context(), `
		INSERT INTO parents (name) VALUES ('p1');
		INSERT INTO children (parent_id, label) VALUES (1, 'c1'), (1, 'c2');
	`); err != nil {
		t.Fatalf("seed src rows: %v", err)
	}

	var buf bytes.Buffer
	m, err := Take(t.Context(), src, &buf)
	if err != nil {
		t.Fatalf("Take: %v", err)
	}
	if state, ok := m.Sequences["standalone_seq"]; !ok || state.LastValue != 101 || !state.IsCalled {
		t.Fatalf("manifest sequences = %+v, want standalone_seq={101,true}", m.Sequences)
	}

	// Restore into a second non-public schema.
	if _, err := Restore(t.Context(), dst, &buf); err != nil {
		t.Fatalf("Restore: %v", err)
	}

	// User trigger must NOT have fired during COPY (so trigger_log still has 2 rows, not 4!).
	var logCount int
	if err := dst.QueryRow(t.Context(), "SELECT count(*) FROM trigger_log").Scan(&logCount); err != nil {
		t.Fatal(err)
	}
	if logCount != 2 {
		t.Fatalf("trigger_log count = %d, want 2 (user trigger fired during restore!)", logCount)
	}

	// Standalone sequence must resume at 102 and the re-enabled trigger must fire on new inserts.
	var nextID int64
	if err := dst.QueryRow(t.Context(), "INSERT INTO children (parent_id, label) VALUES (1, 'c3') RETURNING id").Scan(&nextID); err != nil {
		t.Fatalf("insert after restore: %v", err)
	}
	if nextID != 102 {
		t.Fatalf("next standalone_seq id = %d, want 102", nextID)
	}
	if err := dst.QueryRow(t.Context(), "SELECT count(*) FROM trigger_log").Scan(&logCount); err != nil {
		t.Fatal(err)
	}
	if logCount != 3 {
		t.Fatalf("trigger_log count after new insert = %d, want 3 (trigger not re-enabled!)", logCount)
	}
}
