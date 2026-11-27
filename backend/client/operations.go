package client

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/google/uuid"
)

func (o ListOptions) values() url.Values {
	q := url.Values{}
	if o.Limit > 0 {
		q.Set("limit", strconv.Itoa(o.Limit))
	}
	if o.Offset > 0 {
		q.Set("offset", strconv.Itoa(o.Offset))
	}
	if o.Q != "" {
		q.Set("q", o.Q)
	}
	if o.All {
		q.Set("all", "true")
	}
	return q
}

// Meta fetches public platform metadata (/v1/meta).
func (c *Client) Meta(ctx context.Context) (map[string]any, error) {
	return GetJSON[map[string]any](ctx, c, "/v1/meta", nil)
}

// Login authenticates with a local username and password.
func (c *Client) Login(ctx context.Context, username, password string) (LoginResult, error) {
	return DoJSON[LoginResult](ctx, c, http.MethodPost, "/v1/auth/login", nil, map[string]string{
		"username": username,
		"password": password,
	})
}

// StartDeviceAuth starts a browser-assisted device authorization flow.
func (c *Client) StartDeviceAuth(ctx context.Context, in DeviceStart) (DeviceChallenge, error) {
	return DoJSON[DeviceChallenge](ctx, c, http.MethodPost, "/v1/auth/device", nil, in)
}

// PollDeviceToken checks whether a pending device sign-in has been approved.
func (c *Client) PollDeviceToken(ctx context.Context, deviceCode string) (APITokenCreated, error) {
	return DoJSON[APITokenCreated](ctx, c, http.MethodPost, "/v1/auth/device/token", nil, map[string]string{
		"device_code": deviceCode,
	})
}

// Me returns the caller's account, effective permissions and token scopes.
func (c *Client) Me(ctx context.Context) (Me, error) {
	return GetJSON[Me](ctx, c, "/v1/users/me", nil)
}

// ListMyTokens lists API tokens belonging to the caller.
func (c *Client) ListMyTokens(ctx context.Context) ([]APIToken, error) {
	return GetJSON[[]APIToken](ctx, c, "/v1/users/me/tokens", nil)
}

// CreateMyToken creates a personal API token (requires a confirmed personal session).
func (c *Client) CreateMyToken(ctx context.Context, in APITokenCreate) (APITokenCreated, error) {
	return DoJSON[APITokenCreated](ctx, c, http.MethodPost, "/v1/users/me/tokens", nil, in)
}

// DeleteMyToken revokes one of the caller's API tokens.
func (c *Client) DeleteMyToken(ctx context.Context, id uuid.UUID) error {
	return DoNoContent(ctx, c, http.MethodDelete, "/v1/users/me/tokens/"+id.String(), nil, nil)
}

// ListMySSHKeys lists SSH public keys on the caller's profile.
func (c *Client) ListMySSHKeys(ctx context.Context) ([]SSHKey, error) {
	return GetJSON[[]SSHKey](ctx, c, "/v1/users/me/ssh-keys", nil)
}

// AddMySSHKey adds an SSH public key to the caller's profile.
func (c *Client) AddMySSHKey(ctx context.Context, in SSHKeyCreate) (SSHKey, error) {
	return DoJSON[SSHKey](ctx, c, http.MethodPost, "/v1/users/me/ssh-keys", nil, in)
}

// DeleteMySSHKey removes an SSH key from the caller's profile.
func (c *Client) DeleteMySSHKey(ctx context.Context, id uuid.UUID) error {
	return DoNoContent(ctx, c, http.MethodDelete, "/v1/users/me/ssh-keys/"+id.String(), nil, nil)
}

// Locations lists workers where new workspaces and volumes may be placed.
func (c *Client) Locations(ctx context.Context) ([]Location, error) {
	return GetJSON[[]Location](ctx, c, "/v1/workers/locations", nil)
}

// WorkspaceListOptions filters workspace listings.
type WorkspaceListOptions struct {
	ListOptions
	Phase      string
	TeamID     *uuid.UUID
	TemplateID *uuid.UUID
}

// ListWorkspaces lists workspaces visible to the caller.
func (c *Client) ListWorkspaces(ctx context.Context, opts WorkspaceListOptions) (Page[Workspace], error) {
	q := opts.values()
	if opts.Phase != "" {
		q.Set("phase", opts.Phase)
	}
	if opts.TeamID != nil {
		q.Set("team_id", opts.TeamID.String())
	}
	if opts.TemplateID != nil {
		q.Set("template_id", opts.TemplateID.String())
	}
	return GetJSON[Page[Workspace]](ctx, c, "/v1/workspaces", q)
}

