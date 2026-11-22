package tests

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/jackc/pgx/v5"

	"github.com/idekube-project/idekube-platform/backend/app"
	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/config"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/events"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/plugin"
	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/migrations"
	"github.com/idekube-project/idekube-platform/backend/modules"
	"github.com/idekube-project/idekube-platform/backend/modules/template"
	workers "github.com/idekube-project/idekube-platform/backend/modules/worker"
	"github.com/idekube-project/idekube-platform/backend/modules/workspace"
)

//go:embed testdata/probe/*.sql
var probeMigrations embed.FS

// probeField is what templates may say to the probe plugin.
type probeField struct {
	Greeting string `json:"greeting" minLength:"1"`
}

// probeAsk is what creating a workspace may ask of the probe plugin.
type probeAsk struct {
	Note string `json:"note"`
}

// probes are two plugins every test build includes, both off: probe builds
// on base, keeps a table and refuses to turn off while it holds anything. It
// takes part in templates and workspaces through every hook there is.
func probes(d *module.Deps, p *modules.Platform) []*module.Module {
	p.Templates.Extend(template.Field("probe", "probe", func(f probeField) []template.Problem {
		if f.Greeting == "boom" {
			return []template.Problem{{Path: "greeting", Message: "no explosions", Severity: "error"}}
		}
		return nil
	}))
	note := func(ctx context.Context, q db.DBTX, id string) (string, error) {
		var note string
		err := q.QueryRow(ctx, "SELECT note FROM probe_notes WHERE workspace_id = $1", id).Scan(&note)
		if db.IsNotFound(err) {
			return "", nil
		}
		return note, err
	}
	p.Workspaces.Contribute(workspace.Extend(workspace.Contribution{
		Plugin: "probe",
		Spec: func(ctx context.Context, q db.DBTX, w workspace.Seen, spec *workerv1.WorkspaceSpec) error {
			n, err := note(ctx, q, w.ID)
			if n == "panic" {
				panic("the probe panicked")
			}
			spec.Labels["probe.idekube.io/note"] = n
			return err
		},
		Provision: func(_ context.Context, _ db.DBTX, _ workspace.Seen, p *workspace.Provisioning) error {
			p.Clone("probe", "probe", "https://git.invalid/probe", "")
			p.Fetch("probe-files", "files", "probe/files.tar.gz")
			return nil
		},
		Manages: func(ctx context.Context, q db.DBTX, ids []string) (map[string]workspace.Manager, error) {
			out := map[string]workspace.Manager{}
			for _, id := range ids {
				n, err := note(ctx, q, id)
				if err != nil {
					return nil, err
				}
				if n == "pinned" {
					out[id] = workspace.Manager{Kind: "probe", ID: id, Name: "pin"}
				}
			}
			return out, nil
		},
	}, workspace.Extension[probeAsk, probeAsk]{
		Key: "probe",
		Admit: func(_ context.Context, _ *db.Tx, a *workspace.Admission, asked *probeAsk) error {
			if asked != nil && asked.Note == "refuse" {
				return apierr.Conflict("probe_refused", "the probe refuses")
			}
			a.MemoryMB = 512
			return nil
		},
		Created: func(ctx context.Context, tx *db.Tx, w workspace.Seen, asked *probeAsk) error {
			if asked == nil {
				return nil
			}
			_, err := tx.Exec(ctx, "INSERT INTO probe_notes (workspace_id, note) VALUES ($1, $2)", w.ID, asked.Note)
			return err
		},
		Output: func(ctx context.Context, q db.DBTX, ids []string) (map[string]probeAsk, error) {
			out := map[string]probeAsk{}
			for _, id := range ids {
				n, err := note(ctx, q, id)
				if err != nil {
					return nil, err
				}
				if n != "" {
					out[id] = probeAsk{Note: n}
				}
			}
			return out, nil
		},
	}))

	migrations, err := fs.Sub(probeMigrations, "testdata/probe")
	if err != nil {
		panic(err)
	}
	hear := func(handler string) func(context.Context, events.Event) error {
		return func(ctx context.Context, e events.Event) error {
			_, err := d.Pool.Exec(ctx, `INSERT INTO probe_heard (handler, event_id, type, target)
				VALUES ($1, $2, $3, $4) ON CONFLICT DO NOTHING`, handler, e.ID, e.Type, e.Target)
			return err
		}
	}
	base := &module.Module{
		Name: "base", Plugin: &plugin.Info{Title: "Base"},
		Handlers: []events.Handler{{On: "workspace.stop", Run: hear("base")}},
	}
	probe := &module.Module{
		Name: "probe",
		Plugin: &plugin.Info{
			Title: "Probe", Requires: []string{"base"},
			Disable: func(ctx context.Context, tx *db.Tx) error {
				var held int
				if err := tx.QueryRow(ctx, "SELECT count(*) FROM probe_holds").Scan(&held); err != nil {
					return err
				}
				if held > 0 {
					return apierr.Conflict("probe_holds", "the probe still holds something")
				}
				return nil
			},
		},
		Public: module.Tells(func(context.Context, db.DBTX) (map[string]string, error) {
			return map[string]string{"hello": "world"}, nil
		}),
		Migrations: migrations,
		Routes: func(a *api.API) {
			api.Register(a, api.Operation(http.MethodGet, "/v1/probe", "get_probe", "probe"), api.Authenticated,
				func(context.Context, *api.Request, *struct{}) (*api.Body[map[string]bool], error) {
					return api.Reply(map[string]bool{"ok": true}), nil
				})
			a.HandleFunc("GET /v1/probe/raw", func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte("raw"))
			})
			a.HandleFunc("GET /v1/probe/panic", func(http.ResponseWriter, *http.Request) {
				panic("before a word")
			})
			a.HandleFunc("GET /v1/probe/panic-midway", func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte("half an answer"))
				w.(http.Flusher).Flush()
				panic("midway")
			})
		},
		Jobs: []jobs.Kind{{Name: "probe.tick", Manual: true, Run: func(context.Context, *jobs.Job) error { return nil }}},
		Handlers: []events.Handler{
			{On: "workspace.stop", Run: hear("probe")},
			{On: "workspace.running", Run: hear("probe")},
			{On: "workspace.failed", Run: hear("probe")},
		},
	}
	return []*module.Module{base, probe}
}

