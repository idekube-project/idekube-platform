package canvas

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/audit"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/bus"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/events"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/objectstore"
	"github.com/idekube-project/idekube-platform/backend/core/platform"
	"github.com/idekube-project/idekube-platform/backend/core/security"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
	"github.com/idekube-project/idekube-platform/backend/modules/user"
	"github.com/idekube-project/idekube-platform/backend/plugins/canvas/store"
)

func newTestCanvas(t *testing.T, deps *module.Deps) *Canvas {
	t.Helper()
	ctx, stop := context.WithCancel(t.Context())
	t.Cleanup(stop)
	return &Canvas{
		d:        deps,
		verifier: map[string]jwksVerifier{},
		ctx:      ctx,
		stop:     stop,
	}
}

func newCanvasSettings(t *testing.T, allowPrivate bool) *settings.Store {
	t.Helper()
	st := settings.NewStore(nil, "")
	for _, entry := range []settings.Entry{
		settings.New("canvas", "Canvas", func() Settings {
			return Settings{MaxFilesMB: 200, AllowPrivateNetworks: allowPrivate}
		}),
		objectstore.Section,
		platform.Section,
	} {
		if err := st.Register(entry); err != nil {
			t.Fatalf("register section %s: %v", entry.Name(), err)
		}
	}
	return st
}

func newTestSettings(t *testing.T, pool *pgxpool.Pool, yamlContent string) *settings.Store {
	t.Helper()
	var file string
	if yamlContent != "" {
		file = t.TempDir() + "/settings.yaml"
		if err := os.WriteFile(file, []byte(yamlContent), 0o600); err != nil {
			t.Fatalf("write settings: %v", err)
		}
	}
	st := settings.NewStore(pool, file)
	for _, entry := range []settings.Entry{Section, objectstore.Section, platform.Section} {
		if err := st.Register(entry); err != nil {
			t.Fatalf("register section %s: %v", entry.Name(), err)
		}
	}
	if file != "" {
		if err := st.Reload(t.Context()); err != nil {
			t.Fatalf("reload settings: %v", err)
		}
	}
	return st
}

func TestTakeFailsPermanentlyWhenObjectStoreUnset(t *testing.T) {
	st := newTestSettings(t, nil, "")
	c := newTestCanvas(t, &module.Deps{
		Settings: st,
		Objects:  objectstore.New(st),
	})

	err := c.take(t.Context(), store.CanvasActivity{ID: uuid.New()})
	if err == nil {
		t.Fatal("expected error when object store is unset")
	}
	classified := apierr.NewErrors().Classify(err)
	if !classified.Permanent {
		t.Errorf("expected permanent failure, got %+v", classified)
	}
	if classified.Code != "object_storage_unset" {
		t.Errorf("code = %q, want object_storage_unset", classified.Code)
	}
	if msg := c.activityErrorMessage(err); msg != "failed to package course files; contact an administrator" {
		t.Errorf("activityErrorMessage(objectstore.Unset) = %q", msg)
	}
	if msg := c.activityErrorMessage(errors.New("s3://internal-bucket: dial tcp 10.0.0.5:9000")); msg != "failed to package course files; contact an administrator" {
		t.Errorf("activityErrorMessage(raw) = %q", msg)
	}
	if msg := c.activityErrorMessage(apierr.Invalid("the selected course files exceed the 100 MiB limit")); msg != "the selected course files exceed the 100 MiB limit" {
		t.Errorf("activityErrorMessage(invalid) = %q", msg)
	}
}

func TestTokenFreshAndNewerExpiry(t *testing.T) {
	now := time.Now()
	soon := now.Add(30 * time.Second)
	later := now.Add(5 * time.Minute)
	refresh := []byte("sealed")

	if !tokenFresh(store.CanvasToken{RefreshToken: refresh}) {
		t.Error("nil ExpiresAt should be fresh")
	}
	if !tokenFresh(store.CanvasToken{ExpiresAt: &later, RefreshToken: refresh}) {
		t.Error("expiry > 1m should be fresh")
	}
	if !tokenFresh(store.CanvasToken{ExpiresAt: &soon}) {
		t.Error("missing refresh token should be treated as fresh")
	}
	if tokenFresh(store.CanvasToken{ExpiresAt: &soon, RefreshToken: refresh}) {
		t.Error("expiry <= 1m with refresh token should require refresh")
	}

	if !newerExpiry(nil, later) {
		t.Error("nil stored expiry should be considered newer")
	}
	if newerExpiry(&later, time.Time{}) {
		t.Error("finite stored expiry should not beat zero candidate")
	}
	if !newerExpiry(&later, soon) {
		t.Error("later stored expiry should beat earlier candidate")
	}
	if newerExpiry(&soon, later) {
		t.Error("earlier stored expiry should not beat later candidate")
	}
}

