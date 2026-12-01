// Command idkctl is the IDEKube Platform command-line client for developers,
// operators and local Model Context Protocol (MCP) hosts.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime/debug"
	"strings"
	"syscall"

	"github.com/idekube-project/idekube-platform/backend/core/config"
)

// Installed with go install, idkctl is built without -ldflags: it is of the
// release its module was taken at.
func init() {
	if info, ok := debug.ReadBuildInfo(); ok && config.Version == "dev" && strings.HasPrefix(info.Main.Version, "v") {
		config.Version = info.Main.Version
	}
}

const rootUsage = `idkctl — IDEKube Platform CLI

Usage:
  idkctl [global flags] <command> [subcommand] [arguments]

Core commands:
  login          Authenticate with an IDEKube installation (browser device flow or --token)
  logout         Remove stored credentials for a context
  whoami         Show the signed-in account, roles and token scopes
  context        Manage saved server contexts (ls, use, rm)
  ws             Manage workspaces (ls, get, create, edit, start, stop, restart, rm, wait, open, usage)
  ssh            Connect to a workspace over SSH, or tunnel ssh to it as a ProxyCommand (--stdio)
  config-ssh     Configure ~/.ssh/config for VS Code, Cursor, JetBrains, scp and rsync
  port-forward   Forward local TCP ports into a workspace (alias: pf)
  ls             List volumes or directory entries in a workspace
  cp             Copy files or folders between local disk and a workspace
  mkdir          Create a folder inside a workspace volume
  rm-file        Delete a file or folder inside a workspace volume
  tasks          Inspect workspace startup tasks and their logs
  var            Manage profile, workspace or cluster environment variables (ls, set, rm, pull, push)

Resources & GitOps:
  vol            Manage persistent volumes (ls, get, create, resize, clone, archive, restore, share, unshare, rm)
  cluster        Manage multi-node clusters (ls, get, create, scale, start, stop, rm)
  template       Author, validate and publish templates (ls, get, pull, push, check, revisions, submit, approve, reject)
  team           Inspect teams, members, quotas and credit ledgers (ls, get, create, members, ledger, rm)
  token          List or revoke personal API tokens (ls, rm)
  ssh-key        Manage SSH public keys on your account (ls, add, rm)

Administration & AI:
  admin          Platform administration (worker, user, role, permissions, settings, plugin, job, backup, audit, usage)
  mcp            Run the local Model Context Protocol server over stdio (idkctl mcp serve)
  completion     Print shell completion script (bash, zsh, fish)
  version        Print the CLI version

Global flags:
  --url string       Platform URL (overrides context and $IDEKUBE_URL)
  --token string     API bearer token (overrides context and $IDEKUBE_TOKEN)
  --context string   Named context to use (overrides $IDEKUBE_CONTEXT)
  -t, --team string  Default team name or UUID (overrides context and $IDEKUBE_TEAM)
  -o, --output fmt   Output format: table, json, yaml (default "table")
  -q, --quiet        Print resource IDs only
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	env, rest, err := parseGlobalFlags(args, stdin, stdout, stderr)
	if err != nil {
		return err
	}
	if len(rest) == 0 {
		_, _ = fmt.Fprint(stdout, rootUsage)
		return nil
	}
	cmd, sub := rest[0], rest[1:]
	switch cmd {
	case "help", "-h", "--help":
		_, _ = fmt.Fprint(stdout, rootUsage)
		return nil
	case "version", "--version", "-v":
		_, err := fmt.Fprintln(stdout, config.Version)
		return err
	case "login":
		return cmdLogin(ctx, env, sub)
	case "logout":
		return cmdLogout(env, sub)
	case "whoami":
		return cmdWhoami(ctx, env, sub)
	case "context", "ctx":
		return cmdContext(env, sub)
	case "token", "tokens":
		return cmdToken(ctx, env, sub)
	case "ssh-key", "ssh-keys":
		return cmdSSHKey(ctx, env, sub)
	case "ws", "workspace", "workspaces":
		return cmdWorkspace(ctx, env, sub)
	case "ssh":
		return cmdSSH(ctx, env, sub)
	case "config-ssh":
		return cmdConfigSSH(ctx, env, sub)
	case "port-forward", "pf":
		return cmdPortForward(ctx, env, sub)
	case "ls":
		return cmdFilesLS(ctx, env, sub)
	case "cp":
		return cmdFilesCP(ctx, env, sub)
	case "mkdir":
		return cmdFilesMkdir(ctx, env, sub)
	case "rm-file":
		return cmdFilesRM(ctx, env, sub)
	case "tasks":
		return cmdTasks(ctx, env, sub)
	case "var", "vars", "variable", "variables", "env":
		return cmdVar(ctx, env, sub)
	case "vol", "volume", "volumes":
		return cmdVolume(ctx, env, sub)
	case "cluster", "clusters":
		return cmdCluster(ctx, env, sub)
	case "template", "templates", "tpl":
		return cmdTemplate(ctx, env, sub)
	case "team", "teams":
		return cmdTeam(ctx, env, sub)
	case "admin":
		return cmdAdmin(ctx, env, sub)
	case "mcp":
		return cmdMCP(ctx, env, sub)
	case "completion":
		return cmdCompletion(env, sub)
	default:
		return fmt.Errorf("unknown command %q (run 'idkctl help' for usage)", strings.TrimSpace(cmd))
	}
}
