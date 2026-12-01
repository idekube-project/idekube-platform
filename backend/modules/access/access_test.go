package access

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/bus"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/security"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/modules/user"
	"github.com/idekube-project/idekube-platform/backend/modules/workspace"
	wsstore "github.com/idekube-project/idekube-platform/backend/modules/workspace/store"
	"github.com/idekube-project/idekube-platform/backend/worker"
)

func TestDecideRejectsInvalidCredentialsWithoutDB(t *testing.T) {
	t.Parallel()
	// Pool is nil: any database call would panic, proving invalid credentials
	// are rejected purely on HMAC verification with zero DB round-trips.
	a := &Access{
		d: &module.Deps{
			Signer: security.NewSigner("test-secret"),
		},
	}
	out, err := a.decide(t.Context(), uuid.New(), &workerv1.Authorize{
		Workspace: "ws-1",
		Ticket:    "forged",
		Session:   "also-forged",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.Allowed {
		t.Fatal("expected forged credentials to be denied")
	}
}

func TestClassifyActivityStrictAndLegacy(t *testing.T) {
	t.Parallel()
	const threshold = 8192

	// Legacy agent reports only Bytes: treat as both total and workspace traffic,
	// and do not emit connection state.
	legacy := classifyActivity(&workerv1.Activity{
		Bytes: map[string]uint64{"a": 10000, "b": 500},
	}, threshold)
	slices.Sort(legacy.total)
	slices.Sort(legacy.workspace)
	if !slices.Equal(legacy.total, []string{"a"}) || !slices.Equal(legacy.workspace, []string{"a"}) {
		t.Fatalf("unexpected legacy classification: %+v", legacy)
	}
	if len(legacy.connected) != 0 || len(legacy.disconnected) != 0 {
		t.Fatalf("legacy agent should not set connected/disconnected: %+v", legacy)
	}

	// Strict-capable agent separates sidecar-only traffic from workspace traffic
	// and reports active connections.
	strict := classifyActivity(&workerv1.Activity{
		Bytes: map[string]uint64{
			"sidecar-only": 50000,
			"active-ws":    20000,
			"http-burst":   12000,
			"open-idle":    100,
		},
		WsBytes: map[string]uint64{
			"active-ws":  15000,
			"http-burst": 12000,
			"open-idle":  100,
		},
		ActiveConnections: map[string]uint32{
			"sidecar-only": 0,
			"active-ws":    2,
			"http-burst":   0, // short-lived HTTP request finished before scrape
			"open-idle":    1, // open tab, no traffic above threshold
			"abandoned":    0,
		},
	}, threshold)
	slices.Sort(strict.total)
	slices.Sort(strict.workspace)
	slices.Sort(strict.connected)
	slices.Sort(strict.disconnected)
	if !slices.Equal(strict.total, []string{"active-ws", "http-burst", "sidecar-only"}) {
		t.Fatalf("unexpected total: %v", strict.total)
	}
	if !slices.Equal(strict.workspace, []string{"active-ws", "http-burst"}) {
		t.Fatalf("sidecar-only traffic must not enter workspace activity: %v", strict.workspace)
	}
	if !slices.Equal(strict.connected, []string{"active-ws", "http-burst", "open-idle"}) {
		t.Fatalf("unexpected connected: %v", strict.connected)
	}
	if !slices.Equal(strict.disconnected, []string{"abandoned", "sidecar-only"}) {
		t.Fatalf("unexpected disconnected: %v", strict.disconnected)
	}
}

func TestResolveActivityBatchConnectedBeatsDisconnected(t *testing.T) {
	t.Parallel()
	batch := resolveActivityBatch(
		map[string]string{"a": "1700000000"},
		map[string]string{"a": "1700000005"},
		map[string]string{"a": "1700000010", "ha": "1700000010"},
		map[string]string{"ha": "1700000012", "gone": "1700000015"},
	)
	if !batch.Total["a"].Equal(time.Unix(1700000000, 0)) {
		t.Fatalf("unexpected total: %v", batch.Total)
	}
	if !batch.Workspace["a"].Equal(time.Unix(1700000005, 0)) {
		t.Fatalf("unexpected workspace: %v", batch.Workspace)
	}
	slices.Sort(batch.Connected)
	if !slices.Equal(batch.Connected, []string{"a", "ha"}) {
		t.Fatalf("unexpected connected: %v", batch.Connected)
	}
	if _, ok := batch.Disconnected["ha"]; ok {
		t.Fatalf("active connection on another replica must override disconnected: %v", batch.Disconnected)
	}
	if !batch.Disconnected["gone"].Equal(time.Unix(1700000015, 0)) {
		t.Fatalf("unexpected disconnected: %v", batch.Disconnected)
	}
}

func TestAccessMetaEncodingAndSessionCookiePreservesBinding(t *testing.T) {
	t.Parallel()
	// Legacy empty session claim remains accepted for rolling upgrades.
	legacy, ok := decodeAccessMeta("")
	if !ok || legacy.hasVersion || legacy.sessionID != "" || legacy.ticketID != "" {
		t.Fatalf("legacy decode = (%+v, %v)", legacy, ok)
	}
	// Malformed session claims are rejected.
	for _, bad := range []string{"invalid", "vnotnum|sid", "v1", "v1|sid|jti|extra"} {
		if _, ok := decodeAccessMeta(bad); ok {
			t.Errorf("decodeAccessMeta(%q) unexpectedly succeeded", bad)
		}
	}

	signer := security.NewSigner("test-secret")
	st := settings.NewStore(nil, "")
	if err := st.Register(Section); err != nil {
		t.Fatal(err)
	}
	a := &Access{d: &module.Deps{Signer: signer, Settings: st}}
	account := uuid.New()
	ticket := signer.EncodeClaims(Audience("ws-1"), security.Claims{
		Subject: account.String(),
		Session: encodeAccessMeta(7, "sess-abc", "jti-xyz"),
	}, ticketTTL)

	h, ok := a.holder("ws-1", ticket)
	if !ok || h.account != account || !h.meta.hasVersion || h.meta.credVersion != 7 || h.meta.sessionID != "sess-abc" || h.meta.ticketID != "jti-xyz" {
		t.Fatalf("holder(ticket) = (%+v, %v)", h, ok)
	}

	cookie := a.session(workspace.Workspace{Workspace: wsstore.Workspace{ID: "ws-1"}}, account, h.meta)
	sessionHeld, ok := a.holder("ws-1", cookie.Value)
	if !ok || !sessionHeld.meta.hasVersion || sessionHeld.meta.credVersion != 7 || sessionHeld.meta.sessionID != "sess-abc" || sessionHeld.meta.ticketID != "" {
		t.Fatalf("holder(cookie) = (%+v, %v), want credVersion=7 sid=sess-abc jti=''", sessionHeld, ok)
	}
}

func TestSessionCookieSameSiteAndPartitioned(t *testing.T) {
	t.Parallel()
	signer := security.NewSigner("test-secret")
	account := uuid.New()
	httpsWS := workspace.Workspace{
		Workspace: wsstore.Workspace{ID: "ws-1"},
		Worker:    wsstore.Worker{Name: "w-https", Scheme: "https", Domain: "ws.example.org"},
	}
	httpWS := workspace.Workspace{
		Workspace: wsstore.Workspace{ID: "ws-1"},
		Worker:    wsstore.Worker{Name: "w-http", Scheme: "http", Domain: "ws.example.local"},
	}

	newAccess := func(sameSite string) *Access {
		st := settings.NewStore(nil, "")
		sec := settings.New("access", "Workspace access", func() Settings {
			return Settings{SessionTTLS: 3600, ActivityBytes: 8192, CookieSameSite: sameSite}
		})
		if err := st.Register(sec); err != nil {
			t.Fatal(err)
		}
		return &Access{
			d:   &module.Deps{Signer: signer, Settings: st},
			log: slog.New(slog.DiscardHandler),
		}
	}

	// Default "lax" emits SameSite=Lax without Partitioned.
	laxAccess := newAccess("lax")
	laxHTTPS := laxAccess.session(httpsWS, account, accessMeta{})
	if laxHTTPS.SameSite != http.SameSiteLaxMode || !laxHTTPS.Secure || !laxHTTPS.HttpOnly || laxHTTPS.Partitioned {
		t.Fatalf("lax HTTPS cookie = %+v, want Lax+Secure+HttpOnly+!Partitioned", laxHTTPS)
	}
	if strings.Contains(laxHTTPS.String(), "Partitioned") {
		t.Fatalf("lax HTTPS Set-Cookie unexpectedly contains Partitioned: %q", laxHTTPS.String())
	}
	laxHTTP := laxAccess.session(httpWS, account, accessMeta{})
	if laxHTTP.SameSite != http.SameSiteLaxMode || laxHTTP.Secure || !laxHTTP.HttpOnly || laxHTTP.Partitioned {
		t.Fatalf("lax HTTP cookie = %+v, want Lax+!Secure+HttpOnly+!Partitioned", laxHTTP)
	}

	// "none" on HTTPS emits SameSite=None; Secure; Partitioned.
	noneAccess := newAccess("none")
	noneHTTPS := noneAccess.session(httpsWS, account, accessMeta{})
	if noneHTTPS.SameSite != http.SameSiteNoneMode || !noneHTTPS.Secure || !noneHTTPS.HttpOnly || !noneHTTPS.Partitioned {
		t.Fatalf("none HTTPS cookie = %+v, want None+Secure+HttpOnly+Partitioned", noneHTTPS)
	}
	header := noneHTTPS.String()
	parsed, err := http.ParseSetCookie(header)
	if err != nil {
		t.Fatalf("ParseSetCookie(%q): %v", header, err)
	}
	if parsed.SameSite != http.SameSiteNoneMode || !parsed.Secure || !parsed.HttpOnly || !parsed.Partitioned {
		t.Fatalf("parsed none HTTPS Set-Cookie = %+v (raw=%q)", parsed, header)
	}

	// "none" on plain HTTP safely falls back to Lax without Partitioned.
	noneHTTP := noneAccess.session(httpWS, account, accessMeta{})
	if noneHTTP.SameSite != http.SameSiteLaxMode || noneHTTP.Secure || !noneHTTP.HttpOnly || noneHTTP.Partitioned {
		t.Fatalf("none HTTP cookie = %+v, want Lax+!Secure+HttpOnly+!Partitioned", noneHTTP)
	}
	if strings.Contains(noneHTTP.String(), "Partitioned") || strings.Contains(noneHTTP.String(), "SameSite=None") {
		t.Fatalf("none HTTP Set-Cookie must fall back to Lax: %q", noneHTTP.String())
	}

	// Settings enum rejects unsupported cookie_same_site values.
	st := settings.NewStore(nil, "")
	if err := st.Register(Section); err != nil {
		t.Fatal(err)
	}
	if _, err := Section.Overlay(st, settings.Doc{"cookie_same_site": "strict"}); err == nil {
		t.Fatal("expected invalid cookie_same_site enum value to fail validation")
	}
}

func TestSettingsGoldenMatchesSection(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile(filepath.Join("..", "..", "tests", "testdata", "settings", "access.json"))
	if err != nil {
		t.Fatal(err)
	}
	var golden struct {
		Name   string         `json:"name"`
		Title  string         `json:"title"`
		Schema map[string]any `json:"schema"`
		Value  map[string]any `json:"value"`
	}
	if err := json.Unmarshal(raw, &golden); err != nil {
		t.Fatal(err)
	}
	if golden.Name != Section.Name() || golden.Title != Section.Title() {
		t.Fatalf("golden header = (%q, %q), want (%q, %q)", golden.Name, golden.Title, Section.Name(), Section.Title())
	}
	wantSchemaBytes, _ := json.Marshal(Section.Schema())
	var wantSchema map[string]any
	_ = json.Unmarshal(wantSchemaBytes, &wantSchema)
	if !reflect.DeepEqual(golden.Schema, wantSchema) {
		gotJ, _ := json.MarshalIndent(golden.Schema, "", "  ")
		wantJ, _ := json.MarshalIndent(wantSchema, "", "  ")
		t.Fatalf("golden schema mismatch:\ngot:\n%s\nwant:\n%s", gotJ, wantJ)
	}
	wantValBytes, _ := json.Marshal(Section.Defaults())
	var wantVal map[string]any
	_ = json.Unmarshal(wantValBytes, &wantVal)
	if !reflect.DeepEqual(golden.Value, wantVal) {
		t.Fatalf("golden value = %v, want %v", golden.Value, wantVal)
	}
}

func TestChunkForgetArgs(t *testing.T) {
	t.Parallel()
	seen := make(map[string]string, 1205)
	for i := range 1205 {
		seen[fmt.Sprintf("ws-%04d", i)] = "1700000000"
	}
	chunks := chunkForgetArgs(seen, 500)
	if len(chunks) != 3 {
		t.Fatalf("got %d chunks, want 3", len(chunks))
	}
	totalArgs := 0
	for _, c := range chunks {
		if len(c) > 1000 || len(c)%2 != 0 {
			t.Fatalf("invalid chunk length %d", len(c))
		}
		totalArgs += len(c)
	}
	if totalArgs != 2410 {
		t.Fatalf("totalArgs = %d, want 2410", totalArgs)
	}
}

func TestRegisterTicketReturnsValkeyErrorAndAllowsNilBus(t *testing.T) {
	// Nil bus (unit tests) is a no-op returning nil.
	nilBusAccess := &Access{d: &module.Deps{}}
	if err := nilBusAccess.registerTicket(t.Context(), "jti-1"); err != nil {
		t.Fatalf("registerTicket with nil bus = %v, want nil", err)
	}

	// Valkey SET failure returns error (fail-closed) rather than swallowing it.
	valkeyURL := cmp.Or(os.Getenv("IDEKUBE_TEST_VALKEY_URL"), "valkey://127.0.0.1:6379/15")
	b, err := bus.Open(valkeyURL, "test-access-ticket-"+strings.ReplaceAll(uuid.NewString(), "-", ""))
	if err != nil {
		t.Skipf("valkey unavailable: %v", err)
	}
	if err := b.Client.Do(t.Context(), b.Client.B().Ping().Build()).Error(); err != nil {
		b.Close()
		t.Skipf("valkey unavailable: %v", err)
	}
	// Closing the bus client causes subsequent SET calls to fail deterministically.
	b.Close()

	a := &Access{d: &module.Deps{Bus: b}}
	if err := a.registerTicket(t.Context(), "jti-fail"); err == nil {
		t.Fatal("expected registerTicket to return error when Valkey SET fails")
	}
}

func openAccessTestSchema(t *testing.T, baseURL, prefix string) *pgxpool.Pool {
	t.Helper()
	admin, err := db.Open(t.Context(), baseURL)
	if err != nil {
		t.Skipf("postgres unavailable: %v", err)
	}
	if err := admin.Ping(t.Context()); err != nil {
		admin.Close()
		t.Skipf("postgres unavailable: %v", err)
	}
	schema := prefix + "_" + strings.ReplaceAll(uuid.NewString()[:12], "-", "")
	if _, err := admin.Exec(t.Context(), "CREATE SCHEMA "+schema); err != nil {
		admin.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+schema+" CASCADE")
		admin.Close()
	})
	parsed, err := url.Parse(baseURL)
	if err != nil {
		t.Fatal(err)
	}
	q := parsed.Query()
	q.Set("search_path", schema)
	parsed.RawQuery = q.Encode()
	pool, err := db.Open(t.Context(), parsed.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := pool.Exec(t.Context(), `
		CREATE TABLE users (
			id uuid PRIMARY KEY,
			username varchar(64) NOT NULL,
			status varchar(16) NOT NULL DEFAULT 'active',
			credentials_version bigint NOT NULL DEFAULT 1
		);
		CREATE TABLE roles (
			name varchar(64) PRIMARY KEY,
			builtin boolean NOT NULL DEFAULT false,
			permissions text[] NOT NULL DEFAULT '{}'
		);
		CREATE TABLE user_roles (
			user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			role varchar(64) NOT NULL REFERENCES roles(name) ON DELETE CASCADE,
			PRIMARY KEY (user_id, role)
		);
		CREATE TABLE team_members (
			team_id uuid NOT NULL,
			user_id uuid NOT NULL,
			role varchar(16) NOT NULL,
			PRIMARY KEY (team_id, user_id)
		);
	`); err != nil {
		t.Fatal(err)
	}
	return pool
}

func TestAdmitsUsesPrimaryPoolAndOpenURLReadsTxDirectly(t *testing.T) {
	if testing.Short() {
		t.Skip("extended test")
	}
	baseURL := cmp.Or(os.Getenv("IDEKUBE_TEST_DATABASE_URL"), "postgresql://idekube:idekube@127.0.0.1:5432/idekube_test")
	primaryPool := openAccessTestSchema(t, baseURL, "access_primary")
	replicaPool := openAccessTestSchema(t, baseURL, "access_replica")

	ctx := t.Context()
	aliceID := uuid.New()
	revokedID := uuid.New()
	teamID := uuid.New()

	// Primary has fresh state:
	// - alice is active at credentials_version=2 and is team admin.
	// - revoked is active at credentials_version=1 but REMOVED from team.
	for _, stmt := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO roles (name, builtin, permissions) VALUES ('member', true, '{}')`, nil},
		{`INSERT INTO users (id, username, status, credentials_version) VALUES ($1, 'alice', 'active', 2), ($2, 'revoked', 'active', 1)`, []any{aliceID, revokedID}},
		{`INSERT INTO user_roles (user_id, role) VALUES ($1, 'member'), ($2, 'member')`, []any{aliceID, revokedID}},
		{`INSERT INTO team_members (team_id, user_id, role) VALUES ($1, $2, 'admin')`, []any{teamID, aliceID}},
	} {
		if _, err := primaryPool.Exec(ctx, stmt.sql, stmt.args...); err != nil {
			t.Fatal(err)
		}
	}

	// Lagging replica still has stale state:
	// - alice is stuck at credentials_version=1.
	// - revoked is STILL a team admin.
	for _, stmt := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO roles (name, builtin, permissions) VALUES ('member', true, '{}')`, nil},
		{`INSERT INTO users (id, username, status, credentials_version) VALUES ($1, 'alice', 'active', 1), ($2, 'revoked', 'active', 1)`, []any{aliceID, revokedID}},
		{`INSERT INTO user_roles (user_id, role) VALUES ($1, 'member'), ($2, 'member')`, []any{aliceID, revokedID}},
		{`INSERT INTO team_members (team_id, user_id, role) VALUES ($1, $2, 'admin'), ($1, $3, 'admin')`, []any{teamID, aliceID, revokedID}},
	} {
		if _, err := replicaPool.Exec(ctx, stmt.sql, stmt.args...); err != nil {
			t.Fatal(err)
		}
	}

	signer := security.NewSigner("access-primary-test-secret")
	st := settings.NewStore(nil, "")
	if err := st.Register(Section); err != nil {
		t.Fatal(err)
	}
	apiInst := api.New(primaryPool, st, apierr.NewErrors(), "test")
	apiInst.SetReadPool(replicaPool)

	a := &Access{
		d:          &module.Deps{Pool: primaryPool, Signer: signer, Settings: st},
		principals: user.NewPrincipalCache(nil),
	}
	a.api.Store(apiInst)

	ws := workspace.Workspace{
		Workspace: wsstore.Workspace{ID: "ws-1", TeamID: teamID, CreatedBy: &aliceID},
		Worker:    wsstore.Worker{Scheme: "https", Domain: "ws.example.org"},
	}

	// 1. admits MUST read primaryPool (NOT replicaPool) for PrincipalCache:
	// stale v1 token is denied, fresh v2 token is admitted, and PrincipalCache is NOT poisoned with v1.
	okV1, err := a.admits(ctx, ws, held{account: aliceID, meta: accessMeta{credVersion: 1, hasVersion: true}})
	if err != nil || okV1 {
		t.Fatalf("admits(v1) = (%v, %v), want (false, nil)", okV1, err)
	}
	okV2, err := a.admits(ctx, ws, held{account: aliceID, meta: accessMeta{credVersion: 2, hasVersion: true}})
	if err != nil || !okV2 {
		t.Fatalf("admits(v2) = (%v, %v), want (true, nil)", okV2, err)
	}
	if _, ver, err := a.principals.GetVersion(ctx, primaryPool, aliceID); err != nil || ver != 2 {
		t.Fatalf("PrincipalCache version = (%d, %v), want (2, nil)", ver, err)
	}

	// 2. admits MUST read primaryPool (NOT replicaPool) for team.LevelIn:
	// user removed from team on primary (still admin on lagging replica) is denied.
	okRevoked, err := a.admits(ctx, ws, held{account: revokedID, meta: accessMeta{credVersion: 1, hasVersion: true}})
	if err != nil || okRevoked {
		t.Fatalf("admits(removed member) = (%v, %v), want (false, nil)", okRevoked, err)
	}

	// 3. Even if PrincipalCache holds stale v1, openURL reads credentials_version directly from tx (v2).
	staleCache := user.NewPrincipalCache(nil)
	if _, ver, err := staleCache.GetVersion(ctx, replicaPool, aliceID); err != nil || ver != 1 {
		t.Fatalf("seed stale cache = (%d, %v), want (1, nil)", ver, err)
	}
	a.principals = staleCache

	var opened string
	if err := db.In(ctx, primaryPool, func(tx *db.Tx) error {
		var err error
		opened, err = a.openURL(ctx, tx, &authz.Principal{ID: aliceID, Username: "alice", Session: "sid-1"}, ws, "/")
		return err
	}); err != nil {
		t.Fatalf("openURL: %v", err)
	}
	parsedURL, err := url.Parse(opened)
	if err != nil {
		t.Fatal(err)
	}
	ticket := parsedURL.Query().Get(worker.TicketParam)
	h, ok := a.holder(ws.Workspace.ID, ticket)
	if !ok || !h.meta.hasVersion || h.meta.credVersion != 2 {
		t.Fatalf("openURL minted ticket with meta %+v (ok=%v), want credVersion=2 from primary tx", h.meta, ok)
	}

	// 4. When Valkey SET fails, openURL fails closed instead of returning a broken ticket URL.
	valkeyURL := cmp.Or(os.Getenv("IDEKUBE_TEST_VALKEY_URL"), "valkey://127.0.0.1:6379/15")
	if closedBus, err := bus.Open(valkeyURL, "test-access-openurl-"+strings.ReplaceAll(uuid.NewString(), "-", "")); err == nil {
		if pingErr := closedBus.Client.Do(ctx, closedBus.Client.B().Ping().Build()).Error(); pingErr == nil {
			closedBus.Close()
			a.d.Bus = closedBus
			if err := db.In(ctx, primaryPool, func(tx *db.Tx) error {
				_, err := a.openURL(ctx, tx, &authz.Principal{ID: aliceID, Username: "alice", Session: "sid-1"}, ws, "/")
				return err
			}); err == nil {
				t.Fatal("expected openURL to fail when Valkey SET fails")
			}
		} else {
			closedBus.Close()
		}
	}
}