func jwksServer(t *testing.T, kid string) (*httptest.Server, *rsa.PrivateKey) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate rsa key: %v", err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"keys": []map[string]any{{
				"kty": "RSA", "kid": kid, "alg": "RS256", "use": "sig",
				"n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()),
				"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes()),
			}},
		})
	}))
	t.Cleanup(srv.Close)
	return srv, key
}

func TestKeysCachesAndRetainVerifiersCancelsUnused(t *testing.T) {
	srv1, key1 := jwksServer(t, "k1")
	srv2, _ := jwksServer(t, "k2")

	c := newTestCanvas(t, &module.Deps{Settings: newCanvasSettings(t, true)})

	// Concurrent fetches for the same URL converge on one cached verifier.
	var wg sync.WaitGroup
	for range 6 {
		wg.Go(func() {
			kf, err := c.keys(srv1.URL)
			if err != nil {
				t.Errorf("keys(%s): %v", srv1.URL, err)
				return
			}
			tok := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{"sub": "u1"})
			tok.Header["kid"] = "k1"
			signed, err := tok.SignedString(key1)
			if err != nil {
				t.Errorf("sign: %v", err)
				return
			}
			if _, err := jwt.Parse(signed, kf.Keyfunc); err != nil {
				t.Errorf("verify: %v", err)
			}
		})
	}
	wg.Wait()

	if _, err := c.keys(srv2.URL); err != nil {
		t.Fatalf("keys(srv2): %v", err)
	}
	c.mu.Lock()
	if len(c.verifier) != 2 {
		t.Fatalf("len(verifier) = %d, want 2", len(c.verifier))
	}
	// Wrap srv2's cancel to observe cancellation directly.
	var cancelled2 atomic.Bool
	v2 := c.verifier[srv2.URL]
	origCancel2 := v2.cancel
	v2.cancel = func() {
		cancelled2.Store(true)
		origCancel2()
	}
	c.verifier[srv2.URL] = v2
	c.mu.Unlock()

	c.retainVerifiers(map[string]struct{}{srv1.URL: {}})
	if !cancelled2.Load() {
		t.Error("expected unused verifier for srv2 to be cancelled")
	}
	c.mu.Lock()
	_, has1 := c.verifier[srv1.URL]
	_, has2 := c.verifier[srv2.URL]
	c.mu.Unlock()
	if !has1 || has2 {
		t.Fatalf("verifier presence after prune: srv1=%v srv2=%v, want true/false", has1, has2)
	}

	c.retainVerifiers(map[string]struct{}{})
	c.mu.Lock()
	remaining := len(c.verifier)
	c.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("remaining verifiers = %d, want 0", remaining)
	}

	// After stop(), keys() does not cache new verifiers.
	c.stop()
	if _, err := c.keys(srv1.URL); !errors.Is(err, context.Canceled) {
		t.Fatalf("keys after stop = %v, want context.Canceled", err)
	}
}

type testInfra struct {
	pool *pgxpool.Pool
	bus  *bus.Bus
}

