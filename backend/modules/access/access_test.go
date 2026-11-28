package access

import (
	"cmp"
	"context"
	"fmt"
	"net/url"
	"os"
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
