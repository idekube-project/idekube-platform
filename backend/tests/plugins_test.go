package tests

import (
	"context"
	"embed"
	"encoding/json"
	"io/fs"
	"net/http"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/jackc/pgx/v5"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/events"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/plugin"
	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/migrations"
)

//go:embed testdata/probe/*.sql
var probeMigrations embed.FS

// probes are two plugins every test build includes, both off: probe builds
// on base, keeps a table and refuses to turn off while it holds anything.
func probes(d *module.Deps) []*module.Module {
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
			Public: func() any { return map[string]string{"hello": "world"} },
		},
		Migrations: migrations,
		Routes: func(a *api.API) {
			api.Register(a, api.Operation(http.MethodGet, "/v1/probe", "get_probe", "probe"), api.Authenticated,
				func(context.Context, *api.Request, *struct{}) (*api.Body[map[string]bool], error) {
					return api.Reply(map[string]bool{"ok": true}), nil
				})
			a.HandleFunc("GET /v1/probe/raw", func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte("raw"))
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
	expect(t, listed.get(1, "name").(string), "probe")
	expect(t, listed.get(1, "active").(bool), false)
	expect(t, e.GET("/v1/probe", admin).get("code").(string), "plugin_disabled")
	expect(t, e.GET("/v1/probe/raw", admin).status, http.StatusNotFound)
	_, public := e.GET("/v1/meta", nil).get("plugins").(map[string]any)["probe"]
	expect(t, public, false)

	expect(t, e.turn("probe", true).get("code").(string), "plugin_requires")
	expect(t, e.turn("base", true).get("active").(bool), true)
	turned := e.turn("probe", true)
	expect(t, turned.status, http.StatusOK, turned.body)
	expect(t, turned.get("active").(bool), true)
	expect(t, e.GET("/v1/probe", admin).get("ok").(bool), true)
	expect(t, e.GET("/v1/probe/raw", admin).status, http.StatusOK)
	expect(t, e.GET("/v1/meta", nil).get("plugins", "probe", "hello").(string), "world")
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
	// Turned off, it does not leave work behind to run when it is back.
	e.turn("probe", false)
	expect(t, e.GET("/v1/jobs/"+id, admin).get("status").(string), "failed")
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
		if err := migrations.Up(e.ctx, e.app.Deps.Pool, migrations.Plugin{Name: name, FS: set}); err == nil {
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
	e.POST("/v1/workspaces/"+quiet+"/stop", alice, nil)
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
