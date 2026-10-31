package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/idekube-project/idekube-platform/internal/bootstrap"
	"github.com/idekube-project/idekube-platform/internal/core/db"
	"github.com/idekube-project/idekube-platform/internal/core/db/dbtest"
	"github.com/idekube-project/idekube-platform/internal/core/observability"
	"github.com/idekube-project/idekube-platform/internal/core/observability/service"
	"github.com/idekube-project/idekube-platform/internal/operator"
)

type outboxFixture struct {
	t       *testing.T
	db      *db.DB
	cursors *db.OutboxCursorStore
}

func newOutboxFixture(t *testing.T, dsn string) *outboxFixture {
	t.Helper()
	database := openTestDB(t, dsn)
	cursors, err := db.NewOutboxCursorStore(database, bootstrap.EvidenceLogger(slog.New(slog.NewTextHandler(io.Discard, nil))), prometheus.NewRegistry())
	if err != nil {
		t.Fatal(err)
	}
	return &outboxFixture{t: t, db: database, cursors: cursors}
}

func (f *outboxFixture) register(consumer string) db.OutboxPosition {
	f.t.Helper()
	if err := f.cursors.Register(context.Background(), consumer); err != nil {
		f.t.Fatal(err)
	}
	return f.position(consumer)
}

func (f *outboxFixture) position(consumer string) db.OutboxPosition {
	f.t.Helper()
	var pos db.OutboxPosition
	err := f.db.InTx(context.Background(), db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
		var err error
		pos, err = f.cursors.CursorPosition(ctx, tx, consumer)
		return err
	})
	if err != nil {
		f.t.Fatal(err)
	}
	return pos
}

func (f *outboxFixture) consumers() []string {
	f.t.Helper()
	var names []string
	err := f.db.InTx(context.Background(), db.TxOptions{ReadOnly: true}, func(ctx context.Context, tx db.Tx) error {
		return tx.QueryRow(ctx, "SELECT COALESCE(array_agg(consumer ORDER BY consumer), '{}') FROM outbox_cursors").Scan(&names)
	})
	if err != nil {
		f.t.Fatal(err)
	}
	return names
}

// appendDomainEvents commits each event in its own transaction, after every cursor registered so far.
func (f *outboxFixture) appendDomainEvents(n int) []string {
	f.t.Helper()
	var ids []string
	for range n {
		id := observability.NewAuditEventID()
		err := f.db.InTx(context.Background(), db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
			return db.NewOutbox().Append(ctx, tx, db.OutboxEvent{ID: id, Category: db.OutboxDomain, Name: "test.event.recorded", Payload: []byte(id)})
		})
		if err != nil {
			f.t.Fatal(err)
		}
		ids = append(ids, id)
	}
	return ids
}

// drainPast consumes outbox rows as a durable consumer does until consumer has passed every row in ids. The commit
// watermark is instance-wide, so open transactions of other tests on the same server can hide the rows for a while.
func (f *outboxFixture) drainPast(consumer string, ids []string) {
	f.t.Helper()
	pending := map[string]bool{}
	for _, id := range ids {
		pending[id] = true
	}
	waitFor(f.t, consumer+" passes the appended rows", func() bool {
		err := f.db.InTx(context.Background(), db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
			events, last, err := f.cursors.Next(ctx, tx, consumer, db.OutboxFilter{}, 100)
			if err != nil {
				return err
			}
			for _, ev := range events {
				delete(pending, ev.ID)
			}
			return f.cursors.Advance(ctx, tx, consumer, last)
		})
		if err != nil {
			f.t.Fatal(err)
		}
		return len(pending) == 0
	})
}

func (f *outboxFixture) cleanup() db.OutboxCleanupResult {
	f.t.Helper()
	cleaner, err := db.NewOutboxCleaner(f.db, db.OutboxCleanupConfig{BatchSize: 100}, prometheus.NewRegistry())
	if err != nil {
		f.t.Fatal(err)
	}
	result, err := cleaner.Cleanup(context.Background())
	if err != nil {
		f.t.Fatal(err)
	}
	return result
}

