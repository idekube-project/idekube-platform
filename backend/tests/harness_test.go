// Package tests exercises the assembled API server end to end against a real
// PostgreSQL and Valkey (make dev.up) and a fake cluster.
package tests

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/app"
	"github.com/idekube-project/idekube-platform/backend/core/config"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/reconcile"
	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/migrations"
	"github.com/idekube-project/idekube-platform/backend/modules"
	workers "github.com/idekube-project/idekube-platform/backend/modules/worker"
	"github.com/idekube-project/idekube-platform/backend/plugins"
)

var admin = map[string]any{"username": "admin", "password": "admin-password"}

// FakeDriver is a cluster that converges instantly, or reports whatever a test tells it to.
type FakeDriver struct {
	mu         sync.Mutex
	workspaces map[string]*workerv1.WorkspaceSpec
	volumes    map[string]*workerv1.VolumeSpec
	forced     *workerv1.Observation
	failure    error
}

func fakeDriver() *FakeDriver {
	return &FakeDriver{workspaces: map[string]*workerv1.WorkspaceSpec{}, volumes: map[string]*workerv1.VolumeSpec{}}
}

func (f *FakeDriver) ApplyWorkspace(_ context.Context, spec *workerv1.WorkspaceSpec) (*workerv1.Observation, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failure != nil {
		return nil, f.failure
	}
	f.workspaces[spec.Id] = spec
	if f.forced != nil {
		return f.forced, nil
	}
	if spec.Running {
		return &workerv1.Observation{Phase: workerv1.Phase_PHASE_READY}, nil
	}
	return &workerv1.Observation{Phase: workerv1.Phase_PHASE_STOPPED}, nil
}

func (f *FakeDriver) DeleteWorkspace(_ context.Context, id string) (*workerv1.Observation, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.workspaces, id)
	return &workerv1.Observation{Phase: workerv1.Phase_PHASE_ABSENT}, nil
}

func (f *FakeDriver) ApplyVolume(_ context.Context, spec *workerv1.VolumeSpec) (*workerv1.Observation, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.volumes[spec.Id] = spec
	return &workerv1.Observation{Phase: workerv1.Phase_PHASE_READY}, nil
}

func (f *FakeDriver) DeleteVolume(_ context.Context, id string) (*workerv1.Observation, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.volumes, id)
	return &workerv1.Observation{Phase: workerv1.Phase_PHASE_ABSENT}, nil
}

func (f *FakeDriver) workspace(id string) *workerv1.WorkspaceSpec {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.workspaces[id]
}

func (f *FakeDriver) volume(id string) *workerv1.VolumeSpec {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.volumes[id]
}

func (f *FakeDriver) set(forced *workerv1.Observation, failure error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.forced, f.failure = forced, failure
}

type env struct {
	t        *testing.T
	ctx      context.Context
	app      *app.App
	server   *httptest.Server
	client   *http.Client
	driver   *FakeDriver
	settings string
	fleet    *workers.Workers
	// The worker the fake driver stands for, connected as if its agent were.
	local uuid.UUID
}

