// Package auth signs people in: with a password, or through external identity
// providers, and keeps them signed in with rotating refresh tokens.
package auth

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/valkey-io/valkey-go"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/bus"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/security"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
	"github.com/idekube-project/idekube-platform/backend/modules/audit"
	"github.com/idekube-project/idekube-platform/backend/modules/user"
	"github.com/idekube-project/idekube-platform/backend/modules/user/store"
)

// Provider is an OpenID Connect or plain OAuth 2.0 identity provider.
type Provider struct {
	Name             string          `json:"name" required:"true" pattern:"^[a-z0-9][a-z0-9-]{0,31}$"`
	DisplayName      string          `json:"display_name"`
	ClientID         string          `json:"client_id" required:"true"`
	ClientSecret     settings.Secret `json:"client_secret" required:"true"`
	Issuer           string          `json:"issuer" doc:"OIDC issuer; its discovery document supplies any endpoint left empty below."`
	AuthorizationURL string          `json:"authorization_url"`
	TokenURL         string          `json:"token_url"`
	UserinfoURL      string          `json:"userinfo_url"`
	Scopes           []string        `json:"scopes"`
	UserinfoPath     string          `json:"userinfo_path" doc:"JSONPath expressions into the userinfo response."`
	SubjectPath      string          `json:"subject_path"`
	UsernamePath     string          `json:"username_path"`
	EmailPath        string          `json:"email_path"`
	DisplayNamePath  string          `json:"display_name_path"`
	UserFilter       map[string]any  `json:"user_filter" doc:"MongoDB-style query the userinfo must match for the sign-in to be accepted."`
}

func (Provider) TransformSchema(_ huma.Registry, s *huma.Schema) *huma.Schema {
	s.Description = "An OpenID Connect or plain OAuth 2.0 identity provider."
	return s
}

func (p *Provider) UnmarshalJSON(data []byte) error {
	type plain Provider
	value := plain{
		Scopes: []string{"openid", "profile", "email"}, UserinfoPath: "$", SubjectPath: "sub",
		UsernamePath: "preferred_username", EmailPath: "email", DisplayNamePath: "name",
		UserFilter: map[string]any{},
	}
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	*p = Provider(value)
	return nil
}

type Settings struct {
	PasswordLogin        bool       `json:"password_login" doc:"Accounts allowed to change settings can always sign in with a password."`
	AccessTokenTTLS      int        `json:"access_token_ttl_s"`
	RefreshTokenTTLS     int        `json:"refresh_token_ttl_s" doc:"How long a signed-in browser stays signed in without activity, in seconds."`
	WorkspaceSessionTTLS int        `json:"workspace_session_ttl_s" doc:"How long an opened workspace stays open before it asks to sign in again, in seconds."`
	Providers            []Provider `json:"providers"`
}

var Section = settings.New("auth", "Authentication", func() Settings {
	return Settings{
		PasswordLogin: true, AccessTokenTTLS: 900, RefreshTokenTTLS: 7 * 86400,
		WorkspaceSessionTTLS: 12 * 3600, Providers: []Provider{},
	}
})

type Tokens struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	TokenType    string `json:"token_type"`
	// Lifetime of the access token in seconds.
	ExpiresIn int `json:"expires_in" doc:"Lifetime of the access token in seconds."`
}

type Credentials struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type RefreshRequest struct {
	RefreshToken string `json:"refresh_token"`
}

type TicketRequest struct {
	Ticket string `json:"ticket"`
}

type Auth struct {
	d     *module.Deps
	users *user.Users
	// For identity providers.
	HTTP *http.Client
}

func New(d *module.Deps, users *user.Users) *Auth {
	return &Auth{d: d, users: users, HTTP: &http.Client{Timeout: 10 * time.Second}}
}

// Verified when the account does not exist, so that the response time does not reveal it.
var dummyHash = sync.OnceValue(func() string { return security.HashPassword(security.Token(16)) })

func refreshKey(token string) string {
	digest := sha256.Sum256([]byte(token))
	return bus.Key("refresh", hex.EncodeToString(digest[:]))
}

func (a *Auth) issue(ctx context.Context, u store.User) (Tokens, error) {
	cfg := Section.Get()
	refresh := security.Token(32)
	client := a.d.Bus.Client
	err := client.Do(ctx, client.B().Set().Key(refreshKey(refresh)).Value(u.ID.String()).
		ExSeconds(int64(cfg.RefreshTokenTTLS)).Build()).Error()
	if err != nil {
		return Tokens{}, err
	}
	return Tokens{
		AccessToken:  a.d.Signer.Encode(user.Access, u.ID.String(), time.Duration(cfg.AccessTokenTTLS)*time.Second),
		RefreshToken: refresh,
		TokenType:    "bearer",
		ExpiresIn:    cfg.AccessTokenTTLS,
	}, nil
}

// take removes a single-use value from Valkey; empty when it was not there.
func (a *Auth) take(ctx context.Context, key string) (string, error) {
	client := a.d.Bus.Client
	value, err := client.Do(ctx, client.B().Getdel().Key(key).Build()).ToString()
	if valkey.IsValkeyNil(err) {
		return "", nil
	}
	return value, err
}

// activeUser loads the account a redeemed token or ticket names.
func activeUser(ctx context.Context, tx *db.Tx, id string) (store.User, error) {
	invalid := apierr.Unauthorized("invalid_token", "invalid or expired token")
	parsed, err := uuid.Parse(id)
	if err != nil {
		return store.User{}, invalid
	}
	u, err := store.New(tx).GetUser(ctx, parsed)
	if db.IsNotFound(err) || err == nil && u.Status != "active" {
		return store.User{}, invalid
	}
	return u, err
}

