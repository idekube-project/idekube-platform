package tests

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"
	"golang.org/x/crypto/ssh"

	"github.com/idekube-project/idekube-platform/backend/modules/user"
)

// raw sends a body that is not JSON and returns the response with its bytes.
func (e *env) raw(method, path string, h headers, contentType string, body []byte) (int, []byte, http.Header) {
	e.t.Helper()
	req, err := http.NewRequestWithContext(e.ctx, method, e.server.URL+path, bytes.NewReader(body))
	if err != nil {
		e.t.Fatal(err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	for k, v := range h {
		req.Header.Set(k, v)
	}
	resp, err := e.client.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	out, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, out, resp.Header
}

func bearer(tokens any) headers {
	return headers{"Authorization": "Bearer " + dig(tokens, "access_token").(string)}
}

func TestSessionsAreListedAndRevocable(t *testing.T) {
	e := setup(t)
	e.alice()
	login := func() any {
		r := e.POST("/v1/auth/login", nil, map[string]any{"username": "alice", "password": "alice-password"})
		return r.get("tokens")
	}
	laptop, phone := login(), login()
	sessions := e.GET("/v1/users/me/sessions", bearer(laptop)).body.([]any)
	// The fixture signed in once more to create alice.
	expect(t, len(sessions), 3)
	current := 0
	for _, s := range sessions {
		if dig(s, "current").(bool) {
			current++
		}
	}
	expect(t, current, 1)

	// Signing out everywhere else keeps this session and ends the phone's.
	expect(t, e.DELETE("/v1/users/me/sessions", bearer(laptop)).status, http.StatusNoContent)
	expect(t, e.POST("/v1/auth/refresh", nil, map[string]any{"refresh_token": dig(phone, "refresh_token")}).status, 401)
	rotated := e.POST("/v1/auth/refresh", nil, map[string]any{"refresh_token": dig(laptop, "refresh_token")})
	expect(t, rotated.status, http.StatusOK)
	sessions = e.GET("/v1/users/me/sessions", bearer(rotated.body)).body.([]any)
	expect(t, len(sessions), 1)
	expect(t, dig(sessions[0], "current").(bool), true)

	// A password change signs out every other session.
	tablet := login()
	expect(t, e.PATCH("/v1/users/me", bearer(rotated.body), map[string]any{
		"current_password": "alice-password", "new_password": "alice-password-2",
	}).status, http.StatusOK)
	expect(t, e.POST("/v1/auth/refresh", nil, map[string]any{"refresh_token": dig(tablet, "refresh_token")}).status, 401)
	expect(t, len(e.GET("/v1/users/me/sessions", bearer(rotated.body)).body.([]any)), 1)
	// The session that changed it goes on.
	expect(t, e.POST("/v1/auth/refresh", nil, map[string]any{"refresh_token": dig(rotated.body, "refresh_token")}).status, http.StatusOK)
}

// survive keeps what Valkey holds of sessions through f, as when removing
// them after the transaction failed.
func (e *env) survive(f func()) {
	e.t.Helper()
	c := e.app.Deps.Bus.Client
	keys, err := c.Do(e.ctx, c.B().Keys().Pattern(e.app.Deps.Bus.Key("*")).Build()).AsStrSlice()
	expect(e.t, err, nil)
	kept := map[string]string{}
	for _, key := range keys {
		if strings.Contains(key, "sessions") || strings.Contains(key, "refresh") {
			dump, err := c.Do(e.ctx, c.B().Dump().Key(key).Build()).ToString()
			expect(e.t, err, nil)
			kept[key] = dump
		}
	}
	f()
	for key, dump := range kept {
		expect(e.t, c.Do(e.ctx, c.B().Restore().Key(key).Ttl(0).SerializedValue(dump).Replace().Build()).Error(), nil)
	}
}

func TestSigningOutHoldsWhateverValkeyKept(t *testing.T) {
	e := setup(t)
	e.alice()
	login := func(password string) any {
		r := e.POST("/v1/auth/login", nil, map[string]any{"username": "alice", "password": password})
		expect(t, r.status, http.StatusOK, r.body)
		return r.get("tokens")
	}
	refreshes := func(tokens any) bool {
		r := e.POST("/v1/auth/refresh", nil, map[string]any{"refresh_token": dig(tokens, "refresh_token")})
		return r.status == http.StatusOK
	}
	laptop, phone := login("alice-password"), login("alice-password")
	id := e.GET("/v1/users/me", bearer(laptop)).get("id").(string)

	// A password changed ends the other sessions, though removing them failed.
	e.survive(func() {
		expect(t, e.PATCH("/v1/users/me", bearer(laptop), map[string]any{
			"current_password": "alice-password", "new_password": "alice-password-2",
		}).status, http.StatusOK)
	})
	expect(t, refreshes(phone), false)

	// A password set by an administrator, or the account disabled and
	// enabled again, ends them all.
	tablet := login("alice-password-2")
	e.survive(func() {
		expect(t, e.PATCH("/v1/users/"+id, e.admin(), map[string]any{"password": "alice-password-3"}).status, http.StatusOK)
	})
	expect(t, refreshes(tablet), false)
	desk := login("alice-password-3")
	e.survive(func() {
		expect(t, e.PATCH("/v1/users/"+id, e.admin(), map[string]any{"status": "disabled"}).status, http.StatusOK)
		expect(t, e.PATCH("/v1/users/"+id, e.admin(), map[string]any{"status": "active"}).status, http.StatusOK)
	})
	expect(t, refreshes(desk), false)
}

func TestAPITokensActForTheirOwner(t *testing.T) {
	e := setup(t)
	alice := e.alice()
	e.confirm(alice, "alice-password")
	created := e.POST("/v1/users/me/tokens", alice, map[string]any{"name": "ci", "expires_in_days": 30})
	expect(t, created.status, http.StatusCreated, created.body)
	token := created.get("token").(string)
	expect(t, strings.HasPrefix(token, "idk_"), true)
	h := headers{"Authorization": "Bearer " + token}
	expect(t, e.GET("/v1/users/me", h).get("username").(string), "alice")
	// A token makes no other way in.
	expect(t, e.POST("/v1/users/me/tokens", h, map[string]any{"name": "more"}).get("code").(string), "reauth_required")
	listed := e.GET("/v1/users/me/tokens", alice).body.([]any)
	expect(t, len(listed), 1)
	if dig(listed[0], "last_used_at") == nil {
		t.Fatal("use of the token is not recorded")
	}
	if _, ok := listed[0].(map[string]any)["token"]; ok {
		t.Fatal("the token is shown again")
	}
	e.run("user.flush_token_usage")
	var persisted *time.Time
	e.scan(&persisted, "SELECT last_used_at FROM api_tokens WHERE id = $1", created.get("id"))
	if persisted == nil {
		t.Fatal("flushed token usage was not persisted")
	}

	e.exec("UPDATE api_tokens SET expires_at = now() - interval '1 second'")
	expect(t, e.app.Deps.Bus.Publish(e.ctx, user.AuthzTopic), nil)
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); {
		if e.GET("/v1/users/me", h).status == 401 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	expect(t, e.GET("/v1/users/me", h).status, 401)
	e.exec("UPDATE api_tokens SET expires_at = NULL")
	expect(t, e.DELETE("/v1/users/me/tokens/"+created.get("id").(string), alice).status, http.StatusNoContent)
	expect(t, e.GET("/v1/users/me", h).status, 401)
}

func TestSSHKeysAreValidated(t *testing.T) {
	e := setup(t)
	alice := e.alice()
	public, _, _ := ed25519.GenerateKey(rand.Reader)
	key, _ := ssh.NewPublicKey(public)
	line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key))) + " alice@laptop"

	e.confirm(alice, "alice-password")
	added := e.POST("/v1/users/me/ssh-keys", alice, map[string]any{"public_key": line})
	expect(t, added.status, http.StatusCreated, added.body)
	expect(t, added.get("name").(string), "alice@laptop")
	expect(t, added.get("fingerprint").(string), ssh.FingerprintSHA256(key))
	expect(t, e.POST("/v1/users/me/ssh-keys", alice, map[string]any{"public_key": line}).status, http.StatusConflict)

	weak, _ := rsa.GenerateKey(rand.Reader, 1024)
	weakKey, _ := ssh.NewPublicKey(&weak.PublicKey)
	for _, bad := range []string{
		"not a key",
		`command="rm -rf /" ` + line,
		string(ssh.MarshalAuthorizedKey(weakKey)),
	} {
		r := e.POST("/v1/users/me/ssh-keys", alice, map[string]any{"public_key": bad})
		expect(t, r.status, http.StatusUnprocessableEntity, bad)
	}
	expect(t, e.DELETE("/v1/users/me/ssh-keys/"+added.get("id").(string), alice).status, http.StatusNoContent)
	expect(t, len(e.GET("/v1/users/me/ssh-keys", alice).body.([]any)), 0)
}

