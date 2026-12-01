// Package tests exercises the assembled API server end to end against a real
// PostgreSQL and Valkey (make dev.up) and a fake cluster.
package tests

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/protobuf/proto"

	"github.com/idekube-project/idekube-platform/backend/app"
	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/bus"
	"github.com/idekube-project/idekube-platform/backend/core/config"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	"github.com/idekube-project/idekube-platform/backend/core/metrics"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/reconcile"
	"github.com/idekube-project/idekube-platform/backend/core/security"
	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/migrations"
	"github.com/idekube-project/idekube-platform/backend/modules"
	workers "github.com/idekube-project/idekube-platform/backend/modules/worker"
	"github.com/idekube-project/idekube-platform/backend/plugins"
	"github.com/idekube-project/idekube-platform/backend/worker"
)

var admin = map[string]any{"username": "admin", "password": "admin-password"}

// FakeDriver is a cluster that converges instantly, or reports whatever a test tells it to.
type FakeDriver struct {
	mu         sync.Mutex
	workspaces map[string]*workerv1.WorkspaceSpec
	volumes    map[string]*workerv1.VolumeSpec
	// The generation each resource was last applied from, by id.
	generations map[string]uint64
	// How many applies and deletes reached the driver.
	commands       int
	deletedVolumes []string
	forced         *workerv1.Observation
	failure        error
	// What applying any volume is observed as, when set.
	volumeSeen *workerv1.Observation
}

func fakeDriver() *FakeDriver {
	return &FakeDriver{workspaces: map[string]*workerv1.WorkspaceSpec{}, volumes: map[string]*workerv1.VolumeSpec{},
		generations: map[string]uint64{}}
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
	if _, ok := f.volumes[spec.Id]; !ok && spec.Existing {
		return &workerv1.Observation{Phase: workerv1.Phase_PHASE_ABSENT}, nil
	}
	f.volumes[spec.Id] = spec
	if f.volumeSeen != nil {
		return f.volumeSeen, nil
	}
	return &workerv1.Observation{Phase: workerv1.Phase_PHASE_READY}, nil
}

func (f *FakeDriver) DeleteVolume(_ context.Context, id string) (*workerv1.Observation, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deletedVolumes = append(f.deletedVolumes, id)
	delete(f.volumes, id)
	return &workerv1.Observation{Phase: workerv1.Phase_PHASE_ABSENT}, nil
}

func (f *FakeDriver) volumeDeletes() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.deletedVolumes)
}

func (f *FakeDriver) Apply(ctx context.Context, apply *workerv1.Apply) (*workerv1.Observation, error) {
	f.mu.Lock()
	f.commands++
	f.generations[apply.GetWorkspace().GetId()+apply.GetVolume().GetId()] = apply.Generation
	f.mu.Unlock()
	if spec := apply.GetWorkspace(); spec != nil {
		return f.ApplyWorkspace(ctx, spec)
	}
	return f.ApplyVolume(ctx, apply.GetVolume())
}

func (f *FakeDriver) Delete(ctx context.Context, object *workerv1.Object) (*workerv1.Observation, error) {
	f.mu.Lock()
	f.commands++
	f.mu.Unlock()
	if object.Kind == worker.Workspace {
		return f.DeleteWorkspace(ctx, object.Id)
	}
	return f.DeleteVolume(ctx, object.Id)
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
	ops      *httptest.Server
	client   *http.Client
	driver   *FakeDriver
	settings string
	fleet    *workers.Workers
	// The worker the fake driver stands for, connected as if its agent were.
	local uuid.UUID
}

// The server's PostgreSQL database and Valkey; every test gets a database of
// its own on the server, and a namespace of its own in Valkey.
var (
	databaseURL = cmp.Or(os.Getenv("IDEKUBE_TEST_DATABASE_URL"), "postgresql://idekube:idekube@127.0.0.1:5432/idekube_test")
	valkeyURL   = cmp.Or(os.Getenv("IDEKUBE_TEST_VALKEY_URL"), "valkey://127.0.0.1:6379/15")
)

// cheap hashes passwords at the lowest cost: tests sign in hundreds of times.
var cheap = security.Argon2{Time: 1, MemoryKiB: 64, Threads: 1}

// configOf is the configuration of a platform on database; the template's
// has no settings file.
func configOf(database, settings string) config.Config {
	return config.Config{
		DatabaseURL: on(database), ValkeyURL: valkeyURL, SecretKey: "test-secret",
		BootstrapAdminUsername: "admin", BootstrapAdminPassword: "admin-password",
		Replica: "test", SettingsFile: settings,
	}
}

