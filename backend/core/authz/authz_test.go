package authz

import (
	"net/http"
	"slices"
	"testing"

	"github.com/google/uuid"
)

func TestMayAccessRouteMaintainScopes(t *testing.T) {
	t.Parallel()
	id := uuid.New()

	makeScoped := func(perms, scopes []string) *Principal {
		p := &Principal{
			ID:          id,
			Username:    "op",
			Roles:       []string{"operator"},
			permissions: map[string]bool{},
		}
		for _, perm := range perms {
			p.permissions[perm] = true
		}
		return p.WithToken("idk_test", scopes)
	}

	wsMaintain := makeScoped(
		[]string{"workspace:read", "workspace:maintain"},
		[]string{"workspace:maintain"},
	)
	for _, tc := range []struct {
		method string
		path   string
		want   bool
	}{
		// Allowed read & operational lifecycle routes on workspaces and clusters.
		{http.MethodGet, "/v1/workers/locations", true},
		{http.MethodGet, "/v1/workspaces", true},
		{http.MethodGet, "/v1/workspaces/{workspace_id}", true},
		{http.MethodGet, "/v1/workspaces/{workspace_id}/usage", true},
		{http.MethodGet, "/v1/workspaces/{workspace_id}/network", true},
		{http.MethodGet, "/v1/workspaces/{workspace_id}/git/repositories", true},
		{http.MethodPost, "/v1/workspaces/batch", true},
		{http.MethodPost, "/v1/workspaces/{workspace_id}/start", true},
		{http.MethodPost, "/v1/workspaces/{workspace_id}/stop", true},
		{http.MethodDelete, "/v1/workspaces/{workspace_id}", true},
		{http.MethodGet, "/v1/clusters", true},
		{http.MethodGet, "/v1/clusters/{cluster_id}", true},
		{http.MethodGet, "/v1/clusters/{cluster_id}/network", true},
		{http.MethodPost, "/v1/clusters/{cluster_id}/start", true},
		{http.MethodPost, "/v1/clusters/{cluster_id}/stop", true},
		{http.MethodDelete, "/v1/clusters/{cluster_id}", true},
		{http.MethodGet, "/v1/teams/{team_id}/idle", true},

		// Plugin routes declare scopes via api.Scoped and are not hardcoded in MayAccessRoute.
		{http.MethodGet, "/v1/canvas/activities/{id}", false},
		{http.MethodPost, "/v1/canvas/activities/{id}/workspace", false},
		{http.MethodGet, "/v1/git/accounts", false},

		// Explicitly denied: session, sidecar token, variables, config mutation, mounts, network write, git repos, cross-resource.
		{http.MethodPost, "/v1/workspaces", false},
		{http.MethodPatch, "/v1/workspaces/{workspace_id}", false},
		{http.MethodPost, "/v1/workspaces/{workspace_id}/session", false},
		{http.MethodPost, "/v1/workspaces/{workspace_id}/token", false},
		{http.MethodPut, "/v1/workspaces/{workspace_id}/mounts", false},
		{http.MethodGet, "/v1/workspaces/{workspace_id}/variables", false},
		{http.MethodPut, "/v1/workspaces/{workspace_id}/variables/{name}", false},
		{http.MethodDelete, "/v1/workspaces/{workspace_id}/variables/{name}", false},
		{http.MethodPut, "/v1/workspaces/{workspace_id}/network", false},
		{http.MethodPut, "/v1/workspaces/{workspace_id}/git/repositories", false},
		{http.MethodDelete, "/v1/workspaces/batch", false},
		{http.MethodPost, "/v1/clusters", false},
		{http.MethodPatch, "/v1/clusters/{cluster_id}", false},
		{http.MethodGet, "/v1/clusters/{cluster_id}/variables", false},
		{http.MethodPut, "/v1/clusters/{cluster_id}/variables/{name}", false},
		{http.MethodDelete, "/v1/clusters/{cluster_id}/variables/{name}", false},
		{http.MethodPut, "/v1/clusters/{cluster_id}/network", false},
		{http.MethodPost, "/v1/templates/{template_id}/require", false},
		{http.MethodPut, "/v1/teams/{team_id}/idle", false},
		{http.MethodGet, "/v1/volumes", false},
		{http.MethodPost, "/v1/volumes/{volume_id}/archive", false},
		{http.MethodDelete, "/v1/volumes/{volume_id}", false},
	} {
		if got := wsMaintain.MayAccessRoute(tc.method, tc.path, ""); got != tc.want {
			t.Errorf("workspace:maintain %s %s = %v, want %v", tc.method, tc.path, got, tc.want)
		}
	}

	volMaintain := makeScoped(
		[]string{"storage:read", "storage:maintain"},
		[]string{"storage:maintain"},
	)
	for _, tc := range []struct {
		method string
		path   string
		want   bool
	}{
		// Allowed read & operational lifecycle routes on volumes.
		{http.MethodGet, "/v1/workers/locations", true},
		{http.MethodGet, "/v1/volumes", true},
		{http.MethodGet, "/v1/volumes/{volume_id}", true},
		{http.MethodPost, "/v1/volumes/batch", true},
		{http.MethodPost, "/v1/volumes/{volume_id}/archive", true},
		{http.MethodPost, "/v1/volumes/{volume_id}/restore", true},
		{http.MethodPost, "/v1/volumes/{volume_id}/archive/cancel", true},
		{http.MethodDelete, "/v1/volumes/{volume_id}", true},

		// Explicitly denied: create, resize/rename, clone, recreate, shares, workspaces.
		{http.MethodPost, "/v1/volumes", false},
		{http.MethodPatch, "/v1/volumes/{volume_id}", false},
		{http.MethodPost, "/v1/volumes/{volume_id}/clone", false},
		{http.MethodPost, "/v1/volumes/{volume_id}/recreate", false},
		{http.MethodPut, "/v1/volumes/{volume_id}/shares/{team_id}", false},
		{http.MethodDelete, "/v1/volumes/{volume_id}/shares/{team_id}", false},
		{http.MethodDelete, "/v1/volumes/batch", false},
		{http.MethodGet, "/v1/workspaces", false},
		{http.MethodPost, "/v1/workspaces/{workspace_id}/stop", false},
	} {
		if got := volMaintain.MayAccessRoute(tc.method, tc.path, ""); got != tc.want {
			t.Errorf("storage:maintain %s %s = %v, want %v", tc.method, tc.path, got, tc.want)
		}
	}

	// workspace:manage and storage:manage retain full access on scoped tokens.
	wsManage := makeScoped([]string{"workspace:manage"}, []string{"workspace:manage"})
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodPost, "/v1/workspaces/{workspace_id}/session"},
		{http.MethodPost, "/v1/workspaces/{workspace_id}/token"},
		{http.MethodGet, "/v1/workspaces/{workspace_id}/variables"},
		{http.MethodPatch, "/v1/workspaces/{workspace_id}"},
		{http.MethodPut, "/v1/workspaces/{workspace_id}/mounts"},
	} {
		if !wsManage.MayAccessRoute(tc.method, tc.path, "") {
			t.Errorf("workspace:manage denied on %s %s", tc.method, tc.path)
		}
	}

	volManage := makeScoped([]string{"storage:manage"}, []string{"storage:manage"})
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodPost, "/v1/volumes/{volume_id}/clone"},
		{http.MethodPut, "/v1/volumes/{volume_id}/shares/{team_id}"},
		{http.MethodPatch, "/v1/volumes/{volume_id}"},
	} {
		if !volManage.MayAccessRoute(tc.method, tc.path, "") {
			t.Errorf("storage:manage denied on %s %s", tc.method, tc.path)
		}
	}
}

