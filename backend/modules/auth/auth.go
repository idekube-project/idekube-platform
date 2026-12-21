// Package auth signs people in: with a password, or through external identity
// providers, and keeps them signed in with rotating refresh tokens.
package auth

import (
	"cmp"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/valkey-io/valkey-go"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/audit"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/guard"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/notice"
	"github.com/idekube-project/idekube-platform/backend/core/outbound"
	"github.com/idekube-project/idekube-platform/backend/core/security"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
	authstore "github.com/idekube-project/idekube-platform/backend/modules/auth/store"
	"github.com/idekube-project/idekube-platform/backend/modules/user"
	"github.com/idekube-project/idekube-platform/backend/modules/user/store"
)

//go:embed migrations/*.sql
var migrations embed.FS

// Provider is an OpenID Connect or plain OAuth 2.0 identity provider.
type Provider struct {
	Name                 string          `json:"name" required:"true" pattern:"^[a-z0-9][a-z0-9-]{0,31}$" patternDescription:"at most 32 lower-case letters, digits and dashes, starting with a letter or digit"`
	DisplayName          string          `json:"display_name"`
	ClientID             string          `json:"client_id" required:"true"`
	ClientSecret         settings.Secret `json:"client_secret" required:"true"`
	AllowPrivateNetworks bool            `json:"allow_private_networks" advanced:"true" doc:"Allow this provider to use private network addresses for discovery, token exchange and user information."`
	Issuer               string          `json:"issuer" doc:"OIDC issuer; its discovery document supplies any endpoint left empty below."`
	AuthorizationURL     string          `json:"authorization_url" advanced:"true"`
	TokenURL             string          `json:"token_url" advanced:"true"`
	UserinfoURL          string          `json:"userinfo_url" advanced:"true"`
	Scopes               []string        `json:"scopes" advanced:"true"`
	UserinfoPath         string          `json:"userinfo_path" advanced:"true" doc:"JSONPath expressions into the userinfo response."`
	SubjectPath          string          `json:"subject_path" advanced:"true"`
	UsernamePath         string          `json:"username_path" advanced:"true"`
	EmailPath            string          `json:"email_path" advanced:"true"`
	DisplayNamePath      string          `json:"display_name_path" advanced:"true"`
	UserFilter           map[string]any  `json:"user_filter" advanced:"true" doc:"MongoDB-style query the userinfo must match for the sign-in to be accepted."`
	AutoCreate           bool            `json:"auto_create" doc:"Create an account on a first sign-in; otherwise only accounts that exist or are linked may sign in."`
	DefaultRoles         []string        `json:"default_roles" doc:"Roles of accounts created on a first sign-in."`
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
		UserFilter: map[string]any{}, AutoCreate: true, DefaultRoles: []string{"user"},
	}
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	*p = Provider(value)
	return nil
}

const (
	minAccessTokenTTLS  = 60
	minRefreshTokenTTLS = 300
)

type Settings struct {
	PasswordLogin    bool       `json:"password_login" doc:"Accounts allowed to change settings can always sign in with a password."`
	AccessTokenTTLS  int        `json:"access_token_ttl_s" unit:"seconds" minimum:"60" advanced:"true"`
	RefreshTokenTTLS int        `json:"refresh_token_ttl_s" unit:"seconds" minimum:"300" doc:"How long a signed-in browser stays signed in without activity, in seconds."`
	Providers        []Provider `json:"providers"`
}