func (e *env) turn(name string, on bool) response {
	e.t.Helper()
	return e.PUT("/v1/plugins/"+name, e.admin(), map[string]any{"enabled": on})
}

func TestAPluginServesNothingWhileOff(t *testing.T) {
	e := setup(t)
	admin := e.admin()
	listed := e.GET("/v1/plugins", admin)
	expect(t, listed.status, http.StatusOK)
	probe := slices.IndexFunc(listed.body.([]any), func(p any) bool { return p.(map[string]any)["name"] == "probe" })
	expect(t, listed.get(probe, "active").(bool), false)
	expect(t, e.GET("/v1/probe", admin).get("code").(string), "plugin_disabled")
	expect(t, e.GET("/v1/probe/raw", admin).status, http.StatusNotFound)
	meta := e.GET("/v1/meta", nil)
	_, public := meta.body.(map[string]any)["probe"]
	expect(t, public, false)
	expect(t, slices.Contains(meta.get("plugins").([]any), any("probe")), false)

	expect(t, e.turn("probe", true).get("code").(string), "plugin_requires")
	expect(t, e.turn("base", true).get("active").(bool), true)
	turned := e.turn("probe", true)
	expect(t, turned.status, http.StatusOK, turned.body)
	expect(t, turned.get("active").(bool), true)
	expect(t, e.GET("/v1/probe", admin).get("ok").(bool), true)
	expect(t, e.GET("/v1/probe/raw", admin).status, http.StatusOK)
	meta = e.GET("/v1/meta", nil)
	expect(t, meta.get("probe", "hello").(string), "world")
	expect(t, slices.Contains(meta.get("plugins").([]any), any("probe")), true)
	expect(t, e.turn("base", false).get("code").(string), "plugin_required")

	// The generic settings API is held to the same rules.
	refused := e.PATCH("/v1/settings/plugins", admin, map[string]any{"base": false})
	expect(t, refused.get("code").(string), "plugin_required")
}

