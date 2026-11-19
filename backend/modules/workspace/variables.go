package workspace

import (
	"cmp"
	"context"
	"crypto/subtle"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/config"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/objectstore"
	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/modules/audit"
	"github.com/idekube-project/idekube-platform/backend/modules/team"
	"github.com/idekube-project/idekube-platform/backend/modules/template"
	"github.com/idekube-project/idekube-platform/backend/modules/user"
	workers "github.com/idekube-project/idekube-platform/backend/modules/worker"
	"github.com/idekube-project/idekube-platform/backend/modules/workspace/store"
)

const (
	maxVariables     = 100
	maxVariableBytes = 32 << 10
)

// A name every shell accepts; the platform's own and the dynamic loader's are reserved.
var (
	variableName      = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	reservedVariables = []string{"IDEKUBE_", "LD_"}
)

type VariableOut struct {
	Name      string    `json:"name"`
	Value     string    `json:"value"`
	UpdatedAt time.Time `json:"updated_at"`
}

type VariableIn struct {
	Value string `json:"value" maxLength:"32768" doc:"One line: encode anything with line breaks, e.g. in base64."`
}

type VariablePath struct {
	Name string `path:"name" maxLength:"128"`
}

type WorkspaceVariablePath struct {
	WorkspaceID string `path:"workspace_id"`
	Name        string `path:"name" maxLength:"128"`
}

func checkVariable(name, value string) error {
	if !variableName.MatchString(name) {
		return apierr.Invalid("'%s' is not a variable name: letters, digits and underscores, not starting with a digit", name)
	}
	upper := strings.ToUpper(name)
	if slices.ContainsFunc(reservedVariables, func(prefix string) bool { return strings.HasPrefix(upper, prefix) }) {
		return apierr.Invalid("names starting with %s are reserved", strings.Join(reservedVariables, " or "))
	}
	if len(value) > maxVariableBytes || strings.ContainsFunc(value, unicode.IsControl) {
		return apierr.Invalid("a value is one line of at most %d bytes", maxVariableBytes)
	}
	return nil
}

func (s *Workspaces) variables(rows []store.Variable) ([]VariableOut, error) {
	out := make([]VariableOut, 0, len(rows))
	for _, row := range rows {
		value, err := s.d.Signer.Open(row.Value)
		if err != nil {
			return nil, err
		}
		out = append(out, VariableOut{Name: row.Name, Value: string(value), UpdatedAt: row.UpdatedAt})
	}
	return out, nil
}

