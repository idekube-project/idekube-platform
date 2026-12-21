package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/bus"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/guard"
	"github.com/idekube-project/idekube-platform/backend/core/platform"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
)

type queryRecorder struct {
	mu   sync.Mutex
	sqls []string
}

func (r *queryRecorder) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	r.mu.Lock()
	r.sqls = append(r.sqls, strings.TrimSpace(data.SQL))
	r.mu.Unlock()
	return ctx
}

func (r *queryRecorder) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func (r *queryRecorder) snapshot() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.sqls)
}

func (r *queryRecorder) reset() {
	r.mu.Lock()
	r.sqls = nil
	r.mu.Unlock()
}

func hasTxControl(sqls []string) bool {
	for _, s := range sqls {
		if strings.EqualFold(s, "begin") || strings.EqualFold(s, "commit") || strings.EqualFold(s, "rollback") {
			return true
		}
	}
	return false
}

func openTracedPool(t *testing.T, readOnly bool) (*pgxpool.Pool, *queryRecorder) {
	t.Helper()
	url := os.Getenv("IDEKUBE_TEST_DATABASE_URL")
	if url == "" {
		url = "postgresql://idekube:idekube@127.0.0.1:5432/idekube_test"
	}
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatalf("parse url: %v", err)
	}
	cfg.MaxConns = 4
	if readOnly {
		cfg.ConnConfig.RuntimeParams["default_transaction_read_only"] = "on"
	}
	rec := &queryRecorder{}
	cfg.ConnConfig.Tracer = rec
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Skipf("postgres unavailable: %v", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		t.Skipf("postgres unavailable: %v", err)
	}
	t.Cleanup(pool.Close)
	rec.reset()
	return pool, rec
}

func openTestBus(t *testing.T) *bus.Bus {
	t.Helper()
	url := os.Getenv("IDEKUBE_TEST_VALKEY_URL")
	if url == "" {
		url = "valkey://127.0.0.1:6379/15"
	}
	ns := fmt.Sprintf("idekube_api_test_%d", time.Now().UnixNano())
	b, err := bus.Open(url, ns)
	if err != nil {
		t.Skipf("valkey unavailable: %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	if err := b.Client.Do(ctx, b.Client.B().Ping().Build()).Error(); err != nil {
		b.Close()
		t.Skipf("valkey unavailable: %v", err)
	}
	t.Cleanup(b.Close)
	return b
}

func newTestAPI(t *testing.T, primary, replica *pgxpool.Pool, b *bus.Bus) (*API, *authz.Principal, *authz.Principal) {
	t.Helper()
	store := settings.NewStore(primary, "")
	a := New(primary, store, apierr.NewErrors(), "test")
	a.SetReadPool(replica)
	a.SetBus(b)
	a.rawTTL = 150 * time.Millisecond

	alice := authz.NewPrincipal(uuid.New(), "alice", []string{authz.Default}, nil)
	bob := authz.NewPrincipal(uuid.New(), "bob", []string{authz.Default}, nil)
	a.Authenticate(func(_ context.Context, _ db.DBTX, token string) (*authz.Principal, error) {
		switch token {
		case "alice-token":
			return alice, nil
		case "bob-token":
			return bob, nil
		default:
			return nil, apierr.Unauthorized("unauthorized", "bad token")
		}
	})

	Register(a, Operation(http.MethodGet, "/v1/read", "get_read", "test"), Authenticated,
		func(ctx context.Context, r *Request, _ *struct{}) (*Body[map[string]int], error) {
			var n int
			if err := r.Tx.QueryRow(ctx, "SELECT 1").Scan(&n); err != nil {
				return nil, err
			}
			return Reply(map[string]int{"n": n}), nil
		})

	Register(a, Operation(http.MethodHead, "/v1/read", "head_read", "test"), Public,
		func(ctx context.Context, r *Request, _ *struct{}) (*struct{}, error) {
			var n int
			if err := r.Tx.QueryRow(ctx, "SELECT 1").Scan(&n); err != nil {
				return nil, err
			}
			return nil, nil
		})

	Register(a, Operation(http.MethodPost, "/v1/write", "post_write", "test"), Authenticated,
		func(ctx context.Context, r *Request, _ *struct{}) (*Body[map[string]bool], error) {
			if _, err := r.Tx.Exec(ctx, "SELECT 1"); err != nil {
				return nil, err
			}
			return Reply(map[string]bool{"ok": true}), nil
		})

	Register(a, Operation(http.MethodGet, "/v1/get-writes", "get_writes", "test"), Authenticated,
		func(ctx context.Context, r *Request, _ *struct{}) (*Body[map[string]bool], error) {
			var n int
			if err := r.Tx.QueryRow(ctx, "SELECT 1").Scan(&n); err != nil {
				return nil, err
			}
			if _, err := r.Tx.Exec(ctx, "CREATE TEMP TABLE IF NOT EXISTS api_get_write_test (x int) ON COMMIT DROP"); err != nil {
				return nil, err
			}
			return Reply(map[string]bool{"active": r.Tx.Active()}), nil
		})

	return a, alice, bob
}

func doReq(t *testing.T, handler http.Handler, method, path, token string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), method, path, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func newGuardedTestHandler(t *testing.T) http.Handler {
	t.Helper()
	store := settings.NewStore(nil, "")
	if err := store.Register(Logging); err != nil {
		t.Fatal(err)
	}
	if err := store.Register(guard.Section); err != nil {
		t.Fatal(err)
	}
	protect, err := guard.New(nil, store)
	if err != nil {
		t.Fatal(err)
	}
	a := New(nil, store, apierr.NewErrors(), "test")
	Register(a, Operation(http.MethodGet, "/v1/ping", "ping", "test"), Public,
		func(context.Context, *Request, *struct{}) (*Body[map[string]bool], error) {
			return Reply(map[string]bool{"ok": true}), nil
		})
	type input struct {
		Body struct {
			Username string `json:"username" minLength:"1"`
			Password string `json:"password" minLength:"8"`
		}
	}
	Register(a, Operation(http.MethodPost, "/v1/check", "check", "test"), Public,
		func(context.Context, *Request, *input) (*struct{}, error) { return nil, nil })
	return a.Handler(func(string, string, int, time.Duration) {}, protect)
}

func TestUnknownRoutesAnswerWithAnErrorBody(t *testing.T) {
	h := newGuardedTestHandler(t)
	missing := doReq(t, h, http.MethodGet, "/v1/nope", "")
	if missing.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", missing.Code)
	}
	var body map[string]any
	if err := json.Unmarshal(missing.Body.Bytes(), &body); err != nil || body["code"] != "not_found" {
		t.Fatalf("body = %s, want code=not_found", missing.Body.String())
	}

	wrong := doReq(t, h, http.MethodDelete, "/v1/ping", "")
	if wrong.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", wrong.Code)
	}
	body = nil
	if err := json.Unmarshal(wrong.Body.Bytes(), &body); err != nil || body["code"] != "method_not_allowed" {
		t.Fatalf("body = %s, want code=method_not_allowed", wrong.Body.String())
	}
}