func TestAPluginMayRefuseToTurnOff(t *testing.T) {
	e := setup(t)
	e.turn("base", true)
	e.turn("probe", true)
	e.exec("INSERT INTO probe_holds DEFAULT VALUES")
	expect(t, e.turn("probe", false).get("code").(string), "probe_holds")
	expect(t, e.GET("/v1/probe", e.admin()).status, http.StatusOK)
	e.exec("DELETE FROM probe_holds")
	expect(t, e.turn("probe", false).get("active").(bool), false)
	expect(t, e.GET("/v1/probe", e.admin()).status, http.StatusNotFound)
}

func TestTheJobsOfAPluginRunOnlyWhileItIsOn(t *testing.T) {
	e := setup(t)
	admin := e.admin()
	tick := map[string]any{"kind": "probe.tick", "payload": map[string]any{}}
	expect(t, e.POST("/v1/jobs", admin, tick).get("code").(string), "plugin_disabled")
	e.turn("base", true)
	e.turn("probe", true)
	queued := e.POST("/v1/jobs", admin, tick)
	expect(t, queued.status, http.StatusCreated, queued.body)
	id := queued.get("id").(json.Number).String()
	// Turned off, it does not leave work behind to run when it is back,
	// nor what a replica that has not heard of it yet enqueues meanwhile.
	e.turn("probe", false)
	late := e.enqueue("probe.tick", map[string]any{}, jobs.Options{})
	expect(t, e.app.Jobs.Schedule(e.ctx), nil)
	expect(t, e.GET("/v1/jobs/"+id, admin).get("status").(string), "failed")
	expect(t, e.job(late).get("status").(string), "failed")
}

func TestAPluginKeepsItsOwnMigrations(t *testing.T) {
	e := setup(t)
	var version int64
	if err := e.app.Deps.Pool.QueryRow(e.ctx, "SELECT max(version_id) FROM goose_probe").Scan(&version); err != nil {
		t.Fatal(err)
	}
	expect(t, version, int64(1))
	e.exec("SELECT note FROM probe_notes")
}

func TestAPluginKeepsToItsOwnTables(t *testing.T) {
	e := setup(t)
	for name, sql := range map[string]string{
		"rogue":  "CREATE TABLE rogue_links (workspace_id varchar(16) REFERENCES workspaces (id));",
		"sprawl": "CREATE TABLE elsewhere (id int);",
	} {
		set := fstest.MapFS{"00001_x.sql": {Data: []byte("-- +goose Up\n" + sql + "\n")}}
		if err := migrations.Up(e.ctx, e.app.Deps.Pool, migrations.Set{Name: name, FS: set, Plugin: true}); err == nil {
			t.Errorf("%s was let through", name)
		}
	}
}

// work runs every due job, as the replicas would.
func (e *env) work() {
	e.t.Helper()
	for {
		claimed, err := e.app.Jobs.Claim(e.ctx, 50)
		if err != nil {
			e.t.Fatal(err)
		}
		if len(claimed) == 0 {
			return
		}
		for _, c := range claimed {
			if err := e.app.Jobs.Process(e.ctx, c); err != nil {
				e.t.Fatal(err)
			}
		}
	}
}

// heard lists what a handler heard, as type:target.
func (e *env) heard(handler string) []string {
	e.t.Helper()
	rows, err := e.app.Deps.Pool.Query(e.ctx,
		"SELECT type || ':' || target FROM probe_heard WHERE handler = $1 ORDER BY type", handler)
	if err != nil {
		e.t.Fatal(err)
	}
	heard, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		e.t.Fatal(err)
	}
	return heard
}

