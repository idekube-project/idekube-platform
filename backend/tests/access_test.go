package tests

import (
	"net/http"
	"strings"
	"testing"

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
