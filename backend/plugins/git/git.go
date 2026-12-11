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
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	"golang.org/x/oauth2"

	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	"github.com/idekube-project/idekube-platform/backend/core/logging"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/platform"
	"github.com/idekube-project/idekube-platform/backend/core/plugin"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
	"github.com/idekube-project/idekube-platform/backend/core/text"
	"github.com/idekube-project/idekube-platform/backend/modules"
	"github.com/idekube-project/idekube-platform/backend/modules/workspace"
	"github.com/idekube-project/idekube-platform/backend/plugins/git/store"
)

const (
	Name = "git"
	// A token is refreshed once it runs out within this long.
	refreshAhead   = 15 * time.Minute
	refreshBackoff = 30 * time.Minute
	// Short lease held while an external OAuth refresh HTTP call is in flight
	// (strictly longer than the 15s HTTP client timeout).
	refreshLease      = 30 * time.Second
	maxResealAttempts = 5
	stateTTL          = 10 * time.Minute
)

//go:embed migrations/*.sql
var migrations embed.FS

type Git struct {
	d          *module.Deps
	workspaces *workspace.Workspaces
}

func New(d *module.Deps, p *modules.Platform) *module.Module {
	g := &Git{d: d, workspaces: p.Workspaces}
	p.Templates.Extend(g.field())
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
		DomainScopes: []authz.DomainScope{
			{Name: "git:read", Description: "List your connected Git accounts and repositories."},
			{Name: "git:write", Description: "Manage your connected Git accounts and workspace repositories."},
		},
		Jobs:   []jobs.Kind{{Name: "git.refresh", Every: 5 * time.Minute, Run: g.refresh}},
		Reseal: g.reseal,
	}
}

func (g *Git) reseal(ctx context.Context, tx *db.Tx) (int, error) {
	q := store.New(tx)
	rows, err := q.ListAccountsForReseal(ctx)
	if err != nil {
		return 0, err
	}
	count := 0
	for _, row := range rows {
		cur := row
		updated := false
		for range maxResealAttempts {
			access, changedA, err := g.d.Signer.Reseal(cur.AccessToken)
			if err != nil {
				return count, err
			}
			refresh := cur.RefreshToken
			changedR := false
			if len(cur.RefreshToken) > 0 {
				if refresh, changedR, err = g.d.Signer.Reseal(cur.RefreshToken); err != nil {
					return count, err
				}
			}
			if !changedA && !changedR {
				updated = true
				break
			}
			n, err := q.UpdateAccountSealed(ctx, store.UpdateAccountSealedParams{
				ID:              cur.ID,
				AccessToken:     access,
				RefreshToken:    refresh,
				OldAccessToken:  cur.AccessToken,
				OldRefreshToken: cur.RefreshToken,
			})
			if err != nil {
				return count, err
			}
			if n == 1 {
				count++
				updated = true
				break
			}
			// Row changed concurrently; reload and re-reseal only if still stale.
			reloaded, err := q.GetAccountForReseal(ctx, cur.ID)
			if db.IsNotFound(err) {
				updated = true
				break
			}
			if err != nil {
				return count, err
			}
			if !g.d.Signer.Stale(reloaded.AccessToken) && !g.d.Signer.Stale(reloaded.RefreshToken) {
				updated = true
				break
			}
			cur = store.ListAccountsForResealRow(reloaded)
		}
		if !updated {
			return count, fmt.Errorf("git account %s changed concurrently during reseal", cur.ID)
		}
	}
	return count, nil
}

type ProviderOut struct {
	Name             string `json:"name"`
	Title            string `json:"title"`
	Kind             string `json:"kind"`
	SupportsReadOnly bool   `json:"supports_read_only"`
}

// Public is the hosts people may connect their accounts on and whether plain
// HTTP Git URLs are permitted by the administrator.
type Public struct {
	Providers         []ProviderOut `json:"providers"`
	AllowInsecureHTTP bool          `json:"allow_insecure_http"`
}

func (g *Git) allowInsecureHTTP() bool {
	if g == nil || g.d == nil || g.d.Settings == nil {
		return false
	}
	return Section.Of(g.d.Settings).AllowInsecureHTTP
}

