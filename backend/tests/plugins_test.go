package tests

import (
	"context"
	"embed"
	"encoding/json"
	"io/fs"
	"net/http"
	"testing"
	"testing/fstest"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/plugin"
	"github.com/idekube-project/idekube-platform/backend/migrations"
)

//go:embed testdata/probe/*.sql
var probeMigrations embed.FS

// probes are two plugins every test build includes, both off: probe builds
// on base, keeps a table and refuses to turn off while it holds anything.
func probes(*module.Deps) []*module.Module {
	migrations, err := fs.Sub(probeMigrations, "testdata/probe")
	if err != nil {
		panic(err)
	}
	base := &module.Module{Name: "base", Plugin: &plugin.Info{Title: "Base"}}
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