func TestEveryResponseIsGuarded(t *testing.T) {
	h := newGuardedTestHandler(t)
	rec := doReq(t, h, http.MethodGet, "/v1/ping", "")
	for header, want := range map[string]string{
		"X-Content-Type-Options": "nosniff",
		"X-Frame-Options":        "DENY",
		"Cache-Control":          "no-store",
	} {
		if got := rec.Header().Get(header); got != want {
			t.Errorf("%s = %q, want %q", header, got, want)
		}
	}
	if rec.Header().Get("X-Request-ID") == "" {
		t.Error("every response carries its request id")
	}
	notFound := doReq(t, h, http.MethodGet, "/v1/nowhere", "")
	if got := notFound.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("404 X-Content-Type-Options = %q, want nosniff", got)
	}
}

func TestHandlerCORSAllowedOrigins(t *testing.T) {
	newCORSHandler := func(origins []string) http.Handler {
		store := settings.NewStore(nil, "")
		if err := store.Register(Logging); err != nil {
			t.Fatal(err)
		}
		if err := store.Register(guard.Section); err != nil {
			t.Fatal(err)
		}
		if err := store.Register(settings.New("platform", "Platform", func() platform.Settings {
			return platform.Settings{SiteName: "IDEKube", CORSAllowedOrigins: origins}
		})); err != nil {
			t.Fatal(err)
		}
		protect, err := guard.New(nil, store)
		if err != nil {
			t.Fatal(err)
		}
		a := New(nil, store, apierr.NewErrors(), "test")
		Register(a, Operation(http.MethodGet, "/v1/ping", "ping", "test"), Public,
			func(context.Context, *Request, *struct{}) (*Body[map[string]bool], error) {
				return Reply(map[string]bool{"ok": true}), nil
			})
		a.Mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
		})
		return a.Handler(func(string, string, int, time.Duration) {}, protect)
	}

	doOriginReq := func(h http.Handler, method, path, origin string) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(t.Context(), method, path, nil)
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// Default empty whitelist: CORS disabled, OPTIONS remains unmatched (405).
	disabled := newCORSHandler([]string{})
	rec := doOriginReq(disabled, http.MethodGet, "/v1/ping", "https://app.example.com")
	if rec.Code != http.StatusOK {
		t.Fatalf("disabled GET status = %d, want 200", rec.Code)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("disabled CORS emitted ACAO = %q", got)
	}
	if got := rec.Header().Get("X-Frame-Options"); got != "DENY" {
		t.Fatalf("X-Frame-Options = %q, want DENY", got)
	}
	preDisabled := doOriginReq(disabled, http.MethodOptions, "/v1/ping", "https://app.example.com")
	if preDisabled.Code != http.StatusMethodNotAllowed {
		t.Fatalf("disabled OPTIONS status = %d, want 405", preDisabled.Code)
	}

	// Enabled whitelist: exact match allowed, no credentials header, X-Frame-Options preserved.
	enabled := newCORSHandler([]string{"https://app.example.com"})
	allowedGet := doOriginReq(enabled, http.MethodGet, "/v1/ping", "https://app.example.com")
	if allowedGet.Code != http.StatusOK {
		t.Fatalf("allowed GET status = %d, want 200", allowedGet.Code)
	}
	for hdr, want := range map[string]string{
		"Access-Control-Allow-Origin":      "https://app.example.com",
		"Vary":                             "Origin",
		"Access-Control-Allow-Headers":     "Authorization, Content-Type",
		"Access-Control-Allow-Methods":     "GET, POST, PUT, PATCH, DELETE, OPTIONS",
		"Access-Control-Max-Age":           "600",
		"Access-Control-Allow-Credentials": "",
		"X-Frame-Options":                  "DENY",
	} {
		if got := allowedGet.Header().Get(hdr); got != want {
			t.Errorf("allowed GET %s = %q, want %q", hdr, got, want)
		}
	}

	// Preflight OPTIONS from allowed origin returns 204 No Content with CORS headers.
	preflight := doOriginReq(enabled, http.MethodOptions, "/v1/workspaces/ws1", "https://app.example.com")
	if preflight.Code != http.StatusNoContent {
		t.Fatalf("allowed OPTIONS status = %d, want 204", preflight.Code)
	}
	if got := preflight.Header().Get("Access-Control-Allow-Origin"); got != "https://app.example.com" {
		t.Fatalf("preflight ACAO = %q", got)
	}
	if got := preflight.Header().Get("Access-Control-Allow-Credentials"); got != "" {
		t.Fatalf("preflight must not emit Access-Control-Allow-Credentials, got %q", got)
	}
	if got := preflight.Header().Get("X-Frame-Options"); got != "DENY" {
		t.Fatalf("preflight X-Frame-Options = %q, want DENY", got)
	}

	// 404 responses on /v1/* still carry ACAO for allowed origins so browsers see the API error.
	notFoundAllowed := doOriginReq(enabled, http.MethodGet, "/v1/nope", "https://app.example.com")
	if notFoundAllowed.Code != http.StatusNotFound || notFoundAllowed.Header().Get("Access-Control-Allow-Origin") != "https://app.example.com" {
		t.Fatalf("allowed 404 = (%d, ACAO=%q)", notFoundAllowed.Code, notFoundAllowed.Header().Get("Access-Control-Allow-Origin"))
	}

	// Unlisted origin gets no CORS headers and OPTIONS stays 405.
	evilGet := doOriginReq(enabled, http.MethodGet, "/v1/ping", "https://evil.example.com")
	if evilGet.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("unlisted origin got ACAO = %q", evilGet.Header().Get("Access-Control-Allow-Origin"))
	}
	evilOpt := doOriginReq(enabled, http.MethodOptions, "/v1/ping", "https://evil.example.com")
	if evilOpt.Code != http.StatusMethodNotAllowed || evilOpt.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("unlisted OPTIONS = (%d, ACAO=%q)", evilOpt.Code, evilOpt.Header().Get("Access-Control-Allow-Origin"))
	}

	// Non-/v1/ endpoints (e.g. /metrics) do not emit API CORS headers.
	metricsResp := doOriginReq(enabled, http.MethodGet, "/metrics", "https://app.example.com")
	if metricsResp.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("/metrics unexpectedly emitted ACAO = %q", metricsResp.Header().Get("Access-Control-Allow-Origin"))
	}
}

