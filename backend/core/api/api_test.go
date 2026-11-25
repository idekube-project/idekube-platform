package api

import (
	"context"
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
	url := os.Getenv("IDEKUBE_DATABASE_URL")
	if url == "" {
		url = "postgresql://idekube:idekube@127.0.0.1:5432/idekube"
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
	url := os.Getenv("IDEKUBE_VALKEY_URL")
	if url == "" {
		url = "valkey://127.0.0.1:6379/0"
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

func TestReadPoolRoutingAndReadAfterWriteStickiness(t *testing.T) {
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
