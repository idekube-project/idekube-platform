package auth

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/valkey-io/valkey-go"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/audit"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/modules/user"
	"github.com/idekube-project/idekube-platform/backend/modules/user/store"
)

// A session's account confirms who it is again before it makes another way
// in, e.g. an API token or an SSH key: with its password, a second factor,
// or, without either, its identity provider asked to sign it in anew. The
// session then counts as confirmed for user.ConfirmedFor.

type ConfirmOptions struct {
	Methods []string `json:"methods" doc:"password, totp, recovery and webauthn as the account has them, and sso:<provider> for each provider it is linked to."`
	// Until when the session counts as confirmed; null when it does not.
	Until *time.Time `json:"until" doc:"Until when the session counts as confirmed; null when it does not."`
}

type Confirmation struct {
	Method     string         `json:"method" enum:"password,totp,recovery,webauthn"`
	Password   string         `json:"password,omitempty" required:"false"`
	Code       string         `json:"code,omitempty" required:"false"`
	Credential map[string]any `json:"credential,omitempty" required:"false" doc:"The PublicKeyCredential from navigator.credentials.get, as JSON, after asking for the options."`
}

type Confirmed struct {
	Until time.Time `json:"until"`
}

type ConfirmSSO struct {
	Provider string `json:"provider"`
	Next     string `json:"next" pattern:"^/([^/].*)?$" doc:"Where the provider sends the browser back to, a path of the UI." patternDescription:"a path of the UI"`
}

// confirmer is the account of the actor's session, which alone confirms.
func confirmer(ctx context.Context, tx *db.Tx, actor *authz.Principal) (store.User, error) {
	if actor.Impersonator != nil {
		return store.User{}, apierr.Forbidden("impersonating", "only %s may do this, not someone acting as them", actor.Username)
	}
	if actor.Session == "" {
		return store.User{}, apierr.Forbidden("reauth_required", "sign in to do this; an API token cannot")
	}
	return user.Get(ctx, tx, actor.ID, false)
}

func (a *Auth) confirmOptions(ctx context.Context, tx *db.Tx, actor *authz.Principal) (ConfirmOptions, error) {
	out := ConfirmOptions{Methods: []string{}}
	u, err := confirmer(ctx, tx, actor)
	if err != nil {
		return out, err
	}
	if u.PasswordHash != nil {
		out.Methods = append(out.Methods, "password")
	}
	mfa, err := user.MFAOf(ctx, tx, u)
	if err != nil {
		return out, err
	}
	for method, has := range map[string]bool{"totp": mfa.TOTP, "webauthn": mfa.WebAuthn > 0, "recovery": mfa.RecoveryCodes > 0} {
		if has {
			out.Methods = append(out.Methods, method)
		}
	}
	linked, err := store.New(tx).ListIdentities(ctx, u.ID)
	if err != nil {
		return out, err
	}
	for _, identity := range linked {
		if _, err := a.provider(identity.Provider); err == nil {
			out.Methods = append(out.Methods, "sso:"+identity.Provider)
		}
	}
	until, err := a.users.Sessions().ConfirmedUntil(ctx, actor.Session)
	if !until.IsZero() {
		out.Until = &until
	}
	return out, err
}

func (a *Auth) webauthnConfirmKey(session string) string {
	return a.d.Bus.Key("sessions", "confirming", session)
}

// confirmWith checks what the account gave to confirm who it is.
func (a *Auth) confirmWith(ctx context.Context, tx *db.Tx, actor *authz.Principal, in Confirmation) (Confirmed, error) {
	u, err := confirmer(ctx, tx, actor)
	if err != nil {
		return Confirmed{}, err
	}
	switch in.Method {
	case "password":
		if u.PasswordHash == nil {
			return Confirmed{}, apierr.Invalid("the account has no password")
		}
		err = a.reauth(ctx, actor, u, in.Password)
	case "totp", "recovery":
		err = a.code(ctx, tx, u, in.Method, in.Code)
	case "webauthn":
		err = a.webauthnConfirm(ctx, tx, actor.Session, u, in.Credential)
	}
	if err != nil {
		return Confirmed{}, err
	}
	until, err := a.confirm(ctx, tx, u, actor.Session, in.Method)
	return Confirmed{Until: until}, err
}

// confirm records that a session's account confirmed who it is.
func (a *Auth) confirm(ctx context.Context, tx *db.Tx, u store.User, session, method string) (time.Time, error) {
	until, err := a.users.Sessions().Confirm(ctx, session)
	if err != nil {
		return until, err
	}
	return until, a.d.Audit.Record(ctx, tx, &authz.Principal{ID: u.ID, Username: u.Username}, "auth.confirm",
		u.ID.String(), audit.Detail{"method": method})
}

