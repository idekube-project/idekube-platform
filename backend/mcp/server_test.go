package mcpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/idekube-project/idekube-platform/backend/client"
)

func connectInMemory(t *testing.T, c *client.Client, opts Options) *mcp.ClientSession {
	t.Helper()
	srv := Build(c, opts)
	ct, st := mcp.NewInMemoryTransports()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = srv.Run(ctx, st)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	mc := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1.0"}, nil)
	sess, err := mc.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatalf("connecting in-memory MCP session: %v", err)
	}
	t.Cleanup(func() { _ = sess.Close() })
	return sess
}

func toolNames(t *testing.T, sess *mcp.ClientSession) []string {
	t.Helper()
	res, err := sess.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	names := make([]string, len(res.Tools))
	for i, tool := range res.Tools {
		names[i] = tool.Name
	}
	slices.Sort(names)
	return names
}

func TestBuildFiltersToolsByScopePermissionAndMode(t *testing.T) {
	t.Parallel()
	teamID := uuid.New()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/users/me", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(client.Me{
			User: client.User{ID: uuid.New(), Username: "alice", Roles: []string{"user"}, PersonalTeamID: &teamID},
		})
	})
	mux.HandleFunc("GET /v1/template-language", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"runtimes": []string{"runc", "gvisor"},
		})
	})
	apiSrv := httptest.NewServer(mux)
	t.Cleanup(apiSrv.Close)
	c := client.New(apiSrv.URL, "idk_test")

	// 1. Scoped workspaces:read token sees read workspace tools, not write, volume, or admin tools.
	scoped := connectInMemory(t, c, Options{
		AllowAdminTools:     true,
		AllowWorkspaceFiles: true,
		TokenScopes:         []string{"workspaces:read"},
	})
	scopedTools := toolNames(t, scoped)
	for _, want := range []string{"get_current_user", "list_workspaces", "get_workspace", "list_templates", "list_locations"} {
		if !slices.Contains(scopedTools, want) {
			t.Errorf("scoped workspaces:read missing tool %q (got %v)", want, scopedTools)
		}
	}
	for _, forbid := range []string{"create_workspace", "manage_volume", "list_volumes", "list_variables", "admin_inspect_workers", "workspace_exec"} {
		if slices.Contains(scopedTools, forbid) {
			t.Errorf("scoped workspaces:read unexpectedly exposed %q", forbid)
		}
	}

	// 2. Full local CLI mode with Exec != nil exposes workspace_exec; ReadOnly hides it and all write tools.
	localFull := connectInMemory(t, c, Options{
		AllowAdminTools:     true,
		AllowWorkspaceFiles: true,
		Exec: func(_ context.Context, _, cmd string, _ time.Duration) (ExecResult, error) {
			return ExecResult{Stdout: "ran:" + cmd, ExitCode: 0}, nil
		},
	})
	fullTools := toolNames(t, localFull)
	if !slices.Contains(fullTools, "workspace_exec") || !slices.Contains(fullTools, "create_workspace") {
		t.Fatalf("local full mode missing workspace_exec or create_workspace: %v", fullTools)
	}

	readOnly := connectInMemory(t, c, Options{
		ReadOnly:            true,
		AllowAdminTools:     true,
		AllowWorkspaceFiles: true,
		Permissions:         []string{"*"},
	})
	roTools := toolNames(t, readOnly)
	if !slices.Contains(roTools, "admin_inspect_workers") || !slices.Contains(roTools, "admin_query_audit") {
		t.Fatalf("admin read-only missing admin diagnostic tools: %v", roTools)
	}
	for _, forbid := range []string{"create_workspace", "manage_volume", "manage_cluster", "list_variables", "workspace_exec"} {
		if slices.Contains(roTools, forbid) {
			t.Errorf("read-only mode unexpectedly exposed mutating tool %q", forbid)
		}
	}

	// 3. Resources and Prompts round-trip cleanly.
	meRes, err := localFull.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "idekube://me"})
	if err != nil || len(meRes.Contents) == 0 || !strings.Contains(meRes.Contents[0].Text, `"alice"`) {
		t.Fatalf("ReadResource idekube://me = %+v, err=%v", meRes, err)
	}
	langRes, err := localFull.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "idekube://template-language"})
	if err != nil || len(langRes.Contents) == 0 || !strings.Contains(langRes.Contents[0].Text, `"gvisor"`) {
		t.Fatalf("ReadResource idekube://template-language = %+v, err=%v", langRes, err)
	}
	promptRes, err := localFull.GetPrompt(t.Context(), &mcp.GetPromptParams{
		Name:      "diagnose-workspace",
		Arguments: map[string]string{"workspace": "gpu-box"},
	})
	if err != nil || len(promptRes.Messages) == 0 {
		t.Fatalf("GetPrompt diagnose-workspace = %+v, err=%v", promptRes, err)
	}
}

