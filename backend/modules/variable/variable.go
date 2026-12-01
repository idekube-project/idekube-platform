// Package variable keeps the environment variables people set for their
// workspaces, their own and each workspace's, sealed, and hands them to the
// workspaces' sidecars.
package variable

import (
	"cmp"
	"context"
	"embed"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/audit"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/modules/variable/store"
	"github.com/idekube-project/idekube-platform/backend/modules/workspace"
)

//go:embed migrations/*.sql
var migrations embed.FS

const Name = "variable"

type Variables struct {
	d          *module.Deps
	workspaces *workspace.Workspaces
}

func New(d *module.Deps, workspaces *workspace.Workspaces) *Variables {
	v := &Variables{d: d, workspaces: workspaces}
	workspaces.Contribute(workspace.Contribution{Plugin: Name, Provision: v.sidecar})
	return v
}

// What one owner, a user or a workspace, may hold. A workspace's sidecar
// is handed its own and its creator's in one message, which must stay well
// within what a worker's link carries.
const (
	maxVariables     = 100
	maxVariableBytes = 32 << 10
	maxOwnerBytes    = 256 << 10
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

func (v *Variables) out(rows []store.Variable) ([]VariableOut, error) {
	out := make([]VariableOut, 0, len(rows))
	for _, row := range rows {
		value, err := v.d.Signer.Open(row.Value)
		if err != nil {
			return nil, err
		}
		out = append(out, VariableOut{Name: row.Name, Value: string(value), UpdatedAt: row.UpdatedAt})
	}
	return out, nil
}

func (v *Variables) routes(a *api.API) {
	op := func(method, path, id string) api.Op { return api.Operation(method, path, id, "Variables") }
	personalWrite := api.Personal.WithScope("account:write")
	workspaceWrite := api.Scoped("workspaces:write", workspace.Manage)

	api.Register(a, op(http.MethodGet, "/v1/users/me/variables", "list_my_variables"), personalWrite,
		func(ctx context.Context, r *api.Request, _ *struct{}) (*api.Body[[]VariableOut], error) {
			rows, err := store.New(r.Tx).ListUserVariables(ctx, &r.Actor.ID)
			if err != nil {
				return nil, err
			}
			out, err := v.out(rows)
			return api.Reply(out), err
		})

	api.Register(a, op(http.MethodPut, "/v1/users/me/variables/{name}", "set_my_variable"), personalWrite,
		func(ctx context.Context, r *api.Request, in *struct {
			VariablePath
			Body VariableIn
		},
		) (*api.Body[VariableOut], error) {
			if err := checkVariable(in.Name, in.Body.Value); err != nil {
				return nil, err
			}
			q := store.New(r.Tx)
			sealed := v.d.Signer.Seal([]byte(in.Body.Value))
			if err := q.LockVariablesOf(ctx, r.Actor.ID.String()); err != nil {
				return nil, err
			}
			held, err := q.UserVariablesBesides(ctx, store.UserVariablesBesidesParams{UserID: &r.Actor.ID, Name: in.Name})
			if err := room(held.Count, held.Bytes, in.Name, sealed, err); err != nil {
				return nil, err
			}
			row, err := q.SetUserVariable(ctx, store.SetUserVariableParams{
				UserID: &r.Actor.ID, Name: in.Name, Value: sealed,
			})
			if err != nil {
				return nil, err
			}
			v.workspaces.NudgeRevisions(r.Tx)
			err = v.d.Audit.Record(ctx, r.Tx, r.Actor, "user.variable_set", r.Actor.ID.String(), audit.Detail{"name": in.Name})
			return api.Reply(VariableOut{Name: row.Name, Value: in.Body.Value, UpdatedAt: row.UpdatedAt}), err
		})

	api.Register(a, op(http.MethodDelete, "/v1/users/me/variables/{name}", "delete_my_variable"), personalWrite,
		func(ctx context.Context, r *api.Request, in *VariablePath) (*struct{}, error) {
			n, err := store.New(r.Tx).DeleteUserVariable(ctx, store.DeleteUserVariableParams{UserID: &r.Actor.ID, Name: in.Name})
			if err == nil && n == 0 {
				err = apierr.NotFound("not_found", "no variable named %s", in.Name)
			}
			if err != nil {
				return nil, err
			}
			v.workspaces.NudgeRevisions(r.Tx)
			return nil, v.d.Audit.Record(ctx, r.Tx, r.Actor, "user.variable_delete", r.Actor.ID.String(), audit.Detail{"name": in.Name})
		})

	api.Register(a, op(http.MethodGet, "/v1/workspaces/{workspace_id}/variables", "list_workspace_variables"),
		workspaceWrite,
		func(ctx context.Context, r *api.Request, in *workspace.WorkspacePath) (*api.Body[[]VariableOut], error) {
			// Values may be secrets: only those who may change the workspace see them.
			ws, err := v.workspaces.Find(ctx, r.Tx, r.Actor, in.WorkspaceID, true)
			if err != nil {
				return nil, err
			}
			out, err := v.Of(ctx, r.Tx, ws.Workspace.ID)
			return api.Reply(out), err
		})

	api.Register(a, op(http.MethodPut, "/v1/workspaces/{workspace_id}/variables/{name}", "set_workspace_variable"),
		workspaceWrite,
		func(ctx context.Context, r *api.Request, in *struct {
			WorkspaceVariablePath
			Body VariableIn
		},
		) (*api.Body[VariableOut], error) {
			ws, err := v.workspaces.Act(ctx, r.Tx, r.Actor, in.WorkspaceID)
			if err != nil {
				return nil, err
			}
			out, err := v.Set(audit.WithTeam(ctx, ws.Workspace.TeamID), r.Tx, r.Actor, ws.Workspace.ID, in.Name, in.Body.Value)
			return api.Reply(out), err
		})

	api.Register(a, op(http.MethodDelete, "/v1/workspaces/{workspace_id}/variables/{name}", "delete_workspace_variable"),
		workspaceWrite,
		func(ctx context.Context, r *api.Request, in *WorkspaceVariablePath) (*struct{}, error) {
			ws, err := v.workspaces.Act(ctx, r.Tx, r.Actor, in.WorkspaceID)
			if err != nil {
				return nil, err
			}
			return nil, v.Unset(audit.WithTeam(ctx, ws.Workspace.TeamID), r.Tx, r.Actor, ws.Workspace.ID, in.Name)
		})
}

// Of lists a workspace's own variables. Of, Set and Unset serve the routes
// and the modules that change the workspaces they manage, which have
// authorized actor.
func (v *Variables) Of(ctx context.Context, q db.DBTX, workspaceID string) ([]VariableOut, error) {
	rows, err := store.New(q).ListWorkspaceVariables(ctx, &workspaceID)
	if err != nil {
		return nil, err
	}
	return v.out(rows)
}

// Set sets a variable of a workspace's.
func (v *Variables) Set(ctx context.Context, tx *db.Tx, actor *authz.Principal, workspaceID, name, value string) (VariableOut, error) {
	if err := checkVariable(name, value); err != nil {
		return VariableOut{}, err
	}
	q := store.New(tx)
	sealed := v.d.Signer.Seal([]byte(value))
	if err := q.LockVariablesOf(ctx, workspaceID); err != nil {
		return VariableOut{}, err
	}
	held, err := q.WorkspaceVariablesBesides(ctx, store.WorkspaceVariablesBesidesParams{
		WorkspaceID: &workspaceID, Name: name,
	})
	if err := room(held.Count, held.Bytes, name, sealed, err); err != nil {
		return VariableOut{}, err
	}
	row, err := q.SetWorkspaceVariable(ctx, store.SetWorkspaceVariableParams{
		WorkspaceID: &workspaceID, Name: name, Value: sealed,
	})
	if err != nil {
		return VariableOut{}, err
	}
	v.workspaces.NudgeRevisions(tx)
	err = v.d.Audit.Record(ctx, tx, actor, "workspace.variable_set", workspaceID, audit.Detail{"name": name})
	return VariableOut{Name: row.Name, Value: value, UpdatedAt: row.UpdatedAt}, err
}

// Unset deletes a variable of a workspace's.
func (v *Variables) Unset(ctx context.Context, tx *db.Tx, actor *authz.Principal, workspaceID, name string) error {
	n, err := store.New(tx).DeleteWorkspaceVariable(ctx, store.DeleteWorkspaceVariableParams{
		WorkspaceID: &workspaceID, Name: name,
	})
	if err == nil && n == 0 {
		err = apierr.NotFound("not_found", "no variable named %s", name)
	}
	if err != nil {
		return err
	}
	v.workspaces.NudgeRevisions(tx)
	return v.d.Audit.Record(ctx, tx, actor, "workspace.variable_delete", workspaceID, audit.Detail{"name": name})
}

// room refuses one more variable for an owner that has the most it may keep.
// Replacing one still counts it, which only matters at the limit.
// room checks that an owner holding count other variables of bytes in all
// may also hold name with its sealed value.
func room(count, bytes int64, name string, sealed []byte, err error) error {
	switch {
	case err != nil:
		return err
	case count >= maxVariables:
		return apierr.Conflict("too_many_variables", "delete a variable first; at most %d are kept", maxVariables)
	case bytes+int64(len(name)+len(sealed)) > maxOwnerBytes:
		return apierr.Conflict("variables_too_large", "delete or shorten a variable first; at most %d KiB are kept in all",
			maxOwnerBytes>>10)
	}
	return nil
}

// sidecar hands a workspace's sidecar its variables: the workspace's own,
// and its creator's while the workspace is in a team of theirs. The
// workspace's own win.
func (v *Variables) sidecar(ctx context.Context, q db.DBTX, ws workspace.Seen, p *workspace.Provisioning) error {
	variables, err := store.New(q).SidecarVariables(ctx, store.SidecarVariablesParams{
		WorkspaceID: ws.ID, Creators: ws.CreatorsOwn,
	})
	if err != nil {
		return err
	}
	slices.SortFunc(variables, func(a, b store.SidecarVariablesRow) int {
		return cmp.Compare(boolOrder(a.Own), boolOrder(b.Own))
	})
	for _, variable := range variables {
		value, err := v.d.Signer.Open(variable.Value)
		if err != nil {
			return err
		}
		p.Env(variable.Name, string(value))
	}
	return nil
}

func boolOrder(b bool) int {
	if b {
		return 1
	}
	return 0
}

const maxResealAttempts = 8

func (v *Variables) reseal(ctx context.Context, tx *db.Tx) (int, error) {
	q := store.New(tx)
	rows, err := q.ListVariablesForReseal(ctx)
	if err != nil {
		return 0, err
	}
	updated := 0
	for _, row := range rows {
		cur := row.Value
		done := false
		for range maxResealAttempts {
			sealed, changed, err := v.d.Signer.Reseal(cur)
			if err != nil {
				return updated, err
			}
			if !changed {
				done = true
				break
			}
			n, err := q.UpdateVariableValueCAS(ctx, store.UpdateVariableValueCASParams{
				ID: row.ID, Value: sealed, OldValue: cur,
			})
			if err != nil {
				return updated, err
			}
			if n == 1 {
				updated++
				done = true
				break
			}
			// Concurrent writer updated or deleted the row; reload and only
			// reseal if the latest ciphertext is still stale.
			fresh, err := q.GetVariableForReseal(ctx, row.ID)
			if db.IsNotFound(err) {
				done = true
				break
			}
			if err != nil {
				return updated, err
			}
			cur = fresh.Value
		}
		if !done {
			return updated, fmt.Errorf("variable %s changed concurrently during reseal", row.ID)
		}
	}
	return updated, nil
}

func (v *Variables) Module() *module.Module {
	return &module.Module{
		Name:       Name,
		Migrations: module.Migrations(migrations),
		Actions:    []string{"user.variable_set", "user.variable_delete", "workspace.variable_set", "workspace.variable_delete"},
		Routes:     v.routes,
		Reseal:     v.reseal,
	}
}
