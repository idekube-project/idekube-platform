package auth

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/theory/jsonpath"
	"golang.org/x/oauth2"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/audit"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/outbound"
	"github.com/idekube-project/idekube-platform/backend/core/platform"
	"github.com/idekube-project/idekube-platform/backend/core/security"
	"github.com/idekube-project/idekube-platform/backend/core/text"
	"github.com/idekube-project/idekube-platform/backend/modules/user"
	"github.com/idekube-project/idekube-platform/backend/modules/user/store"
)

const (
	stateTTL        = 600
	ticketTTL       = 60
	oidcMaxJSONBody = 1 << 20
)

func (a *Auth) provider(name string) (Provider, error) {
	for _, p := range Section.Of(a.d.Settings).Providers {
		if p.Name == name {
			return p, nil
		}
	}
	return Provider{}, apierr.NotFound("not_found", "unknown identity provider '%s'", name)
}

func callbackURL(external string, p Provider) string {
	return fmt.Sprintf("%s/v1/auth/oidc/%s/callback", external, p.Name)
}

func (a *Auth) providerClient(p Provider) *http.Client {
	if p.AllowPrivateNetworks {
		return a.privateHTTP
	}
	return a.HTTP
}

// endpoints are the provider's explicit URLs, completed from the issuer's
// discovery document unless all of them are set.
func (a *Auth) endpoints(ctx context.Context, p Provider) (authorize, token, userinfo string, err error) {
	authorize, token, userinfo = p.AuthorizationURL, p.TokenURL, p.UserinfoURL
	if authorize != "" && token != "" && userinfo != "" || p.Issuer == "" {
		return authorize, token, userinfo, nil
	}
	var discovered struct {
		Issuer        string `json:"issuer"`
		Authorization string `json:"authorization_endpoint"`
		Token         string `json:"token_endpoint"`
		Userinfo      string `json:"userinfo_endpoint"`
	}
	if err := getJSON(ctx, a.providerClient(p), strings.TrimRight(p.Issuer, "/")+"/.well-known/openid-configuration", "", &discovered); err != nil {
		return "", "", "", err
	}
	if strings.TrimRight(discovered.Issuer, "/") != strings.TrimRight(p.Issuer, "/") {
		return "", "", "", fmt.Errorf("OIDC discovery issuer %q does not match configured issuer %q", discovered.Issuer, p.Issuer)
	}
	issuer, err := url.Parse(p.Issuer)
	if err != nil {
		return "", "", "", err
	}
	for _, endpoint := range []struct{ explicit, discovered string }{
		{p.TokenURL, discovered.Token}, {p.UserinfoURL, discovered.Userinfo},
	} {
		if endpoint.explicit == "" {
			target, err := url.Parse(endpoint.discovered)
			if err != nil || !outbound.SameOrigin(issuer, target) {
				return "", "", "", errors.New("OIDC credential endpoints outside the issuer origin require explicit URLs")
			}
		}
	}
	authorize = cmp.Or(authorize, discovered.Authorization)
	token = cmp.Or(token, discovered.Token)
	userinfo = cmp.Or(userinfo, discovered.Userinfo)
	for name, raw := range map[string]string{"authorization_endpoint": authorize, "token_endpoint": token, "userinfo_endpoint": userinfo} {
		if raw == "" {
			continue
		}
		if err := validHTTPURL(raw); err != nil {
			return "", "", "", fmt.Errorf("OIDC %s: %w", name, err)
		}
	}
	return authorize, token, userinfo, nil
}

func getJSON(ctx context.Context, client *http.Client, target, bearer string, into any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return err
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("GET %s: %s", target, resp.Status)
	}
	decoder := json.NewDecoder(io.LimitReader(resp.Body, oidcMaxJSONBody))
	decoder.UseNumber()
	return decoder.Decode(into)
}

func (a *Auth) oauth(ctx context.Context, p Provider, external string) (*oauth2.Config, string, error) {
	authorize, token, userinfo, err := a.endpoints(ctx, p)
	if err != nil {
		return nil, "", err
	}
	return &oauth2.Config{
		ClientID:     p.ClientID,
		ClientSecret: string(p.ClientSecret),
		Endpoint:     oauth2.Endpoint{AuthURL: authorize, TokenURL: token, AuthStyle: oauth2.AuthStyleAutoDetect},
		RedirectURL:  callbackURL(external, p),
		Scopes:       p.Scopes,
	}, userinfo, nil
}

