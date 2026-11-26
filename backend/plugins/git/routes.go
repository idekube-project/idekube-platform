package git

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	"golang.org/x/oauth2"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/audit"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/logging"
	"github.com/idekube-project/idekube-platform/backend/core/platform"
	"github.com/idekube-project/idekube-platform/backend/core/security"
	"github.com/idekube-project/idekube-platform/backend/plugins/git/store"
)

type AccountOut struct {
	ID        uuid.UUID  `json:"id"`
	Host      string     `json:"host" doc:"scheme://host, what git uses the account for."`
	Provider  string     `json:"provider" doc:"The provider it was connected through; empty for a token."`
	Login     string     `json:"login"`
	ExpiresAt *time.Time `json:"expires_at" doc:"When its token runs out; it is renewed before, when the provider allows."`
	CreatedAt time.Time  `json:"created_at"`
}

func accountOut(a store.GitAccount) AccountOut {
	return AccountOut{ID: a.ID, Host: a.Host, Provider: a.Provider, Login: a.Login, ExpiresAt: a.ExpiresAt, CreatedAt: a.CreatedAt}
}

type TokenIn struct {
	URL      string `json:"url" maxLength:"300" doc:"Of the host, e.g. https://git.example.org."`
	Username string `json:"username" minLength:"1" maxLength:"128"`
	Token    string `json:"token" minLength:"1" maxLength:"4096"`
}

type ConnectOut struct {
	URL string `json:"url" doc:"Where to send the browser to grant access."`
}

// state is what a connection in progress remembers between the redirects.
type state struct {
	User     uuid.UUID `json:"user"`
	Provider string    `json:"provider"`
	// The browser that started it; see api.Flow.
	Browser string `json:"browser"`
}

type connecting struct {
	SetCookie http.Cookie `header:"Set-Cookie"`
	Body      ConnectOut
}

func (g *Git) stateKey(s string) string { return g.d.Bus.Key("git", "state", s) }