func TestEveryProblemOfARequestIsTold(t *testing.T) {
	h := newGuardedTestHandler(t)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/check",
		bytes.NewBufferString(`{"username":"","password":"short"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Code    string `json:"code"`
		Details []struct {
			Location string `json:"location"`
		} `json:"details"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if body.Code != "invalid" {
		t.Fatalf("code = %q, want invalid", body.Code)
	}
	locations := map[string]bool{}
	for _, d := range body.Details {
		locations[d.Location] = true
	}
	if !locations["body.username"] || !locations["body.password"] {
		t.Fatalf("missing field locations in %v", body.Details)
	}
}

func TestRequireAnyAllowsAnyListedPermission(t *testing.T) {
	store := settings.NewStore(nil, "")
	a := New(nil, store, apierr.NewErrors(), "test")

	a.Authenticate(func(_ context.Context, _ db.DBTX, token string) (*authz.Principal, error) {
		switch token {
		case "reader":
			return authz.NewPrincipal(uuid.New(), "reader", []string{"r"}, map[string][]string{"r": {"billing:read"}}), nil
		case "manager":
			return authz.NewPrincipal(uuid.New(), "manager", []string{"m"}, map[string][]string{"m": {"billing:manage"}}), nil
		case "other":
			return authz.NewPrincipal(uuid.New(), "other", []string{"o"}, map[string][]string{"o": {"user:read"}}), nil
		default:
			return nil, apierr.Unauthorized("unauthorized", "bad token")
		}
	})

	Register(a, Operation(http.MethodGet, "/v1/any", "get_any", "test"), RequireAny("billing:read", "billing:manage"),
		func(context.Context, *Request, *struct{}) (*Body[map[string]bool], error) {
			return Reply(map[string]bool{"ok": true}), nil
		})

	for _, tok := range []string{"reader", "manager"} {
		if rec := doReq(t, a.Mux, http.MethodGet, "/v1/any", tok); rec.Code != http.StatusOK {
			t.Fatalf("token %q status = %d, want 200: %s", tok, rec.Code, rec.Body.String())
		}
	}
	if rec := doReq(t, a.Mux, http.MethodGet, "/v1/any", "other"); rec.Code != http.StatusForbidden {
		t.Fatalf("other status = %d, want 403", rec.Code)
	}
	if rec := doReq(t, a.Mux, http.MethodGet, "/v1/any", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d, want 401", rec.Code)
	}
}

func TestDeclarativeScopedAccessPrecedence(t *testing.T) {
	authz.DeclareScopes(
		authz.DomainScope{Name: "tickets:read"},
		authz.DomainScope{Name: "tickets:write"},
	)
	store := settings.NewStore(nil, "")
	a := New(nil, store, apierr.NewErrors(), "test")

	base := authz.NewPrincipal(uuid.New(), "alice", []string{authz.Default}, nil)
	imp := base.Clone()
	imp.Impersonator = &authz.Impersonator{ID: uuid.New(), Username: "admin"}

	a.Authenticate(func(_ context.Context, _ db.DBTX, token string) (*authz.Principal, error) {
		switch token {
		case "tickets-read":
			return base.WithToken("idk_tr", []string{"tickets:read"}), nil
		case "tickets-write":
			return base.WithToken("idk_tw", []string{"tickets:write"}), nil
		case "ws-read":
			return base.WithToken("idk_wr", []string{"workspaces:read"}), nil
		case "impersonated":
			return imp, nil
		default:
			return nil, apierr.Unauthorized("unauthorized", "bad token")
		}
	})

	// Novel route outside MayAccessRoute legacy prefixes succeeds via declarative Scoped.
	Register(a, Operation(http.MethodGet, "/v1/tickets", "list_tickets", "tickets"), Scoped("tickets:read"),
		func(context.Context, *Request, *struct{}) (*Body[map[string]bool], error) {
			return Reply(map[string]bool{"ok": true}), nil
		})
	// Route under a legacy prefix overridden with stricter declarative scope via Personal.WithScope.
	Register(a, Operation(http.MethodPost, "/v1/workspaces/secret-action", "secret_action", "workspaces"),
		Personal.WithScope("tickets:write"),
		func(context.Context, *Request, *struct{}) (*Body[map[string]bool], error) {
			return Reply(map[string]bool{"ok": true}), nil
		})

	if rec := doReq(t, a.Mux, http.MethodGet, "/v1/tickets", "tickets-read"); rec.Code != http.StatusOK {
		t.Fatalf("tickets-read GET /v1/tickets = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if rec := doReq(t, a.Mux, http.MethodGet, "/v1/tickets", "tickets-write"); rec.Code != http.StatusOK {
		t.Fatalf("tickets-write GET /v1/tickets = %d, want 200", rec.Code)
	}
	if rec := doReq(t, a.Mux, http.MethodGet, "/v1/tickets", "ws-read"); rec.Code != http.StatusForbidden {
		t.Fatalf("ws-read GET /v1/tickets = %d, want 403", rec.Code)
	}
	if rec := doReq(t, a.Mux, http.MethodPost, "/v1/workspaces/secret-action", "tickets-write"); rec.Code != http.StatusOK {
		t.Fatalf("tickets-write POST override = %d, want 200", rec.Code)
	}
	if rec := doReq(t, a.Mux, http.MethodPost, "/v1/workspaces/secret-action", "impersonated"); rec.Code != http.StatusForbidden {
		t.Fatalf("impersonated Personal.WithScope = %d, want 403", rec.Code)
	}
	if got := a.Scoped(); !slices.Equal(got, []string{"tickets:read", "tickets:write"}) {
		t.Fatalf("a.Scoped() = %v, want [tickets:read tickets:write]", got)
	}
}

func TestOpenAPIMetadataAndOffsetCap(t *testing.T) {
	store := settings.NewStore(nil, "")
	a := New(nil, store, apierr.NewErrors(), "v0.1.0")
	info := a.OpenAPI().Info
	if info.Description == "" {
		t.Fatal("OpenAPI info.Description must be set")
	}
	if info.License == nil || info.License.Identifier != "Apache-2.0" {
		t.Fatalf("OpenAPI info.License = %+v, want Apache-2.0", info.License)
	}
	if info.Contact == nil || info.Contact.URL == "" {
		t.Fatalf("OpenAPI info.Contact = %+v, want populated contact", info.Contact)
	}

	Register(a, Operation(http.MethodGet, "/v1/items", "list_items", "test"), Public,
		func(_ context.Context, _ *Request, in *Paging) (*Body[map[string]int32], error) {
			return Reply(map[string]int32{"offset": in.Offset}), nil
		})
	if rec := doReq(t, a.Mux, http.MethodGet, fmt.Sprintf("/v1/items?offset=%d", MaxOffset), ""); rec.Code != http.StatusOK {
		t.Fatalf("offset at MaxOffset status = %d, want 200", rec.Code)
	}
	if rec := doReq(t, a.Mux, http.MethodGet, fmt.Sprintf("/v1/items?offset=%d", MaxOffset+1), ""); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("offset above MaxOffset status = %d, want 422: %s", rec.Code, rec.Body.String())
	}
}

func TestStickyWritesHardCap(t *testing.T) {
	var sw stickyWrites
	for range maxStickyWrites + 500 {
		sw.mark(stickyKey{actor: uuid.New()}, time.Minute)
	}
	if got := len(sw.entries); got > maxStickyWrites {
		t.Fatalf("stickyWrites grew to %d, want <= %d", got, maxStickyWrites)
	}

	// Per-actor cap evicts only the noisy actor's oldest subjects and preserves other tenants.
	var sw2 stickyWrites
	other := stickyKey{actor: uuid.New()}
	sw2.mark(other, time.Hour)
	noisyActor := uuid.New()
	for i := range maxStickyPerActor + 250 {
		sw2.mark(stickyKey{actor: noisyActor, subject: fmt.Sprintf("stu-%05d", i)}, time.Duration(i+1)*time.Second)
	}
	if got := sw2.perActor[noisyActor]; got > maxStickyPerActor {
		t.Fatalf("noisy actor sticky entries = %d, want <= %d", got, maxStickyPerActor)
	}
	if !sw2.has(other) {
		t.Fatal("noisy service account must not evict another tenant's sticky entry")
	}
	if sw2.has(stickyKey{actor: noisyActor, subject: "stu-00000"}) {
		t.Fatal("oldest subject of noisy actor should have been evicted")
	}
	if !sw2.has(stickyKey{actor: noisyActor, subject: fmt.Sprintf("stu-%05d", maxStickyPerActor+249)}) {
		t.Fatal("newest subject of noisy actor should remain sticky")
	}
}

func TestFreshAuthBypassOnMutationsPersonalAndFreshRoutes(t *testing.T) {
	store := settings.NewStore(nil, "")
	a := New(nil, store, apierr.NewErrors(), "test")
	alice := authz.NewPrincipal(uuid.New(), "alice", []string{authz.Default}, nil)

	type authCall struct {
		fresh bool
		inTx  bool
	}
	var mu sync.Mutex
	var calls []authCall
	var failSecondCall bool

	a.Authenticate(func(ctx context.Context, q db.DBTX, token string) (*authz.Principal, error) {
		if token != "tok" {
			return nil, apierr.Unauthorized("invalid_token", "invalid token")
		}
		_, inTx := q.(*db.Tx)
		mu.Lock()
		calls = append(calls, authCall{fresh: FreshAuth(ctx), inTx: inTx})
		shouldFail := failSecondCall && FreshAuth(ctx)
		mu.Unlock()
		if shouldFail {
			return nil, apierr.Unauthorized("invalid_token", "revoked mid-request")
		}
		return alice, nil
	})

	var handlerRan bool
	Register(a, Operation(http.MethodGet, "/v1/read-cached", "read_cached", "test"), Authenticated,
		func(context.Context, *Request, *struct{}) (*Body[map[string]bool], error) {
			return Reply(map[string]bool{"ok": true}), nil
		})
	Register(a, Operation(http.MethodPost, "/v1/mutate", "mutate", "test"), Authenticated,
		func(context.Context, *Request, *struct{}) (*Body[map[string]bool], error) {
			handlerRan = true
			return Reply(map[string]bool{"ok": true}), nil
		})
	Register(a, Operation(http.MethodGet, "/v1/personal-read", "personal_read", "test"), Personal,
		func(context.Context, *Request, *struct{}) (*Body[map[string]bool], error) {
			return Reply(map[string]bool{"ok": true}), nil
		})
	Register(a, Operation(http.MethodGet, "/v1/fresh-read", "fresh_read", "test"), Authenticated.Fresh(),
		func(context.Context, *Request, *struct{}) (*Body[map[string]bool], error) {
			return Reply(map[string]bool{"ok": true}), nil
		})

	// Ordinary GET uses cached path (FreshAuth == false, once before handler).
	calls = nil
	if rec := doReq(t, a.Mux, http.MethodGet, "/v1/read-cached", "tok"); rec.Code != http.StatusOK {
		t.Fatalf("GET /v1/read-cached = %d: %s", rec.Code, rec.Body.String())
	}
	if len(calls) != 1 || calls[0].fresh || calls[0].inTx {
		t.Fatalf("GET /v1/read-cached calls = %+v, want single non-fresh pool call", calls)
	}

	// Mutating POST uses cached auth before body validation (blocking unauth/403
	// before schema validation without opening a write tx) AND runs the single
	// authoritative check directly on the primary pool, leaving the handler's transaction lazy.
	calls = nil
	if rec := doReq(t, a.Mux, http.MethodPost, "/v1/mutate", "tok"); rec.Code != http.StatusOK {
		t.Fatalf("POST /v1/mutate = %d: %s", rec.Code, rec.Body.String())
	}
	if len(calls) != 2 || calls[0].fresh || calls[0].inTx || !calls[1].fresh || calls[1].inTx {
		t.Fatalf("POST /v1/mutate calls = %+v, want [cached pool, fresh pool]", calls)
	}

	// Personal GET and Fresh GET bypass authCache against the primary pool without opening a write tx.
	for _, path := range []string{"/v1/personal-read", "/v1/fresh-read"} {
		calls = nil
		if rec := doReq(t, a.Mux, http.MethodGet, path, "tok"); rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d: %s", path, rec.Code, rec.Body.String())
		}
		if len(calls) != 1 || !calls[0].fresh || calls[0].inTx {
			t.Fatalf("GET %s calls = %+v, want single fresh primary pool call", path, calls)
		}
	}

	// Revocation taking effect between middleware and handler stops handler execution.
	calls = nil
	handlerRan = false
	failSecondCall = true
	if rec := doReq(t, a.Mux, http.MethodPost, "/v1/mutate", "tok"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("mid-request revocation status = %d, want 401: %s", rec.Code, rec.Body.String())
	}
	if handlerRan {
		t.Fatal("handler must not run when fresh re-validation fails")
	}
	failSecondCall = false

	// External Principal() helper always sets FreshAuth(ctx) == true.
	calls = nil
	if _, _, err := a.Principal(t.Context(), "Bearer tok"); err != nil {
		t.Fatalf("Principal: %v", err)
	}
	if len(calls) != 1 || !calls[0].fresh {
		t.Fatalf("Principal calls = %+v, want single fresh call", calls)
	}
}

