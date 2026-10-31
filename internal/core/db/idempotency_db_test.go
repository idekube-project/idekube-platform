package db_test

import (
	"bytes"
	"context"
	"errors"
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
		return store.Complete(ctx, tx, key, response)
	})
	if r.err == nil {
		r.err = err
	}
	return r
}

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
		principal, method string
		hash              []byte
	}{
		"other request hash": {"u1", "/idekube.workspace.v1.WorkspaceService/StopWorkspace", []byte("request-2")},
		"other principal":    {"u2", "/idekube.workspace.v1.WorkspaceService/StopWorkspace", hash},
		"other method":       {"u1", "/idekube.workspace.v1.WorkspaceService/StartWorkspace", hash},
	} {
		r := begin(pool, store, "k1", other.principal, other.method, other.hash, nil)
		if !errors.Is(r.err, db.ErrConflict) || r.rec.Response != nil {
			t.Errorf("%s: Begin = %+v, want ErrConflict without the stored response", name, r)
		}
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
	complete := func(key string) error {
		return pool.InTx(context.Background(), db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
			return store.Complete(ctx, tx, key, nil)
		})
	}
	if err := complete("missing"); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("Complete of an unknown key = %v, want ErrNotFound", err)
	}
	if r := begin(pool, store, "k", "u", "m", []byte("h"), nil); r.err != nil {
		t.Fatal(r.err)
	}
	if err := complete("k"); err != nil {
		t.Fatalf("Complete with an empty response: %v", err)
	}
	if err := complete("k"); !errors.Is(err, db.ErrConflict) {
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
	mustExec(t, pool, "UPDATE idempotency_keys SET expires_at = now() - interval '1 second' WHERE key LIKE 'old%'")

	if r := begin(pool, store, "old3", "u2", "m2", []byte("h2"), nil); r.err != nil || r.existing || r.rec.Completed {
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
	if a, b, c := purge(), purge(), purge(); a != 1 || b != 1 || c != 0 {
		t.Fatalf("purges deleted %d, %d, %d rows; want 1, 1, 0", a, b, c)
	}
	if got := queryString(t, pool, "SELECT string_agg(key, ',' ORDER BY key) FROM idempotency_keys"); got != "live,old3" {
		t.Fatalf("records left: %s", got)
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
	if err := store.Complete(ctx, first, "k", []byte("done")); err != nil {
		t.Fatal(err)
	}
	first.commit()
	r := <-done
	if r.err != nil || !r.existing || !r.rec.Completed || string(r.rec.Response) != "done" {
		t.Fatalf("second Begin = %+v", r)
	}
}
