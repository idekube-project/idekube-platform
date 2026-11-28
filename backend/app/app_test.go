package app

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/config"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/events"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/plugin"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
	"github.com/idekube-project/idekube-platform/backend/migrations"
)

func assemble(m *module.Module) error {
	_, err := Assemble(config.Config{}, nil, nil, func(*module.Deps) []*module.Module { return []*module.Module{m} })
	return err
}

func TestAPluginNamesWhatItAddsAfterItself(t *testing.T) {
	info := &plugin.Info{Title: "Reports"}
	for name, m := range map[string]*module.Module{
		"job kind": {Name: "reports", Plugin: info, Jobs: []jobs.Kind{{Name: "weekly.send"}}},
		"settings": {Name: "reports", Plugin: info, Settings: []settings.Entry{
			settings.New("weekly", "Weekly", func() struct{} { return struct{}{} }),
		}},
		"permission": {Name: "reports", Plugin: info, Permissions: []authz.Permission{{Name: "weekly:read"}}},
	} {
		if err := assemble(m); err == nil || !strings.Contains(err.Error(), "plugin reports has") {
			t.Errorf("%s: got %v", name, err)
		}
	}
	fine := &module.Module{
		Name: "reports", Plugin: info,
		Jobs:        []jobs.Kind{{Name: "reports.send"}},
		Settings:    []settings.Entry{settings.New("reports", "Reports", func() struct{} { return struct{}{} })},
		Permissions: []authz.Permission{{Name: "reports:read"}},
	}
	if err := assemble(fine); err != nil {
		t.Error(err)
	}
}

func TestAPermissionIsDeclaredBeforeItIsRequiredOrGranted(t *testing.T) {
	required := &module.Module{Name: "lonely", Routes: func(a *api.API) {
		api.Register(a, api.Operation("GET", "/v1/lonely", "get_lonely", "lonely"), api.Require("lonely:read"),
			func(_ context.Context, _ *api.Request, _ *struct{}) (*struct{}, error) { return nil, nil })
	}}
	if err := assemble(required); err == nil || !strings.Contains(err.Error(), `"lonely:read"`) {
		t.Errorf("required: got %v", err)
	}
	granted := &module.Module{Name: "lonely", Grants: map[string][]string{"admin": {"lonely:write"}}}
	if err := assemble(granted); err == nil || !strings.Contains(err.Error(), `"lonely:write"`) {
		t.Errorf("granted: got %v", err)
	}
}

func TestAnEventNobodyPublishesIsRefused(t *testing.T) {
	ignore := func(context.Context, events.Event) error { return nil }
	err := assemble(&module.Module{
		Name: "late", Plugin: &plugin.Info{Title: "Late"},
		Handlers: []events.Handler{{On: "workspace.stoped", Run: ignore}},
	})
	if err == nil || !strings.Contains(err.Error(), "workspace.stoped") {
		t.Fatal("a handler of an undeclared event was assembled:", err)
	}
	err = assemble(&module.Module{Name: "late", Plugin: &plugin.Info{Title: "Late"}, Actions: []string{"workspace.purge"}})
	if err == nil || !strings.Contains(err.Error(), "not named late.*") {
		t.Fatal("a plugin's event not named after it was assembled:", err)
	}
	err = assemble(&module.Module{Name: "late", Plugin: &plugin.Info{Title: "Late"}, Actions: []string{"late.stop", "late.stop"}})
	if err == nil || !strings.Contains(err.Error(), "published by both") {
		t.Fatal("an event declared twice was assembled:", err)
	}
}

func TestReleaseBuildsRequireStrongSecretKey(t *testing.T) {
	prev := config.Version
	t.Cleanup(func() { config.Version = prev })

	config.Version = "v0.1.0"
	for name, key := range map[string]string{
		"default": config.DefaultSecretKey,
		"empty":   "",
		"short":   "too-short-secret-key",
		"spaces":  strings.Repeat(" ", 40),
	} {
		cfg := config.Config{SecretKey: key}
		// Assemble performs no I/O (used by openapi) and must succeed without a secret key.
		a, err := Assemble(cfg, nil, nil, func(*module.Deps) []*module.Module { return nil })
		if err != nil {
			t.Errorf("%s: Assemble rejected key in release build: %v", name, err)
			continue
		}
		if _, _, err := Connect(t.Context(), cfg); err == nil {
			t.Errorf("%s: Connect accepted insecure secret key in release build", name)
		}
		if err := a.Serve(t.Context()); err == nil {
			t.Errorf("%s: Serve accepted insecure secret key in release build", name)
		}
		if _, err := a.Reseal(t.Context()); err == nil {
			t.Errorf("%s: Reseal accepted insecure secret key in release build", name)
		}
	}

	strong := config.Config{SecretKey: strings.Repeat("a", config.MinSecretKeyLen)}
	a, err := Assemble(strong, nil, nil, func(*module.Deps) []*module.Module { return nil })
	if err != nil {
		t.Fatalf("Assemble rejected strong 32-byte key in release build: %v", err)
	}
	if _, err := a.Reseal(t.Context()); err != nil {
		t.Fatalf("Reseal rejected strong 32-byte key in release build: %v", err)
	}
}