func TestMayAccessRouteBillingScopedTokens(t *testing.T) {
	t.Parallel()
	Declare(
		Permission{Name: "billing:read"},
		Permission{Name: "billing:credit"},
		Permission{Name: "billing:quota"},
		Permission{Name: "billing:manage"},
		Permission{Name: "team:read"},
		Permission{Name: "team:manage"},
	)

	makeScoped := func(scopes ...string) *Principal {
		base := NewPrincipal(uuid.New(), "tester", []string{SuperAdmin}, nil)
		return base.WithToken("idk_test", scopes)
	}

	cases := []struct {
		name   string
		scopes []string
		method string
		path   string
		req    string
		want   bool
	}{
		{"billing:quota allows PATCH team", []string{"billing:quota"}, http.MethodPatch, "/v1/teams/123", "", true},
		{"billing:quota allows PUT quota-override via required permission", []string{"billing:quota"}, http.MethodPut, "/v1/teams/123/quota-override", "billing:quota", true},
		{"billing:quota allows DELETE quota-override via required permission", []string{"billing:quota"}, http.MethodDelete, "/v1/teams/123/quota-override", "billing:quota", true},
		{"billing:quota blocks POST create team", []string{"billing:quota"}, http.MethodPost, "/v1/teams", "", false},
		{"billing:quota blocks DELETE team", []string{"billing:quota"}, http.MethodDelete, "/v1/teams/123", "", false},
		{"billing:quota blocks POST batch teams", []string{"billing:quota"}, http.MethodPost, "/v1/teams/batch", "", false},
		{"billing:quota blocks PATCH teams/batch", []string{"billing:quota"}, http.MethodPatch, "/v1/teams/batch", "", false},
		{"billing:quota blocks POST team members", []string{"billing:quota"}, http.MethodPost, "/v1/teams/123/members", "", false},
		{"billing:quota blocks PATCH team member", []string{"billing:quota"}, http.MethodPatch, "/v1/teams/123/members/456", "", false},
		{"billing:quota blocks POST team invitations", []string{"billing:quota"}, http.MethodPost, "/v1/teams/123/invitations", "", false},
		{"billing:quota blocks POST team requests", []string{"billing:quota"}, http.MethodPost, "/v1/teams/123/requests", "", false},
		{"billing:quota blocks POST withdraw request", []string{"billing:quota"}, http.MethodPost, "/v1/requests/123/withdraw", "", false},
		{"billing:quota blocks POST invitations accept", []string{"billing:quota"}, http.MethodPost, "/v1/invitations/accept", "", false},
		{"billing:quota blocks PUT team idle", []string{"billing:quota"}, http.MethodPut, "/v1/teams/123/idle", "", false},
		{"billing:quota allows GET team", []string{"billing:quota"}, http.MethodGet, "/v1/teams/123", "", true},
		{"billing:read allows GET team", []string{"billing:read"}, http.MethodGet, "/v1/teams/123", "", true},
		{"billing:credit allows GET team", []string{"billing:credit"}, http.MethodGet, "/v1/teams/123", "", true},
		{"billing:read blocks PATCH team", []string{"billing:read"}, http.MethodPatch, "/v1/teams/123", "", false},
		{"billing:credit blocks PATCH team", []string{"billing:credit"}, http.MethodPatch, "/v1/teams/123", "", false},
		{"explicit required permission passes route scope gate", []string{"billing:manage"}, http.MethodPost, "/v1/plans", "billing:manage", true},
		{"billing:manage allows DELETE plan-override via required permission", []string{"billing:manage"}, http.MethodDelete, "/v1/teams/123/plan-override", "billing:manage", true},
		{"billing:read allows GET schedule preview", []string{"billing:read"}, http.MethodGet, "/v1/billing/schedules/preview", "", true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := makeScoped(tc.scopes...)
			if got := p.MayAccessRoute(tc.method, tc.path, tc.req); got != tc.want {
				t.Fatalf("MayAccessRoute(%s, %s, %q) = %v, want %v", tc.method, tc.path, tc.req, got, tc.want)
			}
		})
	}
}

