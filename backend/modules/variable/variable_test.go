package variable

import (
	"cmp"
	"context"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/security"
	"github.com/idekube-project/idekube-platform/backend/modules/variable/store"
)

func setupVariableDB(t *testing.T) *pgxpool.Pool {
	t.Helper()
	baseURL := cmp.Or(os.Getenv("IDEKUBE_TEST_DATABASE_URL"), "postgresql://idekube:idekube@127.0.0.1:5432/idekube_test")
	admin, err := pgxpool.New(t.Context(), baseURL)
	if err != nil {
		t.Skipf("postgres unavailable: %v", err)
	}
	if err := admin.Ping(t.Context()); err != nil {
		admin.Close()
		t.Skipf("postgres unavailable: %v", err)
	}
	schema := "test_var_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if _, err := admin.Exec(t.Context(), "CREATE SCHEMA "+schema); err != nil {
		admin.Close()
		t.Fatalf("create schema: %v", err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+schema+" CASCADE")
		admin.Close()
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
		CREATE TABLE variables (
			id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
			user_id uuid,
			workspace_id varchar(16),
			name varchar(128) NOT NULL,
			value bytea NOT NULL,
			updated_at timestamptz DEFAULT now() NOT NULL
		)`); err != nil {
		t.Fatal(err)
	}
	return pool
}

func TestVariableResealCASPreservesConcurrentUpdatesAndDeletes(t *testing.T) {
	pool := setupVariableDB(t)
	oldSigner := security.NewSigner("old-secret-key-0123456789abcdef0123456789")
	newSigner := security.NewSigner("new-secret-key-0123456789abcdef0123456789", "old-secret-key-0123456789abcdef0123456789")

	v := &Variables{d: &module.Deps{Pool: pool, Signer: newSigner}}

	// Seed two stale variables (sealed with oldSigner).
	uid := uuid.New()
	var id1, id2 uuid.UUID
	if err := pool.QueryRow(t.Context(),
		`INSERT INTO variables (user_id, name, value) VALUES ($1, 'TOKEN_A', $2) RETURNING id`,
		uid, oldSigner.Seal([]byte("val-a-old"))).Scan(&id1); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(t.Context(),
		`INSERT INTO variables (user_id, name, value) VALUES ($1, 'TOKEN_B', $2) RETURNING id`,
		uid, oldSigner.Seal([]byte("val-b-old"))).Scan(&id2); err != nil {
		t.Fatal(err)
	}

	// Normal reseal re-encrypts both rows under the new key.
	var count int
	if err := db.In(t.Context(), pool, func(tx *db.Tx) error {
		var err error
		count, err = v.reseal(t.Context(), tx)
		return err
	}); err != nil {
		t.Fatalf("reseal: %v", err)
	}
	if count != 2 {
		t.Fatalf("reseal count = %d, want 2", count)
	}

	// Verify both open with only the new key (dropping old key).
	onlyNew := security.NewSigner("new-secret-key-0123456789abcdef0123456789")
	for id, want := range map[uuid.UUID]string{id1: "val-a-old", id2: "val-b-old"} {
		var raw []byte
		if err := pool.QueryRow(t.Context(), `SELECT value FROM variables WHERE id = $1`, id).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		plain, err := onlyNew.Open(raw)
		if err != nil || string(plain) != want {
			t.Fatalf("variable %s = (%q, %v), want %q", id, plain, err, want)
		}
	}

	// Direct CAS race test: simulate a row rotated to a fresh value between read and UpdateVariableValueCAS.
	staleCipher := oldSigner.Seal([]byte("stale-secret"))
	var id3 uuid.UUID
	if err := pool.QueryRow(t.Context(),
		`INSERT INTO variables (user_id, name, value) VALUES ($1, 'TOKEN_C', $2) RETURNING id`,
		uid, staleCipher).Scan(&id3); err != nil {
		t.Fatal(err)
	}
	// Concurrent writer updates TOKEN_C to a brand-new value sealed under newSigner.
	freshCipher := newSigner.Seal([]byte("fresh-rotated-secret"))
	if _, err := pool.Exec(t.Context(), `UPDATE variables SET value = $1 WHERE id = $2`, freshCipher, id3); err != nil {
		t.Fatal(err)
	}
	// Attempting CAS with the stale old ciphertext must affect 0 rows and preserve freshCipher.
	n, err := store.New(pool).UpdateVariableValueCAS(t.Context(), store.UpdateVariableValueCASParams{
		ID: id3, Value: newSigner.Seal([]byte("stale-secret")), OldValue: staleCipher,
	})
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("CAS updated %d rows on stale old_value, want 0", n)
	}
	var gotCipher []byte
	if err := pool.QueryRow(t.Context(), `SELECT value FROM variables WHERE id = $1`, id3).Scan(&gotCipher); err != nil {
		t.Fatal(err)
	}
	plain, err := onlyNew.Open(gotCipher)
	if err != nil || string(plain) != "fresh-rotated-secret" {
		t.Fatalf("concurrent write clobbered: got (%q, %v), want fresh-rotated-secret", plain, err)
	}

	// Running reseal after a concurrent update from an old replica (new plaintext still stale)
	// must reload and reseal the new plaintext cleanly.
	oldReplicaUpdated := oldSigner.Seal([]byte("updated-by-old-replica"))
	if _, err := pool.Exec(t.Context(), `UPDATE variables SET value = $1 WHERE id = $2`, oldReplicaUpdated, id3); err != nil {
		t.Fatal(err)
	}
	if err := db.In(t.Context(), pool, func(tx *db.Tx) error {
		var err error
		count, err = v.reseal(t.Context(), tx)
		return err
	}); err != nil {
		t.Fatalf("second reseal: %v", err)
	}
	if count != 1 {
		t.Fatalf("second reseal count = %d, want 1", count)
	}
	if err := pool.QueryRow(t.Context(), `SELECT value FROM variables WHERE id = $1`, id3).Scan(&gotCipher); err != nil {
		t.Fatal(err)
	}
	plain, err = onlyNew.Open(gotCipher)
	if err != nil || string(plain) != "updated-by-old-replica" {
		t.Fatalf("resealed old-replica write = (%q, %v), want updated-by-old-replica", plain, err)
	}
}
