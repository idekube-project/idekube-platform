package canvas

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/audit"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/events"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/outbound"
	"github.com/idekube-project/idekube-platform/backend/core/platform"
	"github.com/idekube-project/idekube-platform/backend/core/security"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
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
	// Default public-only API client must block loopback addresses.
	if _, err := apiGet(t.Context(), publicAPIClient, srv.URL+"/same-origin", "tok", &items); !errors.Is(err, outbound.ErrNotPublic) {
		t.Fatalf("publicAPIClient loopback error = %v, want outbound.ErrNotPublic", err)
	}
	if _, err := apiGet(t.Context(), privateAPIClient, srv.URL+"/redirect", "tok", &items); err == nil {
		t.Fatal("expected redirect to fail instead of forwarding bearer token")
	}
	if _, err := apiGet(t.Context(), privateAPIClient, srv.URL+"/cross-origin", "tok", &items); err == nil {
		t.Fatal("expected cross-origin Link rel=next to be rejected")
	}
	next, err := apiGet(t.Context(), privateAPIClient, srv.URL+"/same-origin", "tok", &items)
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
		"240.0.0.1:80":       false,
		"[64:ff9b::1]:443":   false,
		"[64:ff9b:1::1]:443": false,
		"[100::1]:443":       false,
		"[2002::1]:443":      false,
	} {
		err := outbound.PublicOnlyControl("tcp", addr, nil)
		if got := err == nil; got != wantPublic {
			t.Errorf("PublicOnlyControl(%s) = %v, want %v", addr, got, wantPublic)
		}
	}

	// exchange against localhost is blocked by default SSRF guard and
	// never leaks upstream error bodies.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("INTERNAL_SECRET_BODY_DO_NOT_REFLECT"))
	}))
	defer srv.Close()

	c := newTestCanvas(t, &module.Deps{})
	var out map[string]any
	err := c.exchange(t.Context(), http.MethodGet, srv.URL, "tok", nil, &out)
	if !errors.Is(err, outbound.ErrNotPublic) || !strings.Contains(err.Error(), "not a public address") || strings.Contains(err.Error(), "INTERNAL_SECRET") {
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
	st := newTestSettings(t, infra.pool, "platform:\n  external_url: https://idekube.test\ncanvas:\n  allow_private_networks: true\n")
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
	st := newTestSettings(t, infra.pool, "platform:\n  external_url: https://idekube.test\ncanvas:\n  allow_private_networks: true\n")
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

func TestCanvasDownloadSSRFAndRedirectCredentialStripping(t *testing.T) {
	var internalHits atomic.Int32
	internalSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		internalHits.Add(1)
		_, _ = w.Write([]byte("INTERNAL_METADATA_SECRET"))
	}))
	defer internalSrv.Close()

	// 1. Default public download client blocks direct loopback and cloud metadata targets.
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, internalSrv.URL+"/secret", nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp, err := publicDownloadClient.Do(req); !errors.Is(err, outbound.ErrNotPublic) {
		if resp != nil {
			_ = resp.Body.Close()
		}
		t.Fatalf("publicDownloadClient loopback = %v, want outbound.ErrNotPublic", err)
	}
	if internalHits.Load() != 0 {
		t.Fatalf("internal server hit %d times, want 0", internalHits.Load())
	}

	metaReq, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://169.254.169.254/latest/meta-data/", nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp, err := publicDownloadClient.Do(metaReq); !errors.Is(err, outbound.ErrNotPublic) {
		if resp != nil {
			_ = resp.Body.Close()
		}
		t.Fatalf("publicDownloadClient metadata = %v, want outbound.ErrNotPublic", err)
	}

	// 2. Public redirect policy blocks a redirect to loopback/private targets.
	redirReq, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, internalSrv.URL+"/hop", nil)
	origReq, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://cdn.example.edu/file", nil)
	origReq.Header.Set("Authorization", "Bearer lms-secret")
	if err := publicDownloadClient.CheckRedirect(redirReq, []*http.Request{origReq}); !errors.Is(err, outbound.ErrNotPublic) {
		t.Fatalf("publicDownloadClient CheckRedirect to loopback = %v, want outbound.ErrNotPublic", err)
	}

	// 3. With allow_private_networks=true, LMS downloads work, cross-origin CDNs never
	// receive the OAuth bearer token, and cross-origin redirects (including A->B->A bounce)
	// strip Authorization, Cookie, and Referer.
	var cdnGotAuth, bounceGotAuth atomic.Value
	var lmsSrv *httptest.Server
	cdnSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cdnGotAuth.Store(r.Header.Get("Authorization"))
		switch r.URL.Path {
		case "/signed":
			_, _ = w.Write([]byte("cdn-payload"))
		case "/bounce":
			http.Redirect(w, r, lmsSrv.URL+"/files/bounced", http.StatusFound)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer cdnSrv.Close()

	lmsSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/files/1/public_url":
			_ = json.NewEncoder(w).Encode(map[string]any{"public_url": lmsSrv.URL + "/files/redirect-cdn", "size": 11})
		case "/api/v1/files/2/public_url":
			_ = json.NewEncoder(w).Encode(map[string]any{"public_url": lmsSrv.URL + "/files/redirect-bounce", "size": 6})
		case "/files/redirect-cdn":
			if r.Header.Get("Authorization") != "" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			http.Redirect(w, r, cdnSrv.URL+"/signed", http.StatusFound)
		case "/files/redirect-bounce":
			if r.Header.Get("Authorization") != "" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			http.Redirect(w, r, cdnSrv.URL+"/bounce", http.StatusFound)
		case "/files/bounced":
			bounceGotAuth.Store(r.Header.Get("Authorization"))
			_, _ = w.Write([]byte("bounce"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer lmsSrv.Close()

	// Default Canvas refuses loopback LMS API & download.
	cPublic := newTestCanvas(t, &module.Deps{Settings: newCanvasSettings(t, false)})
	p := store.CanvasPlatform{BaseURL: lmsSrv.URL}
	if rc, _, err := cPublic.download(t.Context(), p, "1", "tok-secret"); !errors.Is(err, outbound.ErrNotPublic) {
		if rc != nil {
			_ = rc.Close()
		}
		t.Fatalf("download with allow_private_networks=false = %v, want outbound.ErrNotPublic", err)
	}

	// Opted-in Canvas allows self-hosted LMS while still stripping credentials on redirects.
	cPrivate := newTestCanvas(t, &module.Deps{Settings: newCanvasSettings(t, true)})
	body, _, err := cPrivate.download(t.Context(), p, "1", "tok-secret")
	if err != nil {
		t.Fatalf("download redirect to CDN failed: %v", err)
	}
	raw, _ := io.ReadAll(body)
	_ = body.Close()
	if string(raw) != "cdn-payload" {
		t.Fatalf("downloaded body = %q, want cdn-payload", raw)
	}
	if got, _ := cdnGotAuth.Load().(string); got != "" {
		t.Fatalf("cross-origin CDN received Authorization %q, want empty", got)
	}

	// Bounce A -> B -> A must NOT re-attach or retain Authorization.
	body2, _, err := cPrivate.download(t.Context(), p, "2", "tok-secret")
	if err != nil {
		t.Fatalf("download bounce failed: %v", err)
	}
	_, _ = io.ReadAll(body2)
	_ = body2.Close()
	if got, _ := bounceGotAuth.Load().(string); got != "" {
		t.Fatalf("A->B->A bounce retained Authorization %q, want empty", got)
	}
}

func TestCanvasJWKSAndRegistrationSSRF(t *testing.T) {
	var jwksHits atomic.Int32
	jwksSrv, _ := jwksServer(t, "k-ssrf")
	countingJWKS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		jwksHits.Add(1)
		http.DefaultServeMux.ServeHTTP(w, r)
	}))
	defer countingJWKS.Close()

	// 1. Default settings block loopback JWKS before any network dial.
	cDefault := newTestCanvas(t, &module.Deps{Settings: newCanvasSettings(t, false)})
	if _, err := cDefault.keys(countingJWKS.URL); !errors.Is(err, outbound.ErrNotPublic) {
		t.Fatalf("cDefault.keys(loopback) = %v, want outbound.ErrNotPublic", err)
	}
	if jwksHits.Load() != 0 {
		t.Fatalf("loopback JWKS server hit %d times when allow_private_networks=false", jwksHits.Load())
	}

	// 2. Dynamic registration endpoint validator rejects private/special jwks_uri & token_endpoint.
	for _, bad := range []string{
		"http://127.0.0.1:8080/jwks",
		"http://169.254.169.254/latest/meta-data",
		"http://10.0.0.5/token",
		"http://[::1]/jwks",
		"http://[::ffff:127.0.0.1]/jwks",
		"http://[2002::1]/jwks",
		"http://[64:ff9b:1::1]/jwks",
		"http://[100::1]/jwks",
		"http://240.0.0.1/jwks",
		"http://localhost/jwks",
	} {
		if _, err := validatePlatformEndpoint(t.Context(), bad, false, true); !errors.Is(err, outbound.ErrNotPublic) {
			t.Errorf("validatePlatformEndpoint(%q, allowPrivate=false) = %v, want outbound.ErrNotPublic", bad, err)
		}
	}

	if testing.Short() {
		return
	}
	infra := setupTestInfra(t, 2)

	// 3. Toggling allow_private_networks from true -> false via Reload immediately blocks
	// both c.keys and the live jwksHTTPClient used by cached keyfunc refreshers.
	cfgPath := t.TempDir() + "/settings.yaml"
	if err := os.WriteFile(cfgPath, []byte("canvas:\n  allow_private_networks: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	st := settings.NewStore(infra.pool, cfgPath)
	for _, entry := range []settings.Entry{Section, platform.Section} {
		if err := st.Register(entry); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.Reload(t.Context()); err != nil {
		t.Fatal(err)
	}
	cToggle := newTestCanvas(t, &module.Deps{Settings: st})
	if _, err := cToggle.keys(jwksSrv.URL); err != nil {
		t.Fatalf("cToggle.keys with allow_private_networks=true: %v", err)
	}
	jwksHC := cToggle.jwksHTTPClient()
	// Flip setting off and bump size/mtime so deployment cache reloads.
	if err := os.WriteFile(cfgPath, []byte("canvas:\n  allow_private_networks: false\n  max_files_mb: 201\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := st.Reload(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := cToggle.keys(jwksSrv.URL); !errors.Is(err, outbound.ErrNotPublic) {
		t.Fatalf("cToggle.keys after disabling allow_private_networks = %v, want outbound.ErrNotPublic", err)
	}
	refreshReq, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, jwksSrv.URL, nil)
	if resp, err := jwksHC.Do(refreshReq); !errors.Is(err, outbound.ErrNotPublic) {
		if resp != nil {
			_ = resp.Body.Close()
		}
		t.Fatalf("jwksHTTPClient refresh after disabling allow_private_networks = %v, want outbound.ErrNotPublic", err)
	}

	// 4. Manual platform registration API rejects private base_url/token_url/jwks_url by default.
	signer := security.NewSigner("ssrf-reg-key")
	stDB := newTestSettings(t, infra.pool, "platform:\n  external_url: https://idekube.test\n")
	ev := events.New(nil)
	if err := ev.Declare(Name, []string{"canvas.register", "canvas.unregister"}, nil); err != nil {
		t.Fatal(err)
	}
	cDB := newTestCanvas(t, &module.Deps{Pool: infra.pool, Bus: infra.bus, Settings: stDB, Signer: signer, Audit: audit.New(ev)})
	a := api.New(infra.pool, stDB, apierr.NewErrors(), "test")
	adminID := uuid.New()
	a.Authenticate(func(_ context.Context, _ db.DBTX, _ string) (*authz.Principal, error) {
		return authz.NewPrincipal(adminID, "admin", []string{"canvas_admin"}, map[string][]string{"canvas_admin": {Manage}}), nil
	})
	cDB.platformRoutes(a)

	body, _ := json.Marshal(PlatformIn{
		Title: "Evil", Issuer: "https://evil.example", ClientID: "c1",
		BaseURL: "https://evil.example", AuthURL: "https://evil.example/auth",
		TokenURL: "https://evil.example/token", JWKSURL: "http://169.254.169.254/latest/meta-data",
	})
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/canvas/platforms", strings.NewReader(string(body)))
	req.Header.Set("Authorization", "Bearer test")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	a.Mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "not a public address") {
		t.Fatalf("POST /v1/canvas/platforms with metadata jwks_url = (%d, %s), want 422 not a public address", rec.Code, rec.Body.String())
	}

	// 5. Dynamic registration rejects loopback configuration by default, and succeeds
	// when allow_private_networks is explicitly enabled for a self-hosted LMS.
	var regSrv *httptest.Server
	regSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/openid":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"issuer":                 "https://selfhosted.lms.local",
				"authorization_endpoint": regSrv.URL + "/auth",
				"token_endpoint":         regSrv.URL + "/token",
				"jwks_uri":               regSrv.URL + "/jwks",
				"registration_endpoint":  regSrv.URL + "/register",
			})
		case "/register":
			_ = json.NewEncoder(w).Encode(map[string]any{"client_id": "selfhosted-client"})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer regSrv.Close()

	seedLink := func(token string) {
		if err := infra.bus.Client.Do(t.Context(), infra.bus.Client.B().Set().
			Key(cDB.registrationKey(token)).Value(adminID.String()).Ex(time.Minute).Build()).Error(); err != nil {
			t.Fatal(err)
		}
	}
	seedLink("link-blocked")
	if err := cDB.registered(t.Context(), "link-blocked", regSrv.URL+"/openid", "reg-tok"); !errors.Is(err, outbound.ErrNotPublic) {
		t.Fatalf("registered(loopback) with allow_private_networks=false = %v, want outbound.ErrNotPublic", err)
	}

	stPriv := newTestSettings(t, infra.pool, "platform:\n  external_url: https://idekube.test\ncanvas:\n  allow_private_networks: true\n")
	cDBPriv := newTestCanvas(t, &module.Deps{Pool: infra.pool, Bus: infra.bus, Settings: stPriv, Signer: signer, Audit: audit.New(ev)})
	seedLink("link-allowed")
	if err := cDBPriv.registered(t.Context(), "link-allowed", regSrv.URL+"/openid", "reg-tok"); err != nil {
		t.Fatalf("registered(loopback) with allow_private_networks=true failed: %v", err)
	}
}