func (g *Git) public(context.Context, db.DBTX) (Public, error) {
	s := Section.Of(g.d.Settings)
	providers := make([]ProviderOut, 0, len(s.Providers))
	for _, p := range s.Providers {
		providers = append(providers, ProviderOut{
			Name:             p.Name,
			Title:            cmp.Or(p.Title, p.Name),
			Kind:             p.Kind,
			SupportsReadOnly: len(forges[p.Kind].roScopes) > 0,
		})
	}
	return Public{Providers: providers, AllowInsecureHTTP: s.AllowInsecureHTTP}, nil
}

func (g *Git) callback() string { return platform.ExternalURL(g.d.Settings) + "/v1/git/callback" }

// repoCredentials returns repo-scoped credentials strictly matching the
// repositories attached to the workspace, along with the user's default commit
// identity. When listed is empty, no credentials are returned.
func (g *Git) repoCredentials(ctx context.Context, q db.DBTX, user uuid.UUID, listed []Clone, allowHTTP bool) (creds []workspace.GitCredential, name, email string, err error) {
	accounts, err := store.New(q).ListAccounts(ctx, user)
	if err != nil {
		return nil, "", "", err
	}
	var firstLogin, firstHost string
	byHost := make(map[string]store.GitAccount, len(accounts))
	for _, a := range accounts {
		if norm, herr := hostOf(a.Host, true); herr == nil {
			byHost[norm] = a
		}
		if name == "" && a.AuthorName != "" {
			name = a.AuthorName
		}
		if email == "" && a.AuthorEmail != "" {
			email = a.AuthorEmail
		}
		if firstLogin == "" {
			if parsed, perr := url.Parse(a.Host); perr == nil {
				firstLogin = a.Login
				firstHost = parsed.Hostname()
			}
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
			return nil, "", "", uerr
		}
	}
	if name == "" {
		name = firstLogin
	}
	if email == "" && firstLogin != "" && firstHost != "" {
		email = firstLogin + "@users.noreply." + firstHost
	}
	name = cleanHeaderField(name, 128)
	email = cleanHeaderField(email, 254)
	if len(listed) == 0 {
		return nil, name, email, nil
	}

	_, inTx := q.(*db.Tx)
	refreshedHosts := map[string]bool{}
	for _, c := range listed {
		proto, host, repoPath, cerr := repoCoord(c.URL, allowHTTP)
		if cerr != nil {
			continue
		}
		hostKey := proto + "://" + host
		a, ok := byHost[hostKey]
		if !ok || !AccountStatus(a.Status).CanProvideCredentials() {
			continue
		}
		if !inTx && !refreshedHosts[hostKey] && authKindOf(a) == AuthOAuth && a.RefreshToken != nil && a.ExpiresAt != nil && time.Until(*a.ExpiresAt) <= 0 && g.d != nil && g.d.Pool != nil {
			refreshedHosts[hostKey] = true
			rctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			refreshed, did, rerr := g.refreshAccount(rctx, a.ID, 0)
			cancel()
			if rerr != nil {
				logging.For("git").WarnContext(ctx, "on-demand token refresh failed", "account", a.ID, "error", rerr)
				if isPermanentRefreshError(rerr) {
					continue
				}
			} else if did {
				a = refreshed
				byHost[hostKey] = a
			}
		}
		if !AccountStatus(a.Status).CanProvideCredentials() {
			continue
		}
		token, err := g.d.Signer.Open(a.AccessToken)
		if err != nil {
			return nil, "", "", err
		}
		creds = append(creds, workspace.GitCredential{
			Protocol: proto,
			Host:     host,
			Path:     repoPath,
			Username: a.Username,
			Password: string(token),
			Mode:     c.effectiveMode(),
			StepID:   c.step(),
		})
	}
	return creds, name, email, nil
}

func isPermanentRefreshError(err error) bool {
	if rErr, ok := errors.AsType[*oauth2.RetrieveError](err); ok {
		if strings.EqualFold(rErr.ErrorCode, "invalid_grant") {
			return true
		}
		if strings.Contains(strings.ToLower(string(rErr.Body)), `"invalid_grant"`) {
			return true
		}
	}
	return false
}