func TestPluginDomainScopesAndRouteScopeValidation(t *testing.T) {
	info := &plugin.Info{Title: "Tickets"}
	badPlugin := &module.Module{
		Name: "ticket", Plugin: info,
		DomainScopes: []authz.DomainScope{{Name: "other:read"}},
	}
	if err := assemble(badPlugin); err == nil || !strings.Contains(err.Error(), "plugin ticket has domain scope") {
		t.Fatalf("expected plugin domain scope naming error, got %v", err)
	}

	undeclaredScope := &module.Module{
		Name: "ticket",
		Routes: func(a *api.API) {
			api.Register(a, api.Operation("GET", "/v1/ticket-missing", "get_missing", "ticket"),
				api.Scoped("nonexistent:read"),
				func(context.Context, *api.Request, *struct{}) (*struct{}, error) { return nil, nil })
		},
	}
	if err := assemble(undeclaredScope); err == nil || !strings.Contains(err.Error(), `"nonexistent:read"`) {
		t.Fatalf("expected undeclared route scope error, got %v", err)
	}

	good := &module.Module{
		Name: "ticket", Plugin: info,
		DomainScopes: []authz.DomainScope{{Name: "ticket:read"}, {Name: "ticket:write"}},
		Routes: func(a *api.API) {
			api.Register(a, api.Operation("GET", "/v1/ticket-ok", "get_ticket", "ticket"),
				api.Scoped("ticket:read"),
				func(context.Context, *api.Request, *struct{}) (*struct{}, error) { return nil, nil })
		},
	}
	if err := assemble(good); err != nil {
		t.Fatalf("valid plugin domain scopes failed assembly: %v", err)
	}
}