// GetWorkspace fetches a workspace by ID.
func (c *Client) GetWorkspace(ctx context.Context, id string) (Workspace, error) {
	return GetJSON[Workspace](ctx, c, "/v1/workspaces/"+url.PathEscape(id), nil)
}

// CreateWorkspace creates a new workspace.
func (c *Client) CreateWorkspace(ctx context.Context, in WorkspaceCreate) (Workspace, error) {
	return DoJSON[Workspace](ctx, c, http.MethodPost, "/v1/workspaces", nil, in)
}

// UpdateWorkspace updates an existing workspace.
func (c *Client) UpdateWorkspace(ctx context.Context, id string, in WorkspaceUpdate) (Workspace, error) {
	return DoJSON[Workspace](ctx, c, http.MethodPatch, "/v1/workspaces/"+url.PathEscape(id), nil, in)
}

// StartWorkspace starts a stopped workspace.
func (c *Client) StartWorkspace(ctx context.Context, id string) (Workspace, error) {
	return DoJSON[Workspace](ctx, c, http.MethodPost, "/v1/workspaces/"+url.PathEscape(id)+"/start", nil, nil)
}

// StopWorkspace stops a running workspace.
func (c *Client) StopWorkspace(ctx context.Context, id string) (Workspace, error) {
	return DoJSON[Workspace](ctx, c, http.MethodPost, "/v1/workspaces/"+url.PathEscape(id)+"/stop", nil, nil)
}

// DeleteWorkspace deletes a workspace.
func (c *Client) DeleteWorkspace(ctx context.Context, id string) error {
	return DoNoContent(ctx, c, http.MethodDelete, "/v1/workspaces/"+url.PathEscape(id), nil, nil)
}

// BatchWorkspaces starts, stops or deletes multiple workspaces at once.
func (c *Client) BatchWorkspaces(ctx context.Context, ids []string, action string) (BatchResult, error) {
	return DoJSON[BatchResult](ctx, c, http.MethodPost, "/v1/workspaces/batch", nil, map[string]any{
		"ids": ids, "action": action,
	})
}

// SetWorkspaceMounts replaces the volumes mounted on a workspace.
func (c *Client) SetWorkspaceMounts(ctx context.Context, id string, mounts []Mount) (Workspace, error) {
	return DoJSON[Workspace](ctx, c, http.MethodPut, "/v1/workspaces/"+url.PathEscape(id)+"/mounts", nil, map[string]any{
		"mounts": mounts,
	})
}

// OpenWorkspace mints a short-lived browser ticket URL for a workspace path.
func (c *Client) OpenWorkspace(ctx context.Context, id, targetPath string) (SessionOut, error) {
	if targetPath == "" {
		targetPath = "/"
	}
	return DoJSON[SessionOut](ctx, c, http.MethodPost, "/v1/workspaces/"+url.PathEscape(id)+"/session", nil, map[string]string{
		"path": targetPath,
	})
}

// IssueWorkspaceToken mints a 15-minute gateway token for a workspace's sidecar or SSH tunnel.
func (c *Client) IssueWorkspaceToken(ctx context.Context, id string) (WorkspaceToken, error) {
	return DoJSON[WorkspaceToken](ctx, c, http.MethodPost, "/v1/workspaces/"+url.PathEscape(id)+"/token", nil, nil)
}

// GetWorkspaceUsage fetches live CPU, memory and network usage of a workspace.
func (c *Client) GetWorkspaceUsage(ctx context.Context, id string) (WorkspaceUsed, error) {
	return GetJSON[WorkspaceUsed](ctx, c, "/v1/workspaces/"+url.PathEscape(id)+"/usage", nil)
}

// ListMyVariables lists environment variables on the caller's profile.
func (c *Client) ListMyVariables(ctx context.Context) ([]Variable, error) {
	return GetJSON[[]Variable](ctx, c, "/v1/users/me/variables", nil)
}

// SetMyVariable sets a profile environment variable.
func (c *Client) SetMyVariable(ctx context.Context, name, value string) (Variable, error) {
	return DoJSON[Variable](ctx, c, http.MethodPut, "/v1/users/me/variables/"+url.PathEscape(name), nil, map[string]string{"value": value})
}

// DeleteMyVariable removes a profile environment variable.
func (c *Client) DeleteMyVariable(ctx context.Context, name string) error {
	return DoNoContent(ctx, c, http.MethodDelete, "/v1/users/me/variables/"+url.PathEscape(name), nil, nil)
}

// ListWorkspaceVariables lists environment variables on a workspace.
func (c *Client) ListWorkspaceVariables(ctx context.Context, id string) ([]Variable, error) {
	return GetJSON[[]Variable](ctx, c, "/v1/workspaces/"+url.PathEscape(id)+"/variables", nil)
}

