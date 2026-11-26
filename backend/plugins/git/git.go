// Package git is the plugin that brings Git repositories into workspaces:
// people connect their accounts on GitHub, GitLab or Gitea, or add a token
// for any host, and workspaces clone what their template and their creator
// name. In a workspace of their personal team, git fetches and pushes with
// their credentials.
package git

import (
	"cmp"
	"context"
	"embed"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	"golang.org/x/oauth2"

	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	"github.com/idekube-project/idekube-platform/backend/core/logging"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/platform"
	"github.com/idekube-project/idekube-platform/backend/core/plugin"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
	"github.com/idekube-project/idekube-platform/backend/modules"
	"github.com/idekube-project/idekube-platform/backend/modules/workspace"
	"github.com/idekube-project/idekube-platform/backend/plugins/git/store"
)

const (
	Name = "git"
	// A token is refreshed once it runs out within this long.
	refreshAhead = 15 * time.Minute
	stateTTL     = 10 * time.Minute
)

//go:embed migrations/*.sql
var migrations embed.FS

type Git struct {
	d          *module.Deps
	workspaces *workspace.Workspaces
}

func New(d *module.Deps, p *modules.Platform) *module.Module {
	g := &Git{d: d, workspaces: p.Workspaces}
	p.Templates.Extend(field)
	p.Workspaces.Contribute(g.contribution())
	return &module.Module{
		Name:    Name,
		Actions: []string{"git.connect", "git.disconnect", "git.repositories_update"},
		Plugin: &plugin.Info{
			Title:       "Git",
			Description: "Clones repositories into workspaces and lets git use people's accounts on GitHub, GitLab, Gitea and other hosts.",
		},
		Migrations: module.Migrations(migrations),
		Public:     module.Tells(g.public),
		Routes:     g.routes,
		Settings:   []settings.Entry{Section},
		Jobs:       []jobs.Kind{{Name: "git.refresh", Every: 5 * time.Minute, Run: g.refresh}},
	}
}

type ProviderOut struct {
	Name  string `json:"name"`
	Title string `json:"title"`
	Kind  string `json:"kind"`
}

// public tells the UI which providers people may connect through.
// Public is the hosts people may connect their accounts on.
type Public struct {
	Providers []ProviderOut `json:"providers"`
}

func (g *Git) public(context.Context, db.DBTX) (Public, error) {
	providers := []ProviderOut{}
	for _, p := range Section.Of(g.d.Settings).Providers {
		providers = append(providers, ProviderOut{Name: p.Name, Title: cmp.Or(p.Title, p.Name), Kind: p.Kind})
	}
	return Public{Providers: providers}, nil
}

func (g *Git) callback() string { return platform.ExternalURL(g.d.Settings) + "/v1/git/callback" }

// credentials returns the lines git-credential-store reads for someone's
// accounts along with the default git author name and email for commits.
func (g *Git) credentials(ctx context.Context, q db.DBTX, user uuid.UUID) (creds, name, email string, err error) {
	accounts, err := store.New(q).ListAccounts(ctx, user)
	if err != nil {
		return "", "", "", err
	}
	var lines strings.Builder
	var firstLogin, firstHost string
	_, inTx := q.(*db.Tx)
	for _, a := range accounts {
		if !inTx && a.RefreshToken != nil && a.ExpiresAt != nil && time.Until(*a.ExpiresAt) <= 0 && g.d != nil && g.d.Pool != nil {
			rctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			refreshed, ok, rerr := g.refreshAccount(rctx, a.ID, 0)
			cancel()
			if rerr != nil {
				logging.For("git").WarnContext(ctx, "on-demand token refresh failed", "account", a.ID, "error", rerr)
			} else if ok {
				a = refreshed
			}
		}
		token, err := g.d.Signer.Open(a.AccessToken)
		if err != nil {
			return "", "", "", err
		}
		host, err := url.Parse(a.Host)
		if err != nil {
			continue
		}
		host.User = url.UserPassword(a.Username, string(token))
		lines.WriteString(host.String() + "\n")
		if name == "" && a.AuthorName != "" {
			name = a.AuthorName
		}
		if email == "" && a.AuthorEmail != "" {
			email = a.AuthorEmail
		}
		if firstLogin == "" {
			firstLogin = a.Login
			firstHost = host.Hostname()
		}
	}
	if name == "" || email == "" {
		if u, uerr := store.New(q).GetUserIdentity(ctx, user); uerr == nil {
			if name == "" {
				name = cmp.Or(strings.TrimSpace(u.DisplayName), strings.TrimSpace(u.Username))
			}
			if email == "" && u.Email != nil {
				email = strings.TrimSpace(*u.Email)
			}
		} else if !db.IsNotFound(uerr) {
			return "", "", "", uerr
		}
	}
	if name == "" {
		name = firstLogin
	}
	if email == "" && firstLogin != "" && firstHost != "" {
		email = firstLogin + "@users.noreply." + firstHost
	}
	return lines.String(), cleanHeaderField(name, 128), cleanHeaderField(email, 254), nil
}

