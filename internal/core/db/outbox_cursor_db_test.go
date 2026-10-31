package db_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/idekube-project/idekube-platform/internal/core/db"
	"github.com/idekube-project/idekube-platform/internal/core/db/dbtest"
)

// INV-OBS-006 / AC-OBS-011: a transaction that took its txid first but commits last blocks readers until it commits, and
// is then delivered before the later transaction; nothing is skipped by either kind of reader.
func TestWatermarkDeliversOutOfOrderCommitsInTxidOrder(t *testing.T) {
	dsn := dbtest.NewDatabase(t)
	pool, registry := openPool(t, dsn, dbtest.SessionConfig())
	store := newCursorStore(t, pool, &fakeReporter{}, registry)
	ids := newULIDs(t)
	ctx := context.Background()
	if err := store.Register(ctx, "early"); err != nil {
		t.Fatal(err)
	}
	broadcast := currentPosition(t, pool, store)

	first, second := beginRaw(t, dsn), beginRaw(t, dsn)
	idA, idB := ids.next(), ids.next()
	appendEvent(t, first, idA, db.OutboxDomain, "workspace.created")
	appendEvent(t, second, idB, db.OutboxDomain, "workspace.created")
	second.commit()

	if events, last := next(t, pool, store, "early", db.OutboxFilter{}, 10); len(events) != 0 {
		t.Fatalf("durable cursor read %v past an uncommitted lower txid (last %+v)", eventIDs(events), last)
	}
	if events, _, err := readFrom(pool, store, broadcast, db.OutboxFilter{}, 10); err != nil || len(events) != 0 {
		t.Fatalf("broadcast read %v, %v past an uncommitted lower txid", eventIDs(events), err)
	}
	if err := store.Register(ctx, "late"); err != nil {
		t.Fatal(err)
	}

	first.commit()
	dbtest.WaitOutboxVisible(t, pool)
	for _, consumer := range []string{"early", "late"} {
		events, last := next(t, pool, store, consumer, db.OutboxFilter{}, 10)
		if got := eventIDs(events); !reflect.DeepEqual(got, []string{idA, idB}) {
			t.Fatalf("%s read %v, want [%s %s]", consumer, got, idA, idB)
		}
		if events[0].Generation != 1 || events[0].TxID >= events[1].TxID {
			t.Errorf("positions (%d, %d), (%d, %d): want generation 1 and increasing txids", events[0].Generation, events[0].TxID, events[1].Generation, events[1].TxID)
		}
		if want := (db.OutboxPosition{Generation: events[1].Generation, TxID: events[1].TxID, ID: idB}); last != want {
			t.Errorf("%s last = %+v, want %+v", consumer, last, want)
		}
	}
	events, _, err := readFrom(pool, store, broadcast, db.OutboxFilter{}, 10)
	if err != nil || !reflect.DeepEqual(eventIDs(events), []string{idA, idB}) {
		t.Fatalf("broadcast read %v, %v", eventIDs(events), err)
	}
	ev := events[0]
	if ev.Category != db.OutboxDomain || ev.Name != "workspace.created" || string(ev.Payload) != idA || ev.CreatedAt.IsZero() {
		t.Errorf("event fields = %+v", ev)
	}
}