// FlowKind is the explicit purpose of an in-flight OIDC authorization flow.
type FlowKind string

const (
	FlowLogin   FlowKind = "login"
	FlowLink    FlowKind = "link"
	FlowConfirm FlowKind = "confirm"
)

type pending struct {
	Kind     FlowKind `json:"kind,omitempty"`
	Provider string   `json:"provider"`
	Verifier string   `json:"verifier"`
	Next     string   `json:"next"`
	// The account to link the identity to, when Kind == FlowLink.
	Link        string `json:"link,omitempty"`
	LinkSession string `json:"link_session,omitempty"`
	LinkVersion int64  `json:"link_version,omitempty"`
	// The session whose account proves again who it is, when Kind == FlowConfirm.
	Confirm *confirming `json:"confirm,omitempty"`
	// The browser that started it; see api.Flow.
	Browser string `json:"browser"`
}

func (f pending) kind() FlowKind {
	if f.Kind != "" {
		return f.Kind
	}
	// Rolling-upgrade fallback for pre-existing Valkey entries without Kind.
	switch {
	case f.Link != "":
		return FlowLink
	case f.Confirm != nil:
		return FlowConfirm
	default:
		return FlowLogin
	}
}

// confirming is a session whose account proves again who it is.
type confirming struct {
	User    string `json:"user"`
	Session string `json:"session"`
}

// authorizationURL starts a flow, a sign-in or what else it says, in the
// browser that is to be sent the cookie returned with it.
func (a *Auth) authorizationURL(ctx context.Context, p Provider, flow pending) (string, http.Cookie, error) {
	external, err := platform.RequireExternalURL(a.d.Settings)
	if err != nil {
		return "", http.Cookie{}, err
	}
	cfg, _, err := a.oauth(ctx, p, external)
	if err != nil {
		return "", http.Cookie{}, err
	}
	cookie, bound := api.Flow(external, stateTTL*time.Second)
	state, verifier := security.Token(24), security.Token(48)
	flow.Next, _, _ = strings.Cut(flow.Next, "#")
	flow.Kind, flow.Provider, flow.Verifier, flow.Browser = flow.kind(), p.Name, verifier, bound
	saved, _ := json.Marshal(flow)
	client := a.d.Bus.Client
	if err := client.Do(ctx, client.B().Set().Key(a.d.Bus.Key("oidc", "state", state)).Value(string(saved)).
		ExSeconds(stateTTL).Build()).Error(); err != nil {
		return "", http.Cookie{}, err
	}
	options := []oauth2.AuthCodeOption{oauth2.S256ChallengeOption(verifier)}
	if flow.kind() == FlowConfirm {
		// Asked again, not answered from the provider's own session.
		options = append(options, oauth2.SetAuthURLParam("prompt", "login"), oauth2.SetAuthURLParam("max_age", "0"))
	}
	return cfg.AuthCodeURL(state, options...), cookie, nil
}

// pick returns the first value at a JSONPath; a bare path is relative to the root.
func pick(document any, path string) (any, error) {
	if !strings.HasPrefix(path, "$") {
		path = "$." + path
	}
	parsed, err := jsonpath.Parse(path)
	if err != nil {
		return nil, err
	}
	found := parsed.Select(document)
	if len(found) == 0 {
		return nil, nil
	}
	return found[0], nil
}

// truthy follows Python's truthiness, which the provider paths were written against.
func truthy(v any) bool {
	switch value := v.(type) {
	case nil:
		return false
	case string:
		return value != ""
	case bool:
		return value
	case json.Number:
		f, err := value.Float64()
		return err != nil || f != 0
	case map[string]any:
		return len(value) > 0
	case []any:
		return len(value) > 0
	}
	return true
}

func claimText(v any) string {
	switch value := v.(type) {
	case nil:
		return ""
	case string:
		return value
	case json.Number:
		return value.String()
	}
	raw, _ := json.Marshal(v)
	return string(raw)
}