// SetWorkspaceVariable sets an environment variable on a workspace.
func (c *Client) SetWorkspaceVariable(ctx context.Context, id, name, value string) (Variable, error) {
	return DoJSON[Variable](ctx, c, http.MethodPut, "/v1/workspaces/"+url.PathEscape(id)+"/variables/"+url.PathEscape(name), nil, map[string]string{"value": value})
}

// DeleteWorkspaceVariable deletes an environment variable from a workspace.
func (c *Client) DeleteWorkspaceVariable(ctx context.Context, id, name string) error {
	return DoNoContent(ctx, c, http.MethodDelete, "/v1/workspaces/"+url.PathEscape(id)+"/variables/"+url.PathEscape(name), nil, nil)
}

// ListClusterVariables lists environment variables on a cluster.
func (c *Client) ListClusterVariables(ctx context.Context, id string) ([]Variable, error) {
	return GetJSON[[]Variable](ctx, c, "/v1/clusters/"+url.PathEscape(id)+"/variables", nil)
}

// SetClusterVariable sets an environment variable on every node of a cluster.
func (c *Client) SetClusterVariable(ctx context.Context, id, name, value string) (Variable, error) {
	return DoJSON[Variable](ctx, c, http.MethodPut, "/v1/clusters/"+url.PathEscape(id)+"/variables/"+url.PathEscape(name), nil, map[string]string{"value": value})
}

// DeleteClusterVariable deletes an environment variable from a cluster.
func (c *Client) DeleteClusterVariable(ctx context.Context, id, name string) error {
	return DoNoContent(ctx, c, http.MethodDelete, "/v1/clusters/"+url.PathEscape(id)+"/variables/"+url.PathEscape(name), nil, nil)
}

// VolumeListOptions filters volume listings.
type VolumeListOptions struct {
	ListOptions
	TeamID      *uuid.UUID
	WorkspaceID string
	SharedWith  *uuid.UUID
	Archived    string
}

// ListVolumes lists persistent volumes.
func (c *Client) ListVolumes(ctx context.Context, opts VolumeListOptions) (Page[Volume], error) {
	q := opts.values()
	if opts.TeamID != nil {
		q.Set("team_id", opts.TeamID.String())
	}
	if opts.WorkspaceID != "" {
		q.Set("workspace_id", opts.WorkspaceID)
	}
	if opts.SharedWith != nil {
		q.Set("shared_with", opts.SharedWith.String())
	}
	if opts.Archived != "" {
		q.Set("archived", opts.Archived)
	}
	return GetJSON[Page[Volume]](ctx, c, "/v1/volumes", q)
}

// GetVolume fetches a volume by ID.
func (c *Client) GetVolume(ctx context.Context, id string) (Volume, error) {
	return GetJSON[Volume](ctx, c, "/v1/volumes/"+url.PathEscape(id), nil)
}

// CreateVolume creates a new persistent volume.
func (c *Client) CreateVolume(ctx context.Context, in VolumeCreate) (Volume, error) {
	return DoJSON[Volume](ctx, c, http.MethodPost, "/v1/volumes", nil, in)
}

// UpdateVolume renames or grows a volume.
func (c *Client) UpdateVolume(ctx context.Context, id string, in VolumeUpdate) (Volume, error) {
	return DoJSON[Volume](ctx, c, http.MethodPatch, "/v1/volumes/"+url.PathEscape(id), nil, in)
}

// DeleteVolume deletes an unattached volume.
func (c *Client) DeleteVolume(ctx context.Context, id string) error {
	return DoNoContent(ctx, c, http.MethodDelete, "/v1/volumes/"+url.PathEscape(id), nil, nil)
}

// CloneVolume creates a copy of a ready volume on the same worker.
func (c *Client) CloneVolume(ctx context.Context, id string, in VolumeClone) (Volume, error) {
	return DoJSON[Volume](ctx, c, http.MethodPost, "/v1/volumes/"+url.PathEscape(id)+"/clone", nil, in)
}

// ArchiveVolume moves a volume's contents to object storage.
func (c *Client) ArchiveVolume(ctx context.Context, id string) (Volume, error) {
	return DoJSON[Volume](ctx, c, http.MethodPost, "/v1/volumes/"+url.PathEscape(id)+"/archive", nil, nil)
}

// RestoreVolume restores an archived volume back to its worker.
func (c *Client) RestoreVolume(ctx context.Context, id string) (Volume, error) {
	return c.RestoreVolumeTo(ctx, id, nil)
}

// RestoreVolumeTo restores an archived volume to workerID (or its current worker when nil).
func (c *Client) RestoreVolumeTo(ctx context.Context, id string, workerID *uuid.UUID) (Volume, error) {
	var body any
	if workerID != nil {
		body = map[string]uuid.UUID{"worker_id": *workerID}
	}
	return DoJSON[Volume](ctx, c, http.MethodPost, "/v1/volumes/"+url.PathEscape(id)+"/restore", nil, body)
}

