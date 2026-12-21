package auth

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/google/uuid"
	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"
	"github.com/valkey-io/valkey-go"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/audit"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/platform"
	"github.com/idekube-project/idekube-platform/backend/core/security"
	"github.com/idekube-project/idekube-platform/backend/modules/user"
	"github.com/idekube-project/idekube-platform/backend/modules/user/store"
)

// A password sign-in of an account with a second factor stops half-way: it
// yields a short-lived ticket, which a TOTP code, a recovery code or a
// WebAuthn assertion completes. A ticket allows a few attempts only.
// Sign-ins through an identity provider rely on the provider's own factors.

const (
	challengeTTL  = 5 * time.Minute
	enrollTTL     = 10 * time.Minute
	maxAttempts   = 5
	recoveryCount = 10
)

type MFAChallenge struct {
	Ticket  string   `json:"ticket"`
	Methods []string `json:"methods" enum:"totp,webauthn,recovery"`
}

// LoginResult carries tokens, or the challenge to answer first.
type LoginResult struct {
	Tokens *Tokens       `json:"tokens" doc:"Null while a second factor is required."`
	MFA    *MFAChallenge `json:"mfa" doc:"Set when a second factor is required."`
}

type MFAVerify struct {
	Ticket string `json:"ticket"`
	Method string `json:"method" enum:"totp,recovery"`
	Code   string `json:"code" maxLength:"64"`
}

type WebAuthnTicket struct {
	Ticket string `json:"ticket"`
}

type WebAuthnAssertion struct {
	Ticket     string         `json:"ticket"`
	Credential map[string]any `json:"credential" doc:"The PublicKeyCredential from navigator.credentials.get, as JSON."`
}

func (a *Auth) challengeKey(ticket string) string { return a.d.Bus.Key("mfa", "ticket", ticket) }

func (a *Auth) challenge(ctx context.Context, u store.User, mfa user.MFA) (*MFAChallenge, error) {
	ticket := security.Token(24)
	c := a.d.Bus.Client
	for _, r := range c.DoMulti(ctx,
		c.B().Hset().Key(a.challengeKey(ticket)).FieldValue().FieldValue("user", u.ID.String()).FieldValue("attempts", "0").Build(),
		c.B().Expire().Key(a.challengeKey(ticket)).Seconds(int64(challengeTTL.Seconds())).Build(),
	) {
		if r.Error() != nil {
			return nil, r.Error()
		}
	}
	methods := []string{}
	if mfa.TOTP {
		methods = append(methods, "totp")
	}
	if mfa.WebAuthn > 0 {
		methods = append(methods, "webauthn")
	}
	if mfa.RecoveryCodes > 0 {
		methods = append(methods, "recovery")
	}
	return &MFAChallenge{Ticket: ticket, Methods: methods}, nil
}

var (
	expired = apierr.Unauthorized("mfa_expired", "the sign-in expired or had too many attempts; sign in again")

	// mfaAttempt increments attempts only on a live, expiring ticket so an
	// expired key can never be recreated without a TTL.
	mfaAttempt = valkey.NewLuaScript(`
local pttl = redis.call('PTTL', KEYS[1])
if pttl <= 0 then
  if pttl == -1 then redis.call('DEL', KEYS[1]) end
  return false
end
local tries = redis.call('HINCRBY', KEYS[1], 'attempts', 1)
local id = redis.call('HGET', KEYS[1], 'user')
if not id or tries > tonumber(ARGV[1]) then
  redis.call('DEL', KEYS[1])
  return false
end
return id
`)

	// mfaPeek returns the user ID for a live, expiring ticket without burning an
	// attempt (used when starting a WebAuthn assertion challenge).
	mfaPeek = valkey.NewLuaScript(`
local pttl = redis.call('PTTL', KEYS[1])
if pttl <= 0 then
  if pttl == -1 then redis.call('DEL', KEYS[1]) end
  return false
end
local id = redis.call('HGET', KEYS[1], 'user')
if not id then
  return false
end
return id
`)

	// mfaSetWebAuthn stores WebAuthn challenge state only while the ticket is
	// still live with a TTL.
	mfaSetWebAuthn = valkey.NewLuaScript(`
local pttl = redis.call('PTTL', KEYS[1])
if pttl <= 0 then
  if pttl == -1 then redis.call('DEL', KEYS[1]) end
  return 0
end
redis.call('HSET', KEYS[1], 'webauthn', ARGV[1])
return 1
`)

	// mfaTakeWebAuthn atomically reads and consumes the single-use WebAuthn
	// challenge from a live ticket so a challenge cannot be verified twice.
	mfaTakeWebAuthn = valkey.NewLuaScript(`
local pttl = redis.call('PTTL', KEYS[1])
if pttl <= 0 then
  if pttl == -1 then redis.call('DEL', KEYS[1]) end
  return false
end
local raw = redis.call('HGET', KEYS[1], 'webauthn')
if not raw then
  return false
end
redis.call('HDEL', KEYS[1], 'webauthn')
return raw
`)
)

