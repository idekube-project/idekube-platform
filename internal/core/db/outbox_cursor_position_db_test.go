package db_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/idekube-project/idekube-platform/internal/core/db"
	"github.com/idekube-project/idekube-platform/internal/core/db/dbtest"
)

// AC-ADM-008 (outbox unregister): CursorPosition reads exactly where a durable cursor stands and holds its row, so the
// position an operator records before unregistering cannot move until that transaction ends.
func TestCursorPositionReadsAndLocksTheCursor(t *testing.T) {
	dsn := dbtest.NewDatabase(t)
	pool, registry := openPool(t, dsn, dbtest.SessionConfig())
	store := newCursorStore(t, pool, &fakeReporter{}, registry)
	ids := newULIDs(t)
	ctx := context.Background()

	registered := currentPosition(t, pool, store)
	if err := store.Register(ctx, "audit.sink.old"); err != nil {
		t.Fatal(err)
	}
	if got := cursorPosition(t, pool, store, "audit.sink.old"); got != registered {
		t.Fatalf("position after Register = %+v, want the watermark position %+v", got, registered)
	}
	appendCommitted(t, pool, ids, db.OutboxAudit, "audit.event.recorded", 2)
	// The commit watermark is instance-wide: open transactions of other tests on the server can hide the rows a while.
	last := registered
	deadline := time.Now().Add(waitTimeout)
	for last == registered && time.Now().Before(deadline) {
		_, last = next(t, pool, store, "audit.sink.old", db.OutboxFilter{}, 10)
	}
	if got := cursorPosition(t, pool, store, "audit.sink.old"); got != last || got == registered {
		t.Fatalf("position after Advance = %+v, want %+v past %+v", got, last, registered)
	}

	held := beginRaw(t, dsn)
	if _, err := store.CursorPosition(ctx, held, "audit.sink.old"); err != nil {
		t.Fatal(err)
	}
	type result struct {
		last db.OutboxPosition
		err  error
	}
	advanced := make(chan result, 1)
	go func() {
		var r result
		r.err = pool.InTx(ctx, db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
			var err error
			if _, r.last, err = store.Next(ctx, tx, "audit.sink.old", db.OutboxFilter{}, 10); err != nil {
				return err
			}
			return store.Advance(ctx, tx, "audit.sink.old", r.last)
		})
		advanced <- r
	}()
	waitForLockWait(t, pool)
	select {
	case <-advanced:
		t.Fatal("the cursor advanced while CursorPosition held its row")
	default:
	}
	held.commit()
	moved := <-advanced
	if moved.err != nil {
		t.Fatal(moved.err)
	}
	if got := cursorPosition(t, pool, store, "audit.sink.old"); got != moved.last {
		t.Fatalf("position after the lock was released = %+v, want %+v", got, moved.last)
	}

	err := pool.InTx(ctx, db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
		_, err := store.CursorPosition(ctx, tx, "audit.sink.missing")
		return err
	})
	if !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("CursorPosition of an unregistered consumer = %v, want ErrNotFound", err)
	}
}

func cursorPosition(t *testing.T, runner db.TxRunner, store *db.OutboxCursorStore, consumer string) db.OutboxPosition {
	t.Helper()
	var pos db.OutboxPosition
	err := runner.InTx(context.Background(), db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
		var err error
		pos, err = store.CursorPosition(ctx, tx, consumer)
		return err
	})
	if err != nil {
		t.Fatalf("CursorPosition(%s): %v", consumer, err)
	}
	return pos
}