func TestAvatarsAreSquaredAndServed(t *testing.T) {
	e := setup(t)
	alice := e.alice()
	img := image.NewRGBA(image.Rect(0, 0, 600, 400))
	img.Set(10, 10, color.RGBA{R: 255, A: 255})
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)

	status, body, _ := e.raw(http.MethodPut, "/v1/users/me/avatar", alice, "image/png", buf.Bytes())
	expect(t, status, http.StatusOK, string(body))
	me := e.GET("/v1/users/me", alice)
	served := me.get("avatar_url").(string)
	status, image, header := e.raw(http.MethodGet, served, nil, "", nil)
	expect(t, status, http.StatusOK)
	expect(t, header.Get("Content-Type"), "image/png")
	config, err := png.DecodeConfig(bytes.NewReader(image))
	if err != nil || config.Width != 256 || config.Height != 256 {
		t.Fatalf("got %v, %v", config, err)
	}

	status, _, _ = e.raw(http.MethodPut, "/v1/users/me/avatar", alice, "image/png", []byte("not an image"))
	expect(t, status, http.StatusUnprocessableEntity)
	expect(t, e.DELETE("/v1/users/me/avatar", alice).status, http.StatusOK)
	expect(t, e.GET("/v1/users/me", alice).get("avatar_url"), nil)
	status, _, _ = e.raw(http.MethodGet, served, nil, "", nil)
	expect(t, status, http.StatusNotFound)
}

