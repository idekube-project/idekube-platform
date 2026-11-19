package workspace

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"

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
	ID          string     `json:"id"`
	TeamID      uuid.UUID  `json:"team_id"`
	TeamName    string     `json:"team_name"`
	Personal    bool       `json:"personal" doc:"Whether the workspace belongs to a personal team."`
	CreatedBy   *uuid.UUID `json:"created_by"`
	CreatorName string     `json:"creator_name"`
	Name        string     `json:"name"`
	Description string     `json:"description"`
	TemplateID  *uuid.UUID `json:"template_id"`
	// The template revision the workspace runs, taken when it was created or last started.
	TemplateRevision *int32     `json:"template_revision" doc:"The template revision the workspace runs, taken when it was created or last started."`
	Image            string     `json:"image"`
	CPUm             int64      `json:"cpu_m"`
	MemoryMB         int64      `json:"memory_mb"`
	GPU              int64      `json:"gpu"`
	Desired          string     `json:"desired"`
	Phase            string     `json:"phase"`
	StatusCode       string     `json:"status_code" doc:"Why the last attempt to converge it failed, an error code; empty while it converges."`
	StatusMessage    string     `json:"status_message"`
	IdleTimeoutS     int64      `json:"idle_timeout_s"`
	LastActiveAt     time.Time  `json:"last_active_at"`
	StartedAt        *time.Time `json:"started_at"`
	CreatedAt        time.Time  `json:"created_at"`
	// Where the workspace is served; null when its worker serves no domain.
	URL *string `json:"url" doc:"Where the workspace is served; null when its worker serves no domain."`
	// Paths worth opening directly, from the template.
	Endpoints []EndpointOut `json:"endpoints" doc:"Paths worth opening directly, from the template."`
	ShmMB     int64         `json:"shm_mb"`
	// Class of the workspace's devices; empty when it has none.
	Accelerator string `json:"accelerator" doc:"Class of the workspace's devices; empty when it has none."`
	// Classes its template lets it choose from.
	Accelerators []string `json:"accelerators" doc:"Classes its template lets it choose from."`
	// The worker it runs on, which also holds its volumes.
	Worker WorkerRef `json:"worker" doc:"The worker it runs on, which also holds its volumes."`
	// What plugins that are on tell about it, by their keys.
	Extensions map[string]any `json:"extensions" doc:"What plugins that are on tell about it, by their keys."`
}

type WorkerRef struct {
	ID     uuid.UUID `json:"id"`
	Name   string    `json:"name"`
	Title  string    `json:"title"`
	Online bool      `json:"online"`
}

type EndpointOut struct {
	template.Endpoint
	// Null when the workspace's worker serves no domain.
	URL *string `json:"url" doc:"Null when the workspace's worker serves no domain."`
}