func setupTestInfra(t *testing.T, maxConns int) testInfra {
	t.Helper()
	baseURL := cmp.Or(os.Getenv("IDEKUBE_TEST_DATABASE_URL"), "postgresql://idekube:idekube@127.0.0.1:5432/idekube_test")
	valkeyURL := cmp.Or(os.Getenv("IDEKUBE_TEST_VALKEY_URL"), "valkey://127.0.0.1:6379/15")

	adminPool, err := pgxpool.New(t.Context(), baseURL)
	if err != nil {
		t.Skipf("postgres unavailable: %v", err)
	}
	if err := adminPool.Ping(t.Context()); err != nil {
		adminPool.Close()
		t.Skipf("postgres unavailable: %v", err)
	}
	b, err := bus.Open(valkeyURL, "test-canvas-"+uuid.NewString())
	if err != nil {
		adminPool.Close()
		t.Skipf("valkey unavailable: %v", err)
	}
	if err := b.Client.Do(t.Context(), b.Client.B().Ping().Build()).Error(); err != nil {
		b.Close()
		adminPool.Close()
		t.Skipf("valkey unavailable: %v", err)
	}
	t.Cleanup(b.Close)

	schema := "test_canvas_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if _, err := adminPool.Exec(t.Context(), "CREATE SCHEMA "+schema); err != nil {
		adminPool.Close()
		t.Fatalf("create schema: %v", err)
	}
	t.Cleanup(func() {
		_, _ = adminPool.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+schema+" CASCADE")
		adminPool.Close()
	})

	u, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("parse db url: %v", err)
	}
	q := u.Query()
	q.Set("search_path", schema)
	q.Set("pool_max_conns", fmt.Sprint(maxConns))
	u.RawQuery = q.Encode()

	pool, err := db.Open(t.Context(), u.String())
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	t.Cleanup(pool.Close)

	applySQL := func(raw string) {
		up, _, _ := strings.Cut(raw, "-- +goose Down")
		up = strings.TrimPrefix(up, "-- +goose Up")
		if _, err := pool.Exec(t.Context(), up); err != nil {
			t.Fatalf("apply sql: %v", err)
		}
	}

	// Minimal core + user + stub parent tables so canvas migrations and user.PrincipalOf work.
	applySQL(`
		CREATE OR REPLACE FUNCTION touch_updated_at() RETURNS trigger AS $$
		BEGIN NEW.updated_at = now(); RETURN NEW; END;
		$$ LANGUAGE plpgsql;
		CREATE TABLE settings (
			name varchar(64) PRIMARY KEY,
			value jsonb NOT NULL DEFAULT '{}',
			updated_at timestamptz NOT NULL DEFAULT now()
		);
		CREATE TABLE audit_logs (
			id bigint GENERATED BY DEFAULT AS IDENTITY PRIMARY KEY,
			at timestamptz DEFAULT now() NOT NULL,
			actor_id uuid,
			actor_name varchar(128) DEFAULT '' NOT NULL,
			action varchar(64) NOT NULL,
			target varchar(128) DEFAULT '' NOT NULL,
			ip varchar(64) DEFAULT '' NOT NULL,
			detail jsonb DEFAULT '{}' NOT NULL,
			impersonator_id uuid,
			impersonator_name varchar(128) DEFAULT '' NOT NULL,
			request_id text NOT NULL DEFAULT '',
			trace_id text NOT NULL DEFAULT '',
			team_id uuid,
			actor_client_id text NOT NULL DEFAULT '',
			end_user_subject text NOT NULL DEFAULT ''
		);
		CREATE TABLE events (
			id varchar(256) PRIMARY KEY,
			type varchar(128) NOT NULL,
			published_at timestamptz DEFAULT now() NOT NULL
		);
		CREATE TABLE teams (
			id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
			name varchar(128) NOT NULL DEFAULT '',
			personal_user_id uuid,
			status varchar(16) NOT NULL DEFAULT 'active'
		);
		CREATE TABLE templates (id uuid PRIMARY KEY DEFAULT gen_random_uuid());
		CREATE TABLE workspaces (id varchar(16) PRIMARY KEY);
	`)

	userMod := user.New(&module.Deps{}).Module()
	userEntries, err := fs.ReadDir(userMod.Migrations, ".")
	if err != nil {
		t.Fatalf("readdir user migrations: %v", err)
	}
	for _, e := range userEntries {
		if !strings.HasSuffix(e.Name(), ".sql") {
			continue
		}
		raw, err := fs.ReadFile(userMod.Migrations, e.Name())
		if err != nil {
			t.Fatalf("read user migration %s: %v", e.Name(), err)
		}
		applySQL(string(raw))
	}

	applySQL(`
		CREATE TABLE team_members (
			team_id uuid NOT NULL REFERENCES teams (id) ON DELETE CASCADE,
			user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
			role varchar(16) NOT NULL DEFAULT 'member',
			PRIMARY KEY (team_id, user_id)
		);
	`)

	for _, name := range []string{
		"migrations/00001_canvas.sql",
		"migrations/00002_people.sql",
		"migrations/00003_enrollments.sql",
		"migrations/00004_course_teams.sql",
		"migrations/00005_fk_indexes.sql",
		"migrations/00006_activity_sync_state.sql",
	} {
		raw, err := migrations.ReadFile(name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		applySQL(string(raw))
	}

	return testInfra{pool: pool, bus: b}
}

