package apiserver_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"

	"connectrpc.com/connect/v2"

	"github.com/idekube-project/idekube-platform/internal/apiserver"
	apitestv1 "github.com/idekube-project/idekube-platform/internal/apitest/gen/idekube/apitest/v1"
	"github.com/idekube-project/idekube-platform/internal/core/db"
	"github.com/idekube-project/idekube-platform/internal/core/observability"
)

// INV-OBS-001: a committed write carries its SUCCESS audit event in the same transaction.
func TestWriteCommitsBusinessWriteWithAuditEvent(t *testing.T) {
	e := newEnv(t)
	committed := recordCommitted(e)
	e.start()
	res, err := e.exampleClient().UpdateExample(callContext(t.Context(), tokenAlice), &apitestv1.UpdateExampleRequest{ExampleId: "ex-1", DisplayName: "renamed", TeamId: teamA})
	if err != nil {
		t.Fatalf("UpdateExample: %v", err)
	}
	if res.GetExample().GetDisplayName() != "renamed" {
		t.Errorf("response = %v", res)
	}
	audit, writes, commits := e.mem.snapshot()
	if len(writes) != 1 || len(audit) != 1 || audit[0].Outcome != observability.OutcomeSuccess || commits != 1 {
		t.Fatalf("writes %v, audit %+v, commits %d: want the write and its SUCCESS event in one commit", writes, audit, commits)
	}
	ev := audit[0]
	if ev.Action != "example.update" || ev.Resource.ID != "ex-1" || ev.RequestID == "" || ev.Actor.IP == "" {
		t.Errorf("SUCCESS event = %+v, want action, resource, request ID, and client IP", ev)
	}
	if got := committed(); len(got) != 1 || got[0].ID != ev.ID {
		t.Errorf("AuditCommitted received %+v, want the committed SUCCESS event", got)
	}
}

// recordCommitted collects the events the server hands to Dependencies.AuditCommitted.
func recordCommitted(e *env) func() []observability.AuditEvent {
	var mu sync.Mutex
	var events []observability.AuditEvent
	e.deps.AuditCommitted = func(_ context.Context, ev observability.AuditEvent) {
		mu.Lock()
		defer mu.Unlock()
		events = append(events, ev)
	}
	return func() []observability.AuditEvent {
		mu.Lock()
		defer mu.Unlock()
		return append([]observability.AuditEvent(nil), events...)
	}
}

// INV-OBS-001 fail-closed: when the audit event cannot be recorded, the business write rolls back and the RPC fails.
func TestAuditFailureRollsBackTheWrite(t *testing.T) {
	e := newEnv(t)
	e.auditor.failOutcome.Store(observability.OutcomeSuccess)
	committed := recordCommitted(e)
	e.start()

	_, err := e.exampleClient().UpdateExample(callContext(t.Context(), tokenAlice), &apitestv1.UpdateExampleRequest{ExampleId: "ex-1", DisplayName: "renamed"})
	requireCode(t, err, connect.CodeInternal, apiserver.ReasonInternal)
	if strings.Contains(err.Error(), "injected") {
		t.Errorf("client error %q leaks the internal cause", err)
	}
	audit, writes, _ := e.mem.snapshot()
	if len(writes) != 0 {
		t.Fatalf("writes = %v, want the business write rolled back", writes)
	}
	if len(audit) != 1 || audit[0].Outcome != observability.OutcomeFailure {
		t.Errorf("audit = %+v, want only the FAILURE event of the failed RPC", audit)
	}
	if got := committed(); len(got) != 1 || got[0].Outcome != observability.OutcomeFailure {
		t.Errorf("AuditCommitted received %+v, want only the FAILURE event", got)
	}
	if !strings.Contains(e.logs.String(), "injected audit failure") {
		t.Errorf("log does not record the internal cause:\n%s", e.logs)
	}
}

// A commit whose outcome is unknown may have committed the write with its SUCCESS event: the client gets the retryable
// UNAVAILABLE, the server logs the event ID to check, and no FAILURE event contradicts a SUCCESS event that may exist.
func TestUnknownCommitOutcome(t *testing.T) {
	e := newEnv(t)
	e.mem.commitErr = fmt.Errorf("db: commit: %w: %w", db.ErrCommitOutcomeUnknown, io.ErrUnexpectedEOF)
	committed := recordCommitted(e)
	e.start()
	_, err := e.exampleClient().UpdateExample(callContext(t.Context(), tokenAlice), &apitestv1.UpdateExampleRequest{ExampleId: "ex-1", DisplayName: "renamed"})
	requireCode(t, err, connect.CodeUnavailable, apiserver.ReasonUnavailable)
	audit, _, _ := e.mem.snapshot()
	success := eventsWith(audit, observability.OutcomeSuccess)
	if len(success) != 1 || len(audit) != 1 {
		t.Fatalf("audit = %+v, want only the SUCCESS event that went into the unknown commit", audit)
	}
	if got := committed(); len(got) != 0 {
		t.Errorf("AuditCommitted received %+v for a commit of unknown outcome", got)
	}
	var logged bool
	for _, record := range logRecords(t, e.logs.String()) {
		if record["level"] == "ERROR" && record["audit_event_id"] == success[0].ID && strings.Contains(fmt.Sprint(record[observability.FieldError]), "commit outcome unknown") {
			logged = true
		}
	}
	if !logged {
		t.Errorf("no error log with the event ID of the unknown commit:\n%s", e.logs)
	}
}

