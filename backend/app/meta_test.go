package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/idekube-project/idekube-platform/backend/core/bus"
	"github.com/idekube-project/idekube-platform/backend/core/config"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/plugin"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
)

func TestMetaCacheSingleflightTTLAndETag(t *testing.T) {
	var calls atomic.Int32
	var label atomic.Value
	label.Store("v1")
	started := make(chan struct{})
	release := make(chan struct{})
	var gateOnce sync.Once

	a, err := Assemble(config.Config{}, nil, nil, func(*module.Deps) []*module.Module {
		return []*module.Module{{
			Name: "demo",
			Public: module.Tells(func(context.Context, db.DBTX) (map[string]string, error) {
				n := calls.Add(1)
				if n == 1 {
					gateOnce.Do(func() { close(started) })
					<-release
				}
				return map[string]string{"label": label.Load().(string)}, nil
			}),
		}}
	})
	if err != nil {
		t.Fatalf("Assemble: %v", err)
	}
	now := time.Now()
	var nowMu sync.Mutex
	a.metaCache.now = func() time.Time {
		nowMu.Lock()
		defer nowMu.Unlock()
		return now
	}
	handler := a.Handler()

	// 1. Concurrent cold requests coalesce into a single load via singleflight.
	const workers = 12
	var wg sync.WaitGroup
	etags := make([]string, workers)
	for i := range workers {
		wg.Go(func() {
			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/meta", nil)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Errorf("worker %d status = %d", i, rec.Code)
			}
			if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
				t.Errorf("worker %d Cache-Control = %q, want no-store", i, cc)
			}
			etags[i] = rec.Header().Get("ETag")
		})
	}
	<-started
	close(release)
	wg.Wait()

	if got := calls.Load(); got != 1 {
		t.Fatalf("singleflight load count = %d, want 1", got)
	}
	etag1 := etags[0]
	if !strings.HasPrefix(etag1, `W/"`) || !strings.HasSuffix(etag1, `"`) {
		t.Fatalf("expected weak ETag, got %q", etag1)
	}
	for i, e := range etags {
		if e != etag1 {
			t.Fatalf("worker %d etag = %q, want %q", i, e, etag1)
		}
	}

	// 2. Subsequent request within TTL hits cache; If-None-Match returns 304 with empty body.
	for _, inm := range []string{etag1, "*", `W/"other", ` + etag1} {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/meta", nil)
		req.Header.Set("If-None-Match", inm)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotModified {
			t.Fatalf("If-None-Match=%q status = %d, want 304", inm, rec.Code)
		}
		if rec.Body.Len() != 0 {
			t.Fatalf("If-None-Match=%q body len = %d, want 0", inm, rec.Body.Len())
		}
		if rec.Header().Get("ETag") != etag1 {
			t.Fatalf("304 ETag = %q, want %q", rec.Header().Get("ETag"), etag1)
		}
		if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
			t.Fatalf("304 Cache-Control = %q, want no-store", cc)
		}
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("expected cache hit on 304s, calls = %d", got)
	}

	// Mismatched If-None-Match still returns 200 with payload.
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/meta", nil)
	req.Header.Set("If-None-Match", `W/"stale"`)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("mismatched If-None-Match status = %d, want 200", rec.Code)
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal meta: %v", err)
	}
	if body["demo"].(map[string]any)["label"] != "v1" {
		t.Fatalf("unexpected demo payload: %v", body["demo"])
	}

	// 3. Advancing past TTL recomputes and produces a new ETag when payload changes.
	label.Store("v2")
	nowMu.Lock()
	now = now.Add(metaTTL + time.Second)
	nowMu.Unlock()

	req = httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/meta", nil)
	req.Header.Set("If-None-Match", etag1)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("post-TTL status = %d, want 200", rec.Code)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("post-TTL load count = %d, want 2", got)
	}
	etag2 := rec.Header().Get("ETag")
	if etag2 == "" || etag2 == etag1 {
		t.Fatalf("expected ETag to change on payload update: old=%q new=%q", etag1, etag2)
	}
}

func TestMetaCacheInvalidateDuringInFlightLoadDoesNotStoreStale(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var count atomic.Int32
	cache := newMetaCache(metaTTL, func(context.Context) (Meta, error) {
		n := count.Add(1)
		if n == 1 {
			close(started)
			<-release
			return Meta{"version": "stale"}, nil
		}
		return Meta{"version": "fresh"}, nil
	})

	var gotFirst *metaEntry
	var wg sync.WaitGroup
	wg.Go(func() {
		gotFirst, _ = cache.get(t.Context())
	})
	<-started
	cache.invalidate()
	close(release)
	wg.Wait()

	if gotFirst == nil || gotFirst.meta["version"] != "stale" {
		t.Fatalf("first caller got %v", gotFirst)
	}
	// Next call must NOT see the stale entry cached; it must reload fresh data.
	gotSecond, err := cache.get(t.Context())
	if err != nil {
		t.Fatalf("second get: %v", err)
	}
	if gotSecond.meta["version"] != "fresh" {
		t.Fatalf("second caller got %v, want fresh", gotSecond.meta)
	}
	if count.Load() != 2 {
		t.Fatalf("load count = %d, want 2", count.Load())
	}
}

