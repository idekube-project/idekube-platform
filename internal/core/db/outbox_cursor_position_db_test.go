package db_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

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
	dbtest.WaitOutboxVisible(t, pool)
	_, last := next(t, pool, store, "audit.sink.old", db.OutboxFilter{}, 10)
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

// planEvaluations returns every expression of the plan outside its InitPlans, the parts PostgreSQL may evaluate per row.
func planEvaluations(node map[string]any) []string {
	if node["Parent Relationship"] == "InitPlan" {
		return nil
	}
	var out []string
	for key, value := range node {
		switch v := value.(type) {
		case string:
			out = append(out, key+": "+v)
		case []any:
			for _, item := range v {
				switch item := item.(type) {
				case string:
					out = append(out, key+": "+item)
				case map[string]any:
					out = append(out, planEvaluations(item)...)
				}
			}
		}
	}
	return out
}

// INV-OBS-006: the commit watermark is computed once per statement, never per row: in each way the package reads
// through WatermarkPredicate, the generation function and the snapshot run only in InitPlans.
func TestWatermarkPredicateIsEvaluatedOncePerStatement(t *testing.T) {
	pool := dbtest.Open(t, dbtest.SessionConfig())
	below := db.WatermarkPredicate("o.generation", "o.txid").SQL
	for name, query := range map[string]string{
		"scan":                 "SELECT o.id FROM outbox o WHERE (o.generation, o.txid, o.id) > (0, '0'::xid8, '') AND (" + below + ") ORDER BY o.generation, o.txid, o.id LIMIT 10",
		"correlated subquery":  "SELECT c.consumer, (SELECT count(*) FROM outbox o WHERE (o.generation, o.txid, o.id) > (c.last_generation, c.last_txid, c.last_id) AND (" + below + ")) FROM outbox_cursors c",
		"aggregate filter":     "SELECT min(o.created_at) FILTER (WHERE NOT (" + below + ")) FROM outbox o",
		"newest below the top": "SELECT o.generation, o.txid, o.id FROM outbox o WHERE " + below + " ORDER BY o.generation DESC, o.txid DESC, o.id DESC LIMIT 1",
	} {
		var plan string
		err := pool.InTx(context.Background(), db.TxOptions{ReadOnly: true}, func(ctx context.Context, tx db.Tx) error {
			return tx.QueryRow(ctx, "EXPLAIN (VERBOSE, FORMAT JSON) "+query).Scan(&plan)
		})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var parsed []map[string]any
		if err := json.Unmarshal([]byte(plan), &parsed); err != nil || len(parsed) != 1 {
			t.Fatalf("%s: plan %s: %v", name, plan, err)
		}
		root, _ := parsed[0]["Plan"].(map[string]any)
		for _, expression := range planEvaluations(root) {
			if strings.Contains(expression, "idk_db_generation(") || strings.Contains(expression, "pg_current_snapshot(") {
				t.Errorf("%s: %q evaluates the watermark outside an InitPlan", name, expression)
			}
		}
	}
}