func TestHandleFuncEnforcesDefaultBodyCap(t *testing.T) {
	store := settings.NewStore(nil, "")
	a := New(nil, store, apierr.NewErrors(), "test")
	a.HandleFunc("POST /v1/raw", func(w http.ResponseWriter, r *http.Request) {
		var buf bytes.Buffer
		if _, err := buf.ReadFrom(r.Body); err != nil {
			http.Error(w, err.Error(), http.StatusRequestEntityTooLarge)
			return
		}
		w.WriteHeader(http.StatusOK)
	})

	okReq := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/raw", bytes.NewReader(bytes.Repeat([]byte("a"), 1024)))
	okRec := httptest.NewRecorder()
	a.Mux.ServeHTTP(okRec, okReq)
	if okRec.Code != http.StatusOK {
		t.Fatalf("small raw body status = %d, want 200", okRec.Code)
	}

	tooBig := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/raw", bytes.NewReader(bytes.Repeat([]byte("a"), defaultRawMaxBodyBytes+1)))
	bigRec := httptest.NewRecorder()
	a.Mux.ServeHTTP(bigRec, tooBig)
	if bigRec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized raw body status = %d, want 413", bigRec.Code)
	}
}

func TestHandlerNormalizesMethodsAndRedactsPaths(t *testing.T) {
	store := settings.NewStore(nil, "")
	if err := store.Register(Logging); err != nil {
		t.Fatal(err)
	}
	if err := store.Register(guard.Section); err != nil {
		t.Fatal(err)
	}
	protect, err := guard.New(nil, store)
	if err != nil {
		t.Fatal(err)
	}
	a := New(nil, store, apierr.NewErrors(), "test")
	var observed []string
	h := a.Handler(func(method, _ string, _ int, _ time.Duration) {
		observed = append(observed, method)
	}, protect)

	doReq(t, h, http.MethodGet, "/v1/nope", "")
	doReq(t, h, "ARBITRARY_FLOOD_METHOD", "/v1/nope", "")
	if !slices.Equal(observed, []string{"GET", "OTHER"}) {
		t.Fatalf("observed methods = %v, want [GET OTHER]", observed)
	}

	for in, want := range map[string]string{
		"/v1/canvas/deep-links/secret-token-123":                                   "/v1/canvas/deep-links/[REDACTED]",
		"/v1/canvas/deep-links/aB3dE5fG7hI9jK1lM3nO5pQ7rS9tU1vW3xY5zA7bC9d/submit": "/v1/canvas/deep-links/[REDACTED]/submit",
		"/v1/tickets/abc123/redeem":                                                "/v1/tickets/[REDACTED]/redeem",
		"/v1/tokens/idk_abcdefghijklmnopqrstuvwxyz012345":                          "/v1/tokens/[REDACTED]",
		"/v1/jwt/eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxIn0.signature":                   "/v1/jwt/[REDACTED]",
		"/v1/opaque/aB3dE5fG7hI9jK1lM3nO5pQ7rS9tU1vW":                              "/v1/opaque/[REDACTED]",
		"/v1/hex/0123456789abcdef0123456789abcdef":                                 "/v1/hex/[REDACTED]",
		"/v1/workspaces/550e8400-e29b-41d4-a716-446655440000":                      "/v1/workspaces/550e8400-e29b-41d4-a716-446655440000",
		"/v1/workspaces/a1b2c3d4e5/variables/DATABASE_CONNECTION_POOL_MAX_SIZE":    "/v1/workspaces/a1b2c3d4e5/variables/DATABASE_CONNECTION_POOL_MAX_SIZE",
		"/v1/templates/my-very-long-template-name-for-course-2026":                 "/v1/templates/my-very-long-template-name-for-course-2026",
	} {
		if got := redactPath(in); got != want {
			t.Errorf("redactPath(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestReadPoolRoutingAndReadAfterWriteStickiness(t *testing.T) {
	if testing.Short() {
		t.Skip("extended test")
	}
	for _, withBus := range []bool{true, false} {
		name := "without_bus"
		if withBus {
			name = "with_valkey_bus"
		}
		t.Run(name, func(t *testing.T) {
			primary, primaryLog := openTracedPool(t, false)
			replica, replicaLog := openTracedPool(t, true)
			var b *bus.Bus
			if withBus {
				b = openTestBus(t)
			}
			a, _, _ := newTestAPI(t, primary, replica, b)

			// 1. Initial GET by alice routes to readPool with zero BEGIN/COMMIT.
			res := doReq(t, a.Mux, http.MethodGet, "/v1/read", "alice-token")
			if res.Code != http.StatusOK {
				t.Fatalf("GET /v1/read status = %d: %s", res.Code, res.Body.String())
			}
			if got := primaryLog.snapshot(); len(got) != 0 {
				t.Fatalf("expected 0 primary queries, got %v", got)
			}
			if got := replicaLog.snapshot(); len(got) != 1 || hasTxControl(got) {
				t.Fatalf("expected 1 autocommit replica query, got %v", got)
			}

			// 2. Public HEAD routes to readPool with zero BEGIN/COMMIT.
			primaryLog.reset()
			replicaLog.reset()
			res = doReq(t, a.Mux, http.MethodHead, "/v1/read", "")
			if res.Code != http.StatusNoContent && res.Code != http.StatusOK {
				t.Fatalf("HEAD /v1/read status = %d", res.Code)
			}
			if got := primaryLog.snapshot(); len(got) != 0 {
				t.Fatalf("expected 0 primary queries for HEAD, got %v", got)
			}
			if got := replicaLog.snapshot(); len(got) != 1 || hasTxControl(got) {
				t.Fatalf("expected 1 autocommit replica query for HEAD, got %v", got)
			}

			// 3. POST by alice runs in a primary BEGIN...COMMIT transaction and marks alice sticky.
			primaryLog.reset()
			replicaLog.reset()
			res = doReq(t, a.Mux, http.MethodPost, "/v1/write", "alice-token")
			if res.Code != http.StatusOK {
				t.Fatalf("POST /v1/write status = %d: %s", res.Code, res.Body.String())
			}
			if got := replicaLog.snapshot(); len(got) != 0 {
				t.Fatalf("expected 0 replica queries on POST, got %v", got)
			}
			if got := primaryLog.snapshot(); !hasTxControl(got) {
				t.Fatalf("expected BEGIN/COMMIT on primary for POST, got %v", got)
			}

			// 4. Immediate GET by alice stays on primary (still autocommit, zero BEGIN/COMMIT!).
			primaryLog.reset()
			replicaLog.reset()
			res = doReq(t, a.Mux, http.MethodGet, "/v1/read", "alice-token")
			if res.Code != http.StatusOK {
				t.Fatalf("sticky GET status = %d", res.Code)
			}
			if got := replicaLog.snapshot(); len(got) != 0 {
				t.Fatalf("expected sticky GET to stay off replica, got %v", got)
			}
			if got := primaryLog.snapshot(); len(got) != 1 || hasTxControl(got) {
				t.Fatalf("expected 1 autocommit primary query for sticky GET, got %v", got)
			}

			// 5. Concurrent GET by bob is NOT affected by alice's write -> routes to replica.
			primaryLog.reset()
			replicaLog.reset()
			res = doReq(t, a.Mux, http.MethodGet, "/v1/read", "bob-token")
			if res.Code != http.StatusOK {
				t.Fatalf("bob GET status = %d", res.Code)
			}
			if got := primaryLog.snapshot(); len(got) != 0 {
				t.Fatalf("expected bob GET to stay off primary, got %v", got)
			}
			if got := replicaLog.snapshot(); len(got) != 1 || hasTxControl(got) {
				t.Fatalf("expected 1 autocommit replica query for bob, got %v", got)
			}

			// 6. After TTL elapses, alice's GET returns to replica.
			time.Sleep(200 * time.Millisecond)
			primaryLog.reset()
			replicaLog.reset()
			res = doReq(t, a.Mux, http.MethodGet, "/v1/read", "alice-token")
			if res.Code != http.StatusOK {
				t.Fatalf("post-TTL GET status = %d", res.Code)
			}
			if got := primaryLog.snapshot(); len(got) != 0 {
				t.Fatalf("expected post-TTL GET to route to replica, got primary=%v", got)
			}
			if got := replicaLog.snapshot(); len(got) != 1 || hasTxControl(got) {
				t.Fatalf("expected 1 autocommit replica query after TTL, got %v", got)
			}

			// 7. A GET handler that calls Exec seamlessly falls back to a primary transaction.
			primaryLog.reset()
			replicaLog.reset()
			res = doReq(t, a.Mux, http.MethodGet, "/v1/get-writes", "bob-token")
			if res.Code != http.StatusOK {
				t.Fatalf("GET /v1/get-writes status = %d: %s", res.Code, res.Body.String())
			}
			if got := primaryLog.snapshot(); !hasTxControl(got) {
				t.Fatalf("expected primary BEGIN/COMMIT on writing GET, got %v", got)
			}
			if got := replicaLog.snapshot(); len(got) != 1 || hasTxControl(got) {
				t.Fatalf("expected initial read on replica before primary promotion, got %v", got)
			}
		})
	}
}

type fakeExemplarObserver struct {
	mu          sync.Mutex
	observed    []float64
	exemplars   []prometheus.Labels
	withSupport bool
}

type plainObserver struct {
	mu       sync.Mutex
	observed []float64
}

func (p *plainObserver) Observe(v float64) {
	p.mu.Lock()
	p.observed = append(p.observed, v)
	p.mu.Unlock()
}

func (f *fakeExemplarObserver) Observe(v float64) {
	f.mu.Lock()
	f.observed = append(f.observed, v)
	f.mu.Unlock()
}

func (f *fakeExemplarObserver) ObserveWithExemplar(v float64, labels prometheus.Labels) {
	f.mu.Lock()
	f.observed = append(f.observed, v)
	f.exemplars = append(f.exemplars, labels)
	f.mu.Unlock()
}

func TestHandlerUnmatchedRouteOTelTraceparentAndExemplar(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder), sdktrace.WithSampler(sdktrace.AlwaysSample()))
	prevTP := otel.GetTracerProvider()
	prevProp := otel.GetTextMapPropagator()
	otel.SetTracerProvider(tp)
	otel.SetTextMapPropagator(propagation.TraceContext{})
	t.Cleanup(func() {
		otel.SetTracerProvider(prevTP)
		otel.SetTextMapPropagator(prevProp)
		_ = tp.Shutdown(context.Background())
	})

	store := settings.NewStore(nil, "")
	if err := store.Register(Logging); err != nil {
		t.Fatal(err)
	}
	if err := store.Register(guard.Section); err != nil {
		t.Fatal(err)
	}
	protect, err := guard.New(nil, store)
	if err != nil {
		t.Fatal(err)
	}
	a := New(nil, store, apierr.NewErrors(), "test")
	Register(a, Operation(http.MethodGet, "/v1/ping", "ping", "test"), Public,
		func(context.Context, *Request, *struct{}) (*Body[map[string]bool], error) {
			return Reply(map[string]bool{"ok": true}), nil
		})

	var routes []string
	eo := &fakeExemplarObserver{withSupport: true}
	a.SetDurationObserver(func(_, _ string) prometheus.Observer { return eo })
	h := a.Handler(func(_, route string, _ int, _ time.Duration) {
		routes = append(routes, route)
	}, protect)

	const incomingTraceID = "4bf92f3577b34da6a3ce929d0e0e4736"
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/scanner/probe", nil)
	req.Header.Set("Traceparent", "00-"+incomingTraceID+"-00f067aa0ba902b7-01")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
	if !slices.Equal(routes, []string{"__unmatched__"}) {
		t.Fatalf("observed routes = %v, want [__unmatched__]", routes)
	}
	if tpHdr := rec.Header().Get("Traceparent"); !strings.Contains(tpHdr, incomingTraceID) {
		t.Fatalf("response Traceparent = %q, want trace id %s", tpHdr, incomingTraceID)
	}
	if len(eo.exemplars) != 1 || eo.exemplars[0]["trace_id"] != incomingTraceID {
		t.Fatalf("exemplars = %+v, want trace_id=%s", eo.exemplars, incomingTraceID)
	}
	spans := recorder.Ended()
	if len(spans) != 1 || spans[0].SpanContext().TraceID().String() != incomingTraceID {
		t.Fatalf("ended spans = %d, want 1 with trace id %s", len(spans), incomingTraceID)
	}

	// Plain observer without ExemplarObserver still works via Observe.
	plain := &plainObserver{}
	a.SetDurationObserver(func(_, _ string) prometheus.Observer { return plain })
	doReq(t, h, http.MethodGet, "/v1/ping", "")
	if len(plain.observed) != 1 {
		t.Fatalf("plain observer len = %d, want 1", len(plain.observed))
	}
}

func TestDelegatedSubjectFailClosedAndConcurrentClone(t *testing.T) {
	store := settings.NewStore(nil, "")
	a := New(nil, store, apierr.NewErrors(), "test")

	plain := authz.NewPrincipal(uuid.New(), "alice", []string{authz.Default}, nil).WithToken("idk_plain", nil)
	delegated := authz.NewPrincipal(uuid.New(), "svc-lms", []string{authz.Default}, nil).WithToken("idk_svc", nil)
	delegated.DelegatedSubject = true
	delegated.ClientID = "lms-prod"

	a.Authenticate(func(_ context.Context, _ db.DBTX, token string) (*authz.Principal, error) {
		switch token {
		case "plain":
			return plain, nil
		case "svc":
			// Intentionally return the shared cached pointer to prove api never mutates it.
			return delegated, nil
		default:
			return nil, apierr.Unauthorized("unauthorized", "bad token")
		}
	})

	type echo struct {
		ClientID string `json:"client_id"`
		Subject  string `json:"subject"`
		Group    string `json:"group"`
	}
	echoHandler := func(_ context.Context, r *Request, _ *struct{}) (*Body[echo], error) {
		return Reply(echo{ClientID: r.Actor.ClientID, Subject: r.Actor.Subject, Group: r.Actor.Group}), nil
	}
	Register(a, Operation(http.MethodGet, "/v1/echo", "get_echo", "test"), Authenticated, echoHandler)
	Register(a, Operation(http.MethodPost, "/v1/echo", "post_echo", "test"), Authenticated, echoHandler)

	// Non-delegated token: headers are ignored fail-closed.
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/echo", nil)
	req.Header.Set("Authorization", "Bearer plain")
	req.Header.Set(HeaderSubject, "spoofed-student")
	req.Header.Set(HeaderGroup, "cs101")
	rec := httptest.NewRecorder()
	a.Mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("plain status = %d: %s", rec.Code, rec.Body.String())
	}
	var got echo
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Subject != "" || got.Group != "" || got.ClientID != "" {
		t.Fatalf("non-delegated token leaked headers: %+v", got)
	}

	// Delegated token with malformed subject or group is rejected with 422.
	for _, tc := range []struct{ subj, grp string }{
		{subj: "bad subject with space"},
		{subj: "line1\nline2"},
		{subj: strings.Repeat("a", 129)},
		{grp: "-bad-leading-dash"},
		{grp: strings.Repeat("g", 65)},
	} {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/echo", nil)
		r.Header.Set("Authorization", "Bearer svc")
		if tc.subj != "" {
			r.Header.Set(HeaderSubject, tc.subj)
		}
		if tc.grp != "" {
			r.Header.Set(HeaderGroup, tc.grp)
		}
		w := httptest.NewRecorder()
		a.Mux.ServeHTTP(w, r)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("malformed headers %+v status = %d, want 422: %s", tc, w.Code, w.Body.String())
		}
	}

	// Concurrent GET and POST requests sharing cached *Principal never race or leak across subjects.
	var wg sync.WaitGroup
	for i := range 32 {
		wg.Go(func() {
			method := http.MethodGet
			if i%2 == 1 {
				method = http.MethodPost
			}
			wantSubj := fmt.Sprintf("student-%02d", i)
			wantGrp := fmt.Sprintf("course-%02d", i%5)
			r := httptest.NewRequestWithContext(t.Context(), method, "/v1/echo", nil)
			r.Header.Set("Authorization", "Bearer svc")
			r.Header.Set(HeaderSubject, wantSubj)
			r.Header.Set(HeaderGroup, wantGrp)
			w := httptest.NewRecorder()
			a.Mux.ServeHTTP(w, r)
			if w.Code != http.StatusOK {
				t.Errorf("concurrent %s status = %d: %s", method, w.Code, w.Body.String())
				return
			}
			var out echo
			if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
				t.Errorf("unmarshal: %v", err)
				return
			}
			if out.ClientID != "lms-prod" || out.Subject != wantSubj || out.Group != wantGrp {
				t.Errorf("concurrent %s got %+v, want client=lms-prod subject=%s group=%s", method, out, wantSubj, wantGrp)
			}
		})
	}
	wg.Wait()

	if delegated.Subject != "" || delegated.Group != "" || delegated.ClientID != "lms-prod" {
		t.Fatalf("shared cached Principal was mutated: %+v", delegated)
	}
}