func TestDeclarativeDomainScopesAndAllowsAnyScope(t *testing.T) {
	DeclareScopes(
		DomainScope{Name: "tickets:read", Description: "Read support tickets."},
		DomainScope{Name: "tickets:write", Description: "Create and update support tickets."},
	)
	if !IsDomainScope("tickets:read") || !IsDomainScope("tickets:write") {
		t.Fatal("declared domain scopes not recognized by IsDomainScope")
	}
	if !slices.Contains(AllDomainScopes(), "tickets:read") {
		t.Fatalf("AllDomainScopes missing tickets:read: %v", AllDomainScopes())
	}

	user := NewPrincipal(uuid.New(), "alice", []string{"custom"}, map[string][]string{"custom": {"workspace:maintain"}})
	// Unrestricted session passes any scope check.
	if !user.AllowsAnyScope("tickets:write") {
		t.Fatal("unrestricted session should satisfy AllowsAnyScope")
	}

	readTok := user.WithToken("idk_r", []string{"tickets:read"})
	if !readTok.AllowsAnyScope("tickets:read") {
		t.Fatal("tickets:read token must satisfy tickets:read")
	}
	if readTok.AllowsAnyScope("tickets:write") {
		t.Fatal("tickets:read token must not satisfy tickets:write")
	}
	if !readTok.AllowsAnyScope(AnyScope) {
		t.Fatal("AnyScope must accept any scoped token")
	}

	writeTok := user.WithToken("idk_w", []string{"tickets:write"})
	if !writeTok.AllowsAnyScope("tickets:read") || !writeTok.AllowsAnyScope("tickets:write") {
		t.Fatal("tickets:write must imply tickets:read")
	}

	// Permission-based declarative scope honors user permission revocation.
	maintTok := user.WithToken("idk_m", []string{"workspace:maintain"})
	if !maintTok.AllowsAnyScope("workspaces:write", "workspace:maintain") {
		t.Fatal("token with active workspace:maintain permission should pass")
	}
	revokedUser := NewPrincipal(uuid.New(), "alice", []string{Default}, nil)
	revokedTok := revokedUser.WithToken("idk_m", []string{"workspace:maintain"})
	if revokedTok.AllowsAnyScope("workspaces:write", "workspace:maintain") {
		t.Fatal("revoked permission must not pass AllowsAnyScope even if listed in token scopes")
	}
}

