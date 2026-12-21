package workspace

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/modules/storage"
	"github.com/idekube-project/idekube-platform/backend/modules/team"
	"github.com/idekube-project/idekube-platform/backend/modules/template"
	"github.com/idekube-project/idekube-platform/backend/modules/workspace/store"
)

type WorkspaceOut struct {
	ID                    string               `json:"id"`
	TeamID                uuid.UUID            `json:"team_id"`
	TeamName              string               `json:"team_name"`
	Personal              bool                 `json:"personal" doc:"Whether the workspace belongs to a personal team."`
	CreatedBy             *uuid.UUID           `json:"created_by"`
	CreatorName           string               `json:"creator_name"`
	Name                  string               `json:"name"`
	Description           string               `json:"description"`
	TemplateID            *uuid.UUID           `json:"template_id"`
	TemplateRevision      *int32               `json:"template_revision" doc:"The template revision the workspace runs, taken when it was created or last started."`
	LatestRevision        *int32               `json:"latest_revision" doc:"The revision its template publishes now; null once the template is disabled or gone."`
	AutoUpgrade           bool                 `json:"auto_upgrade" doc:"Whether it takes the revision its template publishes when it starts."`
	SidecarOutdated       bool                 `json:"sidecar_outdated" doc:"Whether it runs a sidecar other than its worker gives workspaces now; a restart takes that one."`
	Managed               *Manager             `json:"managed" doc:"What it changes only with, e.g. the cluster it is a node of; null when it is changed on its own."`
	RequiredRevision      *int32               `json:"required_revision" doc:"A revision of its template it takes when it next starts, whatever auto_upgrade says."`
	Image                 string               `json:"image"`
	CPUm                  int64                `json:"cpu_m"`
	MemoryMB              int64                `json:"memory_mb"`
	GPU                   int64                `json:"gpu"`
	Desired               string               `json:"desired"`
	Phase                 string               `json:"phase" enum:"pending,starting,running,stopping,stopped,failed,deleting,unreachable"`
	StopReason            string               `json:"stop_reason" doc:"Why the platform last stopped the workspace (e.g. idle, credit, volume_lost, unschedulable, disconnected, max_runtime, worker_drain, or a module name); empty when stopped by a user or running."`
	StatusCode            string               `json:"status_code" doc:"Why the last attempt to converge it failed, an error code; empty while it converges."`
	StatusMessage         string               `json:"status_message"`
	StartupDiagnostic     string               `json:"startup_diagnostic,omitempty" doc:"Last worker startup diagnostic, only on GET by ID for workspace:maintain or workspace:manage. Cleared on a new start or successful startup."`
	IdleTimeoutS          int64                `json:"idle_timeout_s"`
	EffectiveIdleTimeoutS int64                `json:"effective_idle_timeout_s" doc:"Effective idle timeout in seconds after applying team and platform caps; 0 is never."`
	IdleStopReason        string               `json:"idle_stop_reason,omitempty" enum:"idle,disconnected" doc:"Which deadline determines idle_stop_at. Absent without a deadline."`
	MountCount            *int                 `json:"mount_count,omitempty" doc:"Number of configured mount paths on GET by ID, including mounts outside the caller's volume visibility."`
	IdleStopAt            *time.Time           `json:"idle_stop_at" doc:"When the workspace will be stopped for inactivity or disconnect if no activity occurs; null when stopped or not subject to idle reclamation."`
	StrictIdle            bool                 `json:"strict_idle" doc:"Whether its team enforces strict interactive idle detection (ignoring sidecar traffic and tracking active connections)."`
	DisconnectTimeoutS    int64                `json:"disconnect_timeout_s" doc:"Effective disconnect timeout in seconds when strict_idle is enabled; 0 disables disconnect reclamation."`
	DisconnectedAt        *time.Time           `json:"disconnected_at" doc:"When active user connections last dropped to zero while running under strict_idle; null when connected or stopped."`
	EffectiveMaxRuntimeS  int64                `json:"effective_max_runtime_s" doc:"Hard continuous runtime cap in seconds from its team policy; 0 is no limit."`
	MaxRuntimeStopAt      *time.Time           `json:"max_runtime_stop_at" doc:"When the workspace will be stopped for reaching max runtime; null when stopped or unlimited."`
	LastActiveAt          time.Time            `json:"last_active_at"`
	StartedAt             *time.Time           `json:"started_at"`
	CreatedAt             time.Time            `json:"created_at"`
	URL                   *string              `json:"url" doc:"Where the workspace is served; null when its worker serves no domain."`
	Endpoints             []EndpointOut        `json:"endpoints" doc:"Paths worth opening directly, from the template."`
	ShmMB                 int64                `json:"shm_mb"`
	BandwidthMbps         int64                `json:"bandwidth_mbps" doc:"What it may send and receive each way, in Mbit/s; 0 is not limited."`
	Accelerator           string               `json:"accelerator" doc:"Class of the workspace's devices; empty when it has none."`
	Accelerators          []string             `json:"accelerators" doc:"Classes its template lets it choose from; empty lets it choose any its worker offers."`
	Devices               []AcceleratorRequest `json:"devices" doc:"Accelerator devices requested by class."`
	SSHKeys               []string             `json:"ssh_keys" doc:"Workspace-level OpenSSH public keys."`
	EndUserSubject        string               `json:"end_user_subject,omitempty" doc:"Delegated end-user subject recorded when created via a delegated service token."`
	GroupSlug             string               `json:"group_slug,omitempty" doc:"Delegated group or course slug recorded when created via a delegated service token."`
	Worker                WorkerRef            `json:"worker" doc:"The worker it runs on, which also holds its volumes."`
	Extensions            Told                 `json:"extensions" doc:"What plugins that are on tell about it, by their keys."`
}