// peekTicket returns the ticket's active account without incrementing attempts.
func (a *Auth) peekTicket(ctx context.Context, tx *db.Tx, ticket string) (store.User, error) {
	id, err := mfaPeek.Exec(ctx, a.d.Bus.Client, []string{a.challengeKey(ticket)}, nil).ToString()
	if valkey.IsValkeyNil(err) {
		return store.User{}, expired
	}
	if err != nil {
		return store.User{}, err
	}
	u, err := activeUser(ctx, tx, id)
	if errors.Is(err, invalidToken) {
		return store.User{}, expired
	}
	return u, err
}

// attempt counts one try against a ticket and returns its account. Counting
// happens before checking, so concurrent guesses share the same budget.
func (a *Auth) attempt(ctx context.Context, tx *db.Tx, ticket string) (store.User, error) {
	id, err := mfaAttempt.Exec(ctx, a.d.Bus.Client, []string{a.challengeKey(ticket)}, []string{strconv.Itoa(maxAttempts)}).ToString()
	if valkey.IsValkeyNil(err) {
		return store.User{}, expired
	}
	if err != nil {
		return store.User{}, err
	}
	u, err := activeUser(ctx, tx, id)
	if errors.Is(err, invalidToken) {
		return store.User{}, expired
	}
	return u, err
}

// passed completes a challenge: the ticket is spent and the account signed in.
func (a *Auth) passed(ctx context.Context, tx *db.Tx, ticket string, u store.User, method string) (Tokens, error) {
	c := a.d.Bus.Client
	deleted, err := c.Do(ctx, c.B().Del().Key(a.challengeKey(ticket)).Build()).AsInt64()
	if err != nil {
		return Tokens{}, err
	}
	if deleted == 0 {
		return Tokens{}, expired
	}
	// Signed in completely: the account's guesses are given back.
	if err := a.d.Guard.Forgive(ctx, u.Username); err != nil {
		return Tokens{}, err
	}
	return a.signedIn(ctx, tx, u, "password+"+method)
}

func (a *Auth) failed(ctx context.Context, tx *db.Tx, u store.User, method string) error {
	// Recorded on its own, the request failing: its transaction, which only
	// read, ends first, so that it holds no connection while another is
	// taken for the record.
	tx.Rollback(ctx)
	if err := db.In(ctx, a.d.Pool, func(tx *db.Tx) error {
		return a.d.Audit.Record(ctx, tx, nil, "auth.mfa_failed", u.ID.String(), audit.Detail{"username": u.Username, "method": method})
	}); err != nil {
		return err
	}
	return apierr.Unauthorized("mfa_invalid", "the code is not valid")
}

func (a *Auth) totpSecret(u store.User) (string, error) {
	if u.TotpSecret == nil {
		return "", nil
	}
	secret, err := a.d.Signer.Open(u.TotpSecret)
	return string(secret), err
}

// validTOTP checks a code and refuses to accept the same code twice.
func (a *Auth) validTOTP(ctx context.Context, userID uuid.UUID, secret, code string) (bool, error) {
	code = strings.ReplaceAll(code, " ", "")
	ok, err := totp.ValidateCustom(code, secret, time.Now(), totp.ValidateOpts{
		Period: 30, Skew: 1, Digits: otp.DigitsSix, Algorithm: otp.AlgorithmSHA1,
	})
	if errors.Is(err, otp.ErrValidateInputInvalidLength) {
		return false, nil
	}
	if err != nil || !ok {
		return false, err
	}
	c := a.d.Bus.Client
	err = c.Do(ctx, c.B().Set().Key(a.d.Bus.Key("mfa", "used", userID.String(), code)).Value("1").Nx().ExSeconds(120).Build()).Error()
	if valkey.IsValkeyNil(err) {
		return false, nil
	}
	return err == nil, err
}

