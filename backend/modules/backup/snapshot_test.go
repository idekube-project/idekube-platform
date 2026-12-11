package backup

import (
	"bytes"
	"cmp"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/klauspost/compress/zstd"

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

func compressZstd(t *testing.T, raw []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	z, err := zstd.NewWriter(&buf)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := z.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func decompressZstd(t *testing.T, compressed []byte) []byte {
	t.Helper()
	z, err := zstd.NewReader(bytes.NewReader(compressed))
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	raw, err := io.ReadAll(z)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestRestoreRejectsCorruptIncompleteAndOversizedArchivesAndRotatesFence(t *testing.T) {
	baseURL := cmp.Or(os.Getenv("IDEKUBE_TEST_DATABASE_URL"), "postgresql://idekube:idekube@127.0.0.1:5432/idekube_test")
	adminPool, err := pgxpool.New(t.Context(), baseURL)
	if err != nil {
		t.Skipf("postgres unavailable: %v", err)
	}
	if err := adminPool.Ping(t.Context()); err != nil {
		adminPool.Close()
		t.Skipf("postgres unavailable: %v", err)
	}
	t.Cleanup(adminPool.Close)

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

	ddl := `
		CREATE TABLE goose_db_version (id serial PRIMARY KEY, version_id bigint NOT NULL, is_applied boolean NOT NULL);
		INSERT INTO goose_db_version (version_id, is_applied) VALUES (1, true);
		CREATE TABLE items (id serial PRIMARY KEY, name text NOT NULL);
		CREATE TABLE worker_state (
			one boolean PRIMARY KEY DEFAULT true CHECK (one),
			installation_id uuid NOT NULL DEFAULT gen_random_uuid(),
			epoch bigint NOT NULL DEFAULT 1,
			max_agent_epoch bigint NOT NULL DEFAULT 0,
			restore_id uuid NOT NULL DEFAULT gen_random_uuid()
		);
		INSERT INTO worker_state DEFAULT VALUES;
		CREATE TABLE workers (
			id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
			name varchar(64) NOT NULL UNIQUE,
			state varchar(16) NOT NULL DEFAULT 'active',
			maintenance_reason text NOT NULL DEFAULT '',
			drain_status jsonb NOT NULL DEFAULT '{}',
			resumed_restore_id uuid
		);
	`
	pool := openSchema("test_bkp_hard_" + strings.ReplaceAll(uuid.NewString(), "-", ""))
	if _, err := pool.Exec(t.Context(), ddl); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO items (name) VALUES ('original');
		INSERT INTO workers (name, state) VALUES ('local', 'active');
	`); err != nil {
		t.Fatal(err)
	}
	var initialFence uuid.UUID
	if err := pool.QueryRow(t.Context(), "SELECT restore_id FROM worker_state").Scan(&initialFence); err != nil {
		t.Fatal(err)
	}

	var validBuf bytes.Buffer
	m, err := Take(t.Context(), pool, &validBuf)
	if err != nil {
		t.Fatalf("Take: %v", err)
	}
	validZst := validBuf.Bytes()
	validPlain := decompressZstd(t, validZst)

	assertUnchanged := func(t *testing.T) {
		t.Helper()
		var name string
		if err := pool.QueryRow(t.Context(), "SELECT name FROM items").Scan(&name); err != nil || name != "original" {
			t.Fatalf("database modified by rejected restore: name=%q err=%v", name, err)
		}
		var fence uuid.UUID
		if err := pool.QueryRow(t.Context(), "SELECT restore_id FROM worker_state").Scan(&fence); err != nil || fence != initialFence {
			t.Fatalf("restore_id modified by rejected restore: got=%s want=%s", fence, initialFence)
		}
	}

	// 1. Oversized manifest line (> maxManifestBytes, no newline) is rejected immediately without OOM.
	oversized := compressZstd(t, bytes.Repeat([]byte("A"), maxManifestBytes+1024))
	if _, err := Restore(t.Context(), pool, bytes.NewReader(oversized)); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("oversized manifest err = %v, want line exceeds error", err)
	}
	assertUnchanged(t)

	// 2. Manifest missing a table must be rejected BEFORE TRUNCATE.
	nl := bytes.IndexByte(validPlain, '\n')
	missingM := m
	missingM.Tables = m.Tables[:len(m.Tables)-1]
	missingHead, _ := json.Marshal(missingM)
	missingArchive := compressZstd(t, append(append(missingHead, '\n'), validPlain[nl+1:]...))
	if _, err := Restore(t.Context(), pool, bytes.NewReader(missingArchive)); err == nil {
		t.Fatal("expected error for manifest missing table")
	}
	assertUnchanged(t)

	// 3. Manifest with duplicate table names must be rejected BEFORE TRUNCATE.
	dupM := m
	dupM.Tables = append([]string(nil), m.Tables...)
	dupM.Tables[len(dupM.Tables)-1] = dupM.Tables[0]
	dupHead, _ := json.Marshal(dupM)
	dupArchive := compressZstd(t, append(append(dupHead, '\n'), validPlain[nl+1:]...))
	if _, err := Restore(t.Context(), pool, bytes.NewReader(dupArchive)); err == nil || !strings.Contains(err.Error(), "more than once") {
		t.Fatalf("duplicate table manifest err = %v, want duplicate error", err)
	}
	assertUnchanged(t)

	// 4. Table section header mismatch must be rejected and rolled back.
	swappedM := m
	swappedM.Tables = append([]string(nil), m.Tables...)
	swappedM.Tables[0], swappedM.Tables[1] = swappedM.Tables[1], swappedM.Tables[0]
	swappedHead, _ := json.Marshal(swappedM)
	swappedArchive := compressZstd(t, append(append(swappedHead, '\n'), validPlain[nl+1:]...))
	if _, err := Restore(t.Context(), pool, bytes.NewReader(swappedArchive)); err == nil || !strings.Contains(err.Error(), "mismatch") {
		t.Fatalf("section mismatch err = %v, want mismatch error", err)
	}
	assertUnchanged(t)

	// 5. Trailing garbage after all table sections must be rejected and rolled back.
	trailingArchive := compressZstd(t, append(append([]byte(nil), validPlain...), []byte("junk")...))
	if _, err := Restore(t.Context(), pool, bytes.NewReader(trailingArchive)); err == nil || !strings.Contains(err.Error(), "trailing") {
		t.Fatalf("trailing data err = %v, want trailing data error", err)
	}
	assertUnchanged(t)

	// 6. Truncated zstd stream (missing frame trailer/checksum) must be rejected and rolled back.
	truncatedZst := validZst[:len(validZst)-4]
	if _, err := Restore(t.Context(), pool, bytes.NewReader(truncatedZst)); err == nil {
		t.Fatal("expected error for truncated zstd stream")
	}
	assertUnchanged(t)

	// 7. Incomplete table section without terminating zero frame is rejected.
	var noTerm bytes.Buffer
	headBytes, _ := json.Marshal(Manifest{Format: Format, Taken: time.Now().UTC(), Versions: m.Versions, Tables: m.Tables})
	noTerm.Write(headBytes)
	noTerm.WriteByte('\n')
	noTerm.WriteString(m.Tables[0] + "\n")
	_ = binary.Write(&noTerm, binary.BigEndian, uint32(10))
	noTerm.WriteString("short")
	if _, err := Restore(t.Context(), pool, bytes.NewReader(compressZstd(t, noTerm.Bytes()))); err == nil {
		t.Fatal("expected error for truncated frame stream")
	}
	assertUnchanged(t)

	// 8. Valid restore succeeds, rotates worker_state.restore_id, and puts workers into maintenance.
	if _, err := Restore(t.Context(), pool, bytes.NewReader(validZst)); err != nil {
		t.Fatalf("first valid Restore: %v", err)
	}
	var fence1 uuid.UUID
	if err := pool.QueryRow(t.Context(), "SELECT restore_id FROM worker_state").Scan(&fence1); err != nil {
		t.Fatal(err)
	}
	if fence1 == initialFence {
		t.Fatalf("restore_id did not rotate on restore: still %s", fence1)
	}
	var state, reason string
	if err := pool.QueryRow(t.Context(), "SELECT state, maintenance_reason FROM workers WHERE name = 'local'").Scan(&state, &reason); err != nil {
		t.Fatal(err)
	}
	if state != "maintenance" || reason == "" {
		t.Fatalf("worker after restore = (%q, %q), want (maintenance, non-empty reason)", state, reason)
	}

	// 9. Restoring the EXACT SAME backup a second time produces a third distinct restore_id.
	if _, err := Restore(t.Context(), pool, bytes.NewReader(validZst)); err != nil {
		t.Fatalf("second valid Restore: %v", err)
	}
	var fence2 uuid.UUID
	if err := pool.QueryRow(t.Context(), "SELECT restore_id FROM worker_state").Scan(&fence2); err != nil {
		t.Fatal(err)
	}
	if fence2 == initialFence || fence2 == fence1 {
		t.Fatalf("second restore reused restore_id: got %s (initial=%s, first=%s)", fence2, initialFence, fence1)
	}
}
