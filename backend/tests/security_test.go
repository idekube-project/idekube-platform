package tests

import (
	"bufio"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"

	"github.com/idekube-project/idekube-platform/backend/core/guard"
)

func (e *env) security(change func(*guard.Settings)) {
	e.t.Helper()
	cfg := guard.Section.Get()
	e.t.Cleanup(func() { guard.Section.Set(cfg) })
	changed := cfg
	change(&changed)
	guard.Section.Set(changed)
}

func login(username, password string, extra ...string) map[string]any {
	body := map[string]any{"username": username, "password": password}
	if len(extra) > 0 {
		body["captcha"] = extra[0]
	}
	return body
}

func TestRequestsAreLimitedPerAddressExceptForTheIngress(t *testing.T) {
	e := setup(t)
	e.security(func(s *guard.Settings) { s.AddressRequests = 3 })
	for range 3 {
		expect(t, e.GET("/v1/meta", nil).status, http.StatusOK)
	}
	refused := e.GET("/v1/meta", nil)
	expect(t, refused.status, http.StatusTooManyRequests)
	expect(t, refused.get("code").(string), "too_many_requests")
	if refused.header.Get("Retry-After") == "" {
		t.Error("a refusal says when to come back")
	}
	// The ingress authorizes every request of every workspace; it is never limited.
	expect(t, e.GET("/v1/auth/workspace", nil).status, http.StatusUnauthorized)
}

func TestEveryResponseIsGuarded(t *testing.T) {
	e := setup(t)
	r := e.GET("/v1/meta", nil)
	for header, want := range map[string]string{
		"X-Content-Type-Options": "nosniff", "X-Frame-Options": "DENY", "Cache-Control": "no-store",
	} {
		expect(t, r.header.Get(header), want)
	}
	if len(r.header.Get("X-Request-ID")) == 0 {
		t.Error("every response carries its request id")
	}
	expect(t, e.GET("/v1/nowhere", nil).header.Get("X-Content-Type-Options"), "nosniff")
}

func TestGuessingAPasswordMakesTheAccountWait(t *testing.T) {
	e := setup(t)
	e.security(func(s *guard.Settings) { s.AccountFailures = 3 })
	root := e.admin()
	e.alice()
	for range 3 {
		expect(t, e.POST("/v1/auth/login", nil, login("alice", "wrong")).status, http.StatusUnauthorized)
	}
	waiting := e.POST("/v1/auth/login", nil, login("alice", "alice-password"))
	expect(t, waiting.status, http.StatusTooManyRequests, waiting.body)
	expect(t, waiting.get("code").(string), "too_many_attempts")

	id := e.GET("/v1/users?q=alice", root).get("items", 0, "id").(string)
	expect(t, e.GET("/v1/users/"+id+"/sign-in", root).get("blocked").(bool), true)
	expect(t, e.DELETE("/v1/users/"+id+"/sign-in/failures", root).status, http.StatusNoContent)
	expect(t, e.GET("/v1/users/"+id+"/sign-in", root).get("blocked").(bool), false)
	expect(t, e.POST("/v1/auth/login", nil, login("alice", "alice-password")).status, http.StatusOK)
	expect(t, e.GET("/v1/audit?action=user.unblock", root).get("total").(json.Number).String(), "1")
}

func TestGuessingFromOneAddressMakesItWait(t *testing.T) {
	e := setup(t)
	e.security(func(s *guard.Settings) { s.AddressFailures = 2 })
	e.alice()
	expect(t, e.POST("/v1/auth/login", nil, login("nobody", "x")).status, http.StatusUnauthorized)
	expect(t, e.POST("/v1/auth/login", nil, login("someone", "y")).status, http.StatusUnauthorized)
	expect(t, e.POST("/v1/auth/login", nil, login("alice", "alice-password")).get("code").(string), "too_many_attempts")
}

