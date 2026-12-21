package tests

import (
	"net/http"
	"strings"
	"testing"
	"time"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/worker"
)

func TestAuth_CookieSameSiteAndPartitioned(t *testing.T) {
	e := setup(t)
	root, alice, tmpl := e.admin(), e.alice(), e.template()
	remote := e.enroll("remote", "ws.example.org")
	id := e.workspace(alice, tmpl, nil)["id"].(string)
	e.reconcile()

	openAndTrade := func() (*http.Cookie, string) {
		t.Helper()
		opened := e.POST("/v1/workspaces/"+id+"/session", alice, map[string]any{"path": "/coder/"}).get("url").(string)
		_, ticket, ok := strings.Cut(opened, worker.TicketParam+"=")
		if !ok || ticket == "" {
			t.Fatalf("missing ticket in session URL %q", opened)
		}
		granted, err := remote.agent.Authorize(e.ctx, &workerv1.Authorize{Workspace: id, Ticket: ticket})
		if err != nil {
			t.Fatal(err)
		}
		expect(t, granted.Allowed, true)
		// Single-use ticket must not be accepted twice.
		replay, err := remote.agent.Authorize(e.ctx, &workerv1.Authorize{Workspace: id, Ticket: ticket})
		if err != nil {
			t.Fatal(err)
		}
		expect(t, replay.Allowed, false)
		cookie, err := http.ParseSetCookie(granted.SetCookie)
		if err != nil {
			t.Fatalf("ParseSetCookie(%q): %v", granted.SetCookie, err)
		}
		return cookie, granted.SetCookie
	}

	// Default access.cookie_same_site = "lax" emits SameSite=Lax without Partitioned.
	cookie, raw := openAndTrade()
	expect(t, cookie.Name, worker.SessionCookie)
	expect(t, cookie.SameSite, http.SameSiteLaxMode, raw)
	expect(t, cookie.Secure && cookie.HttpOnly, true, raw)
	expect(t, cookie.Partitioned, false, raw)

	// Invalid enum value is refused.
	expect(t, e.PATCH("/v1/settings/access", root, map[string]any{"cookie_same_site": "strict"}).status, http.StatusUnprocessableEntity)

	// Opt-in cookie_same_site = "none" on HTTPS emits SameSite=None; Secure; Partitioned.
	expect(t, e.PATCH("/v1/settings/access", root, map[string]any{"cookie_same_site": "none"}).status, http.StatusOK)
	cookie, raw = openAndTrade()
	expect(t, cookie.SameSite, http.SameSiteNoneMode, raw)
	expect(t, cookie.Secure && cookie.HttpOnly && cookie.Partitioned, true, raw)

	// The issued cookie still authorizes subsequent requests.
	byCookie, err := remote.agent.Authorize(e.ctx, &workerv1.Authorize{Workspace: id, Session: cookie.Value})
	if err != nil {
		t.Fatal(err)
	}
	expect(t, byCookie.Allowed, true)
	expect(t, byCookie.SetCookie, "")

	// Plain HTTP worker safely falls back to SameSite=Lax without Partitioned.
	e.exec("UPDATE workers SET scheme = 'http' WHERE id = $1", remote.id)
	cookie, raw = openAndTrade()
	expect(t, cookie.SameSite, http.SameSiteLaxMode, raw)
	expect(t, cookie.Secure, false, raw)
	expect(t, cookie.Partitioned, false, raw)
}

