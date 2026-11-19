package app

import (
	"context"
	"net/http"
	"reflect"

	"github.com/danielgtaylor/huma/v2"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/config"
)

// Meta is everything the UI needs before anyone is signed in: the version,
// the plugins that are on, and what each module that runs tells, under its
// name.
type Meta map[string]any

func (Meta) Schema(huma.Registry) *huma.Schema { return api.Ref("Meta") }

// meta serves what the modules tell the UI; a plugin's part only while it is on.
func (app *App) meta() {
	plugins := app.Deps.Plugins
	parts := map[string]reflect.Type{"version": reflect.TypeFor[string](), "plugins": reflect.TypeFor[[]string]()}
	required := []string{"version", "plugins"}
	for _, m := range app.Modules {
		if m.Public == nil {
			continue
		}
		parts[m.Name] = m.Public.Type
		if m.Plugin == nil {
			required = append(required, m.Name)
		}
	}
	app.API.Object("Meta", "Everything the UI needs before anyone is signed in.", parts, required...)
	op := api.Operation(http.MethodGet, "/v1/meta", "get_meta", "system")
	op.Description = "Everything the UI needs before anyone is signed in: what each module that runs tells, under its name."
	api.Register(app.API, op, api.Public, func(ctx context.Context, r *api.Request, _ *struct{}) (*api.Body[Meta], error) {
		on := []string{}
		for _, name := range plugins.Names() {
			if plugins.On(name) {
				on = append(on, name)
			}
		}
		out := Meta{"version": config.Version, "plugins": on}
		for _, m := range app.Modules {
			if m.Public == nil || !plugins.On(m.Name) {
				continue
			}
			part, err := m.Public.Get(ctx, r.Tx)
			if err != nil {
				return nil, err
			}
			out[m.Name] = part
		}
		return api.Reply(out), nil
	})
}