func (s Settings) Validate() error {
	if s.AccessTokenTTLS < minAccessTokenTTLS {
		return fmt.Errorf("access_token_ttl_s: must be at least %d seconds", minAccessTokenTTLS)
	}
	if s.RefreshTokenTTLS < minRefreshTokenTTLS {
		return fmt.Errorf("refresh_token_ttl_s: must be at least %d seconds", minRefreshTokenTTLS)
	}
	if s.RefreshTokenTTLS < s.AccessTokenTTLS {
		return errors.New("refresh_token_ttl_s: must be at least access_token_ttl_s")
	}
	seen := make(map[string]bool, len(s.Providers))
	for _, p := range s.Providers {
		if seen[p.Name] {
			return fmt.Errorf("providers: %s is named twice", p.Name)
		}
		seen[p.Name] = true
		if p.Issuer == "" && (p.AuthorizationURL == "" || p.TokenURL == "" || p.UserinfoURL == "") {
			return fmt.Errorf("providers: %s needs an issuer or all three endpoint URLs", p.Name)
		}
		for field, raw := range map[string]string{
			"issuer":            p.Issuer,
			"authorization_url": p.AuthorizationURL,
			"token_url":         p.TokenURL,
			"userinfo_url":      p.UserinfoURL,
		} {
			if raw == "" {
				continue
			}
			if err := validHTTPURL(raw); err != nil {
				return fmt.Errorf("providers: %s.%s: %w", p.Name, field, err)
			}
		}
	}
	return nil
}

func validHTTPURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		return errors.New("not an http(s) URL")
	}
	return nil
}

var Section = settings.New("auth", "Authentication", func() Settings {
	return Settings{
		PasswordLogin: true, AccessTokenTTLS: 900, RefreshTokenTTLS: 7 * 86400,
		Providers: []Provider{},
	}
})

type Tokens struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in" doc:"Lifetime of the access token in seconds."`
}

type Credentials struct {
	Username string `json:"username" maxLength:"256"`
	Password string `json:"password" maxLength:"1024"`
	Captcha  string `json:"captcha,omitempty" doc:"A human verification token, when sign-in asks for one."`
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
	HTTP        *http.Client
	privateHTTP *http.Client
	// Verified when the account does not exist, so that the response time
	// does not reveal it.
	dummyHash func() (string, error)
}

func New(d *module.Deps, users *user.Users) *Auth {
	return &Auth{
		d: d, users: users,
		HTTP:        outbound.NewClient(outbound.Options{Timeout: 10 * time.Second}),
		privateHTTP: outbound.NewClient(outbound.Options{Timeout: 10 * time.Second, AllowPrivate: true}),
		// Made on first use, with the cost of the hashes it stands for.
		dummyHash: sync.OnceValues(func() (string, error) {
			return d.Passwords.Hash(context.Background(), security.Token(16))
		}),
	}
}

// issue hands out tokens for a session; an empty session starts a new one.
func (a *Auth) issue(ctx context.Context, u store.User, session, method string) (Tokens, error) {
	cfg := Section.Of(a.d.Settings)
	refresh, session, err := a.users.Sessions().Issue(ctx, u.ID, u.CredentialsVersion, session, method,
		time.Duration(cfg.RefreshTokenTTLS)*time.Second)
	if err != nil {
		return Tokens{}, err
	}
	return a.tokens(u, session, refresh, nil), nil
}