func seedTeacherAndCourse(t *testing.T, pool *pgxpool.Pool, signer *security.Signer, baseURL, jwksURL string) (uuid.UUID, store.CanvasPlatform, uuid.UUID) {
	t.Helper()
	userID := uuid.New()
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO users (id, username, status, source) VALUES ($1, 'teacher', 'active', 'local')
	`, userID); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	p, err := store.New(pool).SavePlatform(t.Context(), store.SavePlatformParams{
		Title: "Canvas", Issuer: "https://canvas.test", ClientID: "client-1",
		BaseURL: baseURL, AuthURL: baseURL + "/auth", TokenURL: baseURL + "/login/oauth2/token", JWKSURL: jwksURL,
	})
	if err != nil {
		t.Fatalf("save platform: %v", err)
	}
	p, err = store.New(pool).UpdatePlatform(t.Context(), store.UpdatePlatformParams{
		ID: p.ID, Title: p.Title, APIClientID: "api-id", APIClientSecret: signer.Seal([]byte("api-secret")),
	})
	if err != nil {
		t.Fatalf("update platform: %v", err)
	}
	var teamID uuid.UUID
	if err := pool.QueryRow(t.Context(), "INSERT INTO teams (name) VALUES ('CS101 Team') RETURNING id").Scan(&teamID); err != nil {
		t.Fatalf("insert team: %v", err)
	}
	if _, err := store.New(pool).SaveCourse(t.Context(), store.SaveCourseParams{
		PlatformID: p.ID, ContextID: "ctx-1", Title: "CS101", APIID: "42",
	}); err != nil {
		t.Fatalf("save course: %v", err)
	}
	if err := store.New(pool).BindCourseTeam(t.Context(), store.BindCourseTeamParams{
		PlatformID: p.ID, ContextID: "ctx-1", TeamID: &teamID,
	}); err != nil {
		t.Fatalf("bind course team: %v", err)
	}
	if _, err := store.New(pool).Connect(t.Context(), store.ConnectParams{
		PlatformID: p.ID, Subject: "sub-1", UserID: userID, Name: "Tess", Email: "tess@school.test",
	}); err != nil {
		t.Fatalf("connect person: %v", err)
	}
	return userID, p, teamID
}

func TestListCanvasFilesReleasesDBBeforeHTTP(t *testing.T) {
	if testing.Short() {
		t.Skip("extended test")
	}
	infra := setupTestInfra(t, 1)
	signer := security.NewSigner("test-secret")

	var acquiredOnFolders, acquiredOnFiles int32
	var pingErr error
	lmsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/courses/42/folders":
			acquiredOnFolders = infra.pool.Stat().AcquiredConns()
			// With pool_max_conns=1, this would deadlock if list_canvas_files held r.Tx open.
			if err := infra.pool.Ping(r.Context()); err != nil {
				pingErr = err
			}
			_ = json.NewEncoder(w).Encode([]map[string]any{{"id": 1, "full_name": "course files"}})
		case "/api/v1/courses/42/files":
			acquiredOnFiles = infra.pool.Stat().AcquiredConns()
			_ = json.NewEncoder(w).Encode([]map[string]any{{"id": 11, "folder_id": 1, "display_name": "README.md", "size": 5}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer lmsSrv.Close()

	userID, p, _ := seedTeacherAndCourse(t, infra.pool, signer, lmsSrv.URL, lmsSrv.URL+"/jwks")
	expires := time.Now().Add(time.Hour)
	if err := store.New(infra.pool).SaveToken(t.Context(), store.SaveTokenParams{
		UserID: userID, PlatformID: p.ID, AccessToken: signer.Seal([]byte("tok-1")),
		RefreshToken: signer.Seal([]byte("ref-1")), ExpiresAt: &expires,
	}); err != nil {
		t.Fatalf("save token: %v", err)
	}

	st := newTestSettings(t, infra.pool, "platform:\n  external_url: https://idekube.test\ncanvas:\n  allow_private_networks: true\n")
	c := newTestCanvas(t, &module.Deps{Pool: infra.pool, Bus: infra.bus, Settings: st, Signer: signer})

	rawLaunch, _ := json.Marshal(Launch{
		Platform: p.ID, Subject: "sub-1", Context: "ctx-1", Course: "CS101", APIID: "42", ReturnURL: lmsSrv.URL + "/return",
	})
	if err := infra.bus.Client.Do(t.Context(), infra.bus.Client.B().Set().Key(c.launchedKey("dl-1")).Value(string(rawLaunch)).Ex(time.Minute).Build()).Error(); err != nil {
		t.Fatalf("set launch: %v", err)
	}

	a := api.New(infra.pool, st, apierr.NewErrors(), "test")
	c.activityRoutes(a)

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/canvas/deep-links/dl-1/files", nil)
	rec := httptest.NewRecorder()
	a.Mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if acquiredOnFolders != 0 || acquiredOnFiles != 0 {
		t.Errorf("acquired PG conns during LMS HTTP: folders=%d files=%d, want 0/0", acquiredOnFolders, acquiredOnFiles)
	}
	if pingErr != nil {
		t.Errorf("pool.Ping during LMS HTTP failed: %v", pingErr)
	}
	var listed []File
	if err := json.Unmarshal(rec.Body.Bytes(), &listed); err != nil {
		t.Fatalf("decode files: %v", err)
	}
	if len(listed) != 1 || listed[0].Path != "README.md" {
		t.Fatalf("listed = %+v, want README.md", listed)
	}
}

func TestTokenRefreshReleasesDBDeduplicatesAndPreservesNewer(t *testing.T) {
	if testing.Short() {
		t.Skip("extended test")
	}
	infra := setupTestInfra(t, 1)
	signer := security.NewSigner("test-secret")

	var mu sync.Mutex
	spent := map[string]bool{}
	var refreshes atomic.Int32
	var acquiredDuringOAuth atomic.Int32
	var pingFailedDuringOAuth atomic.Bool
	var oauthGate chan struct{}
	var oauthEntered func()
	var nextAccess, nextRefresh string
	var nextExpiresIn int

	lmsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/login/oauth2/token" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = r.ParseForm()
		acquiredDuringOAuth.Store(infra.pool.Stat().AcquiredConns())
		// With pool_max_conns=1, this proves no PG tx or row lock is held during OAuth HTTP.
		if err := infra.pool.Ping(r.Context()); err != nil {
			pingFailedDuringOAuth.Store(true)
		}
		mu.Lock()
		gate, entered := oauthGate, oauthEntered
		acc, ref, exp := nextAccess, nextRefresh, nextExpiresIn
		token := r.Form.Get("refresh_token")
		alreadySpent := spent[token]
		spent[token] = true
		mu.Unlock()
		if entered != nil {
			entered()
		}
		if gate != nil {
			<-gate
		}
		refreshes.Add(1)
		w.Header().Set("Content-Type", "application/json")
		if alreadySpent {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant"})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": acc, "refresh_token": ref, "token_type": "Bearer", "expires_in": exp,
		})
	}))
	defer lmsSrv.Close()

	userID, p, _ := seedTeacherAndCourse(t, infra.pool, signer, lmsSrv.URL, lmsSrv.URL+"/jwks")
	st := newTestSettings(t, infra.pool, "platform:\n  external_url: https://idekube.test\ncanvas:\n  allow_private_networks: true\n")
	deps := &module.Deps{Pool: infra.pool, Bus: infra.bus, Settings: st, Signer: signer}
	c1 := newTestCanvas(t, deps)
	c2 := newTestCanvas(t, deps)

	// 1. Concurrent callers on one replica coalesce via singleflight with 0 DB locks held.
	expiring := time.Now().Add(10 * time.Second)
	if err := store.New(infra.pool).SaveToken(t.Context(), store.SaveTokenParams{
		UserID: userID, PlatformID: p.ID, AccessToken: signer.Seal([]byte("access-1")),
		RefreshToken: signer.Seal([]byte("r1")), ExpiresAt: &expiring,
	}); err != nil {
		t.Fatalf("save token: %v", err)
	}
	mu.Lock()
	nextAccess, nextRefresh, nextExpiresIn = "access-2", "r2", 3600
	mu.Unlock()

	var wg sync.WaitGroup
	errs := make(chan error, 8)
	got := make(chan string, 8)
	for range 8 {
		wg.Go(func() {
			tok, err := c1.token(t.Context(), userID, p)
			if err != nil {
				errs <- err
				return
			}
			got <- tok
		})
	}
	wg.Wait()
	close(errs)
	close(got)
	for err := range errs {
		t.Fatalf("concurrent c1.token failed: %v", err)
	}
	for tok := range got {
		if tok != "access-2" {
			t.Errorf("got token %q, want access-2", tok)
		}
	}
	if refreshes.Load() != 1 {
		t.Errorf("refreshes = %d, want 1", refreshes.Load())
	}
	if acquiredDuringOAuth.Load() != 0 {
		t.Errorf("acquired PG conns during OAuth = %d, want 0", acquiredDuringOAuth.Load())
	}
	if pingFailedDuringOAuth.Load() {
		t.Error("pool.Ping failed during OAuth refresh")
	}

	// Fast path on fresh token makes 0 OAuth calls.
	tok, err := c1.token(t.Context(), userID, p)
	if err != nil || tok != "access-2" {
		t.Fatalf("fast path token = (%q, %v), want (access-2, nil)", tok, err)
	}
	if refreshes.Load() != 1 {
		t.Errorf("fast path triggered refresh: refreshes = %d", refreshes.Load())
	}

	// 2. Concurrent callers across two replicas coordinate via Valkey lock.
	if err := store.New(infra.pool).SaveToken(t.Context(), store.SaveTokenParams{
		UserID: userID, PlatformID: p.ID, AccessToken: signer.Seal([]byte("access-2")),
		RefreshToken: signer.Seal([]byte("r2")), ExpiresAt: &expiring,
	}); err != nil {
		t.Fatalf("save expiring token: %v", err)
	}
	peerGate := make(chan struct{})
	releasePeer := sync.OnceFunc(func() { close(peerGate) })
	defer releasePeer()
	peerEntered := make(chan struct{})
	mu.Lock()
	nextAccess, nextRefresh, nextExpiresIn = "access-3", "r3", 3600
	oauthGate, oauthEntered = peerGate, sync.OnceFunc(func() { close(peerEntered) })
	mu.Unlock()

	peerDone := make(chan error, 1)
	go func() {
		token, err := c1.token(t.Context(), userID, p)
		if err == nil && token != "access-3" {
			err = fmt.Errorf("token = %q, want access-3", token)
		}
		peerDone <- err
	}()
	<-peerEntered
	_, err = c2.token(t.Context(), userID, p)
	busy, ok := errors.AsType[*apierr.Error](err)
	if !ok || busy.Status != http.StatusServiceUnavailable || busy.RetryAfter == 0 || apierr.NewErrors().Classify(err).Permanent {
		t.Fatalf("concurrent replica should receive a retryable refusal, got %v", err)
	}
	releasePeer()
	if err := <-peerDone; err != nil {
		t.Fatal(err)
	}
	if token, err := c2.token(t.Context(), userID, p); err != nil || token != "access-3" {
		t.Fatalf("peer did not reuse the completed refresh: token = %q, err = %v", token, err)
	}
	if refreshes.Load() != 2 {
		t.Errorf("cross-replica refreshes total = %d, want 2", refreshes.Load())
	}

	// 3. A stale refresh finishing after a newer token was saved does not overwrite it.
	if err := store.New(infra.pool).SaveToken(t.Context(), store.SaveTokenParams{
		UserID: userID, PlatformID: p.ID, AccessToken: signer.Seal([]byte("access-3")),
		RefreshToken: signer.Seal([]byte("r3")), ExpiresAt: &expiring,
	}); err != nil {
		t.Fatalf("save expiring token: %v", err)
	}
	gate := make(chan struct{})
	entered := make(chan struct{})
	mu.Lock()
	oauthGate, oauthEntered = gate, sync.OnceFunc(func() { close(entered) })
	nextAccess, nextRefresh, nextExpiresIn = "stale-access", "r-stale", 1800
	mu.Unlock()

	done := make(chan string, 1)
	doneErr := make(chan error, 1)
	go func() {
		tok, err := c1.token(t.Context(), userID, p)
		done <- tok
		doneErr <- err
	}()
	<-entered
	newerExpiryTime := time.Now().Add(2 * time.Hour)
	if err := store.New(infra.pool).SaveToken(t.Context(), store.SaveTokenParams{
		UserID: userID, PlatformID: p.ID, AccessToken: signer.Seal([]byte("newer-access")),
		RefreshToken: signer.Seal([]byte("r-newer")), ExpiresAt: &newerExpiryTime,
	}); err != nil {
		t.Fatalf("save newer token: %v", err)
	}
	close(gate)
	if err := <-doneErr; err != nil {
		t.Fatalf("c1.token failed: %v", err)
	}
	if gotTok := <-done; gotTok != "newer-access" {
		t.Errorf("returned token = %q, want newer-access", gotTok)
	}
	stored, err := store.New(infra.pool).GetToken(t.Context(), store.GetTokenParams{UserID: userID, PlatformID: p.ID})
	if err != nil {
		t.Fatalf("get stored token: %v", err)
	}
	opened, err := signer.Open(stored.AccessToken)
	if err != nil || string(opened) != "newer-access" {
		t.Fatalf("stored access token = (%q, %v), want newer-access", string(opened), err)
	}
}

func TestTokenRefreshRequiresDistributedLock(t *testing.T) {
	if testing.Short() {
		t.Skip("extended test")
	}
	for _, state := range []string{"held", "unavailable", "missing"} {
		t.Run(state, func(t *testing.T) {
			infra := setupTestInfra(t, 1)
			signer := security.NewSigner("test-secret")
			var refreshes atomic.Int32
			lms := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				refreshes.Add(1)
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"access_token":"renewed","refresh_token":"next","token_type":"Bearer","expires_in":3600}`)
			}))
			defer lms.Close()
			userID, p, _ := seedTeacherAndCourse(t, infra.pool, signer, lms.URL, lms.URL+"/jwks")
			expired := time.Now().Add(-time.Minute)
			if err := store.New(infra.pool).SaveToken(t.Context(), store.SaveTokenParams{
				UserID: userID, PlatformID: p.ID, AccessToken: signer.Seal([]byte("old")),
				RefreshToken: signer.Seal([]byte("one-time")), ExpiresAt: &expired,
			}); err != nil {
				t.Fatal(err)
			}
			c := newTestCanvas(t, &module.Deps{
				Pool: infra.pool, Bus: infra.bus, Signer: signer, Settings: newCanvasSettings(t, true),
			})
			switch state {
			case "held":
				if err := infra.bus.Client.Do(t.Context(), infra.bus.Client.B().Set().
					Key(c.refreshLockKey(userID, p.ID)).Value("peer").Px(refreshLockTTL).Build()).Error(); err != nil {
					t.Fatal(err)
				}
			case "unavailable":
				infra.bus.Client.Close()
			case "missing":
				c.d.Bus = nil
			}
			_, err := c.refreshToken(t.Context(), userID, p)
			failure, ok := errors.AsType[*apierr.Error](err)
			if !ok || failure.Status != http.StatusServiceUnavailable || failure.RetryAfter == 0 || apierr.NewErrors().Classify(err).Permanent {
				t.Fatalf("expected a retryable refusal without a lock, got %v", err)
			}
			if got := refreshes.Load(); got != 0 {
				t.Fatalf("spent a refresh token without holding the lock: %d requests", got)
			}
		})
	}
}

