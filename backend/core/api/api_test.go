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
		sw.mark(uuid.New(), time.Minute)
	}
	if got := len(sw.entries); got > maxStickyWrites {
		t.Fatalf("stickyWrites grew to %d, want <= %d", got, maxStickyWrites)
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
		shouldFail := failSecondCall && inTx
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

	// Mutating POST bypasses authCache before body read AND re-validates inside the primary request tx.
	calls = nil
	if rec := doReq(t, a.Mux, http.MethodPost, "/v1/mutate", "tok"); rec.Code != http.StatusOK {
		t.Fatalf("POST /v1/mutate = %d: %s", rec.Code, rec.Body.String())
	}
	if len(calls) != 2 || !calls[0].fresh || calls[0].inTx || !calls[1].fresh || !calls[1].inTx {
		t.Fatalf("POST /v1/mutate calls = %+v, want [fresh pool, fresh tx]", calls)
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

	// Revocation taking effect between middleware and primary tx stops handler execution.
	calls = nil
	handlerRan = false
	failSecondCall = true
	if rec := doReq(t, a.Mux, http.MethodPost, "/v1/mutate", "tok"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("mid-request revocation status = %d, want 401: %s", rec.Code, rec.Body.String())
	}
	if handlerRan {
		t.Fatal("handler must not run when fresh tx re-validation fails")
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