// on is the URL of database on the test server, with a small pool: many
// tests run at once.
func on(database string) string {
	u, err := url.Parse(databaseURL)
	if err != nil {
		panic(err)
	}
	u.Path = "/" + database
	q := u.Query()
	q.Set("pool_max_conns", "6")
	q.Set("synchronous_commit", "off")
	u.RawQuery = q.Encode()
	return u.String()
}

// build assembles what the tests run: the platform, its plugins, and the
// probes that exercise the extension points.
func build(fleet **workers.Workers, plat ...**modules.Platform) func(d *module.Deps) []*module.Module {
	return func(d *module.Deps) []*module.Module {
		*fleet = workers.New(d)
		platform := modules.Builtin(d, *fleet)
		if len(plat) > 0 && plat[0] != nil {
			*plat[0] = platform
		}
		built := append(platform.Modules, plugins.All(d, platform)...)
		return append(built, probes(d, platform)...)
	}
}

// maintenance is a pool on the database tests are given, from which their
// own are created and dropped.
var maintenance = sync.OnceValues(func() (*pgxpool.Pool, error) {
	return pgxpool.New(context.Background(), databaseURL)
})

// pristine is the database every test's is cloned from: migrated and set up
// once per version of the migrations, by whichever process gets there first.
var pristine = sync.OnceValues(func() (string, error) {
	ctx := context.Background()
	pool, err := maintenance()
	if err != nil {
		return "", err
	}
	var fleet *workers.Workers
	described, err := app.Assemble(config.Config{}, nil, nil, build(&fleet))
	if err != nil {
		return "", err
	}
	digest := sha256.New()
	// What the setup writes depends on the configuration, e.g. what is sealed.
	_, _ = fmt.Fprintf(digest, "%+v\n", configOf("", ""))
	for _, set := range append([]migrations.Set{{FS: migrations.FS}}, described.Migrations()...) {
		err := fs.WalkDir(set.FS, ".", func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return err
			}
			raw, err := fs.ReadFile(set.FS, path)
			_, _ = fmt.Fprintf(digest, "%s/%s\n%s\n", set.Name, path, raw)
			return err
		})
		if err != nil {
			return "", err
		}
	}
	name := fmt.Sprintf("idekube_tpl_%x", digest.Sum(nil)[:8])
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return "", err
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock(hashtext('idekube test template'))"); err != nil {
		return "", err
	}
	defer conn.Exec(ctx, "SELECT pg_advisory_unlock(hashtext('idekube test template'))") //nolint:errcheck
	var exists bool
	if err := conn.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)", name).Scan(&exists); err != nil {
		return "", err
	}
	if exists {
		return name, nil
	}
	// Those of other migrations, and clones a killed run left.
	rows, err := conn.Query(ctx, `SELECT datname FROM pg_database WHERE datname LIKE 'idekube\_tpl\_%' OR datname LIKE 'idekube\_t\_%'`)
	if err != nil {
		return "", err
	}
	stale, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return "", err
	}
	for _, old := range stale {
		if cloned, _ := strconv.ParseInt(strings.Split(strings.TrimPrefix(old, "idekube_t_"), "_")[0], 10, 64); strings.HasPrefix(old, "idekube_t_") &&
			time.Since(time.Unix(cloned, 0)) < time.Hour {
			continue
		}
		_, _ = conn.Exec(ctx, "ALTER DATABASE "+old+" IS_TEMPLATE false")
		if _, err := conn.Exec(ctx, "DROP DATABASE IF EXISTS "+old+" WITH (FORCE)"); err != nil {
			return "", err
		}
	}
	building := name + "_build"
	if _, err := conn.Exec(ctx, "CREATE DATABASE "+building); err != nil {
		return "", err
	}
	built, err := pgxpool.New(ctx, on(building))
	if err != nil {
		return "", err
	}
	a, err := app.Assemble(configOf(building, ""), built, nil, build(&fleet))
	if err == nil {
		a.Deps.Passwords = security.NewPasswords(cheap)
		err = migrations.Up(ctx, built, a.Migrations()...)
	}
	if err == nil {
		err = a.Deps.Settings.Reload(ctx)
	}
	if err == nil {
		err = a.Setup(ctx)
	}
	built.Close()
	if err != nil {
		return "", err
	}
	if _, err := conn.Exec(ctx, "ALTER DATABASE "+building+" RENAME TO "+name); err != nil {
		return "", err
	}
	_, err = conn.Exec(ctx, "ALTER DATABASE "+name+" WITH IS_TEMPLATE true ALLOW_CONNECTIONS false")
	return name, err
})

