package db_test

import (
	"context"
	"errors"
	"reflect"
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