// AcceleratorRequest is a quantity of devices of one accelerator class.
type AcceleratorRequest struct {
	Class string `json:"class" minLength:"1" maxLength:"63"`
	Count int64  `json:"count" minimum:"1" maximum:"64"`
}

type WorkerRef struct {
	ID     uuid.UUID `json:"id"`
	Name   string    `json:"name"`
	Title  string    `json:"title"`
	Online bool      `json:"online"`
}

type EndpointOut struct {
	template.Endpoint
	URL *string `json:"url" doc:"Null when the workspace's worker serves no domain."`
}

func out(ws Workspace) (WorkspaceOut, error) {
	w := ws.Workspace
	spec, err := template.Decode(w.Spec)
	o := WorkspaceOut{
		ID: w.ID, TeamID: w.TeamID, TeamName: ws.TeamName, Personal: ws.Personal, CreatedBy: w.CreatedBy,
		CreatorName: ws.CreatorName, Name: w.Name, Description: w.Description,
		TemplateID: w.TemplateID, TemplateRevision: w.TemplateRevision, LatestRevision: ws.LatestRevision,
		AutoUpgrade: w.AutoUpgrade, RequiredRevision: w.RequiredRevision, Image: spec.Image, CPUm: int64(w.CPUm),
		MemoryMB: int64(w.MemoryMB), GPU: int64(w.GPU), Desired: w.Desired, Phase: w.Phase, StopReason: w.StopReason,
		StatusCode: w.StatusCode, StatusMessage: w.StatusMessage, IdleTimeoutS: int64(w.IdleTimeoutS), LastActiveAt: w.LastActiveAt,
		StartedAt: w.StartedAt, CreatedAt: w.CreatedAt, URL: URL(w.ID, ws.Worker), Endpoints: []EndpointOut{},
		ShmMB: int64(w.ShmMB), BandwidthMbps: int64(w.BandwidthMbps), Accelerator: w.Accelerator, Accelerators: spec.Resources.Accelerators,
		Devices:        DecodeAccelerators(w.Accelerators, w.Accelerator, w.GPU),
		SSHKeys:        decodeSSHKeys(w.SshKeys),
		EndUserSubject: w.EndUserSubject,
		GroupSlug:      w.GroupSlug,
		Worker:         WorkerRef{ID: ws.Worker.ID, Name: ws.Worker.Name, Title: ws.Worker.Title, Online: ws.WorkerOnline},
		Extensions:     Told{},
	}
	for _, endpoint := range spec.Endpoints {
		e := EndpointOut{Endpoint: endpoint}
		if o.URL != nil {
			served := strings.TrimSuffix(*o.URL, "/") + endpoint.Path
			e.URL = &served
		}
		o.Endpoints = append(o.Endpoints, e)
	}
	return o, err
}

