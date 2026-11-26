package mcpserver

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/idekube-project/idekube-platform/backend/client"
)

func jsonResource(uri string, v any) (*mcp.ReadResourceResult, error) {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return nil, err
	}
	return &mcp.ReadResourceResult{
		Contents: []*mcp.ResourceContents{{
			URI:      uri,
			MIMEType: "application/json",
			Text:     string(raw),
		}},
	}, nil
}

func registerResources(srv *mcp.Server, c *client.Client, opts Options) {
	srv.AddResource(&mcp.Resource{
		URI:         "idekube://me",
		Name:        "Current Account",
		Description: "Authenticated IDEKube user profile, roles, permissions and token scopes.",
		MIMEType:    "application/json",
	}, func(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		me, err := c.Me(ctx)
		if err != nil {
			return nil, err
		}
		return jsonResource(req.Params.URI, me)
	})

	if opts.canRead("teams:read", "team:read", "team:manage") {
		srv.AddResource(&mcp.Resource{
			URI:         "idekube://teams",
			Name:        "Teams",
			Description: "Teams the authenticated user belongs to.",
			MIMEType:    "application/json",
		}, func(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
			teams, err := c.ListTeams(ctx, client.ListOptions{Limit: 100}, "")
			if err != nil {
				return nil, err
			}
			return jsonResource(req.Params.URI, teams)
		})
	}

	if opts.canRead("workspaces:read", "workspace:read", "workspace:maintain", "workspace:manage") {
		srv.AddResource(&mcp.Resource{
			URI:         "idekube://locations",
			Name:        "Worker Locations",
			Description: "Available worker clusters, accelerator classes and storage classes.",
			MIMEType:    "application/json",
		}, func(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
			locs, err := c.Locations(ctx)
			if err != nil {
				return nil, err
			}
			return jsonResource(req.Params.URI, locs)
		})

		srv.AddResourceTemplate(&mcp.ResourceTemplate{
			URITemplate: "idekube://workspaces/{workspace}",
			Name:        "Workspace Details",
			Description: "Full state, endpoints and resource configuration of a workspace by ID or name.",
			MIMEType:    "application/json",
		}, func(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
			ref := strings.TrimPrefix(req.Params.URI, "idekube://workspaces/")
			if ref == "" {
				return nil, mcp.ResourceNotFoundError(req.Params.URI)
			}
			ws, err := c.ResolveWorkspace(ctx, ref, opts.DefaultTeam)
			if err != nil {
				if client.IsNotFound(err) {
					return nil, mcp.ResourceNotFoundError(req.Params.URI)
				}
				return nil, err
			}
			return jsonResource(req.Params.URI, ws)
		})
	}

	if opts.canRead("templates:read", "template:read", "template:author", "template:review", "template:manage") || opts.canRead("workspaces:read") {
		srv.AddResource(&mcp.Resource{
			URI:         "idekube://templates",
			Name:        "Templates Catalog",
			Description: "Available workspace templates.",
			MIMEType:    "application/json",
		}, func(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
			tpls, err := c.ListTemplates(ctx, client.TemplateListOptions{ListOptions: client.ListOptions{Limit: 100}})
			if err != nil {
				return nil, err
			}
			return jsonResource(req.Params.URI, tpls)
		})

		srv.AddResource(&mcp.Resource{
			URI:         "idekube://template-language",
			Name:        "Template Language Reference",
			Description: "Accelerators, runtimes, examples and active plugin extensions supported by the IDEKube template language.",
			MIMEType:    "application/json",
		}, func(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
			lang, err := c.GetTemplateLanguage(ctx)
			if err != nil {
				return nil, err
			}
			return jsonResource(req.Params.URI, lang)
		})
	}
}

func userMessage(text string) *mcp.PromptMessage {
	return &mcp.PromptMessage{
		Role:    "user",
		Content: &mcp.TextContent{Text: text},
	}
}