func (a *Auth) webauthnOptions(ctx context.Context, tx *db.Tx, actor *authz.Principal) (map[string]any, error) {
	u, err := confirmer(ctx, tx, actor)
	if err != nil {
		return nil, err
	}
	rp, err := a.relyingParty()
	if err != nil {
		return nil, err
	}
	k, err := holder(ctx, tx, u, false)
	if err != nil {
		return nil, err
	}
	assertion, session, err := rp.BeginLogin(k)
	if err != nil {
		return nil, apierr.BadRequest("webauthn_unavailable", "%s", err.Error())
	}
	raw, _ := json.Marshal(session)
	c := a.d.Bus.Client
	if err := c.Do(ctx, c.B().Set().Key(a.webauthnConfirmKey(actor.Session)).Value(string(raw)).
		Ex(challengeTTL).Build()).Error(); err != nil {
		return nil, err
	}
	return asMap(assertion)
}

func (a *Auth) webauthnConfirm(ctx context.Context, tx *db.Tx, session string, u store.User, credential map[string]any) error {
	raw, err := a.take(ctx, a.webauthnConfirmKey(session))
	if valkey.IsValkeyNil(err) || err == nil && raw == "" {
		return apierr.BadRequest("webauthn_not_started", "ask for the WebAuthn options first")
	}
	if err != nil {
		return err
	}
	var started webauthn.SessionData
	if err := json.Unmarshal([]byte(raw), &started); err != nil {
		return err
	}
	rp, err := a.relyingParty()
	if err != nil {
		return err
	}
	k, err := holder(ctx, tx, u, true)
	if err != nil {
		return err
	}
	body, _ := json.Marshal(credential)
	parsed, err := protocol.ParseCredentialRequestResponseBytes(body)
	if err != nil {
		return a.failed(ctx, tx, u, "webauthn")
	}
	cred, err := rp.ValidateLogin(k, started, parsed)
	if err != nil || cred.Authenticator.CloneWarning {
		return a.failed(ctx, tx, u, "webauthn")
	}
	stored, _ := json.Marshal(cred)
	return store.New(tx).UpdateWebAuthnCredential(ctx, store.UpdateWebAuthnCredentialParams{ID: cred.ID, Credential: stored})
}

func (a *Auth) confirmRoutes(r *api.API) {
	op := func(method, path, id string) api.Op { return api.Operation(method, path, id, "auth") }

	api.Register(r, op(http.MethodGet, "/v1/auth/confirm", "get_confirmation"), api.Authenticated,
		func(ctx context.Context, req *api.Request, _ *struct{}) (*api.Body[ConfirmOptions], error) {
			options, err := a.confirmOptions(ctx, req.Tx, req.Actor)
			return api.Reply(options), err
		})

	confirm := op(http.MethodPost, "/v1/auth/confirm", "confirm")
	confirm.Description = "Confirm who the caller is again, so that for a while the session may make another way in, e.g. an API token."
	api.Register(r, confirm, api.Personal,
		func(ctx context.Context, req *api.Request, in *struct{ Body Confirmation }) (*api.Body[Confirmed], error) {
			done, err := a.confirmWith(ctx, req.Tx, req.Actor, in.Body)
			return api.Reply(done), err
		})

	api.Register(r, op(http.MethodPost, "/v1/auth/confirm/webauthn", "start_webauthn_confirmation"), api.Personal,
		func(ctx context.Context, req *api.Request, _ *struct{}) (*api.Body[map[string]any], error) {
			options, err := a.webauthnOptions(ctx, req.Tx, req.Actor)
			return api.Reply(options), err
		})

	sso := op(http.MethodPost, "/v1/auth/confirm/sso", "start_sso_confirmation")
	sso.Description = "Start confirming through an identity provider linked to the caller, which is asked to sign them in anew and sends the browser back to next."
	api.Register(r, sso, api.Personal,
		func(ctx context.Context, req *api.Request, in *struct{ Body ConfirmSSO }) (*linking, error) {
			if req.Actor.Session == "" {
				return nil, apierr.Forbidden("reauth_required", "sign in to do this; an API token cannot")
			}
			p, err := a.provider(in.Body.Provider)
			if err != nil {
				return nil, err
			}
			if strings.HasPrefix(in.Body.Next, "//") {
				return nil, apierr.Invalid("next is a path of the UI")
			}
			location, cookie, err := a.authorizationURL(ctx, p, pending{
				Kind: FlowConfirm, Next: in.Body.Next, Confirm: &confirming{User: req.Actor.ID.String(), Session: req.Actor.Session},
			})
			return &linking{SetCookie: cookie, Body: LinkStart{URL: location}}, err
		})
}
