package apiserver_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"

	"github.com/idekube-project/idekube-platform/internal/apiserver"
	apitestv1 "github.com/idekube-project/idekube-platform/internal/apitest/gen/idekube/apitest/v1"
	"github.com/idekube-project/idekube-platform/internal/core/db"
	"github.com/idekube-project/idekube-platform/internal/core/iam"
	"github.com/idekube-project/idekube-platform/internal/core/observability"
	"github.com/idekube-project/idekube-platform/internal/gen/idekube"
)

func TestUnauthenticatedRequestsAreRejected(t *testing.T) {
	e := newEnv(t).start()
	for name, token := range map[string]string{"no credential": "", "unknown credential": "nobody", "agent credential on a user RPC": tokenAgent} {
		t.Run(name, func(t *testing.T) {
			_, err := e.exampleClient().UpdateExample(callContext(t.Context(), token), &apitestv1.UpdateExampleRequest{ExampleId: "ex-1"})
			requireCode(t, err, connect.CodeUnauthenticated, apiserver.ReasonUnauthenticated)
		})
	}
	if status, body := doREST(t, e, "PATCH", "/api/v1/examples/ex-1", "", `{"displayName":"x"}`); status != 401 || !strings.Contains(body, apiserver.ReasonUnauthenticated) {
		t.Errorf("REST without a credential = %d %s, want 401 UNAUTHENTICATED", status, body)
	}
	audit, writes, _ := e.mem.snapshot()
	if len(audit) != 0 || len(writes) != 0 || e.examples.executions.Load() != 0 {
		t.Errorf("unauthenticated requests left audit %v, writes %v, executions %d", audit, writes, e.examples.executions.Load())
	}
	if e.authorizer.callCount() != 0 {
		t.Errorf("the authorizer was consulted %d times for unauthenticated requests", e.authorizer.callCount())
	}
}

// NFR-SEC-003: authorization is default deny, every denial is audited with details.permission.
func TestPermissionDeniedIsAudited(t *testing.T) {
	e := newEnv(t)
	e.authorizer.allowedUsers = map[string]bool{users()[tokenAlice].ID: true}
	e.start()

	_, err := e.exampleClient().UpdateExample(callContext(t.Context(), tokenBob), &apitestv1.UpdateExampleRequest{ExampleId: "ex-1", TeamId: teamA})
	requireCode(t, err, connect.CodePermissionDenied, apiserver.ReasonPermissionDenied)

	audit, writes, _ := e.mem.snapshot()
	if len(writes) != 0 || e.examples.executions.Load() != 0 {
		t.Fatalf("a denied write ran: writes %v, executions %d", writes, e.examples.executions.Load())
	}
	denied := eventsWith(audit, observability.OutcomeDenied)
	if len(denied) != 1 || len(audit) != 1 {
		t.Fatalf("audit = %+v, want exactly one DENIED event", audit)
	}
	ev := denied[0]
	if ev.Details["permission"] != "example.update" || ev.Action != "example.update" || ev.Actor.ID != users()[tokenBob].ID || ev.Actor.Type != db.ActorUser {
		t.Errorf("DENIED event = %+v, want permission example.update by bob", ev)
	}
	if ev.Resource.Type != "example" || ev.Resource.ID != "ex-1" || ev.Resource.TeamID != teamA {
		t.Errorf("DENIED resource = %+v, want example ex-1 in %s", ev.Resource, teamA)
	}
	if via, ok := ev.Details["via"].(apiserver.Via); !ok || via.Kind != "base" {
		t.Errorf("DENIED details.via = %#v, want the authorizer's explanation", ev.Details["via"])
	}
}