func TestTakeOldBundleDeleteFailureIsNonFatal(t *testing.T) {
	if testing.Short() {
		t.Skip("extended test")
	}
	infra := setupTestInfra(t, 2)
	signer := security.NewSigner("test-secret")

	var putKey, deletedKey atomic.Value
	s3Srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPut:
			_, _ = io.Copy(io.Discard, r.Body)
			putKey.Store(r.URL.Path)
			w.Header().Set("ETag", `"etag-1"`)
			w.WriteHeader(http.StatusOK)
		case http.MethodDelete:
			deletedKey.Store(r.URL.Path)
			w.WriteHeader(http.StatusInternalServerError)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer s3Srv.Close()

	st := newTestSettings(t, infra.pool, fmt.Sprintf(`
object_storage:
  endpoint: %s
  bucket: test-bucket
  access_key: ak
  secret_key: sk
  path_style: true
`, s3Srv.URL))

	userID, p, _ := seedTeacherAndCourse(t, infra.pool, signer, "https://lms.test", "https://lms.test/jwks")
	activity, err := store.New(infra.pool).CreateActivity(t.Context(), store.CreateActivityParams{
		PlatformID: p.ID, ContextID: "ctx-1", Title: "Lab 1", CPUm: 500, MemoryMB: 512, Files: json.RawMessage(`[]`), CreatedBy: &userID,
	})
	if err != nil {
		t.Fatalf("create activity: %v", err)
	}
	const oldBundle = "canvas/activities/old-bundle.tar.gz"
	if _, err := store.New(infra.pool).Bundled(t.Context(), store.BundledParams{
		ID: activity.ID, Bundle: oldBundle, BundleBytes: 10, Generation: activity.RequestedGeneration,
	}); err != nil {
		t.Fatalf("seed previous bundle: %v", err)
	}

	c := newTestCanvas(t, &module.Deps{
		Pool:     infra.pool,
		Settings: st,
		Objects:  objectstore.New(st),
		Signer:   signer,
	})

	payload, _ := json.Marshal(snapshotOf{Activity: activity.ID})
	if err := c.snapshot(t.Context(), &jobs.Job{Payload: payload}); err != nil {
		t.Fatalf("snapshot failed when deleting old bundle failed: %v", err)
	}

	updated, err := store.New(infra.pool).GetActivity(t.Context(), activity.ID)
	if err != nil {
		t.Fatalf("get activity: %v", err)
	}
	if updated.State != "ready" {
		t.Errorf("activity state = %q, want ready", updated.State)
	}
	if updated.StatusMessage != "" {
		t.Errorf("activity status_message = %q, want empty", updated.StatusMessage)
	}
	if updated.Bundle == "" || updated.Bundle == oldBundle {
		t.Errorf("activity bundle = %q, want new bundle distinct from %q", updated.Bundle, oldBundle)
	}
	if gotDel, _ := deletedKey.Load().(string); !strings.HasSuffix(gotDel, "/"+oldBundle) {
		t.Errorf("deleted key = %q, want suffix /%s", gotDel, oldBundle)
	}
	if gotPut, _ := putKey.Load().(string); !strings.HasSuffix(gotPut, "/"+updated.Bundle) {
		t.Errorf("uploaded key = %q, want suffix /%s", gotPut, updated.Bundle)
	}
}