func TestReadPoolDelegatedSubjectStickyPartitioning(t *testing.T) {
	if testing.Short() {
		t.Skip("extended test")
	}
	primary, primaryLog := openTracedPool(t, false)
	replica, replicaLog := openTracedPool(t, true)
	b := openTestBus(t)
	store := settings.NewStore(primary, "")
	a := New(primary, store, apierr.NewErrors(), "test")
	a.SetReadPool(replica)
	a.SetBus(b)
	a.rawTTL = 200 * time.Millisecond

	svc := authz.NewPrincipal(uuid.New(), "svc-lms", []string{authz.Default}, nil).WithToken("idk_svc", nil)
	svc.DelegatedSubject = true
	svc.ClientID = "lms"
	a.Authenticate(func(_ context.Context, _ db.DBTX, token string) (*authz.Principal, error) {
		if token == "svc-token" {
			return svc, nil
		}
		return nil, apierr.Unauthorized("unauthorized", "bad")
	})
	Register(a, Operation(http.MethodGet, "/v1/read", "get_read", "test"), Authenticated,
		func(ctx context.Context, r *Request, _ *struct{}) (*Body[map[string]int], error) {
			var n int
			if err := r.Tx.QueryRow(ctx, "SELECT 1").Scan(&n); err != nil {
				return nil, err
			}
			return Reply(map[string]int{"n": n}), nil
		})
	Register(a, Operation(http.MethodPost, "/v1/write", "post_write", "test"), Authenticated,
		func(ctx context.Context, r *Request, _ *struct{}) (*Body[map[string]bool], error) {
			_, err := r.Tx.Exec(ctx, "SELECT 1")
			return Reply(map[string]bool{"ok": true}), err
		})

	doSubj := func(method, path, subj string) *httptest.ResponseRecorder {
		r := httptest.NewRequestWithContext(t.Context(), method, path, nil)
		r.Header.Set("Authorization", "Bearer svc-token")
		r.Header.Set(HeaderSubject, subj)
		w := httptest.NewRecorder()
		a.Mux.ServeHTTP(w, r)
		return w
	}

	if w := doSubj(http.MethodPost, "/v1/write", "stu-1"); w.Code != http.StatusOK {
		t.Fatalf("POST stu-1 = %d", w.Code)
	}
	// Immediate GET for stu-1 stays on primary.
	primaryLog.reset()
	replicaLog.reset()
	if w := doSubj(http.MethodGet, "/v1/read", "stu-1"); w.Code != http.StatusOK {
		t.Fatalf("GET stu-1 = %d", w.Code)
	}
	if len(primaryLog.snapshot()) != 1 || len(replicaLog.snapshot()) != 0 {
		t.Fatalf("stu-1 sticky GET primary=%v replica=%v", primaryLog.snapshot(), replicaLog.snapshot())
	}
	// Immediate GET for stu-2 under the SAME service token hits the read replica!
	primaryLog.reset()
	replicaLog.reset()
	if w := doSubj(http.MethodGet, "/v1/read", "stu-2"); w.Code != http.StatusOK {
		t.Fatalf("GET stu-2 = %d", w.Code)
	}
	if len(primaryLog.snapshot()) != 0 || len(replicaLog.snapshot()) != 1 {
		t.Fatalf("stu-2 GET should hit read replica: primary=%v replica=%v", primaryLog.snapshot(), replicaLog.snapshot())
	}
}