func TestEventsReachEveryHandlerOfAPluginThatIsOn(t *testing.T) {
	e := setup(t)
	alice := e.alice()
	quiet := e.workspace(alice, e.template(), nil)["id"].(string)
	e.reconcile()
	expect(t, e.POST("/v1/workspaces/"+quiet+"/stop", alice, nil).status, http.StatusOK)
	e.work()
	expect(t, len(e.heard("probe")), 0)

	e.turn("base", true)
	e.turn("probe", true)
	id := e.workspace(alice, e.template(), nil)["id"].(string)
	e.reconcile()
	e.POST("/v1/workspaces/"+id+"/stop", alice, nil)
	e.work()
	expect(t, strings.Join(e.heard("probe"), " "), "workspace.running:"+id+" workspace.stop:"+id)
	expect(t, strings.Join(e.heard("base"), " "), "workspace.stop:"+id)
}

func TestAWorkspaceThatKeepsFailingIsReportedOncePerStart(t *testing.T) {
	e := setup(t)
	e.turn("base", true)
	e.turn("probe", true)
	alice := e.alice()
	failing := &workerv1.Observation{Phase: workerv1.Phase_PHASE_FAILED, Message: "CrashLoopBackOff"}
	e.driver.set(failing, nil)
	id := e.workspace(alice, e.template(), nil)["id"].(string)
	for _, seen := range []*workerv1.Observation{failing, {Phase: workerv1.Phase_PHASE_PENDING}, failing} {
		e.driver.set(seen, nil)
		e.exec("UPDATE workspaces SET reconcile_at = now()")
		e.reconcile()
	}
	e.work()
	expect(t, strings.Join(e.heard("probe"), " "), "workspace.failed:"+id)

	// Started again, it may fail again.
	e.POST("/v1/workspaces/"+id+"/stop", alice, nil)
	e.driver.set(nil, nil)
	e.reconcile()
	e.driver.set(failing, nil)
	e.POST("/v1/workspaces/"+id+"/start", alice, nil)
	e.reconcile()
	e.work()
	expect(t, strings.Count(strings.Join(e.heard("probe"), " "), "workspace.failed"), 2)
}

func TestATemplateFieldOfAPluginIsCheckedWhileItIsOn(t *testing.T) {
	e := setup(t)
	alice := e.alice()
	source := map[string]any{"source": "name: x\nimage: nginx\nprobe:\n  greeting: boom\n"}
	problems := e.POST("/v1/template-language/check", alice, source).get("problems").([]any)
	expect(t, len(problems), 1, problems)
	expect(t, dig(problems, 0, "severity").(string), "warning")
	expect(t, len(e.GET("/v1/template-language", alice).get("extensions").([]any)), 0)

	e.turn("base", true)
	e.turn("probe", true)
	problems = e.POST("/v1/template-language/check", alice, source).get("problems").([]any)
	expect(t, len(problems), 1, problems)
	expect(t, dig(problems, 0, "path").(string), "probe.greeting")
	expect(t, dig(problems, 0, "line").(json.Number).String(), "4")
	expect(t, dig(problems, 0, "message").(string), "no explosions")
	source["source"] = "name: x\nimage: nginx\nprobe: {greeting: ''}\n"
	problems = e.POST("/v1/template-language/check", alice, source).get("problems").([]any)
	expect(t, dig(problems, 0, "path").(string), "probe.greeting", problems)
	expect(t, e.GET("/v1/template-language", alice).get("extensions", 0, "key").(string), "probe")
}