func normalizeRecovery(code string) string {
	return strings.ToLower(strings.NewReplacer("-", "", " ", "").Replace(code))
}

// newRecoveryCodes replaces an account's recovery codes and returns them once.
func newRecoveryCodes(ctx context.Context, tx *db.Tx, userID uuid.UUID) ([]string, error) {
	const alphabet = "abcdefghjkmnpqrstuvwxyz23456789"
	codes, hashes := make([]string, recoveryCount), make([][]byte, recoveryCount)
	for i := range codes {
		raw := security.RandomBytes(10)
		var b strings.Builder
		for j, x := range raw {
			if j == 5 {
				b.WriteByte('-')
			}
			b.WriteByte(alphabet[int(x)%len(alphabet)])
		}
		codes[i] = b.String()
		hashes[i] = security.Digest(normalizeRecovery(codes[i]))
	}
	return codes, store.New(tx).ReplaceRecoveryCodes(ctx, store.ReplaceRecoveryCodesParams{UserID: userID, Hashes: hashes})
}

// relyingParty is this installation as WebAuthn sees it: its external URL.
func (a *Auth) relyingParty() (*webauthn.WebAuthn, error) {
	external, err := platform.RequireExternalURL(a.d.Settings)
	if err != nil {
		return nil, err
	}
	parsed, err := url.Parse(external)
	if err != nil {
		return nil, err
	}
	return webauthn.New(&webauthn.Config{
		RPID: parsed.Hostname(), RPDisplayName: platform.Section.Of(a.d.Settings).SiteName, RPOrigins: []string{external},
	})
}

type keyHolder struct {
	u     store.User
	creds []webauthn.Credential
}

func (k keyHolder) WebAuthnID() []byte                         { return k.u.ID[:] }
func (k keyHolder) WebAuthnName() string                       { return k.u.Username }
func (k keyHolder) WebAuthnDisplayName() string                { return cmp.Or(k.u.DisplayName, k.u.Username) }
func (k keyHolder) WebAuthnCredentials() []webauthn.Credential { return k.creds }

// holder reads the account's keys; to verify an assertion, locked, so that
// the sign counts it records only go up.
func holder(ctx context.Context, tx db.DBTX, u store.User, verify bool) (keyHolder, error) {
	list := store.New(tx).ListWebAuthn
	if verify {
		list = store.New(tx).LockWebAuthn
	}
	rows, err := list(ctx, u.ID)
	if err != nil {
		return keyHolder{}, err
	}
	k := keyHolder{u: u}
	for _, row := range rows {
		var cred webauthn.Credential
		if err := json.Unmarshal(row.Credential, &cred); err != nil {
			return keyHolder{}, err
		}
		k.creds = append(k.creds, cred)
	}
	return k, nil
}

// asMap passes WebAuthn options to the browser as they are, untyped.
func asMap(v any) (map[string]any, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	out := map[string]any{}
	return out, json.Unmarshal(raw, &out)
}

func (a *Auth) webauthnLogin(ctx context.Context, tx *db.Tx, ticket string) (map[string]any, error) {
	u, err := a.peekTicket(ctx, tx, ticket)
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
	ok, err := mfaSetWebAuthn.Exec(ctx, a.d.Bus.Client, []string{a.challengeKey(ticket)}, []string{string(raw)}).AsInt64()
	if err != nil {
		return nil, err
	}
	if ok == 0 {
		return nil, expired
	}
	return asMap(assertion)
}

