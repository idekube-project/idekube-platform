package user

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/audit"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/modules/user/store"
)

type UserOut struct {
	ID             uuid.UUID  `json:"id"`
	Username       string     `json:"username"`
	Email          *string    `json:"email"`
	DisplayName    string     `json:"display_name"`
	Roles          []string   `json:"roles"`
	Status         string     `json:"status"`
	Source         string     `json:"source" doc:"local, signing in with a password, or oidc:<provider> for an account its provider made on a first sign-in."`
	CreatedAt      time.Time  `json:"created_at"`
	LastLoginAt    *time.Time `json:"last_login_at"`
	AvatarURL      *string    `json:"avatar_url"`
	PersonalTeamID *uuid.UUID `json:"personal_team_id" doc:"Null while the account is being deleted."`
	// Seen only by those who manage accounts.
	Tags []string `json:"tags,omitempty" required:"false" doc:"Seen only by those who manage accounts."`
	Note *string  `json:"note,omitempty" required:"false" doc:"Seen only by those who manage accounts."`
}

// Tag is a tag of accounts, with how many have it.
type Tag struct {
	Tag      string `json:"tag"`
	Accounts int64  `json:"accounts"`
}

type Me struct {
	UserOut
	Permissions []string `json:"permissions"`
	TokenScopes []string `json:"token_scopes" doc:"Scopes of the API token used for this request; empty for a session or an unrestricted token."`
	HasPassword bool     `json:"has_password"`
	MFA         MFA      `json:"mfa"`
	Locale      string   `json:"locale" doc:"The language the account reads the platform in; empty until its browser tells."`
	// Who acts as the account, when someone does.
	Impersonator *ImpersonatorOut `json:"impersonator" doc:"Who acts as the account in this session; null when its own person does."`
}

type ImpersonatorOut struct {
	ID       uuid.UUID `json:"id"`
	Username string    `json:"username"`
	Until    time.Time `json:"until" doc:"When the session ends."`
}

// MFA is which second factors an account has.
type MFA struct {
	TOTP          bool  `json:"totp"`
	WebAuthn      int   `json:"webauthn" doc:"Number of passkeys and security keys."`
	RecoveryCodes int64 `json:"recovery_codes" doc:"Unused recovery codes."`
}

// MFAOf tells which second factors an account has; any of them makes a
// password sign-in ask for one.
func MFAOf(ctx context.Context, tx db.DBTX, u store.User) (MFA, error) {
	q := store.New(tx)
	keys, err := q.ListWebAuthn(ctx, u.ID)
	if err != nil {
		return MFA{}, err
	}
	codes, err := q.CountRecoveryCodes(ctx, u.ID)
	return MFA{TOTP: u.TotpSecret != nil, WebAuthn: len(keys), RecoveryCodes: codes}, err
}

func (m MFA) Enabled() bool { return m.TOTP || m.WebAuthn > 0 }

type UserCreate struct {
	Username    string               `json:"username" pattern:"^[A-Za-z0-9][A-Za-z0-9._@-]{0,63}$" patternDescription:"at most 64 letters, digits and . _ @ -, starting with a letter or digit"`
	Password    api.Nullable[string] `json:"password,omitzero" minLength:"8" maxLength:"256"`
	Email       api.Nullable[string] `json:"email,omitzero" format:"email"`
	DisplayName string               `json:"display_name" required:"false" maxLength:"128"`
	Roles       []string             `json:"roles,omitempty" required:"false" doc:"Defaults to [\"user\"]."`
	// Where it signs in; accounts made through the API are local.
	Source string `json:"-"`
}

type UserUpdate struct {
	Password    *string              `json:"password,omitempty" nullable:"true" minLength:"8" maxLength:"256"`
	Email       api.Nullable[string] `json:"email,omitzero" format:"email"`
	DisplayName *string              `json:"display_name,omitempty" nullable:"true" maxLength:"128"`
	Roles       []string             `json:"roles,omitempty" required:"false" nullable:"true"`
	Status      *string              `json:"status,omitempty" nullable:"true" enum:"active,disabled"`
	Tags        *[]string            `json:"tags,omitempty" nullable:"true" maxItems:"32" doc:"Replaces the account's tags."`
	Note        *string              `json:"note,omitempty" nullable:"true" maxLength:"4096"`
}

