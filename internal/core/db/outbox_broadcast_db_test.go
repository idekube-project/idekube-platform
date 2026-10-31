package db_test

import (
	"context"
	"errors"
	"reflect"
	"sort"
	"testing"

	"github.com/idekube-project/idekube-platform/internal/core/db"
	"github.com/idekube-project/idekube-platform/internal/core/db/dbtest"
)

func TestReadFromResumesFromAnEncodedToken(t *testing.T) {
	pool, registry := dbtest.OpenWithRegistry(t, dbtest.SessionConfig())
	store := newCursorStore(t, pool, &fakeReporter{}, registry)
	ids := newULIDs(t)
	start := currentPosition(t, pool, store)
	if events, last, err := readFrom(pool, store, start, db.OutboxFilter{}, 10); err != nil || len(events) != 0 || last != start {
		t.Fatalf("ReadFrom on an empty outbox = %v, %+v, %v", eventIDs(events), last, err)
	}
	all := appendCommitted(t, pool, ids, db.OutboxDomain, "route.upsert", 5)
	dbtest.WaitOutboxVisible(t, pool)

	var got []string
	pos := start
	for range 3 {
		events, last, err := readFrom(pool, store, pos, db.OutboxFilter{}, 2)
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, eventIDs(events)...)
		if pos, err = db.DecodeOutboxPosition(last.Encode()); err != nil {
			t.Fatal(err)
		}
	}
	if !reflect.DeepEqual(got, all) {
		t.Fatalf("resumed reads returned %v, want %v", got, all)
	}
}

// INV-OBS-006: positions of an older generation, the empty position, and positions ahead of the transaction counter all
// make broadcast readers fall back to a snapshot; only the ahead position is reported as evidence.
func TestReadFromExpiresStalePositions(t *testing.T) {
	pool, registry := dbtest.OpenWithRegistry(t, dbtest.SessionConfig())
	reporter := &fakeReporter{}
	store := newCursorStore(t, pool, reporter, registry)
	ids := newULIDs(t)
	appendCommitted(t, pool, ids, db.OutboxDomain, "route.upsert", 1)
	oldGeneration := currentPosition(t, pool, store)
	mustExec(t, pool, "UPDATE db_identity SET generation = generation + 1")
	current := currentPosition(t, pool, store)
	if current.Generation != 2 {
		t.Fatalf("CurrentPosition after a generation change = %+v, want generation 2", current)
	}
	if _, _, err := readFrom(pool, store, current, db.OutboxFilter{}, 10); err != nil {
		t.Fatalf("ReadFrom(current) = %v", err)
	}
	ahead := db.OutboxPosition{Generation: current.Generation, TxID: 1 << 40}
	for name, pos := range map[string]db.OutboxPosition{"older generation": oldGeneration, "empty": {}, "ahead": ahead, "future generation": {Generation: 9}} {
		if _, _, err := readFrom(pool, store, pos, db.OutboxFilter{}, 10); !errors.Is(err, db.ErrPositionExpired) {
			t.Errorf("%s: ReadFrom = %v, want ErrPositionExpired", name, err)
		}
	}
	evidence := reporter.reported()
	if len(evidence) != 2 || evidence[0].Kind != "POSITION_AHEAD" || evidence[0].ObservedGeneration != 2 {
		t.Fatalf("evidence = %+v, want POSITION_AHEAD for the two ahead positions", evidence)
	}

	reportErr := errors.New("recovery state unavailable")
	failing := newCursorStore(t, pool, &fakeReporter{err: reportErr}, registry)
	if _, _, err := readFrom(pool, failing, ahead, db.OutboxFilter{}, 10); !errors.Is(err, db.ErrPositionExpired) || !errors.Is(err, reportErr) {
		t.Fatalf("ReadFrom with a failing reporter = %v", err)
	}

	failing.RecordSnapshotFallback("gateway.routes")
	store.RecordSnapshotFallback("gateway.routes")
	if got := metricValue(t, registry, "idekube_db_outbox_broadcast_snapshot_fallback_total", map[string]string{"reader": "gateway.routes"}); got != 2 {
		t.Fatalf("snapshot fallbacks = %v, want 2", got)
	}
}