func TestBuildOperatorMaintainIsolation(t *testing.T) {
	t.Parallel()
	mux := http.NewServeMux()
	apiSrv := httptest.NewServer(mux)
	t.Cleanup(apiSrv.Close)
	c := client.New(apiSrv.URL, "idk_test")

	// workspace:maintain-only token exposes read, usage, and lifecycle tools,
	// never content/shell/files/tasks/variables/config mutation tools.
	wsOp := connectInMemory(t, c, Options{
		AllowAdminTools:     true,
		AllowWorkspaceFiles: true,
		Permissions:         []string{"workspace:read", "workspace:maintain"},
		TokenScopes:         []string{"workspace:maintain"},
		Exec: func(_ context.Context, _, _ string, _ time.Duration) (ExecResult, error) {
			return ExecResult{}, nil
		},
	})
	wsTools := toolNames(t, wsOp)
	for _, want := range []string{
		"get_current_user", "list_locations", "list_workspaces", "get_workspace",
		"set_workspace_power", "delete_workspace", "list_clusters", "manage_cluster",
		"admin_inspect_usage",
	} {
		if !slices.Contains(wsTools, want) {
			t.Errorf("workspace:maintain missing tool %q (got %v)", want, wsTools)
		}
	}
	for _, forbid := range []string{
		"create_workspace", "update_workspace", "list_variables", "set_variable",
		"workspace_list_files", "workspace_read_file", "workspace_get_tasks",
		"workspace_write_file", "workspace_delete_file", "workspace_exec",
		"list_volumes", "manage_volume",
	} {
		if slices.Contains(wsTools, forbid) {
			t.Errorf("workspace:maintain unexpectedly exposed %q", forbid)
		}
	}
	for _, action := range []string{"create", "scale"} {
		res, err := wsOp.CallTool(t.Context(), &mcp.CallToolParams{
			Name:      "manage_cluster",
			Arguments: map[string]any{"action": action, "cluster": "c1", "size": 3},
		})
		if err == nil && (res == nil || !res.IsError) {
			t.Errorf("workspace:maintain manage_cluster(%s) unexpectedly succeeded: %+v", action, res)
		}
	}

	// storage:maintain-only token exposes volume listing, usage, and archive/restore/delete only.
	volOp := connectInMemory(t, c, Options{
		AllowAdminTools: true,
		Permissions:     []string{"storage:read", "storage:maintain"},
		TokenScopes:     []string{"storage:maintain"},
	})
	volTools := toolNames(t, volOp)
	for _, want := range []string{"get_current_user", "list_locations", "list_volumes", "manage_volume", "admin_inspect_usage"} {
		if !slices.Contains(volTools, want) {
			t.Errorf("storage:maintain missing tool %q (got %v)", want, volTools)
		}
	}
	for _, forbid := range []string{"list_workspaces", "set_workspace_power", "delete_workspace", "workspace_exec", "list_variables"} {
		if slices.Contains(volTools, forbid) {
			t.Errorf("storage:maintain unexpectedly exposed %q", forbid)
		}
	}
	for _, action := range []string{"create", "resize", "clone"} {
		res, err := volOp.CallTool(t.Context(), &mcp.CallToolParams{
			Name:      "manage_volume",
			Arguments: map[string]any{"action": action, "volume": "v1", "name": "copy", "size_mb": 1024},
		})
		if err == nil && (res == nil || !res.IsError) {
			t.Errorf("storage:maintain manage_volume(%s) unexpectedly succeeded: %+v", action, res)
		}
	}
}