func (a *Auth) userinfo(ctx context.Context, p Provider, code, verifier string) (map[string]any, error) {
	external, err := platform.RequireExternalURL(a.d.Settings)
	if err != nil {
		return nil, err
	}
	cfg, userinfoURL, err := a.oauth(ctx, p, external)
	if err != nil {
		return nil, err
	}
	client := a.providerClient(p)
	token, err := cfg.Exchange(context.WithValue(ctx, oauth2.HTTPClient, client), code, oauth2.VerifierOption(verifier))
	if err != nil {
		return nil, err
	}
	var info any
	if err := getJSON(ctx, client, userinfoURL, token.AccessToken, &info); err != nil {
		return nil, err
	}
	document, err := pick(info, p.UserinfoPath)
	if err != nil {
		return nil, err
	}
	found, ok := document.(map[string]any)
	if !ok {
		return nil, apierr.Forbidden("oidc_no_user", "the identity provider returned no user")
	}
	return found, nil
}

// takeFlow redeems and verifies the single-use OIDC flow state bound to this browser.
func (a *Auth) takeFlow(ctx context.Context, p Provider, state, browser string) (pending, error) {
	if state == "" {
		return pending{}, apierr.Forbidden("oidc_state", "the sign-in attempt expired, try again")
	}
	saved, err := a.take(ctx, a.d.Bus.Key("oidc", "state", state))
	if err != nil {
		return pending{}, err
	}
	if saved == "" {
		return pending{}, apierr.Forbidden("oidc_state", "the sign-in attempt expired, try again")
	}
	var flow pending
	if err := json.Unmarshal([]byte(saved), &flow); err != nil {
		return pending{}, err
	}
	if flow.Provider != p.Name {
		return pending{}, apierr.Forbidden("oidc_state", "the sign-in was started with another provider, try again")
	}
	if !api.Bound(browser, flow.Browser) {
		return pending{}, apierr.Forbidden("oidc_state", "the sign-in was started in another browser, try again")
	}
	return flow, nil
}

func (a *Auth) resolveIdentity(ctx context.Context, tx *db.Tx, p Provider, info map[string]any, flow pending) (store.User, error) {
	if !matches(p.UserFilter, normalize(info)) {
		return store.User{}, apierr.Forbidden("oidc_filtered", "this account is not allowed to sign in")
	}

	paths := map[string]any{}
	for name, path := range map[string]string{
		"username": p.UsernamePath, "subject": p.SubjectPath, "email": p.EmailPath, "display_name": p.DisplayNamePath,
	} {
		value, err := pick(info, path)
		if err != nil {
			return store.User{}, err
		}
		paths[name] = value
	}
	username := paths["username"]
	subject := paths["subject"]
	if !truthy(subject) {
		subject = username
	}
	if !truthy(subject) || !truthy(username) {
		return store.User{}, apierr.Forbidden("oidc_no_user", "the identity provider returned no username")
	}

	q := store.New(tx)
	switch flow.kind() {
	case FlowLink:
		return a.link(ctx, tx, p, claimText(subject), flow)
	case FlowConfirm:
		userID, err := q.GetIdentity(ctx, store.GetIdentityParams{Provider: p.Name, Subject: claimText(subject)})
		if db.IsNotFound(err) || err == nil && (flow.Confirm == nil || userID.String() != flow.Confirm.User) {
			return store.User{}, apierr.Forbidden("reauth_mismatch", "the identity is not one of this account")
		}
		if err != nil {
			return store.User{}, err
		}
		return activeUser(ctx, tx, userID.String())
	}
	// An identity is its provider's alone: it signs in to the account it is
	// linked to, or to one made for it, never to one found by its name. Its
	// first sign-ins wait on each other, so that one account is made.
	var u store.User
	identity := store.GetIdentityParams{Provider: p.Name, Subject: claimText(subject)}
	if err := q.LockIdentity(ctx, store.LockIdentityParams(identity)); err != nil {
		return store.User{}, err
	}
	userID, err := q.GetIdentity(ctx, identity)
	switch {
	case err == nil:
		if u, err = user.Get(ctx, tx, userID, false); err != nil {
			return store.User{}, err
		}
	case db.IsNotFound(err) && !p.AutoCreate:
		return store.User{}, apierr.Forbidden("oidc_no_account", "no account is linked to this identity")
	case db.IsNotFound(err):
		in := user.UserCreate{Roles: p.DefaultRoles, Source: "oidc:" + p.Name}
		if email := paths["email"]; truthy(email) {
			in.Email = api.Some(claimText(email))
		}
		in.DisplayName = text.Clip(claimText(paths["display_name"]), 128)
		if u, err = a.made(ctx, tx, in, claimText(username), p.Name); err != nil {
			return store.User{}, err
		}
		if err := q.CreateIdentity(ctx, store.CreateIdentityParams{
			Provider: p.Name, Subject: identity.Subject, UserID: u.ID,
		}); err != nil {
			return store.User{}, err
		}
	default:
		return store.User{}, err
	}
	if u.Status != "active" {
		return store.User{}, apierr.Forbidden("account_inactive", "account is not active")
	}
	return u, nil
}

