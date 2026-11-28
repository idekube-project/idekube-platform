package user

import (
	"cmp"
	"context"
	"net/http"
	"slices"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/audit"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/modules/user/store"
)

type RoleOut struct {
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Permissions []string  `json:"permissions"`
	Builtin     bool      `json:"builtin"`
	Holders     int64     `json:"holders" doc:"How many accounts hold the role."`
	UpdatedAt   time.Time `json:"updated_at"`
}

func roleOut(r store.Role, holders int64) RoleOut {
	o := RoleOut{
		Name: r.Name, Description: r.Description, Permissions: r.Permissions, Builtin: r.Builtin,
		Holders: holders, UpdatedAt: r.UpdatedAt,
	}
	if r.Builtin {
		o.Permissions = authz.PermissionsOf(r.Name)
	}
	if o.Permissions == nil {
		o.Permissions = []string{}
	}
	return o
}

type RoleCreate struct {
	Name        string   `json:"name" pattern:"^[a-z][a-z0-9_]{0,31}$" patternDescription:"at most 32 lower-case letters, digits and underscores, starting with a letter"`
	Description string   `json:"description" required:"false" maxLength:"512"`
	Permissions []string `json:"permissions"`
}

type RoleUpdate struct {
	Description *string  `json:"description,omitempty" nullable:"true" maxLength:"512"`
	Permissions []string `json:"permissions,omitempty" nullable:"true"`
}

func rank(role string) int {
	if i := slices.Index(authz.Builtin, role); i >= 0 {
		return i
	}
	return len(authz.Builtin)
}

type RolePath struct {
	Role string `path:"role"`
}

// grantable checks that a custom role bundles known permissions the actor holds.
func grantable(actor *authz.Principal, permissions []string) ([]string, error) {
	permissions = distinct(permissions)
	for _, p := range permissions {
		if p == authz.All || !authz.Known(p) {
			return nil, apierr.Invalid("unknown permission '%s'", p)
		}
	}
	if !actor.Covers(permissions) {
		return nil, apierr.Forbidden("forbidden", "a role cannot grant more than you hold")
	}
	return permissions, nil
}

// customRole locks a role the actor is to change or delete, and checks
// what it grants now: what another change took away is not given back.
func customRole(ctx context.Context, tx *db.Tx, actor *authz.Principal, name string) (store.Role, error) {
	role, err := store.New(tx).LockRole(ctx, name)
	if db.IsNotFound(err) {
		return role, apierr.NotFound("not_found", "unknown role '%s'", name)
	}
	if err != nil {
		return role, err
	}
	if role.Builtin {
		return role, apierr.Forbidden("builtin_role", "built-in roles cannot be changed")
	}
	if !actor.Covers(role.Permissions) {
		return role, apierr.Forbidden("forbidden", "the role grants more than you hold")
	}
	return role, nil
}

// PermissionName is one of the permissions the modules declare; the API
// describes it as the enum of them all.
type PermissionName string

func (PermissionName) Schema(huma.Registry) *huma.Schema { return api.Ref("PermissionName") }

type PermissionOut struct {
	Name        PermissionName `json:"name"`
	Description string         `json:"description"`
}

func (u *Users) roleRoutes(a *api.API) {
	op := func(method, path, id string) api.Op { return api.Operation(method, path, id, "roles") }

	api.Register(a, op(http.MethodGet, "/v1/permissions", "list_permissions"), api.Require(RoleRead),
		func(context.Context, *api.Request, *struct{}) (*api.Body[[]PermissionOut], error) {
			catalog := authz.Catalog()
			out := make([]PermissionOut, len(catalog))
			for i, p := range catalog {
				out[i] = PermissionOut{Name: PermissionName(p.Name), Description: p.Description}
			}
			return api.Reply(out), nil
		})

	api.Register(a, op(http.MethodGet, "/v1/roles", "list_roles"), api.Require(RoleRead),
		func(ctx context.Context, r *api.Request, _ *struct{}) (*api.Body[[]RoleOut], error) {
			rows, err := store.New(r.Tx).ListRoles(ctx)
			if err != nil {
				return nil, err
			}
			out := make([]RoleOut, len(rows))
			for i, row := range rows {
				out[i] = roleOut(store.Role{
					Name: row.Name, Description: row.Description, Permissions: row.Permissions,
					Builtin: row.Builtin, UpdatedAt: row.UpdatedAt,
				}, row.Holders)
			}
			// Built-in roles in the order they are declared, from most to least powerful.
			slices.SortStableFunc(out, func(x, y RoleOut) int {
				return cmp.Compare(rank(x.Name), rank(y.Name))
			})
			return api.Reply(out), nil
		})

	api.Register(a, api.Created(op(http.MethodPost, "/v1/roles", "create_role")), api.Require(RoleWrite),
		func(ctx context.Context, r *api.Request, in *struct{ Body RoleCreate }) (*api.Body[RoleOut], error) {
			permissions, err := grantable(r.Actor, in.Body.Permissions)
			if err != nil {
				return nil, err
			}
			var role store.Role
			err = r.Tx.Nested(ctx, func(tx *db.Tx) (err error) {
				role, err = store.New(tx).CreateRole(ctx, store.CreateRoleParams{
					Name: in.Body.Name, Description: in.Body.Description, Permissions: permissions,
				})
				return err
			})
			if db.IsUniqueViolation(err) {
				return nil, apierr.Conflict("role_exists", "role '%s' exists", in.Body.Name)
			}
			if err != nil {
				return nil, err
			}
			err = u.d.Audit.Record(ctx, r.Tx, r.Actor, "role.create", role.Name, audit.Detail{"permissions": permissions})
			return api.Reply(roleOut(role, 0)), err
		})

	api.Register(a, op(http.MethodPatch, "/v1/roles/{role}", "update_role"), api.Require(RoleWrite),
		func(ctx context.Context, r *api.Request, in *struct {
			RolePath
			Body RoleUpdate
		},
		) (*api.Body[RoleOut], error) {
			role, err := customRole(ctx, r.Tx, r.Actor, in.Role)
			if err != nil {
				return nil, err
			}
			if in.Body.Description != nil {
				role.Description = *in.Body.Description
			}
			if in.Body.Permissions != nil {
				if role.Permissions, err = grantable(r.Actor, in.Body.Permissions); err != nil {
					return nil, err
				}
			}
			role, err = store.New(r.Tx).UpdateRole(ctx, store.UpdateRoleParams{
				Name: role.Name, Description: role.Description, Permissions: role.Permissions,
			})
			if err != nil {
				return nil, err
			}
			u.notifyAuthzAll(r.Tx)
			err = u.d.Audit.Record(ctx, r.Tx, r.Actor, "role.update", role.Name, audit.Detail{"permissions": role.Permissions})
			return api.Reply(roleOut(role, 0)), err
		})

	api.Register(a, op(http.MethodDelete, "/v1/roles/{role}", "delete_role"), api.Require(RoleWrite),
		func(ctx context.Context, r *api.Request, in *RolePath) (*struct{}, error) {
			role, err := customRole(ctx, r.Tx, r.Actor, in.Role)
			if err != nil {
				return nil, err
			}
			if err := store.New(r.Tx).DeleteRole(ctx, role.Name); err != nil {
				return nil, err
			}
			u.notifyAuthzAll(r.Tx)
			return nil, u.d.Audit.Record(ctx, r.Tx, r.Actor, "role.delete", role.Name, nil)
		})
}