func TestPlatformDeleteAndUpsertPruneVerifiers(t *testing.T) {
	if testing.Short() {
		t.Skip("extended test")
	}
	infra := setupTestInfra(t, 2)
	signer := security.NewSigner("test-secret")
	st := newTestSettings(t, infra.pool, "platform:\n  external_url: https://idekube.test\ncanvas:\n  allow_private_networks: true\n")

	jwks1, _ := jwksServer(t, "k1")
	jwks2, _ := jwksServer(t, "k2")

	ev := events.New(nil)
	if err := ev.Declare(Name, []string{"canvas.register", "canvas.unregister"}, nil); err != nil {
		t.Fatalf("declare events: %v", err)
	}
	c := newTestCanvas(t, &module.Deps{
		Pool:     infra.pool,
		Bus:      infra.bus,
		Settings: st,
		Signer:   signer,
		Audit:    audit.New(ev),
	})

	a := api.New(infra.pool, st, apierr.NewErrors(), "test")
	adminID := uuid.New()
	a.Authenticate(func(_ context.Context, _ db.DBTX, _ string) (*authz.Principal, error) {
		return authz.NewPrincipal(adminID, "admin", []string{"canvas_admin"}, map[string][]string{"canvas_admin": {Manage}}), nil
	})
	c.platformRoutes(a)

	doReq := func(method, target, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(t.Context(), method, target, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer test")
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		a.Mux.ServeHTTP(rec, req)
		return rec
	}

	makeBody := func(title, clientID, jwks string) string {
		b, _ := json.Marshal(PlatformIn{
			Title: title, Issuer: "https://canvas.test", ClientID: clientID,
			BaseURL: "https://canvas.test", AuthURL: "https://canvas.test/auth",
			TokenURL: "https://canvas.test/token", JWKSURL: jwks,
		})
		return string(b)
	}

	r1 := doReq(http.MethodPost, "/v1/canvas/platforms", makeBody("P1", "c1", jwks1.URL))
	if r1.Code != http.StatusCreated {
		t.Fatalf("create P1: %d %s", r1.Code, r1.Body.String())
	}
	var p1 PlatformOut
	_ = json.Unmarshal(r1.Body.Bytes(), &p1)

	r2 := doReq(http.MethodPost, "/v1/canvas/platforms", makeBody("P2", "c2", jwks1.URL))
	if r2.Code != http.StatusCreated {
		t.Fatalf("create P2: %d %s", r2.Code, r2.Body.String())
	}
	var p2 PlatformOut
	_ = json.Unmarshal(r2.Body.Bytes(), &p2)

	if _, err := c.keys(jwks1.URL); err != nil {
		t.Fatalf("keys(jwks1): %v", err)
	}

	// Deleting P1 keeps jwks1 cached because P2 still references it.
	if rec := doReq(http.MethodDelete, "/v1/canvas/platforms/"+p1.ID.String(), ""); rec.Code != http.StatusNoContent {
		t.Fatalf("delete P1: %d %s", rec.Code, rec.Body.String())
	}
	c.mu.Lock()
	_, stillCached := c.verifier[jwks1.URL]
	c.mu.Unlock()
	if !stillCached {
		t.Fatal("jwks1 verifier should remain cached while P2 still uses it")
	}

	// Upserting P2 with a new JWKS URL prunes jwks1.
	if rec := doReq(http.MethodPost, "/v1/canvas/platforms", makeBody("P2", "c2", jwks2.URL)); rec.Code != http.StatusCreated {
		t.Fatalf("upsert P2: %d %s", rec.Code, rec.Body.String())
	}
	c.mu.Lock()
	_, hasOld := c.verifier[jwks1.URL]
	c.mu.Unlock()
	if hasOld {
		t.Fatal("jwks1 verifier should be pruned after P2 switched to jwks2")
	}

	// Caching jwks2 and then deleting P2 prunes jwks2.
	if _, err := c.keys(jwks2.URL); err != nil {
		t.Fatalf("keys(jwks2): %v", err)
	}
	if rec := doReq(http.MethodDelete, "/v1/canvas/platforms/"+p2.ID.String(), ""); rec.Code != http.StatusNoContent {
		t.Fatalf("delete P2: %d %s", rec.Code, rec.Body.String())
	}
	c.mu.Lock()
	remaining := len(c.verifier)
	c.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("remaining verifiers after deleting last platform = %d, want 0", remaining)
	}
}
