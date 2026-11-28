package canvas

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/security"
	"github.com/idekube-project/idekube-platform/backend/modules"
	"github.com/idekube-project/idekube-platform/backend/modules/workspace"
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

func TestCanvasResealCASProtectsConcurrentRotationsAndRevocations(t *testing.T) {
	if testing.Short() {
		t.Skip("extended test")
	}
	infra := setupTestInfra(t, 4)
	signerOld := security.NewSigner("old-key")
	signerNew := security.NewSigner("new-key", "old-key")
	signerNewOnly := security.NewSigner("new-key")

	userID, p, _ := seedTeacherAndCourse(t, infra.pool, signerOld, "https://lms.example.edu", "https://lms.example.edu/jwks")
	st := newTestSettings(t, infra.pool, "")
	cNew := newTestCanvas(t, &module.Deps{Pool: infra.pool, Bus: infra.bus, Settings: st, Signer: signerNew})

	// 1. Concurrent revocation of platform secret (cleared to NULL) must NOT be resurrected by stale CAS.
	staleSecret := p.APIClientSecret
	if _, err := store.New(infra.pool).UpdatePlatform(t.Context(), store.UpdatePlatformParams{
		ID: p.ID, Title: p.Title, APIClientID: "", APIClientSecret: nil,
	}); err != nil {
		t.Fatal(err)
	}
	updated, err := cNew.resealPlatform(t.Context(), store.New(infra.pool), p.ID, staleSecret)
	if err != nil || updated {
		t.Fatalf("resealPlatform after concurrent clear = (%v, %v), want (false, nil)", updated, err)
	}
	gotPlat, err := store.New(infra.pool).GetPlatform(t.Context(), p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(gotPlat.APIClientSecret) != 0 {
		t.Fatalf("revoked platform secret was resurrected: len=%d", len(gotPlat.APIClientSecret))
	}

	// 2. Concurrent token rotation under NEW key must NOT be overwritten by stale reseal.
	oldAccess := signerOld.Seal([]byte("stale-access"))
	oldRefresh := signerOld.Seal([]byte("stale-refresh"))
	if err := store.New(infra.pool).SaveToken(t.Context(), store.SaveTokenParams{
		UserID: userID, PlatformID: p.ID, AccessToken: oldAccess, RefreshToken: oldRefresh,
	}); err != nil {
		t.Fatal(err)
	}
	// Simulate another replica refreshing the token with the new key before CAS runs.
	if err := store.New(infra.pool).SaveToken(t.Context(), store.SaveTokenParams{
		UserID: userID, PlatformID: p.ID,
		AccessToken:  signerNew.Seal([]byte("rotated-access")),
		RefreshToken: signerNew.Seal([]byte("rotated-refresh")),
	}); err != nil {
		t.Fatal(err)
	}
	updated, err = cNew.resealToken(t.Context(), store.New(infra.pool), userID, p.ID, oldAccess, oldRefresh)
	if err != nil || updated {
		t.Fatalf("resealToken after new-key rotation = (%v, %v), want (false, nil)", updated, err)
	}
	gotTok, err := store.New(infra.pool).GetToken(t.Context(), store.GetTokenParams{UserID: userID, PlatformID: p.ID})
	if err != nil {
		t.Fatal(err)
	}
	if plain, err := signerNewOnly.Open(gotTok.AccessToken); err != nil || string(plain) != "rotated-access" {
		t.Fatalf("access token after CAS = (%q, %v), want rotated-access", plain, err)
	}
	if plain, err := signerNewOnly.Open(gotTok.RefreshToken); err != nil || string(plain) != "rotated-refresh" {
		t.Fatalf("refresh token after CAS = (%q, %v), want rotated-refresh", plain, err)
	}

	// 3. Concurrent rotation under OLD key (e.g. rolling-upgrade replica): CAS misses, reloads, and reseals the NEW plaintext!
	if err := store.New(infra.pool).SaveToken(t.Context(), store.SaveTokenParams{
		UserID: userID, PlatformID: p.ID,
		AccessToken:  signerOld.Seal([]byte("fresh-under-old-key")),
		RefreshToken: signerOld.Seal([]byte("fresh-refresh-old-key")),
	}); err != nil {
		t.Fatal(err)
	}
	updated, err = cNew.resealToken(t.Context(), store.New(infra.pool), userID, p.ID, oldAccess, oldRefresh)
	if err != nil || !updated {
		t.Fatalf("resealToken after old-key rotation = (%v, %v), want (true, nil)", updated, err)
	}
	gotTok, err = store.New(infra.pool).GetToken(t.Context(), store.GetTokenParams{UserID: userID, PlatformID: p.ID})
	if err != nil {
		t.Fatal(err)
	}
	if plain, err := signerNewOnly.Open(gotTok.AccessToken); err != nil || string(plain) != "fresh-under-old-key" {
		t.Fatalf("reloaded & resealed access token = (%q, %v), want fresh-under-old-key", plain, err)
	}
	if plain, err := signerNewOnly.Open(gotTok.RefreshToken); err != nil || string(plain) != "fresh-refresh-old-key" {
		t.Fatalf("reloaded & resealed refresh token = (%q, %v), want fresh-refresh-old-key", plain, err)
	}
}

func TestLaunchEndpointsEnforceBodyCapAndReadDeadline(t *testing.T) {
	st := newTestSettings(t, nil, "")
	c := newTestCanvas(t, &module.Deps{Settings: st})
	a := api.New(nil, st, apierr.NewErrors(), "test")
	c.launchRoutes(a)
	srv := httptest.NewServer(a.Mux)
	t.Cleanup(srv.Close)

	// Oversized POST to /v1/canvas/login and /v1/canvas/launch must return 413.
	bigBody := "id_token=" + strings.Repeat("a", maxLaunchBodyBytes+1024)
	for _, endpoint := range []string{"/v1/canvas/login", "/v1/canvas/launch"} {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL+endpoint, strings.NewReader(bigBody))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatalf("POST %s: %v", endpoint, err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusRequestEntityTooLarge {
			t.Errorf("POST %s oversized status = %d, want 413", endpoint, resp.StatusCode)
		}
	}

	// Slow client trickling body past launchReadDeadline must be cut off with 408 or closed connection.
	orig := launchReadDeadline
	launchReadDeadline = 80 * time.Millisecond
	t.Cleanup(func() { launchReadDeadline = orig })

	pr, pw := io.Pipe()
	stop := make(chan struct{})
	t.Cleanup(func() {
		close(stop)
		_ = pw.Close()
	})
	go func() {
		_, _ = pw.Write([]byte("state=abc&id_token="))
		select {
		case <-stop:
		case <-time.After(2 * time.Second):
		}
		_ = pw.Close()
	}()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL+"/v1/canvas/launch", pr)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	start := time.Now()
	resp, err := srv.Client().Do(req)
	elapsed := time.Since(start)
	if resp != nil {
		_ = resp.Body.Close()
	}
	if elapsed > time.Second {
		t.Fatalf("slow /v1/canvas/launch took %v, want prompt deadline enforcement", elapsed)
	}
	if err == nil && resp.StatusCode != http.StatusRequestTimeout {
		t.Fatalf("slow /v1/canvas/launch status = %d, want 408 or error", resp.StatusCode)
	}
}