// ShareVolume shares a volume with a team ("ro", "rw", or "clone").
func (c *Client) ShareVolume(ctx context.Context, id string, teamID uuid.UUID, access string) (Volume, error) {
	return DoJSON[Volume](ctx, c, http.MethodPut, fmt.Sprintf("/v1/volumes/%s/shares/%s", url.PathEscape(id), teamID), nil, map[string]string{
		"access": access,
	})
}

// UnshareVolume stops sharing a volume with a team.
func (c *Client) UnshareVolume(ctx context.Context, id string, teamID uuid.UUID) error {
	return DoNoContent(ctx, c, http.MethodDelete, fmt.Sprintf("/v1/volumes/%s/shares/%s", url.PathEscape(id), teamID), nil, nil)
}

// ClusterListOptions filters cluster listings.
type ClusterListOptions struct {
	ListOptions
	TeamID *uuid.UUID
}

// ListClusters lists multi-node clusters.
func (c *Client) ListClusters(ctx context.Context, opts ClusterListOptions) (Page[Cluster], error) {
	q := opts.values()
	if opts.TeamID != nil {
		q.Set("team_id", opts.TeamID.String())
	}
	return GetJSON[Page[Cluster]](ctx, c, "/v1/clusters", q)
}

// GetCluster fetches a cluster by ID.
func (c *Client) GetCluster(ctx context.Context, id string) (Cluster, error) {
	return GetJSON[Cluster](ctx, c, "/v1/clusters/"+url.PathEscape(id), nil)
}

// CreateCluster creates a multi-node cluster.
func (c *Client) CreateCluster(ctx context.Context, in ClusterCreate) (Cluster, error) {
	return DoJSON[Cluster](ctx, c, http.MethodPost, "/v1/clusters", nil, in)
}

// UpdateCluster updates or scales a multi-node cluster.
func (c *Client) UpdateCluster(ctx context.Context, id string, in ClusterUpdate) (Cluster, error) {
	return DoJSON[Cluster](ctx, c, http.MethodPatch, "/v1/clusters/"+url.PathEscape(id), nil, in)
}

// StartCluster starts all nodes of a cluster.
func (c *Client) StartCluster(ctx context.Context, id string) (Cluster, error) {
	return DoJSON[Cluster](ctx, c, http.MethodPost, "/v1/clusters/"+url.PathEscape(id)+"/start", nil, nil)
}

// StopCluster stops all nodes of a cluster.
func (c *Client) StopCluster(ctx context.Context, id string) (Cluster, error) {
	return DoJSON[Cluster](ctx, c, http.MethodPost, "/v1/clusters/"+url.PathEscape(id)+"/stop", nil, nil)
}

// DeleteCluster deletes a cluster and its nodes.
func (c *Client) DeleteCluster(ctx context.Context, id string) error {
	return DoNoContent(ctx, c, http.MethodDelete, "/v1/clusters/"+url.PathEscape(id), nil, nil)
}

// TemplateListOptions filters template listings.
type TemplateListOptions struct {
	ListOptions
	Scope  string
	TeamID *uuid.UUID
}

// ListTemplates lists templates.
func (c *Client) ListTemplates(ctx context.Context, opts TemplateListOptions) (Page[Template], error) {
	q := opts.values()
	if opts.Scope != "" {
		q.Set("scope", opts.Scope)
	}
	if opts.TeamID != nil {
		q.Set("team_id", opts.TeamID.String())
	}
	return GetJSON[Page[Template]](ctx, c, "/v1/templates", q)
}

// GetTemplate fetches a template by ID.
func (c *Client) GetTemplate(ctx context.Context, id uuid.UUID) (Template, error) {
	return GetJSON[Template](ctx, c, "/v1/templates/"+id.String(), nil)
}

// CreateTemplate creates a template with an initial draft revision.
func (c *Client) CreateTemplate(ctx context.Context, in TemplateCreate) (Template, error) {
	return DoJSON[Template](ctx, c, http.MethodPost, "/v1/templates", nil, in)
}

// UpdateTemplate changes a template's visibility or enabled flag.
func (c *Client) UpdateTemplate(ctx context.Context, id uuid.UUID, in TemplateUpdate) (Template, error) {
	return DoJSON[Template](ctx, c, http.MethodPatch, "/v1/templates/"+id.String(), nil, in)
}

// DeleteTemplate deletes a template.
func (c *Client) DeleteTemplate(ctx context.Context, id uuid.UUID) error {
	return DoNoContent(ctx, c, http.MethodDelete, "/v1/templates/"+id.String(), nil, nil)
}