// AC-OBS-011 (2): a resume position behind the cleanup boundary expires; positions at or after it keep resuming.
func TestReadFromExpiresBehindTheCleanupBoundary(t *testing.T) {
	pool, registry := dbtest.OpenWithRegistry(t, dbtest.SessionConfig())
	store := newCursorStore(t, pool, &fakeReporter{}, registry)
	cleaner := newCleaner(t, pool, db.OutboxCleanupConfig{BatchSize: 10, RetentionFloor: 0}, registry)
	ids := newULIDs(t)
	ctx := context.Background()
	if err := store.Register(ctx, "audit.dispatcher"); err != nil {
		t.Fatal(err)
	}
	early := currentPosition(t, pool, store)
	appendCommitted(t, pool, ids, db.OutboxAudit, "audit.event.recorded", 3)
	dbtest.WaitOutboxVisible(t, pool)
	_, consumed := next(t, pool, store, "audit.dispatcher", db.OutboxFilter{}, 2)
	kept := appendCommitted(t, pool, ids, db.OutboxAudit, "audit.event.recorded", 1)
	dbtest.WaitOutboxVisible(t, pool)

	if result, err := cleaner.Cleanup(ctx); err != nil || result.Deleted != 2 {
		t.Fatalf("Cleanup = %+v, %v; want 2 rows deleted", result, err)
	}
	if _, _, err := readFrom(pool, store, early, db.OutboxFilter{}, 10); !errors.Is(err, db.ErrPositionExpired) {
		t.Fatalf("ReadFrom behind the boundary = %v, want ErrPositionExpired", err)
	}
	events, _, err := readFrom(pool, store, consumed, db.OutboxFilter{}, 10)
	if err != nil || len(events) != 2 || events[1].ID != kept[0] {
		t.Fatalf("ReadFrom at the boundary = %v, %v", eventIDs(events), err)
	}
	if pos := currentPosition(t, pool, store); pos.Generation != 1 || pos.ID != kept[0] {
		t.Fatalf("CurrentPosition = %+v, want the newest row %s", pos, kept[0])
	}
}

// A snapshot read after CurrentPosition in one transaction plus the increments after that position cover every commit,
// including one that took its txid before the position and committed after the snapshot.
func TestCurrentPositionThenSnapshotLosesNothing(t *testing.T) {
	dsn := dbtest.NewDatabase(t)
	pool, registry := openPool(t, dsn, dbtest.SessionConfig())
	store := newCursorStore(t, pool, &fakeReporter{}, registry)
	ids := newULIDs(t)
	ctx := context.Background()
	mustExec(t, pool, "CREATE TABLE routes (id text PRIMARY KEY)")
	write := func(tx db.Tx) string {
		id := ids.next()
		if _, err := tx.Exec(ctx, "INSERT INTO routes (id) VALUES ($1)", id); err != nil {
			t.Fatal(err)
		}
		appendEvent(t, tx, id, db.OutboxDomain, "route.upsert")
		return id
	}
	var committed []string
	for range 2 {
		err := pool.InTx(ctx, db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
			committed = append(committed, write(tx))
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	straddling := beginRaw(t, dsn)
	committed = append(committed, write(straddling))
	committedDuring := beginRaw(t, dsn)
	committed = append(committed, write(committedDuring))
	committedDuring.commit()

	var pos db.OutboxPosition
	seen := map[string]bool{}
	err := pool.InTx(ctx, db.TxOptions{ReadOnly: true}, func(ctx context.Context, tx db.Tx) error {
		var err error
		if pos, err = store.CurrentPosition(ctx, tx); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, "SELECT id FROM routes")
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				return err
			}
			seen[id] = true
		}
		return rows.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
	straddling.commit()
	err = pool.InTx(ctx, db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
		committed = append(committed, write(tx))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	dbtest.WaitOutboxVisible(t, pool)
	events, _, err := readFrom(pool, store, pos, db.OutboxFilter{}, 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range events {
		seen[ev.ID] = true
	}
	var got []string
	for id := range seen {
		got = append(got, id)
	}
	sort.Strings(got)
	sort.Strings(committed)
	if !reflect.DeepEqual(got, committed) {
		t.Fatalf("snapshot + increments = %v, want every commit %v", got, committed)
	}
}