func (g *Git) routes(a *api.API) {
	op := func(method, path, id string) api.Op { return api.Operation(method, path, id, "git") }

	api.Register(a, op(http.MethodGet, "/v1/git/accounts", "list_git_accounts"), api.Authenticated,
		func(ctx context.Context, r *api.Request, _ *struct{}) (*api.Body[[]AccountOut], error) {
			accounts, err := store.New(r.Tx).ListAccounts(ctx, r.Actor.ID)
			out := make([]AccountOut, len(accounts))
			for i, a := range accounts {
				out[i] = accountOut(a)
			}
			return api.Reply(out), err
		})

	add := api.Created(op(http.MethodPost, "/v1/git/accounts", "add_git_token"))
	add.Description = "Keep a token for a Git host. Workspaces of the caller's personal team use it from then on."
	api.Register(a, add, api.Personal,
		func(ctx context.Context, r *api.Request, in *struct{ Body TokenIn }) (*api.Body[AccountOut], error) {
			host, err := hostOf(in.Body.URL)
			if err != nil {
				return nil, apierr.Invalid("url: %v", err)
			}
			username := strings.TrimSpace(in.Body.Username)
			token := strings.TrimSpace(in.Body.Token)
			if username == "" {
				return nil, apierr.Invalid("username: must not be empty")
			}
			if token == "" {
				return nil, apierr.Invalid("token: must not be empty")
			}
			saved, err := g.keep(ctx, r.Tx, store.SaveAccountParams{
				UserID: r.Actor.ID, Host: host, Login: username, Username: username,
				AccessToken: g.d.Signer.Seal([]byte(token)),
			})
			if err != nil {
				return nil, err
			}
			return api.Reply(accountOut(saved)), g.d.Audit.Record(ctx, r.Tx, r.Actor, "git.connect", host, nil)
		})

	api.Register(a, op(http.MethodDelete, "/v1/git/accounts/{account_id}", "delete_git_account"), api.Personal,
		func(ctx context.Context, r *api.Request, in *struct {
			AccountID uuid.UUID `path:"account_id"`
		},
		) (*struct{}, error) {
			host, err := store.New(r.Tx).DeleteAccount(ctx, store.DeleteAccountParams{ID: in.AccountID, UserID: r.Actor.ID})
			if db.IsNotFound(err) {
				return nil, apierr.NotFound("not_found", "no such account")
			}
			if err != nil {
				return nil, err
			}
			if err := g.workspaces.Revise(ctx, r.Tx, r.Actor.ID); err != nil {
				return nil, err
			}
			return nil, g.d.Audit.Record(ctx, r.Tx, r.Actor, "git.disconnect", host, nil)
		})

	connect := op(http.MethodPost, "/v1/git/providers/{name}/connect", "connect_git_provider")
	connect.Description = "Start connecting the caller's account on a provider: send the browser to the returned URL. " +
		"The provider sends it back to /v1/git/callback, which returns to the profile."
	api.Register(a, connect, api.Personal,
		func(ctx context.Context, r *api.Request, in *struct {
			Name string `path:"name"`
		},
		) (*connecting, error) {
			p, ok := g.provider(in.Name)
			if !ok {
				return nil, apierr.NotFound("not_found", "no provider named %s", in.Name)
			}
			external, err := platform.RequireExternalURL(g.d.Settings)
			if err != nil {
				return nil, err
			}
			cookie, bound := api.Flow(external, stateTTL)
			raw, err := json.Marshal(state{User: r.Actor.ID, Provider: p.Name, Browser: bound})
			if err != nil {
				return nil, err
			}
			nonce := security.Token(24)
			client := g.d.Bus.Client
			if err := client.Do(ctx, client.B().Set().Key(g.stateKey(nonce)).Value(string(raw)).Ex(stateTTL).Build()).Error(); err != nil {
				return nil, err
			}
			return &connecting{SetCookie: cookie, Body: ConnectOut{URL: oauth(p, g.callback()).AuthCodeURL(nonce, oauth2.AccessTypeOffline)}}, nil
		})

	// Where providers send the browser back: no bearer token comes along,
	// the state says whose account it is.
	a.HandleFunc("GET /v1/git/callback", func(w http.ResponseWriter, r *http.Request) {
		back := func(query string) {
			http.Redirect(w, r, platform.ExternalURL(g.d.Settings)+"/profile?tab=git&"+query, http.StatusFound)
		}
		browser, _ := r.Cookie(api.FlowCookie)
		if browser == nil {
			browser = &http.Cookie{}
		}
		connected, err := g.connected(r.Context(), r.URL.Query().Get("state"), r.URL.Query().Get("code"), browser.Value)
		if err != nil {
			logging.For("git").WarnContext(r.Context(), "connecting an account failed", "error", err)
			code := "connection_failed"
			if known, ok := errors.AsType[*apierr.Error](err); ok {
				code = known.Code
			}
			back("git_error=" + url.QueryEscape(code))
			return
		}
		back("connected=" + url.QueryEscape(connected))
	})

	api.Register(a, op(http.MethodGet, "/v1/git/repositories", "list_git_repositories"), api.Authenticated,
		func(ctx context.Context, r *api.Request, in *struct {
			Account uuid.UUID `query:"account"`
			Q       string    `query:"q" maxLength:"100"`
		},
		) (*api.Body[[]Repository], error) {
			account, err := store.New(g.d.Pool).GetAccount(ctx, store.GetAccountParams{ID: in.Account, UserID: r.Actor.ID})
			if db.IsNotFound(err) {
				return nil, apierr.NotFound("not_found", "no such account")
			}
			if err != nil {
				return nil, err
			}
			p, ok := g.provider(account.Provider)
			if !ok {
				return nil, apierr.BadRequest("not_listable", "only accounts connected through a provider list their repositories")
			}
			if account.RefreshToken != nil && account.ExpiresAt != nil && time.Until(*account.ExpiresAt) <= 0 {
				if refreshed, ok, err := g.refreshAccount(ctx, account.ID, 0); err == nil && ok {
					account = refreshed
				}
			}
			token, err := g.d.Signer.Open(account.AccessToken)
			if err != nil {
				return nil, err
			}
			found, err := repositories(ctx, p, string(token), strings.TrimSpace(in.Q))
			if err != nil {
				return nil, apierr.New(http.StatusBadGateway, "provider_failed", "%s did not list the repositories: %v", p.Name, err)
			}
			if found == nil {
				found = []Repository{}
			}
			return api.Reply(found), nil
		})

	setRepos := op(http.MethodPut, "/v1/workspaces/{workspace_id}/git/repositories", "set_workspace_git_repositories")
	setRepos.Description = "Replace the user-added repositories a workspace clones. New repositories clone into a running workspace without restarting it; removed repositories stop syncing and their files stay on disk."
	api.Register(a, setRepos, api.Authenticated,
		func(ctx context.Context, r *api.Request, in *struct {
			WorkspaceID string `path:"workspace_id"`
			Body        RepositoriesUpdate
		},
		) (*api.Body[Described], error) {
			ws, err := g.workspaces.Act(ctx, r.Tx, r.Actor, in.WorkspaceID)
			if err != nil {
				return nil, err
			}
			if err := validateUserRepositories(ws.Workspace.Spec, in.Body.Repositories, "repositories"); err != nil {
				return nil, err
			}
			q := store.New(r.Tx)
			if err := q.ClearRepositories(ctx, ws.Workspace.ID); err != nil {
				return nil, err
			}
			out := make([]Clone, 0, len(in.Body.Repositories))
			for i, c := range in.Body.Repositories {
				if err := q.AddRepository(ctx, store.AddRepositoryParams{
					WorkspaceID: ws.Workspace.ID, Position: int32(i), URL: c.URL, Ref: c.Ref, Dir: c.Dir,
				}); err != nil {
					return nil, err
				}
				out = append(out, c)
			}
			if err := g.workspaces.Reconfigure(ctx, r.Tx, []string{ws.Workspace.ID}); err != nil {
				return nil, err
			}
			if err := g.d.Audit.Record(ctx, r.Tx, r.Actor, "git.repositories_update", ws.Workspace.ID,
				audit.Detail{"name": ws.Workspace.Name, "count": len(out)}); err != nil {
				return nil, err
			}
			return api.Reply(Described{Repositories: out}), nil
		})
}

