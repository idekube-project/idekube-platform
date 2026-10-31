package apiserver_test

import (
	"testing"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/idekube-project/idekube-platform/internal/apiserver"
	apitestv1 "github.com/idekube-project/idekube-platform/internal/apitest/gen/idekube/apitest/v1"
	"github.com/idekube-project/idekube-platform/internal/core/observability"
)

// INV-TEN-003, AC-TEN-005: an RPC on an existing resource is authorized and audited against the team stored with it,
// never the team the client names: an admin of team A cannot reach a team B example by sending team_id = A.
func TestStoredResourceDecidesTheTeam(t *testing.T) {
	e := newEnv(t)
	e.authorizer.allowedTeams = map[string]bool{teamA: true}
	e.start()
	_, err := e.exampleClient().UpdateExample(callContext(t.Context(), tokenAlice), &apitestv1.UpdateExampleRequest{ExampleId: "ex-2", DisplayName: "taken", TeamId: teamA})
	requireCode(t, err, connect.CodePermissionDenied, apiserver.ReasonPermissionDenied)
	if calls := e.authorizer.recorded(); len(calls) != 1 || calls[0].resource.TeamID != teamB || calls[0].resource.ID != "ex-2" {
		t.Errorf("authorizer calls = %+v, want example ex-2 in its stored team %s", calls, teamB)
	}
	audit, writes, _ := e.mem.snapshot()
	if len(writes) != 0 {
		t.Errorf("writes = %v, want none on another team's example", writes)
	}
	if denied := eventsWith(audit, observability.OutcomeDenied); len(denied) != 1 || denied[0].Resource.TeamID != teamB {
		t.Errorf("audit = %+v, want one DENIED event filed under %s", audit, teamB)
	}
}

func TestStoredResourceFailures(t *testing.T) {
	e := newEnv(t).start()
	t.Run("unknown resource", func(t *testing.T) {
		_, err := e.exampleClient().UpdateExample(callContext(t.Context(), tokenAlice), &apitestv1.UpdateExampleRequest{ExampleId: "ex-9"})
		requireCode(t, err, connect.CodeNotFound, apiserver.ReasonNotFound)
	})
	t.Run("no resource ID", func(t *testing.T) {
		_, err := e.exampleClient().UpdateExample(callContext(t.Context(), tokenAlice), &apitestv1.UpdateExampleRequest{TeamId: teamA})
		requireCode(t, err, connect.CodeInvalidArgument, apiserver.ReasonInvalidArgument)
	})
	if n := e.authorizer.callCount(); n != 0 || e.examples.executions.Load() != 0 {
		t.Errorf("authorizer calls %d, executions %d; want neither for an unresolved resource", n, e.examples.executions.Load())
	}
}

// A create or list RPC names the team it acts in; that team decides its authorization.
func TestTeamResourceTakesTheTeamFromTheRequest(t *testing.T) {
	e := newEnv(t)
	e.resources = map[protoreflect.Name]apiserver.ResourceResolver{"UpdateExample": apiserver.TeamResource("example", "team_id")}
	e.start()
	if _, err := e.exampleClient().UpdateExample(callContext(t.Context(), tokenAlice), &apitestv1.UpdateExampleRequest{ExampleId: "ex-2", TeamId: teamA}); err != nil {
		t.Fatalf("UpdateExample: %v", err)
	}
	if calls := e.authorizer.recorded(); len(calls) != 1 || calls[0].resource.TeamID != teamA || calls[0].resource.ID != "" {
		t.Errorf("authorizer calls = %+v, want team %s and no resource ID", calls, teamA)
	}
	_, err := e.exampleClient().UpdateExample(callContext(t.Context(), tokenAlice), &apitestv1.UpdateExampleRequest{ExampleId: "ex-2"})
	requireCode(t, err, connect.CodeInvalidArgument, apiserver.ReasonInvalidArgument)
}