func TestMetaInvalidationOnBus(t *testing.T) {
	if testing.Short() {
		t.Skip("extended test")
	}
	url := os.Getenv("IDEKUBE_TEST_VALKEY_URL")
	if url == "" {
		url = "valkey://127.0.0.1:6379/15"
	}
	ns := fmt.Sprintf("idekube_meta_test_%d", time.Now().UnixNano())
	b, err := bus.Open(url, ns)
	if err != nil {
		t.Skipf("valkey unavailable: %v", err)
	}
	pctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	if err := b.Client.Do(pctx, b.Client.B().Ping().Build()).Error(); err != nil {
		cancel()
		b.Close()
		t.Skipf("valkey unavailable: %v", err)
	}
	cancel()

	var calls atomic.Int32
	a, err := Assemble(config.Config{}, nil, b, func(*module.Deps) []*module.Module {
		return []*module.Module{{
			Name:   "dress",
			Plugin: &plugin.Info{Title: "Dress"},
			Public: module.Tells(func(context.Context, db.DBTX) (map[string]string, error) {
				calls.Add(1)
				return map[string]string{"banner": "initial"}, nil
			}),
		}}
	})
	if err != nil {
		b.Close()
		t.Fatalf("Assemble: %v", err)
	}
	t.Cleanup(a.Close)

	listenCtx, stopListen := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	wg.Go(func() { b.Listen(listenCtx) })
	t.Cleanup(func() {
		stopListen()
		wg.Wait()
	})
	handler := a.Handler()

	// Wait for initial subscription replays to settle, then seed cache.
	time.Sleep(50 * time.Millisecond)

	getMeta := func() {
		t.Helper()
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/meta", nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /v1/meta status = %d", rec.Code)
		}
	}
	waitCleared := func(topic string) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			a.metaCache.mu.RLock()
			cleared := a.metaCache.entry == nil
			a.metaCache.mu.RUnlock()
			if cleared {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("expected %s bus message to invalidate meta cache", topic)
	}

	for _, topic := range []string{workersTopic, settings.Topic, metaTopic} {
		getMeta()
		a.metaCache.mu.RLock()
		cached := a.metaCache.entry != nil
		a.metaCache.mu.RUnlock()
		if !cached {
			t.Fatalf("expected cached meta entry before publishing %s", topic)
		}
		if err := b.Publish(t.Context(), topic); err != nil {
			t.Fatalf("publish %s: %v", topic, err)
		}
		waitCleared(topic)
	}

	// Verify local settings.Publish synchronously invalidates cache too.
	getMeta()
	a.Deps.Settings.Publish(t.Context())
	a.metaCache.mu.RLock()
	cleared := a.metaCache.entry == nil
	a.metaCache.mu.RUnlock()
	if !cleared {
		t.Fatal("expected settings.Publish to invalidate meta cache")
	}
	if got := calls.Load(); got != 0 {
		t.Fatalf("unexpected calls for disabled plugin: %d", got)
	}
}

func TestAppWithReadPoolAndClose(t *testing.T) {
	if testing.Short() {
		t.Skip("extended test")
	}
	url := os.Getenv("IDEKUBE_TEST_DATABASE_URL")
	if url == "" {
		url = "postgresql://idekube:idekube@127.0.0.1:5432/idekube_test"
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	primary, err := db.Open(ctx, url)
	if err != nil {
		t.Skipf("postgres unavailable: %v", err)
	}
	if err := primary.Ping(ctx); err != nil {
		primary.Close()
		t.Skipf("postgres unavailable: %v", err)
	}
	replica, err := db.OpenRead(ctx, url)
	if err != nil {
		primary.Close()
		t.Fatalf("OpenRead: %v", err)
	}

	a, err := Assemble(config.Config{}, primary, nil, func(*module.Deps) []*module.Module {
		return []*module.Module{{
			Name: "probe",
			Public: module.Tells(func(ctx context.Context, q db.DBTX) (map[string]string, error) {
				var ro string
				if err := q.QueryRow(ctx, "SELECT current_setting('default_transaction_read_only')").Scan(&ro); err != nil {
					return nil, err
				}
				return map[string]string{"read_only": ro}, nil
			}),
		}}
	})
	if err != nil {
		replica.Close()
		primary.Close()
		t.Fatalf("Assemble: %v", err)
	}
	if a.ReadPool != primary {
		t.Fatal("expected ReadPool to default to primary")
	}
	a.WithReadPool(replica)
	if a.ReadPool != replica || a.API.ReadPool() != replica {
		t.Fatal("WithReadPool did not configure ReadPool on App and API")
	}

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/meta", nil)
	rec := httptest.NewRecorder()
	a.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /v1/meta status = %d: %s", rec.Code, rec.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got := body["probe"].(map[string]any)["read_only"]; got != "on" {
		t.Fatalf("expected /v1/meta to query ReadPool (default_transaction_read_only=on), got %v", got)
	}
	a.Close()
}