func TestTOTPGuardsPasswordSignIn(t *testing.T) {
	e := setup(t)
	alice := e.alice()
	setup := e.POST("/v1/users/me/mfa/totp", alice, nil)
	secret := setup.get("secret").(string)
	expect(t, strings.HasPrefix(setup.get("uri").(string), "otpauth://totp/"), true)
	expect(t, e.POST("/v1/users/me/mfa/totp/confirm", alice, map[string]any{"code": "000000"}).status, 401)
	code, _ := totp.GenerateCode(secret, time.Now())
	confirmed := e.POST("/v1/users/me/mfa/totp/confirm", alice, map[string]any{"code": code})
	expect(t, confirmed.status, http.StatusOK, confirmed.body)
	recovery := confirmed.get("codes").([]any)
	expect(t, len(recovery), 10)

	credentials := map[string]any{"username": "alice", "password": "alice-password"}
	start := func() string {
		r := e.POST("/v1/auth/login", nil, credentials)
		expect(t, r.status, http.StatusOK)
		expect(t, r.get("tokens"), nil)
		return r.get("mfa", "ticket").(string)
	}
	ticket := start()
	// The code that confirmed TOTP cannot be replayed.
	expect(t, e.POST("/v1/auth/mfa/verify", nil, map[string]any{"ticket": ticket, "method": "totp", "code": code}).status, 401)
	next, _ := totp.GenerateCode(secret, time.Now().Add(30*time.Second))
	signed := e.POST("/v1/auth/mfa/verify", nil, map[string]any{"ticket": ticket, "method": "totp", "code": next})
	expect(t, signed.status, http.StatusOK, signed.body)
	expect(t, e.GET("/v1/users/me", bearer(signed.body)).get("mfa", "totp").(bool), true)
	// A ticket is spent once used.
	expect(t, e.POST("/v1/auth/mfa/verify", nil, map[string]any{"ticket": ticket, "method": "totp", "code": next}).status, 401)

	// A recovery code works once.
	ticket = start()
	use := map[string]any{"ticket": ticket, "method": "recovery", "code": strings.ToUpper(recovery[0].(string))}
	expect(t, e.POST("/v1/auth/mfa/verify", nil, use).status, http.StatusOK)
	use["ticket"] = start()
	expect(t, e.POST("/v1/auth/mfa/verify", nil, use).status, 401)

	// Guessing burns the ticket.
	ticket = start()
	for range 5 {
		e.POST("/v1/auth/mfa/verify", nil, map[string]any{"ticket": ticket, "method": "totp", "code": "123456"})
	}
	good, _ := totp.GenerateCode(secret, time.Now().Add(-30*time.Second))
	r := e.POST("/v1/auth/mfa/verify", nil, map[string]any{"ticket": ticket, "method": "totp", "code": good})
	expect(t, r.get("code").(string), "mfa_expired")

	// The guesses count against the account, until an administrator forgives them.
	id := e.GET("/v1/users/me", alice).get("id").(string)
	expect(t, e.POST("/v1/users/me/mfa/totp/remove", alice, map[string]any{"password": "nope"}).status, 429)
	expect(t, e.DELETE("/v1/users/"+id+"/sign-in/failures", e.admin()).status, http.StatusNoContent)

	// Removing it needs the password; an administrator can reset it.
	expect(t, e.POST("/v1/users/me/mfa/totp/remove", alice, map[string]any{"password": "nope"}).status, 403)
	expect(t, e.DELETE("/v1/users/"+id+"/mfa", e.admin()).status, http.StatusNoContent)
	plain := e.POST("/v1/auth/login", nil, credentials)
	expect(t, plain.get("mfa"), nil)
	expect(t, e.GET("/v1/users/me/mfa", alice).get("recovery_codes").(json.Number).String(), "0")
}