func TestDecideReadsPrimaryPoolAndImpersonationLifecycle(t *testing.T) {
	if testing.Short() {
		t.Skip("extended test")
	}
	baseURL := cmp.Or(os.Getenv("IDEKUBE_TEST_DATABASE_URL"), "postgresql://idekube:idekube@127.0.0.1:5432/idekube_test")
	primaryPool := openAccessTestSchema(t, baseURL, "access_decide_pri")
	replicaPool := openAccessTestSchema(t, baseURL, "access_decide_rep")

	valkeyURL := cmp.Or(os.Getenv("IDEKUBE_TEST_VALKEY_URL"), "valkey://127.0.0.1:6379/15")
	b, err := bus.Open(valkeyURL, "test-access-imp-"+strings.ReplaceAll(uuid.NewString(), "-", ""))
	if err != nil {
		t.Skipf("valkey unavailable: %v", err)
	}
	if err := b.Client.Do(t.Context(), b.Client.B().Ping().Build()).Error(); err != nil {
		b.Close()
		t.Skipf("valkey unavailable: %v", err)
	}
	t.Cleanup(b.Close)

	ctx := t.Context()
	// Add minimal teams, templates, workers, workspaces tables + worker_online function
	// so a.workspaces.Get runs unmodified against primaryPool and replicaPool.
	wsDDL := `
		CREATE FUNCTION worker_online(seen_at timestamptz) RETURNS boolean LANGUAGE sql STABLE AS $$
			SELECT seen_at IS NOT NULL AND seen_at > now() - interval '90 seconds'
		$$;
		CREATE TABLE teams (
			id uuid PRIMARY KEY,
			name varchar(128) NOT NULL DEFAULT 'team',
			personal_user_id uuid
		);
		CREATE TABLE templates (
			id uuid PRIMARY KEY,
			enabled boolean NOT NULL DEFAULT true,
			published integer
		);
		CREATE TABLE workers (
			id uuid PRIMARY KEY,
			name varchar(64) NOT NULL DEFAULT 'w',
			title varchar(128) NOT NULL DEFAULT '',
			state varchar(16) NOT NULL DEFAULT 'active',
			weight integer NOT NULL DEFAULT 1,
			token_digest bytea NOT NULL DEFAULT '\x00',
			token_prefix varchar(16) NOT NULL DEFAULT 'idkw',
			overrides jsonb NOT NULL DEFAULT '{}',
			domain varchar(255) NOT NULL DEFAULT 'ws.example.org',
			scheme varchar(8) NOT NULL DEFAULT 'https',
			agent_version varchar(64) NOT NULL DEFAULT '',
			inventory jsonb NOT NULL DEFAULT '{}',
			seen_at timestamptz,
			created_at timestamptz NOT NULL DEFAULT now(),
			updated_at timestamptz NOT NULL DEFAULT now(),
			maintenance_reason text NOT NULL DEFAULT '',
			resumed_at timestamptz,
			previous_token_digest bytea,
			previous_token_until timestamptz,
			strangers jsonb NOT NULL DEFAULT '[]',
			offline_told_at timestamptz,
			shortfall text NOT NULL DEFAULT '',
			drain_status jsonb NOT NULL DEFAULT '{}',
			ca_cert text NOT NULL DEFAULT '',
			ca_key bytea,
			prev_ca_cert text NOT NULL DEFAULT '',
			resumed_restore_id uuid,
			max_agent_epoch bigint NOT NULL DEFAULT 0
		);
		CREATE TABLE workspaces (
			id varchar(32) PRIMARY KEY,
			name varchar(128) NOT NULL DEFAULT 'dev',
			description text NOT NULL DEFAULT '',
			template_id uuid,
			spec jsonb NOT NULL DEFAULT '{}',
			cpu_m integer NOT NULL DEFAULT 1000,
			memory_mb integer NOT NULL DEFAULT 1024,
			gpu integer NOT NULL DEFAULT 0,
			desired varchar(16) NOT NULL DEFAULT 'running',
			idle_timeout_s integer NOT NULL DEFAULT 0,
			last_active_at timestamptz NOT NULL DEFAULT now(),
			started_at timestamptz,
			created_at timestamptz NOT NULL DEFAULT now(),
			updated_at timestamptz NOT NULL DEFAULT now(),
			generation integer NOT NULL DEFAULT 1,
			observed_generation integer NOT NULL DEFAULT 1,
			reconcile_at timestamptz,
			deleted_at timestamptz,
			phase varchar(16) NOT NULL DEFAULT 'running',
			status_message text NOT NULL DEFAULT '',
			team_id uuid NOT NULL REFERENCES teams(id),
			created_by uuid,
			template_revision integer,
			accelerator varchar(64) NOT NULL DEFAULT '',
			shm_mb integer NOT NULL DEFAULT 64,
			worker_id uuid NOT NULL REFERENCES workers(id),
			access_token text NOT NULL DEFAULT '',
			config_revision bigint NOT NULL DEFAULT 0,
			sidecar_image text NOT NULL DEFAULT '',
			lease_until timestamptz,
			claims integer NOT NULL DEFAULT 0,
			failures integer NOT NULL DEFAULT 0,
			status_code varchar(64) NOT NULL DEFAULT '',
			sidecar_token text NOT NULL DEFAULT '',
			auto_upgrade boolean NOT NULL DEFAULT false,
			required_revision integer,
			bandwidth_mbps integer NOT NULL DEFAULT 0,
			accelerators jsonb NOT NULL DEFAULT '{}',
			disconnected_at timestamptz,
			ssh_keys jsonb NOT NULL DEFAULT '[]'::jsonb
		);
	`
	for _, p := range []*pgxpool.Pool{primaryPool, replicaPool} {
		if _, err := p.Exec(ctx, wsDDL); err != nil {
			t.Fatal(err)
		}
	}

	workerID := uuid.New()
	teamOld, teamNew := uuid.New(), uuid.New()
	aliceID, adminID := uuid.New(), uuid.New()
	authz.Declare(authz.Permission{Name: user.Impersonate}, authz.Permission{Name: user.Read})

	seedUsersAndWorker := func(p *pgxpool.Pool, wsTeam uuid.UUID, deleted bool) {
		t.Helper()
		for _, stmt := range []struct {
			sql  string
			args []any
		}{
			{`INSERT INTO roles (name, builtin, permissions) VALUES ('user', true, '{}'), ('imp', false, ARRAY['user:impersonate', 'user:read'])`, nil},
			{`INSERT INTO users (id, username, status, credentials_version) VALUES ($1, 'alice', 'active', 1), ($2, 'impadmin', 'active', 2)`, []any{aliceID, adminID}},
			{`INSERT INTO user_roles (user_id, role) VALUES ($1, 'user'), ($2, 'imp')`, []any{aliceID, adminID}},
			{`INSERT INTO teams (id, name) VALUES ($1, 'old'), ($2, 'new')`, []any{teamOld, teamNew}},
			{`INSERT INTO team_members (team_id, user_id, role) VALUES ($1, $2, 'admin')`, []any{teamOld, aliceID}},
			{`INSERT INTO workers (id) VALUES ($1)`, []any{workerID}},
		} {
			if _, err := p.Exec(ctx, stmt.sql, stmt.args...); err != nil {
				t.Fatal(err)
			}
		}
		var delAt *time.Time
		if deleted {
			now := time.Now().UTC()
			delAt = &now
		}
		if _, err := p.Exec(ctx, `INSERT INTO workspaces (id, team_id, created_by, worker_id, deleted_at) VALUES ('ws-live', $1, $2, $3, $4)`,
			wsTeam, aliceID, workerID, delAt); err != nil {
			t.Fatal(err)
		}
	}
	// Primary moved ws-live to teamNew, while lagging replica still shows ws-live in teamOld!
	seedUsersAndWorker(primaryPool, teamNew, false)
	seedUsersAndWorker(replicaPool, teamOld, false)

	signer := security.NewSigner("access-decide-impersonation-secret!")
	st := settings.NewStore(nil, "")
	if err := st.Register(Section); err != nil {
		t.Fatal(err)
	}
	apiInst := api.New(primaryPool, st, apierr.NewErrors(), "test")
	apiInst.SetReadPool(replicaPool)

	sessions := user.NewSessions(b, signer)
	a := &Access{
		d:          &module.Deps{Pool: primaryPool, Bus: b, Signer: signer, Settings: st},
		workspaces: &workspace.Workspaces{},
		principals: user.NewPrincipalCache(b),
		sessions:   sessions,
	}
	a.api.Store(apiInst)

	_, aliceSID, err := sessions.Issue(ctx, aliceID, 1, "", "password", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	aliceCookie := signer.EncodeClaims(Audience("ws-live"), security.Claims{
		Subject: aliceID.String(),
		Session: encodeAccessMeta(1, aliceSID, ""),
	}, time.Hour)

	// P0-04: decide MUST query primaryPool, denying alice after workspace moved to teamNew
	// even though lagging replicaPool still shows ws-live in teamOld!
	res, err := a.decide(ctx, workerID, &workerv1.Authorize{Workspace: "ws-live", Session: aliceCookie})
	if err != nil {
		t.Fatalf("decide: %v", err)
	}
	if res.Allowed {
		t.Fatal("decide read lagging replica and allowed former team member after workspace team transfer")
	}

	// Move ws-live back to teamOld on primary -> alice is now allowed.
	if _, err := primaryPool.Exec(ctx, `UPDATE workspaces SET team_id = $1 WHERE id = 'ws-live'`, teamOld); err != nil {
		t.Fatal(err)
	}
	res, err = a.decide(ctx, workerID, &workerv1.Authorize{Workspace: "ws-live", Session: aliceCookie})
	if err != nil || !res.Allowed {
		t.Fatalf("decide on primary teamOld = (%+v, %v), want allowed", res, err)
	}

	// Soft-deleting on primary (still live on lagging replica) immediately denies!
	if _, err := primaryPool.Exec(ctx, `UPDATE workspaces SET deleted_at = now() WHERE id = 'ws-live'`); err != nil {
		t.Fatal(err)
	}
	res, err = a.decide(ctx, workerID, &workerv1.Authorize{Workspace: "ws-live", Session: aliceCookie})
	if err != nil || res.Allowed {
		t.Fatalf("decide allowed soft-deleted workspace from lagging replica: (%+v, %v)", res, err)
	}
	if _, err := primaryPool.Exec(ctx, `UPDATE workspaces SET deleted_at = NULL WHERE id = 'ws-live'`); err != nil {
		t.Fatal(err)
	}

	// P0-01: Impersonation lifecycle across openURL ticket -> session cookie -> gateway decide/admits.
	_, parentSID, err := sessions.Issue(ctx, adminID, 2, "", "password", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	impVer := int64(2)
	until := time.Now().Add(20 * time.Minute)
	impActor := security.Actor{
		Subject:            adminID.String(),
		Username:           "impadmin",
		Until:              until.Unix(),
		Session:            parentSID,
		CredentialsVersion: &impVer,
	}
	_, impSID, err := sessions.Impersonate(ctx, aliceID, 1, impActor)
	if err != nil {
		t.Fatal(err)
	}

	wsObj := workspace.Workspace{
		Workspace: wsstore.Workspace{ID: "ws-live", TeamID: teamOld, CreatedBy: &aliceID, WorkerID: workerID},
		Worker:    wsstore.Worker{Scheme: "https", Domain: "ws.example.org"},
	}
	impPrincipal := &authz.Principal{
		ID:       aliceID,
		Username: "alice",
		Session:  impSID,
		Impersonator: &authz.Impersonator{
			ID:                 adminID,
			Username:           "impadmin",
			Until:              until,
			Session:            parentSID,
			CredentialsVersion: &impVer,
		},
	}

	var opened string
	if err := db.In(ctx, primaryPool, func(tx *db.Tx) error {
		var err error
		opened, err = a.openURL(ctx, tx, impPrincipal, wsObj, "/")
		return err
	}); err != nil {
		t.Fatalf("openURL(impersonated): %v", err)
	}
	parsedURL, _ := url.Parse(opened)
	ticket := parsedURL.Query().Get(worker.TicketParam)

	// Trading ticket succeeds and returns a cookie preserving impersonator binding and clamped MaxAge.
	decided, err := a.decide(ctx, workerID, &workerv1.Authorize{Workspace: "ws-live", Ticket: ticket})
	if err != nil || !decided.Allowed || decided.SetCookie == "" {
		t.Fatalf("decide(impersonated ticket) = (%+v, %v), want allowed with SetCookie", decided, err)
	}
	cookieVal := strings.TrimPrefix(strings.Split(decided.SetCookie, ";")[0], worker.SessionCookie+"=")
	cookieHeld, ok := a.holder("ws-live", cookieVal)
	if !ok || cookieHeld.meta.impersonator == nil || cookieHeld.meta.impersonator.Session != parentSID ||
		cookieHeld.meta.impersonator.CredentialsVersion == nil || *cookieHeld.meta.impersonator.CredentialsVersion != 2 {
		t.Fatalf("session cookie lost impersonator binding: (%+v, %v)", cookieHeld, ok)
	}

	// Cookie works while impersonator is active, holds user:impersonate, and parent session is live.
	decided, err = a.decide(ctx, workerID, &workerv1.Authorize{Workspace: "ws-live", Session: cookieVal})
	if err != nil || !decided.Allowed {
		t.Fatalf("decide(impersonated cookie) = (%+v, %v), want allowed", decided, err)
	}

	// Impersonator loses user:impersonate -> gateway IMMEDIATELY denies!
	if _, err := primaryPool.Exec(ctx, `UPDATE roles SET permissions = ARRAY['user:read'] WHERE name = 'imp'`); err != nil {
		t.Fatal(err)
	}
	decided, err = a.decide(ctx, workerID, &workerv1.Authorize{Workspace: "ws-live", Session: cookieVal})
	if err != nil || decided.Allowed {
		t.Fatalf("gateway allowed impersonator after losing user:impersonate: (%+v, %v)", decided, err)
	}
	if _, err := primaryPool.Exec(ctx, `UPDATE roles SET permissions = ARRAY['user:impersonate', 'user:read'] WHERE name = 'imp'`); err != nil {
		t.Fatal(err)
	}

	// Impersonator password bump (credentials_version 2 -> 3) -> gateway IMMEDIATELY denies!
	if _, err := primaryPool.Exec(ctx, `UPDATE users SET credentials_version = 3 WHERE id = $1`, adminID); err != nil {
		t.Fatal(err)
	}
	if err := sessions.Keep(ctx, adminID, parentSID, 3); err != nil {
		t.Fatal(err)
	}
	decided, err = a.decide(ctx, workerID, &workerv1.Authorize{Workspace: "ws-live", Session: cookieVal})
	if err != nil || decided.Allowed {
		t.Fatalf("gateway allowed impersonator after credentials_version bump: (%+v, %v)", decided, err)
	}

	// Restore impersonator version, then revoke parent session -> gateway IMMEDIATELY denies!
	if _, err := primaryPool.Exec(ctx, `UPDATE users SET credentials_version = 2 WHERE id = $1`, adminID); err != nil {
		t.Fatal(err)
	}
	if err := sessions.Keep(ctx, adminID, parentSID, 2); err != nil {
		t.Fatal(err)
	}
	if _, err := sessions.Revoke(ctx, adminID, parentSID); err != nil {
		t.Fatal(err)
	}
	decided, err = a.decide(ctx, workerID, &workerv1.Authorize{Workspace: "ws-live", Session: cookieVal})
	if err != nil || decided.Allowed {
		t.Fatalf("gateway allowed impersonator after parent session revocation: (%+v, %v)", decided, err)
	}
}

func TestLookupWorkspaceTwoTablePrimaryQuery(t *testing.T) {
	if testing.Short() {
		t.Skip("extended test")
	}
	baseURL := cmp.Or(os.Getenv("IDEKUBE_TEST_DATABASE_URL"), "postgresql://idekube:idekube@127.0.0.1:5432/idekube_test")
	pool := openAccessTestSchema(t, baseURL, "access_2table")
	ctx := t.Context()

	// Intentionally create ONLY workers and workspaces (no teams, templates, or
	// worker_online function) to prove decide/lookupWorkspace uses the minimal
	// 2-table primary PK join instead of the 5-table GetWorkspace query.
	if _, err := pool.Exec(ctx, `
		CREATE TABLE workers (
			id uuid PRIMARY KEY,
			name varchar(64) NOT NULL,
			scheme varchar(8) NOT NULL
		);
		CREATE TABLE workspaces (
			id varchar(32) PRIMARY KEY,
			worker_id uuid NOT NULL REFERENCES workers(id),
			team_id uuid NOT NULL,
			created_by uuid,
			deleted_at timestamptz
		);
	`); err != nil {
		t.Fatal(err)
	}

	workerID := uuid.New()
	teamID := uuid.New()
	aliceID := uuid.New()
	for _, stmt := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO roles (name, builtin, permissions) VALUES ('member', true, '{}')`, nil},
		{`INSERT INTO users (id, username, status, credentials_version) VALUES ($1, 'alice', 'active', 1)`, []any{aliceID}},
		{`INSERT INTO user_roles (user_id, role) VALUES ($1, 'member')`, []any{aliceID}},
		{`INSERT INTO team_members (team_id, user_id, role) VALUES ($1, $2, 'member')`, []any{teamID, aliceID}},
		{`INSERT INTO workers (id, name, scheme) VALUES ($1, 'w-fast', 'https')`, []any{workerID}},
		{`INSERT INTO workspaces (id, worker_id, team_id, created_by) VALUES ('ws-fast', $1, $2, $3)`, []any{workerID, teamID, aliceID}},
	} {
		if _, err := pool.Exec(ctx, stmt.sql, stmt.args...); err != nil {
			t.Fatal(err)
		}
	}

	signer := security.NewSigner("two-table-lookup-secret!")
	st := settings.NewStore(nil, "")
	if err := st.Register(Section); err != nil {
		t.Fatal(err)
	}
	a := &Access{
		d: &module.Deps{Pool: pool, Signer: signer, Settings: st},
	}

	ws, err := a.lookupWorkspace(ctx, "ws-fast")
	if err != nil {
		t.Fatalf("lookupWorkspace(ws-fast): %v", err)
	}
	if ws.Workspace.ID != "ws-fast" || ws.Workspace.WorkerID != workerID || ws.Workspace.TeamID != teamID ||
		ws.Workspace.CreatedBy == nil || *ws.Workspace.CreatedBy != aliceID || ws.Workspace.DeletedAt != nil ||
		ws.Worker.Name != "w-fast" || ws.Worker.Scheme != "https" {
		t.Fatalf("unexpected lookupWorkspace result: %+v", ws)
	}
	if _, err := a.lookupWorkspace(ctx, "ws-missing"); !db.IsNotFound(err) {
		t.Fatalf("lookupWorkspace(ws-missing) err = %v, want db.IsNotFound", err)
	}

	ticket := signer.EncodeClaims(Audience("ws-fast"), security.Claims{
		Subject: aliceID.String(),
		Session: encodeAccessMeta(1, "", "jti-1"),
	}, ticketTTL)
	res, err := a.decide(ctx, workerID, &workerv1.Authorize{Workspace: "ws-fast", Ticket: ticket})
	if err != nil || !res.Allowed || !strings.Contains(res.SetCookie, "Secure") {
		t.Fatalf("decide with 2-table schema = (%+v, %v), want allowed with Secure cookie", res, err)
	}
}
