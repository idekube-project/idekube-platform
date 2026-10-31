package db_test

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/idekube-project/idekube-platform/internal/core/db"
)

// waitTimeout bounds waits for asynchronous effects; generous because nothing depends on it except failure detection.
const waitTimeout = 10 * time.Second

// ulids yields strictly increasing lowercase ULIDs, so events appended in one transaction keep their append order.
type ulids struct {
	mu      sync.Mutex
	prefix  uint64
	counter uint64
}

func newULIDs(t *testing.T) *ulids {
	t.Helper()
	random := make([]byte, 4)
	if _, err := rand.Read(random); err != nil {
		t.Fatal(err)
	}
	return &ulids{prefix: uint64(binary.BigEndian.Uint32(random)) << 32}
}

func (g *ulids) next() string {
	const alphabet = "0123456789abcdefghjkmnpqrstvwxyz"
	g.mu.Lock()
	g.counter++
	hi, lo := uint64(time.Now().UnixMilli())<<16, g.prefix|g.counter
	g.mu.Unlock()
	out := make([]byte, 26)
	for i := 25; i >= 0; i-- {
		out[i] = alphabet[lo&31]
		lo = lo>>5 | hi<<59
		hi >>= 5
	}
	return string(out)
}

// rawTx exposes a transaction on a dedicated connection as a db.Tx, so a test controls exactly when it commits.
type rawTx struct {
	tx pgx.Tx
}

func (r rawTx) Exec(ctx context.Context, sql string, args ...any) (int64, error) {
	tag, err := r.tx.Exec(ctx, sql, args...)
	return tag.RowsAffected(), err
}

func (r rawTx) Query(ctx context.Context, sql string, args ...any) (db.Rows, error) {
	return r.tx.Query(ctx, sql, args...)
}

func (r rawTx) QueryRow(ctx context.Context, sql string, args ...any) db.Row {
	return rawRow{row: r.tx.QueryRow(ctx, sql, args...)}
}

type rawRow struct {
	row pgx.Row
}

func (r rawRow) Scan(dest ...any) error {
	err := r.row.Scan(dest...)
	if errors.Is(err, pgx.ErrNoRows) {
		return db.ErrNotFound
	}
	return err
}

type openTx struct {
	db.Tx
	t    *testing.T
	conn *pgx.Conn
	tx   pgx.Tx
}

func beginRaw(t *testing.T, dsn string) *openTx {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close(context.Background()) })
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	return &openTx{Tx: rawTx{tx: tx}, t: t, conn: conn, tx: tx}
}

func (o *openTx) commit() {
	o.t.Helper()
	if err := o.tx.Commit(context.Background()); err != nil {
		o.t.Fatalf("commit: %v", err)
	}
}

func (o *openTx) rollback() {
	o.t.Helper()
	if err := o.tx.Rollback(context.Background()); err != nil {
		o.t.Fatalf("rollback: %v", err)
	}
}

func appendEvent(t *testing.T, tx db.Tx, id string, category db.OutboxCategory, name string) {
	t.Helper()
	ev := db.OutboxEvent{ID: id, Category: category, Name: name, Payload: []byte(id)}
	if err := db.NewOutbox().Append(context.Background(), tx, ev); err != nil {
		t.Fatalf("append %s: %v", id, err)
	}
}

// appendCommitted appends each event in its own committed transaction and returns their IDs.
func appendCommitted(t *testing.T, runner db.TxRunner, ids *ulids, category db.OutboxCategory, name string, n int) []string {
	t.Helper()
	var out []string
	for range n {
		id := ids.next()
		err := runner.InTx(context.Background(), db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
			return db.NewOutbox().Append(ctx, tx, db.OutboxEvent{ID: id, Category: category, Name: name, Payload: []byte(id)})
		})
		if err != nil {
			t.Fatalf("append %s: %v", id, err)
		}
		out = append(out, id)
	}
	return out
}

