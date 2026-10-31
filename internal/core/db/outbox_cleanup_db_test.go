package db_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/idekube-project/idekube-platform/internal/core/db"
	"github.com/idekube-project/idekube-platform/internal/core/db/dbtest"
)

func newCleaner(t *testing.T, runner db.TxRunner, config db.OutboxCleanupConfig, registerer prometheus.Registerer) *db.OutboxCleaner {
	t.Helper()
	cleaner, err := db.NewOutboxCleaner(runner, config, registerer)
	if err != nil {
		t.Fatal(err)
	}
	return cleaner
}

func remainingIDs(t *testing.T, runner db.TxRunner) []string {
	t.Helper()
	var ids []string
	err := runner.InTx(context.Background(), db.TxOptions{ReadOnly: true}, func(ctx context.Context, tx db.Tx) error {
		rows, err := tx.Query(ctx, "SELECT id FROM outbox ORDER BY generation, txid, id")
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				return err
			}
			ids = append(ids, id)
		}
		return rows.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
	return ids
}

// AC-OBS-011 (4): without any durable cursor cleanup deletes nothing and raises no_durable_consumer.
func TestCleanupWithoutDurableCursorsDeletesNothing(t *testing.T) {
	pool, registry := dbtest.OpenWithRegistry(t, dbtest.SessionConfig())
	mustExec(t, pool, "DELETE FROM outbox_cursors WHERE consumer = 'audit.dispatcher'") // seeded by a migration
	cleaner := newCleaner(t, pool, db.OutboxCleanupConfig{BatchSize: 10, RetentionFloor: 0}, registry)
	all := appendCommitted(t, pool, newULIDs(t), db.OutboxAudit, "audit.event.recorded", 3)
	result, err := cleaner.Cleanup(context.Background())
	if err != nil || !result.NoDurableConsumer || result.Deleted != 0 {
		t.Fatalf("Cleanup = %+v, %v", result, err)
	}
	if got := remainingIDs(t, pool); !reflect.DeepEqual(got, all) {
		t.Fatalf("rows left %v, want %v", got, all)
	}
	if got := metricValue(t, registry, "idekube_db_outbox_no_durable_consumer", nil); got != 1 {
		t.Fatalf("no_durable_consumer = %v, want 1", got)
	}
}

