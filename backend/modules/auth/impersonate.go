package auth

import (
	"context"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/audit"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/security"
	"github.com/idekube-project/idekube-platform/backend/modules/user"
	"github.com/idekube-project/idekube-platform/backend/modules/user/store"
)

// An impersonation is a session of the account, made for someone else, that
// ends after impersonationFor whatever happens to it. They act with the
// account's permissions alone, which must be among theirs, never do what
// only its person may (api.Personal), and every audit record of theirs
// names them.
const impersonationFor = time.Hour

// mayImpersonate checks that someone may still act as an account: active,
// bound to a live parent session at their current credentials_version, within
// Until, and still holding user:impersonate plus every permission of target.
func (a *Auth) mayImpersonate(ctx context.Context, tx *db.Tx, by *security.Actor, target uuid.UUID) error {
	targetPrincipal, err := user.PrincipalOf(ctx, tx, target)
	if err != nil {
		return err
	}
	_, err = user.VerifyImpersonator(ctx, tx, nil, a.users.Sessions(), by, targetPrincipal, true)
	return err
}

func mayActAs(ctx context.Context, tx *db.Tx, actor *authz.Principal, target uuid.UUID) (store.User, error) {
	if !actor.Can(user.Impersonate) {
		return store.User{}, apierr.Forbidden("forbidden", "missing permission '%s'", user.Impersonate)
	}
	if target == actor.ID {
		return store.User{}, apierr.Invalid("one does not act as oneself")
	}
	u, err := user.Get(ctx, tx, target, false)
	if err != nil {
		return u, err
	}
	if u.Status != "active" {
		return u, apierr.Conflict("account_inactive", "only an active account can be acted as")
	}
	as, err := user.PrincipalOf(ctx, tx, target)
	if err != nil {
		return u, err
	}
	if !actor.Covers(as.Permissions()) {
		return u, apierr.Forbidden("impersonation_beyond", "%s holds permissions you do not", u.Username)
	}
	return u, nil
}

func (a *Auth) impersonateRoutes(r *api.API) {
	impersonate := api.Operation(http.MethodPost, "/v1/users/{user_id}/impersonate", "impersonate_user", "auth")
	impersonate.Description = "Sign in as an account, for an hour, after confirming who you are. " +
		"What is done in the session is recorded as done by the account and by you."
	api.Register(r, impersonate, api.Require(user.Impersonate),
		func(ctx context.Context, req *api.Request, in *struct {
			UserID uuid.UUID `path:"user_id"`
		},
		) (*api.Body[Tokens], error) {
			if req.Actor.Impersonator != nil {
				return nil, apierr.Forbidden("impersonating", "stop acting as %s first", req.Actor.Username)
			}
			if err := a.users.Confirmed(ctx, req.Actor); err != nil {
				return nil, err
			}
			impersonator, impVersion, err := user.PrincipalWithVersion(ctx, req.Tx, req.Actor.ID)
			if err != nil {
				return nil, err
			}
			u, err := mayActAs(ctx, req.Tx, impersonator, in.UserID)
			if err != nil {
				return nil, err
			}
			ver := impVersion
			by := security.Actor{
				Subject:            req.Actor.ID.String(),
				Username:           req.Actor.Username,
				Until:              time.Now().Add(impersonationFor).Unix(),
				Session:            req.Actor.Session,
				CredentialsVersion: &ver,
			}
			refresh, session, err := a.users.Sessions().Impersonate(ctx, u.ID, u.CredentialsVersion, by)
			if err != nil {
				return nil, err
			}
			if err := a.d.Audit.Record(ctx, req.Tx, req.Actor, "auth.impersonate", u.ID.String(),
				audit.Detail{"username": u.Username, "until": time.Unix(by.Until, 0).UTC()}); err != nil {
				return nil, err
			}
			return api.Reply(a.tokens(u, session, refresh, &by)), nil
		})
}