// extended marks a test as belonging to the extended tier, skipped under -short.
func extended(t *testing.T) {
	t.Helper()
	if testing.Short() {
		t.Skip("extended test")
	}
}

// setup gives a test a platform of its own; the test runs alongside others.
func setup(t *testing.T) *env {
	t.Helper()
	t.Parallel()
	ctx := t.Context()
	source, err := pristine()
	if err != nil {
		t.Fatal(err)
	}
	pool, err := maintenance()
	if err != nil {
		t.Fatal(err)
	}
	database := fmt.Sprintf("idekube_t_%d_%x", time.Now().Unix(), security.RandomBytes(4))
	if _, err := pool.Exec(ctx, "CREATE DATABASE "+database+" TEMPLATE "+source+" STRATEGY FILE_COPY"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := pool.Exec(context.Background(), "DROP DATABASE "+database+" WITH (FORCE)"); err != nil {
			t.Error(err)
		}
	})
	cfg := configOf(database, filepath.Join(t.TempDir(), "settings.yaml"))
	own, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	b, err := bus.Open(cfg.ValkeyURL, database)
	if err != nil {
		t.Fatal(err)
	}
	driver := fakeDriver()
	var fleet *workers.Workers
	var platform *modules.Platform
	a, err := app.Assemble(cfg, own, b, build(&fleet, &platform))
	if err != nil {
		t.Fatal(err)
	}
	if platform != nil && platform.Observability != nil {
		platform.Observability.SetCollectorRecorder(a.Metrics().RecordCollector)
		platform.Observability.SetMetaMetrics(metrics.CardinalityDropped, a.Metrics().CollectorStale(), a.Metrics().CollectorDuration())
		a.SetObjectsLeaderManaged(true)
		platform.Observability.OnLeadershipRefresh(func(ctx context.Context, leading bool) {
			if leading {
				a.RefreshObjects(ctx)
			} else {
				a.ClearObjects()
			}
		})
	}
	a.Deps.Passwords = security.NewPasswords(cheap)
	var local uuid.UUID
	if err := own.QueryRow(ctx, "SELECT id FROM workers WHERE name = 'local'").Scan(&local); err != nil {
		t.Fatal(err)
	}
	fleet.Registry.Attach(local, "local", driver, []string{worker.Workspace, worker.Volume}, features)
	if err := a.Deps.Settings.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	if err := a.Setup(ctx); err != nil {
		t.Fatal(err)
	}
	a.Ops().MarkStarted()
	a.Ops().SetReady(true)
	listening, stop := context.WithCancel(context.WithoutCancel(ctx))
	var listened sync.WaitGroup
	listened.Go(func() { b.Listen(listening) })
	server := httptest.NewServer(a.Handler())
	opsServer := httptest.NewServer(a.OpsHandler())
	t.Cleanup(func() {
		opsServer.Close()
		server.Close()
		for _, m := range slices.Backward(a.Modules) {
			if m.Stop != nil {
				m.Stop(ctx)
			}
		}
		stop()
		listened.Wait()
		forget(b, database)
		a.Close()
	})
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return &env{
		t: t, ctx: ctx, app: a, server: server, ops: opsServer, client: client, driver: driver, settings: cfg.SettingsFile,
		fleet: fleet, local: local,
	}
}

// forget removes what a test left in its Valkey namespace.
func forget(b *bus.Bus, namespace string) {
	ctx := context.Background()
	for cursor := uint64(0); ; {
		scanned, err := b.Client.Do(ctx, b.Client.B().Scan().Cursor(cursor).Match(namespace+":*").Count(1000).Build()).AsScanEntry()
		if err != nil {
			return
		}
		if len(scanned.Elements) > 0 {
			b.Client.Do(ctx, b.Client.B().Unlink().Key(scanned.Elements...).Build())
		}
		if cursor = scanned.Cursor; cursor == 0 {
			return
		}
	}
}