func TestFailingHandlerRecordsFailureSeparately(t *testing.T) {
	e := newEnv(t).start()
	_, err := e.exampleClient().UpdateExample(callContext(t.Context(), tokenAlice), &apitestv1.UpdateExampleRequest{ExampleId: "ex-1", DisplayName: displayNameFailAfterWrite})
	requireCode(t, err, connect.CodeFailedPrecondition, "EXAMPLE_NOT_READY")

	audit, writes, commits := e.mem.snapshot()
	if len(writes) != 0 {
		t.Fatalf("writes = %v, want the handler's write rolled back", writes)
	}
	if len(audit) != 1 || commits != 1 {
		t.Fatalf("audit %+v in %d commits, want one FAILURE event in its own transaction", audit, commits)
	}
	ev := audit[0]
	if ev.Outcome != observability.OutcomeFailure || ev.Details["reason"] != "EXAMPLE_NOT_READY" || ev.Details["code"] != connect.CodeFailedPrecondition.String() {
		t.Errorf("FAILURE event = %+v, want the code and reason of the error", ev)
	}
}

// A joined function whose error the handler swallowed still rolls the RPC back, as its own transaction would have.
func TestSwallowedJoinedFailureRollsBack(t *testing.T) {
	e := newEnv(t)
	e.exampleImpl = &swallowingHandler{exampleHandler: e.examples}
	e.start()
	_, err := e.exampleClient().UpdateExample(callContext(t.Context(), tokenAlice), &apitestv1.UpdateExampleRequest{ExampleId: "ex-1", DisplayName: "renamed"})
	requireCode(t, err, connect.CodeFailedPrecondition, "JOINED_FAILURE")
	if audit, writes, _ := e.mem.snapshot(); len(writes) != 0 || len(eventsWith(audit, observability.OutcomeSuccess)) != 0 {
		t.Errorf("writes %v, audit %+v: want nothing committed", writes, audit)
	}
}

type swallowingHandler struct {
	*exampleHandler
}

func (h *swallowingHandler) UpdateExample(ctx context.Context, req *apitestv1.UpdateExampleRequest) (*apitestv1.UpdateExampleResponse, error) {
	err := h.runner.InTx(ctx, db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
		if err := writeExample(ctx, tx, req.GetExampleId(), req.GetDisplayName()); err != nil {
			return err
		}
		return apiserver.NewError(connect.CodeFailedPrecondition, "JOINED_FAILURE", "joined failure", nil)
	})
	if err == nil {
		return nil, errors.New("the joined function did not fail")
	}
	return &apitestv1.UpdateExampleResponse{Example: &apitestv1.Example{Id: req.GetExampleId()}}, nil
}

func TestReadsWriteNothing(t *testing.T) {
	e := newEnv(t).start()
	for _, client := range []string{"connect", "rest"} {
		t.Run(client, func(t *testing.T) {
			if client == "connect" {
				if _, err := e.exampleClient().GetExample(callContext(t.Context(), tokenAlice), &apitestv1.GetExampleRequest{ExampleId: "ex-1"}); err != nil {
					t.Fatalf("GetExample: %v", err)
				}
				return
			}
			status, body := doREST(t, e, "GET", "/api/v1/examples/ex-1", tokenAlice, "")
			if status != 200 || !strings.Contains(body, `"ex-1"`) {
				t.Fatalf("GET = %d %s", status, body)
			}
		})
	}
	audit, writes, commits := e.mem.snapshot()
	if len(audit) != 0 || len(writes) != 0 || commits != 0 {
		t.Errorf("reads left audit %+v, writes %v, %d commits", audit, writes, commits)
	}
}

func TestReadDenialIsAudited(t *testing.T) {
	e := newEnv(t)
	e.authorizer.allowed = map[string]bool{}
	e.start()
	status, body := doREST(t, e, "GET", "/api/v1/examples/ex-1", tokenAlice, "")
	if status != 403 || !strings.Contains(body, apiserver.ReasonPermissionDenied) {
		t.Fatalf("GET = %d %s, want 403 PERMISSION_DENIED", status, body)
	}
	audit, _, _ := e.mem.snapshot()
	if denied := eventsWith(audit, observability.OutcomeDenied); len(denied) != 1 || denied[0].Details["permission"] != "example.read" || denied[0].Action != "example.getexample" {
		t.Errorf("audit = %+v, want one DENIED example.read event with the derived action", audit)
	}
}

// Secret request fields never reach audit details or logs.
func TestSecretRequestFieldsStayOutOfAuditAndLogs(t *testing.T) {
	const secret = "s3cr3t-access-token-value"
	e := newEnv(t)
	e.examples.logLine = "update example"
	e.start()
	if _, err := e.exampleClient().UpdateExample(callContext(t.Context(), tokenAlice), &apitestv1.UpdateExampleRequest{ExampleId: "ex-1", DisplayName: "renamed", AccessToken: secret}); err != nil {
		t.Fatalf("UpdateExample: %v", err)
	}
	e.auditor.failOutcome.Store(observability.OutcomeSuccess)
	if _, err := e.exampleClient().UpdateExample(callContext(t.Context(), tokenAlice), &apitestv1.UpdateExampleRequest{ExampleId: "ex-1", AccessToken: secret}); err == nil {
		t.Fatal("UpdateExample with a failing auditor succeeded")
	}
	audit, _, _ := e.mem.snapshot()
	for _, ev := range audit {
		encoded, err := ev.MarshalJSON()
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(encoded), secret) {
			t.Errorf("audit event leaks the secret: %s", encoded)
		}
	}
	if strings.Contains(e.logs.String(), secret) {
		t.Errorf("log leaks the secret:\n%s", e.logs)
	}
}