func outboxCount(t *testing.T, dsn string, ids []string) int {
	t.Helper()
	var n int
	queryRow(t, dsn, "SELECT count(*) FROM outbox WHERE id = ANY($1)", []any{ids}, &n)
	return n
}

// AC-ADM-008 (REL-068 (b)): unregister-consumer records the cursor position it unregisters in the local audit file
// before it runs, commits the database copy with the unregistration, prints where the sink's missing interval
// starts, and outbox cleanup then moves past the rows the stale cursor held back.
func TestUnregisterConsumerUnblocksCleanup(t *testing.T) {
	dsn := dbtest.NewDatabase(t)
	env := newOperatorEnv(t, dsn)
	f := newOutboxFixture(t, dsn)
	stale := f.register(service.SinkConsumer("old"))
	held := f.appendDomainEvents(3)
	f.drainPast(service.DispatcherConsumer, held)
	if result := f.cleanup(); result.Deleted != 0 || outboxCount(t, dsn, held) != len(held) {
		t.Fatalf("cleanup with the stale cursor = %+v; want the %d rows after it kept", result, len(held))
	}

	const reason = "sink old was removed from observability.audit.sinks"
	stdout, stderr, err := env.run(t, "admin", "outbox", "unregister-consumer", "audit.sink.old", "--reason", reason)
	if err != nil {
		t.Fatalf("unregister-consumer: %v\n%s", err, stderr)
	}
	start := fmt.Sprintf("after outbox position generation=%d txid=%d id=%q", stale.Generation, stale.TxID, stale.ID)
	if !strings.Contains(stdout, start) {
		t.Fatalf("unregister-consumer printed %q, want the missing interval %q", stdout, start)
	}
	events := operatorEvents(t, env.auditDir, operator.ConsumerUnregisteredAction)
	if len(events) != 1 {
		t.Fatalf("local audit file holds %d %s events, want 1", len(events), operator.ConsumerUnregisteredAction)
	}
	ev := events[0]
	assertOperatorActor(t, ev)
	wantDetails := map[string]any{
		"consumer":       "audit.sink.old",
		"reason":         reason,
		"cursorPosition": map[string]any{"generation": float64(stale.Generation), "txid": float64(stale.TxID), "id": stale.ID},
		"command":        "idekube-platform admin outbox unregister-consumer",
		"arguments":      []any{"audit.sink.old", "--reason=" + reason},
	}
	for key, want := range wantDetails {
		if fmt.Sprint(ev.Details[key]) != fmt.Sprint(want) {
			t.Errorf("details[%s] = %v, want %v", key, ev.Details[key], want)
		}
	}
	if ev.Resource.Name != "audit.sink.old" || !strings.Contains(stdout, ev.ID) {
		t.Errorf("event resource %+v / output %q", ev.Resource, stdout)
	}
	if consumers := f.consumers(); slices.Contains(consumers, "audit.sink.old") {
		t.Fatalf("outbox_cursors still holds audit.sink.old: %v", consumers)
	}
	var category string
	queryRow(t, dsn, "SELECT category FROM outbox WHERE id = $1", []any{ev.ID}, &category)
	if category != string(db.OutboxAudit) {
		t.Fatalf("the database copy of %s has category %q", ev.ID, category)
	}

	if result := f.cleanup(); result.Deleted != int64(len(held)) || outboxCount(t, dsn, held) != 0 {
		t.Fatalf("cleanup after unregistering = %+v, want the %d held rows deleted", result, len(held))
	}
	if outboxCount(t, dsn, []string{ev.ID}) != 1 {
		t.Fatal("cleanup deleted the audit event the dispatcher has not passed yet")
	}
}