func registerPrompts(srv *mcp.Server, opts Options) {
	srv.AddPrompt(&mcp.Prompt{
		Name:        "launch-dev-environment",
		Description: "Select a suitable template, verify quota, and launch a workspace for a task.",
		Arguments: []*mcp.PromptArgument{
			{Name: "task", Description: "What the workspace will be used for (e.g. PyTorch GPU training, Go backend development).", Required: true},
			{Name: "gpu", Description: "Whether GPU acceleration is needed (yes/no).", Required: false},
		},
	}, func(_ context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		task := req.Params.Arguments["task"]
		gpu := cmp.Or(req.Params.Arguments["gpu"], "auto")
		return &mcp.GetPromptResult{
			Description: "Provision an IDEKube workspace",
			Messages: []*mcp.PromptMessage{userMessage(fmt.Sprintf(
				"Help me provision an IDEKube workspace for: %s (GPU preference: %s).\n"+
					"1. Call inspect_teams (with team='personal' or my target team) and list_locations to check available quota, credits and accelerators.\n"+
					"2. Call list_templates to find the best matching template.\n"+
					"3. Propose or call create_workspace with appropriate CPU, memory, GPU and wait_ready=true, then summarize its endpoints.",
				task, gpu,
			))},
		}, nil
	})

	srv.AddPrompt(&mcp.Prompt{
		Name:        "diagnose-workspace",
		Description: "Investigate why a workspace failed to start, stopped unexpectedly, or has failing startup tasks.",
		Arguments: []*mcp.PromptArgument{
			{Name: "workspace", Description: "Workspace name or ID to diagnose.", Required: true},
		},
	}, func(_ context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		ws := req.Params.Arguments["workspace"]
		return &mcp.GetPromptResult{
			Description: "Diagnose workspace state and startup tasks",
			Messages: []*mcp.PromptMessage{userMessage(fmt.Sprintf(
				"Diagnose IDEKube workspace %q:\n"+
					"1. Call get_workspace (with include_usage=true) and inspect phase, desired, status_code, status_message and worker online state.\n"+
					"2. Call inspect_teams on its team to verify quota or credit exhaustion.\n"+
					"3. If running, call workspace_get_tasks to inspect startup task exit codes and logs.\n"+
					"4. Explain the root cause clearly and suggest the concrete fix.",
				ws,
			))},
		}, nil
	})

	srv.AddPrompt(&mcp.Prompt{
		Name:        "author-idekube-template",
		Description: "Draft and validate an IDEKube workspace template using the platform's template language.",
		Arguments: []*mcp.PromptArgument{
			{Name: "requirements", Description: "Image, ports/endpoints, resources and startup tasks needed.", Required: true},
		},
	}, func(_ context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		reqs := req.Params.Arguments["requirements"]
		return &mcp.GetPromptResult{
			Description: "Author and validate an IDEKube template",
			Messages: []*mcp.PromptMessage{userMessage(fmt.Sprintf(
				"Write an IDEKube workspace template for: %s.\n"+
					"1. Read resource idekube://template-language first to see valid examples, runtimes, accelerators and plugin extensions.\n"+
					"2. Draft the YAML template and validate it with check_template until zero problems remain.\n"+
					"3. Present the validated YAML (and only save/submit if asked).",
				reqs,
			))},
		}, nil
	})

	if opts.AllowAdminTools && (opts.hasPerm("worker:read") || opts.hasPerm("job:read")) {
		srv.AddPrompt(&mcp.Prompt{
			Name:        "platform-health-triage",
			Description: "Operator health check across workers, node utilization and background jobs.",
		}, func(_ context.Context, _ *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
			return &mcp.GetPromptResult{
				Description: "IDEKube operator health triage",
				Messages: []*mcp.PromptMessage{userMessage(
					"Run an operator health triage of this IDEKube installation:\n" +
						"1. Call admin_inspect_workers to check offline, cordoned, maintenance or shortfall workers.\n" +
						"2. Call admin_inspect_usage (nodes, workspaces, volumes) to spot resource saturation.\n" +
						"3. Call admin_inspect_jobs (status='failed') to check failing background jobs.\n" +
						"4. Summarize findings by severity and recommended operator actions.",
				)},
			}, nil
		})
	}
}
