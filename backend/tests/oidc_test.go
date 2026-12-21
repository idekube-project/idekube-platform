package tests

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

// idp is an identity provider that signs in whoever people[code] says.
type idp struct {
	checkPool atomic.Bool
	server    *httptest.Server
	mu        sync.Mutex
	people    map[string]map[string]any
}

func (p *idp) add(code string, person map[string]any) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.people[code] = person
}

func newIDP(t *testing.T, e *env) *idp {
	p := &idp{people: map[string]map[string]any{}}
	p.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if p.checkPool.Load() {
			if held := e.app.Deps.Pool.Stat().AcquiredConns(); held != 0 {
				t.Errorf("%s held %d PostgreSQL connections", r.URL.Path, held)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			_ = json.NewEncoder(w).Encode(map[string]string{
				"issuer":                 p.server.URL,
				"authorization_endpoint": p.server.URL + "/authorize",
				"token_endpoint":         p.server.URL + "/token",
				"userinfo_endpoint":      p.server.URL + "/userinfo",
			})
		case "/token":
			_ = r.ParseForm()
			if r.PostForm.Get("client_secret") != "s3cret" || r.PostForm.Get("code_verifier") == "" {
				http.Error(w, "bad client", http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"access_token": r.PostForm.Get("code")})
		default:
			p.mu.Lock()
			person := p.people[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")]
			p.mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"entities": []any{person}})
		}
	}))
	t.Cleanup(p.server.Close)
	root := e.admin()
	e.PATCH("/v1/settings/platform", root, map[string]any{"external_url": "https://idekube.example.org"})
	saved := e.PATCH("/v1/settings/auth", root, map[string]any{"providers": []any{map[string]any{
		"name": "sso", "client_id": "idekube", "client_secret": "s3cret", "allow_private_networks": true, "issuer": p.server.URL,
		"userinfo_path": "entities[0]", "username_path": "account", "subject_path": "id",
		"user_filter": map[string]any{"org.id": "26000"},
	}}})
	expect(t, saved.status, 200, saved.body)
	return p
}

func (e *env) signIn(code string) (string, url.Values) {
	e.t.Helper()
	started := e.GET("/v1/auth/oidc/sso/login?next=/volumes", nil)
	expect(e.t, started.status, http.StatusTemporaryRedirect, started.body)
	authorize, _ := url.Parse(started.header.Get("Location"))
	query := authorize.Query()
	expect(e.t, authorize.Path, "/authorize")
	expect(e.t, query.Get("code_challenge_method"), "S256")
	expect(e.t, query.Get("redirect_uri"), "https://idekube.example.org/v1/auth/oidc/sso/callback")
	done := e.GET("/v1/auth/oidc/sso/callback?"+url.Values{"code": {code}, "state": {query.Get("state")}}.Encode(), browser(started))
	landed, _ := url.Parse(done.header.Get("Location"))
	return landed.Path, landed.Query()
}

func (e *env) exchange(ticket string) response {
	return e.POST("/v1/auth/exchange", nil, map[string]any{"ticket": ticket})
}

func TestAuth_FirstSignInCreatesUserAndLaterOnesReuseIt(t *testing.T) {
	e := setup(t)
	p := newIDP(t, e)
	p.checkPool.Store(true)
	p.add("c1", map[string]any{"id": 42, "account": "carol", "email": "carol@example.org", "org": map[string]any{"id": "26000"}})
	path, landed := e.signIn("c1")
	expect(t, path, "/login/callback")
	expect(t, landed.Get("next"), "/volumes")
	tokens := e.exchange(landed.Get("ticket"))
	me := e.GET("/v1/users/me", headers{"Authorization": "Bearer " + tokens.get("access_token").(string)})
	expect(t, me.get("username").(string), "carol")
	expect(t, me.get("email").(string), "carol@example.org")
	expect(t, me.get("roles", 0).(string), "user")
	expect(t, me.get("has_password").(bool), false)
	// A ticket is single-use.
	expect(t, e.exchange(landed.Get("ticket")).status, 401)

	// The subject, not the username, identifies the account.
	p.add("c2", map[string]any{"id": 42, "account": "carol-renamed", "org": map[string]any{"id": "26000"}})
	_, landed = e.signIn("c2")
	if landed.Get("ticket") == "" {
		t.Fatalf("sign-in refused: %v", landed)
	}
	expect(t, num(e.GET("/v1/users?q=carol", e.admin()).get("total")), 1)
}

