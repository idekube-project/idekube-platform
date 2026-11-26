package mcpserver

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/idekube-project/idekube-platform/backend/client"
)

func resolveWSRef(ref string, opts Options) (string, error) {
	ws := strings.TrimSpace(cmp.Or(ref, opts.DefaultWorkspace))
	if ws == "" {
		return "", errors.New("workspace is required")
	}
	return ws, nil
}

func registerTools(srv *mcp.Server, c *client.Client, opts Options) {
	mcp.AddTool(srv, readOnlyTool(
		"get_current_user",
		"Get Current User",
		"Return the signed-in IDEKube user profile, roles, effective permissions and active token scopes.",
	), func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
		me, err := c.Me(ctx)
		if err != nil {
			return nil, nil, err
		}
		return textResult(me)
	})

	if opts.canRead("teams:read", "team:read", "team:manage", "billing:read") {
		type teamIn struct {
			Team  string `json:"team,omitempty" jsonschema:"Optional team name, UUID, or 'personal' to inspect detailed quota and credit state."`
			Query string `json:"query,omitempty" jsonschema:"Optional search filter when listing teams."`
			All   bool   `json:"all,omitempty" jsonschema:"List all platform teams when holding team:read."`
		}
		mcp.AddTool(srv, readOnlyTool(
			"inspect_teams",
			"Inspect Teams & Quotas",
			"List teams the caller belongs to, or inspect detailed resource quota, usage and credit balance of a specific team.",
		), func(ctx context.Context, _ *mcp.CallToolRequest, in teamIn) (*mcp.CallToolResult, any, error) {
			if strings.TrimSpace(in.Team) != "" {
				tid, err := c.ResolveTeam(ctx, in.Team)
				if err != nil {
					return nil, nil, err
				}
				detail, err := c.GetTeam(ctx, tid)
				if err != nil {
					return nil, nil, err
				}
				return textResult(detail)
			}
			page, err := c.ListTeams(ctx, client.ListOptions{Limit: 100, Q: in.Query, All: in.All}, "")
			if err != nil {
				return nil, nil, err
			}
			return textResult(page)
		})
	}

	if opts.canRead("workspaces:read", "workspace:read", "workspace:maintain", "workspace:manage", "storage:read", "storage:maintain", "storage:manage", "worker:read") || opts.canRead("volumes:read") || opts.canRead("clusters:read") {
		mcp.AddTool(srv, readOnlyTool(
			"list_locations",
			"List Worker Locations",
			"List available placement workers along with their online status, GPU/accelerator classes and storage classes.",
		), func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
			locs, err := c.Locations(ctx)
			if err != nil {
				return nil, nil, err
			}
			return textResult(locs)
		})
	}

	if opts.canRead("templates:read", "template:read", "template:author", "template:review", "template:manage") || opts.canRead("workspaces:read") || opts.canRead("clusters:read") {
		type tplIn struct {
			Template string `json:"template,omitempty" jsonschema:"Optional template UUID or name to fetch full details and source."`
			Query    string `json:"query,omitempty" jsonschema:"Optional search string when listing templates."`
			Scope    string `json:"scope,omitempty" jsonschema:"Optional scope filter: available, own, or all."`
		}
		mcp.AddTool(srv, readOnlyTool(
			"list_templates",
			"List or Inspect Templates",
			"List workspace templates available to launch, or inspect a single template's spec and source.",
		), func(ctx context.Context, _ *mcp.CallToolRequest, in tplIn) (*mcp.CallToolResult, any, error) {
			if strings.TrimSpace(in.Template) != "" {
				tpl, err := c.ResolveTemplate(ctx, in.Template, opts.DefaultTeam)
				if err != nil {
					return nil, nil, err
				}
				return textResult(tpl)
			}
			page, err := c.ListTemplates(ctx, client.TemplateListOptions{
				ListOptions: client.ListOptions{Limit: 100, Q: in.Query},
				Scope:       in.Scope,
			})
			if err != nil {
				return nil, nil, err
			}
			return textResult(page)
		})
	}

	if opts.canRead("workspaces:read", "workspace:read", "workspace:maintain", "workspace:manage") {
		type wsListIn struct {
			Team  string `json:"team,omitempty" jsonschema:"Optional team name or UUID."`
			Phase string `json:"phase,omitempty" jsonschema:"Optional phase filter: pending, starting, running, stopping, stopped, failed."`
			Query string `json:"query,omitempty" jsonschema:"Optional search query matching workspace name, ID or creator."`
			All   bool   `json:"all,omitempty" jsonschema:"Include all teams' workspaces (requires workspace:read)."`
		}
		mcp.AddTool(srv, readOnlyTool(
			"list_workspaces",
			"List Workspaces",
			"List workspaces visible to the caller, filtered by team, phase or search text.",
		), func(ctx context.Context, _ *mcp.CallToolRequest, in wsListIn) (*mcp.CallToolResult, any, error) {
			listOpts := client.WorkspaceListOptions{
				ListOptions: client.ListOptions{Limit: 100, Q: in.Query, All: in.All},
				Phase:       in.Phase,
			}
			teamRef := cmp.Or(in.Team, opts.DefaultTeam)
			if teamRef != "" && !in.All {
				tid, err := c.ResolveTeam(ctx, teamRef)
				if err != nil {
					return nil, nil, err
				}
				listOpts.TeamID = &tid
			}
			page, err := c.ListWorkspaces(ctx, listOpts)
			if err != nil {
				return nil, nil, err
			}
			return textResult(page)
		})

		type wsGetIn struct {
			Workspace    string `json:"workspace,omitempty" jsonschema:"Workspace ID, name, or team/name."`
			IncludeUsage bool   `json:"include_usage,omitempty" jsonschema:"Also fetch live CPU, memory and network consumption."`
		}
		mcp.AddTool(srv, readOnlyTool(
			"get_workspace",
			"Get Workspace Details",
			"Fetch complete status, endpoints, mounts and optional live resource usage of a workspace.",
		), func(ctx context.Context, _ *mcp.CallToolRequest, in wsGetIn) (*mcp.CallToolResult, any, error) {
			ref, err := resolveWSRef(in.Workspace, opts)
			if err != nil {
				return nil, nil, err
			}
			ws, err := c.ResolveWorkspace(ctx, ref, opts.DefaultTeam)
			if err != nil {
				return nil, nil, err
			}
			if !in.IncludeUsage {
				return textResult(ws)
			}
			usage, _ := c.GetWorkspaceUsage(ctx, ws.ID)
			return textResult(map[string]any{"workspace": ws, "usage": usage})
		})
	}

	if !opts.ReadOnly && (opts.canWrite("workspaces:write", "workspace:manage") || opts.canWrite("clusters:write", "workspace:manage") || opts.canWrite("account:write")) {
		type varListIn struct {
			Workspace string `json:"workspace,omitempty" jsonschema:"Optional workspace ID or name; omit to list profile variables."`
			Cluster   string `json:"cluster,omitempty" jsonschema:"Optional cluster ID or name."`
		}
		mcp.AddTool(srv, readOnlyTool(
			"list_variables",
			"List Environment Variables",
			"List environment variables configured on a workspace, a cluster, or the caller's profile.",
		), func(ctx context.Context, _ *mcp.CallToolRequest, in varListIn) (*mcp.CallToolResult, any, error) {
			switch {
			case in.Workspace != "":
				if !opts.canWrite("workspaces:write", "workspace:manage") {
					return nil, nil, errors.New("token lacks workspaces:write scope to read workspace variables")
				}
				ws, err := c.ResolveWorkspace(ctx, in.Workspace, opts.DefaultTeam)
				if err != nil {
					return nil, nil, err
				}
				vars, err := c.ListWorkspaceVariables(ctx, ws.ID)
				if err != nil {
					return nil, nil, err
				}
				return textResult(vars)
			case in.Cluster != "":
				if !opts.canWrite("clusters:write", "workspace:manage") {
					return nil, nil, errors.New("token lacks clusters:write scope to read cluster variables")
				}
				cl, err := c.ResolveCluster(ctx, in.Cluster, opts.DefaultTeam)
				if err != nil {
					return nil, nil, err
				}
				vars, err := c.ListClusterVariables(ctx, cl.ID)
				if err != nil {
					return nil, nil, err
				}
				return textResult(vars)
			default:
				if !opts.canWrite("account:write") {
					return nil, nil, errors.New("token lacks account:write scope to list profile variables; pass workspace or cluster")
				}
				vars, err := c.ListMyVariables(ctx)
				if err != nil {
					return nil, nil, err
				}
				return textResult(vars)
			}
		})
	}

	if opts.canWrite("workspaces:write", "workspace:manage") {
		type wsCreateIn struct {
			Name        string         `json:"name" jsonschema:"Workspace name."`
			Template    string         `json:"template" jsonschema:"Template UUID or name."`
			Team        string         `json:"team,omitempty" jsonschema:"Optional team name or UUID (defaults to personal team)."`
			Description string         `json:"description,omitempty" jsonschema:"Optional description."`
			CPUm        *int64         `json:"cpu_m,omitempty" jsonschema:"Optional CPU limit in millicores (e.g. 2000 for 2 cores)."`
			MemoryMB    *int64         `json:"memory_mb,omitempty" jsonschema:"Optional memory limit in MiB (e.g. 4096)."`
			GPU         *int64         `json:"gpu,omitempty" jsonschema:"Optional accelerator count."`
			Accelerator string         `json:"accelerator,omitempty" jsonschema:"Optional accelerator class."`
			StorageMB   *int64         `json:"storage_mb,omitempty" jsonschema:"Optional home volume size in MiB."`
			Worker      string         `json:"worker,omitempty" jsonschema:"Optional worker location name or UUID."`
			Start       *bool          `json:"start,omitempty" jsonschema:"Whether to start immediately (default true)."`
			WaitReady   bool           `json:"wait_ready,omitempty" jsonschema:"Wait up to 2 minutes for the workspace to enter running phase."`
			Volumes     []client.Mount `json:"volumes,omitempty" jsonschema:"Optional volumes to mount from the start."`
		}
		mcp.AddTool(srv, writeTool(
			"create_workspace",
			"Create Workspace",
			"Create a new development workspace from a template, optionally waiting until it is running.",
			false, false,
		), func(ctx context.Context, _ *mcp.CallToolRequest, in wsCreateIn) (*mcp.CallToolResult, any, error) {
			teamRef := cmp.Or(in.Team, opts.DefaultTeam)
			tpl, err := c.ResolveTemplate(ctx, in.Template, teamRef)
			if err != nil {
				return nil, nil, err
			}
			req := client.WorkspaceCreate{
				Name:        in.Name,
				Description: in.Description,
				TemplateID:  tpl.ID,
				CPUm:        in.CPUm,
				MemoryMB:    in.MemoryMB,
				GPU:         in.GPU,
				Accelerator: in.Accelerator,
				StorageMB:   in.StorageMB,
				Volumes:     in.Volumes,
				Start:       in.Start,
			}
			if teamRef != "" {
				tid, err := c.ResolveTeam(ctx, teamRef)
				if err != nil {
					return nil, nil, err
				}
				req.TeamID = &tid
			}
			if in.Worker != "" {
				wid, err := c.ResolveLocation(ctx, in.Worker)
				if err != nil {
					return nil, nil, err
				}
				req.WorkerID = &wid
			}
			ws, err := c.CreateWorkspace(ctx, req)
			if err != nil {
				return nil, nil, err
			}
			if in.WaitReady && (in.Start == nil || *in.Start) {
				wctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
				defer cancel()
				ws, err = c.WaitWorkspace(wctx, ws.ID, "running")
				if err != nil {
					return nil, nil, err
				}
			}
			return textResult(ws)
		})

		type wsUpdateIn struct {
			Workspace    string  `json:"workspace" jsonschema:"Workspace ID, name, or team/name."`
			Name         *string `json:"name,omitempty" jsonschema:"New name."`
			Description  *string `json:"description,omitempty" jsonschema:"New description."`
			CPUm         *int64  `json:"cpu_m,omitempty" jsonschema:"New CPU limit in millicores."`
			MemoryMB     *int64  `json:"memory_mb,omitempty" jsonschema:"New memory limit in MiB."`
			GPU          *int64  `json:"gpu,omitempty" jsonschema:"New GPU count."`
			Accelerator  *string `json:"accelerator,omitempty" jsonschema:"New accelerator class."`
			IdleTimeoutS *int64  `json:"idle_timeout_s,omitempty" jsonschema:"New idle timeout in seconds (0 disables where allowed)."`
		}
		mcp.AddTool(srv, writeTool(
			"update_workspace",
			"Update Workspace",
			"Change resources, name, description or idle timeout of a workspace.",
			false, true,
		), func(ctx context.Context, _ *mcp.CallToolRequest, in wsUpdateIn) (*mcp.CallToolResult, any, error) {
			ws, err := c.ResolveWorkspace(ctx, in.Workspace, opts.DefaultTeam)
			if err != nil {
				return nil, nil, err
			}
			updated, err := c.UpdateWorkspace(ctx, ws.ID, client.WorkspaceUpdate{
				Name: in.Name, Description: in.Description, CPUm: in.CPUm, MemoryMB: in.MemoryMB,
				GPU: in.GPU, Accelerator: in.Accelerator, IdleTimeoutS: in.IdleTimeoutS,
			})
			if err != nil {
				return nil, nil, err
			}
			return textResult(updated)
		})

		type varMutateIn struct {
			Workspace string `json:"workspace,omitempty" jsonschema:"Target workspace ID or name (omit to edit profile variable)."`
			Cluster   string `json:"cluster,omitempty" jsonschema:"Target cluster ID or name."`
			Name      string `json:"name" jsonschema:"Environment variable name (letters, digits, underscores)."`
			Value     string `json:"value,omitempty" jsonschema:"Variable value when setting; ignored when delete is true."`
			Delete    bool   `json:"delete,omitempty" jsonschema:"Set true to delete the variable."`
		}
		mcp.AddTool(srv, writeTool(
			"set_variable",
			"Set or Delete Environment Variable",
			"Set or remove an environment variable on a workspace, a cluster or the caller's profile.",
			false, true,
		), func(ctx context.Context, _ *mcp.CallToolRequest, in varMutateIn) (*mcp.CallToolResult, any, error) {
			switch {
			case in.Workspace != "":
				ws, err := c.ResolveWorkspace(ctx, in.Workspace, opts.DefaultTeam)
				if err != nil {
					return nil, nil, err
				}
				if in.Delete {
					if err := c.DeleteWorkspaceVariable(ctx, ws.ID, in.Name); err != nil {
						return nil, nil, err
					}
					return textResult(map[string]string{"deleted": in.Name})
				}
				v, err := c.SetWorkspaceVariable(ctx, ws.ID, in.Name, in.Value)
				if err != nil {
					return nil, nil, err
				}
				return textResult(v)
			case in.Cluster != "":
				cl, err := c.ResolveCluster(ctx, in.Cluster, opts.DefaultTeam)
				if err != nil {
					return nil, nil, err
				}
				if in.Delete {
					if err := c.DeleteClusterVariable(ctx, cl.ID, in.Name); err != nil {
						return nil, nil, err
					}
					return textResult(map[string]string{"deleted": in.Name})
				}
				v, err := c.SetClusterVariable(ctx, cl.ID, in.Name, in.Value)
				if err != nil {
					return nil, nil, err
				}
				return textResult(v)
			default:
				if in.Delete {
					if err := c.DeleteMyVariable(ctx, in.Name); err != nil {
						return nil, nil, err
					}
					return textResult(map[string]string{"deleted": in.Name})
				}
				v, err := c.SetMyVariable(ctx, in.Name, in.Value)
				if err != nil {
					return nil, nil, err
				}
				return textResult(v)
			}
		})
	}

	if opts.canWrite("workspaces:write", "workspace:maintain", "workspace:manage") {
		type wsPowerIn struct {
			Workspace string `json:"workspace" jsonschema:"Workspace ID, name, or team/name."`
			Action    string `json:"action" jsonschema:"Action to perform: start, stop, or restart."`
			Wait      bool   `json:"wait,omitempty" jsonschema:"Wait up to 2 minutes for target phase."`
		}
		mcp.AddTool(srv, writeTool(
			"set_workspace_power",
			"Start, Stop or Restart Workspace",
			"Start, stop or restart a workspace, optionally waiting for convergence.",
			false, true,
		), func(ctx context.Context, _ *mcp.CallToolRequest, in wsPowerIn) (*mcp.CallToolResult, any, error) {
			ws, err := c.ResolveWorkspace(ctx, in.Workspace, opts.DefaultTeam)
			if err != nil {
				return nil, nil, err
			}
			wctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
			defer cancel()
			switch in.Action {
			case "start":
				ws, err = c.StartWorkspace(wctx, ws.ID)
				if err == nil && in.Wait {
					ws, err = c.WaitWorkspace(wctx, ws.ID, "running")
				}
			case "stop":
				ws, err = c.StopWorkspace(wctx, ws.ID)
				if err == nil && in.Wait {
					ws, err = c.WaitWorkspace(wctx, ws.ID, "stopped")
				}
			case "restart":
				if ws.Phase != "stopped" {
					if _, err = c.StopWorkspace(wctx, ws.ID); err != nil {
						return nil, nil, err
					}
					if _, err = c.WaitWorkspace(wctx, ws.ID, "stopped"); err != nil {
						return nil, nil, err
					}
				}
				ws, err = c.StartWorkspace(wctx, ws.ID)
				if err == nil && in.Wait {
					ws, err = c.WaitWorkspace(wctx, ws.ID, "running")
				}
			default:
				return nil, nil, fmt.Errorf("unsupported action %q (want start, stop, or restart)", in.Action)
			}
			if err != nil {
				return nil, nil, err
			}
			return textResult(ws)
		})

		type wsDeleteIn struct {
			Workspace string `json:"workspace" jsonschema:"Workspace ID, name, or team/name to delete."`
		}
		mcp.AddTool(srv, writeTool(
			"delete_workspace",
			"Delete Workspace",
			"Permanently delete a workspace and its auto-deleted home volume.",
			true, true,
		), func(ctx context.Context, _ *mcp.CallToolRequest, in wsDeleteIn) (*mcp.CallToolResult, any, error) {
			ws, err := c.ResolveWorkspace(ctx, in.Workspace, opts.DefaultTeam)
			if err != nil {
				return nil, nil, err
			}
			if err := c.DeleteWorkspace(ctx, ws.ID); err != nil {
				return nil, nil, err
			}
			return textResult(map[string]string{"deleted": ws.ID, "name": ws.Name})
		})
	}

	// Workspace Sidecar File & Task tools (minting a workspace gateway token requires workspaces:write or workspace:manage).
	if opts.AllowWorkspaceFiles && (opts.hasScope("workspaces:write") || opts.hasPerm("workspace:manage")) {
		type fileListIn struct {
			Workspace string `json:"workspace,omitempty" jsonschema:"Workspace ID or name."`
			Path      string `json:"path,omitempty" jsonschema:"Absolute path inside a mounted volume; empty lists mounted volumes."`
		}
		mcp.AddTool(srv, readOnlyTool(
			"workspace_list_files",
			"List Workspace Files",
			"List mounted volumes or directory entries inside a running workspace.",
		), func(ctx context.Context, _ *mcp.CallToolRequest, in fileListIn) (*mcp.CallToolResult, any, error) {
			ref, err := resolveWSRef(in.Workspace, opts)
			if err != nil {
				return nil, nil, err
			}
			ws, err := c.ResolveWorkspace(ctx, ref, opts.DefaultTeam)
			if err != nil {
				return nil, nil, err
			}
			listing, err := c.Sidecar(ws.ID).ListFiles(ctx, in.Path)
			if err != nil {
				return nil, nil, err
			}
			return textResult(listing)
		})

		type fileReadIn struct {
			Workspace string `json:"workspace,omitempty" jsonschema:"Workspace ID or name."`
			Path      string `json:"path" jsonschema:"Absolute file path inside a workspace volume."`
			MaxBytes  int64  `json:"max_bytes,omitempty" jsonschema:"Maximum bytes to read (default 65536, max 524288)."`
		}
		mcp.AddTool(srv, readOnlyTool(
			"workspace_read_file",
			"Read Workspace File",
			"Read text content from a file inside a running workspace's mounted volume.",
		), func(ctx context.Context, _ *mcp.CallToolRequest, in fileReadIn) (*mcp.CallToolResult, any, error) {
			ref, err := resolveWSRef(in.Workspace, opts)
			if err != nil {
				return nil, nil, err
			}
			ws, err := c.ResolveWorkspace(ctx, ref, opts.DefaultTeam)
			if err != nil {
				return nil, nil, err
			}
			limit := in.MaxBytes
			if limit <= 0 {
				limit = 64 << 10
			}
			limit = min(limit, 512<<10)
			data, truncated, err := c.Sidecar(ws.ID).ReadFile(ctx, in.Path, limit)
			if err != nil {
				return nil, nil, err
			}
			return textResult(map[string]any{
				"path":      in.Path,
				"content":   string(data),
				"bytes":     len(data),
				"truncated": truncated,
			})
		})

		type taskIn struct {
			Workspace string `json:"workspace,omitempty" jsonschema:"Workspace ID or name."`
			Task      string `json:"task,omitempty" jsonschema:"Optional task name to fetch its full or tailed log."`
			TailBytes int64  `json:"tail_bytes,omitempty" jsonschema:"Optional max trailing bytes when reading a single task log."`
		}
		mcp.AddTool(srv, readOnlyTool(
			"workspace_get_tasks",
			"Get Workspace Tasks & Logs",
			"List startup/provisioning tasks of a running workspace, or fetch the log output of a named task.",
		), func(ctx context.Context, _ *mcp.CallToolRequest, in taskIn) (*mcp.CallToolResult, any, error) {
			ref, err := resolveWSRef(in.Workspace, opts)
			if err != nil {
				return nil, nil, err
			}
			ws, err := c.ResolveWorkspace(ctx, ref, opts.DefaultTeam)
			if err != nil {
				return nil, nil, err
			}
			sc := c.Sidecar(ws.ID)
			if in.Task != "" {
				logOut, err := sc.GetTaskLog(ctx, in.Task, in.TailBytes)
				if err != nil {
					return nil, nil, err
				}
				return textResult(logOut)
			}
			tasks, err := sc.ListTasks(ctx)
			if err != nil {
				return nil, nil, err
			}
			return textResult(tasks)
		})

		if !opts.ReadOnly {
			type fileWriteIn struct {
				Workspace string `json:"workspace,omitempty" jsonschema:"Workspace ID or name."`
				Path      string `json:"path" jsonschema:"Absolute file path inside a workspace volume."`
				Content   string `json:"content" jsonschema:"UTF-8 text content to write."`
				Overwrite bool   `json:"overwrite,omitempty" jsonschema:"Replace an existing file at path."`
			}
			mcp.AddTool(srv, writeTool(
				"workspace_write_file",
				"Write Workspace File",
				"Atomically write text content to a file inside a running workspace's volume.",
				false, true,
			), func(ctx context.Context, _ *mcp.CallToolRequest, in fileWriteIn) (*mcp.CallToolResult, any, error) {
				ref, err := resolveWSRef(in.Workspace, opts)
				if err != nil {
					return nil, nil, err
				}
				ws, err := c.ResolveWorkspace(ctx, ref, opts.DefaultTeam)
				if err != nil {
					return nil, nil, err
				}
				if err := c.Sidecar(ws.ID).Upload(ctx, in.Path, bytes.NewReader([]byte(in.Content)), in.Overwrite); err != nil {
					return nil, nil, err
				}
				return textResult(map[string]any{"written": in.Path, "bytes": len(in.Content)})
			})

			type fileDeleteIn struct {
				Workspace string `json:"workspace,omitempty" jsonschema:"Workspace ID or name."`
				Path      string `json:"path" jsonschema:"Absolute file or directory path inside a workspace volume."`
			}
			mcp.AddTool(srv, writeTool(
				"workspace_delete_file",
				"Delete Workspace File or Folder",
				"Delete a file or directory inside a running workspace's volume.",
				true, true,
			), func(ctx context.Context, _ *mcp.CallToolRequest, in fileDeleteIn) (*mcp.CallToolResult, any, error) {
				ref, err := resolveWSRef(in.Workspace, opts)
				if err != nil {
					return nil, nil, err
				}
				ws, err := c.ResolveWorkspace(ctx, ref, opts.DefaultTeam)
				if err != nil {
					return nil, nil, err
				}
				if err := c.Sidecar(ws.ID).DeleteFile(ctx, in.Path); err != nil {
					return nil, nil, err
				}
				return textResult(map[string]string{"deleted": in.Path})
			})
		}
	}

	// Local SSH command execution (enabled only in CLI stdio mode).
	if opts.Exec != nil && opts.canWrite("workspaces:write", "workspace:manage") {
		type execIn struct {
			Workspace      string `json:"workspace,omitempty" jsonschema:"Workspace ID or name."`
			Command        string `json:"command" jsonschema:"Shell command to execute inside the workspace container."`
			TimeoutSeconds int    `json:"timeout_seconds,omitempty" jsonschema:"Execution timeout in seconds (default 60, max 600)."`
		}
		mcp.AddTool(srv, writeTool(
			"workspace_exec",
			"Execute Command in Workspace",
			"Execute a non-interactive shell command inside a running workspace over an authenticated SSH tunnel.",
			true, false,
		), func(ctx context.Context, _ *mcp.CallToolRequest, in execIn) (*mcp.CallToolResult, any, error) {
			ref, err := resolveWSRef(in.Workspace, opts)
			if err != nil {
				return nil, nil, err
			}
			ws, err := c.ResolveWorkspace(ctx, ref, opts.DefaultTeam)
			if err != nil {
				return nil, nil, err
			}
			sec := in.TimeoutSeconds
			if sec <= 0 {
				sec = 60
			}
			sec = min(sec, 600)
			res, err := opts.Exec(ctx, ws.ID, in.Command, time.Duration(sec)*time.Second)
			if err != nil {
				return nil, nil, err
			}
			return textResult(res)
		})
	}

	// Volumes
	if opts.canRead("volumes:read", "storage:read", "storage:maintain", "storage:manage") {
		type volListIn struct {
			Team  string `json:"team,omitempty" jsonschema:"Optional team name or UUID."`
			Query string `json:"query,omitempty" jsonschema:"Optional search query."`
			All   bool   `json:"all,omitempty" jsonschema:"List across all teams (requires storage:read)."`
		}
		mcp.AddTool(srv, readOnlyTool(
			"list_volumes",
			"List Volumes",
			"List persistent volumes and their mount/archive state.",
		), func(ctx context.Context, _ *mcp.CallToolRequest, in volListIn) (*mcp.CallToolResult, any, error) {
			vo := client.VolumeListOptions{ListOptions: client.ListOptions{Limit: 100, Q: in.Query, All: in.All}}
			teamRef := cmp.Or(in.Team, opts.DefaultTeam)
			if teamRef != "" && !in.All {
				tid, err := c.ResolveTeam(ctx, teamRef)
				if err != nil {
					return nil, nil, err
				}
				vo.TeamID = &tid
			}
			page, err := c.ListVolumes(ctx, vo)
			if err != nil {
				return nil, nil, err
			}
			return textResult(page)
		})
	}

	if opts.canWrite("volumes:write", "storage:maintain", "storage:manage") {
		fullVolumeWrite := opts.canWrite("volumes:write", "storage:manage")
		type volManageIn struct {
			Action string `json:"action" jsonschema:"Operation: create, resize, clone, archive, restore, or delete."`
			Volume string `json:"volume,omitempty" jsonschema:"Target volume ID or name (for resize, clone, archive, restore, delete)."`
			Name   string `json:"name,omitempty" jsonschema:"Name for create or clone."`
			SizeMB int64  `json:"size_mb,omitempty" jsonschema:"Size in MiB for create, resize or clone."`
			Class  string `json:"class,omitempty" jsonschema:"Optional storage class for create."`
			Shared bool   `json:"shared,omitempty" jsonschema:"Allow shared RWX mounts when creating."`
			Team   string `json:"team,omitempty" jsonschema:"Optional team for create."`
			Worker string `json:"worker,omitempty" jsonschema:"Optional worker for create."`
		}
		volDesc := "Archive, restore or delete a persistent volume."
		if fullVolumeWrite {
			volDesc = "Create, resize, clone, archive, restore or delete a persistent volume."
		}
		mcp.AddTool(srv, writeTool(
			"manage_volume",
			"Create or Manage Volume",
			volDesc,
			true, false,
		), func(ctx context.Context, _ *mcp.CallToolRequest, in volManageIn) (*mcp.CallToolResult, any, error) {
			teamRef := cmp.Or(in.Team, opts.DefaultTeam)
			switch in.Action {
			case "create":
				if !fullVolumeWrite {
					return nil, nil, errors.New("token lacks volumes:write scope or storage:manage permission to create volumes")
				}
				req := client.VolumeCreate{Name: in.Name, SizeMB: in.SizeMB, Class: in.Class, Shared: in.Shared}
				if teamRef != "" {
					tid, err := c.ResolveTeam(ctx, teamRef)
					if err != nil {
						return nil, nil, err
					}
					req.TeamID = &tid
				}
				if in.Worker != "" {
					wid, err := c.ResolveLocation(ctx, in.Worker)
					if err != nil {
						return nil, nil, err
					}
					req.WorkerID = &wid
				}
				vol, err := c.CreateVolume(ctx, req)
				if err != nil {
					return nil, nil, err
				}
				return textResult(vol)
			case "resize":
				if !fullVolumeWrite {
					return nil, nil, errors.New("token lacks volumes:write scope or storage:manage permission to resize volumes")
				}
				vol, err := c.ResolveVolume(ctx, in.Volume, teamRef)
				if err != nil {
					return nil, nil, err
				}
				updated, err := c.UpdateVolume(ctx, vol.ID, client.VolumeUpdate{SizeMB: &in.SizeMB})
				if err != nil {
					return nil, nil, err
				}
				return textResult(updated)
			case "clone":
				if !fullVolumeWrite {
					return nil, nil, errors.New("token lacks volumes:write scope or storage:manage permission to clone volumes")
				}
				vol, err := c.ResolveVolume(ctx, in.Volume, teamRef)
				if err != nil {
					return nil, nil, err
				}
				cloneReq := client.VolumeClone{Name: in.Name}
				if in.SizeMB > 0 {
					cloneReq.SizeMB = &in.SizeMB
				}
				cloned, err := c.CloneVolume(ctx, vol.ID, cloneReq)
				if err != nil {
					return nil, nil, err
				}
				return textResult(cloned)
			case "archive":
				vol, err := c.ResolveVolume(ctx, in.Volume, teamRef)
				if err != nil {
					return nil, nil, err
				}
				out, err := c.ArchiveVolume(ctx, vol.ID)
				if err != nil {
					return nil, nil, err
				}
				return textResult(out)
			case "restore":
				vol, err := c.ResolveVolume(ctx, in.Volume, teamRef)
				if err != nil {
					return nil, nil, err
				}
				out, err := c.RestoreVolume(ctx, vol.ID)
				if err != nil {
					return nil, nil, err
				}
				return textResult(out)
			case "delete":
				vol, err := c.ResolveVolume(ctx, in.Volume, teamRef)
				if err != nil {
					return nil, nil, err
				}
				if err := c.DeleteVolume(ctx, vol.ID); err != nil {
					return nil, nil, err
				}
				return textResult(map[string]string{"deleted": vol.ID})
			default:
				return nil, nil, fmt.Errorf("unsupported volume action %q", in.Action)
			}
		})
	}

	// Clusters
	if opts.canRead("clusters:read", "workspace:read", "workspace:maintain", "workspace:manage") {
		type clListIn struct {
			Team  string `json:"team,omitempty" jsonschema:"Optional team name or UUID."`
			Query string `json:"query,omitempty" jsonschema:"Optional search query."`
			All   bool   `json:"all,omitempty" jsonschema:"List across all teams."`
		}
		mcp.AddTool(srv, readOnlyTool(
			"list_clusters",
			"List Multi-Node Clusters",
			"List gang-scheduled multi-node workspace clusters and their node phases.",
		), func(ctx context.Context, _ *mcp.CallToolRequest, in clListIn) (*mcp.CallToolResult, any, error) {
			co := client.ClusterListOptions{ListOptions: client.ListOptions{Limit: 100, Q: in.Query, All: in.All}}
			teamRef := cmp.Or(in.Team, opts.DefaultTeam)
			if teamRef != "" && !in.All {
				tid, err := c.ResolveTeam(ctx, teamRef)
				if err != nil {
					return nil, nil, err
				}
				co.TeamID = &tid
			}
			page, err := c.ListClusters(ctx, co)
			if err != nil {
				return nil, nil, err
			}
			return textResult(page)
		})
	}

	if opts.canWrite("clusters:write", "workspace:maintain", "workspace:manage") {
		fullClusterWrite := opts.canWrite("clusters:write", "workspace:manage")
		type clManageIn struct {
			Action      string `json:"action" jsonschema:"Operation: create, scale, start, stop, or delete."`
			Cluster     string `json:"cluster,omitempty" jsonschema:"Cluster ID or name (for scale, start, stop, delete)."`
			Name        string `json:"name,omitempty" jsonschema:"Cluster name (for create)."`
			Template    string `json:"template,omitempty" jsonschema:"Template UUID or name (for create)."`
			Size        int64  `json:"size,omitempty" jsonschema:"Number of nodes (>= 2) for create or scale."`
			CPUm        *int64 `json:"cpu_m,omitempty" jsonschema:"CPU per node in millicores."`
			MemoryMB    *int64 `json:"memory_mb,omitempty" jsonschema:"Memory per node in MiB."`
			GPU         *int64 `json:"gpu,omitempty" jsonschema:"GPUs per node."`
			Accelerator string `json:"accelerator,omitempty" jsonschema:"Accelerator class."`
			Team        string `json:"team,omitempty" jsonschema:"Optional team name or UUID."`
		}
		clDesc := "Start, stop or delete a multi-node workspace cluster."
		if fullClusterWrite {
			clDesc = "Create, scale, start, stop or delete a multi-node workspace cluster."
		}
		mcp.AddTool(srv, writeTool(
			"manage_cluster",
			"Create or Manage Cluster",
			clDesc,
			true, false,
		), func(ctx context.Context, _ *mcp.CallToolRequest, in clManageIn) (*mcp.CallToolResult, any, error) {
			teamRef := cmp.Or(in.Team, opts.DefaultTeam)
			switch in.Action {
			case "create":
				if !fullClusterWrite {
					return nil, nil, errors.New("token lacks clusters:write scope or workspace:manage permission to create clusters")
				}
				tpl, err := c.ResolveTemplate(ctx, in.Template, teamRef)
				if err != nil {
					return nil, nil, err
				}
				req := client.ClusterCreate{
					Name: in.Name, TemplateID: tpl.ID, Size: in.Size,
					CPUm: in.CPUm, MemoryMB: in.MemoryMB, GPU: in.GPU, Accelerator: in.Accelerator,
				}
				if teamRef != "" {
					tid, err := c.ResolveTeam(ctx, teamRef)
					if err != nil {
						return nil, nil, err
					}
					req.TeamID = &tid
				}
				cl, err := c.CreateCluster(ctx, req)
				if err != nil {
					return nil, nil, err
				}
				return textResult(cl)
			case "scale":
				if !fullClusterWrite {
					return nil, nil, errors.New("token lacks clusters:write scope or workspace:manage permission to scale clusters")
				}
				cl, err := c.ResolveCluster(ctx, in.Cluster, teamRef)
				if err != nil {
					return nil, nil, err
				}
				updated, err := c.UpdateCluster(ctx, cl.ID, client.ClusterUpdate{Size: &in.Size})
				if err != nil {
					return nil, nil, err
				}
				return textResult(updated)
			case "start":
				cl, err := c.ResolveCluster(ctx, in.Cluster, teamRef)
				if err != nil {
					return nil, nil, err
				}
				updated, err := c.StartCluster(ctx, cl.ID)
				if err != nil {
					return nil, nil, err
				}
				return textResult(updated)
			case "stop":
				cl, err := c.ResolveCluster(ctx, in.Cluster, teamRef)
				if err != nil {
					return nil, nil, err
				}
				updated, err := c.StopCluster(ctx, cl.ID)
				if err != nil {
					return nil, nil, err
				}
				return textResult(updated)
			case "delete":
				cl, err := c.ResolveCluster(ctx, in.Cluster, teamRef)
				if err != nil {
					return nil, nil, err
				}
				if err := c.DeleteCluster(ctx, cl.ID); err != nil {
					return nil, nil, err
				}
				return textResult(map[string]string{"deleted": cl.ID})
			default:
				return nil, nil, fmt.Errorf("unsupported cluster action %q", in.Action)
			}
		})
	}

	// Template validation & authoring
	if opts.canRead("templates:read", "template:author", "template:review", "template:manage") {
		type checkIn struct {
			Source string `json:"source" jsonschema:"YAML or JSON source document in the IDEKube template language."`
		}
		mcp.AddTool(srv, readOnlyTool(
			"check_template",
			"Validate Template Source",
			"Validate an IDEKube template YAML/JSON document and return parsed spec and any diagnostics.",
		), func(ctx context.Context, _ *mcp.CallToolRequest, in checkIn) (*mcp.CallToolResult, any, error) {
			res, err := c.CheckTemplate(ctx, in.Source)
			if err != nil {
				return nil, nil, err
			}
			return textResult(res)
		})
	}

	if opts.canWrite("templates:write") && (opts.hasPerm("template:author") || opts.hasPerm("template:manage")) {
		type saveTplIn struct {
			Template string `json:"template,omitempty" jsonschema:"Existing template UUID or name to update draft; omit to create a new template."`
			Source   string `json:"source" jsonschema:"Template YAML/JSON source."`
			Team     string `json:"team,omitempty" jsonschema:"Team for a new template."`
			Global   bool   `json:"global,omitempty" jsonschema:"Create as a global platform template (requires template:manage)."`
			Submit   bool   `json:"submit,omitempty" jsonschema:"Also submit the draft revision for review/publication."`
		}
		mcp.AddTool(srv, writeTool(
			"save_template_draft",
			"Create or Save Template Draft",
			"Create a template or update its draft revision source, optionally submitting it for review.",
			false, true,
		), func(ctx context.Context, _ *mcp.CallToolRequest, in saveTplIn) (*mcp.CallToolResult, any, error) {
			teamRef := cmp.Or(in.Team, opts.DefaultTeam)
			var tpl client.Template
			var err error
			if strings.TrimSpace(in.Template) == "" {
				req := client.TemplateCreate{Global: in.Global, Source: in.Source}
				if !in.Global && teamRef != "" {
					tid, err := c.ResolveTeam(ctx, teamRef)
					if err != nil {
						return nil, nil, err
					}
					req.TeamID = &tid
				}
				tpl, err = c.CreateTemplate(ctx, req)
			} else {
				var existing client.Template
				existing, err = c.ResolveTemplate(ctx, in.Template, teamRef)
				if err == nil {
					tpl, err = c.SaveTemplateDraft(ctx, existing.ID, in.Source)
				}
			}
			if err != nil {
				return nil, nil, err
			}
			if in.Submit && tpl.Open != nil {
				tpl, err = c.SubmitTemplateRevision(ctx, tpl.ID, tpl.Open.Number)
				if err != nil {
					return nil, nil, err
				}
			}
			return textResult(tpl)
		})
	}

	// Administrative Diagnostic Tools (read-only, gated on AllowAdminTools + permission)
	if opts.AllowAdminTools {
		if opts.hasPerm("worker:read") {
			type wkIn struct {
				Worker   string `json:"worker,omitempty" jsonschema:"Optional worker name or UUID to fetch recent agent logs."`
				LogLimit int    `json:"log_limit,omitempty" jsonschema:"Max agent log lines when worker is specified (default 50)."`
			}
			mcp.AddTool(srv, readOnlyTool(
				"admin_inspect_workers",
				"Admin: Inspect Workers & Agent Logs",
				"List cluster workers with capacity, allocation and shortfalls, or fetch recent agent logs for a worker.",
			), func(ctx context.Context, _ *mcp.CallToolRequest, in wkIn) (*mcp.CallToolResult, any, error) {
				if strings.TrimSpace(in.Worker) != "" {
					wk, err := c.ResolveWorker(ctx, in.Worker)
					if err != nil {
						return nil, nil, err
					}
					lim := in.LogLimit
					if lim <= 0 {
						lim = 50
					}
					logs, err := c.ListWorkerLogs(ctx, wk.ID, "", lim)
					if err != nil {
						return nil, nil, err
					}
					return textResult(map[string]any{"worker": wk, "logs": logs})
				}
				workers, err := c.ListWorkers(ctx, "")
				if err != nil {
					return nil, nil, err
				}
				return textResult(workers)
			})
		}

		if opts.hasPerm("worker:read") || opts.hasPerm("workspace:read") || opts.hasPerm("workspace:maintain") || opts.hasPerm("storage:read") || opts.hasPerm("storage:maintain") {
			type usageIn struct {
				Kind string `json:"kind" jsonschema:"Resource usage view: nodes, workspaces, or volumes."`
			}
			mcp.AddTool(srv, readOnlyTool(
				"admin_inspect_usage",
				"Admin: Inspect Cluster & Resource Usage",
				"Inspect live Kubernetes node usage, top CPU/memory workspaces, or fullest mounted volumes.",
			), func(ctx context.Context, _ *mcp.CallToolRequest, in usageIn) (*mcp.CallToolResult, any, error) {
				switch in.Kind {
				case "nodes":
					out, err := c.ListNodeUsage(ctx)
					if err != nil {
						return nil, nil, err
					}
					return textResult(out)
				case "workspaces":
					out, err := c.ListTopWorkspaces(ctx, "cpu", 50)
					if err != nil {
						return nil, nil, err
					}
					return textResult(out)
				case "volumes":
					out, err := c.ListTopVolumes(ctx, 50)
					if err != nil {
						return nil, nil, err
					}
					return textResult(out)
				default:
					return nil, nil, fmt.Errorf("unknown usage kind %q (want nodes, workspaces, or volumes)", in.Kind)
				}
			})
		}

		if opts.hasPerm("job:read") {
			type jobIn struct {
				Status string `json:"status,omitempty" jsonschema:"Optional job status filter: queued, running, succeeded, failed, cancelled."`
				Kind   string `json:"kind,omitempty" jsonschema:"Optional job kind filter."`
			}
			mcp.AddTool(srv, readOnlyTool(
				"admin_inspect_jobs",
				"Admin: Inspect Background Jobs",
				"List background jobs and scheduled job kinds across the control plane.",
			), func(ctx context.Context, _ *mcp.CallToolRequest, in jobIn) (*mcp.CallToolResult, any, error) {
				jobsPage, err := c.ListJobs(ctx, client.ListOptions{Limit: 50}, in.Status, in.Kind)
				if err != nil {
					return nil, nil, err
				}
				kinds, err := c.ListJobKinds(ctx)
				if err != nil {
					return nil, nil, err
				}
				return textResult(map[string]any{"jobs": jobsPage, "kinds": kinds})
			})
		}

		if opts.hasPerm("audit:read") {
			type auditIn struct {
				Action string `json:"action,omitempty" jsonschema:"Optional exact audit action filter, e.g. workspace.create."`
				Query  string `json:"query,omitempty" jsonschema:"Optional actor or target search query."`
				Limit  int    `json:"limit,omitempty" jsonschema:"Maximum records (default 50)."`
			}
			mcp.AddTool(srv, readOnlyTool(
				"admin_query_audit",
				"Admin: Query Audit Log",
				"Query platform audit records by action, actor or target.",
			), func(ctx context.Context, _ *mcp.CallToolRequest, in auditIn) (*mcp.CallToolResult, any, error) {
				lim := in.Limit
				if lim <= 0 {
					lim = 50
				}
				page, err := c.ListAuditLogs(ctx, client.AuditListOptions{
					ListOptions: client.ListOptions{Limit: lim, Q: in.Query},
					Action:      in.Action,
				})
				if err != nil {
					return nil, nil, err
				}
				return textResult(page)
			})
		}
	}
}