// fields lists what the update sets, for the audit record.
func (in UserUpdate) fields() []string {
	set := map[string]bool{
		"password": in.Password != nil, "email": in.Email.Set, "display_name": in.DisplayName != nil,
		"roles": in.Roles != nil, "status": in.Status != nil, "tags": in.Tags != nil, "note": in.Note != nil,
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
	Locale          *string              `json:"locale,omitempty" nullable:"true" enum:"en,zh,fr" doc:"What reaches the account outside of the platform, e.g. an email, is written in it."`
}

type UserBatch struct {
	IDs    []uuid.UUID `json:"ids" minItems:"1" maxItems:"500"`
	Action string      `json:"action" enum:"enable,disable,delete,tag,untag"`
	Tag    string      `json:"tag,omitempty" required:"false" maxLength:"32" doc:"What tag and untag add or remove."`
}

// outs describes accounts with their roles and personal teams.
func (u *Users) outs(ctx context.Context, tx *db.Tx, actor *authz.Principal, users ...store.User) ([]UserOut, error) {
	ids := make([]uuid.UUID, len(users))
	for i, user := range users {
		ids[i] = user.ID
	}
	q := store.New(tx)
	held, err := q.RolesOfUsers(ctx, ids)
	if err != nil {
		return nil, err
	}
	teams, err := q.PersonalTeamsOf(ctx, ids)
	if err != nil {
		return nil, err
	}
	roles := map[uuid.UUID][]string{}
	for _, row := range held {
		roles[row.UserID] = append(roles[row.UserID], row.Role)
	}
	personal := map[uuid.UUID]*uuid.UUID{}
	for _, row := range teams {
		personal[row.UserID] = &row.ID
	}
	out := make([]UserOut, len(users))
	for i, user := range users {
		out[i] = UserOut{
			ID: user.ID, Username: user.Username, Email: user.Email, DisplayName: user.DisplayName,
			Roles: append([]string{}, roles[user.ID]...), Status: user.Status, Source: user.Source, CreatedAt: user.CreatedAt,
			LastLoginAt: user.LastLoginAt, PersonalTeamID: personal[user.ID], AvatarURL: AvatarURL(u.d.Settings, user),
		}
		if actor.Can(Write) {
			out[i].Tags, out[i].Note = append([]string{}, user.Tags...), &user.Note
		}
	}
	return out, nil
}

func (u *Users) one(ctx context.Context, tx *db.Tx, actor *authz.Principal, user store.User) (*api.Body[UserOut], error) {
	o, err := u.outs(ctx, tx, actor, user)
	if err != nil {
		return nil, err
	}
	return api.Reply(o[0]), nil
}

func (u *Users) me(ctx context.Context, tx *db.Tx, actor *authz.Principal, user store.User) (*api.Body[Me], error) {
	o, err := u.outs(ctx, tx, &authz.Principal{}, user)
	if err != nil {
		return nil, err
	}
	principal, err := Principal(ctx, tx, user)
	if err != nil {
		return nil, err
	}
	effective := principal
	if actor != nil && len(actor.TokenScopes()) > 0 {
		effective = principal.WithToken(actor.TokenPrefix, actor.TokenScopes())
	}
	mfa, err := MFAOf(ctx, tx, user)
	if err != nil {
		return nil, err
	}
	me := Me{
		UserOut: o[0], Permissions: effective.Permissions(), TokenScopes: effective.TokenScopes(),
		HasPassword: user.PasswordHash != nil, MFA: mfa, Locale: user.Locale,
	}
	if by := actor.Impersonator; by != nil {
		me.Impersonator = &ImpersonatorOut{ID: by.ID, Username: by.Username, Until: by.Until}
	}
	return api.Reply(me), nil
}

// SignIn is how an account fares at signing in.
type SignIn struct {
	Blocked bool `json:"blocked" doc:"Failed often enough to wait, or to solve a challenge, before trying again."`
}

type UserPath struct {
	UserID uuid.UUID `path:"user_id"`
}

type listInput struct {
	api.Paging
	Q      string   `query:"q"`
	Role   string   `query:"role"`
	Status string   `query:"status"`
	Tags   []string `query:"tag,explode" doc:"Accounts with every tag given; needs user:write."`
}

func (u *Users) routes(a *api.API) {
	a.Authenticate(u.Authenticate)
	if u.d != nil && u.d.Guard != nil {
		u.d.Guard.SetDelegatedCheck(u.IsDelegatedTokenCached)
	}
	op := func(method, path, id string) api.Op { return api.Operation(method, path, id, "users") }

	api.Register(a, op(http.MethodGet, "/v1/users/me", "get_me"), api.Authenticated,
		func(ctx context.Context, r *api.Request, _ *struct{}) (*api.Body[Me], error) {
			user, err := store.New(r.Tx).GetUser(ctx, r.Actor.ID)
			if err != nil {
				return nil, err
			}
			return u.me(ctx, r.Tx, r.Actor, user)
		})

	api.Register(a, op(http.MethodPatch, "/v1/users/me", "update_me"), api.Personal,
		func(ctx context.Context, r *api.Request, in *struct{ Body MeUpdate }) (*api.Body[Me], error) {
			// Locked, as an administrator's changes are: what is saved is
			// the row as it is, not as it was before one of theirs.
			user, err := Get(ctx, r.Tx, r.Actor.ID, true)
			if err != nil {
				return nil, err
			}
			if data := in.Body; data.NewPassword != nil && *data.NewPassword != "" {
				if r.Actor.Session == "" {
					return nil, apierr.Forbidden("reauth_required", "sign in to change your password; an API token cannot")
				}
				if user.Source != Local {
					return nil, external()
				}
				current := ""
				if data.CurrentPassword != nil {
					current = *data.CurrentPassword
				}
				if user.PasswordHash != nil {
					right, err := u.d.Guard.Guess(ctx, user.Username, api.ClientIP(ctx), func() (bool, error) {
						return u.d.Passwords.Verify(ctx, current, *user.PasswordHash)
					})
					if err != nil {
						return nil, err
					}
					if !right {
						return nil, apierr.Forbidden("wrong_password", "current password is wrong")
					}
				} else if err := u.Confirmed(ctx, r.Actor); err != nil {
					return nil, err
				}
				hash, err := u.d.Passwords.Hash(ctx, *data.NewPassword)
				if err != nil {
					return nil, err
				}
				user.PasswordHash = &hash
				if err := u.d.Audit.Record(ctx, r.Tx, r.Actor, "user.password_change", user.ID.String(), nil); err != nil {
					return nil, err
				}
				// Whoever may have learnt the old password is signed out; this
				// session goes on, or, should moving it fail, signs in again.
				version, err := store.New(r.Tx).SignOut(ctx, user.ID)
				if err != nil {
					return nil, err
				}
				user.CredentialsVersion = version
				u.notifyAuthz(r.Tx, user.ID)
				r.Tx.OnCommit(func(ctx context.Context) {
					sessions := u.Sessions()
					err := sessions.Keep(ctx, user.ID, r.Actor.Session, version)
					if err == nil {
						err = sessions.RevokeAll(ctx, user.ID, r.Actor.Session)
					}
					if err != nil {
						slog.ErrorContext(ctx, "signing out other sessions failed", "logger", "user", "error", err)
					}
				})
			}
			if in.Body.Email.Set {
				nextEmail := in.Body.Email.Ptr()
				if (nextEmail == nil) != (user.Email == nil) || (nextEmail != nil && *nextEmail != *user.Email) {
					if err := u.Confirmed(ctx, r.Actor); err != nil {
						return nil, err
					}
				}
				user.Email = nextEmail
			}
			if in.Body.DisplayName.Valid {
				user.DisplayName = in.Body.DisplayName.Value
			}
			if in.Body.Locale != nil {
				user.Locale = *in.Body.Locale
			}
			updated, err := save(ctx, r.Tx, user)
			if err != nil {
				return nil, err
			}
			return u.me(ctx, r.Tx, r.Actor, updated)
		})

	api.Register(a, op(http.MethodGet, "/v1/users", "list_users"), api.Require(Read),
		func(ctx context.Context, r *api.Request, in *listInput) (*api.Body[api.Page[UserOut]], error) {
			if len(in.Tags) > 0 && !r.Actor.Can(Write) {
				return nil, apierr.Forbidden("forbidden", "only those who manage accounts see their tags")
			}
			tags := append([]string{}, in.Tags...)
			q := store.New(r.Tx)
			rows, err := q.ListUsers(ctx, store.ListUsersParams{
				Q: in.Q, Role: in.Role, Status: in.Status, Tags: tags, Lim: in.Limit, Off: in.Offset,
			})
			if err != nil {
				return nil, err
			}
			total, err := q.CountUsers(ctx, store.CountUsersParams{Q: in.Q, Role: in.Role, Status: in.Status, Tags: tags})
			if err != nil {
				return nil, err
			}
			items, err := u.outs(ctx, r.Tx, r.Actor, rows...)
			return api.Reply(api.Page[UserOut]{Items: items, Total: total}), err
		})

	api.Register(a, api.Created(op(http.MethodPost, "/v1/users", "create_user")), api.Require(Write),
		func(ctx context.Context, r *api.Request, in *struct{ Body UserCreate }) (*api.Body[UserOut], error) {
			user, err := u.Create(ctx, r.Tx, r.Actor, in.Body)
			if err != nil {
				return nil, err
			}
			return u.one(ctx, r.Tx, r.Actor, user)
		})

	api.Register(a, op(http.MethodPost, "/v1/users/batch", "batch_users"), api.Require(Write),
		func(ctx context.Context, r *api.Request, in *struct{ Body UserBatch }) (*api.Body[api.BatchResult], error) {
			// Locked in one order, so that two batches never wait on each other in a cycle.
			ids := slices.SortedFunc(slices.Values(in.Body.IDs), func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
			result, err := api.Batch(ctx, r.Tx, ids, uuid.UUID.String, func(tx *db.Tx, id uuid.UUID) error {
				user, err := Get(ctx, tx, id, true)
				if err != nil {
					return err
				}
				switch in.Body.Action {
				case "delete":
					return u.Delete(ctx, tx, r.Actor, user)
				case "tag", "untag":
					tags := slices.DeleteFunc(slices.Clone(user.Tags), func(t string) bool { return t == in.Body.Tag })
					if in.Body.Action == "tag" {
						tags = append(tags, in.Body.Tag)
					}
					_, err = u.Update(ctx, tx, r.Actor, user, UserUpdate{Tags: &tags})
					return err
				}
				status := map[string]string{"enable": "active", "disable": "disabled"}[in.Body.Action]
				_, err = u.Update(ctx, tx, r.Actor, user, UserUpdate{Status: &status})
				return err
			})
			return api.Reply(result), err
		})

	api.Register(a, op(http.MethodGet, "/v1/users/tags", "list_user_tags"), api.Require(Write),
		func(ctx context.Context, r *api.Request, _ *struct{}) (*api.Body[[]Tag], error) {
			rows, err := store.New(r.Tx).Tags(ctx)
			tags := make([]Tag, len(rows))
			for i, row := range rows {
				tags[i] = Tag{Tag: row.Tag, Accounts: row.Accounts}
			}
			return api.Reply(tags), err
		})

	api.Register(a, op(http.MethodGet, "/v1/users/{user_id}", "get_user"), api.Require(Read),
		func(ctx context.Context, r *api.Request, in *UserPath) (*api.Body[UserOut], error) {
			user, err := Get(ctx, r.Tx, in.UserID, false)
			if err != nil {
				return nil, err
			}
			return u.one(ctx, r.Tx, r.Actor, user)
		})

	api.Register(a, op(http.MethodPatch, "/v1/users/{user_id}", "update_user"), api.Require(Write),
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
			return u.one(ctx, r.Tx, r.Actor, user)
		})

	api.Register(a, op(http.MethodGet, "/v1/users/{user_id}/sign-in", "get_user_sign_in"), api.Require(Read),
		func(ctx context.Context, r *api.Request, in *UserPath) (*api.Body[SignIn], error) {
			user, err := Get(ctx, r.Tx, in.UserID, false)
			if err != nil {
				return nil, err
			}
			blocked, err := u.d.Guard.Busy(ctx, user.Username)
			return api.Reply(SignIn{Blocked: blocked}), err
		})

	unblock := op(http.MethodDelete, "/v1/users/{user_id}/sign-in/failures", "forgive_user_sign_in")
	unblock.Description = "Forget the account's failed passwords and codes, so that it may sign in again without waiting."
	api.Register(a, unblock, api.Require(Write),
		func(ctx context.Context, r *api.Request, in *UserPath) (*struct{}, error) {
			user, err := Get(ctx, r.Tx, in.UserID, true)
			if err != nil {
				return nil, err
			}
			if err := MustManage(ctx, r.Tx, r.Actor, user); err != nil {
				return nil, err
			}
			if err := u.d.Guard.Forgive(ctx, user.Username); err != nil {
				return nil, err
			}
			return nil, u.d.Audit.Record(ctx, r.Tx, r.Actor, "user.unblock", user.ID.String(), audit.Detail{"username": user.Username})
		})

	api.Register(a, op(http.MethodDelete, "/v1/users/{user_id}", "delete_user"), api.Require(Write),
		func(ctx context.Context, r *api.Request, in *UserPath) (*struct{}, error) {
			user, err := Get(ctx, r.Tx, in.UserID, true)
			if err != nil {
				return nil, err
			}
			return nil, u.Delete(ctx, r.Tx, r.Actor, user)
		})

	u.roleRoutes(a)
	u.accountRoutes(a)
}
