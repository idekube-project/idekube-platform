package apiserver_test

import (
	"strings"
	"testing"

	"connectrpc.com/connect/v2"

	"github.com/idekube-project/idekube-platform/internal/apiserver"
	apitestv1 "github.com/idekube-project/idekube-platform/internal/apitest/gen/idekube/apitest/v1"
	"github.com/idekube-project/idekube-platform/internal/core/db"
	"github.com/idekube-project/idekube-platform/internal/core/observability"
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
