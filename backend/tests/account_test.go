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
	"sync"
	"sync/atomic"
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

func TestAuth_SessionsAreListedAndRevocable(t *testing.T) {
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

func TestAuth_SigningOutHoldsWhateverValkeyKept(t *testing.T) {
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

func TestAuth_APITokensActForTheirOwner(t *testing.T) {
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

func TestAuth_ScopedAPITokens(t *testing.T) {
	e := setup(t)
	alice, admin, tpl := e.alice(), e.admin(), e.template()
	e.confirm(alice, "alice-password")

	// A user cannot grant an administrative permission they do not hold.
	denied := e.POST("/v1/users/me/tokens", alice, map[string]any{
		"name": "escalate", "scopes": []string{"worker:manage"},
	})
	expect(t, denied.status, http.StatusForbidden, denied.body)

	// A read-only workspace token sees workspaces and templates, but neither mutates nor crosses domains.
	ro := e.POST("/v1/users/me/tokens", alice, map[string]any{
		"name": "ro", "scopes": []string{"workspaces:read"},
	})
	expect(t, ro.status, http.StatusCreated, ro.body)
	roAuth := headers{"Authorization": "Bearer " + ro.get("token").(string)}
	me := e.GET("/v1/users/me", roAuth)
	expect(t, me.status, http.StatusOK, me.body)
	expect(t, me.get("token_scopes", 0).(string), "workspaces:read")
	expect(t, e.GET("/v1/workspaces", roAuth).status, http.StatusOK)
	expect(t, e.GET("/v1/templates", roAuth).status, http.StatusOK)
	expect(t, e.GET("/v1/workers/locations", roAuth).status, http.StatusOK)
	expect(t, e.PATCH("/v1/users/me", roAuth, map[string]any{"display_name": "hijacked"}).get("code").(string), "insufficient_scope")
	expect(t, e.POST("/v1/workspaces", roAuth, map[string]any{"name": "blocked", "template_id": tpl}).get("code").(string), "insufficient_scope")
	expect(t, e.GET("/v1/volumes", roAuth).get("code").(string), "insufficient_scope")

	// Mutating /v1/users/me display_name works with account:write, but changing email, password, sessions, MFA or OIDC requires a confirmed session.
	acctWrite := e.POST("/v1/users/me/tokens", alice, map[string]any{
		"name": "profile-writer", "scopes": []string{"account:write"},
	})
	expect(t, acctWrite.status, http.StatusCreated, acctWrite.body)
	acctAuth := headers{"Authorization": "Bearer " + acctWrite.get("token").(string)}
	expect(t, e.PATCH("/v1/users/me", acctAuth, map[string]any{"display_name": "Alice Cooper"}).status, http.StatusOK)
	expect(t, e.PATCH("/v1/users/me", acctAuth, map[string]any{"email": "hijack@example.org"}).get("code").(string), "reauth_required")
	expect(t, e.PATCH("/v1/users/me", acctAuth, map[string]any{"current_password": "alice-password", "new_password": "new-password-1"}).get("code").(string), "reauth_required")
	expect(t, e.POST("/v1/users/me/mfa/totp", acctAuth, nil).get("code").(string), "reauth_required")
	expect(t, e.DELETE("/v1/users/me/sessions", acctAuth).get("code").(string), "reauth_required")

	// A workspaces:write token creates workspaces and reads/sets workspace variables, while workspaces:read cannot read secret variables.
	rw := e.POST("/v1/users/me/tokens", alice, map[string]any{
		"name": "rw", "scopes": []string{"workspaces:write"},
	})
	expect(t, rw.status, http.StatusCreated, rw.body)
	rwPrefix := rw.get("prefix").(string)
	rwAuth := headers{"Authorization": "Bearer " + rw.get("token").(string)}
	ws := e.POST("/v1/workspaces", rwAuth, map[string]any{"name": "allowed", "template_id": tpl})
	expect(t, ws.status, http.StatusCreated, ws.body)
	wsID := ws.get("id").(string)
	expect(t, e.PUT("/v1/workspaces/"+wsID+"/variables/API_SECRET", rwAuth, map[string]any{"value": "topsecret"}).status, http.StatusOK)
	expect(t, e.GET("/v1/workspaces/"+wsID+"/variables", roAuth).get("code").(string), "insufficient_scope")
	expect(t, e.GET("/v1/workspaces/"+wsID+"/variables", rwAuth).status, http.StatusOK)
	audits := e.GET("/v1/audit?action=workspace.create", admin)
	expect(t, audits.get("items", 0, "detail", "token").(string), rwPrefix)

	// A token scoped only to team:create can create a team, but cannot delete or modify teams.
	teamCreator := e.POST("/v1/users/me/tokens", alice, map[string]any{
		"name": "team-creator", "scopes": []string{"team:create"},
	})
	expect(t, teamCreator.status, http.StatusCreated, teamCreator.body)
	tcAuth := headers{"Authorization": "Bearer " + teamCreator.get("token").(string)}
	madeTeam := e.POST("/v1/teams", tcAuth, map[string]any{"name": "scoped-team"})
	expect(t, madeTeam.status, http.StatusCreated, madeTeam.body)
	expect(t, e.DELETE("/v1/teams/"+madeTeam.get("id").(string), tcAuth).get("code").(string), "insufficient_scope")

	// A super_admin token narrowed to worker:read drops all other super_admin capabilities.
	e.confirm(admin, "admin-password")
	mon := e.POST("/v1/users/me/tokens", admin, map[string]any{
		"name": "monitor", "scopes": []string{"worker:read"},
	})
	expect(t, mon.status, http.StatusCreated, mon.body)
	monAuth := headers{"Authorization": "Bearer " + mon.get("token").(string)}
	expect(t, e.GET("/v1/users/me", monAuth).get("permissions", 0).(string), "worker:read")
	expect(t, e.GET("/v1/workers", monAuth).status, http.StatusOK)
	expect(t, e.GET("/v1/settings", monAuth).status, http.StatusForbidden)
	expect(t, e.POST("/v1/workers", monAuth, map[string]any{"name": "w2"}).status, http.StatusForbidden)
}

func TestAuth_DeviceFlow(t *testing.T) {
	e := setup(t)
	alice := e.alice()

	started := e.POST("/v1/auth/device", nil, map[string]any{
		"name":   "idkctl on laptop",
		"scopes": []string{"workspaces:read"},
	})
	expect(t, started.status, http.StatusOK, started.body)
	deviceCode := started.get("device_code").(string)
	userCode := started.get("user_code").(string)

	// Polling before approval reports authorization_pending.
	pending := e.POST("/v1/auth/device/token", nil, map[string]any{"device_code": deviceCode})
	expect(t, pending.get("code").(string), "authorization_pending")

	// Approving requires recent re-authentication.
	expect(t, e.POST("/v1/auth/device/"+userCode+"/approve", alice, map[string]any{}).get("code").(string), "reauth_required")

	// Inspecting with normalized lowercase/no-dash code works.
	compact := strings.ToLower(strings.ReplaceAll(userCode, "-", ""))
	prompt := e.GET("/v1/auth/device/"+compact, alice)
	expect(t, prompt.status, http.StatusOK, prompt.body)
	expect(t, prompt.get("name").(string), "idkctl on laptop")

	e.confirm(alice, "alice-password")
	approved := e.POST("/v1/auth/device/"+compact+"/approve", alice, map[string]any{})
	expect(t, approved.status, http.StatusOK, approved.body)

	// Token is delivered once, then marked consumed in PostgreSQL.
	redeemed := e.POST("/v1/auth/device/token", nil, map[string]any{"device_code": deviceCode})
	expect(t, redeemed.status, http.StatusOK, redeemed.body)
	token := redeemed.get("token").(string)
	expect(t, strings.HasPrefix(token, "idk_"), true)
	roBearer := headers{"Authorization": "Bearer " + token}
	expect(t, e.GET("/v1/users/me", roBearer).get("token_scopes", 0).(string), "workspaces:read")
	expect(t, e.POST("/v1/auth/device/token", nil, map[string]any{"device_code": deviceCode}).get("code").(string), "device_code_invalid")

	// A denied device request answers device_denied; scoped tokens without account:write cannot deny.
	second := e.POST("/v1/auth/device", nil, map[string]any{"name": "rogue"})
	expect(t, e.POST("/v1/auth/device/"+second.get("user_code").(string)+"/deny", roBearer, nil).get("code").(string), "insufficient_scope")
	expect(t, e.POST("/v1/auth/device/"+second.get("user_code").(string)+"/deny", alice, nil).status, http.StatusNoContent)
	expect(t, e.POST("/v1/auth/device/token", nil, map[string]any{"device_code": second.get("device_code")}).get("code").(string), "device_denied")

	// Concurrent approvals and denials serialize in PostgreSQL and transition at most once.
	raced := e.POST("/v1/auth/device", nil, map[string]any{"name": "race"})
	raceCode := raced.get("user_code").(string)
	var beforeTokens int
	e.scan(&beforeTokens, "SELECT count(*) FROM api_tokens")
	var wg sync.WaitGroup
	var wins atomic.Int32
	for i := range 4 {
		wg.Go(func() {
			var r response
			if i == 3 {
				r = e.POST("/v1/auth/device/"+raceCode+"/deny", alice, nil)
			} else {
				r = e.POST("/v1/auth/device/"+raceCode+"/approve", alice, map[string]any{})
			}
			if r.status < 300 {
				wins.Add(1)
			}
		})
	}
	wg.Wait()
	expect(t, wins.Load(), int32(1))
	var afterTokens int
	e.scan(&afterTokens, "SELECT count(*) FROM api_tokens")
	if afterTokens-beforeTokens > 1 {
		t.Fatalf("concurrent device approvals issued %d tokens, want <= 1", afterTokens-beforeTokens)
	}
	e.run("auth.prune_devices")
}

func TestAuth_SSHKeysAreValidated(t *testing.T) {
	extended(t)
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

func TestAuth_AvatarsAreSquaredAndServed(t *testing.T) {
	extended(t)
	e := setup(t)
	admin, alice := e.admin(), e.alice()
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
	expect(t, header.Get("Cache-Control"), "public, max-age=31536000, immutable")
	expect(t, header.Get("Access-Control-Allow-Origin"), "*")
	expect(t, header.Get("Cross-Origin-Resource-Policy"), "cross-origin")
	expect(t, header.Get("Vary"), "Origin")
	expect(t, header.Get("X-Content-Type-Options"), "nosniff")
	etag := header.Get("ETag")
	expect(t, strings.HasPrefix(etag, `"`), true, etag)
	config, err := png.DecodeConfig(bytes.NewReader(image))
	if err != nil || config.Width != 256 || config.Height != 256 {
		t.Fatalf("got %v, %v", config, err)
	}

	// Unversioned or stale ?v= revalidates rather than caching immutably; matching ETag returns 304.
	avatarBase, _, _ := strings.Cut(served, "?")
	unversioned := e.GET(avatarBase, nil)
	expect(t, unversioned.status, http.StatusOK)
	expect(t, unversioned.header.Get("Cache-Control"), "public, max-age=60, must-revalidate")
	stale := e.GET(avatarBase+"?v=999", nil)
	expect(t, stale.status, http.StatusOK)
	expect(t, stale.header.Get("Cache-Control"), "public, max-age=60, must-revalidate")
	notModified := e.GET(served, headers{"If-None-Match": etag})
	expect(t, notModified.status, http.StatusNotModified)
	expect(t, notModified.header.Get("ETag"), etag)

	// Platform CDN URL prefixes public avatar URLs.
	cdnSet := e.PATCH("/v1/settings/platform", admin, map[string]any{"cdn_url": "https://cdn.example.com/"})
	expect(t, cdnSet.status, http.StatusOK, cdnSet.body)
	expect(t, e.GET("/v1/users/me", alice).get("avatar_url"), any("https://cdn.example.com"+served))
	expect(t, e.PATCH("/v1/settings/platform", admin, map[string]any{"cdn_url": ""}).status, http.StatusOK)
	expect(t, e.GET("/v1/users/me", alice).get("avatar_url"), any(served))

	status, _, _ = e.raw(http.MethodPut, "/v1/users/me/avatar", alice, "image/png", []byte("not an image"))
	expect(t, status, http.StatusUnprocessableEntity)
	expect(t, e.DELETE("/v1/users/me/avatar", alice).status, http.StatusOK)
	expect(t, e.GET("/v1/users/me", alice).get("avatar_url"), nil)
	status, _, _ = e.raw(http.MethodGet, served, nil, "", nil)
	expect(t, status, http.StatusNotFound)
}

func TestAuth_LanguageIsRemembered(t *testing.T) {
	extended(t)
	e := setup(t)
	alice := e.alice()
	expect(t, e.GET("/v1/users/me", alice).get("locale").(string), "")
	expect(t, e.PATCH("/v1/users/me", alice, map[string]any{"locale": "zh"}).get("locale").(string), "zh")
	expect(t, e.PATCH("/v1/users/me", alice, map[string]any{"locale": "xx"}).status, http.StatusUnprocessableEntity)
	expect(t, e.GET("/v1/users/me", alice).get("locale").(string), "zh")
}

func TestAuth_TOTPGuardsPasswordSignIn(t *testing.T) {
	e := setup(t)
	alice := e.alice()
	expect(t, e.POST("/v1/users/me/mfa/totp", alice, nil).get("code").(string), "reauth_required")
	e.confirm(alice, "alice-password")
	setup := e.POST("/v1/users/me/mfa/totp", alice, nil)
	secret := setup.get("secret").(string)
	expect(t, strings.HasPrefix(setup.get("uri").(string), "otpauth://totp/"), true)
	expect(t, e.POST("/v1/users/me/mfa/totp/confirm", alice, map[string]any{"code": "000000"}).status, 401)
	now := time.Now()
	code, _ := totp.GenerateCode(secret, now)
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
	next, _ := totp.GenerateCode(secret, now.Add(30*time.Second))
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
	good, _ := totp.GenerateCode(secret, now.Add(-30*time.Second))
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

func TestAuth_ReplacingTOTPNeedsConfirmation(t *testing.T) {
	extended(t)
	e := setup(t)
	alice := e.alice()
	enroll := func(h headers) response {
		setup := e.POST("/v1/users/me/mfa/totp", h, nil)
		if setup.status != http.StatusOK {
			return setup
		}
		code, _ := totp.GenerateCode(setup.get("secret").(string), time.Now())
		return e.POST("/v1/users/me/mfa/totp/confirm", h, map[string]any{"code": code})
	}
	expect(t, enroll(alice).get("code"), "reauth_required")
	other := e.login("alice", "alice-password")
	e.confirm(alice, "alice-password")
	expect(t, enroll(alice).status, http.StatusOK)
	// Another unconfirmed session cannot swap the authenticator for one of its own.
	replaced := enroll(other)
	expect(t, replaced.status, http.StatusForbidden)
	expect(t, replaced.get("code"), "reauth_required")
	e.confirm(other, "alice-password")
	expect(t, enroll(other).status, http.StatusOK)
}

func TestAuth_WebAuthnNeedsTheExternalURL(t *testing.T) {
	extended(t)
	e := setup(t)
	alice := e.alice()
	expect(t, e.POST("/v1/users/me/mfa/webauthn/options", alice, nil).get("code").(string), "reauth_required")
	e.confirm(alice, "alice-password")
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

func TestAuth_IdentitiesAreLinkedAndUnlinked(t *testing.T) {
	e := setup(t)
	p := newIDP(t, e)
	alice := e.alice()
	p.add("a1", map[string]any{"id": 7, "account": "alice-upstream", "org": map[string]any{"id": "26000"}})

	expect(t, e.POST("/v1/users/me/identities/sso", alice, nil).get("code").(string), "reauth_required")
	e.confirm(alice, "alice-password")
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
	for code, wantErr := range map[string]string{"m1": "reauth_mismatch", "a2": ""} {
		confirming := e.POST("/v1/auth/confirm/sso", alice, map[string]any{"provider": "sso", "next": "/profile/tokens"})
		expect(t, confirming.status, http.StatusOK, confirming.body)
		asked, _ := url.Parse(confirming.get("url").(string))
		expect(t, asked.Query().Get("prompt"), "login")
		back := e.GET("/v1/auth/oidc/sso/callback?"+url.Values{"code": {code}, "state": {asked.Query().Get("state")}}.Encode(), browser(confirming))
		landed, _ := url.Parse(back.header.Get("Location"))
		expect(t, landed.Path, "/profile/tokens")
		expect(t, landed.Query().Get("error"), wantErr)
	}
	// Cancelling at the IdP during SSO re-auth also returns to flow.Next with oidc_denied.
	cancelled := e.POST("/v1/auth/confirm/sso", alice, map[string]any{"provider": "sso", "next": "/profile?tab=developer"})
	expect(t, cancelled.status, http.StatusOK, cancelled.body)
	cancelledAsked, _ := url.Parse(cancelled.get("url").(string))
	cancelledBack := e.GET("/v1/auth/oidc/sso/callback?"+url.Values{"error": {"access_denied"}, "state": {cancelledAsked.Query().Get("state")}}.Encode(), browser(cancelled))
	cancelledLanded, _ := url.Parse(cancelledBack.header.Get("Location"))
	expect(t, cancelledLanded.Path, "/profile")
	expect(t, cancelledLanded.Query().Get("tab"), "developer")
	expect(t, cancelledLanded.Query().Get("error"), "oidc_denied")

	// Linking an identity already owned by another account redirects back to the profile security tab.
	bob := e.user("bob")
	e.confirm(bob, "bob-password")
	bobStart := e.POST("/v1/users/me/identities/sso", bob, nil)
	expect(t, bobStart.status, http.StatusOK, bobStart.body)
	bobAuth, _ := url.Parse(bobStart.get("url").(string))
	bobBack := e.GET("/v1/auth/oidc/sso/callback?"+url.Values{"code": {"a1"}, "state": {bobAuth.Query().Get("state")}}.Encode(), browser(bobStart))
	bobLanded, _ := url.Parse(bobBack.header.Get("Location"))
	expect(t, bobLanded.Path, "/profile")
	expect(t, bobLanded.Query().Get("tab"), "security")
	expect(t, bobLanded.Query().Get("error"), "oidc_identity_taken")
	expect(t, e.GET("/v1/auth/confirm", alice).get("until") != nil, true)

	// The upstream account now signs in as alice, whatever its name.
	_, query := e.signIn("a1")
	tokens := e.exchange(query.Get("ticket"))
	expect(t, e.GET("/v1/users/me", bearer(tokens.body)).get("username").(string), "alice")

	expect(t, e.DELETE("/v1/users/me/identities/sso", alice).status, http.StatusNoContent)
	expect(t, len(e.GET("/v1/users/me/identities", alice).body.([]any)), 0)
}

func TestAuth_IdentityLinkRequiresLiveInitiatingSession(t *testing.T) {
	e := setup(t)
	p := newIDP(t, e)
	alice := e.alice()
	for _, code := range []string{"first", "second"} {
		p.add(code, map[string]any{"id": code, "account": code, "org": map[string]any{"id": "26000"}})
	}
	const path = "/v1/users/me/identities/sso"
	link := func(code string) func() string {
		t.Helper()
		start := e.POST(path, alice, nil)
		expect(t, start.status, http.StatusOK, start.body)
		authURL, err := url.Parse(start.get("url").(string))
		if err != nil {
			t.Fatal(err)
		}
		query := url.Values{"code": {code}, "state": {authURL.Query().Get("state")}}
		return func() string {
			back := e.GET("/v1/auth/oidc/sso/callback?"+query.Encode(), browser(start))
			landing, err := url.Parse(back.header.Get("Location"))
			if err != nil {
				t.Fatal(err)
			}
			return landing.Query().Get("error")
		}
	}
	e.confirm(alice, "alice-password")
	id := e.GET("/v1/users/me", alice).get("id")
	staleSession := link("first")
	sid := e.GET("/v1/users/me/sessions", alice).get(0, "id").(string)
	expect(t, e.DELETE("/v1/users/me/sessions/"+sid, alice).status, http.StatusNoContent)
	expect(t, staleSession(), "invalid_token")

	alice = e.login("alice", "alice-password")
	e.confirm(alice, "alice-password")
	staleVersion := link("first")
	e.exec("UPDATE users SET credentials_version = credentials_version + 1 WHERE id = $1", id)
	expect(t, staleVersion(), "invalid_token")

	alice = e.login("alice", "alice-password")
	e.confirm(alice, "alice-password")
	expect(t, len(e.GET("/v1/users/me/identities", alice).body.([]any)), 0)
	first, second := link("first"), link("second")
	results := make(chan string, 2)
	var wg sync.WaitGroup
	wg.Go(func() { results <- first() })
	wg.Go(func() { results <- second() })
	wg.Wait()
	a, b := <-results, <-results
	if a != "" {
		a, b = b, a
	}
	expect(t, a, "")
	expect(t, b, "oidc_already_linked")
	expect(t, len(e.GET("/v1/users/me/identities", alice).body.([]any)), 1)
	e.exec("UPDATE users SET password_hash = NULL WHERE id = $1", id)
	expect(t, e.DELETE(path, alice).get("code"), any("last_sign_in"))
}

func TestAuth_ProvidersMayRefuseToCreateAccounts(t *testing.T) {
	extended(t)
	e := setup(t)
	p := newIDP(t, e)
	root := e.admin()
	saved := e.PATCH("/v1/settings/auth", root, map[string]any{"providers": []any{map[string]any{
		"name": "sso", "client_id": "idekube", "client_secret": "s3cret", "allow_private_networks": true, "issuer": p.server.URL,
		"userinfo_path": "entities[0]", "username_path": "account", "subject_path": "id", "auto_create": false,
	}}})
	expect(t, saved.status, 200, saved.body)
	p.add("x", map[string]any{"id": 9, "account": "stranger"})
	_, landed := e.signIn("x")
	expect(t, landed.Get("error"), "oidc_no_account")
}

// Making another way in, an API token or an SSH key, asks the session's
// account to confirm who it is again first, which counts for a while.
func TestAuth_AnotherWayInAsksWhoYouAreAgain(t *testing.T) {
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
func TestAuth_ForgottenPasswordIsResetByEmail(t *testing.T) {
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