func setup(t *testing.T) *env {
	t.Helper()
	ctx := t.Context()
	cfg := config.Config{
		DatabaseURL:            cmp.Or(os.Getenv("IDEKUBE_TEST_DATABASE_URL"), "postgresql://idekube:idekube@127.0.0.1:5432/idekube_test"),
		ValkeyURL:              cmp.Or(os.Getenv("IDEKUBE_TEST_VALKEY_URL"), "valkey://127.0.0.1:6379/15"),
		SecretKey:              "test-secret",
		BootstrapAdminUsername: "admin",
		BootstrapAdminPassword: "admin-password",
		Replica:                "test",
		SettingsFile:           filepath.Join(t.TempDir(), "settings.yaml"),
	}
	pool, b, err := app.Connect(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "DROP SCHEMA public CASCADE; CREATE SCHEMA public"); err != nil {
		t.Fatal(err)
	}
	if err := b.Client.Do(ctx, b.Client.B().Flushdb().Build()).Error(); err != nil {
		t.Fatal(err)
	}
	driver := fakeDriver()
	var fleet *workers.Workers
	a, err := app.Assemble(cfg, pool, b, func(d *module.Deps) []*module.Module {
		fleet = workers.New(d)
		platform := modules.Builtin(d, fleet)
		built := append(platform.Modules, plugins.All(d, platform)...)
		return append(built, probes(d, platform)...)
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := migrations.Up(ctx, pool, a.Migrations()...); err != nil {
		t.Fatal(err)
	}
	var local uuid.UUID
	if err := pool.QueryRow(ctx, "SELECT id FROM workers WHERE name = 'local'").Scan(&local); err != nil {
		t.Fatal(err)
	}
	fleet.Registry.Attach(local, driver)
	if err := a.Deps.Settings.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	if err := a.Setup(ctx); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(a.Handler())
	t.Cleanup(func() {
		for _, m := range a.Modules {
			if m.Stop != nil {
				m.Stop()
			}
		}
		server.Close()
		a.Close()
	})
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return &env{
		t: t, ctx: ctx, app: a, server: server, client: client, driver: driver, settings: cfg.SettingsFile,
		fleet: fleet, local: local,
	}
}

// serve has the local worker serve workspaces on domain, as its agent would report.
func (e *env) serve(domain string) {
	e.t.Helper()
	e.exec("UPDATE workers SET domain = '" + domain + "', scheme = 'https', seen_at = now() WHERE name = 'local'")
}

type response struct {
	status  int
	body    any
	header  http.Header
	cookies []*http.Cookie
}

// get walks into a decoded JSON document by map keys and slice indexes.
func (r response) get(path ...any) any {
	return dig(r.body, path...)
}

func dig(node any, path ...any) any {
	for _, step := range path {
		switch key := step.(type) {
		case string:
			node = node.(map[string]any)[key]
		case int:
			node = node.([]any)[key]
		}
	}
	return node
}

type headers = map[string]string

func (e *env) call(method, path string, h headers, body any) response {
	e.t.Helper()
	var reader io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(e.ctx, method, e.server.URL+path, reader)
	if err != nil {
		e.t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range h {
		req.Header.Set(k, v)
	}
	resp, err := e.client.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	r := response{status: resp.StatusCode, header: resp.Header, cookies: resp.Cookies()}
	if len(raw) > 0 {
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.UseNumber()
		_ = decoder.Decode(&r.body)
	}
	return r
}

func (e *env) GET(path string, h headers) response { return e.call(http.MethodGet, path, h, nil) }
func (e *env) DELETE(path string, h headers) response {
	return e.call(http.MethodDelete, path, h, nil)
}
func (e *env) POST(path string, h headers, body any) response {
	return e.call(http.MethodPost, path, h, body)
}
func (e *env) PATCH(path string, h headers, body any) response {
	return e.call(http.MethodPatch, path, h, body)
}
func (e *env) PUT(path string, h headers, body any) response {
	return e.call(http.MethodPut, path, h, body)
}

func (e *env) login(username, password string) headers {
	e.t.Helper()
	r := e.POST("/v1/auth/login", nil, map[string]any{"username": username, "password": password})
	if r.status != http.StatusOK {
		e.t.Fatalf("login %s: %d %v", username, r.status, r.body)
	}
	return headers{"Authorization": "Bearer " + r.get("tokens", "access_token").(string)}
}

func (e *env) admin() headers { return e.login("admin", "admin-password") }

func (e *env) alice() headers {
	e.t.Helper()
	created := e.POST("/v1/users", e.admin(), map[string]any{"username": "alice", "password": "alice-password"})
	expect(e.t, created.status, http.StatusCreated, created.body)
	return e.login("alice", "alice-password")
}

// personal is the id of the personal team of the account h signs in as.
func (e *env) personal(h headers) string {
	e.t.Helper()
	return e.GET("/v1/users/me", h).get("personal_team_id").(string)
}

const coderTemplate = `name: coder
image: ghcr.io/idekube-project/idekube-container-coder:latest
resources: {cpu: 1, memory: 1Gi, storage: 1Gi}
endpoints:
  - {name: VS Code, path: /coder/}
  - {name: SSH, path: /ssh, protocol: ssh}
x-plugin: {anything: true}
`

// template publishes a template everyone may use.
func (e *env) template() string {
	e.t.Helper()
	return e.publish(e.admin(), coderTemplate, "public")
}

// publish creates a template as h, has the administrator approve it and
// shares it as visibility says.
func (e *env) publish(h headers, source, visibility string) string {
	e.t.Helper()
	created := e.POST("/v1/templates", h, map[string]any{"source": source})
	expect(e.t, created.status, http.StatusCreated, created.body)
	id := created.get("id").(string)
	revision := "/v1/templates/" + id + "/revisions/1/"
	expect(e.t, e.POST(revision+"submit", h, nil).status, http.StatusOK)
	approved := e.POST(revision+"approve", e.admin(), nil)
	expect(e.t, approved.status, http.StatusOK, approved.body)
	if visibility == "public" {
		shared := e.PATCH("/v1/templates/"+id, e.admin(), map[string]any{"visibility": "public"})
		expect(e.t, shared.status, http.StatusOK, shared.body)
	}
	return id
}

func (e *env) workspace(h headers, template string, extra map[string]any) map[string]any {
	e.t.Helper()
	body := map[string]any{"name": "dev", "template_id": template}
	maps.Copy(body, extra)
	r := e.POST("/v1/workspaces", h, body)
	expect(e.t, r.status, http.StatusCreated, r.body)
	return r.body.(map[string]any)
}

// reconcile drives every reconciler until nothing is due.
func (e *env) reconcile() {
	e.t.Helper()
	for {
		total := 0
		for _, r := range e.app.Reconcilers {
			n, err := r.RunOnce(e.ctx)
			if err != nil {
				e.t.Fatal(err)
			}
			total += n
		}
		if total == 0 {
			return
		}
	}
}

func (e *env) reconciler(table string) *reconcile.Reconciler {
	for _, r := range e.app.Reconcilers {
		if r.Table == table {
			return r
		}
	}
	e.t.Fatalf("no reconciler for %s", table)
	return nil
}

func (e *env) exec(sql string, args ...any) {
	e.t.Helper()
	if _, err := e.app.Deps.Pool.Exec(e.ctx, sql, args...); err != nil {
		e.t.Fatal(err)
	}
}

// run runs a job kind once, in place, as its schedule would.
func (e *env) run(kind string) {
	e.t.Helper()
	k, ok := e.app.Jobs.Kind(kind)
	if !ok {
		e.t.Fatalf("no job kind %s", kind)
	}
	if err := k.Run(e.ctx, &jobs.Job{Kind: kind}); err != nil {
		e.t.Fatal(err)
	}
}

func expect[T comparable](t *testing.T, got, want T, context ...any) {
	t.Helper()
	if got != want {
		t.Fatalf("got %v, want %v %s", got, want, fmt.Sprint(context...))
	}
}
