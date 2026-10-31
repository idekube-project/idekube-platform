package db_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/idekube-project/idekube-platform/internal/core/db"
	"github.com/idekube-project/idekube-platform/internal/core/db/dbtest"
)

func newIdempotencyStore(t *testing.T) db.IdempotencyStore {
	t.Helper()
	store, err := db.NewIdempotencyStore(db.IdempotencyConfig{TTL: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	return store
}

type beginResult struct {
	rec      db.IdempotencyRecord
	existing bool
	err      error
}

func begin(runner db.TxRunner, store db.IdempotencyStore, key, principal, method string, hash []byte, response []byte) beginResult {
	var r beginResult
	err := runner.InTx(context.Background(), db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
		r.rec, r.existing, r.err = store.Begin(ctx, tx, key, principal, method, hash)
		if r.err != nil || r.existing || response == nil {
			return r.err
		}
		return store.Complete(ctx, tx, key, principal, response)
	})
	if r.err == nil {
		r.err = err
	}
	return r
}

// INV-IAM-004 / AC-ADM-003: a key replays its principal's request and rejects that principal's other requests; keys
// are scoped to the principal, so another principal sending the same key gets its own record.
func TestIdempotencyBeginReplaysAndRejectsReuse(t *testing.T) {
	pool := dbtest.Open(t, dbtest.SessionConfig())
	store := newIdempotencyStore(t)
	hash := []byte("request-1")

	first := begin(pool, store, "k1", "u1", "/idekube.workspace.v1.WorkspaceService/StopWorkspace", hash, []byte("response-1"))
	if first.err != nil || first.existing || first.rec.Completed || first.rec.Key != "k1" || !first.rec.ExpiresAt.After(time.Now()) {
		t.Fatalf("first Begin = %+v", first)
	}
	replay := begin(pool, store, "k1", "u1", "/idekube.workspace.v1.WorkspaceService/StopWorkspace", hash, nil)
	if replay.err != nil || !replay.existing || !replay.rec.Completed || !bytes.Equal(replay.rec.Response, []byte("response-1")) {
		t.Fatalf("replayed Begin = %+v", replay)
	}
	for name, other := range map[string]struct {
		method string
		hash   []byte
	}{
		"other request hash": {"/idekube.workspace.v1.WorkspaceService/StopWorkspace", []byte("request-2")},
		"other method":       {"/idekube.workspace.v1.WorkspaceService/StartWorkspace", hash},
	} {
		r := begin(pool, store, "k1", "u1", other.method, other.hash, nil)
		if !errors.Is(r.err, db.ErrConflict) || r.rec.Response != nil {
			t.Errorf("%s: Begin = %+v, want ErrConflict without the stored response", name, r)
		}
	}
	const otherMethod = "/idekube.workspace.v1.WorkspaceService/StartWorkspace"
	other := begin(pool, store, "k1", "u2", otherMethod, []byte("request-2"), []byte("response-2"))
	if other.err != nil || other.existing || other.rec.Response != nil {
		t.Fatalf("another principal's Begin of k1 = %+v, want a record of its own", other)
	}
	if r := begin(pool, store, "k1", "u2", otherMethod, []byte("request-2"), nil); r.err != nil || !r.existing || string(r.rec.Response) != "response-2" {
		t.Errorf("replay of u2's k1 = %+v, want its own response", r)
	}
	if r := begin(pool, store, "k1", "u1", "/idekube.workspace.v1.WorkspaceService/StopWorkspace", hash, nil); r.err != nil || string(r.rec.Response) != "response-1" {
		t.Errorf("replay of u1's k1 after u2 used it = %+v, want u1's response", r)
	}

	rollback := errors.New("rollback")
	err := pool.InTx(context.Background(), db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
		if _, _, err := store.Begin(ctx, tx, "k2", "u1", "m", hash); err != nil {
			return err
		}
		return rollback
	})
	if !errors.Is(err, rollback) {
		t.Fatal(err)
	}
	if r := begin(pool, store, "k2", "u2", "m", []byte("other"), nil); r.err != nil || r.existing {
		t.Fatalf("Begin after a rolled-back Begin = %+v, want a new record", r)
	}
}

func TestIdempotencyCompleteRequiresAnOpenRecord(t *testing.T) {
	pool := dbtest.Open(t, dbtest.SessionConfig())
	store := newIdempotencyStore(t)
	complete := func(key, principal string) error {
		return pool.InTx(context.Background(), db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
			return store.Complete(ctx, tx, key, principal, nil)
		})
	}
	if err := complete("missing", "u"); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("Complete of an unknown key = %v, want ErrNotFound", err)
	}
	if r := begin(pool, store, "k", "u", "m", []byte("h"), nil); r.err != nil {
		t.Fatal(r.err)
	}
	if err := complete("k", "other"); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("Complete of another principal's key = %v, want ErrNotFound", err)
	}
	if err := complete("k", "u"); err != nil {
		t.Fatalf("Complete with an empty response: %v", err)
	}
	if err := complete("k", "u"); !errors.Is(err, db.ErrConflict) {
		t.Fatalf("second Complete = %v, want ErrConflict", err)
	}
	for _, bad := range [][]string{{"", "u", "m"}, {"k", "", "m"}, {"k", "u", ""}} {
		if r := begin(pool, store, bad[0], bad[1], bad[2], []byte("h"), nil); r.err == nil {
			t.Errorf("Begin accepted %q", bad)
		}
	}
	if r := begin(pool, store, "k3", "u", "m", nil, nil); r.err == nil {
		t.Error("Begin accepted an empty request hash")
	}
	if _, err := db.NewIdempotencyStore(db.IdempotencyConfig{}); err == nil {
		t.Error("NewIdempotencyStore accepted a zero TTL")
	}
}