func TestAllowedWriteCarriesResourceAndVia(t *testing.T) {
	e := newEnv(t).start()
	_, err := e.exampleClient().UpdateExample(callContext(t.Context(), tokenAlice), &apitestv1.UpdateExampleRequest{ExampleId: "ex-1", DisplayName: "renamed", TeamId: teamA})
	if err != nil {
		t.Fatalf("UpdateExample: %v", err)
	}
	calls := e.authorizer.recorded()
	if len(calls) != 1 || calls[0].permission != "example.update" || calls[0].resource.TeamID != teamA || calls[0].resource.ID != "ex-1" {
		t.Fatalf("authorizer calls = %+v, want example.update on ex-1 in %s", calls, teamA)
	}
	audit, _, _ := e.mem.snapshot()
	success := eventsWith(audit, observability.OutcomeSuccess)
	if len(success) != 1 {
		t.Fatalf("audit = %+v, want one SUCCESS event", audit)
	}
	if via, ok := success[0].Details["via"].(apiserver.Via); !ok || via.TeamID != teamA || success[0].Details["permission"] != "example.update" {
		t.Errorf("SUCCESS details = %#v, want permission and via of %s", success[0].Details, teamA)
	}
}

func TestMissingAuthorizerDenies(t *testing.T) {
	e := newEnv(t)
	e.deps.Authorizer = nil
	e.start()
	_, err := e.exampleClient().GetExample(callContext(t.Context(), tokenAlice), &apitestv1.GetExampleRequest{ExampleId: "ex-1"})
	requireCode(t, err, connect.CodePermissionDenied, apiserver.ReasonPermissionDenied)
	if audit, _, _ := e.mem.snapshot(); len(eventsWith(audit, observability.OutcomeDenied)) != 1 {
		t.Errorf("audit = %+v, want one DENIED event", audit)
	}
}

func TestMissingResolverIsUnauthenticated(t *testing.T) {
	e := newEnv(t)
	e.deps.Users = nil
	e.deps.ServicePrincipals = nil
	e.start()
	_, err := e.exampleClient().GetExample(callContext(t.Context(), tokenAlice), &apitestv1.GetExampleRequest{ExampleId: "ex-1"})
	requireCode(t, err, connect.CodeUnauthenticated, apiserver.ReasonUnauthenticated)
	_, err = e.agentClient().ReportExample(callContext(t.Context(), tokenAgent), &apitestv1.ReportExampleRequest{ShardId: shardA, ExampleId: "ex-1"})
	requireCode(t, err, connect.CodeUnauthenticated, apiserver.ReasonUnauthenticated)
}

// IMPLICIT permissions are held by every ACTIVE user without consulting the Authorizer, within PAT scopes.
func TestImplicitPermission(t *testing.T) {
	e := newEnv(t)
	e.authorizer.allowed = nil
	e.start()

	res, err := e.exampleClient().CreateExampleToken(callContext(t.Context(), tokenAlice), &apitestv1.CreateExampleTokenRequest{Name: "ci"})
	if err != nil {
		t.Fatalf("CreateExampleToken: %v", err)
	}
	if res.GetToken().GetId() != "ci" {
		t.Errorf("token = %v", res.GetToken())
	}
	if e.authorizer.callCount() != 0 {
		t.Errorf("the authorizer was consulted for an IMPLICIT permission")
	}

	_, err = e.exampleClient().CreateExampleToken(callContext(t.Context(), tokenSuspended), &apitestv1.CreateExampleTokenRequest{Name: "ci"})
	requireCode(t, err, connect.CodePermissionDenied, apiserver.ReasonUserSuspended)

	_, err = e.exampleClient().CreateExampleToken(callContext(t.Context(), tokenReadPAT), &apitestv1.CreateExampleTokenRequest{Name: "ci"})
	requireCode(t, err, connect.CodePermissionDenied, apiserver.ReasonScopeInsufficient)

	audit, _, _ := e.mem.snapshot()
	if got := len(eventsWith(audit, observability.OutcomeDenied)); got != 2 {
		t.Errorf("DENIED events = %d, want 2 (suspended user, PAT scope)", got)
	}
}

func TestPATScopesBoundEveryPermission(t *testing.T) {
	e := newEnv(t).start()
	if _, err := e.exampleClient().GetExample(callContext(t.Context(), tokenReadPAT), &apitestv1.GetExampleRequest{ExampleId: "ex-1"}); err != nil {
		t.Fatalf("GetExample within the PAT scope: %v", err)
	}
	_, err := e.exampleClient().UpdateExample(callContext(t.Context(), tokenReadPAT), &apitestv1.UpdateExampleRequest{ExampleId: "ex-1"})
	requireCode(t, err, connect.CodePermissionDenied, apiserver.ReasonScopeInsufficient)
}