func TestReplacingTOTPNeedsConfirmation(t *testing.T) {
	e := setup(t)
	alice := e.alice()
	enroll := func() response {
		secret := e.POST("/v1/users/me/mfa/totp", alice, nil).get("secret").(string)
		code, _ := totp.GenerateCode(secret, time.Now())
		return e.POST("/v1/users/me/mfa/totp/confirm", alice, map[string]any{"code": code})
	}
	expect(t, enroll().status, http.StatusOK)
	// A session alone cannot swap the authenticator for one of its own.
	replaced := enroll()
	expect(t, replaced.status, http.StatusForbidden)
	expect(t, replaced.get("code"), "reauth_required")
	e.confirm(alice, "alice-password")
	expect(t, enroll().status, http.StatusOK)
}

func TestWebAuthnNeedsTheExternalURL(t *testing.T) {
	e := setup(t)
	alice := e.alice()
	r := e.POST("/v1/users/me/mfa/webauthn/options", alice, nil)
	expect(t, r.get("code").(string), "external_url_unset")
	e.PATCH("/v1/settings/platform", e.admin(), map[string]any{"external_url": "https://idekube.example.org"})
	r = e.POST("/v1/users/me/mfa/webauthn/options", alice, nil)
	expect(t, r.status, http.StatusOK, r.body)
	expect(t, r.get("publicKey", "rp", "id").(string), "idekube.example.org")
	if r.get("publicKey", "challenge").(string) == "" {
		t.Fatal("no challenge")
	}
}

func TestIdentitiesAreLinkedAndUnlinked(t *testing.T) {
	e := setup(t)
	p := newIDP(t, e)
	alice := e.alice()
	p.add("a1", map[string]any{"id": 7, "account": "alice-upstream", "org": map[string]any{"id": "26000"}})

	started := e.POST("/v1/users/me/identities/sso", alice, nil)
	expect(t, started.status, http.StatusOK, started.body)
	authorize, _ := url.Parse(started.get("url").(string))
	done := e.GET("/v1/auth/oidc/sso/callback?"+url.Values{"code": {"a1"}, "state": {authorize.Query().Get("state")}}.Encode(), browser(started))
	landed, _ := url.Parse(done.header.Get("Location"))
	expect(t, landed.Path, "/profile")
	expect(t, landed.Query().Get("linked"), "sso")
	expect(t, len(e.GET("/v1/users/me/identities", alice).body.([]any)), 1)

	// It confirms who alice is, asked to sign her in anew; another does not.
	p.add("a2", map[string]any{"id": 7, "account": "alice-upstream", "org": map[string]any{"id": "26000"}})
	p.add("m1", map[string]any{"id": 8, "account": "mallory", "org": map[string]any{"id": "26000"}})
	expect(t, e.GET("/v1/auth/confirm", alice).get("methods", 1).(string), "sso:sso")
	for code, landing := range map[string]string{"m1": "/login", "a2": "/profile/tokens"} {
		confirming := e.POST("/v1/auth/confirm/sso", alice, map[string]any{"provider": "sso", "next": "/profile/tokens"})
		expect(t, confirming.status, http.StatusOK, confirming.body)
		asked, _ := url.Parse(confirming.get("url").(string))
		expect(t, asked.Query().Get("prompt"), "login")
		back := e.GET("/v1/auth/oidc/sso/callback?"+url.Values{"code": {code}, "state": {asked.Query().Get("state")}}.Encode(), browser(confirming))
		landed, _ := url.Parse(back.header.Get("Location"))
		expect(t, landed.Path, landing)
	}
	expect(t, e.GET("/v1/auth/confirm", alice).get("until") != nil, true)

	// The upstream account now signs in as alice, whatever its name.
	_, query := e.signIn("a1")
	tokens := e.exchange(query.Get("ticket"))
	expect(t, e.GET("/v1/users/me", bearer(tokens.body)).get("username").(string), "alice")

	expect(t, e.DELETE("/v1/users/me/identities/sso", alice).status, http.StatusNoContent)
	expect(t, len(e.GET("/v1/users/me/identities", alice).body.([]any)), 0)
}

