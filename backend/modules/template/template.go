// Package template owns what workspaces are created from.
package template

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/schema"
	"github.com/idekube-project/idekube-platform/backend/modules/audit"
	"github.com/idekube-project/idekube-platform/backend/modules/template/store"
)

type Resources struct {
	CPUm      int64 `json:"cpu_m" default:"2000" minimum:"100"`
	MemoryMB  int64 `json:"memory_mb" default:"4096" minimum:"128"`
	StorageMB int64 `json:"storage_mb" default:"10240" minimum:"0"`
	GPU       int64 `json:"gpu" default:"0" minimum:"0"`
}

// TemplateSpec is what a workspace runs. Fields this version does not know
// are ignored, so a spec written for a plugin or a newer release still loads.
type TemplateSpec struct {
	Image string `json:"image" minLength:"1"`
	// The single HTTP port the workspace serves on.
	Port    int32             `json:"port" default:"80" minimum:"1" maximum:"65535"`
	Command []string          `json:"command"`
	Args    []string          `json:"args"`
	Env     map[string]string `json:"env"`
	// Mount path of the home volume; empty means the workspace has none.
	Home        string    `json:"home" default:"/home/idekube"`
	Resources   Resources `json:"resources"`
	GPUResource string    `json:"gpu_resource" default:"nvidia.com/gpu"`
	// Name of a RuntimeClass, e.g. for a GPU runtime.
	RuntimeClass string `json:"runtime_class"`
	// Path prefixes served without platform authentication.
	PublicPaths []string `json:"public_paths"`
}

func defaults() TemplateSpec {
	return TemplateSpec{
		Port: 80, Command: []string{}, Args: []string{}, Env: map[string]string{}, Home: "/home/idekube",
		Resources:   Resources{CPUm: 2000, MemoryMB: 4096, StorageMB: 10240},
		GPUResource: "nvidia.com/gpu", PublicPaths: []string{},
	}
}

// Parse reads a stored spec with defaults filled in.
func Parse(raw []byte) (TemplateSpec, error) {
	return schema.Decode(raw, defaults())
}

// Spec is a spec as written; it must parse, and is stored unchanged.
type Spec = map[string]any

func validSpec(spec Spec) (json.RawMessage, error) {
	raw, err := json.Marshal(spec)
	if err != nil {
		return nil, err
	}
	_, err = Parse(raw)
	return raw, err
}

// Enabled returns the spec of a template that may be used, as written.
func Enabled(ctx context.Context, tx db.DBTX, id uuid.UUID) (json.RawMessage, error) {
	t, err := store.New(tx).GetTemplate(ctx, id)
	if db.IsNotFound(err) || err == nil && !t.Enabled {
		return nil, apierr.NotFound("template_unavailable", "template not found or disabled")
	}
	return t.Spec, err
}