// SaveTemplateDraft writes draft YAML/JSON source to a template.
func (c *Client) SaveTemplateDraft(ctx context.Context, id uuid.UUID, source string) (Template, error) {
	return DoJSON[Template](ctx, c, http.MethodPut, "/v1/templates/"+id.String()+"/draft", nil, map[string]string{
		"source": source,
	})
}

// ListTemplateRevisions lists all revisions of a template.
func (c *Client) ListTemplateRevisions(ctx context.Context, id uuid.UUID) ([]Revision, error) {
	return GetJSON[[]Revision](ctx, c, "/v1/templates/"+id.String()+"/revisions", nil)
}

// SubmitTemplateRevision submits a draft revision for review or publication.
func (c *Client) SubmitTemplateRevision(ctx context.Context, id uuid.UUID, number int32) (Template, error) {
	return DoJSON[Template](ctx, c, http.MethodPost, fmt.Sprintf("/v1/templates/%s/revisions/%d/submit", id, number), nil, nil)
}

// ApproveTemplateRevision approves a submitted template revision.
func (c *Client) ApproveTemplateRevision(ctx context.Context, id uuid.UUID, number int32, note string) (Template, error) {
	return DoJSON[Template](ctx, c, http.MethodPost, fmt.Sprintf("/v1/templates/%s/revisions/%d/approve", id, number), nil, map[string]string{"note": note})
}

// RejectTemplateRevision rejects a submitted template revision.
func (c *Client) RejectTemplateRevision(ctx context.Context, id uuid.UUID, number int32, note string) (Template, error) {
	return DoJSON[Template](ctx, c, http.MethodPost, fmt.Sprintf("/v1/templates/%s/revisions/%d/reject", id, number), nil, map[string]string{"note": note})
}

// CheckTemplate validates template source without saving it.
func (c *Client) CheckTemplate(ctx context.Context, source string) (CheckOut, error) {
	return DoJSON[CheckOut](ctx, c, http.MethodPost, "/v1/template-language/check", nil, map[string]string{"source": source})
}

// GetTemplateLanguage returns available accelerators, runtimes, examples and extensions for templates.
func (c *Client) GetTemplateLanguage(ctx context.Context) (map[string]any, error) {
	return GetJSON[map[string]any](ctx, c, "/v1/template-language", nil)
}

// ListTeams lists teams the caller belongs to (or all teams with All=true and team:read).
func (c *Client) ListTeams(ctx context.Context, opts ListOptions, kind string) (Page[Team], error) {
	q := opts.values()
	if kind != "" {
		q.Set("kind", kind)
	}
	return GetJSON[Page[Team]](ctx, c, "/v1/teams", q)
}

// GetTeam fetches detailed usage, quota and credit state of a team.
func (c *Client) GetTeam(ctx context.Context, id uuid.UUID) (TeamDetail, error) {
	return GetJSON[TeamDetail](ctx, c, "/v1/teams/"+id.String(), nil)
}

// CreateTeam creates a shared team.
func (c *Client) CreateTeam(ctx context.Context, name, description string) (TeamDetail, error) {
	return DoJSON[TeamDetail](ctx, c, http.MethodPost, "/v1/teams", nil, map[string]string{
		"name": name, "description": description,
	})
}

// DeleteTeam deletes a shared team.
func (c *Client) DeleteTeam(ctx context.Context, id uuid.UUID) error {
	return DoNoContent(ctx, c, http.MethodDelete, "/v1/teams/"+id.String(), nil, nil)
}

// ListTeamMembers lists members of a team.
func (c *Client) ListTeamMembers(ctx context.Context, id uuid.UUID) ([]Member, error) {
	return GetJSON[[]Member](ctx, c, "/v1/teams/"+id.String()+"/members", nil)
}

// ListTeamLedger lists credit ledger entries of a team.
func (c *Client) ListTeamLedger(ctx context.Context, id uuid.UUID, opts ListOptions) (Page[LedgerEntry], error) {
	return GetJSON[Page[LedgerEntry]](ctx, c, "/v1/teams/"+id.String()+"/ledger", opts.values())
}

// GrantTeamCredits grants or deducts credits on a team (requires billing:credit).
func (c *Client) GrantTeamCredits(ctx context.Context, id uuid.UUID, credits float64, note string) (TeamDetail, error) {
	return c.GrantTeamCreditsWithExpiry(ctx, id, credits, note, CreditExpiry{})
}

