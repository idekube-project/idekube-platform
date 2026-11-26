// Package mcpserver builds the IDEKube Model Context Protocol (MCP) server
// shared by the control plane's /v1/mcp endpoint and the CLI's stdio mode.
package mcpserver

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/idekube-project/idekube-platform/backend/client"
	"github.com/idekube-project/idekube-platform/backend/core/config"
)

// ExecResult holds the bounded output of running a command inside a workspace.
type ExecResult struct {
	Stdout    string `json:"stdout"`
	Stderr    string `json:"stderr"`
	ExitCode  int    `json:"exit_code"`
	Truncated bool   `json:"truncated,omitempty"`
}

// ExecFunc executes a non-interactive command inside a running workspace.
// Provided only in local CLI stdio mode using the caller's local SSH keys.
type ExecFunc func(ctx context.Context, workspaceID, command string, timeout time.Duration) (ExecResult, error)

// Options controls which capabilities and tools an MCP server instance exposes.
type Options struct {
	ReadOnly            bool
	AllowAdminTools     bool
	AllowWorkspaceFiles bool
	DefaultTeam         string
	DefaultWorkspace    string
	Permissions         []string
	TokenScopes         []string
	Exec                ExecFunc
}

func (o Options) hasPerm(perm string) bool {
	return slices.Contains(o.Permissions, "*") || slices.Contains(o.Permissions, perm)
}

func (o Options) hasScope(scope string) bool {
	if len(o.TokenScopes) == 0 || slices.Contains(o.TokenScopes, "*") {
		return true
	}
	if slices.Contains(o.TokenScopes, scope) {
		return true
	}
	if domain, ok := strings.CutSuffix(scope, ":read"); ok {
		return slices.Contains(o.TokenScopes, domain+":write")
	}
	return false
}

func (o Options) canRead(domainScope string, adminPerms ...string) bool {
	if o.hasScope(domainScope) {
		return true
	}
	return slices.ContainsFunc(adminPerms, o.hasPerm)
}

func (o Options) canWrite(domainScope string, adminPerms ...string) bool {
	if o.ReadOnly {
		return false
	}
	if o.hasScope(domainScope) {
		return true
	}
	return slices.ContainsFunc(adminPerms, o.hasPerm)
}

// Build constructs a configured *mcp.Server whose visible tools, resources and
// prompts match the caller's effective permissions, token scopes and policy.
func Build(c *client.Client, opts Options) *mcp.Server {
	srv := mcp.NewServer(&mcp.Implementation{
		Name:    "idekube-platform",
		Version: config.Version,
	}, &mcp.ServerOptions{
		Instructions: "IDEKube Platform MCP server. Use workspace, volume, cluster, template and team tools to inspect or orchestrate cloud development environments.",
	})
	registerResources(srv, c, opts)
	registerPrompts(srv, opts)
	registerTools(srv, c, opts)
	return srv
}

func textResult(v any) (*mcp.CallToolResult, any, error) {
	if s, ok := v.(string); ok {
		return &mcp.CallToolResult{
			Content: []mcp.Content{&mcp.TextContent{Text: s}},
		}, nil, nil
	}
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return nil, nil, err
	}
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: string(raw)}},
	}, nil, nil
}

func readOnlyTool(name, title, desc string) *mcp.Tool {
	closed := false
	return &mcp.Tool{
		Name:        name,
		Description: desc,
		Annotations: &mcp.ToolAnnotations{
			Title:         title,
			ReadOnlyHint:  true,
			OpenWorldHint: &closed,
		},
	}
}

func writeTool(name, title, desc string, destructive, idempotent bool) *mcp.Tool {
	closed := false
	return &mcp.Tool{
		Name:        name,
		Description: desc,
		Annotations: &mcp.ToolAnnotations{
			Title:           title,
			ReadOnlyHint:    false,
			DestructiveHint: &destructive,
			IdempotentHint:  idempotent,
			OpenWorldHint:   &closed,
		},
	}
}