// refreshAccount renews a single account's OAuth token using a short DB lease
// so single-use refresh tokens are never spent concurrently, while keeping the
// external HTTP call strictly outside any database transaction or row lock.
func (g *Git) refreshAccount(ctx context.Context, id uuid.UUID, within time.Duration) (store.GitAccount, bool, error) {
	var updated store.GitAccount
	a, err := store.New(g.d.Pool).ClaimAccountForRefresh(ctx, store.ClaimAccountForRefreshParams{
		ID:      id,
		WithinS: within.Seconds(),
		LeaseS:  refreshLease.Seconds(),
	})
	if db.IsNotFound(err) {
		return updated, false, nil
	}
	if err != nil {
		return updated, false, err
	}
	p, ok := g.provider(a.Provider)
	if !ok || a.RefreshToken == nil {
		// Provider was removed or refresh token vanished: transition out of active
		// refresh eligibility so the short lease does not spin forever.
		_ = db.In(ctx, g.d.Pool, func(tx *db.Tx) error {
			n, merr := store.New(tx).MarkReauthRequired(ctx, store.MarkReauthRequiredParams{
				ID:              a.ID,
				LastError:       "git provider is no longer configured",
				OldRefreshToken: a.RefreshToken,
			})
			if merr != nil || n == 0 || g.workspaces == nil {
				return merr
			}
			return g.workspaces.Revise(ctx, tx, a.UserID)
		})
		return updated, false, nil
	}
	refresh, err := g.d.Signer.Open(a.RefreshToken)
	if err != nil {
		_ = store.New(g.d.Pool).DeferRefresh(ctx, store.DeferRefreshParams{
			ID:              a.ID,
			DelayS:          refreshBackoff.Seconds(),
			LastError:       "failed to decrypt refresh token",
			OldRefreshToken: a.RefreshToken,
		})
		return updated, false, err
	}

	// Without an access token, the source spends the refresh token strictly
	// outside any DB transaction or connection.
	httpCtx := context.WithValue(ctx, oauth2.HTTPClient, client)
	token, refreshErr := oauthForScope(p, g.callback(), a.Scope).TokenSource(httpCtx, &oauth2.Token{RefreshToken: string(refresh)}).Token()

	var did bool
	txErr := db.In(ctx, g.d.Pool, func(tx *db.Tx) error {
		q := store.New(tx)
		if refreshErr != nil {
			// Commit the terminal reauth transition or transient backoff so a failing
			// account cannot block healthy accounts in subsequent batches.
			if isPermanentRefreshError(refreshErr) {
				n, merr := q.MarkReauthRequired(ctx, store.MarkReauthRequiredParams{
					ID:              a.ID,
					LastError:       text.Clip(refreshErr.Error(), 256),
					OldRefreshToken: a.RefreshToken,
				})
				if merr != nil || n == 0 || g.workspaces == nil {
					return merr
				}
				return g.workspaces.Revise(ctx, tx, a.UserID)
			}
			return q.DeferRefresh(ctx, store.DeferRefreshParams{
				ID:              a.ID,
				DelayS:          refreshBackoff.Seconds(),
				LastError:       text.Clip(refreshErr.Error(), 256),
				OldRefreshToken: a.RefreshToken,
			})
		}
		access, renewal, expires := g.sealed(token)
		n, err := q.RefreshedIfTokensMatch(ctx, store.RefreshedIfTokensMatchParams{
			ID:              a.ID,
			AccessToken:     access,
			RefreshToken:    renewal,
			ExpiresAt:       expires,
			OldAccessToken:  a.AccessToken,
			OldRefreshToken: a.RefreshToken,
		})
		if err != nil {
			return err
		}
		if n == 0 {
			// Account was deleted, revoking, or concurrently reconnected during HTTP.
			return nil
		}
		a.AccessToken = access
		if renewal != nil {
			a.RefreshToken = renewal
		}
		a.ExpiresAt = expires
		a.Status = string(StatusActive)
		a.RefreshLeaseUntil = nil
		a.RefreshRetryAt = nil
		a.LastRefreshError = ""
		updated, did = a, true
		if g.workspaces != nil {
			return g.workspaces.Revise(ctx, tx, a.UserID)
		}
		return nil
	})
	if txErr != nil {
		return updated, did, txErr
	}
	return updated, did, refreshErr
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