func TestAuth_CORSAllowedOrigins(t *testing.T) {
	e := setup(t)
	root := e.admin()

	rawReq := func(method, path, origin string) (int, http.Header) {
		t.Helper()
		req, err := http.NewRequestWithContext(e.ctx, method, e.server.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		resp, err := e.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		return resp.StatusCode, resp.Header.Clone()
	}

	// Off by default.
	status, hdr := rawReq(http.MethodGet, "/v1/meta", "https://portal.example.com")
	expect(t, status, http.StatusOK)
	expect(t, hdr.Get("Access-Control-Allow-Origin"), "")
	optStatus, _ := rawReq(http.MethodOptions, "/v1/meta", "https://portal.example.com")
	expect(t, optStatus, http.StatusMethodNotAllowed)

	// Rejects wildcards and non-origin URLs.
	for _, bad := range [][]string{{"*"}, {"https://*.example.com"}, {"https://portal.example.com/"}, {"https://portal.example.com/api"}} {
		expect(t, e.PATCH("/v1/settings/platform", root, map[string]any{"cors_allowed_origins": bad}).status,
			http.StatusUnprocessableEntity, bad)
	}

	// Exact origin allowlist enables CORS headers and 204 preflight without credentials.
	expect(t, e.PATCH("/v1/settings/platform", root, map[string]any{
		"cors_allowed_origins": []string{"https://portal.example.com"},
	}).status, http.StatusOK)

	status, hdr = rawReq(http.MethodGet, "/v1/meta", "https://portal.example.com")
	expect(t, status, http.StatusOK)
	expect(t, hdr.Get("Access-Control-Allow-Origin"), "https://portal.example.com")
	expect(t, hdr.Get("Vary"), "Origin")
	expect(t, hdr.Get("Access-Control-Allow-Credentials"), "")
	expect(t, hdr.Get("X-Frame-Options"), "DENY")

	status, hdr = rawReq(http.MethodOptions, "/v1/workspaces", "https://portal.example.com")
	expect(t, status, http.StatusNoContent)
	expect(t, hdr.Get("Access-Control-Allow-Origin"), "https://portal.example.com")
	expect(t, hdr.Get("Access-Control-Allow-Credentials"), "")
	expect(t, hdr.Get("X-Frame-Options"), "DENY")

	status, hdr = rawReq(http.MethodGet, "/v1/meta", "https://evil.example.com")
	expect(t, status, http.StatusOK)
	expect(t, hdr.Get("Access-Control-Allow-Origin"), "")
}

func TestAuth_WorkspaceCredentialsFollowParentAPIToken(t *testing.T) {
	e := setup(t)
	alice, root := e.alice(), e.admin()
	remote := e.enroll("remote", "ws.example.org")
	id := e.workspace(alice, e.template(), nil)["id"].(string)
	e.reconcile()
	account := e.GET("/v1/users/me", alice).get("id")
	path := "/v1/workspaces/" + id
	e.confirm(alice, "alice-password")
	created := e.POST("/v1/users/me/tokens", alice, map[string]any{"name": "workspace-client", "scopes": []string{"workspaces:write"}})
	expect(t, created.status, http.StatusCreated, created.body)
	tokenID := created.get("id").(string)
	client := headers{"Authorization": "Bearer " + created.get("token").(string)}
	ticket := func() string {
		t.Helper()
		r := e.POST(path+"/session", client, map[string]any{})
		expect(t, r.status, http.StatusOK, r.body)
		_, tok, found := strings.Cut(r.get("url").(string), worker.TicketParam+"=")
		expect(t, found, true)
		return tok
	}
	authorize := func(in *workerv1.Authorize, want bool) *workerv1.Authorized {
		t.Helper()
		in.Workspace = id
		got, err := remote.agent.Authorize(e.ctx, in)
		if err != nil {
			t.Fatal(err)
		}
		expect(t, got.Allowed, want)
		if want && got.ExpiresAt > time.Now().UnixMilli() {
			t.Fatal("API-token authorization can be reused by the gateway")
		}
		return got
	}
	tok := ticket()
	authorize(&workerv1.Authorize{Token: tok}, false)
	grant := authorize(&workerv1.Authorize{Ticket: tok}, true)
	cookie, err := http.ParseSetCookie(grant.SetCookie)
	if err != nil {
		t.Fatal(err)
	}
	byCookie := &workerv1.Authorize{Session: cookie.Value}
	byToken := &workerv1.Authorize{Token: e.POST(path+"/token", client, nil).get("token").(string)}
	authorize(byCookie, true)
	authorize(byToken, true)
	e.exec("UPDATE api_tokens SET scopes = ARRAY['workspaces:read'] WHERE id = $1", tokenID)
	authorize(byCookie, false)
	authorize(byToken, false)
	e.exec("UPDATE api_tokens SET scopes = ARRAY['workspaces:write'] WHERE id = $1", tokenID)
	blocked := &workerv1.Authorize{Ticket: ticket()}
	// No replica invalidation. A warm account must not outlive a primary state change.
	e.exec("UPDATE users SET status = 'disabled' WHERE id = $1", account)
	authorize(blocked, false)
	authorize(byCookie, false)
	e.exec("UPDATE users SET status = 'active' WHERE id = $1", account)
	unused := &workerv1.Authorize{Ticket: ticket()}
	e.exec("UPDATE api_tokens SET expires_at = now() - interval '1 minute' WHERE id = $1", tokenID)
	authorize(byCookie, false)
	authorize(byToken, false)
	authorize(unused, false)
	e.exec("UPDATE api_tokens SET expires_at = NULL WHERE id = $1", tokenID)
	authorize(byCookie, true)
	expect(t, e.DELETE("/v1/users/me/tokens/"+tokenID, alice).status, http.StatusNoContent)
	authorize(byCookie, false)
	authorize(byToken, false)
	authorize(unused, false)

	e.confirm(alice, "alice-password")
	second := e.POST("/v1/users/me/tokens", alice, map[string]any{"name": "second"})
	expect(t, second.status, http.StatusCreated)
	client["Authorization"] = "Bearer " + second.get("token").(string)
	before := &workerv1.Authorize{Ticket: ticket()}
	expect(t, e.DELETE("/v1/users/"+account.(string)+"/sessions", root).status, http.StatusNoContent)
	authorize(before, false)
	authorize(&workerv1.Authorize{Ticket: ticket()}, true)
}