func TestProvidersMayRefuseToCreateAccounts(t *testing.T) {
	e := setup(t)
	p := newIDP(t, e)
	root := e.admin()
	saved := e.PATCH("/v1/settings/auth", root, map[string]any{"providers": []any{map[string]any{
		"name": "sso", "client_id": "idekube", "client_secret": "s3cret", "issuer": p.server.URL,
		"userinfo_path": "entities[0]", "username_path": "account", "subject_path": "id", "auto_create": false,
	}}})
	expect(t, saved.status, 200, saved.body)
	p.add("x", map[string]any{"id": 9, "account": "stranger"})
	_, landed := e.signIn("x")
	expect(t, landed.Get("error"), "oidc_no_account")
}

func TestTheLanguageSomeoneReadsIsRemembered(t *testing.T) {
	e := setup(t)
	alice := e.alice()
	expect(t, e.GET("/v1/users/me", alice).get("locale").(string), "")
	expect(t, e.PATCH("/v1/users/me", alice, map[string]any{"locale": "zh"}).get("locale").(string), "zh")
	expect(t, e.PATCH("/v1/users/me", alice, map[string]any{"locale": "xx"}).status, http.StatusUnprocessableEntity)
	expect(t, e.GET("/v1/users/me", alice).get("locale").(string), "zh")
}

func TestAnAdministratorSettingAPasswordOrDisablingSignsTheAccountOut(t *testing.T) {
	e := setup(t)
	alice := e.alice()
	id := e.GET("/v1/users/me", alice).get("id").(string)
	login := func() any {
		return e.POST("/v1/auth/login", nil, map[string]any{"username": "alice", "password": "alice-password"}).get("tokens")
	}
	refresh := func(tokens any) int {
		return e.POST("/v1/auth/refresh", nil, map[string]any{"refresh_token": dig(tokens, "refresh_token")}).status
	}

	before := login()
	expect(t, e.PATCH("/v1/users/"+id, e.admin(), map[string]any{"password": "alice-password"}).status, http.StatusOK)
	expect(t, refresh(before), http.StatusUnauthorized)

	before = login()
	expect(t, e.PATCH("/v1/users/"+id, e.admin(), map[string]any{"status": "disabled"}).status, http.StatusOK)
	expect(t, e.PATCH("/v1/users/"+id, e.admin(), map[string]any{"status": "active"}).status, http.StatusOK)
	expect(t, refresh(before), http.StatusUnauthorized)

	// Nor may anyone forgive the failed sign-ins of an account above them.
	hr := e.POST("/v1/users", e.admin(), map[string]any{"username": "hal", "password": "hal-password", "roles": []string{"user", "hr"}})
	expect(t, hr.status, http.StatusCreated, hr.body)
	admin := e.GET("/v1/users?q=admin", e.admin()).get("items", 0, "id").(string)
	expect(t, e.DELETE("/v1/users/"+admin+"/sign-in/failures", e.login("hal", "hal-password")).status, http.StatusForbidden)
}