func TestAuth_SignInIsRefused(t *testing.T) {
	e := setup(t)
	p := newIDP(t, e)
	p.add("outsider", map[string]any{"id": 1, "account": "mallory", "org": map[string]any{"id": "1"}})
	_, landed := e.signIn("outsider")
	expect(t, landed.Get("error"), "oidc_filtered")

	// An identity is its provider's alone: one named as a local account, with
	// or without a password, gets an account of its own, named after its
	// provider, and never a password.
	root := e.admin()
	expect(t, e.POST("/v1/users", root, map[string]any{"username": "dave", "roles": []string{"admin"}}).status, http.StatusCreated)
	for code, name := range map[string]string{"impostor": "admin", "dave": "dave"} {
		p.add(code, map[string]any{"id": len(code), "account": name, "org": map[string]any{"id": "26000"}})
		_, landed = e.signIn(code)
		tokens := e.exchange(landed.Get("ticket"))
		signedIn := headers{"Authorization": "Bearer " + tokens.get("access_token").(string)}
		me := e.GET("/v1/users/me", signedIn)
		expect(t, me.get("username").(string), name+"@sso")
		expect(t, me.get("source").(string), "oidc:sso")
		expect(t, me.get("roles", 0).(string), "user")
		expect(t, e.PATCH("/v1/users/me", signedIn, map[string]any{"new_password": "a-password-of-its-own"}).get("code"),
			"external_account")
	}
	for _, u := range e.GET("/v1/users?q=dave", root).get("items").([]any) {
		if dig(u, "username") == "dave" {
			expect(t, dig(u, "source").(string), "local")
		}
	}

	// First sign-ins of one identity, racing, make one account.
	signedIn := make(chan string, 8)
	var wg sync.WaitGroup
	for i := range cap(signedIn) {
		code := fmt.Sprintf("erin-%d", i)
		p.add(code, map[string]any{"id": 100, "account": "erin", "org": map[string]any{"id": "26000"}})
		wg.Go(func() {
			_, landed := e.signIn(code)
			signedIn <- cmp.Or(landed.Get("error"), "signed in")
		})
	}
	wg.Wait()
	close(signedIn)
	for outcome := range signedIn {
		expect(t, outcome, "signed in")
	}
	expect(t, num(e.GET("/v1/users?q=erin", root).get("total")), 1)

	// A sign-in someone started does not finish in another browser, e.g.
	// one sent a link to it.
	started := e.GET("/v1/auth/oidc/sso/login", nil)
	authorize, _ := url.Parse(started.header.Get("Location"))
	elsewhere := e.GET("/v1/auth/oidc/sso/callback?code=dave&state="+url.QueryEscape(authorize.Query().Get("state")), nil)
	location, _ := url.Parse(elsewhere.header.Get("Location"))
	expect(t, location.Query().Get("error"), "oidc_state")

	replayed := e.GET("/v1/auth/oidc/sso/callback?code=dave&state=forged", nil)
	location, _ = url.Parse(replayed.header.Get("Location"))
	expect(t, location.Query().Get("error"), "oidc_state")
}

func TestAuth_FailedSignInLeavesNothingBehind(t *testing.T) {
	extended(t)
	e := setup(t)
	p := newIDP(t, e)
	// A disabled account's identity is refused, and nothing is made for it.
	p.add("erin", map[string]any{"id": 4, "account": "erin", "org": map[string]any{"id": "26000"}})
	_, landed := e.signIn("erin")
	id := e.GET("/v1/users/me", headers{"Authorization": "Bearer " + e.exchange(landed.Get("ticket")).get("access_token").(string)}).get("id").(string)
	expect(t, e.PATCH("/v1/users/"+id, e.admin(), map[string]any{"status": "disabled"}).status, http.StatusOK)
	p.add("erin-again", map[string]any{"id": 4, "account": "erin", "org": map[string]any{"id": "26000"}})
	_, landed = e.signIn("erin-again")
	expect(t, landed.Get("error"), "account_inactive")
	var identities, accounts int
	e.scan(&identities, "SELECT count(*) FROM user_identities")
	e.scan(&accounts, "SELECT count(*) FROM users WHERE username LIKE 'erin%'")
	expect(t, identities, 1)
	expect(t, accounts, 1)
}

func TestAuth_OIDCTokenEndpointSupportsBasicAndPostAuth(t *testing.T) {
	for _, mode := range []string{"basic", "post"} {
		t.Run(mode, func(t *testing.T) {
			e := setup(t)
			var server *httptest.Server
			server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/.well-known/openid-configuration":
					_ = json.NewEncoder(w).Encode(map[string]string{
						"issuer":                 server.URL,
						"authorization_endpoint": server.URL + "/authorize",
						"token_endpoint":         server.URL + "/token",
						"userinfo_endpoint":      server.URL + "/userinfo",
					})
				case "/token":
					_ = r.ParseForm()
					if r.PostForm.Get("code_verifier") == "" {
						http.Error(w, "missing pkce", http.StatusBadRequest)
						return
					}
					switch mode {
					case "basic":
						id, secret, ok := r.BasicAuth()
						if !ok || id != "idekube" || secret != "s3cret" {
							http.Error(w, "basic auth required", http.StatusUnauthorized)
							return
						}
					case "post":
						if _, _, hasBasic := r.BasicAuth(); hasBasic || r.PostForm.Get("client_id") != "idekube" || r.PostForm.Get("client_secret") != "s3cret" {
							http.Error(w, "post auth required", http.StatusUnauthorized)
							return
						}
					}
					_ = json.NewEncoder(w).Encode(map[string]string{"access_token": r.PostForm.Get("code")})
				default:
					_ = json.NewEncoder(w).Encode(map[string]any{
						"sub":                "sub-" + mode,
						"preferred_username": "user-" + mode,
						"email":              "user-" + mode + "@example.org",
						"name":               "User " + mode,
					})
				}
			}))
			t.Cleanup(server.Close)
			root := e.admin()
			e.PATCH("/v1/settings/platform", root, map[string]any{"external_url": "https://idekube.example.org"})
			saved := e.PATCH("/v1/settings/auth", root, map[string]any{"providers": []any{map[string]any{
				"name": "sso", "client_id": "idekube", "client_secret": "s3cret", "allow_private_networks": true, "issuer": server.URL,
			}}})
			expect(t, saved.status, http.StatusOK, saved.body)
			path, landed := e.signIn("code-" + mode)
			expect(t, path, "/login/callback")
			tokens := e.exchange(landed.Get("ticket"))
			expect(t, tokens.status, http.StatusOK, tokens.body)
			me := e.GET("/v1/users/me", headers{"Authorization": "Bearer " + tokens.get("access_token").(string)})
			expect(t, me.get("username").(string), "user-"+mode)
			expect(t, me.get("source").(string), "oidc:sso")
		})
	}
}