// AC-OBS-011 (3)(4): cleanup deletes only rows at or below the slowest durable cursor that are older than the retention
// floor, at most BatchSize rows per transaction.
func TestCleanupDeletesPassedRowsOlderThanTheFloorInBatches(t *testing.T) {
	pool, registry := dbtest.OpenWithRegistry(t, dbtest.SessionConfig())
	store := newCursorStore(t, pool, &fakeReporter{}, registry)
	const batchSize = 2
	cleaner := newCleaner(t, pool, db.OutboxCleanupConfig{BatchSize: batchSize, RetentionFloor: time.Hour}, registry)
	ids := newULIDs(t)
	ctx := context.Background()
	for _, c := range []string{"audit.dispatcher", "audit.sink.siem"} {
		if err := store.Register(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	all := appendCommitted(t, pool, ids, db.OutboxAudit, "audit.event.recorded", 8)
	dbtest.WaitOutboxVisible(t, pool)
	mustExec(t, pool, "UPDATE outbox SET created_at = now() - interval '2 hours' WHERE id <> ALL($1)", all[5:6])
	next(t, pool, store, "audit.dispatcher", db.OutboxFilter{}, 8)
	next(t, pool, store, "audit.sink.siem", db.OutboxFilter{}, 7)

	result, err := cleaner.Cleanup(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := append(append([]string(nil), all[5]), all[7])
	if got := remainingIDs(t, pool); !reflect.DeepEqual(got, want) {
		t.Fatalf("rows left %v, want %v (row 5 is newer than the floor, row 7 is past the slowest cursor)", got, want)
	}
	if result.Deleted != 6 || result.Batches != 3 || result.NoDurableConsumer {
		t.Fatalf("Cleanup = %+v, want 6 rows in 3 batches of at most %d", result, batchSize)
	}
	if got := metricValue(t, registry, "idekube_db_outbox_cleanup_deleted_total", nil); got != 6 {
		t.Fatalf("cleanup_deleted_total = %v, want 6", got)
	}
	if got := metricValue(t, registry, "idekube_db_outbox_no_durable_consumer", nil); got != 0 {
		t.Fatalf("no_durable_consumer = %v, want 0", got)
	}
	if result, err := cleaner.Cleanup(ctx); err != nil || result.Deleted != 0 {
		t.Fatalf("second Cleanup = %+v, %v", result, err)
	}
}

// AC-NFR-OPS-004 (6): a cursor ahead of the transaction counter makes cleanup skip the round rather than trust it.
func TestCleanupSkipsTheRoundWhileACursorIsAhead(t *testing.T) {
	pool, registry := dbtest.OpenWithRegistry(t, dbtest.SessionConfig())
	store := newCursorStore(t, pool, &fakeReporter{}, registry)
	cleaner := newCleaner(t, pool, db.OutboxCleanupConfig{BatchSize: 10, RetentionFloor: 0}, registry)
	ctx := context.Background()
	if err := store.Register(ctx, "audit.dispatcher"); err != nil {
		t.Fatal(err)
	}
	all := appendCommitted(t, pool, newULIDs(t), db.OutboxAudit, "audit.event.recorded", 3)
	dbtest.WaitOutboxVisible(t, pool)
	next(t, pool, store, "audit.dispatcher", db.OutboxFilter{}, 10)
	mustExec(t, pool, "UPDATE outbox_cursors SET last_txid = (pg_snapshot_xmax(pg_current_snapshot())::text::bigint + 1000000000)::text::xid8")
	if _, err := cleaner.Cleanup(ctx); !errors.Is(err, db.ErrPositionAhead) {
		t.Fatalf("Cleanup = %v, want ErrPositionAhead", err)
	}
	if got := remainingIDs(t, pool); !reflect.DeepEqual(got, all) {
		t.Fatalf("rows left %v, want %v", got, all)
	}
}

func TestNewOutboxCleanerValidatesItsConfig(t *testing.T) {
	pool := dbtest.Open(t, dbtest.SessionConfig())
	for _, config := range []db.OutboxCleanupConfig{{BatchSize: 0}, {BatchSize: 1, RetentionFloor: -time.Second}} {
		if _, err := db.NewOutboxCleaner(pool, config, prometheus.NewRegistry()); err == nil {
			t.Errorf("NewOutboxCleaner accepted %+v", config)
		}
	}
}

// pausingRunner runs transactions on inner and pauses one statement of them once, until release: before the first
// Exec whose SQL contains beforeExec, or, with afterFirstRead, after the first QueryRow's result was read. paused is
// closed when the pause begins.
type pausingRunner struct {
	inner          db.TxRunner
	beforeExec     string
	afterFirstRead bool
	once, released sync.Once
	paused, resume chan struct{}
}

// newPausingRunner releases the pause when the test ends, so a paused transaction never outlives the pool.
func newPausingRunner(t *testing.T, inner db.TxRunner) *pausingRunner {
	p := &pausingRunner{inner: inner, paused: make(chan struct{}), resume: make(chan struct{})}
	t.Cleanup(p.release)
	return p
}

func (p *pausingRunner) release() {
	p.released.Do(func() { close(p.resume) })
}

func (p *pausingRunner) InTx(ctx context.Context, opts db.TxOptions, fn func(ctx context.Context, tx db.Tx) error) error {
	return p.inner.InTx(ctx, opts, func(ctx context.Context, tx db.Tx) error { return fn(ctx, pausingTx{Tx: tx, p: p}) })
}

func (p *pausingRunner) pause() {
	p.once.Do(func() {
		close(p.paused)
		<-p.resume
	})
}

func (p *pausingRunner) waitPaused(t *testing.T) {
	t.Helper()
	select {
	case <-p.paused:
	case <-time.After(waitTimeout):
		t.Fatal("the transaction never reached its pause")
	}
}

type pausingTx struct {
	db.Tx
	p *pausingRunner
}

func (t pausingTx) Exec(ctx context.Context, sql string, args ...any) (int64, error) {
	if t.p.beforeExec != "" && strings.Contains(sql, t.p.beforeExec) {
		t.p.pause()
	}
	return t.Tx.Exec(ctx, sql, args...)
}

func (t pausingTx) QueryRow(ctx context.Context, sql string, args ...any) db.Row {
	return pausingRow{Row: t.Tx.QueryRow(ctx, sql, args...), p: t.p}
}

type pausingRow struct {
	db.Row
	p *pausingRunner
}

func (r pausingRow) Scan(dest ...any) error {
	err := r.Row.Scan(dest...)
	if r.p.afterFirstRead {
		r.p.pause()
	}
	return err
}

// A cursor whose registration has not committed yet is invisible to cleanup, so the two serialize: a cleanup batch
// waits for the registration and then never deletes rows after the new cursor.
func TestCleanupWaitsForACursorBeingRegistered(t *testing.T) {
	pool, registry := dbtest.OpenWithRegistry(t, dbtest.SessionConfig())
	store := newCursorStore(t, pool, &fakeReporter{}, registry)
	cleaner := newCleaner(t, pool, db.OutboxCleanupConfig{BatchSize: 10, RetentionFloor: 0}, registry)
	ids := newULIDs(t)
	ctx := context.Background()
	before := appendCommitted(t, pool, ids, db.OutboxAudit, "audit.event.recorded", 2)
	dbtest.WaitOutboxVisible(t, pool)
	next(t, pool, store, "audit.dispatcher", db.OutboxFilter{}, 10)

	registering := newPausingRunner(t, pool)
	registering.beforeExec = "INSERT INTO outbox_cursors"
	registrar := newCursorStore(t, registering, &fakeReporter{}, registry)
	registered := make(chan error, 1)
	go func() { registered <- registrar.Register(ctx, "audit.sink.late") }()
	registering.waitPaused(t)
	after := appendCommitted(t, pool, ids, db.OutboxAudit, "audit.event.recorded", 2)
	dbtest.WaitOutboxVisible(t, pool)
	next(t, pool, store, "audit.dispatcher", db.OutboxFilter{}, 10)

	cleaned := make(chan error, 1)
	go func() {
		_, err := cleaner.Cleanup(ctx)
		cleaned <- err
	}()
	waitForLockWait(t, pool)
	registering.release()
	if err := <-registered; err != nil {
		t.Fatal(err)
	}
	if err := <-cleaned; err != nil {
		t.Fatal(err)
	}
	if got := remainingIDs(t, pool); !reflect.DeepEqual(got, after) {
		t.Fatalf("rows left %v, want %v: only the rows before the new cursor (%v) may go", got, after, before)
	}
	if events, _ := next(t, pool, store, "audit.sink.late", db.OutboxFilter{}, 10); !reflect.DeepEqual(eventIDs(events), after) {
		t.Fatalf("the new cursor read %v, want %v", eventIDs(events), after)
	}
}

// A durable cursor behind the cleanup boundary has lost rows it never read; Next fails instead of skipping them.
func TestNextFailsForACursorBehindTheCleanupBoundary(t *testing.T) {
	pool, registry := dbtest.OpenWithRegistry(t, dbtest.SessionConfig())
	store := newCursorStore(t, pool, &fakeReporter{}, registry)
	cleaner := newCleaner(t, pool, db.OutboxCleanupConfig{BatchSize: 10, RetentionFloor: 0}, registry)
	ctx := context.Background()
	appendCommitted(t, pool, newULIDs(t), db.OutboxAudit, "audit.event.recorded", 2)
	dbtest.WaitOutboxVisible(t, pool)
	next(t, pool, store, "audit.dispatcher", db.OutboxFilter{}, 10)
	if result, err := cleaner.Cleanup(ctx); err != nil || result.Deleted != 2 {
		t.Fatalf("Cleanup = %+v, %v; want both rows deleted", result, err)
	}
	mustExec(t, pool, "INSERT INTO outbox_cursors (consumer, last_generation, last_txid, last_id) VALUES ('audit.sink.stale', 1, '0', '')")
	err := pool.InTx(ctx, db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
		_, _, err := store.Next(ctx, tx, "audit.sink.stale", db.OutboxFilter{}, 10)
		return err
	})
	if !errors.Is(err, db.ErrPositionExpired) {
		t.Fatalf("Next behind the cleanup boundary = %v, want ErrPositionExpired", err)
	}
	if events, _ := next(t, pool, store, "audit.dispatcher", db.OutboxFilter{}, 10); len(events) != 0 {
		t.Fatalf("the cursor at the boundary read %v", eventIDs(events))
	}
}

// A cursor that advances while a cleanup batch runs is not mistaken for one ahead of the transaction counter: the batch
// reads the cursors before the head.
func TestCleanupToleratesACursorAdvancingDuringTheBatch(t *testing.T) {
	pool, registry := dbtest.OpenWithRegistry(t, dbtest.SessionConfig())
	store := newCursorStore(t, pool, &fakeReporter{}, registry)
	ids := newULIDs(t)
	ctx := context.Background()
	appendCommitted(t, pool, ids, db.OutboxAudit, "audit.event.recorded", 2)
	dbtest.WaitOutboxVisible(t, pool)
	next(t, pool, store, "audit.dispatcher", db.OutboxFilter{}, 10)

	reading := newPausingRunner(t, pool)
	reading.afterFirstRead = true
	cleaner := newCleaner(t, reading, db.OutboxCleanupConfig{BatchSize: 10, RetentionFloor: 0}, registry)
	cleaned := make(chan error, 1)
	go func() {
		_, err := cleaner.Cleanup(ctx)
		cleaned <- err
	}()
	reading.waitPaused(t)
	later := appendCommitted(t, pool, ids, db.OutboxAudit, "audit.event.recorded", 1)
	dbtest.WaitOutboxVisible(t, pool)
	next(t, pool, store, "audit.dispatcher", db.OutboxFilter{}, 10)
	reading.release()
	if err := <-cleaned; err != nil {
		t.Fatalf("Cleanup with a cursor that advanced during the batch = %v", err)
	}
	if got := remainingIDs(t, pool); len(got) != 0 {
		t.Fatalf("rows left %v, want every row up to the cursor at %s deleted", got, later[0])
	}
}