// GrantTeamCreditsWithExpiry grants credits with an optional relative duration
// (expires_in) or explicit timestamp (expires_at), or deducts credits when
// credits is negative (requires billing:credit).
func (c *Client) GrantTeamCreditsWithExpiry(ctx context.Context, id uuid.UUID, credits float64, note string, expiry CreditExpiry) (TeamDetail, error) {
	body := map[string]any{"credits": credits, "note": note}
	if expiry.ExpiresIn != "" {
		body["expires_in"] = expiry.ExpiresIn
	}
	if expiry.ExpiresAt != nil {
		body["expires_at"] = expiry.ExpiresAt.UTC().Format(time.RFC3339)
	}
	return DoJSON[TeamDetail](ctx, c, http.MethodPost, "/v1/teams/"+id.String()+"/credits", nil, body)
}

// SetTeamQuotaOverride sets or replaces a temporary quota override on a team (requires billing:quota).
func (c *Client) SetTeamQuotaOverride(ctx context.Context, id uuid.UUID, in QuotaOverrideInput) (TeamDetail, error) {
	return DoJSON[TeamDetail](ctx, c, http.MethodPut, "/v1/teams/"+id.String()+"/quota-override", nil, in)
}

// RevokeTeamQuotaOverride revokes a team's active temporary quota override (requires billing:quota).
func (c *Client) RevokeTeamQuotaOverride(ctx context.Context, id uuid.UUID) (TeamDetail, error) {
	return DoJSON[TeamDetail](ctx, c, http.MethodDelete, "/v1/teams/"+id.String()+"/quota-override", nil, nil)
}

// ListPlans lists all billing plans.
func (c *Client) ListPlans(ctx context.Context) ([]Plan, error) {
	return GetJSON[[]Plan](ctx, c, "/v1/plans", nil)
}

// GetPlan fetches one billing plan by ID.
func (c *Client) GetPlan(ctx context.Context, id uuid.UUID) (Plan, error) {
	return GetJSON[Plan](ctx, c, "/v1/plans/"+id.String(), nil)
}

// CreatePlan creates a billing plan with optional embedded credit schedules (requires billing:manage).
func (c *Client) CreatePlan(ctx context.Context, in PlanInput) (Plan, error) {
	return DoJSON[Plan](ctx, c, http.MethodPost, "/v1/plans", nil, in)
}

// UpdatePlan updates a billing plan and reconciles its embedded credit schedules (requires billing:manage).
func (c *Client) UpdatePlan(ctx context.Context, id uuid.UUID, in PlanInput) (Plan, error) {
	return DoJSON[Plan](ctx, c, http.MethodPut, "/v1/plans/"+id.String(), nil, in)
}

// DeletePlan deletes an unused billing plan and its schedules (requires billing:manage).
func (c *Client) DeletePlan(ctx context.Context, id uuid.UUID) error {
	return DoNoContent(ctx, c, http.MethodDelete, "/v1/plans/"+id.String(), nil, nil)
}

// SetTeamPlan assigns a permanent or temporary plan to a team (requires billing:manage).
func (c *Client) SetTeamPlan(ctx context.Context, id uuid.UUID, in AssignPlanInput) (TeamDetail, error) {
	return DoJSON[TeamDetail](ctx, c, http.MethodPut, "/v1/teams/"+id.String()+"/plan", nil, in)
}

// RevokeTeamPlanOverride revokes a team's active temporary plan override (requires billing:manage).
func (c *Client) RevokeTeamPlanOverride(ctx context.Context, id uuid.UUID) (TeamDetail, error) {
	return DoJSON[TeamDetail](ctx, c, http.MethodDelete, "/v1/teams/"+id.String()+"/plan-override", nil, nil)
}

// PreviewCreditSchedule validates a cron expression and returns its upcoming run times.
func (c *Client) PreviewCreditSchedule(ctx context.Context, cronExpr, timezone string, count int) (CreditSchedulePreview, error) {
	q := url.Values{"cron": {cronExpr}}
	if timezone != "" {
		q.Set("timezone", timezone)
	}
	if count > 0 {
		q.Set("count", strconv.Itoa(count))
	}
	return GetJSON[CreditSchedulePreview](ctx, c, "/v1/billing/schedules/preview", q)
}

// ListWorkers lists registered cluster workers (requires worker:read).
func (c *Client) ListWorkers(ctx context.Context, query string) ([]Worker, error) {
	q := url.Values{}
	if query != "" {
		q.Set("q", query)
	}
	return GetJSON[[]Worker](ctx, c, "/v1/workers", q)
}

// GetWorker fetches a worker by ID.
func (c *Client) GetWorker(ctx context.Context, id uuid.UUID) (Worker, error) {
	return GetJSON[Worker](ctx, c, "/v1/workers/"+id.String(), nil)
}

// CreateWorker enrolls a new worker and returns its token once.
func (c *Client) CreateWorker(ctx context.Context, name, title string) (WorkerCreated, error) {
	return DoJSON[WorkerCreated](ctx, c, http.MethodPost, "/v1/workers", nil, map[string]string{
		"name": name, "title": title,
	})
}