func TestBatchChunkedCommitsPerChunkAndIsolatesClientErrors(t *testing.T) {
	if testing.Short() {
		t.Skip("extended test")
	}
	pool, log := openTracedPool(t, false)
	ids := make([]int, 0, 62)
	for i := range 60 {
		ids = append(ids, i)
	}
	ids = append(ids, 0, 1) // duplicates

	log.reset()
	res, err := BatchChunked(t.Context(), pool, 25, ids, func(id int) string { return fmt.Sprintf("item-%d", id) },
		func(tx *db.Tx, id int) error {
			var n int
			if err := tx.QueryRow(t.Context(), "SELECT $1::int", id).Scan(&n); err != nil {
				return err
			}
			if id == 7 || id == 42 {
				return apierr.NotFound("not_found", "missing %d", id)
			}
			return nil
		})
	if err != nil {
		t.Fatalf("BatchChunked: %v", err)
	}
	if len(res.Succeeded) != 58 || len(res.Failed) != 2 {
		t.Fatalf("result succeeded=%d failed=%d, want 58 and 2", len(res.Succeeded), len(res.Failed))
	}
	commits := 0
	for _, s := range log.snapshot() {
		if strings.EqualFold(s, "commit") {
			commits++
		}
	}
	if commits != 3 {
		t.Fatalf("commits = %d, want 3 chunks (25+25+10)", commits)
	}
}
