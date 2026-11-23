package tests

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"
)

func (e *env) security(patch map[string]any) {
	e.t.Helper()
	r := e.PATCH("/v1/settings/security", e.admin(), patch)
	expect(e.t, r.status, http.StatusOK, r.body)
}

func login(username, password string, extra ...string) map[string]any {
	body := map[string]any{"username": username, "password": password}
	if len(extra) > 0 {
		body["captcha"] = extra[0]
	}
	return body
}

func TestRequestsAreLimitedPerAddressExceptForProbes(t *testing.T) {
	e := setup(t)
	e.security(map[string]any{"address_requests_per_minute": 3})
	// A client of its own, past the trusted proxy the tests come from.
	client := headers{"X-Forwarded-For": "203.0.113.9"}
	for range 3 {
		expect(t, e.GET("/v1/meta", client).status, http.StatusOK)
	}
	refused := e.GET("/v1/meta", client)
	expect(t, refused.status, http.StatusTooManyRequests)
	expect(t, refused.get("code").(string), "too_many_requests")
	if refused.header.Get("Retry-After") == "" {
		t.Error("a refusal says when to come back")
	}
	// Probes are not part of the API.
	expect(t, e.GET("/healthz", nil).status, http.StatusOK)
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
	e.security(map[string]any{"account_failures": 3})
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
	e.security(map[string]any{"address_failures": 2})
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
	e.security(map[string]any{"account_failures": 4})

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
	e.security(map[string]any{
		"account_failures": 2,
		"turnstile":        map[string]any{"mode": mode, "site_key": "site", "secret_key": "secret"},
	})
}

func TestAnAccountGuessedAtIsChallengedInstead(t *testing.T) {
	e := setup(t)
	e.alice()
	e.turnstile("failures")
	expect(t, e.GET("/v1/meta", nil).get("auth", "turnstile", "site_key").(string), "site")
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

// Failed sign-ins, many at once, record their failures without holding a
// connection each while they wait for another: more of them than the pool
// holds connections all end.
func TestManyFailedSignInsDoNotExhaustThePool(t *testing.T) {
	e := setup(t)
	ctx, cancel := context.WithTimeout(e.ctx, 20*time.Second)
	defer cancel()
	statuses := make(chan int, 24)
	var wg sync.WaitGroup
	for i := range cap(statuses) {
		wg.Go(func() {
			raw, _ := json.Marshal(login(fmt.Sprintf("nobody-%d", i), "nope"))
			req, _ := http.NewRequestWithContext(ctx, http.MethodPost, e.server.URL+"/v1/auth/login", bytes.NewReader(raw))
			req.Header.Set("Content-Type", "application/json")
			resp, err := e.client.Do(req)
			if err != nil {
				statuses <- 0
				return
			}
			_ = resp.Body.Close()
			statuses <- resp.StatusCode
		})
	}
	wg.Wait()
	close(statuses)
	for status := range statuses {
		expect(t, status, http.StatusUnauthorized)
	}
	expect(t, num(e.GET("/v1/audit?action=auth.login_failed", e.admin()).get("total")), int64(cap(statuses)))
}