// UpdateWorker changes a worker's scheduling state, title or weight.
func (c *Client) UpdateWorker(ctx context.Context, id uuid.UUID, patch map[string]any) (Worker, error) {
	return DoJSON[Worker](ctx, c, http.MethodPatch, "/v1/workers/"+id.String(), nil, patch)
}

// ResumeWorker resumes a worker held in maintenance into the active state.
func (c *Client) ResumeWorker(ctx context.Context, id uuid.UUID) (Worker, error) {
	return c.ResumeWorkerTo(ctx, id, "")
}

// ResumeWorkerTo resumes a worker held in maintenance into the given state ("active" or "cordoned"; empty defaults to "active").
func (c *Client) ResumeWorkerTo(ctx context.Context, id uuid.UUID, state string) (Worker, error) {
	var body any
	if state != "" {
		body = map[string]string{"state": state}
	}
	return DoJSON[Worker](ctx, c, http.MethodPost, "/v1/workers/"+id.String()+"/resume", nil, body)
}

// RotateWorkerToken rotates or revokes a worker's connection token.
func (c *Client) RotateWorkerToken(ctx context.Context, id uuid.UUID, revoke bool) (WorkerCreated, error) {
	return DoJSON[WorkerCreated](ctx, c, http.MethodPost, "/v1/workers/"+id.String()+"/token", nil, map[string]bool{"revoke": revoke})
}

// ListWorkerLogs fetches recent agent logs of a worker.
func (c *Client) ListWorkerLogs(ctx context.Context, id uuid.UUID, instance string, limit int) ([]WorkerLog, error) {
	q := url.Values{}
	if instance != "" {
		q.Set("instance", instance)
	}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	return GetJSON[[]WorkerLog](ctx, c, "/v1/workers/"+id.String()+"/logs", q)
}

// ListUsers lists platform user accounts (requires user:read).
func (c *Client) ListUsers(ctx context.Context, opts ListOptions, role, status string) (Page[User], error) {
	q := opts.values()
	if role != "" {
		q.Set("role", role)
	}
	if status != "" {
		q.Set("status", status)
	}
	return GetJSON[Page[User]](ctx, c, "/v1/users", q)
}

// GetUser fetches a user account by ID.
func (c *Client) GetUser(ctx context.Context, id uuid.UUID) (User, error) {
	return GetJSON[User](ctx, c, "/v1/users/"+id.String(), nil)
}

// CreateUser creates a local user account.
func (c *Client) CreateUser(ctx context.Context, in UserCreate) (User, error) {
	return DoJSON[User](ctx, c, http.MethodPost, "/v1/users", nil, in)
}

// UpdateUser updates a user account.
func (c *Client) UpdateUser(ctx context.Context, id uuid.UUID, in UserUpdate) (User, error) {
	return DoJSON[User](ctx, c, http.MethodPatch, "/v1/users/"+id.String(), nil, in)
}

// DeleteUser schedules a user account for deletion.
func (c *Client) DeleteUser(ctx context.Context, id uuid.UUID) error {
	return DoNoContent(ctx, c, http.MethodDelete, "/v1/users/"+id.String(), nil, nil)
}

// ListRoles lists built-in and custom roles.
func (c *Client) ListRoles(ctx context.Context) ([]Role, error) {
	return GetJSON[[]Role](ctx, c, "/v1/roles", nil)
}

// ListPermissions lists all declared permissions.
func (c *Client) ListPermissions(ctx context.Context) ([]Permission, error) {
	return GetJSON[[]Permission](ctx, c, "/v1/permissions", nil)
}

// ListSettings lists all runtime settings sections (requires settings:read).
func (c *Client) ListSettings(ctx context.Context) ([]SettingsSection, error) {
	return GetJSON[[]SettingsSection](ctx, c, "/v1/settings", nil)
}

// UpdateSettings merges patch into a settings section (requires settings:write).
func (c *Client) UpdateSettings(ctx context.Context, name string, patch map[string]any) (SettingsSection, error) {
	return DoJSON[SettingsSection](ctx, c, http.MethodPatch, "/v1/settings/"+url.PathEscape(name), nil, patch)
}

// ListPlugins lists compiled-in plugins and their state.
func (c *Client) ListPlugins(ctx context.Context) ([]Plugin, error) {
	return GetJSON[[]Plugin](ctx, c, "/v1/plugins", nil)
}

// SetPluginEnabled turns a plugin on or off.
func (c *Client) SetPluginEnabled(ctx context.Context, name string, enabled bool) (Plugin, error) {
	return DoJSON[Plugin](ctx, c, http.MethodPut, "/v1/plugins/"+url.PathEscape(name), nil, map[string]bool{"enabled": enabled})
}