// made makes the account of an identity's first sign-in, named as its
// provider calls the person if that name is free: or else after the
// provider, then numbered, as a name taken here may be anyone's.
func (a *Auth) made(ctx context.Context, tx *db.Tx, in user.UserCreate, name, provider string) (store.User, error) {
	name = strings.Trim(usernameUnsafe.ReplaceAllString(name, "-"), "-._@")
	for n := range 100 {
		in.Username = name
		switch {
		case n == 1:
			in.Username = name + "@" + provider
		case n > 1:
			in.Username = fmt.Sprintf("%s@%s-%d", name, provider, n)
		}
		in.Username = text.Clip(in.Username, 64)
		if err := user.Validate(in); err != nil {
			continue
		}
		u, err := a.users.Create(ctx, tx, nil, in)
		if taken, ok := errors.AsType[*apierr.Error](err); ok && taken.Code == "username_taken" {
			continue
		}
		return u, err
	}
	return store.User{}, apierr.Conflict("username_taken", "no free username for %q", name)
}

// usernameUnsafe is what a username may not hold.
var usernameUnsafe = regexp.MustCompile(`[^A-Za-z0-9._@-]+`)

// link attaches an identity to the account that asked for it.
func (a *Auth) link(ctx context.Context, tx *db.Tx, p Provider, subject string, flow pending) (store.User, error) {
	id, err := uuid.Parse(flow.Link)
	if err != nil || flow.LinkSession == "" {
		return store.User{}, invalidToken
	}
	q := store.New(tx)
	if err := q.LockIdentity(ctx, store.LockIdentityParams{Provider: p.Name, Subject: subject}); err != nil {
		return store.User{}, err
	}
	u, err := q.LockUser(ctx, id)
	if db.IsNotFound(err) || err == nil && (u.Status != "active" || u.CredentialsVersion != flow.LinkVersion) {
		return store.User{}, invalidToken
	}
	if err != nil {
		return u, err
	}
	active, err := a.users.Sessions().Verify(ctx, id, flow.LinkSession, u.CredentialsVersion, &flow.LinkVersion, false)
	if err != nil {
		return u, err
	}
	if !active {
		return store.User{}, invalidToken
	}
	owner, err := q.GetIdentity(ctx, store.GetIdentityParams{Provider: p.Name, Subject: subject})
	switch {
	case err == nil && owner == u.ID:
		return u, nil
	case err == nil:
		return u, apierr.Conflict("oidc_identity_taken", "this identity belongs to another account")
	case !db.IsNotFound(err):
		return u, err
	}
	err = tx.Nested(ctx, func(tx *db.Tx) error {
		return store.New(tx).CreateIdentity(ctx, store.CreateIdentityParams{Provider: p.Name, Subject: subject, UserID: u.ID})
	})
	if pg, ok := errors.AsType[*pgconn.PgError](err); ok && db.IsUniqueViolation(err) {
		switch pg.ConstraintName {
		case "uq_user_identities_user_provider":
			return u, apierr.Conflict("oidc_already_linked", "the account is already linked to another identity of this provider")
		case "pk_user_identities":
			return u, apierr.Conflict("oidc_identity_taken", "this identity belongs to another account")
		}
	}
	if err != nil {
		return u, err
	}
	actor, err := user.Principal(ctx, tx, u)
	if err != nil {
		return u, err
	}
	return u, a.d.Audit.Record(ctx, tx, actor, "user.identity_link", u.ID.String(), audit.Detail{"provider": p.Name})
}

func errorRedirect(ui string, flow pending, code string) string {
	switch flow.kind() {
	case FlowLink:
		return ui + "/profile?" + url.Values{"tab": {"security"}, "error": {code}}.Encode()
	case FlowConfirm:
		return appendError(ui, flow.Next, code)
	default:
		return ui + "/login?" + url.Values{"error": {code}}.Encode()
	}
}

