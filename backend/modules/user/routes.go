package user

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/security"
	"github.com/idekube-project/idekube-platform/backend/modules/audit"
	"github.com/idekube-project/idekube-platform/backend/modules/user/store"
)

type UserOut struct {
	ID          uuid.UUID           `json:"id"`
	Username    string              `json:"username"`
	Email       *string             `json:"email"`
	DisplayName string              `json:"display_name"`
	Role        string              `json:"role"`
	Status      string              `json:"status"`
	Quota       api.Nullable[Quota] `json:"quota"`
	CreatedAt   time.Time           `json:"created_at"`
	LastLoginAt *time.Time          `json:"last_login_at"`
}

type Me struct {
	UserOut
	Permissions []string `json:"permissions"`
	HasPassword bool     `json:"has_password"`
}

type Usage struct {
	Quota Quota `json:"quota"`
	Used  Quota `json:"used"`
}

type UserCreate struct {
	Username    string               `json:"username" pattern:"^[A-Za-z0-9][A-Za-z0-9._@-]{0,63}$"`
	Password    api.Nullable[string] `json:"password,omitzero" minLength:"8" maxLength:"256"`
	Email       api.Nullable[string] `json:"email,omitzero" format:"email"`
	DisplayName string               `json:"display_name" required:"false" maxLength:"128"`
	Role        string               `json:"role" required:"false" default:"user"`
	Quota       api.Nullable[Quota]  `json:"quota,omitzero"`
}

type UserUpdate struct {
	Password    *string              `json:"password,omitempty" nullable:"true" minLength:"8" maxLength:"256"`
	Email       api.Nullable[string] `json:"email,omitzero" format:"email"`
	DisplayName *string              `json:"display_name,omitempty" nullable:"true" maxLength:"128"`
	Role        *string              `json:"role,omitempty" nullable:"true"`
	Status      *string              `json:"status,omitempty" nullable:"true" enum:"active,disabled"`
	Quota       api.Nullable[Quota]  `json:"quota,omitzero"`
}

// fields lists what the update sets, for the audit record.
func (in UserUpdate) fields() []string {
	set := map[string]bool{
		"password": in.Password != nil, "email": in.Email.Set, "display_name": in.DisplayName != nil,
		"role": in.Role != nil, "status": in.Status != nil, "quota": in.Quota.Set,
	}
	var fields []string
	for name, ok := range set {
		if ok {
			fields = append(fields, name)
		}
	}
	slices.Sort(fields)
	return fields
}

type MeUpdate struct {
	Email           api.Nullable[string] `json:"email,omitzero" format:"email"`
	DisplayName     api.Nullable[string] `json:"display_name,omitzero" maxLength:"128"`
	CurrentPassword *string              `json:"current_password,omitempty" nullable:"true"`
	NewPassword     *string              `json:"new_password,omitempty" nullable:"true" minLength:"8" maxLength:"256"`
}

type UserBatch struct {
	IDs    []uuid.UUID `json:"ids" minItems:"1" maxItems:"500"`
	Action string      `json:"action" enum:"enable,disable,delete"`
}

type BatchResult struct {
	Succeeded []string          `json:"succeeded"`
	Failed    map[string]string `json:"failed"`
}

// Batch applies action to each id in its own savepoint; an expected failure
// is reported per id, anything else fails the whole request.
func Batch[ID comparable](ctx context.Context, tx *db.Tx, ids []ID, key func(ID) string,
	action func(tx *db.Tx, id ID) error,
) (BatchResult, error) {
	result := BatchResult{Succeeded: []string{}, Failed: map[string]string{}}
	seen := map[ID]bool{}
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		err := tx.Nested(ctx, func(tx *db.Tx) error { return action(tx, id) })
		if apiErr, ok := errors.AsType[*apierr.Error](err); ok {
			result.Failed[key(id)] = apiErr.Message
			continue
		}
		if err != nil {
			return result, err
		}
		result.Succeeded = append(result.Succeeded, key(id))
	}
	return result, nil
}