func TestResealRunsModuleHooks(t *testing.T) {
	a, err := Assemble(config.Config{}, nil, nil, func(*module.Deps) []*module.Module {
		return []*module.Module{
			{Name: "alpha", Reseal: func(_ context.Context, _ *db.Tx) (int, error) { return 3, nil }},
			{Name: "beta"},
			{Name: "gamma", Reseal: func(_ context.Context, _ *db.Tx) (int, error) { return 7, nil }},
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	results, err := a.Reseal(t.Context())
	if err != nil {
		t.Fatalf("Reseal: %v", err)
	}
	if len(results) != 2 || results[0] != (ResealResult{Module: "alpha", Count: 3}) || results[1] != (ResealResult{Module: "gamma", Count: 7}) {
		t.Fatalf("unexpected Reseal results: %+v", results)
	}
}

func TestMigrationsUpSerializesPluginsAndChecksNonPublicSchema(t *testing.T) {
	baseURL := os.Getenv("IDEKUBE_TEST_DATABASE_URL")
	if baseURL == "" {
		baseURL = "postgresql://idekube:idekube@127.0.0.1:5432/idekube_test"
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	admin, err := pgxpool.New(ctx, baseURL)
	if err != nil {
		t.Skipf("postgres unavailable: %v", err)
	}
	if err := admin.Ping(ctx); err != nil {
		admin.Close()
		t.Skipf("postgres unavailable: %v", err)
	}
	schema := fmt.Sprintf("mig_test_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		admin.Close()
		t.Fatalf("create schema: %v", err)
	}
	cfg, err := pgxpool.ParseConfig(baseURL)
	if err != nil {
		admin.Close()
		t.Fatal(err)
	}
	cfg.MaxConns = 8
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		_, _ = admin.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+schema+" CASCADE")
		admin.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		pool.Close()
		dctx, dcancel := context.WithTimeout(context.Background(), 5*time.Second)
		_, _ = admin.Exec(dctx, "DROP SCHEMA IF EXISTS "+schema+" CASCADE")
		dcancel()
		admin.Close()
	})

	pluginA := migrations.Set{
		Name:   "alpha",
		Plugin: true,
		FS: fstest.MapFS{
			"00001_alpha.sql": &fstest.MapFile{Data: []byte(`
-- +goose Up
CREATE TABLE alpha_items (
    id bigint PRIMARY KEY,
    job_id bigint REFERENCES jobs(id) ON DELETE CASCADE
);
`)},
		},
	}
	pluginB := migrations.Set{
		Name:   "beta",
		Plugin: true,
		FS: fstest.MapFS{
			"00001_beta.sql": &fstest.MapFile{Data: []byte(`
-- +goose Up
CREATE TABLE beta_items (
    id bigint PRIMARY KEY,
    job_id bigint REFERENCES jobs(id) ON DELETE SET NULL
);
`)},
		},
	}

	// Concurrent migrations.Up calls adding multiple plugins must serialize
	// cleanly under one advisory lock without false confined() failures.
	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for range 4 {
		wg.Go(func() {
			errs <- migrations.Up(ctx, pool, pluginA, pluginB)
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent migrations.Up failed: %v", err)
		}
	}

	// On a non-public schema, confined() must still catch a plugin FK without
	// ON DELETE CASCADE / SET NULL (verifying pg_class.relname vs regclass::text).
	badPlugin := migrations.Set{
		Name:   "gamma",
		Plugin: true,
		FS: fstest.MapFS{
			"00001_gamma.sql": &fstest.MapFile{Data: []byte(`
-- +goose Up
CREATE TABLE gamma_items (
    id bigint PRIMARY KEY,
    job_id bigint REFERENCES jobs(id) ON DELETE RESTRICT
);
`)},
		},
	}
	err = migrations.Up(ctx, pool, pluginA, pluginB, badPlugin)
	if err == nil || !strings.Contains(err.Error(), "ON DELETE CASCADE or SET NULL") {
		t.Fatalf("confined() on non-public schema got %v, want ON DELETE CASCADE or SET NULL error", err)
	}
}

func TestHTTPServerHardeningLimits(t *testing.T) {
	a, err := Assemble(config.Config{Host: "127.0.0.1", Port: 8080}, nil, nil, func(*module.Deps) []*module.Module { return nil })
	if err != nil {
		t.Fatal(err)
	}
	srv := a.httpServer()
	if srv.ReadHeaderTimeout <= 0 || srv.ReadHeaderTimeout > 15*time.Second {
		t.Fatalf("ReadHeaderTimeout = %v, want bounded positive value", srv.ReadHeaderTimeout)
	}
	if srv.IdleTimeout <= 0 || srv.IdleTimeout > 5*time.Minute {
		t.Fatalf("IdleTimeout = %v, want bounded positive value", srv.IdleTimeout)
	}
	if srv.MaxHeaderBytes <= 0 || srv.MaxHeaderBytes > 1<<20 {
		t.Fatalf("MaxHeaderBytes = %d, want bounded positive value", srv.MaxHeaderBytes)
	}
}

func TestAppResealIncludesSettingsStore(t *testing.T) {
	baseURL := os.Getenv("IDEKUBE_TEST_DATABASE_URL")
	if baseURL == "" {
		baseURL = "postgresql://idekube:idekube@127.0.0.1:5432/idekube_test"
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	admin, err := pgxpool.New(ctx, baseURL)
	if err != nil {
		t.Skipf("postgres unavailable: %v", err)
	}
	if err := admin.Ping(ctx); err != nil {
		admin.Close()
		t.Skipf("postgres unavailable: %v", err)
	}
	schema := fmt.Sprintf("app_reseal_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		admin.Close()
		t.Fatal(err)
	}
	cfg, err := pgxpool.ParseConfig(baseURL)
	if err != nil {
		admin.Close()
		t.Fatal(err)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		_, _ = admin.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+schema+" CASCADE")
		admin.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		pool.Close()
		_, _ = admin.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+schema+" CASCADE")
		admin.Close()
	})
	if _, err := pool.Exec(ctx, `
		CREATE TABLE settings (
			name varchar(64) PRIMARY KEY,
			value jsonb DEFAULT '{}' NOT NULL,
			updated_at timestamptz DEFAULT now() NOT NULL
		)`); err != nil {
		t.Fatal(err)
	}

	type testSecret struct {
		Token settings.Secret `json:"token"`
	}
	sec := settings.New("test_reseal", "Test Reseal", func() testSecret { return testSecret{} })

	oldKey := strings.Repeat("a", config.MinSecretKeyLen)
	newKey := strings.Repeat("b", config.MinSecretKeyLen)
	oldApp, err := Assemble(config.Config{SecretKey: oldKey}, pool, nil, func(*module.Deps) []*module.Module {
		return []*module.Module{{Name: "test_reseal", Settings: []settings.Entry{sec}}}
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.In(ctx, pool, func(tx *db.Tx) error {
		_, err := oldApp.Deps.Settings.Update(ctx, tx, "test_reseal", settings.Doc{"token": "my-api-secret"})
		return err
	}); err != nil {
		t.Fatal(err)
	}

	newApp, err := Assemble(config.Config{SecretKey: newKey, PreviousSecretKeys: []string{oldKey}}, pool, nil, func(*module.Deps) []*module.Module {
		return []*module.Module{{Name: "test_reseal", Settings: []settings.Entry{sec}}}
	})
	if err != nil {
		t.Fatal(err)
	}
	results, err := newApp.Reseal(ctx)
	if err != nil {
		t.Fatalf("App.Reseal: %v", err)
	}
	if len(results) != 1 || results[0] != (ResealResult{Module: "settings", Count: 1}) {
		t.Fatalf("Reseal results = %+v, want [{settings 1}]", results)
	}

	// Verify rotated-only app (oldKey dropped) can still read the secret.
	onlyNewApp, err := Assemble(config.Config{SecretKey: newKey}, pool, nil, func(*module.Deps) []*module.Module {
		return []*module.Module{{Name: "test_reseal", Settings: []settings.Entry{sec}}}
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := onlyNewApp.Deps.Settings.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	if got := sec.Of(onlyNewApp.Deps.Settings).Token; got != "my-api-secret" {
		t.Fatalf("reloaded secret after App.Reseal = %q, want my-api-secret", got)
	}
}
