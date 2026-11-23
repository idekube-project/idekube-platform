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
	"testing"
)

// idp is an identity provider that signs in whoever people[code] says.
type idp struct {
	server *httptest.Server
	mu     sync.Mutex
	people map[string]map[string]any
}

func (p *idp) add(code string, person map[string]any) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.people[code] = person
}

func newIDP(t *testing.T, e *env) *idp {
	p := &idp{people: map[string]map[string]any{}}
	p.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			_ = json.NewEncoder(w).Encode(map[string]string{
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
		"name": "sso", "client_id": "idekube", "client_secret": "s3cret", "issuer": p.server.URL,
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

func TestFirstSignInCreatesTheUserAndLaterOnesReuseIt(t *testing.T) {
	e := setup(t)
	p := newIDP(t, e)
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

func TestSignInIsRefused(t *testing.T) {
	e := setup(t)
	p := newIDP(t, e)
	p.add("outsider", map[string]any{"id": 1, "account": "mallory", "org": map[string]any{"id": "1"}})
	_, landed := e.signIn("outsider")
	expect(t, landed.Get("error"), "oidc_filtered")

	// An upstream account must not take over a local password account of the same name.
	p.add("impostor", map[string]any{"id": 2, "account": "admin", "org": map[string]any{"id": "26000"}})
	_, landed = e.signIn("impostor")
	expect(t, landed.Get("error"), "oidc_username_taken")

	// An account provisioned without a password is linked on first sign-in.
	e.POST("/v1/users", e.admin(), map[string]any{"username": "dave", "roles": []string{"admin"}})
	p.add("dave", map[string]any{"id": 3, "account": "dave", "org": map[string]any{"id": "26000"}})
	_, landed = e.signIn("dave")
	tokens := e.exchange(landed.Get("ticket"))
	me := e.GET("/v1/users/me", headers{"Authorization": "Bearer " + tokens.get("access_token").(string)})
	expect(t, me.get("roles", 0).(string), "admin")

	// Once in use, whatever way in, it is not claimed by name again.
	p.add("dave-again", map[string]any{"id": 5, "account": "dave", "org": map[string]any{"id": "26000"}})
	_, landed = e.signIn("dave-again")
	expect(t, landed.Get("error"), "oidc_username_taken")

	// Of sign-ins racing to claim one account, a single one does.
	e.POST("/v1/users", e.admin(), map[string]any{"username": "erin"})
	claims := make(chan string, 8)
	var wg sync.WaitGroup
	for i := range cap(claims) {
		code := fmt.Sprintf("erin-%d", i)
		p.add(code, map[string]any{"id": 100 + i, "account": "erin", "org": map[string]any{"id": "26000"}})
		wg.Go(func() {
			_, landed := e.signIn(code)
			claims <- cmp.Or(landed.Get("error"), "claimed")
		})
	}
	wg.Wait()
	close(claims)
	outcomes := map[string]int{}
	for c := range claims {
		outcomes[c]++
	}
	expect(t, outcomes["claimed"], 1)
	expect(t, outcomes["oidc_username_taken"], cap(claims)-1)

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

func TestAFailedSignInLeavesNothingBehind(t *testing.T) {
	e := setup(t)
	p := newIDP(t, e)
	// Linking this provisioned account succeeds, then the disabled status refuses the sign-in.
	created := e.POST("/v1/users", e.admin(), map[string]any{"username": "erin"})
	e.PATCH("/v1/users/"+created.get("id").(string), e.admin(), map[string]any{"status": "disabled"})
	p.add("erin", map[string]any{"id": 4, "account": "erin", "org": map[string]any{"id": "26000"}})
	_, landed := e.signIn("erin")
	expect(t, landed.Get("error"), "account_inactive")
	var identities int
	if err := e.app.Deps.Pool.QueryRow(e.ctx, "SELECT count(*) FROM user_identities").Scan(&identities); err != nil {
		t.Fatal(err)
	}
	expect(t, identities, 0)
}