// tokens are a session's; one in which someone acts as the account expires
// no later than it ends.
func (a *Auth) tokens(u store.User, session, refresh string, by *security.Actor) Tokens {
	ttl := time.Duration(Section.Of(a.d.Settings).AccessTokenTTLS) * time.Second
	if by != nil {
		ttl = min(ttl, time.Until(time.Unix(by.Until, 0)))
	}
	version := u.CredentialsVersion
	return Tokens{
		AccessToken: a.d.Signer.EncodeClaims(user.Access,
			security.Claims{Subject: u.ID.String(), Session: session, CredentialsVersion: &version, Actor: by}, ttl),
		RefreshToken: refresh,
		TokenType:    "bearer",
		ExpiresIn:    int(ttl.Seconds()),
	}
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

var invalidToken = apierr.Unauthorized("invalid_token", "invalid or expired token")

// activeUser loads the account a redeemed token or ticket names: invalidToken
// when it names none that may sign in, any other error the database's.
func activeUser(ctx context.Context, tx *db.Tx, id string) (store.User, error) {
	parsed, err := uuid.Parse(id)
	if err != nil {
		return store.User{}, invalidToken
	}
	u, err := store.New(tx).GetUser(ctx, parsed)
	if db.IsNotFound(err) || err == nil && u.Status != "active" {
		return store.User{}, invalidToken
	}
	return u, err
}

// login checks a password. Every attempt takes one of the account's guesses
// first; only a complete sign-in, second factor included, gives them back.
// Accounts guessed at too often wait, or with human verification solve a challenge.
func (a *Auth) login(ctx context.Context, tx *db.Tx, in Credentials) (LoginResult, error) {
	username, password, address := in.Username, in.Password, api.ClientIP(ctx)
	mode := guard.Section.Of(a.d.Settings).Captcha.EffectiveMode()
	challenged := mode == "always" || mode == "failures" && in.Captcha != ""
	if challenged {
		if err := a.d.Guard.Challenge(ctx, in.Captcha, address, "login"); err != nil {
			return LoginResult{}, err
		}
	}
	attempts := a.d.Guard.Attempt(username, address)
	verdict, err := attempts.Take(ctx)
	if err != nil {
		return LoginResult{}, err
	}
	if verdict.Busy && !challenged {
		if mode == "failures" {
			return LoginResult{}, apierr.BadRequest("captcha_required", "solve the challenge to try again")
		}
		return LoginResult{}, verdict.Refuse()
	}
	found, err := user.ByUsername(ctx, tx, username)
	if err != nil {
		return LoginResult{}, err
	}
	hash, err := a.dummyHash()
	if err != nil {
		return LoginResult{}, err
	}
	if found != nil && found.PasswordHash != nil {
		hash = *found.PasswordHash
	}
	verified, err := a.d.Passwords.Verify(ctx, password, hash)
	if err != nil {
		return LoginResult{}, err
	}
	var actor *authz.Principal
	if found != nil {
		if actor, err = user.Principal(ctx, tx, *found); err != nil {
			return LoginResult{}, err
		}
	}
	if found == nil || !verified || found.Status != "active" ||
		!Section.Of(a.d.Settings).PasswordLogin && !actor.Can("settings:write") {
		if err := attempts.Failed(ctx); err != nil {
			return LoginResult{}, err
		}
		// Recorded on its own, the request failing: its transaction, which
		// only read, ends first, so that it holds no connection while another
		// is taken for the record.
		tx.Rollback(ctx)
		if err := db.In(ctx, a.d.Pool, func(tx *db.Tx) error {
			return a.d.Audit.Record(ctx, tx, actor, "auth.login_failed", username, nil)
		}); err != nil {
			return LoginResult{}, err
		}
		return LoginResult{}, apierr.Unauthorized("invalid_credentials", "wrong username or password")
	}
	mfa, err := user.MFAOf(ctx, tx, *found)
	if err != nil {
		return LoginResult{}, err
	}
	if mfa.Enabled() {
		challenge, err := a.challenge(ctx, *found, mfa)
		return LoginResult{MFA: challenge}, err
	}
	if err := attempts.Succeeded(ctx); err != nil {
		return LoginResult{}, err
	}
	tokens, err := a.signedIn(ctx, tx, *found, "password")
	return LoginResult{Tokens: &tokens}, err
}

func (a *Auth) signedIn(ctx context.Context, tx *db.Tx, u store.User, method string) (Tokens, error) {
	if err := a.recordSignIn(ctx, tx, u, method); err != nil {
		return Tokens{}, err
	}
	return a.issue(ctx, u, "", method)
}

func (a *Auth) recordSignIn(ctx context.Context, tx *db.Tx, u store.User, method string) error {
	if err := store.New(tx).TouchLogin(ctx, u.ID); err != nil {
		return err
	}
	actor, err := user.Principal(ctx, tx, u)
	if err != nil {
		return err
	}
	return a.d.Audit.Record(ctx, tx, actor, "auth.login", u.ID.String(), audit.Detail{"method": method})
}

type redirect struct {
	Status    int
	Location  string      `header:"Location"`
	SetCookie http.Cookie `header:"Set-Cookie"`
}

func (a *Auth) routes(r *api.API) {
	op := func(method, path, id string) api.Op { return api.Operation(method, path, id, "auth") }

	login := op(http.MethodPost, "/v1/auth/login", "login")
	login.Description = "Sign in with a password. An account with a second factor gets a challenge to answer instead of tokens."
	api.Register(r, login, api.Public,
		func(ctx context.Context, req *api.Request, in *struct{ Body Credentials }) (*api.Body[LoginResult], error) {
			result, err := a.login(ctx, req.Tx, in.Body)
			return api.Reply(result), err
		})

	refresh := op(http.MethodPost, "/v1/auth/refresh", "refresh")
	refresh.Description = "Trade a refresh token for a new pair. The old refresh token stops working."
	api.Register(r, refresh, api.Public,
		func(ctx context.Context, req *api.Request, in *struct{ Body RefreshRequest }) (*api.Body[Tokens], error) {
			sessions := a.users.Sessions()
			rotated, ok, err := sessions.Rotate(ctx, in.Body.RefreshToken,
				time.Duration(Section.Of(a.d.Settings).RefreshTokenTTLS)*time.Second)
			if err != nil {
				return nil, err
			}
			if !ok {
				return nil, apierr.Unauthorized("invalid_token", "invalid or expired refresh token")
			}
			u, err := activeUser(ctx, req.Tx, rotated.User.String())
			if err != nil {
				return nil, err
			}
			// The account was signed out since, e.g. its password was set.
			if rotated.Version != u.CredentialsVersion {
				if _, err := sessions.Revoke(ctx, u.ID, rotated.Session); err != nil {
					return nil, err
				}
				return nil, apierr.Unauthorized("invalid_token", "invalid or expired refresh token")
			}
			// Whoever acts as the account must still be allowed to.
			if by := rotated.Impersonator; by != nil {
				err := a.mayImpersonate(ctx, req.Tx, by, u.ID)
				if refused := (*apierr.Error)(nil); errors.As(err, &refused) {
					if _, err := sessions.Revoke(ctx, u.ID, rotated.Session); err != nil {
						return nil, err
					}
					return nil, apierr.Unauthorized("invalid_token", "invalid or expired refresh token")
				}
				if err != nil {
					return nil, err
				}
			}
			return api.Reply(a.tokens(u, rotated.Session, rotated.Refresh, rotated.Impersonator)), nil
		})

	api.Register(r, op(http.MethodPost, "/v1/auth/logout", "logout"), api.Public,
		func(ctx context.Context, _ *api.Request, in *struct{ Body RefreshRequest }) (*struct{}, error) {
			id, session, ok, err := a.users.Sessions().Lookup(ctx, in.Body.RefreshToken)
			if err != nil || !ok {
				return nil, err
			}
			_, err = a.users.Sessions().Revoke(ctx, id, session)
			return nil, err
		})

	exchange := op(http.MethodPost, "/v1/auth/exchange", "exchange")
	exchange.Description = "Trade the single-use ticket from a provider sign-in for tokens."
	api.Register(r, exchange, api.Public,
		func(ctx context.Context, req *api.Request, in *struct{ Body TicketRequest }) (*api.Body[Tokens], error) {
			raw, err := a.take(ctx, a.d.Bus.Key("oidc", "ticket", in.Body.Ticket))
			if err != nil {
				return nil, err
			}
			id, method, _ := strings.Cut(raw, " ")
			u, err := activeUser(ctx, req.Tx, id)
			if err != nil {
				return nil, err
			}
			tokens, err := a.issue(ctx, u, "", method)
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
			p, err := a.provider(in.Name)
			if err != nil {
				return nil, err
			}
			location, cookie, err := a.authorizationURL(ctx, p, pending{Kind: FlowLogin, Next: in.Next})
			if err != nil {
				return nil, err
			}
			return &redirect{Status: http.StatusTemporaryRedirect, Location: location, SetCookie: cookie}, nil
		})

	callback := api.Hidden(op(http.MethodGet, "/v1/auth/oidc/{name}/callback", "oidc_callback"))
	callback.DefaultStatus = http.StatusTemporaryRedirect
	api.Register(r, callback, api.Public, a.callback)

	a.mfaRoutes(r)
	a.identityRoutes(r)
	a.confirmRoutes(r)
	a.resetRoutes(r)
	a.impersonateRoutes(r)
	a.deviceRoutes(r)
}

func (a *Auth) Module() *module.Module {
	return &module.Module{
		Name: "auth", Migrations: module.Migrations(migrations), Routes: a.routes,
		Settings: []settings.Entry{Section}, Public: module.Tells(a.public),
		Actions: []string{
			"auth.login", "auth.login_failed", "auth.mfa_failed", "user.mfa_add", "user.mfa_remove", "user.mfa_reset",
			"user.mfa_recovery_renew", "user.identity_link", "user.identity_unlink", "auth.confirm", "user.password_reset",
			"auth.impersonate", "auth.device_authorize",
		},
		Jobs: []jobs.Kind{
			{Name: "auth.prune_devices", Every: 15 * time.Minute, Run: func(ctx context.Context, job *jobs.Job) error {
				pruned, err := authstore.New(a.d.Pool).PruneDeviceAuthorizations(ctx)
				job.Result = map[string]int64{"pruned": pruned}
				return err
			}},
			{Name: "auth.prune_password_resets", Every: 15 * time.Minute, Priority: jobs.PriorityLow, Run: func(ctx context.Context, job *jobs.Job) error {
				pruned, err := authstore.New(a.d.Pool).PrunePasswordResetTokens(ctx)
				job.Result = map[string]int64{"pruned": pruned}
				return err
			}},
		},
		Events:  []string{resetKind},
		Notices: []notice.Kind{a.resetNotice()},
		Reseal:  a.reseal,
	}
}

const resealMaxRetries = 5

func (a *Auth) reseal(ctx context.Context, tx *db.Tx) (int, error) {
	q := store.New(tx)
	rows, err := q.ListUsersWithTOTP(ctx)
	if err != nil {
		return 0, err
	}
	count := 0
	for _, row := range rows {
		current := row.TotpSecret
		for attempt := range resealMaxRetries {
			sealed, changed, err := a.d.Signer.Reseal(current)
			if err != nil {
				return count, err
			}
			if !changed {
				break
			}
			n, err := q.ResealTOTP(ctx, store.ResealTOTPParams{
				ID:        row.ID,
				OldSealed: current,
				NewSealed: sealed,
			})
			if err != nil {
				return count, err
			}
			if n == 1 {
				count++
				break
			}
			fresh, err := q.GetUserTOTP(ctx, row.ID)
			if db.IsNotFound(err) || len(fresh) == 0 {
				break
			}
			if err != nil {
				return count, err
			}
			if !a.d.Signer.Stale(fresh) {
				break
			}
			if attempt == resealMaxRetries-1 {
				return count, fmt.Errorf("reseal totp for user %s: concurrent updates", row.ID)
			}
			current = fresh
		}
	}
	return count, nil
}

// Public is how one signs in, as the sign-in page offers it.
type Public struct {
	PasswordLogin bool            `json:"password_login"`
	Providers     []LoginProvider `json:"providers"`
	Captcha       Captcha         `json:"captcha" doc:"Human verification settings for password sign-in, password reset, and device sign-in."`
	PasswordReset bool            `json:"password_reset" doc:"Whether a local account that forgot its password may be sent a link to set another."`
}

type LoginProvider struct {
	Name        string `json:"name"`
	DisplayName string `json:"display_name"`
}

type Captcha struct {
	Provider string `json:"provider" enum:"off,turnstile"`
	Mode     string `json:"mode" enum:"off,failures,always"`
	SiteKey  string `json:"site_key"`
}

func (a *Auth) public(context.Context, db.DBTX) (Public, error) {
	s, challenge := Section.Of(a.d.Settings), guard.Section.Of(a.d.Settings).Captcha
	out := Public{
		PasswordLogin: s.PasswordLogin,
		Providers:     make([]LoginProvider, len(s.Providers)),
		Captcha:       Captcha{Provider: challenge.Provider, Mode: challenge.EffectiveMode(), SiteKey: challenge.SiteKey()},
		PasswordReset: a.resets(),
	}
	for i, p := range s.Providers {
		out.Providers[i] = LoginProvider{Name: p.Name, DisplayName: cmp.Or(p.DisplayName, p.Name)}
	}
	return out, nil
}