func TestAPluginTakesPartInWorkspaces(t *testing.T) {
	e := setup(t)
	alice := e.alice()
	template := e.template()
	asked := func(note string) map[string]any {
		return map[string]any{"extensions": map[string]any{"probe": map[string]any{"note": note}}}
	}
	refused := e.POST("/v1/workspaces", alice, map[string]any{"name": "w", "template_id": template, "extensions": map[string]any{"probe": map[string]any{}}})
	expect(t, refused.status, http.StatusUnprocessableEntity, refused.body)

	e.turn("base", true)
	e.turn("probe", true)
	// What is asked of a plugin is checked against what it takes.
	refused = e.POST("/v1/workspaces", alice, map[string]any{"name": "w", "template_id": template, "extensions": map[string]any{"probe": map[string]any{"note": 5}}})
	expect(t, refused.status, http.StatusUnprocessableEntity, refused.body)
	refused = e.POST("/v1/workspaces", alice, map[string]any{"name": "w", "template_id": template, "extensions": map[string]any{"probe": map[string]any{"note": "refuse"}}})
	expect(t, refused.get("code").(string), "probe_refused")
	created := e.workspace(alice, template, asked("pinned"))
	id := created["id"].(string)
	expect(t, dig(created, "extensions", "probe", "note").(string), "pinned")
	// What the plugin decided, whatever was asked.
	expect(t, fmt.Sprint(created["memory_mb"]), "512")
	e.reconcile()
	expect(t, e.driver.workspace(id).Labels["probe.idekube.io/note"], "pinned")
	cfg := e.sidecar(e.local, id)
	expect(t, len(cfg.Provision), 2)
	expect(t, cfg.Provision[0].GetGit().Url, "https://git.invalid/probe")
	listed := e.GET("/v1/workspaces", alice)
	expect(t, listed.get("items", 0, "extensions", "probe", "note").(string), "pinned")
	expect(t, e.POST("/v1/workspaces/"+id+"/stop", alice, nil).get("code").(string), "workspace_managed")
	expect(t, e.GET("/v1/workspaces/"+id, alice).get("managed", "kind").(string), "probe")

	// Off, the plugin has no say, and the sidecar asks again for what it serves.
	revision := cfg.Revision
	e.turn("probe", false)
	expect(t, e.sidecar(e.local, id).Revision > revision, true)
	expect(t, len(e.sidecar(e.local, id).Provision), 0)
	_, described := e.GET("/v1/workspaces/"+id, alice).get("extensions").(map[string]any)["probe"]
	expect(t, described, false)
	expect(t, e.POST("/v1/workspaces/"+id+"/stop", alice, nil).status, http.StatusOK)
}

// A panic fails the one request, job or row it happened in, never the
// replica, and a response already under way is cut short, not appended to.
func TestAPanicFailsOnlyWhatItHappenedIn(t *testing.T) {
	e := setup(t)
	expect(t, e.turn("base", true).status, http.StatusOK)
	expect(t, e.turn("probe", true).status, http.StatusOK)
	before := e.GET("/v1/probe/panic", nil)
	expect(t, before.status, http.StatusInternalServerError)
	expect(t, before.get("code").(string), "internal_error")
	req, _ := http.NewRequestWithContext(e.ctx, http.MethodGet, e.server.URL+"/v1/probe/panic-midway", nil)
	resp, err := e.client.Do(req)
	if err == nil {
		_, err = io.ReadAll(resp.Body)
		_ = resp.Body.Close()
	}
	if err == nil {
		t.Error("a response cut short by a panic read as whole")
	}

	admin := e.admin()
	id := e.workspace(admin, e.template(), map[string]any{"extensions": map[string]any{"probe": map[string]any{"note": "panic"}}})["id"].(string)
	e.reconcile()
	seen := e.GET("/v1/workspaces/"+id, admin)
	expect(t, seen.get("phase").(string), "starting")
	expect(t, seen.get("status_code").(string), "internal_error")
	expect(t, e.GET("/healthz", nil).status, http.StatusOK)
}

// A handler of an event nobody publishes, e.g. a misspelt one, would wait
// forever: assembly refuses it, and a plugin's events are named after it.
func TestAnEventNobodyPublishesIsRefused(t *testing.T) {
	assemble := func(extra *module.Module) error {
		var fleet *workers.Workers
		_, err := app.Assemble(config.Config{}, nil, nil, func(d *module.Deps) []*module.Module {
			return append(build(&fleet)(d), extra)
		})
		return err
	}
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

// A name that is no module of the build, e.g. a misspelt plugin's in a
// contribution, runs nothing rather than everything.
func TestANameThatIsNoModuleIsOff(t *testing.T) {
	e := setup(t)
	expect(t, e.app.Deps.Plugins.On("workspace"), true)
	expect(t, e.app.Deps.Plugins.On("probe"), false)
	expect(t, e.app.Deps.Plugins.On("prob"), false)
}