func (s *Workspaces) variableRoutes(a *api.API) {
	op := func(method, path, id string) api.Op { return api.Operation(method, path, id, "Variables") }

	api.Register(a, op(http.MethodGet, "/v1/users/me/variables", "list_my_variables"), api.Authenticated,
		func(ctx context.Context, r *api.Request, _ *struct{}) (*api.Body[[]VariableOut], error) {
			rows, err := store.New(r.Tx).ListUserVariables(ctx, &r.Actor.ID)
			if err != nil {
				return nil, err
			}
			out, err := s.variables(rows)
			return api.Reply(out), err
		})

	api.Register(a, op(http.MethodPut, "/v1/users/me/variables/{name}", "set_my_variable"), api.Authenticated,
		func(ctx context.Context, r *api.Request, in *struct {
			VariablePath
			Body VariableIn
		},
		) (*api.Body[VariableOut], error) {
			if err := checkVariable(in.Name, in.Body.Value); err != nil {
				return nil, err
			}
			q := store.New(r.Tx)
			if err := room(q.CountUserVariables(ctx, &r.Actor.ID)); err != nil {
				return nil, err
			}
			row, err := q.SetUserVariable(ctx, store.SetUserVariableParams{
				UserID: &r.Actor.ID, Name: in.Name, Value: s.d.Signer.Seal([]byte(in.Body.Value)),
			})
			if err != nil {
				return nil, err
			}
			err = audit.Record(ctx, r.Tx, r.Actor, "user.variable_set", r.Actor.ID.String(), audit.Detail{"name": in.Name})
			return api.Reply(VariableOut{Name: row.Name, Value: in.Body.Value, UpdatedAt: row.UpdatedAt}), err
		})

	api.Register(a, op(http.MethodDelete, "/v1/users/me/variables/{name}", "delete_my_variable"), api.Authenticated,
		func(ctx context.Context, r *api.Request, in *VariablePath) (*struct{}, error) {
			n, err := store.New(r.Tx).DeleteUserVariable(ctx, store.DeleteUserVariableParams{UserID: &r.Actor.ID, Name: in.Name})
			if err == nil && n == 0 {
				err = apierr.NotFound("not_found", "no variable named %s", in.Name)
			}
			if err != nil {
				return nil, err
			}
			return nil, audit.Record(ctx, r.Tx, r.Actor, "user.variable_delete", r.Actor.ID.String(), audit.Detail{"name": in.Name})
		})

	api.Register(a, op(http.MethodGet, "/v1/workspaces/{workspace_id}/variables", "list_workspace_variables"),
		api.Authenticated,
		func(ctx context.Context, r *api.Request, in *WorkspacePath) (*api.Body[[]VariableOut], error) {
			// Values may be secrets: only those who may change the workspace see them.
			ws, err := s.get(ctx, r.Tx, r.Actor, in.WorkspaceID, true)
			if err != nil {
				return nil, err
			}
			rows, err := store.New(r.Tx).ListWorkspaceVariables(ctx, &ws.Workspace.ID)
			if err != nil {
				return nil, err
			}
			out, err := s.variables(rows)
			return api.Reply(out), err
		})

	api.Register(a, op(http.MethodPut, "/v1/workspaces/{workspace_id}/variables/{name}", "set_workspace_variable"),
		api.Authenticated,
		func(ctx context.Context, r *api.Request, in *struct {
			WorkspaceVariablePath
			Body VariableIn
		},
		) (*api.Body[VariableOut], error) {
			if err := checkVariable(in.Name, in.Body.Value); err != nil {
				return nil, err
			}
			ws, err := s.get(ctx, r.Tx, r.Actor, in.WorkspaceID, true)
			if err != nil {
				return nil, err
			}
			q := store.New(r.Tx)
			if err := room(q.CountWorkspaceVariables(ctx, &ws.Workspace.ID)); err != nil {
				return nil, err
			}
			row, err := q.SetWorkspaceVariable(ctx, store.SetWorkspaceVariableParams{
				WorkspaceID: &ws.Workspace.ID, Name: in.Name, Value: s.d.Signer.Seal([]byte(in.Body.Value)),
			})
			if err != nil {
				return nil, err
			}
			err = audit.Record(ctx, r.Tx, r.Actor, "workspace.variable_set", ws.Workspace.ID, audit.Detail{"name": in.Name})
			return api.Reply(VariableOut{Name: row.Name, Value: in.Body.Value, UpdatedAt: row.UpdatedAt}), err
		})

	api.Register(a, op(http.MethodDelete, "/v1/workspaces/{workspace_id}/variables/{name}", "delete_workspace_variable"),
		api.Authenticated,
		func(ctx context.Context, r *api.Request, in *WorkspaceVariablePath) (*struct{}, error) {
			ws, err := s.get(ctx, r.Tx, r.Actor, in.WorkspaceID, true)
			if err != nil {
				return nil, err
			}
			n, err := store.New(r.Tx).DeleteWorkspaceVariable(ctx, store.DeleteWorkspaceVariableParams{
				WorkspaceID: &ws.Workspace.ID, Name: in.Name,
			})
			if err == nil && n == 0 {
				err = apierr.NotFound("not_found", "no variable named %s", in.Name)
			}
			if err != nil {
				return nil, err
			}
			return nil, audit.Record(ctx, r.Tx, r.Actor, "workspace.variable_delete", ws.Workspace.ID, audit.Detail{"name": in.Name})
		})
}

// room refuses one more variable for an owner that has the most it may keep.
// Replacing one still counts it, which only matters at the limit.
func room(held int64, err error) error {
	if err != nil {
		return err
	}
	if held >= maxVariables {
		return apierr.Conflict("too_many_variables", "delete a variable first; at most %d are kept", maxVariables)
	}
	return nil
}