// ListJobs lists background jobs (requires job:read).
func (c *Client) ListJobs(ctx context.Context, opts ListOptions, status, kind string) (Page[Job], error) {
	q := opts.values()
	if status != "" {
		q.Set("status", status)
	}
	if kind != "" {
		q.Set("kind", kind)
	}
	return GetJSON[Page[Job]](ctx, c, "/v1/jobs", q)
}

// GetJob fetches a background job by ID.
func (c *Client) GetJob(ctx context.Context, id int64) (Job, error) {
	return GetJSON[Job](ctx, c, fmt.Sprintf("/v1/jobs/%d", id), nil)
}

// RetryJob re-queues a failed or cancelled job.
func (c *Client) RetryJob(ctx context.Context, id int64) (Job, error) {
	return DoJSON[Job](ctx, c, http.MethodPost, fmt.Sprintf("/v1/jobs/%d/retry", id), nil, nil)
}

// CancelJob cancels a queued or running job.
func (c *Client) CancelJob(ctx context.Context, id int64) (Job, error) {
	return DoJSON[Job](ctx, c, http.MethodPost, fmt.Sprintf("/v1/jobs/%d/cancel", id), nil, nil)
}

// ListJobKinds lists scheduled and manual job kinds.
func (c *Client) ListJobKinds(ctx context.Context) ([]JobKind, error) {
	return GetJSON[[]JobKind](ctx, c, "/v1/job-kinds", nil)
}

// RunJobKind triggers an immediate run of a scheduled job kind.
func (c *Client) RunJobKind(ctx context.Context, kind string) (Job, error) {
	return DoJSON[Job](ctx, c, http.MethodPost, "/v1/job-kinds/"+url.PathEscape(kind)+"/run", nil, nil)
}

// ListBackups lists database backups (requires backup:manage).
func (c *Client) ListBackups(ctx context.Context, opts ListOptions) (Page[Backup], error) {
	return GetJSON[Page[Backup]](ctx, c, "/v1/backups", opts.values())
}

// TakeBackup enqueues an immediate database backup.
func (c *Client) TakeBackup(ctx context.Context) (Job, error) {
	return DoJSON[Job](ctx, c, http.MethodPost, "/v1/backups", nil, nil)
}

// DownloadBackupURL returns a short-lived pre-signed URL to download a backup.
func (c *Client) DownloadBackupURL(ctx context.Context, id int64) (string, error) {
	out, err := GetJSON[struct {
		URL string `json:"url"`
	}](ctx, c, fmt.Sprintf("/v1/backups/%d/download", id), nil)
	return out.URL, err
}

// AuditListOptions filters audit log queries.
type AuditListOptions struct {
	ListOptions
	Action string
	Since  *time.Time
	Until  *time.Time
}

func (o AuditListOptions) values() url.Values {
	q := o.ListOptions.values()
	if o.Action != "" {
		q.Set("action", o.Action)
	}
	if o.Since != nil {
		q.Set("since", o.Since.UTC().Format(time.RFC3339))
	}
	if o.Until != nil {
		q.Set("until", o.Until.UTC().Format(time.RFC3339))
	}
	return q
}

// ListAuditLogs queries the platform audit log (requires audit:read).
func (c *Client) ListAuditLogs(ctx context.Context, opts AuditListOptions) (Page[AuditLog], error) {
	return GetJSON[Page[AuditLog]](ctx, c, "/v1/audit", opts.values())
}

// ExportAuditLogs streams matching audit records as JSON Lines into w.
func (c *Client) ExportAuditLogs(ctx context.Context, opts AuditListOptions, w io.Writer) error {
	resp, err := c.Stream(ctx, http.MethodGet, "/v1/audit/export", opts.values(), nil, "", nil)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	_, err = io.Copy(w, resp.Body)
	return err
}

// ListNodeUsage lists live node usage across workers.
func (c *Client) ListNodeUsage(ctx context.Context) ([]NodeUsage, error) {
	return GetJSON[[]NodeUsage](ctx, c, "/v1/usage/nodes", nil)
}

// ListTopWorkspaces lists running workspaces using the most CPU or memory ("cpu" or "memory").
func (c *Client) ListTopWorkspaces(ctx context.Context, by string, limit int) ([]WorkspaceUsage, error) {
	q := url.Values{}
	if by != "" {
		q.Set("by", by)
	}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	return GetJSON[[]WorkspaceUsage](ctx, c, "/v1/usage/workspaces", q)
}

// ListTopVolumes lists fullest mounted volumes.
func (c *Client) ListTopVolumes(ctx context.Context, limit int) ([]VolumeUsage, error) {
	q := url.Values{}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	return GetJSON[[]VolumeUsage](ctx, c, "/v1/usage/volumes", q)
}