type TemplateOut struct {
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	// As written, including fields this version does not interpret.
	Spec      Spec      `json:"spec" doc:"As written, including fields this version does not interpret."`
	Enabled   bool      `json:"enabled"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	// The spec as the platform reads it, with defaults filled in.
	Resolved TemplateSpec `json:"resolved" doc:"spec as the platform reads it, with defaults filled in."`
}

func out(t store.Template) (TemplateOut, error) {
	o := TemplateOut{
		ID: t.ID, Name: t.Name, Description: t.Description, Enabled: t.Enabled,
		CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt,
	}
	if err := json.Unmarshal(t.Spec, &o.Spec); err != nil {
		return o, err
	}
	o.Resolved, _ = schema.Decode(t.Spec, defaults())
	return o, nil
}

type TemplateCreate struct {
	Name        string `json:"name" minLength:"1" maxLength:"128"`
	Description string `json:"description" required:"false"`
	Spec        Spec   `json:"spec"`
	Enabled     bool   `json:"enabled" required:"false" default:"true"`
}

type TemplateUpdate struct {
	Name        *string `json:"name,omitempty" nullable:"true" minLength:"1" maxLength:"128"`
	Description *string `json:"description,omitempty" nullable:"true"`
	Spec        Spec    `json:"spec,omitempty" nullable:"true"`
	Enabled     *bool   `json:"enabled,omitempty" nullable:"true"`
}

type TemplatePath struct {
	TemplateID uuid.UUID `path:"template_id"`
}

func get(ctx context.Context, tx *db.Tx, id uuid.UUID) (store.Template, error) {
	t, err := store.New(tx).GetTemplate(ctx, id)
	if db.IsNotFound(err) {
		return t, apierr.NotFound("not_found", "template not found")
	}
	return t, err
}

func reply(t store.Template, err error) (*api.Body[TemplateOut], error) {
	if err != nil {
		return nil, err
	}
	o, err := out(t)
	return api.Reply(o), err
}

func routes(a *api.API) {
	op := func(method, path, id string) api.Op { return api.Operation(method, path, id, "templates") }
	read, write := api.Require("template:read"), api.Require("template:write")

	api.Register(a, op(http.MethodGet, "/v1/templates", "list_templates"), read,
		func(ctx context.Context, r *api.Request, in *struct {
			api.Paging
			Q string `query:"q"`
		},
		) (*api.Body[api.Page[TemplateOut]], error) {
			q := store.New(r.Tx)
			all := r.Actor.Can("template:write")
			rows, err := q.ListTemplates(ctx, store.ListTemplatesParams{
				IncludeDisabled: all, Q: in.Q, Lim: in.Limit, Off: in.Offset,
			})
			if err != nil {
				return nil, err
			}
			total, err := q.CountTemplates(ctx, store.CountTemplatesParams{IncludeDisabled: all, Q: in.Q})
			if err != nil {
				return nil, err
			}
			page := api.Page[TemplateOut]{Items: make([]TemplateOut, len(rows)), Total: total}
			for i, row := range rows {
				if page.Items[i], err = out(row); err != nil {
					return nil, err
				}
			}
			return api.Reply(page), nil
		})

	api.Register(a, api.Created(op(http.MethodPost, "/v1/templates", "create_template")), write,
		func(ctx context.Context, r *api.Request, in *struct{ Body TemplateCreate }) (*api.Body[TemplateOut], error) {
			spec, err := validSpec(in.Body.Spec)
			if err != nil {
				return nil, err
			}
			t, err := store.New(r.Tx).CreateTemplate(ctx, store.CreateTemplateParams{
				Name: in.Body.Name, Description: in.Body.Description, Spec: spec, Enabled: in.Body.Enabled,
				CreatedBy: &r.Actor.ID,
			})
			if err != nil {
				return nil, err
			}
			err = audit.Record(ctx, r.Tx, r.Actor, "template.create", t.ID.String(), audit.Detail{"name": t.Name})
			return reply(t, err)
		})

	api.Register(a, op(http.MethodGet, "/v1/templates/{template_id}", "get_template"), read,
		func(ctx context.Context, r *api.Request, in *TemplatePath) (*api.Body[TemplateOut], error) {
			return reply(get(ctx, r.Tx, in.TemplateID))
		})

	api.Register(a, op(http.MethodPatch, "/v1/templates/{template_id}", "update_template"), write,
		func(ctx context.Context, r *api.Request, in *struct {
			TemplatePath
			Body TemplateUpdate
		},
		) (*api.Body[TemplateOut], error) {
			t, err := get(ctx, r.Tx, in.TemplateID)
			if err != nil {
				return nil, err
			}
			row := store.UpdateTemplateParams{
				ID: t.ID, Name: t.Name, Description: t.Description, Spec: t.Spec, Enabled: t.Enabled,
			}
			if in.Body.Name != nil {
				row.Name = *in.Body.Name
			}
			if in.Body.Description != nil {
				row.Description = *in.Body.Description
			}
			if in.Body.Spec != nil {
				if row.Spec, err = validSpec(in.Body.Spec); err != nil {
					return nil, err
				}
			}
			if in.Body.Enabled != nil {
				row.Enabled = *in.Body.Enabled
			}
			if t, err = store.New(r.Tx).UpdateTemplate(ctx, row); err != nil {
				return nil, err
			}
			err = audit.Record(ctx, r.Tx, r.Actor, "template.update", t.ID.String(), audit.Detail{"name": t.Name})
			return reply(t, err)
		})

	api.Register(a, op(http.MethodDelete, "/v1/templates/{template_id}", "delete_template"), write,
		func(ctx context.Context, r *api.Request, in *TemplatePath) (*struct{}, error) {
			t, err := get(ctx, r.Tx, in.TemplateID)
			if err != nil {
				return nil, err
			}
			if err := store.New(r.Tx).DeleteTemplate(ctx, t.ID); err != nil {
				return nil, err
			}
			return nil, audit.Record(ctx, r.Tx, r.Actor, "template.delete", t.ID.String(), audit.Detail{"name": t.Name})
		})
}

func New(*module.Deps) *module.Module {
	return &module.Module{
		Name:   "template",
		Routes: routes,
		Permissions: []authz.Permission{
			{Name: "template:read", Description: "See the enabled templates."},
			{Name: "template:write", Description: "Create, change, enable and delete templates."},
		},
		Grants: map[string][]string{
			authz.Default: {"template:read"}, "admin": {"template:read", "template:write"},
			"template_author": {"template:read", "template:write"},
		},
	}
}