// Making another way in, an API token or an SSH key, asks the session's
// account to confirm who it is again first, which counts for a while.
func TestAnotherWayInAsksWhoYouAreAgain(t *testing.T) {
	e := setup(t)
	alice := e.alice()
	refused := e.POST("/v1/users/me/tokens", alice, map[string]any{"name": "ci"})
	expect(t, refused.status, http.StatusForbidden)
	expect(t, refused.get("code").(string), "reauth_required")
	public, _, _ := ed25519.GenerateKey(rand.Reader)
	key, _ := ssh.NewPublicKey(public)
	line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
	expect(t, e.POST("/v1/users/me/ssh-keys", alice, map[string]any{"public_key": line}).get("code").(string), "reauth_required")

	options := e.GET("/v1/auth/confirm", alice)
	expect(t, options.get("methods", 0).(string), "password")
	expect(t, options.get("until"), nil)
	wrong := e.POST("/v1/auth/confirm", alice, map[string]any{"method": "password", "password": "guess"})
	expect(t, wrong.get("code").(string), "wrong_password")
	expect(t, e.POST("/v1/auth/confirm", alice, map[string]any{"method": "totp", "code": "123456"}).status, http.StatusUnauthorized)

	e.confirm(alice, "alice-password")
	expect(t, e.GET("/v1/auth/confirm", alice).get("until") != nil, true)
	expect(t, e.POST("/v1/users/me/tokens", alice, map[string]any{"name": "ci"}).status, http.StatusCreated)
	expect(t, e.POST("/v1/users/me/ssh-keys", alice, map[string]any{"public_key": line}).status, http.StatusCreated)
	// Another session of the same account is not confirmed by this one.
	other := e.login("alice", "alice-password")
	expect(t, e.POST("/v1/users/me/tokens", other, map[string]any{"name": "other"}).get("code").(string), "reauth_required")
}

// A local account that forgot its password is sent a link to set another,
// once a minute, that works once; nobody learns whether an account exists.
func TestAForgottenPasswordIsResetByEmail(t *testing.T) {
	e := setup(t)
	expect(t, e.GET("/v1/meta", nil).get("auth", "password_reset").(bool), false)
	mails := e.mailing()
	expect(t, e.GET("/v1/meta", nil).get("auth", "password_reset").(bool), false)
	e.PATCH("/v1/settings/platform", e.admin(), map[string]any{"external_url": "https://idekube.example.org"})
	expect(t, e.GET("/v1/meta", nil).get("auth", "password_reset").(bool), true)
	alice := e.alice()
	e.addressed(alice, "alice@example.org")
	refresh := e.POST("/v1/auth/login", nil, map[string]any{"username": "alice", "password": "alice-password"}).get("tokens")

	for _, login := range []string{"alice", "ALICE@example.org", "nobody", "nobody@example.org"} {
		expect(t, e.POST("/v1/auth/password/forgot", nil, map[string]any{"login": login}).status, http.StatusAccepted)
	}
	e.work()
	e.run("notification.email")
	got := mails.received("alice@example.org")
	expect(t, len(got), 1, got)
	_, link, found := strings.Cut(got[0][1], "/reset-password#")
	if !found {
		t.Fatalf("no link in %q", got[0][1])
	}
	token := strings.Fields(link)[0]

	expect(t, e.POST("/v1/auth/password/reset", nil, map[string]any{"token": token, "password": "short"}).status,
		http.StatusUnprocessableEntity)
	expect(t, e.POST("/v1/auth/password/reset", nil, map[string]any{"token": token, "password": "alice-new-password"}).status,
		http.StatusNoContent)
	again := e.POST("/v1/auth/password/reset", nil, map[string]any{"token": token, "password": "alice-other-password"})
	expect(t, again.get("code"), "reset_link_invalid")
	expect(t, e.POST("/v1/auth/login", nil, map[string]any{"username": "alice", "password": "alice-new-password"}).status, http.StatusOK)
	// Whoever had the old password keeps no session.
	expect(t, e.POST("/v1/auth/refresh", nil, map[string]any{"refresh_token": dig(refresh, "refresh_token")}).status,
		http.StatusUnauthorized)

	// Turned off with the email it sends, nobody is sent one.
	expect(t, e.PATCH("/v1/settings/notification", e.admin(), map[string]any{"email_off": []string{"auth.password_reset"}}).status,
		http.StatusOK)
	expect(t, e.GET("/v1/meta", nil).get("auth", "password_reset").(bool), false)
	expect(t, e.POST("/v1/auth/password/forgot", nil, map[string]any{"login": "alice"}).get("code"), "password_reset_off")
}