func eventIDs(events []db.OutboxEvent) []string {
	ids := []string{}
	for _, ev := range events {
		ids = append(ids, ev.ID)
	}
	return ids
}

type fakeReporter struct {
	mu       sync.Mutex
	err      error
	evidence []db.Evidence
}

func (r *fakeReporter) ReportEvidence(_ context.Context, ev db.Evidence) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.evidence = append(r.evidence, ev)
	return r.err
}

func (r *fakeReporter) reported() []db.Evidence {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]db.Evidence(nil), r.evidence...)
}

func newCursorStore(t *testing.T, runner db.TxRunner, reporter db.EvidenceReporter, registerer prometheus.Registerer) *db.OutboxCursorStore {
	t.Helper()
	store, err := db.NewOutboxCursorStore(runner, reporter, registerer)
	if err != nil {
		t.Fatal(err)
	}
	return store
}

// next runs Next and Advance in one transaction, as a durable consumer does.
func next(t *testing.T, runner db.TxRunner, store *db.OutboxCursorStore, consumer string, filter db.OutboxFilter, limit int) ([]db.OutboxEvent, db.OutboxPosition) {
	t.Helper()
	var events []db.OutboxEvent
	var last db.OutboxPosition
	err := runner.InTx(context.Background(), db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
		var err error
		if events, last, err = store.Next(ctx, tx, consumer, filter, limit); err != nil {
			return err
		}
		return store.Advance(ctx, tx, consumer, last)
	})
	if err != nil {
		t.Fatalf("Next(%s): %v", consumer, err)
	}
	return events, last
}

func readFrom(runner db.TxRunner, store *db.OutboxCursorStore, pos db.OutboxPosition, filter db.OutboxFilter, limit int) ([]db.OutboxEvent, db.OutboxPosition, error) {
	var events []db.OutboxEvent
	var last db.OutboxPosition
	err := runner.InTx(context.Background(), db.TxOptions{ReadOnly: true}, func(ctx context.Context, tx db.Tx) error {
		var err error
		events, last, err = store.ReadFrom(ctx, tx, pos, filter, limit)
		return err
	})
	return events, last, err
}

func currentPosition(t *testing.T, runner db.TxRunner, store *db.OutboxCursorStore) db.OutboxPosition {
	t.Helper()
	var pos db.OutboxPosition
	err := runner.InTx(context.Background(), db.TxOptions{ReadOnly: true}, func(ctx context.Context, tx db.Tx) error {
		var err error
		pos, err = store.CurrentPosition(ctx, tx)
		return err
	})
	if err != nil {
		t.Fatalf("CurrentPosition: %v", err)
	}
	return pos
}

func metricValue(t *testing.T, registry *prometheus.Registry, name string, labels map[string]string) float64 {
	t.Helper()
	families, err := registry.Gather()
	if err != nil {
		t.Fatalf("gather metrics: %v", err)
	}
	for _, family := range families {
		if family.GetName() != name {
			continue
		}
	metrics:
		for _, metric := range family.GetMetric() {
			for _, label := range metric.GetLabel() {
				if want, ok := labels[label.GetName()]; ok && want != label.GetValue() {
					continue metrics
				}
			}
			switch {
			case metric.GetGauge() != nil:
				return metric.GetGauge().GetValue()
			case metric.GetCounter() != nil:
				return metric.GetCounter().GetValue()
			case metric.GetHistogram() != nil:
				return float64(metric.GetHistogram().GetSampleCount())
			}
		}
	}
	t.Fatalf("metric %s%v is not exported", name, labels)
	return 0
}

// waitForLockWait blocks until some session of the current database waits on a heavyweight lock.
func waitForLockWait(t *testing.T, runner db.TxRunner) {
	t.Helper()
	deadline := time.Now().Add(waitTimeout)
	for time.Now().Before(deadline) {
		if queryString(t, runner, "SELECT count(*)::text FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'") != "0" {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("no session started waiting on a lock")
}