func TestDeepLinkReturnURLValidation(t *testing.T) {
	base := "https://canvas.school.edu"
	for _, good := range []string{
		"https://canvas.school.edu/courses/42/deep_linking_response",
		"https://CANVAS.SCHOOL.EDU:443/deep_link?x=1",
	} {
		if _, ok := validReturnURL(base, good); !ok {
			t.Errorf("validReturnURL(%q, %q) = false, want true", base, good)
		}
	}
	for _, bad := range []string{
		"",
		"javascript:alert(1)",
		"data:text/html,<script>alert(1)</script>",
		"http://canvas.school.edu/courses/42/deep_linking_response",
		"https://evil.example/deep_link",
		"https://canvas.school.edu.evil.example/deep_link",
		"https://canvas.school.edu:8443/deep_link",
		"https://user:pass@canvas.school.edu/deep_link",
		"https://canvas.school.edu/deep\r\nlink",
	} {
		if _, ok := validReturnURL(base, bad); ok {
			t.Errorf("validReturnURL(%q, %q) = true, want false", base, bad)
		}
	}

	if testing.Short() {
		return
	}
	infra := setupTestInfra(t, 2)
	signer := security.NewSigner("dl-test-key")
	jwksSrv, lmsKey := jwksServer(t, "k-dl")
	_, p, _ := seedTeacherAndCourse(t, infra.pool, signer, jwksSrv.URL, jwksSrv.URL)
	st := newTestSettings(t, infra.pool, "platform:\n  external_url: https://idekube.test\n")
	c := newTestCanvas(t, &module.Deps{Pool: infra.pool, Bus: infra.bus, Settings: st, Signer: signer})

	state, nonce := "st-dl", "nc-dl"
	rawState, _ := json.Marshal(launch{Platform: p.ID, Nonce: nonce})
	if err := infra.bus.Client.Do(t.Context(), infra.bus.Client.B().Set().Key(c.launchKey(state)).Value(string(rawState)).Ex(time.Minute).Build()).Error(); err != nil {
		t.Fatal(err)
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
		"iss": p.Issuer, "aud": p.ClientID, "sub": "teacher-1", "iat": time.Now().Unix(),
		"exp": time.Now().Add(5 * time.Minute).Unix(), "nonce": nonce,
		claimMessageType: "LtiDeepLinkingRequest",
		claimVersion:     "1.3.0",
		claimRoles:       []string{"http://purl.imsglobal.org/vocab/lis/v2/membership#Instructor"},
		claimContext:     map[string]any{"id": "ctx-1", "title": "CS101"},
		claimDeepLinking: map[string]any{"deep_link_return_url": "https://evil.example/steal", "data": "d"},
	})
	tok.Header["kid"] = "k-dl"
	signed, err := tok.SignedString(lmsKey)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.launched(t.Context(), state, signed); err == nil || !strings.Contains(err.Error(), "deep-linking return URL") {
		t.Fatalf("launched with cross-origin deep_link_return_url = %v, want rejection", err)
	}
}

func TestCanvasJobKindsCleanupRunsWhenInactiveAndSnapshotKeyed(t *testing.T) {
	mod := New(&module.Deps{}, &modules.Platform{Workspaces: &workspace.Workspaces{}})
	byName := map[string]jobs.Kind{}
	for _, k := range mod.Jobs {
		byName[k.Name] = k
	}
	if !byName["canvas.cleanup_platform"].RunWhenInactive {
		t.Error("canvas.cleanup_platform must set RunWhenInactive=true so S3 cleanup completes if plugin turns off")
	}
	if !byName["canvas.gc"].RunWhenInactive {
		t.Error("canvas.gc must set RunWhenInactive=true so orphan S3 bundles are still reaped if plugin turns off")
	}
	if byName["canvas.snapshot"].RunWhenInactive {
		t.Error("canvas.snapshot must not run when plugin is inactive")
	}
	id := uuid.New()
	if got := snapshotJobKey(id); got != "canvas.snapshot:"+id.String() {
		t.Fatalf("snapshotJobKey = %q", got)
	}
}