func out(u store.User) (UserOut, error) {
	o := UserOut{
		ID: u.ID, Username: u.Username, Email: u.Email, DisplayName: u.DisplayName, Role: u.Role,
		Status: u.Status, CreatedAt: u.CreatedAt, LastLoginAt: u.LastLoginAt,
	}
	if len(u.Quota) > 0 && string(u.Quota) != "null" {
		quota := DefaultQuota()
		if err := json.Unmarshal(u.Quota, &quota); err != nil {
			return o, err
		}
		o.Quota = api.Some(quota)
	}
	return o, nil
}

func me(u store.User) (Me, error) {
	o, err := out(u)
	return Me{UserOut: o, Permissions: authz.PermissionsOf(u.Role), HasPassword: u.PasswordHash != nil}, err
}

type UserPath struct {
	UserID uuid.UUID `path:"user_id"`
}

type listInput struct {
	api.Paging
	Q      string `query:"q"`
	Role   string `query:"role"`
	Status string `query:"status"`
}

func (u *Users) routes(a *api.API) {
	a.Authenticate(u.Authenticate)
	op := func(method, path, id string) api.Op { return api.Operation(method, path, id, "users") }

	api.Register(a, op(http.MethodGet, "/v1/users/me", "get_me"), api.Authenticated,
		func(ctx context.Context, r *api.Request, _ *struct{}) (*api.Body[Me], error) {
			user, err := store.New(r.Tx).GetUser(ctx, r.Actor.ID)
			if err != nil {
				return nil, err
			}
			m, err := me(user)
			return api.Reply(m), err
		})

	api.Register(a, op(http.MethodPatch, "/v1/users/me", "update_me"), api.Authenticated,
		func(ctx context.Context, r *api.Request, in *struct{ Body MeUpdate }) (*api.Body[Me], error) {
			user, err := store.New(r.Tx).GetUser(ctx, r.Actor.ID)
			if err != nil {
				return nil, err
			}
			row := store.UpdateUserParams{
				ID: user.ID, Email: user.Email, DisplayName: user.DisplayName, PasswordHash: user.PasswordHash,
				Role: user.Role, Status: user.Status, Quota: user.Quota,
			}
			if data := in.Body; data.NewPassword != nil && *data.NewPassword != "" {
				current := ""
				if data.CurrentPassword != nil {
					current = *data.CurrentPassword
				}
				if user.PasswordHash != nil && !security.VerifyPassword(current, *user.PasswordHash) {
					return nil, apierr.Forbidden("wrong_password", "current password is wrong")
				}
				hash := security.HashPassword(*data.NewPassword)
				row.PasswordHash = &hash
				if err := audit.Record(ctx, r.Tx, r.Actor, "user.password_change", user.ID.String(), nil); err != nil {
					return nil, err
				}
			}
			if in.Body.Email.Set {
				row.Email = in.Body.Email.Ptr()
			}
			if in.Body.DisplayName.Valid {
				row.DisplayName = in.Body.DisplayName.Value
			}
			updated, err := store.New(r.Tx).UpdateUser(ctx, row)
			if err != nil {
				return nil, err
			}
			m, err := me(updated)
			return api.Reply(m), err
		})

	api.Register(a, op(http.MethodGet, "/v1/users/me/usage", "get_my_usage"), api.Authenticated,
		func(ctx context.Context, r *api.Request, _ *struct{}) (*api.Body[Usage], error) {
			user, err := store.New(r.Tx).GetUser(ctx, r.Actor.ID)
			if err != nil {
				return nil, err
			}
			usage, err := u.usage(ctx, r.Tx, user)
			return api.Reply(usage), err
		})

	api.Register(a, op(http.MethodGet, "/v1/users", "list_users"), api.Require("user:read"),
		func(ctx context.Context, r *api.Request, in *listInput) (*api.Body[api.Page[UserOut]], error) {
			q := store.New(r.Tx)
			rows, err := q.ListUsers(ctx, store.ListUsersParams{
				Q: in.Q, Role: in.Role, Status: in.Status, Lim: in.Limit, Off: in.Offset,
			})
			if err != nil {
				return nil, err
			}
			total, err := q.CountUsers(ctx, store.CountUsersParams{Q: in.Q, Role: in.Role, Status: in.Status})
			if err != nil {
				return nil, err
			}
			page := api.Page[UserOut]{Items: make([]UserOut, len(rows)), Total: total}
			for i, row := range rows {
				if page.Items[i], err = out(row); err != nil {
					return nil, err
				}
			}
			return api.Reply(page), nil
		})

	api.Register(a, api.Created(op(http.MethodPost, "/v1/users", "create_user")), api.Require("user:write"),
		func(ctx context.Context, r *api.Request, in *struct{ Body UserCreate }) (*api.Body[UserOut], error) {
			user, err := u.Create(ctx, r.Tx, r.Actor, in.Body)
			if err != nil {
				return nil, err
			}
			o, err := out(user)
			return api.Reply(o), err
		})

	api.Register(a, op(http.MethodPost, "/v1/users/batch", "batch_users"), api.Require("user:write"),
		func(ctx context.Context, r *api.Request, in *struct{ Body UserBatch }) (*api.Body[BatchResult], error) {
			result, err := Batch(ctx, r.Tx, in.Body.IDs, uuid.UUID.String, func(tx *db.Tx, id uuid.UUID) error {
				user, err := Get(ctx, tx, id, true)
				if err != nil {
					return err
				}
				if in.Body.Action == "delete" {
					return u.Delete(ctx, tx, r.Actor, user)
				}
				status := map[string]string{"enable": "active", "disable": "disabled"}[in.Body.Action]
				_, err = u.Update(ctx, tx, r.Actor, user, UserUpdate{Status: &status})
				return err
			})
			return api.Reply(result), err
		})

	api.Register(a, op(http.MethodGet, "/v1/users/{user_id}", "get_user"), api.Require("user:read"),
		func(ctx context.Context, r *api.Request, in *UserPath) (*api.Body[UserOut], error) {
			user, err := Get(ctx, r.Tx, in.UserID, false)
			if err != nil {
				return nil, err
			}
			o, err := out(user)
			return api.Reply(o), err
		})

	api.Register(a, op(http.MethodGet, "/v1/users/{user_id}/usage", "get_user_usage"), api.Require("user:read"),
		func(ctx context.Context, r *api.Request, in *UserPath) (*api.Body[Usage], error) {
			user, err := Get(ctx, r.Tx, in.UserID, false)
			if err != nil {
				return nil, err
			}
			usage, err := u.usage(ctx, r.Tx, user)
			return api.Reply(usage), err
		})

	api.Register(a, op(http.MethodPatch, "/v1/users/{user_id}", "update_user"), api.Require("user:write"),
		func(ctx context.Context, r *api.Request, in *struct {
			UserPath
			Body UserUpdate
		},
		) (*api.Body[UserOut], error) {
			user, err := Get(ctx, r.Tx, in.UserID, true)
			if err != nil {
				return nil, err
			}
			if user, err = u.Update(ctx, r.Tx, r.Actor, user, in.Body); err != nil {
				return nil, err
			}
			o, err := out(user)
			return api.Reply(o), err
		})

	api.Register(a, op(http.MethodDelete, "/v1/users/{user_id}", "delete_user"), api.Require("user:write"),
		func(ctx context.Context, r *api.Request, in *UserPath) (*struct{}, error) {
			user, err := Get(ctx, r.Tx, in.UserID, true)
			if err != nil {
				return nil, err
			}
			return nil, u.Delete(ctx, r.Tx, r.Actor, user)
		})
}
