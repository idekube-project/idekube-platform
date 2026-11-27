package main

import (
	"context"
	"fmt"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	mcpserver "github.com/idekube-project/idekube-platform/backend/mcp"
)

func cmdMCP(ctx context.Context, env *cliEnv, args []string) error {
	if len(args) > 0 {
		switch args[0] {
		case "serve":
			args = args[1:]
		case "help", "-h", "--help":
			_, err := fmt.Fprintln(env.stdout, "Usage: idkctl mcp [serve] [--workspace <name>] [--read-only] [--no-exec] [--ssh-user <user>] [--identity <path>]")
			return err
		}
	}
	fs := newFlagSet(env, "idkctl mcp serve")
	workspace := fs.String("workspace", "", "Default workspace name or ID")
	readOnly := fs.Bool("read-only", false, "Expose only read-only tools")
	noExec := fs.Bool("no-exec", false, "Disable local SSH workspace_exec tool")
	sshUser := fs.String("ssh-user", "idekube", "SSH user for workspace_exec")
	identity := fs.String("identity", "", "SSH private key path for workspace_exec")
	if err := fs.Parse(args); err != nil {
		return err
	}

	c, defaultTeam, err := env.apiClient(true)
	if err != nil {
		return err
	}
	me, err := c.Me(ctx)
	if err != nil {
		return fmt.Errorf("authenticating MCP session: %w", err)
	}
	defWS := *workspace
	if defWS == "" {
		defWS, _ = env.defaultWorkspace(nil)
	}

	opts := mcpserver.Options{
		ReadOnly:            *readOnly,
		AllowAdminTools:     true,
		AllowWorkspaceFiles: true,
		DefaultTeam:         defaultTeam,
		DefaultWorkspace:    defWS,
		Permissions:         me.Permissions,
		TokenScopes:         me.TokenScopes,
	}
	if !*noExec && !*readOnly {
		opts.Exec = func(execCtx context.Context, workspaceID, command string, timeout time.Duration) (mcpserver.ExecResult, error) {
			tctx, cancel := context.WithTimeout(execCtx, timeout)
			defer cancel()
			stdout, stderr, code, truncated, err := execOverSSH(tctx, c, workspaceID, *sshUser, *identity, command, 128<<10)
			if err != nil {
				return mcpserver.ExecResult{}, err
			}
			return mcpserver.ExecResult{
				Stdout:    stdout,
				Stderr:    stderr,
				ExitCode:  code,
				Truncated: truncated,
			}, nil
		}
	}

	srv := mcpserver.Build(c, opts)
	return srv.Run(ctx, &mcp.StdioTransport{})
}