// ValidateName rejects ASCII and Unicode control characters in workspace and
// cluster names so names cannot inject newlines, escape sequences, or config
// directives into CLI tools and SSH configs.
func ValidateName(name string) error {
	for _, r := range name {
		if unicode.IsControl(r) {
			return apierr.Invalid("name: must not contain control characters")
		}
	}
	return nil
}

type WorkspaceCreate struct {
	Name        string    `json:"name" minLength:"1" maxLength:"128"`
	Description string    `json:"description" required:"false"`
	TemplateID  uuid.UUID `json:"template_id"`
	// Unset values fall back to the template.
	CPUm        *int64                `json:"cpu_m,omitempty" nullable:"true" minimum:"100" maximum:"1048576"`
	MemoryMB    *int64                `json:"memory_mb,omitempty" nullable:"true" minimum:"128" maximum:"16777216"`
	GPU         *int64                `json:"gpu,omitempty" nullable:"true" minimum:"0" maximum:"64"`
	Accelerator string                `json:"accelerator" required:"false" doc:"Class of the devices, one the template offers; empty takes the template's default."`
	Devices     *[]AcceleratorRequest `json:"devices,omitempty" nullable:"true" maxItems:"16" doc:"Accelerator devices by class; replaces gpu and accelerator when set."`
	ShmMB       *int64                `json:"shm_mb,omitempty" nullable:"true" minimum:"0" maximum:"16777216" doc:"Size of /dev/shm; unset takes the template's, within the memory limit."`
	// Unset takes the platform's.
	BandwidthMbps *int64 `json:"bandwidth_mbps,omitempty" nullable:"true" minimum:"0" maximum:"1000000" doc:"What it may send and receive each way, in Mbit/s; unset takes the platform's, 0 none where workspaces are not limited."`
	// Size of the home volume.
	StorageMB    *int64          `json:"storage_mb,omitempty" nullable:"true" minimum:"64" maximum:"1073741824"`
	IdleTimeoutS *int64          `json:"idle_timeout_s,omitempty" nullable:"true" minimum:"0" maximum:"2147483647"`
	VolumeClass  string          `json:"volume_class" required:"false" doc:"Class of the home volume; empty takes the default."`
	Volumes      []storage.Mount `json:"volumes" required:"false" maxItems:"16" doc:"Volumes of the team to mount from the start."`
	// A default on a bool would also replace an explicit false.
	Start       *bool                   `json:"start,omitempty" nullable:"true" doc:"Start it right away; the default."`
	AutoUpgrade *bool                   `json:"auto_upgrade,omitempty" nullable:"true" doc:"Whether it takes the revision its template publishes when it starts; the default."`
	TeamID      api.Nullable[uuid.UUID] `json:"team_id,omitzero" doc:"Defaults to the caller's personal team."`
	// Volumes it mounts decide instead.
	WorkerID   api.Nullable[uuid.UUID] `json:"worker_id,omitzero" doc:"The worker to run it on; unset places it where its volumes are, or anywhere."`
	SSHKeys    []string                `json:"ssh_keys,omitempty" required:"false" maxItems:"50" doc:"OpenSSH public keys authorized for SSH access to this workspace in addition to the creator's account keys."`
	Extensions Asked                   `json:"extensions,omitempty" required:"false" doc:"What to ask of plugins that are on, by their keys."`
	// How many such workspaces a plugin creates to go at once, e.g. the
	// nodes of a cluster: they are placed where all of them fit.
	Group int64 `json:"-"`
}

// Asked is what a workspace's creation asks of plugins, by their keys; Told
// is what they tell about a workspace. The API describes each plugin's part
// by the types of its Extension.
type (
	Asked map[string]any
	Told  map[string]any
)