func out(ws Workspace) (WorkspaceOut, error) {
	w := ws.Workspace
	spec, err := template.Decode(w.Spec)
	o := WorkspaceOut{
		ID: w.ID, TeamID: w.TeamID, TeamName: ws.TeamName, Personal: ws.Personal, CreatedBy: w.CreatedBy,
		CreatorName: ws.CreatorName, Name: w.Name, Description: w.Description,
		TemplateID: w.TemplateID, TemplateRevision: w.TemplateRevision, Image: spec.Image, CPUm: int64(w.CPUm),
		MemoryMB: int64(w.MemoryMB), GPU: int64(w.GPU), Desired: w.Desired, Phase: w.Phase,
		StatusCode: w.StatusCode, StatusMessage: w.StatusMessage, IdleTimeoutS: int64(w.IdleTimeoutS), LastActiveAt: w.LastActiveAt,
		StartedAt: w.StartedAt, CreatedAt: w.CreatedAt, URL: URL(w.ID, ws.Worker), Endpoints: []EndpointOut{},
		ShmMB: int64(w.ShmMB), Accelerator: w.Accelerator, Accelerators: spec.Resources.Accelerators,
		Worker:     WorkerRef{ID: ws.Worker.ID, Name: ws.Worker.Name, Title: ws.Worker.Title, Online: ws.WorkerOnline},
		Extensions: map[string]any{},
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

type WorkspaceCreate struct {
	Name        string    `json:"name" minLength:"1" maxLength:"128"`
	Description string    `json:"description" required:"false"`
	TemplateID  uuid.UUID `json:"template_id"`
	// Unset values fall back to the template.
	CPUm     *int64 `json:"cpu_m,omitempty" nullable:"true" minimum:"100"`
	MemoryMB *int64 `json:"memory_mb,omitempty" nullable:"true" minimum:"128"`
	GPU      *int64 `json:"gpu,omitempty" nullable:"true" minimum:"0"`
	// Class of the devices, one the template offers; empty takes the template's default.
	Accelerator string `json:"accelerator" required:"false" doc:"Class of the devices, one the template offers; empty takes the template's default."`
	// Size of /dev/shm; unset takes the template's, within the memory limit.
	ShmMB *int64 `json:"shm_mb,omitempty" nullable:"true" minimum:"0" doc:"Size of /dev/shm; unset takes the template's, within the memory limit."`
	// Size of the home volume.
	StorageMB    *int64       `json:"storage_mb,omitempty" nullable:"true" minimum:"64"`
	IdleTimeoutS *int64       `json:"idle_timeout_s,omitempty" nullable:"true" minimum:"0"`
	VolumeClass  string       `json:"volume_class" required:"false" doc:"Class of the home volume; empty takes the default."`
	Volumes      []Attachment `json:"volumes" required:"false" maxItems:"16" doc:"Volumes of the team to mount from the start."`
	// A default on a bool would also replace an explicit false.
	Start  *bool                   `json:"start,omitempty" nullable:"true" doc:"Start it right away; the default."`
	TeamID api.Nullable[uuid.UUID] `json:"team_id,omitzero" doc:"Defaults to the caller's personal team."`
	// Volumes it mounts decide instead.
	WorkerID api.Nullable[uuid.UUID] `json:"worker_id,omitzero" doc:"The worker to run it on; unset places it where its volumes are, or anywhere."`
	// What to ask of plugins that are on, by their keys.
	Extensions map[string]any `json:"extensions,omitempty" required:"false" doc:"What to ask of plugins that are on, by their keys."`
}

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
	Name         *string    `json:"name,omitempty" nullable:"true" minLength:"1" maxLength:"128"`
	Description  *string    `json:"description,omitempty" nullable:"true"`
	TemplateID   *uuid.UUID `json:"template_id,omitempty" nullable:"true"`
	CPUm         *int64     `json:"cpu_m,omitempty" nullable:"true" minimum:"100"`
	MemoryMB     *int64     `json:"memory_mb,omitempty" nullable:"true" minimum:"128"`
	GPU          *int64     `json:"gpu,omitempty" nullable:"true" minimum:"0"`
	Accelerator  *string    `json:"accelerator,omitempty" nullable:"true"`
	ShmMB        *int64     `json:"shm_mb,omitempty" nullable:"true" minimum:"0"`
	IdleTimeoutS *int64     `json:"idle_timeout_s,omitempty" nullable:"true" minimum:"0"`
}

// fields lists what the update sets, for the audit record.
func (in WorkspaceUpdate) fields() []string {
	set := map[string]bool{
		"name": in.Name != nil, "description": in.Description != nil, "template_id": in.TemplateID != nil,
		"cpu_m": in.CPUm != nil, "memory_mb": in.MemoryMB != nil, "gpu": in.GPU != nil,
		"accelerator": in.Accelerator != nil, "shm_mb": in.ShmMB != nil, "idle_timeout_s": in.IdleTimeoutS != nil,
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
	IDs    []string `json:"ids" minItems:"1" maxItems:"500"`
	Action string   `json:"action" enum:"start,stop,delete"`
}

type Mount struct {
	MountPath string `json:"mount_path" pattern:"^/[^\\s]*$" maxLength:"256"`
}

type Attachment struct {
	VolumeID  string `json:"volume_id"`
	MountPath string `json:"mount_path" pattern:"^/[^\\s]*$" maxLength:"256"`
}

type SessionRequest struct {
	// Path inside the workspace to land on.
	Path string `json:"path" required:"false" default:"/" doc:"Path inside the workspace to land on."`
}

// WorkspaceToken lets the platform's pages call a workspace's sidecar, in
// the X-Idekube-Token header, until it expires.
type WorkspaceToken struct {
	Token     string    `json:"token"`
	URL       string    `json:"url" doc:"Where the workspace is served, without a trailing slash."`
	ExpiresAt time.Time `json:"expires_at"`
}

type SessionOut struct {
	URL string `json:"url"`
}

type WorkspacePath struct {
	WorkspaceID string `path:"workspace_id"`
}

type AttachmentPath struct {
	WorkspaceID string `path:"workspace_id"`
	VolumeID    string `path:"volume_id"`
}

func (s *Workspaces) reply(ctx context.Context, tx *db.Tx, ws Workspace, err error) (*api.Body[WorkspaceOut], error) {
	if err != nil {
		return nil, err
	}
	described, err := s.described(ctx, tx, ws)
	if err != nil {
		return nil, err
	}
	return api.Reply(described[0]), nil
}

func (s *Workspaces) routes(a *api.API) {
	s.variableRoutes(a)
	op := func(method, path, id string) api.Op { return api.Operation(method, path, id, "workspaces") }

	api.Register(a, op(http.MethodGet, "/v1/workspaces", "list_workspaces"), api.Authenticated,
		func(ctx context.Context, r *api.Request, in *struct {
			api.Paging
			Q      string    `query:"q"`
			Phase  string    `query:"phase"`
			All    bool      `query:"all" doc:"Every team's workspaces instead of the caller's teams'; needs workspace:read."`
			TeamID uuid.UUID `query:"team_id"`
		},
		) (*api.Body[api.Page[WorkspaceOut]], error) {
			filter := store.ListWorkspacesParams{Phase: in.Phase, Q: in.Q, Lim: in.Limit, Off: in.Offset}
			if !in.All || !r.Actor.Can(Read) && !r.Actor.Can(Manage) {
				filter.Member = &r.Actor.ID
			}
			if in.TeamID != uuid.Nil {
				filter.TeamID = &in.TeamID
			}
			q := store.New(r.Tx)
			rows, err := q.ListWorkspaces(ctx, filter)
			if err != nil {
				return nil, err
			}
			total, err := q.CountWorkspaces(ctx, store.CountWorkspacesParams{
				Member: filter.Member, TeamID: filter.TeamID, Phase: filter.Phase, Q: filter.Q,
			})
			if err != nil {
				return nil, err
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

	api.Register(a, api.Created(op(http.MethodPost, "/v1/workspaces", "create_workspace")), api.Authenticated,
		func(ctx context.Context, r *api.Request, in *struct{ Body WorkspaceCreate }) (*api.Body[WorkspaceOut], error) {
			teamID := in.Body.TeamID.Value
			if !in.Body.TeamID.Valid {
				var err error
				if teamID, err = team.Personal(ctx, r.Tx, r.Actor.ID); err != nil {
					return nil, err
				}
			}
			ws, err := s.create(ctx, r.Tx, r.Actor, teamID, in.Body)
			return s.reply(ctx, r.Tx, ws, err)
		})

	api.Register(a, op(http.MethodPost, "/v1/workspaces/batch", "batch_workspaces"), api.Authenticated,
		func(ctx context.Context, r *api.Request, in *struct{ Body WorkspaceBatch }) (*api.Body[api.BatchResult], error) {
			action := map[string]func(*db.Tx, Workspace) error{
				"start":  func(tx *db.Tx, ws Workspace) error { _, err := s.start(ctx, tx, r.Actor, ws); return err },
				"stop":   func(tx *db.Tx, ws Workspace) error { _, err := s.stop(ctx, tx, r.Actor, ws, ""); return err },
				"delete": func(tx *db.Tx, ws Workspace) error { return s.delete(ctx, tx, r.Actor, ws) },
			}[in.Body.Action]
			result, err := api.Batch(ctx, r.Tx, in.Body.IDs, func(id string) string { return id },
				func(tx *db.Tx, id string) error {
					ws, err := s.act(ctx, tx, r.Actor, id, in.Body.Action)
					if err != nil {
						return err
					}
					return action(tx, ws)
				})
			return api.Reply(result), err
		})

	api.Register(a, op(http.MethodGet, "/v1/workspaces/{workspace_id}", "get_workspace"), api.Authenticated,
		func(ctx context.Context, r *api.Request, in *WorkspacePath) (*api.Body[WorkspaceOut], error) {
			ws, err := s.get(ctx, r.Tx, r.Actor, in.WorkspaceID, false)
			return s.reply(ctx, r.Tx, ws, err)
		})

	api.Register(a, op(http.MethodPatch, "/v1/workspaces/{workspace_id}", "update_workspace"), api.Authenticated,
		func(ctx context.Context, r *api.Request, in *struct {
			WorkspacePath
			Body WorkspaceUpdate
		},
		) (*api.Body[WorkspaceOut], error) {
			ws, err := s.act(ctx, r.Tx, r.Actor, in.WorkspaceID, OpUpdate)
			if err != nil {
				return nil, err
			}
			ws, err = s.update(ctx, r.Tx, r.Actor, ws, in.Body)
			return s.reply(ctx, r.Tx, ws, err)
		})

	api.Register(a, op(http.MethodPost, "/v1/workspaces/{workspace_id}/start", "start_workspace"), api.Authenticated,
		func(ctx context.Context, r *api.Request, in *WorkspacePath) (*api.Body[WorkspaceOut], error) {
			ws, err := s.act(ctx, r.Tx, r.Actor, in.WorkspaceID, OpStart)
			if err != nil {
				return nil, err
			}
			ws, err = s.start(ctx, r.Tx, r.Actor, ws)
			return s.reply(ctx, r.Tx, ws, err)
		})

	api.Register(a, op(http.MethodPost, "/v1/workspaces/{workspace_id}/stop", "stop_workspace"), api.Authenticated,
		func(ctx context.Context, r *api.Request, in *WorkspacePath) (*api.Body[WorkspaceOut], error) {
			ws, err := s.act(ctx, r.Tx, r.Actor, in.WorkspaceID, OpStop)
			if err != nil {
				return nil, err
			}
			ws, err = s.stop(ctx, r.Tx, r.Actor, ws, "")
			return s.reply(ctx, r.Tx, ws, err)
		})

	api.Register(a, op(http.MethodDelete, "/v1/workspaces/{workspace_id}", "delete_workspace"), api.Authenticated,
		func(ctx context.Context, r *api.Request, in *WorkspacePath) (*struct{}, error) {
			ws, err := s.act(ctx, r.Tx, r.Actor, in.WorkspaceID, OpDelete)
			if err != nil {
				return nil, err
			}
			return nil, s.delete(ctx, r.Tx, r.Actor, ws)
		})

	api.Register(a, op(http.MethodPost, "/v1/workspaces/{workspace_id}/session", "open_workspace"), api.Authenticated,
		func(ctx context.Context, r *api.Request, in *struct {
			WorkspacePath
			Body SessionRequest
		},
		) (*api.Body[SessionOut], error) {
			ws, err := s.get(ctx, r.Tx, r.Actor, in.WorkspaceID, true)
			if err != nil {
				return nil, err
			}
			opened, err := s.openURL(r.Actor, ws, in.Body.Path)
			return api.Reply(SessionOut{URL: opened}), err
		})

	api.Register(a, op(http.MethodPost, "/v1/workspaces/{workspace_id}/token", "workspace_token"), api.Authenticated,
		func(ctx context.Context, r *api.Request, in *WorkspacePath) (*api.Body[WorkspaceToken], error) {
			ws, err := s.get(ctx, r.Tx, r.Actor, in.WorkspaceID, true)
			if err != nil {
				return nil, err
			}
			base := URL(ws.Workspace.ID, ws.Worker)
			if base == nil {
				return nil, apierr.BadRequest("workspace_domain_unset", "the workspace's worker serves no domain")
			}
			expires := time.Now().Add(tokenTTL)
			return api.Reply(WorkspaceToken{
				Token: s.d.Signer.Encode(SessionAudience(ws.Workspace.ID), r.Actor.ID.String(), tokenTTL),
				URL:   strings.TrimSuffix(*base, "/"), ExpiresAt: expires,
			}), nil
		})

	api.Register(a, op(http.MethodPut, "/v1/workspaces/{workspace_id}/volumes/{volume_id}", "attach_volume"),
		api.Authenticated,
		func(ctx context.Context, r *api.Request, in *struct {
			AttachmentPath
			Body Mount
		},
		) (*api.Body[storage.VolumeOut], error) {
			ws, err := s.act(ctx, r.Tx, r.Actor, in.WorkspaceID, OpAttach)
			if err != nil {
				return nil, err
			}
			volume, err := s.volumes.Get(ctx, r.Tx, r.Actor, in.VolumeID, true)
			if err != nil {
				return nil, err
			}
			volume, err = s.attach(ctx, r.Tx, r.Actor, ws, volume, in.Body.MountPath)
			return api.Reply(storage.Out(volume)), err
		})

	api.Register(a, op(http.MethodDelete, "/v1/workspaces/{workspace_id}/volumes/{volume_id}", "detach_volume"),
		api.Authenticated,
		func(ctx context.Context, r *api.Request, in *AttachmentPath) (*struct{}, error) {
			ws, err := s.act(ctx, r.Tx, r.Actor, in.WorkspaceID, OpDetach)
			if err != nil {
				return nil, err
			}
			volume, err := s.volumes.Get(ctx, r.Tx, r.Actor, in.VolumeID, true)
			if err != nil {
				return nil, err
			}
			return nil, s.detach(ctx, r.Tx, r.Actor, ws, volume)
		})

}
