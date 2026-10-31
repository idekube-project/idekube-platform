package observability_test

import (
	"context"
	"errors"
	"testing"

	"google.golang.org/protobuf/proto"

	"github.com/idekube-project/idekube-platform/internal/core/db"
	"github.com/idekube-project/idekube-platform/internal/core/db/dbtest"
	"github.com/idekube-project/idekube-platform/internal/core/observability"
	auditv1 "github.com/idekube-project/idekube-platform/internal/gen/idekube/audit/v1"
)

type outboxRow struct {
	id, category, name, txid string
	payload                  []byte
}

func outboxRows(t *testing.T, pool *db.DB) []outboxRow {
	t.Helper()
	var rows []outboxRow
	err := pool.InTx(context.Background(), db.TxOptions{ReadOnly: true}, func(ctx context.Context, tx db.Tx) error {
		r, err := tx.Query(ctx, "SELECT id, category, event_name, txid::text, payload FROM outbox ORDER BY generation, txid, id")
		if err != nil {
			return err
		}
		defer r.Close()
		for r.Next() {
			var row outboxRow
			if err := r.Scan(&row.id, &row.category, &row.name, &row.txid, &row.payload); err != nil {
				return err
			}
			rows = append(rows, row)
		}
		return r.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func countRows(t *testing.T, pool *db.DB, sql string) int {
	t.Helper()
	var n int
	err := pool.InTx(context.Background(), db.TxOptions{ReadOnly: true}, func(ctx context.Context, tx db.Tx) error {
		return tx.QueryRow(ctx, sql).Scan(&n)
	})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func createBusinessTable(t *testing.T, pool *db.DB) {
	t.Helper()
	err := pool.InTx(context.Background(), db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
		_, err := tx.Exec(ctx, "CREATE TABLE business (id text PRIMARY KEY, team_id text)")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// failingOutbox fails every append after the real outbox would have accepted it.
type failingOutbox struct{}

func (failingOutbox) Append(context.Context, db.Tx, db.OutboxEvent) error {
	return errors.New("injected outbox failure")
}

// AC-OBS-001: each recorded event is exactly one AUDIT outbox row written by the business transaction itself; an
// outbox failure fails that transaction and leaves no business write (fail-closed). AC-OBS-009 (1): the committed
// events reach the local audit log with the same ids, the rolled-back ones never do.
func TestAuditorWritesTheOutboxInTheCallersTransaction(t *testing.T) {
	pool := dbtest.Open(t, dbtest.SessionConfig())
	createBusinessTable(t, pool)
	local, dir := openLocalAuditLog(t)
	runner := newAuditTxRunner(t, pool, local)
	auditor := newAuditor(t, db.NewOutbox())
	ctx := context.Background()

	recorded := []observability.AuditEvent{auditEvent("workspace.create"), auditEvent("workspace.start")}
	var businessTxID string
	err := runner.InTx(ctx, db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
		if _, err := tx.Exec(ctx, "INSERT INTO business (id) VALUES ('committed')"); err != nil {
			return err
		}
		for _, ev := range recorded {
			if err := auditor.Record(ctx, tx, ev); err != nil {
				return err
			}
		}
		return tx.QueryRow(ctx, "SELECT pg_current_xact_id()::text").Scan(&businessTxID)
	})
	if err != nil {
		t.Fatal(err)
	}
	rows := outboxRows(t, pool)
	if len(rows) != len(recorded) {
		t.Fatalf("%d outbox rows, want %d", len(rows), len(recorded))
	}
	mirrored := localAuditEvents(t, dir)
	for i, row := range rows {
		if row.id != recorded[i].ID || row.category != string(db.OutboxAudit) || row.name != observability.AuditEventRecorded || row.txid != businessTxID {
			t.Errorf("outbox row %+v, want event %s written by transaction %s", row, recorded[i].ID, businessTxID)
		}
		var message auditv1.AuditEvent
		if err := proto.Unmarshal(row.payload, &message); err != nil || message.GetId() != row.id {
			t.Errorf("payload of %s: id %q, %v", row.id, message.GetId(), err)
		}
		if _, ok := mirrored[row.id]; !ok {
			t.Errorf("committed event %s is not in the local audit log", row.id)
		}
	}

	rollback := errors.New("business rule violated")
	rolledBack := auditEvent("workspace.delete")
	err = runner.InTx(ctx, db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
		if err := auditor.Record(ctx, tx, rolledBack); err != nil {
			return err
		}
		return rollback
	})
	if !errors.Is(err, rollback) {
		t.Fatalf("rolled-back InTx = %v", err)
	}
	failing := newAuditor(t, failingOutbox{})
	err = runner.InTx(ctx, db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
		if _, err := tx.Exec(ctx, "INSERT INTO business (id) VALUES ('unaudited')"); err != nil {
			return err
		}
		return failing.Record(ctx, tx, auditEvent("workspace.stop"))
	})
	if err == nil {
		t.Fatal("a transaction whose audit event could not be written committed")
	}
	if n := countRows(t, pool, "SELECT count(*) FROM business WHERE id = 'unaudited'"); n != 0 {
		t.Fatalf("the unaudited business write committed (%d rows)", n)
	}
	if n := len(outboxRows(t, pool)); n != len(recorded) {
		t.Fatalf("%d outbox rows after the failed transactions, want %d", n, len(recorded))
	}
	if _, ok := localAuditEvents(t, dir)[rolledBack.ID]; ok {
		t.Fatal("a rolled-back event reached the local audit log")
	}
}

// Every GlobalScope query through db.Repository records audit.global_scope.used in its own transaction.
func TestScopeAuditHookAuditsGlobalScopeQueries(t *testing.T) {
	pool := dbtest.Open(t, dbtest.SessionConfig())
	createBusinessTable(t, pool)
	local, dir := openLocalAuditLog(t)
	runner := newAuditTxRunner(t, pool, local)
	hook, err := observability.NewScopeAuditHook(newAuditor(t, db.NewOutbox()))
	if err != nil {
		t.Fatal(err)
	}
	repository, err := db.NewRepository(runner, hook)
	if err != nil {
		t.Fatal(err)
	}
	actor := db.Actor{Type: db.ActorUser, ID: "01jbx5d5a0000000000000000u"}
	var queryTxID string
	err = repository.InTx(context.Background(), db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
		var n int
		if err := repository.QueryRow(ctx, tx, db.GlobalScope("platform audit query", actor),
			"SELECT count(*) FROM business WHERE {scope:team_id}").Scan(&n); err != nil {
			return err
		}
		return tx.QueryRow(ctx, "SELECT pg_current_xact_id()::text").Scan(&queryTxID)
	})
	if err != nil {
		t.Fatal(err)
	}
	rows := outboxRows(t, pool)
	if len(rows) != 1 || rows[0].txid != queryTxID {
		t.Fatalf("outbox rows %+v, want one written by the query's transaction %s", rows, queryTxID)
	}
	ev, ok := localAuditEvents(t, dir)[rows[0].id]
	if !ok || ev.Action != observability.GlobalScopeUsedAction || ev.Details["reason"] != "platform audit query" ||
		ev.Actor.Type != actor.Type || ev.Actor.ID != actor.ID {
		t.Fatalf("local copy %+v, %v", ev, ok)
	}
}