func (a *Auth) webauthnVerify(ctx context.Context, tx *db.Tx, in WebAuthnAssertion) (Tokens, error) {
	u, err := a.attempt(ctx, tx, in.Ticket)
	if err != nil {
		return Tokens{}, err
	}
	raw, err := mfaTakeWebAuthn.Exec(ctx, a.d.Bus.Client, []string{a.challengeKey(in.Ticket)}, nil).ToString()
	if valkey.IsValkeyNil(err) {
		return Tokens{}, apierr.BadRequest("webauthn_not_started", "ask for the WebAuthn options first")
	}
	if err != nil {
		return Tokens{}, err
	}
	var session webauthn.SessionData
	if err := json.Unmarshal([]byte(raw), &session); err != nil {
		return Tokens{}, err
	}
	rp, err := a.relyingParty()
	if err != nil {
		return Tokens{}, err
	}
	k, err := holder(ctx, tx, u, true)
	if err != nil {
		return Tokens{}, err
	}
	body, _ := json.Marshal(in.Credential)
	parsed, err := protocol.ParseCredentialRequestResponseBytes(body)
	if err != nil {
		return Tokens{}, a.failed(ctx, tx, u, "webauthn")
	}
	cred, err := rp.ValidateLogin(k, session, parsed)
	if err != nil || cred.Authenticator.CloneWarning {
		return Tokens{}, a.failed(ctx, tx, u, "webauthn")
	}
	stored, _ := json.Marshal(cred)
	if err := store.New(tx).UpdateWebAuthnCredential(ctx, store.UpdateWebAuthnCredentialParams{ID: cred.ID, Credential: stored}); err != nil {
		return Tokens{}, err
	}
	return a.passed(ctx, tx, in.Ticket, u, "webauthn")
}

// verify checks a code. Codes are guessed like passwords: each try takes
// one of the account's guesses, across tickets.
func (a *Auth) verify(ctx context.Context, tx *db.Tx, in MFAVerify) (Tokens, error) {
	u, err := a.attempt(ctx, tx, in.Ticket)
	if err != nil {
		return Tokens{}, err
	}
	if err := a.code(ctx, tx, u, in.Method, in.Code); err != nil {
		return Tokens{}, err
	}
	return a.passed(ctx, tx, in.Ticket, u, in.Method)
}

// code checks a code of a second factor, a guess like a password: each try
// takes one of the account's guesses.
func (a *Auth) code(ctx context.Context, tx *db.Tx, u store.User, method, code string) error {
	right, err := a.d.Guard.Guess(ctx, u.Username, api.ClientIP(ctx), func() (bool, error) {
		switch method {
		case "totp":
			secret, err := a.totpSecret(u)
			if err != nil || secret == "" {
				return false, err
			}
			return a.validTOTP(ctx, u.ID, secret, code)
		case "recovery":
			used, err := store.New(tx).UseRecoveryCode(ctx, store.UseRecoveryCodeParams{
				UserID: u.ID, CodeHash: security.Digest(normalizeRecovery(code)),
			})
			return used > 0, err
		}
		return false, nil
	})
	if err == nil && !right {
		err = a.failed(ctx, tx, u, method)
	}
	return err
}

// Enrollment, for the signed-in account.

type TOTPSetup struct {
	Secret string `json:"secret"`
	URI    string `json:"uri" doc:"otpauth:// URI for authenticator apps, usually shown as a QR code."`
}

type TOTPConfirm struct {
	Code string `json:"code" maxLength:"16"`
}

type RecoveryCodes struct {
	Codes []string `json:"codes" doc:"Shown once; each works once. Empty when the account already had codes."`
}

type Reauth struct {
	Password string `json:"password" required:"false" doc:"The current password; ignored for accounts without one."`
}

type WebAuthnRegistration struct {
	Name       string         `json:"name" minLength:"1" maxLength:"64"`
	Credential map[string]any `json:"credential" doc:"The PublicKeyCredential from navigator.credentials.create, as JSON."`
}