func (a *Auth) login(ctx context.Context, tx *db.Tx, username, password string) (Tokens, error) {
	found, err := user.ByUsername(ctx, tx, username)
	if err != nil {
		return Tokens{}, err
	}
	hash := dummyHash()
	if found != nil && found.PasswordHash != nil {
		hash = *found.PasswordHash
	}
	verified := security.VerifyPassword(password, hash)
	var actor *authz.Principal
	if found != nil {
		if actor, err = user.Principal(ctx, tx, *found); err != nil {
			return Tokens{}, err
		}
	}
	if found == nil || !verified || found.Status != "active" ||
		!Section.Get().PasswordLogin && !actor.Can("settings:write") {
		// Recorded on its own: the request's transaction is about to roll back.
		if err := db.In(ctx, a.d.Pool, func(tx *db.Tx) error {
			return audit.Record(ctx, tx, actor, "auth.login_failed", username, nil)
		}); err != nil {
			return Tokens{}, err
		}
		return Tokens{}, apierr.Unauthorized("invalid_credentials", "wrong username or password")
	}
	return a.signedIn(ctx, tx, *found, "password")
}

func (a *Auth) signedIn(ctx context.Context, tx *db.Tx, u store.User, method string) (Tokens, error) {
	if err := store.New(tx).TouchLogin(ctx, u.ID); err != nil {
		return Tokens{}, err
	}
	actor, err := user.Principal(ctx, tx, u)
	if err != nil {
		return Tokens{}, err
	}
	if err := audit.Record(ctx, tx, actor, "auth.login", u.ID.String(),
		audit.Detail{"method": method}); err != nil {
		return Tokens{}, err
	}
	return a.issue(ctx, u)
}

type redirect struct {
	Status   int
	Location string `header:"Location"`
}

func (a *Auth) routes(r *api.API) {
	op := func(method, path, id string) api.Op { return api.Operation(method, path, id, "auth") }

	api.Register(r, op(http.MethodPost, "/v1/auth/login", "login"), api.Public,
		func(ctx context.Context, req *api.Request, in *struct{ Body Credentials }) (*api.Body[Tokens], error) {
			tokens, err := a.login(ctx, req.Tx, in.Body.Username, in.Body.Password)
			return api.Reply(tokens), err
		})

	refresh := op(http.MethodPost, "/v1/auth/refresh", "refresh")
	refresh.Description = "Trade a refresh token for a new pair. The old refresh token stops working."
	api.Register(r, refresh, api.Public,
		func(ctx context.Context, req *api.Request, in *struct{ Body RefreshRequest }) (*api.Body[Tokens], error) {
			// GETDEL makes the token single-use even when two requests race for it.
			id, err := a.take(ctx, refreshKey(in.Body.RefreshToken))
			if err != nil {
				return nil, err
			}
			u, err := activeUser(ctx, req.Tx, id)
			if err != nil {
				return nil, apierr.Unauthorized("invalid_token", "invalid or expired refresh token")
			}
			tokens, err := a.issue(ctx, u)
			return api.Reply(tokens), err
		})

	api.Register(r, op(http.MethodPost, "/v1/auth/logout", "logout"), api.Public,
		func(ctx context.Context, _ *api.Request, in *struct{ Body RefreshRequest }) (*struct{}, error) {
			client := a.d.Bus.Client
			return nil, client.Do(ctx, client.B().Del().Key(refreshKey(in.Body.RefreshToken)).Build()).Error()
		})

	exchange := op(http.MethodPost, "/v1/auth/exchange", "exchange")
	exchange.Description = "Trade the single-use ticket from a provider sign-in for tokens."
	api.Register(r, exchange, api.Public,
		func(ctx context.Context, req *api.Request, in *struct{ Body TicketRequest }) (*api.Body[Tokens], error) {
			id, err := a.take(ctx, bus.Key("oidc", "ticket", in.Body.Ticket))
			if err != nil {
				return nil, err
			}
			u, err := activeUser(ctx, req.Tx, id)
			if err != nil {
				return nil, apierr.Unauthorized("invalid_token", "invalid or expired ticket")
			}
			tokens, err := a.issue(ctx, u)
			return api.Reply(tokens), err
		})

	start := op(http.MethodGet, "/v1/auth/oidc/{name}/login", "oidc_login")
	start.DefaultStatus = http.StatusTemporaryRedirect
	start.Description = "Start a sign-in with the identity provider `name`; navigate the browser here."
	api.Register(r, start, api.Public,
		func(ctx context.Context, _ *api.Request, in *struct {
			Name string `path:"name"`
			Next string `query:"next" default:"/"`
		},
		) (*redirect, error) {
			p, err := provider(in.Name)
			if err != nil {
				return nil, err
			}
			location, err := a.authorizationURL(ctx, p, in.Next)
			if err != nil {
				return nil, err
			}
			return &redirect{Status: http.StatusTemporaryRedirect, Location: location}, nil
		})

	callback := api.Hidden(op(http.MethodGet, "/v1/auth/oidc/{name}/callback", "oidc_callback"))
	callback.DefaultStatus = http.StatusTemporaryRedirect
	api.Register(r, callback, api.Public, a.callback)
}

func (a *Auth) Module() *module.Module {
	return &module.Module{Name: "auth", Routes: a.routes, Settings: []settings.Entry{Section}}
}