// INV-IAM-006: a service-principal RPC accepts only its credential kind and is scoped to the credential's subjectRef.
func TestServicePrincipal(t *testing.T) {
	e := newEnv(t).start()
	client := e.agentClient()

	t.Run("user credential", func(t *testing.T) {
		_, err := client.ReportExample(callContext(t.Context(), tokenAlice), &apitestv1.ReportExampleRequest{ShardId: shardA, ExampleId: "ex-1"})
		requireCode(t, err, connect.CodeUnauthenticated, apiserver.ReasonUnauthenticated)
	})
	t.Run("other subject", func(t *testing.T) {
		_, err := client.ReportExample(callContext(t.Context(), tokenAgent), &apitestv1.ReportExampleRequest{ShardId: "shard-b", ExampleId: "ex-2"})
		requireCode(t, err, connect.CodePermissionDenied, apiserver.ReasonShardMismatch)
	})
	t.Run("own subject", func(t *testing.T) {
		if _, err := client.ReportExample(callContext(t.Context(), tokenAgent), &apitestv1.ReportExampleRequest{ShardId: shardA, ExampleId: "ex-3"}); err != nil {
			t.Fatalf("ReportExample: %v", err)
		}
	})

	audit, writes, _ := e.mem.snapshot()
	if len(writes) != 1 || writes[0] != "ex-3=reported" {
		t.Errorf("writes = %v, want only the own-subject report", writes)
	}
	denied, success := eventsWith(audit, observability.OutcomeDenied), eventsWith(audit, observability.OutcomeSuccess)
	if len(denied) != 1 || denied[0].Details["reason"] != apiserver.ReasonShardMismatch || denied[0].Actor.Type != db.ActorService {
		t.Errorf("DENIED events = %+v, want the SHARD_MISMATCH by the agent", denied)
	}
	if len(success) != 1 || success[0].Details["principal"] != "AGENT" || success[0].Action != "example.report" {
		t.Errorf("SUCCESS events = %+v, want the report with details.principal AGENT", success)
	}
	if e.authorizer.callCount() != 0 {
		t.Errorf("the user authorizer was consulted for a service-principal RPC")
	}
}

func TestRequireSubjectOutsideServicePrincipal(t *testing.T) {
	err := apiserver.RequireSubject(t.Context(), shardA)
	requireCode(t, err, connect.CodePermissionDenied, apiserver.ReasonPermissionDenied)
}

// fixedResolver resolves every request to one principal, or fails with err.
type fixedResolver struct {
	principal iam.Principal
	err       error
}

func (r fixedResolver) Resolve(context.Context, *http.Request) (iam.Principal, error) {
	return r.principal, r.err
}

// AC-IAM-005: a restricted credential holds only its scopes, so a PAT whose scopes were never loaded holds nothing,
// not even IMPLICIT permissions.
func TestCredentialWithoutScopesHoldsNoPermission(t *testing.T) {
	e := newEnv(t)
	e.deps.Users = fixedResolver{principal: iam.Principal{Type: iam.PrincipalUser, ID: users()[tokenAlice].ID, Status: iam.UserStatusActive}}
	e.start()
	_, err := e.exampleClient().GetExample(callContext(t.Context(), ""), &apitestv1.GetExampleRequest{ExampleId: "ex-1"})
	requireCode(t, err, connect.CodePermissionDenied, apiserver.ReasonScopeInsufficient)
	_, err = e.exampleClient().CreateExampleToken(callContext(t.Context(), ""), &apitestv1.CreateExampleTokenRequest{Name: "ci"})
	requireCode(t, err, connect.CodePermissionDenied, apiserver.ReasonScopeInsufficient)
	if e.authorizer.callCount() != 0 || e.examples.executions.Load() != 0 {
		t.Errorf("a credential without scopes reached the authorizer or a handler")
	}
}