// SidecarImage is the sidecar a workspace starts with: the one the worker's
// settings name, or that of this release.
func SidecarImage(named string) string {
	return cmp.Or(named, "ghcr.io/idekube-project/idekube-platform-sidecar:"+config.Version)
}

// sidecar is what a workspace's sidecar serves, asked by the agent of the
// workspace's worker for a sidecar that presented the workspace's access token.
func (s *Workspaces) sidecar(ctx context.Context, worker uuid.UUID, in *workerv1.Sidecar) (*workerv1.SidecarConfig, error) {
	q := store.New(s.d.Pool)
	ws, err := q.GetWorkspace(ctx, in.Workspace)
	w := ws.Workspace
	if db.IsNotFound(err) || err == nil && (w.WorkerID != worker || w.DeletedAt != nil || w.AccessToken == "" ||
		subtle.ConstantTimeCompare([]byte(w.AccessToken), []byte(in.AccessToken)) != 1) {
		return nil, errors.New("not the sidecar of a workspace of this worker")
	}
	if err != nil {
		return nil, err
	}
	out := &workerv1.SidecarConfig{Revision: w.ConfigRevision, Env: map[string]string{}}
	spec, err := template.Decode(w.Spec)
	if err != nil {
		return nil, err
	}
	for _, t := range spec.Tasks {
		out.Tasks = append(out.Tasks, &workerv1.Task{Name: t.Name, Init: t.Init, Command: t.Command})
	}
	variables, err := q.SidecarVariables(ctx, w.ID)
	if err != nil {
		return nil, err
	}
	// A workspace's own variables win over its creator's.
	slices.SortFunc(variables, func(a, b store.SidecarVariablesRow) int {
		return cmp.Compare(boolOrder(a.Own), boolOrder(b.Own))
	})
	for _, v := range variables {
		value, err := s.d.Signer.Open(v.Value)
		if err != nil {
			return nil, err
		}
		out.Env[v.Name] = string(value)
	}
	if out.AuthorizedKeys, err = s.authorizedKeys(ctx, w, spec); err != nil {
		return nil, err
	}
	return out, s.served(ctx, s.d.Pool, ws, out)
}

// blobTTL is how long a workspace may read a blob it fetches with the URL
// it is given; a step that needs longer asks again.
const blobTTL = 15 * time.Minute

// blob is where a workspace reads a blob that one of its provisioning steps
// fetches: it may read nothing else.
func (s *Workspaces) blob(ctx context.Context, worker uuid.UUID, in *workerv1.Blob) (*workerv1.BlobURL, error) {
	cfg, err := s.sidecar(ctx, worker, &workerv1.Sidecar{Workspace: in.Workspace, AccessToken: in.AccessToken})
	if err != nil {
		return nil, err
	}
	if in.Blob == "" || !slices.ContainsFunc(cfg.Provision, func(p *workerv1.Provision) bool { return p.GetFetch().GetBlob() == in.Blob }) {
		return nil, errors.New("not a blob this workspace fetches")
	}
	on, err := workers.Config(ctx, s.d.Pool, worker)
	if err != nil {
		return nil, err
	}
	url, err := objectstore.Presign(ctx, in.Blob, blobTTL, on.ObjectStorageEndpoint)
	return &workerv1.BlobURL{Url: url}, err
}

func boolOrder(b bool) int {
	if b {
		return 1
	}
	return 0
}

// authorizedKeys are the SSH keys of the workspace's creator, as long as the
// template serves SSH and the creator may still open the workspace.
func (s *Workspaces) authorizedKeys(ctx context.Context, w store.Workspace, spec template.Spec) (string, error) {
	if w.CreatedBy == nil || !slices.ContainsFunc(spec.Endpoints, func(e template.Endpoint) bool { return e.Protocol == "ssh" }) {
		return "", nil
	}
	level, err := team.LevelIn(ctx, s.d.Pool, w.TeamID, *w.CreatedBy)
	if err != nil || level < team.Member {
		return "", err
	}
	return user.AuthorizedKeys(ctx, s.d.Pool, *w.CreatedBy)
}