func (Asked) Schema(huma.Registry) *huma.Schema { return api.Ref("WorkspaceExtensionsAsked") }
func (Told) Schema(huma.Registry) *huma.Schema  { return api.Ref("WorkspaceExtensions") }

// asked is what the creation asks of each plugin, as the plugin reads it.
func (in WorkspaceCreate) asked() (map[string]json.RawMessage, error) {
	asked := make(map[string]json.RawMessage, len(in.Extensions))
	for key, value := range in.Extensions {
		raw, err := json.Marshal(value)
		if err != nil {
			return nil, apierr.Invalid("extensions.%s: %v", key, err)
		}
		asked[key] = raw
	}
	return asked, nil
}

type WorkspaceUpdate struct {
	Name         *string               `json:"name,omitempty" nullable:"true" minLength:"1" maxLength:"128"`
	Description  *string               `json:"description,omitempty" nullable:"true"`
	TemplateID   *uuid.UUID            `json:"template_id,omitempty" nullable:"true"`
	CPUm         *int64                `json:"cpu_m,omitempty" nullable:"true" minimum:"100" maximum:"1048576"`
	MemoryMB     *int64                `json:"memory_mb,omitempty" nullable:"true" minimum:"128" maximum:"16777216"`
	GPU          *int64                `json:"gpu,omitempty" nullable:"true" minimum:"0" maximum:"64"`
	Accelerator  *string               `json:"accelerator,omitempty" nullable:"true"`
	Devices      *[]AcceleratorRequest `json:"devices,omitempty" nullable:"true" maxItems:"16" doc:"Accelerator devices by class; replaces gpu and accelerator when set."`
	ShmMB        *int64                `json:"shm_mb,omitempty" nullable:"true" minimum:"0" maximum:"16777216"`
	IdleTimeoutS *int64                `json:"idle_timeout_s,omitempty" nullable:"true" minimum:"0" maximum:"2147483647"`
	// A running workspace restarts to take it.
	BandwidthMbps *int64    `json:"bandwidth_mbps,omitempty" nullable:"true" minimum:"0" maximum:"1000000" doc:"In Mbit/s; a running workspace restarts to take it."`
	AutoUpgrade   *bool     `json:"auto_upgrade,omitempty" nullable:"true" doc:"Whether it takes the revision its template publishes when it starts."`
	SSHKeys       *[]string `json:"ssh_keys,omitempty" nullable:"true" maxItems:"50" doc:"Replaces workspace-level OpenSSH public keys; live-pushed to running sidecars without restarting the pod."`
	// A pointer, so that leaving it out keeps the mounts and an empty list
	// unmounts them.
	Mounts *[]storage.Mount `json:"mounts,omitempty" nullable:"true" maxItems:"16" doc:"Every volume the workspace is to mount; those left out are unmounted. A running workspace restarts to take changes."`
}

// fields lists what the update sets, for the audit record.
func (in WorkspaceUpdate) fields() []string {
	set := map[string]bool{
		"name": in.Name != nil, "description": in.Description != nil, "template_id": in.TemplateID != nil,
		"cpu_m": in.CPUm != nil, "memory_mb": in.MemoryMB != nil, "gpu": in.GPU != nil,
		"accelerator": in.Accelerator != nil, "devices": in.Devices != nil, "shm_mb": in.ShmMB != nil, "idle_timeout_s": in.IdleTimeoutS != nil,
		"bandwidth_mbps": in.BandwidthMbps != nil,
		"auto_upgrade":   in.AutoUpgrade != nil,
		"ssh_keys":       in.SSHKeys != nil,
		"mounts":         in.Mounts != nil,
	}
	fields := []string{}
	for name, ok := range set {
		if ok {
			fields = append(fields, name)
		}
	}
	slices.Sort(fields)
	return fields
}

type WorkspaceBatch struct {
	IDs    []string `json:"ids" minItems:"1" maxItems:"50"`
	Action string   `json:"action" enum:"start,stop,restart,delete"`
}