func TestIdempotencyExpiryAndPurge(t *testing.T) {
	pool := dbtest.Open(t, dbtest.SessionConfig())
	store := newIdempotencyStore(t)
	for _, key := range []string{"old1", "old2", "old3", "live"} {
		if r := begin(pool, store, key, "u", "m", []byte("h"), []byte(key)); r.err != nil {
			t.Fatal(r.err)
		}
	}
	for _, principal := range []string{"u2", "u3"} {
		if r := begin(pool, store, "old1", principal, "m", []byte("h"), []byte(principal)); r.err != nil {
			t.Fatal(r.err)
		}
	}
	mustExec(t, pool, "UPDATE idempotency_keys SET expires_at = now() - interval '1 second' WHERE key LIKE 'old%' AND principal_id IN ('u', 'u3')")

	if r := begin(pool, store, "old3", "u", "m2", []byte("h2"), nil); r.err != nil || r.existing || r.rec.Completed {
		t.Fatalf("Begin of an expired key = %+v, want a fresh record", r)
	}
	purge := func() int64 {
		var n int64
		err := pool.InTx(context.Background(), db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
			var err error
			n, err = db.PurgeExpiredIdempotencyKeys(ctx, tx, 1)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	if a, b, c, d := purge(), purge(), purge(), purge(); a != 1 || b != 1 || c != 1 || d != 0 {
		t.Fatalf("purges deleted %d, %d, %d, %d rows; want 1, 1, 1, 0", a, b, c, d)
	}
	if got := queryString(t, pool, "SELECT string_agg(principal_id || ':' || key, ',' ORDER BY principal_id, key) FROM idempotency_keys"); got != "u:live,u:old3,u2:old1" {
		t.Fatalf("records left: %s; the purge must delete only expired records, not another principal's record of the same key", got)
	}
}

// A purge that waits on a record a concurrent Begin is renewing rechecks the record and keeps it.
func TestIdempotencyPurgeKeepsARecordRenewedMeanwhile(t *testing.T) {
	dsn := dbtest.NewDatabase(t)
	pool, _ := openPool(t, dsn, dbtest.SessionConfig())
	store := newIdempotencyStore(t)
	ctx := context.Background()
	if r := begin(pool, store, "k", "u", "m", []byte("h"), []byte("old")); r.err != nil {
		t.Fatal(r.err)
	}
	mustExec(t, pool, "UPDATE idempotency_keys SET expires_at = now() - interval '1 second'")
	renewing := beginRaw(t, dsn)
	if _, existing, err := store.Begin(ctx, renewing, "k", "u", "m2", []byte("h2")); err != nil || existing {
		t.Fatalf("Begin of the expired key = %v, %v; want a renewed record", existing, err)
	}
	purged := make(chan error, 1)
	go func() {
		purged <- pool.InTx(ctx, db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
			n, err := db.PurgeExpiredIdempotencyKeys(ctx, tx, 10)
			if err == nil && n != 0 {
				err = fmt.Errorf("purged %d records, want 0", n)
			}
			return err
		})
	}()
	waitForLockWait(t, pool)
	renewing.commit()
	if err := <-purged; err != nil {
		t.Fatal(err)
	}
	if got := queryString(t, pool, "SELECT method FROM idempotency_keys WHERE principal_id = 'u' AND key = 'k'"); got != "m2" {
		t.Fatalf("record left = %s, want the renewed record", got)
	}
}

// Two requests with one key serialize on the key: the second waits for the first to commit, then replays its response.
func TestIdempotencyConcurrentBeginSerializes(t *testing.T) {
	dsn := dbtest.NewDatabase(t)
	pool, _ := openPool(t, dsn, dbtest.SessionConfig())
	store := newIdempotencyStore(t)
	ctx := context.Background()
	first := beginRaw(t, dsn)
	if _, existing, err := store.Begin(ctx, first, "k", "u", "m", []byte("h")); err != nil || existing {
		t.Fatalf("first Begin = %v, %v", existing, err)
	}
	done := make(chan beginResult, 1)
	go func() { done <- begin(pool, store, "k", "u", "m", []byte("h"), nil) }()
	waitForLockWait(t, pool)
	if err := store.Complete(ctx, first, "k", "u", []byte("done")); err != nil {
		t.Fatal(err)
	}
	first.commit()
	r := <-done
	if r.err != nil || !r.existing || !r.rec.Completed || string(r.rec.Response) != "done" {
		t.Fatalf("second Begin = %+v", r)
	}
}
