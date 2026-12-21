package auth

import (
	"cmp"
	"context"
	"net/http"
	"slices"
	"time"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/audit"
	"github.com/idekube-project/idekube-platform/backend/modules/user"
	"github.com/idekube-project/idekube-platform/backend/modules/user/store"
)

type Identity struct {
	Provider    string    `json:"provider"`
	DisplayName string    `json:"display_name"`
	Subject     string    `json:"subject"`
	LinkedAt    time.Time `json:"linked_at"`
}

type ProviderPath struct {
	Provider string `path:"provider"`
}

type LinkStart struct {
	URL string `json:"url" doc:"Navigate the browser here to link the identity."`
}

func (a *Auth) identityRoutes(r *api.API) {
	op := func(method, path, id string) api.Op { return api.Operation(method, path, id, "account") }

	api.Register(r, op(http.MethodGet, "/v1/users/me/identities", "list_my_identities"), api.Authenticated,
		func(ctx context.Context, req *api.Request, _ *struct{}) (*api.Body[[]Identity], error) {
			rows, err := store.New(req.Tx).ListIdentities(ctx, req.Actor.ID)
			names := map[string]string{}
			for _, p := range Section.Of(a.d.Settings).Providers {
				names[p.Name] = cmp.Or(p.DisplayName, p.Name)
			}
			out := make([]Identity, len(rows))
			for i, row := range rows {
				out[i] = Identity{
					Provider: row.Provider, DisplayName: cmp.Or(names[row.Provider], row.Provider),
					Subject: row.Subject, LinkedAt: row.LinkedAt,
				}
			}
			return api.Reply(out), err
		})

	link := op(http.MethodPost, "/v1/users/me/identities/{provider}", "link_my_identity")
	link.Description = "Start linking an identity of a provider to the caller; the provider sends the browser back to the profile."
	api.Register(r, link, api.Personal,
		func(ctx context.Context, req *api.Request, in *ProviderPath) (*linking, error) {
			if err := a.users.Confirmed(ctx, req.Actor); err != nil {
				return nil, err
			}
			p, err := a.provider(in.Provider)
			if err != nil {
				return nil, err
			}
			location, cookie, err := a.authorizationURL(ctx, p, pending{
				Kind: FlowLink, Next: "/profile", Link: req.Actor.ID.String(),
				LinkSession: req.Actor.Session, LinkVersion: req.Actor.CredentialsVersion,
			})
			return &linking{SetCookie: cookie, Body: LinkStart{URL: location}}, err
		})

	unlink := op(http.MethodDelete, "/v1/users/me/identities/{provider}", "unlink_my_identity")
	unlink.Description = "Unlink an identity, unless it is the only way left to sign in."
	api.Register(r, unlink, api.Personal,
		func(ctx context.Context, req *api.Request, in *ProviderPath) (*struct{}, error) {
			if err := a.users.Confirmed(ctx, req.Actor); err != nil {
				return nil, err
			}
			u, err := user.Get(ctx, req.Tx, req.Actor.ID, true)
			if err != nil {
				return nil, err
			}
			q := store.New(req.Tx)
			linked, err := q.ListIdentities(ctx, u.ID)
			if err != nil {
				return nil, err
			}
			if u.PasswordHash == nil && !slices.ContainsFunc(linked, func(identity store.UserIdentity) bool {
				return identity.Provider != in.Provider
			}) {
				return nil, apierr.Conflict("last_sign_in", "set a password or link another provider first")
			}
			n, err := q.DeleteIdentity(ctx, store.DeleteIdentityParams{UserID: u.ID, Provider: in.Provider})
			if err == nil && n == 0 {
				err = apierr.NotFound("not_found", "no identity of this provider is linked")
			}
			if err != nil {
				return nil, err
			}
			return nil, a.d.Audit.Record(ctx, req.Tx, req.Actor, "user.identity_unlink", u.ID.String(),
				audit.Detail{"provider": in.Provider})
		})
}

type linking struct {
	SetCookie http.Cookie `header:"Set-Cookie"`
	Body      LinkStart
}