// Only the existing cursor of an audit sink the configuration no longer enables can be unregistered, with a reason,
// and a refused unregistration audits and changes nothing. A read-only local audit directory refuses it too.
func TestUnregisterConsumerRefusals(t *testing.T) {
	dsn := dbtest.NewDatabase(t)
	env := newOperatorEnv(t, dsn)
	f := newOutboxFixture(t, dsn)
	f.register(service.SinkConsumer("stdout"))
	stale := f.register(service.SinkConsumer("old"))
	before := f.consumers()

	tests := map[string][]string{
		"platform consumer": {"audit.dispatcher", "--reason", "x"},
		"enabled sink":      {"audit.sink.stdout", "--reason", "x"},
		"not registered":    {"audit.sink.missing", "--reason", "x"},
		"empty reason":      {"audit.sink.old", "--reason", "  "},
		"no reason":         {"audit.sink.old"},
		"no name":           {"--reason", "x"},
	}
	for name, args := range tests {
		_, _, err := env.run(t, append([]string{"admin", "outbox", "unregister-consumer"}, args...)...)
		if exitCode(err) != exitFailure {
			t.Errorf("%s: exit %d (%v), want %d", name, exitCode(err), err, exitFailure)
		}
	}
	if after := f.consumers(); !slices.Equal(after, before) {
		t.Fatalf("refused unregistrations changed outbox_cursors from %v to %v", before, after)
	}
	if files := auditFiles(t, env.auditDir); len(files) != 0 {
		t.Fatalf("refused unregistrations wrote local audit files %v", files)
	}

	skipIfRoot(t)
	t.Setenv("IDEKUBE_OBSERVABILITY_AUDIT_LOCAL_FILE_DIR", readOnlyDir(t))
	_, _, err := env.run(t, "admin", "outbox", "unregister-consumer", "audit.sink.old", "--reason", "x")
	if exitCode(err) != exitFailure {
		t.Fatalf("unregister-consumer with a read-only audit directory = %v, want exit %d", err, exitFailure)
	}
	if after := f.consumers(); !slices.Equal(after, before) || f.position("audit.sink.old") != stale {
		t.Fatalf("unregister-consumer ran without its audit event: cursors %v", after)
	}
}

// AC-ADM-008: when unregistering fails after its event reached the local audit file, a FAILURE event with the error
// follows it there, both reach the database, the command exits non-zero, and the cursor stays registered.
func TestUnregisterConsumerFailureIsAudited(t *testing.T) {
	dsn := dbtest.NewDatabase(t)
	env := newOperatorEnv(t, dsn)
	f := newOutboxFixture(t, dsn)
	stale := f.register(service.SinkConsumer("old"))
	execSQL(t, dsn, `CREATE FUNCTION test_refuse_delete() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN RAISE EXCEPTION 'cursor deletion refused by the test'; END $$`)
	execSQL(t, dsn, `CREATE TRIGGER test_refuse_delete BEFORE DELETE ON outbox_cursors FOR EACH ROW EXECUTE FUNCTION test_refuse_delete()`)

	_, _, err := env.run(t, "admin", "outbox", "unregister-consumer", "audit.sink.old", "--reason", "sink removed")
	if exitCode(err) != exitFailure || !strings.Contains(err.Error(), "refused by the test") {
		t.Fatalf("unregister-consumer with a failing delete = %v (exit %d)", err, exitCode(err))
	}
	events := operatorEvents(t, env.auditDir, operator.ConsumerUnregisteredAction)
	if len(events) != 2 {
		t.Fatalf("local audit file holds %d %s events, want the announced one and its failure", len(events), operator.ConsumerUnregisteredAction)
	}
	announced, failure := events[0], events[1]
	assertOperatorActor(t, announced)
	if failure.Outcome != observability.OutcomeFailure || failure.ID == announced.ID || failure.Details["consumer"] != "audit.sink.old" ||
		!strings.Contains(fmt.Sprint(failure.Details["error"]), "refused by the test") {
		t.Fatalf("failure event = %+v", failure)
	}
	for _, ev := range events {
		var category string
		queryRow(t, dsn, "SELECT category FROM outbox WHERE id = $1", []any{ev.ID}, &category)
		if category != string(db.OutboxAudit) {
			t.Fatalf("the database copy of %s has category %q", ev.ID, category)
		}
	}
	if f.position("audit.sink.old") != stale {
		t.Fatal("the failed unregistration moved or removed the cursor")
	}
}