// refreshAccount renews a single account's OAuth token inside a locked
// transaction so a single-use refresh token is never spent concurrently.
func (g *Git) refreshAccount(ctx context.Context, id uuid.UUID, within time.Duration) (store.GitAccount, bool, error) {
	var updated store.GitAccount
	var did bool
	err := db.In(ctx, g.d.Pool, func(tx *db.Tx) error {
		q := store.New(tx)
		a, err := q.LockAccount(ctx, store.LockAccountParams{ID: id, WithinS: within.Seconds()})
		if db.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		p, ok := g.provider(a.Provider)
		if !ok || a.RefreshToken == nil {
			return nil
		}
		refresh, err := g.d.Signer.Open(a.RefreshToken)
		if err != nil {
			return err
		}
		// Without an access token, the source spends the refresh token.
		token, err := oauth(p, g.callback()).TokenSource(ctx, &oauth2.Token{RefreshToken: string(refresh)}).Token()
		if err != nil {
			return err
		}
		access, renewal, expires := g.sealed(token)
		if err := q.Refreshed(ctx, store.RefreshedParams{
			ID: a.ID, AccessToken: access, RefreshToken: renewal, ExpiresAt: expires,
		}); err != nil {
			return err
		}
		a.AccessToken = access
		if renewal != nil {
			a.RefreshToken = renewal
		}
		a.ExpiresAt = expires
		updated, did = a, true
		if g.workspaces != nil {
			return g.workspaces.Revise(ctx, tx, a.UserID)
		}
		return nil
	})
	return updated, did, err
}

// refresh renews the tokens about to run out. Each account is refreshed in a
// transaction that holds its row, since a refresh token is spent once.
func (g *Git) refresh(ctx context.Context, job *jobs.Job) error {
	expiring, err := store.New(g.d.Pool).Expiring(ctx, refreshAhead.Seconds())
	if err != nil {
		return err
	}
	renewed, failed := 0, 0
	for _, id := range expiring {
		_, did, err := g.refreshAccount(ctx, id, refreshAhead)
		if err != nil {
			failed++
			logging.For("git").WarnContext(ctx, "refreshing a token failed", "account", id, "error", err)
			continue
		}
		if did {
			renewed++
		}
	}
	job.Result = map[string]int{"renewed": renewed, "failed": failed}
	return nil
}

// sealed is how a token is kept: sealed, with no refresh token or expiry
// when the provider gave none.
func (g *Git) sealed(token *oauth2.Token) (access, refresh []byte, expires *time.Time) {
	access = g.d.Signer.Seal([]byte(token.AccessToken))
	if token.RefreshToken != "" {
		refresh = g.d.Signer.Seal([]byte(token.RefreshToken))
	}
	if !token.Expiry.IsZero() {
		expires = &token.Expiry
	}
	return access, refresh, expires
}