func TestNextFiltersButAdvancesPastFilteredRows(t *testing.T) {
	pool, registry := dbtest.OpenWithRegistry(t, dbtest.SessionConfig())
	store := newCursorStore(t, pool, &fakeReporter{}, registry)
	ids := newULIDs(t)
	ctx := context.Background()
	consumers := []string{"audit.dispatcher", "workspace.watcher", "escaped", "limited"}
	for _, c := range consumers {
		if err := store.Register(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	audit1 := appendCommitted(t, pool, ids, db.OutboxAudit, "audit.event.recorded", 1)[0]
	domain1 := appendCommitted(t, pool, ids, db.OutboxDomain, "workspace.phase.changed", 1)[0]
	appendCommitted(t, pool, ids, db.OutboxDomain, "iamxuser.created", 1)
	audit2 := appendCommitted(t, pool, ids, db.OutboxAudit, "audit.event.recorded", 1)[0]
	dbtest.WaitOutboxVisible(t, pool)

	tests := []struct {
		consumer string
		filter   db.OutboxFilter
		limit    int
		want     []string
		lastID   string
	}{
		{"audit.dispatcher", db.OutboxFilter{Categories: []db.OutboxCategory{db.OutboxAudit}}, 10, []string{audit1, audit2}, audit2},
		{"workspace.watcher", db.OutboxFilter{NamePrefixes: []string{"workspace."}}, 10, []string{domain1}, audit2},
		{"escaped", db.OutboxFilter{NamePrefixes: []string{"iam_", "iam%"}}, 10, []string{}, audit2},
		{"limited", db.OutboxFilter{Categories: []db.OutboxCategory{db.OutboxAudit}}, 2, []string{audit1}, domain1},
	}
	for _, tt := range tests {
		events, last := next(t, pool, store, tt.consumer, tt.filter, tt.limit)
		if got := eventIDs(events); !reflect.DeepEqual(got, tt.want) || last.ID != tt.lastID {
			t.Errorf("%s: events %v, last %s; want %v, last %s", tt.consumer, got, last.ID, tt.want, tt.lastID)
		}
		for _, ev := range events {
			if len(ev.Payload) == 0 {
				t.Errorf("%s: event %s without payload", tt.consumer, ev.ID)
			}
		}
	}
	events, last := next(t, pool, store, "audit.dispatcher", db.OutboxFilter{}, 10)
	if len(events) != 0 || last.ID != audit2 {
		t.Fatalf("after Advance: events %v, last %+v", eventIDs(events), last)
	}

	err := pool.InTx(ctx, db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
		for _, bad := range []db.OutboxFilter{{Categories: []db.OutboxCategory{"OTHER"}}, {NamePrefixes: []string{""}}} {
			if _, _, err := store.Next(ctx, tx, "limited", bad, 10); err == nil {
				t.Errorf("Next accepted filter %+v", bad)
			}
		}
		if _, _, err := store.Next(ctx, tx, "limited", db.OutboxFilter{}, 0); err == nil {
			t.Error("Next accepted a limit of 0")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestCursorRegistrationAndAdvance(t *testing.T) {
	pool, registry := dbtest.OpenWithRegistry(t, dbtest.SessionConfig())
	store := newCursorStore(t, pool, &fakeReporter{}, registry)
	ids := newULIDs(t)
	ctx := context.Background()

	before := appendCommitted(t, pool, ids, db.OutboxDomain, "workspace.created", 2)
	dbtest.WaitOutboxVisible(t, pool)
	if err := store.Register(ctx, "notifier"); err != nil {
		t.Fatal(err)
	}
	after := appendCommitted(t, pool, ids, db.OutboxDomain, "workspace.created", 2)
	dbtest.WaitOutboxVisible(t, pool)
	if err := store.Register(ctx, "notifier"); err != nil {
		t.Fatalf("second Register: %v", err)
	}
	events, last := next(t, pool, store, "notifier", db.OutboxFilter{}, 1)
	if got := eventIDs(events); !reflect.DeepEqual(got, after[:1]) {
		t.Fatalf("first read %v, want %v (registered after %v; a repeated Register must not move the cursor)", got, after[:1], before)
	}

	err := pool.InTx(ctx, db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
		return store.Advance(ctx, tx, "notifier", db.OutboxPosition{Generation: last.Generation, TxID: last.TxID - 1, ID: last.ID})
	})
	if err != nil {
		t.Fatalf("backwards Advance: %v", err)
	}
	if events, _ := next(t, pool, store, "notifier", db.OutboxFilter{}, 10); !reflect.DeepEqual(eventIDs(events), after[1:]) {
		t.Fatalf("after a backwards Advance read %v, want %v", eventIDs(events), after[1:])
	}

	err = pool.InTx(ctx, db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
		if _, _, err := store.Next(ctx, tx, "unknown", db.OutboxFilter{}, 10); !errors.Is(err, db.ErrNotFound) {
			t.Errorf("Next(unknown) = %v, want ErrNotFound", err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	err = pool.InTx(ctx, db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
		return store.Advance(ctx, tx, "unknown", last)
	})
	if !errors.Is(err, db.ErrNotFound) {
		t.Errorf("Advance(unknown) = %v, want ErrNotFound", err)
	}
	if err := store.Unregister(ctx, "notifier"); err != nil {
		t.Fatal(err)
	}
	if err := store.Unregister(ctx, "notifier"); !errors.Is(err, db.ErrNotFound) {
		t.Errorf("second Unregister = %v, want ErrNotFound", err)
	}
	for _, bad := range []string{"", " notifier", "a b", ".hidden"} {
		if err := store.Register(ctx, bad); err == nil {
			t.Errorf("Register accepted %q", bad)
		}
	}
}

// AC-OBS-011 (5): two runners of one durable consumer, as during a global lease handover, serialize on the cursor row
// and never receive the same event.
func TestConcurrentRunnersOfOneConsumerSerialize(t *testing.T) {
	dsn := dbtest.NewDatabase(t)
	pool, registry := openPool(t, dsn, dbtest.SessionConfig())
	store := newCursorStore(t, pool, &fakeReporter{}, registry)
	ids := newULIDs(t)
	ctx := context.Background()
	if err := store.Register(ctx, "audit.sink.siem"); err != nil {
		t.Fatal(err)
	}
	all := appendCommitted(t, pool, ids, db.OutboxAudit, "audit.event.recorded", 6)
	dbtest.WaitOutboxVisible(t, pool)

	first := beginRaw(t, dsn)
	firstEvents, firstLast, err := store.Next(ctx, first, "audit.sink.siem", db.OutboxFilter{}, 3)
	if err != nil {
		t.Fatal(err)
	}
	type outcome struct {
		events []db.OutboxEvent
		err    error
	}
	done := make(chan outcome, 1)
	go func() {
		var events []db.OutboxEvent
		err := pool.InTx(ctx, db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
			var last db.OutboxPosition
			var err error
			if events, last, err = store.Next(ctx, tx, "audit.sink.siem", db.OutboxFilter{}, 10); err != nil {
				return err
			}
			return store.Advance(ctx, tx, "audit.sink.siem", last)
		})
		done <- outcome{events, err}
	}()
	waitForLockWait(t, pool)
	if err := store.Advance(ctx, first, "audit.sink.siem", firstLast); err != nil {
		t.Fatal(err)
	}
	first.commit()
	second := <-done
	if second.err != nil {
		t.Fatal(second.err)
	}
	got := append(eventIDs(firstEvents), eventIDs(second.events)...)
	if !reflect.DeepEqual(got, all) {
		t.Fatalf("runners read %v then %v, want each of %v exactly once", eventIDs(firstEvents), eventIDs(second.events), all)
	}
}

// INV-OBS-006: a cursor ahead of the transaction counter is refused and reported as POSITION_AHEAD evidence; a cursor of
// an older generation continues in order.
func TestNextRefusesACursorAheadAndContinuesAcrossGenerations(t *testing.T) {
	pool, registry := dbtest.OpenWithRegistry(t, dbtest.SessionConfig())
	reporter := &fakeReporter{}
	store := newCursorStore(t, pool, reporter, registry)
	ids := newULIDs(t)
	ctx := context.Background()
	for _, c := range []string{"usage.meter", "ahead.txid", "ahead.generation"} {
		if err := store.Register(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	old := appendCommitted(t, pool, ids, db.OutboxDomain, "usage.workspace.started", 1)
	mustExec(t, pool, "UPDATE outbox_cursors SET last_txid = (pg_snapshot_xmax(pg_current_snapshot())::text::bigint + 1000000000)::text::xid8 WHERE consumer = 'ahead.txid'")
	mustExec(t, pool, "UPDATE outbox_cursors SET last_generation = 7 WHERE consumer = 'ahead.generation'")

	for _, consumer := range []string{"ahead.txid", "ahead.generation"} {
		err := pool.InTx(ctx, db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
			_, _, err := store.Next(ctx, tx, consumer, db.OutboxFilter{}, 10)
			return err
		})
		if !errors.Is(err, db.ErrPositionAhead) {
			t.Fatalf("Next(%s) = %v, want ErrPositionAhead", consumer, err)
		}
	}
	evidence := reporter.reported()
	if len(evidence) != 2 {
		t.Fatalf("reported %d pieces of evidence, want 2", len(evidence))
	}
	for _, ev := range evidence {
		if ev.Kind != "POSITION_AHEAD" || ev.ObservedGeneration != 1 || ev.Source == "" || ev.Detail == "" || ev.Observed.IsZero() {
			t.Errorf("evidence = %+v", ev)
		}
	}

	reportErr := errors.New("recovery state unavailable")
	failing := newCursorStore(t, pool, &fakeReporter{err: reportErr}, prometheus.NewRegistry())
	err := pool.InTx(ctx, db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
		_, _, err := failing.Next(ctx, tx, "ahead.txid", db.OutboxFilter{}, 10)
		return err
	})
	if !errors.Is(err, db.ErrPositionAhead) || !errors.Is(err, reportErr) {
		t.Fatalf("Next with a failing reporter = %v, want both ErrPositionAhead and the reporter's error", err)
	}

	mustExec(t, pool, "UPDATE db_identity SET generation = generation + 1")
	current := appendCommitted(t, pool, ids, db.OutboxDomain, "usage.workspace.stopped", 1)
	dbtest.WaitOutboxVisible(t, pool)
	events, _ := next(t, pool, store, "usage.meter", db.OutboxFilter{}, 10)
	if got := eventIDs(events); !reflect.DeepEqual(got, append(old, current...)) {
		t.Fatalf("across a generation change read %v, want %v", got, append(old, current...))
	}
	if events[0].Generation != 1 || events[1].Generation != 2 {
		t.Fatalf("generations %d, %d; want 1, 2", events[0].Generation, events[1].Generation)
	}
}
