package canvas

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/security"
	"github.com/idekube-project/idekube-platform/backend/plugins/canvas/store"
)

func TestAPIGetEnforcesSameOriginPaginationAndNoRedirect(t *testing.T) {
	otherSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("cross-origin server must never receive bearer token")
		w.WriteHeader(http.StatusOK)
	}))
	defer otherSrv.Close()

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/redirect":
			http.Redirect(w, r, otherSrv.URL+"/steal", http.StatusFound)
		case "/cross-origin":
			w.Header().Set("Link", `<`+otherSrv.URL+`/page2>; rel="next"`)
			_, _ = w.Write([]byte(`[{"id":1}]`))
		case "/same-origin":
			w.Header().Set("Link", `<`+srv.URL+`/page2>; rel="next"`)
			_, _ = w.Write([]byte(`[{"id":1}]`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	var items []map[string]any
	if _, err := apiGet(t.Context(), srv.URL+"/redirect", "tok", &items); err == nil {
		t.Fatal("expected redirect to fail instead of forwarding bearer token")
	}
	if _, err := apiGet(t.Context(), srv.URL+"/cross-origin", "tok", &items); err == nil {
		t.Fatal("expected cross-origin Link rel=next to be rejected")
	}
	next, err := apiGet(t.Context(), srv.URL+"/same-origin", "tok", &items)
	if err != nil || next != srv.URL+"/page2" {
		t.Fatalf("same-origin Link next = (%q, %v), want (%q, nil)", next, err, srv.URL+"/page2")
	}
}

func TestRegistrationSSRFAndGenericErrors(t *testing.T) {
	for addr, wantPublic := range map[string]bool{
		"93.184.215.14:443":  true,
		"127.0.0.1:80":       false,
		"10.0.0.1:443":       false,
		"169.254.169.254:80": false,
		"100.64.0.1:443":     false,
		"0.1.2.3:80":         false,
		"192.0.0.1:80":       false,
		"198.18.0.1:80":      false,
		"[64:ff9b::1]:443":   false,
	} {
		err := publicOnly("tcp", addr, nil)
		if got := err == nil; got != wantPublic {
			t.Errorf("publicOnly(%s) = %v, want %v", addr, got, wantPublic)
		}
	}

	// exchange against localhost is blocked by registerClient SSRF guard and
	// never leaks upstream error bodies.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("INTERNAL_SECRET_BODY_DO_NOT_REFLECT"))
	}))
	defer srv.Close()

	var out map[string]any
	err := exchange(t.Context(), http.MethodGet, srv.URL, "tok", nil, &out)
	if err == nil || !strings.Contains(err.Error(), "not a public address") || strings.Contains(err.Error(), "INTERNAL_SECRET") {
		t.Fatalf("exchange loopback error = %v", err)
	}
}

func TestCanvasOAuthFlowBindingPKCEAndReseal(t *testing.T) {
	if testing.Short() {
		t.Skip("extended test")
	}
	infra := setupTestInfra(t, 2)
	signer1 := security.NewSigner("canvas-key-1")

	var gotChallenge, gotMethod, gotVerifier string
	lmsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/login/oauth2/token" {
			_ = r.ParseForm()
			gotVerifier = r.Form.Get("code_verifier")
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token": "acc-1", "refresh_token": "ref-1", "token_type": "Bearer", "expires_in": 3600,
			})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer lmsSrv.Close()

	userID, p, _ := seedTeacherAndCourse(t, infra.pool, signer1, lmsSrv.URL, lmsSrv.URL+"/jwks")
	st := newTestSettings(t, infra.pool, "platform:\n  external_url: https://idekube.test\n")
	c := newTestCanvas(t, &module.Deps{Pool: infra.pool, Bus: infra.bus, Settings: st, Signer: signer1})
	if err := c.setup(t.Context()); err != nil {
		t.Fatal(err)
	}

	// Start OAuth: must return PKCE challenge and flow cookie.
	authURL, cookie, err := c.authorization(t.Context(), userID, p)
	if err != nil {
		t.Fatalf("authorization: %v", err)
	}
	parsed, err := url.Parse(authURL)
	if err != nil {
		t.Fatal(err)
	}
	gotChallenge = parsed.Query().Get("code_challenge")
	gotMethod = parsed.Query().Get("code_challenge_method")
	state := parsed.Query().Get("state")
	if gotChallenge == "" || gotMethod != "S256" || cookie.Value == "" {
		t.Fatalf("missing PKCE or flow cookie: challenge=%q method=%q cookie=%+v", gotChallenge, gotMethod, cookie)
	}

	// Callback with missing/wrong browser cookie must fail.
	if err := c.authorized(t.Context(), url.Values{"state": {state}, "code": {"c1"}}, "wrong-browser"); err == nil || !strings.Contains(err.Error(), "another browser") {
		t.Fatalf("expected browser binding error, got %v", err)
	}

	// Restart and complete with matching browser cookie: PKCE verifier must be sent.
	authURL, cookie, err = c.authorization(t.Context(), userID, p)
	if err != nil {
		t.Fatal(err)
	}
	parsed, _ = url.Parse(authURL)
	if err := c.authorized(t.Context(), url.Values{"state": {parsed.Query().Get("state")}, "code": {"c2"}}, cookie.Value); err != nil {
		t.Fatalf("authorized with valid flow cookie failed: %v", err)
	}
	if gotVerifier == "" {
		t.Fatal("expected code_verifier to be sent during token exchange")
	}

	// Verify Reseal re-encrypts keys, platform secrets, and user tokens under rotated key.
	signer2 := security.NewSigner("canvas-key-2", "canvas-key-1")
	c2 := newTestCanvas(t, &module.Deps{Pool: infra.pool, Bus: infra.bus, Settings: st, Signer: signer2})
	var resealed int
	if err := db.In(t.Context(), infra.pool, func(tx *db.Tx) error {
		var err error
		resealed, err = c2.reseal(t.Context(), tx)
		return err
	}); err != nil {
		t.Fatalf("reseal: %v", err)
	}
	if resealed != 3 {
		t.Fatalf("resealed = %d, want 3 (1 key + 1 platform secret + 1 token row)", resealed)
	}
	// Verify all rows now open using ONLY the new key (old key removed).
	signer2Only := security.NewSigner("canvas-key-2")
	k, err := store.New(infra.pool).SigningKey(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := signer2Only.Open(k.PrivateKey); err != nil {
		t.Fatalf("resealed key failed to open with new key only: %v", err)
	}
	tok, err := store.New(infra.pool).GetToken(t.Context(), store.GetTokenParams{UserID: userID, PlatformID: p.ID})
	if err != nil {
		t.Fatal(err)
	}
	if plain, err := signer2Only.Open(tok.AccessToken); err != nil || string(plain) != "acc-1" {
		t.Fatalf("resealed access token = (%q, %v)", string(plain), err)
	}
	if plain, err := signer2Only.Open(tok.RefreshToken); err != nil || string(plain) != "ref-1" {
		t.Fatalf("resealed refresh token = (%q, %v)", string(plain), err)
	}
	_ = time.Now()
	_ = uuid.Nil
}
