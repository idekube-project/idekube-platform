package apiserver_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/proto"

	"github.com/idekube-project/idekube-platform/internal/apiserver"
	apitestv1 "github.com/idekube-project/idekube-platform/internal/apitest/gen/idekube/apitest/v1"
	"github.com/idekube-project/idekube-platform/internal/core/db"
	"github.com/idekube-project/idekube-platform/internal/core/db/dbtest"
	"github.com/idekube-project/idekube-platform/internal/core/observability"
)

// pgAuditor stands in for the outbox writer: it inserts the event in the RPC's transaction.
type pgAuditor struct {
	failOutcome observability.Outcome
}

func (a *pgAuditor) Record(ctx context.Context, tx db.Tx, ev observability.AuditEvent) error {
	if err := ev.Validate(); err != nil {
		return err
	}
	if ev.Outcome == a.failOutcome {
		return errors.New("injected audit failure")
	}
	_, err := tx.Exec(ctx, `INSERT INTO apiserver_test_audit (id, action, outcome, request_id) VALUES ($1, $2, $3, $4)`,
		ev.ID, ev.Action, string(ev.Outcome), ev.RequestID)
	return err
}

func newDBEnv(t *testing.T) (*env, *db.DB) {
	t.Helper()
	pool := dbtest.Open(t, dbtest.SessionConfig())
	err := pool.InTx(t.Context(), db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
		_, err := tx.Exec(ctx, `
			CREATE TABLE apiserver_test_examples (example_id text PRIMARY KEY, display_name text NOT NULL);
			CREATE TABLE apiserver_test_audit (id text PRIMARY KEY, action text NOT NULL, outcome text NOT NULL, request_id text NOT NULL)`)
		return err
	})
	if err != nil {
		t.Fatalf("create test tables: %v", err)
	}
	store, err := db.NewIdempotencyStore(db.IdempotencyConfig{TTL: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	e := newEnv(t)
	e.useRunner(pool, store)
	e.deps.Auditor = &pgAuditor{}
	return e, pool
}

func countRows(t *testing.T, pool *db.DB, sql string, args ...any) int {
	t.Helper()
	var n int
	err := pool.InTx(t.Context(), db.TxOptions{ReadOnly: true}, func(ctx context.Context, tx db.Tx) error {
		return tx.QueryRow(ctx, sql, args...).Scan(&n)
	})
	if err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return n
}

func auditRows(t *testing.T, pool *db.DB, outcome observability.Outcome) int {
	t.Helper()
	return countRows(t, pool, `SELECT count(*) FROM apiserver_test_audit WHERE outcome = $1`, string(outcome))
}

// INV-OBS-001 against PostgreSQL: the business write and its SUCCESS event commit together, and a failed audit write
// or handler rolls the business write back while the FAILURE event commits on its own.
func TestDBWriteTransaction(t *testing.T) {
	t.Run("commit", func(t *testing.T) {
		e, pool := newDBEnv(t)
		e.start()
		if _, err := e.exampleClient().UpdateExample(callContext(t.Context(), tokenAlice), &apitestv1.UpdateExampleRequest{ExampleId: "ex-1", DisplayName: "renamed"}); err != nil {
			t.Fatalf("UpdateExample: %v", err)
		}
		if countRows(t, pool, `SELECT count(*) FROM apiserver_test_examples WHERE display_name = 'renamed'`) != 1 || auditRows(t, pool, observability.OutcomeSuccess) != 1 {
			t.Error("want the example row and one SUCCESS event")
		}
	})
	t.Run("audit failure", func(t *testing.T) {
		e, pool := newDBEnv(t)
		e.deps.Auditor = &pgAuditor{failOutcome: observability.OutcomeSuccess}
		e.start()
		_, err := e.exampleClient().UpdateExample(callContext(t.Context(), tokenAlice), &apitestv1.UpdateExampleRequest{ExampleId: "ex-1", DisplayName: "renamed"})
		requireCode(t, err, connect.CodeInternal, apiserver.ReasonInternal)
		if n := countRows(t, pool, `SELECT count(*) FROM apiserver_test_examples`); n != 0 {
			t.Errorf("%d example rows committed without their audit event", n)
		}
		if auditRows(t, pool, observability.OutcomeFailure) != 1 {
			t.Error("want one FAILURE event")
		}
	})
	t.Run("handler failure", func(t *testing.T) {
		e, pool := newDBEnv(t)
		e.start()
		_, err := e.exampleClient().UpdateExample(callContext(t.Context(), tokenAlice), &apitestv1.UpdateExampleRequest{ExampleId: "ex-1", DisplayName: displayNameFailAfterWrite})
		requireCode(t, err, connect.CodeFailedPrecondition, "EXAMPLE_NOT_READY")
		if n := countRows(t, pool, `SELECT count(*) FROM apiserver_test_examples`); n != 0 {
			t.Errorf("%d example rows committed by a failed RPC", n)
		}
		if auditRows(t, pool, observability.OutcomeFailure) != 1 || auditRows(t, pool, observability.OutcomeSuccess) != 0 {
			t.Error("want only one FAILURE event")
		}
	})
	t.Run("read", func(t *testing.T) {
		e, pool := newDBEnv(t)
		e.start()
		if _, err := e.exampleClient().GetExample(callContext(t.Context(), tokenAlice), &apitestv1.GetExampleRequest{ExampleId: "ex-1"}); err != nil {
			t.Fatalf("GetExample: %v", err)
		}
		if n := countRows(t, pool, `SELECT count(*) FROM apiserver_test_audit`) + countRows(t, pool, `SELECT count(*) FROM idempotency_keys`); n != 0 {
			t.Errorf("a read wrote %d rows", n)
		}
	})
}

func TestDBIdempotency(t *testing.T) {
	t.Run("replay", func(t *testing.T) {
		e, pool := newDBEnv(t)
		e.start()
		req := &apitestv1.UpdateExampleRequest{ExampleId: "ex-1", DisplayName: "renamed"}
		first, err := e.exampleClient().UpdateExample(callContext(t.Context(), tokenAlice, apiserver.HeaderIdempotencyKey, "key-1"), req)
		if err != nil {
			t.Fatalf("UpdateExample: %v", err)
		}
		replayed, err := e.exampleClient().UpdateExample(callContext(t.Context(), tokenAlice, apiserver.HeaderIdempotencyKey, "key-1"), req)
		if err != nil || !proto.Equal(first, replayed) {
			t.Fatalf("replay = %v, %v; want %v", replayed, err, first)
		}
		if e.examples.executions.Load() != 1 || auditRows(t, pool, observability.OutcomeSuccess) != 1 {
			t.Errorf("executions %d, SUCCESS events %d; want one of each", e.examples.executions.Load(), auditRows(t, pool, observability.OutcomeSuccess))
		}
		_, err = e.exampleClient().UpdateExample(callContext(t.Context(), tokenAlice, apiserver.HeaderIdempotencyKey, "key-1"), &apitestv1.UpdateExampleRequest{ExampleId: "ex-1", DisplayName: "other"})
		requireCode(t, err, connect.CodeAlreadyExists, apiserver.ReasonIdempotencyKeyReused)
	})
	t.Run("concurrent requests with one key run once", func(t *testing.T) {
		e, pool := newDBEnv(t)
		e.start()
		const callers = 8
		req := &apitestv1.UpdateExampleRequest{ExampleId: "ex-1", DisplayName: "renamed"}
		responses := make([]*apitestv1.UpdateExampleResponse, callers)
		errs := make([]error, callers)
		var wg sync.WaitGroup
		for i := range callers {
			wg.Go(func() {
				responses[i], errs[i] = e.exampleClient().UpdateExample(callContext(t.Context(), tokenAlice, apiserver.HeaderIdempotencyKey, "key-1"), req)
			})
		}
		wg.Wait()
		for i := range callers {
			if errs[i] != nil || !proto.Equal(responses[i], responses[0]) {
				t.Errorf("caller %d: %v, %v", i, responses[i], errs[i])
			}
		}
		if e.examples.executions.Load() != 1 || auditRows(t, pool, observability.OutcomeSuccess) != 1 {
			t.Errorf("executions %d, SUCCESS events %d; want one of each", e.examples.executions.Load(), auditRows(t, pool, observability.OutcomeSuccess))
		}
	})
	// INV-IAM-004: idempotency_keys.response never holds a response that can carry a secret.
	t.Run("secret response", func(t *testing.T) {
		e, pool := newDBEnv(t)
		e.start()
		req := &apitestv1.CreateExampleTokenRequest{Name: "ci"}
		first, err := e.exampleClient().CreateExampleToken(callContext(t.Context(), tokenAlice, apiserver.HeaderIdempotencyKey, "key-1"), req)
		if err != nil || first.GetToken().GetValue() == "" {
			t.Fatalf("CreateExampleToken = %v, %v", first, err)
		}
		_, err = e.exampleClient().CreateExampleToken(callContext(t.Context(), tokenAlice, apiserver.HeaderIdempotencyKey, "key-1"), req)
		requireCode(t, err, connect.CodeFailedPrecondition, apiserver.ReasonIdempotencyResponseNotStored)
		if n := countRows(t, pool, `SELECT count(*) FROM idempotency_keys WHERE key = 'key-1' AND completed AND length(response) = 0`); n != 1 {
			t.Errorf("want the record completed with an empty response, found %d", n)
		}
		if e.examples.executions.Load() != 1 {
			t.Errorf("handler ran %d times, want once", e.examples.executions.Load())
		}
	})
}