// unaudited are the operations that change something but leave no audit
// record: what concerns only the session or the account's own reading, and
// what the platform does on its own behalf. Every other change is audited.
var unaudited = map[string]bool{
	// Signing in: a session, recorded where the sign-in completes.
	"POST /v1/auth/login": true,
	// Asking for a link changes nothing; setting the password is recorded.
	"POST /v1/auth/password/forgot":              true,
	"POST /v1/auth/exchange":                     true,
	"POST /v1/auth/refresh":                      true,
	"POST /v1/auth/logout":                       true,
	"POST /v1/auth/device":                       true,
	"POST /v1/auth/device/{user_code}/deny":      true,
	"POST /v1/auth/device/token":                 true,
	"POST /v1/workspaces/{workspace_id}/token":   true,
	"POST /v1/mcp":                               true,
	"POST /v1/users/me/mfa/totp":                 true,
	"POST /v1/users/me/mfa/webauthn/options":     true,
	"POST /v1/users/me/identities/{provider}":    true,
	"POST /v1/auth/confirm/sso":                  true,
	"POST /v1/auth/confirm/webauthn":             true,
	"POST /v1/git/providers/{name}/connect":      true,
	"POST /v1/canvas/deep-links/{id}/authorize":  true,
	"POST /v1/canvas/registrations":              true,
	"POST /v1/workspaces/{workspace_id}/session": true,
	// The account's own profile and reading; a new password is audited.
	"PATCH /v1/users/me":                       true,
	"DELETE /v1/users/me/avatar":               true,
	"PUT /v1/notifications/preferences":        true,
	"POST /v1/notifications/read":              true,
	"PUT /v1/templates/{template_id}/draft":    true,
	"DELETE /v1/templates/{template_id}/draft": true,
	// Checks that change nothing.
	"POST /v1/invitations/find":                   true,
	"POST /v1/template-language/check":            true,
	"POST /v1/object-storage/check":               true,
	"POST /v1/notifications/test":                 true,
	"POST /v1/notifications/webhooks/{name}/test": true,
	// Returns the workspace a student already has, or makes it: then audited.
	"POST /v1/canvas/activities/{id}/workspace": true,
}

// audited is the id of the latest audit record.
func (e *env) audited() int64 {
	var id int64
	if err := e.app.Deps.Pool.QueryRow(e.ctx, "SELECT coalesce(max(id), 0) FROM audit_logs").Scan(&id); err != nil {
		e.t.Fatal(err)
	}
	return id
}

// configure sets a settings section as an administrator does, so that it
// holds whatever reloads the settings.
func (e *env) configure(section string, value any) {
	e.t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		e.t.Fatal(err)
	}
	doc := map[string]any{}
	if err := json.Unmarshal(raw, &doc); err != nil {
		e.t.Fatal(err)
	}
	r := e.PATCH("/v1/settings/"+section, e.admin(), doc)
	expect(e.t, r.status, http.StatusOK, r.body)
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
		if node == nil {
			return nil
		}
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

// browser is what a browser sends back of the flow a response started: the
// cookie that binds the flow to it.
func browser(r response) headers {
	for _, c := range (&http.Response{Header: r.header}).Cookies() {
		if c.Name == api.FlowCookie {
			return headers{"Cookie": c.Name + "=" + c.Value}
		}
	}
	return nil
}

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
	_, route := e.app.API.Mux.Handler(req)
	before := e.audited()
	resp, err := e.client.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if method != http.MethodGet && resp.StatusCode < 300 && !unaudited[route] && e.audited() == before {
		e.t.Errorf("%s changed something and left no audit record", route)
	}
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

// confirm has a session's account confirm who it is with its password, as
// making an API token or adding an SSH key asks.
func (e *env) confirm(h headers, password string) {
	e.t.Helper()
	r := e.POST("/v1/auth/confirm", h, map[string]any{"method": "password", "password": password})
	expect(e.t, r.status, http.StatusOK, r.body)
}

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

// scan reads one row of a query into dest.
func (e *env) scan(dest any, sql string, args ...any) {
	e.t.Helper()
	if err := e.app.Deps.Pool.QueryRow(e.ctx, sql, args...).Scan(dest); err != nil {
		e.t.Fatal(err)
	}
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

// ask serves a request as if an agent of worker had sent it.
func ask[R proto.Message](e *env, ctx context.Context, worker uuid.UUID, body proto.Message) (R, error) {
	reply, err := e.fleet.Ask(ctx, worker, body)
	if err != nil {
		var zero R
		return zero, err
	}
	return reply.(R), nil
}
