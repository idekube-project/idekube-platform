package tests

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type bearerRoundTripper struct {
	base  http.RoundTripper
	token string
}

func (b bearerRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	if b.token != "" {
		clone.Header.Set("Authorization", "Bearer "+b.token)
	}
	rt := b.base
	if rt == nil {
		rt = http.DefaultTransport
	}
	return rt.RoundTrip(clone)
}

func connectMCP(t *testing.T, baseURL, token string) *mcp.ClientSession {
	t.Helper()
	hc := &http.Client{Transport: bearerRoundTripper{token: token}}
	mc := mcp.NewClient(&mcp.Implementation{Name: "idekube-e2e-mcp", Version: "1.0"}, nil)
	sess, err := mc.Connect(t.Context(), &mcp.StreamableClientTransport{
		Endpoint:   baseURL + "/v1/mcp",
		HTTPClient: hc,
	}, nil)
	if err != nil {
		t.Fatalf("connecting MCP client: %v", err)
	}
	t.Cleanup(func() { _ = sess.Close() })
	return sess
}

func listedTools(t *testing.T, sess *mcp.ClientSession) []string {
	t.Helper()
	res, err := sess.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	out := make([]string, len(res.Tools))
	for i, tool := range res.Tools {
		out[i] = tool.Name
	}
	slices.Sort(out)
	return out
}

func TestCore_MCPEndpointAndPermissions(t *testing.T) {
	e := setup(t)
	_ = e.template()
	alice := e.alice()
	e.confirm(alice, "alice-password")

	// 1. Missing credentials return 401 JSON apierr.
	unauth := e.POST("/v1/mcp", nil, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize"})
	expect(t, unauth.status, http.StatusUnauthorized, unauth.body)
	expect(t, unauth.get("code"), "unauthorized")

	// 2. Scoped workspaces:read token exposes only read-only workspace discovery tools.
	roTokResp := e.POST("/v1/users/me/tokens", alice, map[string]any{
		"name":   "mcp-ro",
		"scopes": []string{"workspaces:read"},
	})
	expect(t, roTokResp.status, http.StatusCreated, roTokResp.body)
	roToken := roTokResp.get("token").(string)

	roSess := connectMCP(t, e.server.URL, roToken)
	roTools := listedTools(t, roSess)
	if !slices.Contains(roTools, "list_workspaces") || !slices.Contains(roTools, "get_workspace") {
		t.Fatalf("scoped workspaces:read missing workspace read tools: %v", roTools)
	}
	for _, forbid := range []string{"create_workspace", "manage_volume", "list_volumes", "admin_inspect_workers", "workspace_exec"} {
		if slices.Contains(roTools, forbid) {
			t.Fatalf("scoped workspaces:read unexpectedly exposed %q", forbid)
		}
	}

	// 3. Full token can read resources, inspect prompts, and create a workspace with token attribution in audit logs.
	fullTokResp := e.POST("/v1/users/me/tokens", alice, map[string]any{"name": "mcp-full"})
	expect(t, fullTokResp.status, http.StatusCreated, fullTokResp.body)
	fullToken := fullTokResp.get("token").(string)
	fullPrefix := fullTokResp.get("prefix").(string)

	fullSess := connectMCP(t, e.server.URL, fullToken)
	meRes, err := fullSess.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "idekube://me"})
	if err != nil || len(meRes.Contents) == 0 || !strings.Contains(meRes.Contents[0].Text, `"alice"`) {
		t.Fatalf("ReadResource idekube://me = %+v, err=%v", meRes, err)
	}

	startFalse := false
	callRes, err := fullSess.CallTool(t.Context(), &mcp.CallToolParams{
		Name: "create_workspace",
		Arguments: map[string]any{
			"name":     "mcp-ws",
			"template": "coder",
			"start":    startFalse,
		},
	})
	if err != nil || callRes.IsError {
		t.Fatalf("CallTool create_workspace failed: res=%+v err=%v", callRes, err)
	}

	var recordedPrefix string
	e.scan(&recordedPrefix, `SELECT coalesce(detail->>'token', '') FROM audit_logs WHERE action = 'workspace.create' ORDER BY id DESC LIMIT 1`)
	expect(t, recordedPrefix, fullPrefix)

	// 4. Runtime settings hot-reload: ReadOnly hides mutating tools; Enabled=false turns /v1/mcp off.
	admin := e.admin()
	patched := e.PATCH("/v1/settings/mcp", admin, map[string]any{"read_only": true})
	expect(t, patched.status, http.StatusOK, patched.body)
	if err := e.app.Deps.Settings.Reload(e.ctx); err != nil {
		t.Fatal(err)
	}
	afterRO := listedTools(t, connectMCP(t, e.server.URL, fullToken))
	if slices.Contains(afterRO, "create_workspace") {
		t.Fatalf("mcp.read_only=true still exposed create_workspace: %v", afterRO)
	}

	disabled := e.PATCH("/v1/settings/mcp", admin, map[string]any{"enabled": false})
	expect(t, disabled.status, http.StatusOK, disabled.body)
	if err := e.app.Deps.Settings.Reload(e.ctx); err != nil {
		t.Fatal(err)
	}
	off := e.POST("/v1/mcp", headers{"Authorization": "Bearer " + fullToken}, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize"})
	expect(t, off.status, http.StatusForbidden, off.body)
	expect(t, off.get("code"), "mcp_disabled")
}