type WebAuthnKey struct {
	ID         string     `json:"id" doc:"Base64url credential id."`
	Name       string     `json:"name"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
}

type MFAState struct {
	TOTP          bool          `json:"totp"`
	Keys          []WebAuthnKey `json:"keys"`
	RecoveryCodes int64         `json:"recovery_codes"`
}

type KeyPath struct {
	KeyID string `path:"key_id" doc:"Base64url credential id."`
}

type KeyRename struct {
	Name string `json:"name" minLength:"1" maxLength:"64"`
}

func keyID(encoded string) ([]byte, error) {
	id, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(encoded, "="))
	if err != nil {
		return nil, apierr.NotFound("not_found", "key not found")
	}
	return id, nil
}

func (a *Auth) consumeEnrollment(tx *db.Tx, key, raw string) {
	tx.OnCommit(func(ctx context.Context) {
		if err := a.d.Bus.DeleteIfEqual(ctx, key, raw); err != nil {
			slog.WarnContext(ctx, "could not clear completed MFA enrollment", "logger", "auth", "error", err)
		}
	})
}

func (a *Auth) enrollKey(kind string, id uuid.UUID) string {
	return a.d.Bus.Key("mfa", "enroll", kind, id.String())
}

// reauth asks for the password again before a factor is weakened; accounts
// without a password must hold a confirmed session (e.g. via SSO or passkey).
func (a *Auth) reauth(ctx context.Context, actor *authz.Principal, u store.User, password string) error {
	if actor.Session == "" {
		return apierr.Forbidden("reauth_required", "sign in to do this; an API token cannot")
	}
	if u.PasswordHash == nil {
		return a.users.Confirmed(ctx, actor)
	}
	right, err := a.d.Guard.Guess(ctx, u.Username, api.ClientIP(ctx), func() (bool, error) {
		return a.d.Passwords.Verify(ctx, password, *u.PasswordHash)
	})
	if err == nil && !right {
		err = apierr.Forbidden("wrong_password", "current password is wrong")
	}
	return err
}

// firstFactor hands out recovery codes when the account has no second factor yet.
func firstFactor(ctx context.Context, tx *db.Tx, u store.User) ([]string, error) {
	mfa, err := user.MFAOf(ctx, tx, u)
	if err != nil || mfa.Enabled() {
		return []string{}, err
	}
	return newRecoveryCodes(ctx, tx, u.ID)
}

// dropped forgets the recovery codes once no second factor is left.
func dropped(ctx context.Context, tx *db.Tx, id uuid.UUID) error {
	u, err := store.New(tx).GetUser(ctx, id)
	if err != nil {
		return err
	}
	mfa, err := user.MFAOf(ctx, tx, u)
	if err != nil || mfa.Enabled() {
		return err
	}
	return store.New(tx).ClearRecoveryCodes(ctx, id)
}

func (a *Auth) mfaState(ctx context.Context, tx *db.Tx, u store.User) (*api.Body[MFAState], error) {
	q := store.New(tx)
	rows, err := q.ListWebAuthn(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	codes, err := q.CountRecoveryCodes(ctx, u.ID)
	state := MFAState{TOTP: u.TotpSecret != nil, Keys: make([]WebAuthnKey, len(rows)), RecoveryCodes: codes}
	for i, row := range rows {
		state.Keys[i] = WebAuthnKey{
			ID: protocol.URLEncodedBase64(row.ID).String(), Name: row.Name, CreatedAt: row.CreatedAt, LastUsedAt: row.LastUsedAt,
		}
	}
	return api.Reply(state), err
}

func (a *Auth) mfaRoutes(r *api.API) {
	op := func(method, path, id string) api.Op { return api.Operation(method, path, id, "auth") }
	me := func(method, path, id string) api.Op { return api.Operation(method, path, id, "account") }

	verify := op(http.MethodPost, "/v1/auth/mfa/verify", "verify_mfa")
	verify.Description = "Complete a password sign-in with a TOTP or recovery code."
	api.Register(r, verify, api.Public,
		func(ctx context.Context, req *api.Request, in *struct{ Body MFAVerify }) (*api.Body[Tokens], error) {
			tokens, err := a.verify(ctx, req.Tx, in.Body)
			return api.Reply(tokens), err
		})

	api.Register(r, op(http.MethodPost, "/v1/auth/mfa/webauthn/options", "webauthn_login_options"), api.Public,
		func(ctx context.Context, req *api.Request, in *struct{ Body WebAuthnTicket }) (*api.Body[map[string]any], error) {
			options, err := a.webauthnLogin(ctx, req.Tx, in.Body.Ticket)
			return api.Reply(options), err
		})

	api.Register(r, op(http.MethodPost, "/v1/auth/mfa/webauthn/verify", "webauthn_login_verify"), api.Public,
		func(ctx context.Context, req *api.Request, in *struct{ Body WebAuthnAssertion }) (*api.Body[Tokens], error) {
			tokens, err := a.webauthnVerify(ctx, req.Tx, in.Body)
			return api.Reply(tokens), err
		})

	self := func(ctx context.Context, req *api.Request) (store.User, error) {
		return user.Get(ctx, req.Tx, req.Actor.ID, true)
	}

	api.Register(r, me(http.MethodGet, "/v1/users/me/mfa", "get_my_mfa"), api.Authenticated,
		func(ctx context.Context, req *api.Request, _ *struct{}) (*api.Body[MFAState], error) {
			u, err := self(ctx, req)
			if err != nil {
				return nil, err
			}
			return a.mfaState(ctx, req.Tx, u)
		})

	setup := me(http.MethodPost, "/v1/users/me/mfa/totp", "start_my_totp")
	setup.Description = "Start setting up TOTP; confirm with a code within 10 minutes."
	api.Register(r, setup, api.Personal,
		func(ctx context.Context, req *api.Request, _ *struct{}) (*api.Body[TOTPSetup], error) {
			if err := a.users.Confirmed(ctx, req.Actor); err != nil {
				return nil, err
			}
			u, err := self(ctx, req)
			if err != nil {
				return nil, err
			}
			key, err := totp.Generate(totp.GenerateOpts{Issuer: platform.Section.Of(a.d.Settings).SiteName, AccountName: u.Username})
			if err != nil {
				return nil, err
			}
			c := a.d.Bus.Client
			sealed := a.d.Signer.Seal([]byte(key.Secret()))
			if err := c.Do(ctx, c.B().Set().Key(a.enrollKey("totp", u.ID)).Value(string(sealed)).
				ExSeconds(int64(enrollTTL.Seconds())).Build()).Error(); err != nil {
				return nil, err
			}
			return api.Reply(TOTPSetup{Secret: key.Secret(), URI: key.URL()}), nil
		})

	api.Register(r, me(http.MethodPost, "/v1/users/me/mfa/totp/confirm", "confirm_my_totp"), api.Personal,
		func(ctx context.Context, req *api.Request, in *struct{ Body TOTPConfirm }) (*api.Body[RecoveryCodes], error) {
			if err := a.users.Confirmed(ctx, req.Actor); err != nil {
				return nil, err
			}
			u, err := user.Get(ctx, req.Tx, req.Actor.ID, true)
			if err != nil {
				return nil, err
			}
			c := a.d.Bus.Client
			sealed, err := c.Do(ctx, c.B().Get().Key(a.enrollKey("totp", u.ID)).Build()).AsBytes()
			if valkey.IsValkeyNil(err) {
				return nil, apierr.BadRequest("totp_not_started", "start setting up TOTP again")
			}
			if err != nil {
				return nil, err
			}
			secret, err := a.d.Signer.Open(sealed)
			if err != nil {
				return nil, err
			}
			ok, err := a.validTOTP(ctx, u.ID, string(secret), in.Body.Code)
			if err != nil {
				return nil, err
			}
			if !ok {
				return nil, apierr.Unauthorized("mfa_invalid", "the code is not valid")
			}
			codes, err := firstFactor(ctx, req.Tx, u)
			if err != nil {
				return nil, err
			}
			if err := store.New(req.Tx).SetTOTP(ctx, store.SetTOTPParams{ID: u.ID, TotpSecret: sealed}); err != nil {
				return nil, err
			}
			a.consumeEnrollment(req.Tx, a.enrollKey("totp", u.ID), string(sealed))
			return api.Reply(RecoveryCodes{Codes: codes}), a.d.Audit.Record(ctx, req.Tx, req.Actor, "user.mfa_add", u.ID.String(),
				audit.Detail{"method": "totp"})
		})

	api.Register(r, me(http.MethodPost, "/v1/users/me/mfa/totp/remove", "remove_my_totp"), api.Personal,
		func(ctx context.Context, req *api.Request, in *struct{ Body Reauth }) (*api.Body[MFAState], error) {
			u, err := self(ctx, req)
			if err != nil {
				return nil, err
			}
			if err := a.reauth(ctx, req.Actor, u, in.Body.Password); err != nil {
				return nil, err
			}
			if err := store.New(req.Tx).SetTOTP(ctx, store.SetTOTPParams{ID: u.ID}); err != nil {
				return nil, err
			}
			if err := dropped(ctx, req.Tx, u.ID); err != nil {
				return nil, err
			}
			if err := a.d.Audit.Record(ctx, req.Tx, req.Actor, "user.mfa_remove", u.ID.String(), audit.Detail{"method": "totp"}); err != nil {
				return nil, err
			}
			u.TotpSecret = nil
			return a.mfaState(ctx, req.Tx, u)
		})

	api.Register(r, me(http.MethodPost, "/v1/users/me/mfa/recovery-codes", "renew_my_recovery_codes"), api.Personal,
		func(ctx context.Context, req *api.Request, in *struct{ Body Reauth }) (*api.Body[RecoveryCodes], error) {
			u, err := self(ctx, req)
			if err != nil {
				return nil, err
			}
			if err := a.reauth(ctx, req.Actor, u, in.Body.Password); err != nil {
				return nil, err
			}
			mfa, err := user.MFAOf(ctx, req.Tx, u)
			if err != nil {
				return nil, err
			}
			if !mfa.Enabled() {
				return nil, apierr.BadRequest("mfa_disabled", "set up a second factor first")
			}
			codes, err := newRecoveryCodes(ctx, req.Tx, u.ID)
			if err != nil {
				return nil, err
			}
			return api.Reply(RecoveryCodes{Codes: codes}), a.d.Audit.Record(ctx, req.Tx, req.Actor, "user.mfa_recovery_renew", u.ID.String(), nil)
		})

	api.Register(r, me(http.MethodPost, "/v1/users/me/mfa/webauthn/options", "webauthn_register_options"), api.Personal,
		func(ctx context.Context, req *api.Request, _ *struct{}) (*api.Body[map[string]any], error) {
			if err := a.users.Confirmed(ctx, req.Actor); err != nil {
				return nil, err
			}
			u, err := self(ctx, req)
			if err != nil {
				return nil, err
			}
			rp, err := a.relyingParty()
			if err != nil {
				return nil, err
			}
			k, err := holder(ctx, req.Tx, u, false)
			if err != nil {
				return nil, err
			}
			excluded := make([]protocol.CredentialDescriptor, len(k.creds))
			for i := range k.creds {
				excluded[i] = k.creds[i].Descriptor()
			}
			creation, session, err := rp.BeginRegistration(k, webauthn.WithExclusions(excluded),
				webauthn.WithResidentKeyRequirement(protocol.ResidentKeyRequirementPreferred))
			if err != nil {
				return nil, err
			}
			raw, _ := json.Marshal(session)
			c := a.d.Bus.Client
			if err := c.Do(ctx, c.B().Set().Key(a.enrollKey("webauthn", u.ID)).Value(string(raw)).
				ExSeconds(int64(enrollTTL.Seconds())).Build()).Error(); err != nil {
				return nil, err
			}
			options, err := asMap(creation)
			return api.Reply(options), err
		})

	api.Register(r, api.Created(me(http.MethodPost, "/v1/users/me/mfa/webauthn", "register_my_webauthn")), api.Personal,
		func(ctx context.Context, req *api.Request, in *struct{ Body WebAuthnRegistration }) (*api.Body[RecoveryCodes], error) {
			if err := a.users.Confirmed(ctx, req.Actor); err != nil {
				return nil, err
			}
			u, err := self(ctx, req)
			if err != nil {
				return nil, err
			}
			c := a.d.Bus.Client
			raw, err := c.Do(ctx, c.B().Get().Key(a.enrollKey("webauthn", u.ID)).Build()).ToString()
			if valkey.IsValkeyNil(err) {
				return nil, apierr.BadRequest("webauthn_not_started", "start adding the key again")
			}
			if err != nil {
				return nil, err
			}
			var session webauthn.SessionData
			if err := json.Unmarshal([]byte(raw), &session); err != nil {
				return nil, err
			}
			rp, err := a.relyingParty()
			if err != nil {
				return nil, err
			}
			k, err := holder(ctx, req.Tx, u, false)
			if err != nil {
				return nil, err
			}
			body, _ := json.Marshal(in.Body.Credential)
			parsed, err := protocol.ParseCredentialCreationResponseBytes(body)
			if err != nil {
				return nil, apierr.Invalid("not a WebAuthn credential: %s", err.Error())
			}
			cred, err := rp.CreateCredential(k, session, parsed)
			if err != nil {
				return nil, apierr.Invalid("the key could not be verified: %s", err.Error())
			}
			codes, err := firstFactor(ctx, req.Tx, u)
			if err != nil {
				return nil, err
			}
			stored, _ := json.Marshal(cred)
			if err := store.New(req.Tx).CreateWebAuthn(ctx, store.CreateWebAuthnParams{
				ID: cred.ID, UserID: u.ID, Name: in.Body.Name, Credential: stored,
			}); err != nil {
				return nil, err
			}
			a.consumeEnrollment(req.Tx, a.enrollKey("webauthn", u.ID), raw)
			return api.Reply(RecoveryCodes{Codes: codes}), a.d.Audit.Record(ctx, req.Tx, req.Actor, "user.mfa_add", u.ID.String(),
				audit.Detail{"method": "webauthn", "name": in.Body.Name})
		})

	api.Register(r, me(http.MethodPatch, "/v1/users/me/mfa/webauthn/{key_id}", "rename_my_webauthn"), api.Personal,
		func(ctx context.Context, req *api.Request, in *struct {
			KeyPath
			Body KeyRename
		},
		) (*struct{}, error) {
			if req.Actor.Session == "" {
				return nil, apierr.Forbidden("reauth_required", "sign in to manage passkeys; an API token cannot")
			}
			id, err := keyID(in.KeyID)
			if err != nil {
				return nil, err
			}
			n, err := store.New(req.Tx).RenameWebAuthn(ctx, store.RenameWebAuthnParams{ID: id, UserID: req.Actor.ID, Name: in.Body.Name})
			if err == nil && n == 0 {
				err = apierr.NotFound("not_found", "key not found")
			}
			return nil, err
		})

	api.Register(r, me(http.MethodPost, "/v1/users/me/mfa/webauthn/{key_id}/remove", "remove_my_webauthn"), api.Personal,
		func(ctx context.Context, req *api.Request, in *struct {
			KeyPath
			Body Reauth
		},
		) (*api.Body[MFAState], error) {
			u, err := self(ctx, req)
			if err != nil {
				return nil, err
			}
			if err := a.reauth(ctx, req.Actor, u, in.Body.Password); err != nil {
				return nil, err
			}
			id, err := keyID(in.KeyID)
			if err != nil {
				return nil, err
			}
			n, err := store.New(req.Tx).DeleteWebAuthn(ctx, store.DeleteWebAuthnParams{ID: id, UserID: u.ID})
			if err == nil && n == 0 {
				err = apierr.NotFound("not_found", "key not found")
			}
			if err != nil {
				return nil, err
			}
			if err := dropped(ctx, req.Tx, u.ID); err != nil {
				return nil, err
			}
			if err := a.d.Audit.Record(ctx, req.Tx, req.Actor, "user.mfa_remove", u.ID.String(), audit.Detail{"method": "webauthn"}); err != nil {
				return nil, err
			}
			return a.mfaState(ctx, req.Tx, u)
		})

	reset := op(http.MethodDelete, "/v1/users/{user_id}/mfa", "reset_user_mfa")
	reset.Description = "Remove every second factor of an account, e.g. after it lost them."
	api.Register(r, reset, api.Require(user.Write),
		func(ctx context.Context, req *api.Request, in *user.UserPath) (*struct{}, error) {
			u, err := user.Get(ctx, req.Tx, in.UserID, true)
			if err != nil {
				return nil, err
			}
			if err := user.MustManage(ctx, req.Tx, req.Actor, u); err != nil {
				return nil, err
			}
			q := store.New(req.Tx)
			for _, step := range []func() error{
				func() error { return q.SetTOTP(ctx, store.SetTOTPParams{ID: u.ID}) },
				func() error { return q.ClearWebAuthn(ctx, u.ID) },
				func() error { return q.ClearRecoveryCodes(ctx, u.ID) },
			} {
				if err := step(); err != nil {
					return nil, err
				}
			}
			return nil, a.d.Audit.Record(ctx, req.Tx, req.Actor, "user.mfa_reset", u.ID.String(), audit.Detail{"username": u.Username})
		})
}