func TestOpenAPIRouteServesContractWithETag(t *testing.T) {
	a, err := Assemble(config.Config{}, nil, nil, func(*module.Deps) []*module.Module { return nil })
	if err != nil {
		t.Fatalf("Assemble: %v", err)
	}
	handler := a.Handler()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/openapi.json", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var doc map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil || doc["openapi"] == nil {
		t.Fatalf("invalid OpenAPI payload: %v", err)
	}
	etag := rec.Header().Get("ETag")
	if etag == "" {
		t.Fatal("missing ETag header")
	}
	req304 := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/openapi.json", nil)
	req304.Header.Set("If-None-Match", etag)
	rec304 := httptest.NewRecorder()
	handler.ServeHTTP(rec304, req304)
	if rec304.Code != http.StatusNotModified || rec304.Body.Len() != 0 {
		t.Fatalf("status = %d len = %d, want 304 empty", rec304.Code, rec304.Body.Len())
	}
}

func TestMetaCacheSurvivesNoopReloadAndInvalidatesOnSettingsChange(t *testing.T) {
	if testing.Short() {
		t.Skip("extended test")
	}
	baseURL := os.Getenv("IDEKUBE_TEST_DATABASE_URL")
	if baseURL == "" {
		baseURL = "postgresql://idekube:idekube@127.0.0.1:5432/idekube_test"
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	admin, err := db.Open(ctx, baseURL)
	if err != nil {
		t.Skipf("postgres unavailable: %v", err)
	}
	if err := admin.Ping(ctx); err != nil {
		admin.Close()
		t.Skipf("postgres unavailable: %v", err)
	}
	schema := fmt.Sprintf("meta_reload_test_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		admin.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+schema+" CASCADE")
		admin.Close()
	})
	parsedURL, err := url.Parse(baseURL)
	if err != nil {
		t.Fatal(err)
	}
	q := parsedURL.Query()
	q.Set("search_path", schema)
	parsedURL.RawQuery = q.Encode()
	cfgPool, err := db.Open(ctx, parsedURL.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cfgPool.Close)
	if _, err := cfgPool.Exec(ctx, `
		CREATE TABLE settings (
			name varchar(64) PRIMARY KEY,
			value jsonb DEFAULT '{}' NOT NULL,
			updated_at timestamptz DEFAULT now() NOT NULL
		)`); err != nil {
		t.Fatal(err)
	}

	type bannerSettings struct {
		Text string `json:"text"`
	}
	bannerSec := settings.New("banner", "Banner", func() bannerSettings { return bannerSettings{Text: "hello"} })

	a, err := Assemble(config.Config{}, cfgPool, nil, func(d *module.Deps) []*module.Module {
		return []*module.Module{{
			Name:     "banner",
			Settings: []settings.Entry{bannerSec},
			Public: module.Tells(func(context.Context, db.DBTX) (map[string]string, error) {
				return map[string]string{"text": bannerSec.Of(d.Settings).Text}, nil
			}),
		}}
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Deps.Settings.Reload(ctx); err != nil {
		t.Fatal(err)
	}

	handler := a.Handler()
	req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/v1/meta", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /v1/meta = %d: %s", rec.Code, rec.Body.String())
	}

	// No-op Reload must NOT invalidate metaCache.
	if err := a.Deps.Settings.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	a.metaCache.mu.RLock()
	cached := a.metaCache.entry != nil
	a.metaCache.mu.RUnlock()
	if !cached {
		t.Fatal("no-op Settings.Reload unexpectedly invalidated metaCache")
	}

	// Actual settings change Reload MUST invalidate metaCache.
	if _, err := cfgPool.Exec(ctx, `INSERT INTO settings (name, value) VALUES ('banner', '{"text":"updated"}')`); err != nil {
		t.Fatal(err)
	}
	if err := a.Deps.Settings.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	a.metaCache.mu.RLock()
	cleared := a.metaCache.entry == nil
	a.metaCache.mu.RUnlock()
	if !cleared {
		t.Fatal("changed Settings.Reload did not invalidate metaCache")
	}
}