// keep saves an account and has its owner's sidecars take it up.
func (g *Git) keep(ctx context.Context, tx *db.Tx, account store.SaveAccountParams) (store.GitAccount, error) {
	saved, err := store.New(tx).SaveAccount(ctx, account)
	if err != nil {
		return saved, err
	}
	return saved, g.workspaces.Revise(ctx, tx, account.UserID)
}

// connected finishes connecting an account: the state is spent once, by the
// browser that started it, the code is traded for a token, and the provider
// says whose it is.
func (g *Git) connected(ctx context.Context, nonce, code, browser string) (string, error) {
	client := g.d.Bus.Client
	raw, err := client.Do(ctx, client.B().Getdel().Key(g.stateKey(nonce)).Build()).ToString()
	if err != nil || nonce == "" {
		return "", apierr.BadRequest("connection_expired", "the connection expired; start again")
	}
	var s state
	if err := json.Unmarshal([]byte(raw), &s); err != nil {
		return "", err
	}
	if !api.Bound(browser, s.Browser) {
		return "", apierr.BadRequest("connection_expired", "the connection was started in another browser; start again")
	}
	p, ok := g.provider(s.Provider)
	if !ok {
		return "", apierr.NotFound("not_found", "no provider named %s", s.Provider)
	}
	token, err := oauth(p, g.callback()).Exchange(ctx, code)
	if err != nil {
		return "", apierr.New(http.StatusBadGateway, "provider_failed", "%s refused the code: %v", p.Name, err)
	}
	who, err := identity(ctx, p, token.AccessToken)
	if err != nil {
		return "", apierr.New(http.StatusBadGateway, "provider_failed", "%s: %v", p.Name, err)
	}
	host, err := hostOf(p.BaseURL)
	if err != nil {
		return "", err
	}
	access, refresh, expires := g.sealed(token)
	err = db.In(ctx, g.d.Pool, func(tx *db.Tx) error {
		if _, err := g.keep(ctx, tx, store.SaveAccountParams{
			UserID: s.User, Host: host, Provider: p.Name, Login: who.Login, Username: forges[p.Kind].username(who.Login),
			AccessToken: access, RefreshToken: refresh, ExpiresAt: expires,
			AuthorName: who.Name, AuthorEmail: who.Email,
		}); err != nil {
			return err
		}
		return g.d.Audit.Record(ctx, tx, nil, "git.connect", host, map[string]any{"provider": p.Name, "login": who.Login, "user": s.User})
	})
	return p.Name, err
}