func appendError(ui, next, code string) string {
	if !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") {
		next = "/"
	}
	parsed, err := url.Parse(next)
	if err != nil || parsed.Scheme != "" || parsed.Host != "" {
		return ui + "/?" + url.Values{"error": {code}}.Encode()
	}
	q := parsed.Query()
	q.Set("error", code)
	parsed.RawQuery = q.Encode()
	return ui + parsed.RequestURI()
}

func (a *Auth) callback(ctx context.Context, r *api.Request, in *struct {
	Name    string `path:"name"`
	Code    string `query:"code"`
	State   string `query:"state"`
	Error   string `query:"error"`
	Browser string `cookie:"idekube_flow"`
},
) (*redirect, error) {
	ui, err := platform.RequireExternalURL(a.d.Settings)
	if err != nil {
		return nil, err
	}
	location, flow, err := a.complete(ctx, r.Tx, ui, in.Name, in.Code, in.State, in.Error, in.Browser)
	if err != nil {
		code := "oidc_failed"
		if apiErr, ok := errors.AsType[*apierr.Error](err); ok {
			code = apiErr.Code
		}
		slog.WarnContext(ctx, "sign-in failed", "logger", "auth", "provider", in.Name, "code", code)
		location = errorRedirect(ui, flow, code)
	}
	return &redirect{Status: http.StatusTemporaryRedirect, Location: location}, nil
}

func (a *Auth) complete(ctx context.Context, tx *db.Tx, ui, name, code, state, upstreamError, browser string) (string, pending, error) {
	p, err := a.provider(name)
	if err != nil {
		return "", pending{}, err
	}
	if upstreamError != "" || code == "" {
		// Redeem the browser-bound flow if present so signed-in link/re-auth cancellations
		// return to the originating page instead of /login.
		var flow pending
		if state != "" {
			if verified, flowErr := a.takeFlow(ctx, p, state, browser); flowErr == nil {
				flow = verified
			}
		}
		return "", flow, apierr.BadRequest("oidc_denied", "%s", cmp.Or(upstreamError, "missing code"))
	}
	flow, err := a.takeFlow(ctx, p, state, browser)
	if err != nil {
		return "", flow, err
	}
	info, err := a.userinfo(ctx, p, code, flow.Verifier)
	if err != nil {
		return "", flow, err
	}

	var location string
	err = tx.Nested(ctx, func(tx *db.Tx) error {
		u, err := a.resolveIdentity(ctx, tx, p, info, flow)
		if err != nil {
			return err
		}
		location, err = a.finishFlow(ctx, tx, ui, name, u, flow)
		return err
	})
	return location, flow, err
}

func (a *Auth) finishFlow(ctx context.Context, tx *db.Tx, ui, name string, u store.User, flow pending) (string, error) {
	switch flow.kind() {
	case FlowLink:
		return ui + "/profile?" + url.Values{"linked": {name}}.Encode(), nil
	case FlowConfirm:
		active, err := a.users.Sessions().Verify(ctx, u.ID, flow.Confirm.Session, u.CredentialsVersion, nil, true)
		if err != nil {
			return "", err
		}
		if !active {
			return "", apierr.Unauthorized("invalid_token", "invalid or expired token")
		}
		_, err = a.confirm(ctx, tx, u, flow.Confirm.Session, "sso:"+name)
		return ui + flow.Next, err
	}
	ticket, err := a.signIn(ctx, tx, u, name)
	if err != nil {
		return "", err
	}
	return ui + "/login/callback?" + url.Values{"ticket": {ticket}, "next": {flow.Next}}.Encode(), nil
}

// signIn records that someone signed in with method, a provider of theirs,
// and returns the ticket the UI trades for their tokens within a minute, at
// /login/callback?ticket=.
func (a *Auth) signIn(ctx context.Context, tx *db.Tx, u store.User, method string) (string, error) {
	if err := a.recordSignIn(ctx, tx, u, method); err != nil {
		return "", err
	}
	ticket := security.Token(32)
	client := a.d.Bus.Client
	err := client.Do(ctx, client.B().Set().Key(a.d.Bus.Key("oidc", "ticket", ticket)).Value(u.ID.String()+" "+method).
		ExSeconds(ticketTTL).Build()).Error()
	return ticket, err
}
