package mcp

import (
	"cmp"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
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
	"github.com/idekube-project/idekube-platform/backend/core/guard"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
)

func newTestMCPAPI(t *testing.T, g *guard.Guard) (*api.API, *settings.Store) {
	t.Helper()
	st := settings.NewStore(nil, "")
	for _, s := range []settings.Entry{Section, guard.Section, api.Logging} {
		if err := st.Register(s); err != nil {
			t.Fatal(err)
		}
	}
	a := api.New(nil, st, apierr.NewErrors(), "test")
	a.Authenticate(func(_ context.Context, _ db.DBTX, token string) (*authz.Principal, error) {
		if token != "idk_test" {
			return nil, apierr.Unauthorized("unauthorized", "bad token")
		}
		return &authz.Principal{
			ID:       uuid.New(),
			Username: "alice",
			Roles:    []string{"user"},
		}, nil
	})
	a.Mux.HandleFunc("GET /v1/users/me", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"username": "alice"})
	})
	mod := New(&module.Deps{Settings: st, Guard: g})
	mod.Routes(a)
	return a, st
}

func TestMCPEnforcesBodyLimitAndReadTimeout(t *testing.T) {
	a, _ := newTestMCPAPI(t, nil)
	srv := httptest.NewServer(a.Mux)
	t.Cleanup(srv.Close)

	// 1. Request exceeding maxMCPBodyBytes must be rejected without executing.
	huge := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"pad":"` + strings.Repeat("A", maxMCPBodyBytes+1024) + `"}}`
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL+"/v1/mcp", strings.NewReader(huge))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer idk_test")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized /v1/mcp body status = %d, want 413", resp.StatusCode)
	}

	// 2. Slow-body client must be cut short by SetReadDeadline.
	origDeadline := mcpReadDeadline
	mcpReadDeadline = 80 * time.Millisecond
	t.Cleanup(func() { mcpReadDeadline = origDeadline })

	pr, pw := io.Pipe()
	stopWriter := make(chan struct{})
	t.Cleanup(func() {
		close(stopWriter)
		_ = pw.Close()
	})
	go func() {
		_, _ = pw.Write([]byte(`{"jsonrpc":"2.0"`))
		select {
		case <-stopWriter:
		case <-time.After(2 * time.Second):
		}
		_ = pw.Close()
	}()
	slowReq, err := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL+"/v1/mcp", pr)
	if err != nil {
		t.Fatal(err)
	}
	slowReq.Header.Set("Authorization", "Bearer idk_test")
	slowReq.Header.Set("Content-Type", "application/json")
	slowReq.Header.Set("Accept", "application/json, text/event-stream")

	start := time.Now()
	slowResp, slowErr := srv.Client().Do(slowReq)
	elapsed := time.Since(start)
	if slowResp != nil {
		_ = slowResp.Body.Close()
	}
	if elapsed > time.Second {
		t.Fatalf("slow /v1/mcp body took %v, expected read deadline enforcement", elapsed)
	}
	if slowErr == nil && slowResp.StatusCode != http.StatusRequestTimeout {
		t.Fatalf("slow /v1/mcp body status = %d, want 408 or connection error", slowResp.StatusCode)
	}

	// 3. Clearing the read deadline after reading the body ensures long-running
	// tool calls exceeding mcpReadDeadline are not killed by net/http backgroundRead.
	aSlow, _ := newTestMCPAPI(t, nil)
	aSlow.Mux.HandleFunc("GET /v1/workspaces/ws1", func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(180 * time.Millisecond):
		case <-r.Context().Done():
			http.Error(w, "canceled", http.StatusRequestTimeout)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "ws1", "name": "dev", "phase": "running"})
	})
	slowToolSrv := httptest.NewServer(aSlow.Mux)
	t.Cleanup(slowToolSrv.Close)

	callBody := `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"get_workspace","arguments":{"workspace":"ws1"}}}`
	toolReq, err := http.NewRequestWithContext(t.Context(), http.MethodPost, slowToolSrv.URL+"/v1/mcp", strings.NewReader(callBody))
	if err != nil {
		t.Fatal(err)
	}
	toolReq.Header.Set("Authorization", "Bearer idk_test")
	toolReq.Header.Set("Content-Type", "application/json")
	toolReq.Header.Set("Accept", "application/json, text/event-stream")
	toolResp, err := slowToolSrv.Client().Do(toolReq)
	if err != nil {
		t.Fatalf("long-running MCP tool call failed: %v", err)
	}
	toolBody, _ := io.ReadAll(toolResp.Body)
	_ = toolResp.Body.Close()
	if toolResp.StatusCode != http.StatusOK || !strings.Contains(string(toolBody), "ws1") || strings.Contains(string(toolBody), `"isError":true`) {
		t.Fatalf("long-running MCP tool call = (%d, %s), want 200 containing ws1", toolResp.StatusCode, toolBody)
	}
}

func TestMCPInternalSubrequestsEnforceGuardRateLimit(t *testing.T) {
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
	schema := "test_mcp_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if _, err := adminPool.Exec(t.Context(), "CREATE SCHEMA "+schema); err != nil {
		adminPool.Close()
		t.Fatal(err)
	}
	cfg, err := pgxpool.ParseConfig(baseURL)
	if err != nil {
		adminPool.Close()
		t.Fatal(err)
	}
	cfg.MaxConns = 2
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		_, _ = adminPool.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+schema+" CASCADE")
		adminPool.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		pool.Close()
		_, _ = adminPool.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+schema+" CASCADE")
		adminPool.Close()
	})
	if _, err := pool.Exec(t.Context(), "CREATE TABLE settings (name varchar(64) PRIMARY KEY, value jsonb NOT NULL DEFAULT '{}', updated_at timestamptz NOT NULL DEFAULT now())"); err != nil {
		t.Fatal(err)
	}

	b, err := bus.Open(valkeyURL, "test-mcp-rl-"+uuid.NewString())
	if err != nil {
		t.Skipf("valkey unavailable: %v", err)
	}
	if err := b.Client.Do(t.Context(), b.Client.B().Ping().Build()).Error(); err != nil {
		b.Close()
		t.Skipf("valkey unavailable: %v", err)
	}
	t.Cleanup(b.Close)

	cfgFile := t.TempDir() + "/settings.yaml"
	if err := os.WriteFile(cfgFile, []byte("security:\n  credential_requests_per_minute: 1\n  address_requests_per_minute: 100\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	st := settings.NewStore(pool, cfgFile)
	for _, s := range []settings.Entry{Section, guard.Section, api.Logging} {
		if err := st.Register(s); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.Reload(t.Context()); err != nil {
		t.Fatal(err)
	}
	g, err := guard.New(b, st)
	if err != nil {
		t.Fatal(err)
	}
	a := api.New(nil, st, apierr.NewErrors(), "test")
	a.Authenticate(func(_ context.Context, _ db.DBTX, token string) (*authz.Principal, error) {
		if token != "idk_rl_tok" {
			return nil, apierr.Unauthorized("unauthorized", "bad token")
		}
		return &authz.Principal{ID: uuid.New(), Username: "alice", Roles: []string{"user"}}, nil
	})
	var meHits int
	a.Mux.HandleFunc("GET /v1/users/me", func(w http.ResponseWriter, _ *http.Request) {
		meHits++
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"username": "alice"})
	})
	New(&module.Deps{Settings: st, Guard: g}).Routes(a)

	// Serve through full a.Handler so the outer /v1/mcp request consumes the single
	// credential quota slot, and the internal GET /v1/users/me subrequest must be
	// rejected by d.Guard.Limit instead of bypassing rate limiting.
	srv := httptest.NewServer(a.Handler(func(string, string, int, time.Duration) {}, g))
	t.Cleanup(srv.Close)

	callBody := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_current_user","arguments":{}}}`
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL+"/v1/mcp", strings.NewReader(callBody))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer idk_rl_tok")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()

	if meHits != 0 {
		t.Fatalf("internal subrequest bypassed rate limiter: /v1/users/me hit %d times (resp=%s)", meHits, raw)
	}
	if !strings.Contains(string(raw), "too_many_requests") {
		t.Fatalf("expected too_many_requests from internal subrequest, got status=%d body=%s", resp.StatusCode, raw)
	}
}