// A resolver that returns a contradictory principal is a server bug: the RPC fails as internal instead of guessing.
func TestContradictoryPrincipalsAreInternalErrors(t *testing.T) {
	alice := users()[tokenAlice]
	userWithKind := alice
	userWithKind.Kind = idekube.Principal_AGENT
	scopedSession := alice
	scopedSession.Scopes = []string{"example.read"}
	for name, principal := range map[string]iam.Principal{"user with a service principal kind": userWithKind, "unrestricted and scoped": scopedSession} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.deps.Users = fixedResolver{principal: principal}
			e.start()
			_, err := e.exampleClient().GetExample(callContext(t.Context(), ""), &apitestv1.GetExampleRequest{ExampleId: "ex-1"})
			requireCode(t, err, connect.CodeInternal, apiserver.ReasonInternal)
		})
	}
}

// NFR-SEC-003: every RPC that fails after its principal is known leaves an audit event, also when it fails before
// authorization completes; a request whose principal could not be resolved leaves none, because it has no actor.
func TestFailuresBeforeAuthorizationAreAudited(t *testing.T) {
	agentWithoutSubject := agents()[tokenAgent]
	agentWithoutSubject.SubjectRef = ""
	tests := []struct {
		name    string
		prepare func(e *env)
		call    func(t *testing.T, e *env) error
		code    connect.Code
		audited bool
	}{
		{name: "authorizer failure", prepare: func(e *env) { e.authorizer.err = errors.New("role cache unavailable") }, call: updateExample("ex-1"), code: connect.CodeInternal, audited: true},
		{name: "resource lookup failure", call: updateExample("ex-9"), code: connect.CodeNotFound, audited: true},
		{name: "unreadable request", call: func(t *testing.T, e *env) error {
			_, body := doREST(t, e, "POST", "/api/idekube.apitest.v1.ExampleService/UpdateExample", tokenAlice, `{"exampleId":`)
			var decoded struct {
				Code connect.Code `json:"code"`
			}
			if err := json.Unmarshal([]byte(body), &decoded); err != nil {
				return fmt.Errorf("decode error body %q: %w", body, err)
			}
			return connect.NewError(decoded.Code, body)
		}, code: connect.CodeInvalidArgument, audited: true},
		{name: "service principal without subject", prepare: func(e *env) {
			e.deps.ServicePrincipals[idekube.Principal_AGENT] = fixedResolver{principal: agentWithoutSubject}
		}, call: func(t *testing.T, e *env) error {
			_, err := e.agentClient().ReportExample(callContext(t.Context(), ""), &apitestv1.ReportExampleRequest{ShardId: shardA, ExampleId: "ex-1"})
			return err
		}, code: connect.CodeInternal, audited: true},
		{name: "principal resolver failure", prepare: func(e *env) { e.deps.Users = fixedResolver{err: errors.New("session store unavailable")} }, call: updateExample("ex-1"), code: connect.CodeInternal},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t)
			if tt.prepare != nil {
				tt.prepare(e)
			}
			e.start()
			if got := connect.CodeOf(tt.call(t, e)); got != tt.code {
				t.Fatalf("code = %v, want %v", got, tt.code)
			}
			audit, writes, _ := e.mem.snapshot()
			if len(writes) != 0 || e.examples.executions.Load() != 0 {
				t.Errorf("writes %v, executions %d; want none", writes, e.examples.executions.Load())
			}
			failures := eventsWith(audit, observability.OutcomeFailure)
			if !tt.audited {
				if len(audit) != 0 {
					t.Errorf("audit = %+v, want none without a principal", audit)
				}
				return
			}
			if len(failures) != 1 || len(audit) != 1 || failures[0].Details["code"] != tt.code.String() {
				t.Errorf("audit = %+v, want one FAILURE event with code %v", audit, tt.code)
			}
		})
	}
}

func updateExample(exampleID string) func(t *testing.T, e *env) error {
	return func(t *testing.T, e *env) error {
		_, err := e.exampleClient().UpdateExample(callContext(t.Context(), tokenAlice), &apitestv1.UpdateExampleRequest{ExampleId: exampleID, DisplayName: "renamed"})
		return err
	}
}