type Mounts struct {
	Mounts []storage.Mount `json:"mounts" maxItems:"16" doc:"Every volume the workspace is to mount; those left out are unmounted."`
}

type WorkspacePath struct {
	WorkspaceID string `path:"workspace_id"`
}

func (s *Workspaces) reply(ctx context.Context, tx *db.Tx, ws Workspace, err error) (*api.Body[WorkspaceOut], error) {
	return s.replyWith(ctx, tx, ws, describeHint{}, err)
}

func (s *Workspaces) replyWith(ctx context.Context, tx *db.Tx, ws Workspace, hint describeHint, err error) (*api.Body[WorkspaceOut], error) {
	if err != nil {
		return nil, err
	}
	described, err := s.describedWith(ctx, tx, hint, ws)
	if err != nil {
		return nil, err
	}
	return api.Reply(described[0]), nil
}

// Required is what having a template's workspaces take its revision did.
type Required struct {
	Revision  int32 `json:"revision"`
	Required  int   `json:"required" doc:"Workspaces that take it when they next start."`
	Restarted int   `json:"restarted" doc:"Of those, the running ones restarted on it now."`
}

func (s *Workspaces) routes(a *api.API) {
	s.api.Store(a)
	a.Object("WorkspaceExtensionsAsked", "What to ask of plugins when a workspace is created, by their keys.", s.extensions(false))
	a.Object("WorkspaceExtensions", "What plugins tell about a workspace, by their keys.", s.extensions(true))
	op := func(method, path, id string) api.Op { return api.Operation(method, path, id, "workspaces") }
	readScope := api.Scoped("workspaces:read", Read, Maintain, Manage)
	writeScope := api.Scoped("workspaces:write", Manage)
	maintainScope := api.Scoped("workspaces:write", Maintain, Manage)
	s.idleRoutes(a)

	api.Register(a, op(http.MethodPost, "/v1/templates/{template_id}/require", "require_template_revision"),
		api.Scoped("templates:write", "workspaces:write", template.Manage, Manage),
		func(ctx context.Context, r *api.Request, in *struct {
			TemplateID uuid.UUID `path:"template_id"`
			Body       struct {
				Restart bool `json:"restart" required:"false" doc:"Also restart the running ones on it now, rather than at their next start."`
			}
		},
		) (*api.Body[Required], error) {
			done, err := s.require(ctx, r.Tx, r.Actor, in.TemplateID, in.Body.Restart)
			return api.Reply(done), err
		})

	api.Register(a, op(http.MethodGet, "/v1/workspaces", "list_workspaces"), readScope,
		func(ctx context.Context, r *api.Request, in *struct {
			api.Paging
			Q      string    `query:"q"`
			Phase  string    `query:"phase"`
			All    bool      `query:"all" doc:"Every team's workspaces instead of the caller's teams'; needs workspace:read, workspace:maintain or workspace:manage."`
			TeamID uuid.UUID `query:"team_id"`
			// Those made from a template, e.g. to tell what removing it would leave.
			TemplateID      uuid.UUID `query:"template_id"`
			SidecarOutdated bool      `query:"sidecar_outdated" doc:"Only running workspaces whose sidecar image differs from their worker's current sidecar image."`
		},
		) (*api.Body[api.Page[WorkspaceOut]], error) {
			filter := store.ListWorkspacesParams{Phase: in.Phase, Q: in.Q, Lim: in.Limit, Off: in.Offset}
			if !in.All || !r.Actor.Can(Read) && !r.Actor.Can(Maintain) && !r.Actor.Can(Manage) {
				filter.Member = &r.Actor.ID
			}
			if in.TemplateID != uuid.Nil {
				filter.TemplateID = &in.TemplateID
			}
			if in.TeamID != uuid.Nil {
				filter.TeamID = &in.TeamID
			}
			if in.SidecarOutdated {
				workerIDs, sidecarImages, err := s.workers.ExpectedSidecarImages(ctx, r.Tx)
				if err != nil {
					return nil, err
				}
				filter.SidecarOutdated = true
				filter.ExpectedWorkerIds = workerIDs
				filter.ExpectedSidecarImages = sidecarImages
			}
			q := store.New(r.Tx)
			rows, err := q.ListWorkspaces(ctx, filter)
			if err != nil {
				return nil, err
			}
			total := int64(len(rows))
			if in.Offset > 0 || int32(len(rows)) >= in.Limit {
				total, err = q.CountWorkspaces(ctx, store.CountWorkspacesParams{
					Member: filter.Member, TeamID: filter.TeamID, TemplateID: filter.TemplateID,
					Phase: filter.Phase, Q: filter.Q,
					SidecarOutdated:       filter.SidecarOutdated,
					ExpectedWorkerIds:     filter.ExpectedWorkerIds,
					ExpectedSidecarImages: filter.ExpectedSidecarImages,
				})
				if err != nil {
					return nil, err
				}
			}
			listed := make([]Workspace, len(rows))
			for i, row := range rows {
				listed[i] = Workspace(row)
			}
			items, err := s.described(ctx, r.Tx, listed...)
			if err != nil {
				return nil, err
			}
			return api.Reply(api.Page[WorkspaceOut]{Items: items, Total: total}), nil
		})

	api.Register(a, api.Created(op(http.MethodPost, "/v1/workspaces", "create_workspace")), writeScope,
		func(ctx context.Context, r *api.Request, in *struct{ Body WorkspaceCreate }) (*api.Body[WorkspaceOut], error) {
			teamID := in.Body.TeamID.Value
			if !in.Body.TeamID.Valid {
				var err error
				if teamID, err = team.Personal(ctx, r.Tx, r.Actor.ID); err != nil {
					return nil, err
				}
			}
			ws, idle, err := s.createWithIdle(ctx, r.Tx, r.Actor, teamID, in.Body)
			return s.replyWith(ctx, r.Tx, ws, describeHint{idle: idle}, err)
		})

	api.Register(a, op(http.MethodPost, "/v1/workspaces/batch", "batch_workspaces"), maintainScope,
		func(ctx context.Context, r *api.Request, in *struct{ Body WorkspaceBatch }) (*api.Body[api.BatchResult], error) {
			action := map[string]func(*db.Tx, Workspace, *team.Team) error{
				"start": func(tx *db.Tx, ws Workspace, locked *team.Team) error {
					_, err := s.start(ctx, tx, r.Actor, ws, locked)
					return err
				},
				"stop": func(tx *db.Tx, ws Workspace, _ *team.Team) error {
					_, err := s.stop(ctx, tx, r.Actor, ws, "")
					return err
				},
				"restart": func(tx *db.Tx, ws Workspace, locked *team.Team) error {
					_, err := s.restart(ctx, tx, r.Actor, ws, locked)
					return err
				},
				"delete": func(tx *db.Tx, ws Workspace, _ *team.Team) error { return s.delete(ctx, tx, r.Actor, ws) },
			}[in.Body.Action]
			q := store.New(r.Tx)
			capacity := in.Body.Action == "start" || in.Body.Action == "restart"
			if capacity {
				// Savepoints retain locks. Take all teams first, then admit in worker order.
				teams, err := q.BatchTeams(ctx, in.Body.IDs)
				if err != nil {
					return nil, err
				}
				if _, err := team.LockAll(ctx, r.Tx, teams...); err != nil {
					return nil, err
				}
			}
			ids, err := q.BatchOrder(ctx, store.BatchOrderParams{Ids: in.Body.IDs, Capacity: capacity})
			if err != nil {
				return nil, err
			}
			ids = append(ids, slices.DeleteFunc(slices.Clone(in.Body.IDs), func(id string) bool { return slices.Contains(ids, id) })...)
			result, err := api.Batch(ctx, r.Tx, ids, func(id string) string { return id },
				func(tx *db.Tx, id string) error {
					ws, locked, err := s.maintainLocked(ctx, tx, r.Actor, id)
					if err != nil {
						return err
					}
					return action(tx, ws, &locked)
				})
			return api.Reply(result), err
		})

	api.Register(a, op(http.MethodGet, "/v1/workspaces/{workspace_id}", "get_workspace"), readScope,
		func(ctx context.Context, r *api.Request, in *WorkspacePath) (*api.Body[WorkspaceOut], error) {
			ws, err := s.get(ctx, r.Tx, r.Actor, in.WorkspaceID, false)
			reply, err := s.reply(ctx, r.Tx, ws, err)
			if err != nil {
				return nil, err
			}
			mounts, err := storage.Mounts(ctx, r.Tx, in.WorkspaceID)
			if err != nil {
				return nil, err
			}
			reply.Body.MountCount = new(len(mounts))
			if r.Actor.Can(Maintain) || r.Actor.Can(Manage) {
				reply.Body.StartupDiagnostic = ws.Workspace.StartupDiagnostic
			}
			return reply, nil
		})

	api.Register(a, op(http.MethodPatch, "/v1/workspaces/{workspace_id}", "update_workspace"), writeScope,
		func(ctx context.Context, r *api.Request, in *struct {
			WorkspacePath
			Body WorkspaceUpdate
		},
		) (*api.Body[WorkspaceOut], error) {
			ws, locked, err := s.actLocked(ctx, r.Tx, r.Actor, in.WorkspaceID)
			if err != nil {
				return nil, err
			}
			var preloadedIdle *IdleOut
			if in.Body.IdleTimeoutS != nil {
				limits, _, err := s.idleChecked(ctx, r.Tx, ws.Workspace.TeamID, in.Body.IdleTimeoutS)
				if err != nil {
					return nil, err
				}
				preloadedIdle = &limits
			}
			ws, err = s.update(ctx, r.Tx, r.Actor, ws, &locked, in.Body)
			return s.replyWith(ctx, r.Tx, ws, describeHint{idle: preloadedIdle, unmanaged: true}, err)
		})

	api.Register(a, op(http.MethodPost, "/v1/workspaces/{workspace_id}/start", "start_workspace"), maintainScope,
		func(ctx context.Context, r *api.Request, in *WorkspacePath) (*api.Body[WorkspaceOut], error) {
			ws, locked, err := s.maintainLocked(ctx, r.Tx, r.Actor, in.WorkspaceID)
			if err != nil {
				return nil, err
			}
			ws, err = s.start(ctx, r.Tx, r.Actor, ws, &locked)
			return s.replyWith(ctx, r.Tx, ws, describeHint{unmanaged: true}, err)
		})

	api.Register(a, op(http.MethodPost, "/v1/workspaces/{workspace_id}/stop", "stop_workspace"), maintainScope,
		func(ctx context.Context, r *api.Request, in *WorkspacePath) (*api.Body[WorkspaceOut], error) {
			ws, err := s.maintain(ctx, r.Tx, r.Actor, in.WorkspaceID)
			if err != nil {
				return nil, err
			}
			ws, err = s.stop(ctx, r.Tx, r.Actor, ws, "")
			return s.replyWith(ctx, r.Tx, ws, describeHint{unmanaged: true}, err)
		})

	api.Register(a, op(http.MethodDelete, "/v1/workspaces/{workspace_id}", "delete_workspace"), maintainScope,
		func(ctx context.Context, r *api.Request, in *WorkspacePath) (*struct{}, error) {
			ws, err := s.maintain(ctx, r.Tx, r.Actor, in.WorkspaceID)
			if err != nil {
				return nil, err
			}
			return nil, s.delete(ctx, r.Tx, r.Actor, ws)
		})

	api.Register(a, op(http.MethodPut, "/v1/workspaces/{workspace_id}/mounts", "set_workspace_mounts"),
		writeScope,
		func(ctx context.Context, r *api.Request, in *struct {
			WorkspacePath
			Body Mounts
		},
		) (*api.Body[WorkspaceOut], error) {
			ws, err := s.act(ctx, r.Tx, r.Actor, in.WorkspaceID)
			if err != nil {
				return nil, err
			}
			ws, err = s.remount(ctx, r.Tx, r.Actor, ws, in.Body.Mounts)
			return s.replyWith(ctx, r.Tx, ws, describeHint{unmanaged: true}, err)
		})
}