func TestMayAccessRouteDoesNotBypassRolesEndpoint(t *testing.T) {
	t.Parallel()
	Declare(Permission{Name: "role:read"}, Permission{Name: "user:read"})
	admin := NewPrincipal(uuid.New(), "admin", []string{SuperAdmin}, nil)

	for _, scopes := range [][]string{{"workspaces:read"}, {"account:read"}, {"user:read"}} {
		tok := admin.WithToken("idk_test", scopes)
		if tok.MayAccessRoute(http.MethodGet, "/v1/roles", "") {
			t.Errorf("scoped token %v unexpectedly passed MayAccessRoute for GET /v1/roles", scopes)
		}
		if tok.Can("role:read") {
			t.Errorf("scoped token %v unexpectedly holds role:read", scopes)
		}
	}
	roleTok := admin.WithToken("idk_role", []string{"role:read"})
	if !roleTok.Can("role:read") || !roleTok.MayAccessRoute(http.MethodGet, "/v1/roles", "role:read") {
		t.Fatal("token scoped to role:read should be allowed on GET /v1/roles")
	}
}

func TestPrincipalWithDelegated(t *testing.T) {
	t.Parallel()
	var nilPrincipal *Principal
	if got := nilPrincipal.WithDelegated("lms", "stu-1", "cs101"); got != nil {
		t.Fatalf("nil.WithDelegated() = %v, want nil", got)
	}

	base := NewPrincipal(uuid.New(), "svc-lms", []string{Default}, nil)
	nonDelegated := base.WithToken("idk_plain", []string{"workspaces:write"})
	if got := nonDelegated.WithDelegated("lms", "stu-1", "cs101"); got.Subject != "" || got.Group != "" {
		t.Fatalf("non-delegated principal must drop subject/group, got subject=%q group=%q", got.Subject, got.Group)
	}

	cached := base.WithToken("idk_svc", []string{"workspaces:write"})
	cached.DelegatedSubject = true
	cached.ClientID = "canvas-gateway"

	derived := cached.WithDelegated("", "student-42", "course-101")
	if derived == cached {
		t.Fatal("WithDelegated must return a distinct shallow copy")
	}
	if cached.Subject != "" || cached.Group != "" || cached.ClientID != "canvas-gateway" {
		t.Fatalf("WithDelegated mutated cached principal: %+v", cached)
	}
	if derived.ClientID != "canvas-gateway" || derived.Subject != "student-42" || derived.Group != "course-101" {
		t.Fatalf("unexpected derived delegated metadata: %+v", derived)
	}

	cloned := derived.Clone()
	if cloned.Subject != "" || cloned.Group != "" || !cloned.DelegatedSubject || cloned.ClientID != "canvas-gateway" {
		t.Fatalf("Clone must clear per-request subject/group while preserving token delegation flags: %+v", cloned)
	}
}