func TestCodesAreGuessedLikePasswordsAcrossTickets(t *testing.T) {
	e := setup(t)
	alice := e.alice()
	secret := e.POST("/v1/users/me/mfa/totp", alice, nil).get("secret").(string)
	code, _ := totp.GenerateCode(secret, time.Now())
	expect(t, e.POST("/v1/users/me/mfa/totp/confirm", alice, map[string]any{"code": code}).status, http.StatusOK)
	e.security(func(s *guard.Settings) { s.AccountFailures = 4 })

	// Each sign-in takes a guess, and so does each code: a known password
	// does not buy fresh tickets to guess codes with.
	for range 2 {
		ticket := e.POST("/v1/auth/login", nil, login("alice", "alice-password")).get("mfa", "ticket").(string)
		verify := map[string]any{"ticket": ticket, "method": "totp", "code": "000000"}
		expect(t, e.POST("/v1/auth/mfa/verify", nil, verify).status, http.StatusUnauthorized)
	}
	expect(t, e.POST("/v1/auth/login", nil, login("alice", "alice-password")).get("code").(string), "too_many_attempts")
}

// turnstile answers like Cloudflare: the token "good" passes for the sign-in.
func (e *env) turnstile(mode string) {
	e.t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil || r.Form.Get("secret") != "secret" {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"success": r.Form.Get("response") == "good", "action": "login", "error-codes": []string{},
		})
	}))
	e.t.Cleanup(server.Close)
	e.app.Deps.Guard.TurnstileURL = server.URL
	e.security(func(s *guard.Settings) {
		s.AccountFailures = 2
		s.Turnstile = guard.Turnstile{Mode: mode, SiteKey: "site", SecretKey: "secret"}
	})
}

func TestAnAccountGuessedAtIsChallengedInstead(t *testing.T) {
	e := setup(t)
	e.alice()
	e.turnstile("failures")
	expect(t, e.GET("/v1/meta", nil).get("turnstile", "site_key").(string), "site")
	for range 2 {
		expect(t, e.POST("/v1/auth/login", nil, login("alice", "wrong")).status, http.StatusUnauthorized)
	}
	expect(t, e.POST("/v1/auth/login", nil, login("alice", "alice-password")).get("code").(string), "captcha_required")
	expect(t, e.POST("/v1/auth/login", nil, login("alice", "alice-password", "bad")).get("code").(string), "captcha_invalid")
	passed := e.POST("/v1/auth/login", nil, login("alice", "alice-password", "good"))
	expect(t, passed.status, http.StatusOK, passed.body)
	// Signed in: the account no longer needs a challenge.
	expect(t, e.POST("/v1/auth/login", nil, login("alice", "alice-password")).status, http.StatusOK)
}

func TestAChallengeThatCannotBeCheckedIsNotPassed(t *testing.T) {
	e := setup(t)
	e.turnstile("always")
	expect(t, e.POST("/v1/auth/login", nil, login("admin", "admin-password")).get("code").(string), "captcha_required")
	e.app.Deps.Guard.TurnstileURL = "http://127.0.0.1:1"
	refused := e.POST("/v1/auth/login", nil, login("admin", "admin-password", "good"))
	expect(t, refused.status, http.StatusServiceUnavailable, refused.body)
	expect(t, refused.get("code").(string), "captcha_unavailable")
}

func TestATurnstileWithoutKeysIsRefused(t *testing.T) {
	e := setup(t)
	r := e.PATCH("/v1/settings/security", e.admin(), map[string]any{"turnstile": map[string]any{"mode": "always"}})
	expect(t, r.status, http.StatusUnprocessableEntity, r.body)
}

func TestTheAuditLogIsExportedAndPrunedInBatches(t *testing.T) {
	e := setup(t)
	root := e.admin()
	e.alice()
	r, err := http.NewRequestWithContext(e.ctx, http.MethodGet, e.server.URL+"/v1/audit/export?action=user.", nil)
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Authorization", root["Authorization"])
	response, err := e.client.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	expect(t, response.Header.Get("Content-Type"), "application/x-ndjson")
	lines := bufio.NewScanner(response.Body)
	actions := []string{}
	for lines.Scan() {
		var record map[string]any
		if err := json.Unmarshal(lines.Bytes(), &record); err != nil {
			t.Fatal(err)
		}
		actions = append(actions, record["action"].(string))
	}
	// The bootstrap administrator, then alice.
	expect(t, strings.Join(actions, ","), "user.create,user.create")
	expect(t, e.GET("/v1/audit?action=audit.export", root).get("total").(json.Number).String(), "1")

	e.exec(`INSERT INTO audit_logs (at, actor_name, action) SELECT now() - interval '400 days', 'old', 'old.thing'
		FROM generate_series(1, 12000)`)
	e.run("audit.prune")
	expect(t, e.GET("/v1/audit?action=old.", root).get("total").(json.Number).String(), "0")
}
