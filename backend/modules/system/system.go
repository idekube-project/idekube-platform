// Package system serves what describes the installation: public metadata,
// runtime settings and the state of this replica.
package system

import (
	"cmp"
	"context"
	"maps"
	"net/http"
	"slices"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/audit"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/config"
	"github.com/idekube-project/idekube-platform/backend/core/guard"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/platform"
	"github.com/idekube-project/idekube-platform/backend/core/plugin"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
	"github.com/idekube-project/idekube-platform/backend/modules/auth"
	"github.com/idekube-project/idekube-platform/backend/modules/team"
	workers "github.com/idekube-project/idekube-platform/backend/modules/worker"
	"github.com/idekube-project/idekube-platform/backend/modules/workspace"
)

type LoginProvider struct {
	Name        string `json:"name"`
	DisplayName string `json:"display_name"`
}

type Meta struct {
	Version       string          `json:"version"`
	SiteName      string          `json:"site_name"`
	Announcement  string          `json:"announcement"`
	PasswordLogin bool            `json:"password_login"`
	Providers     []LoginProvider `json:"providers"`
	// Defaults and choices the forms offer.
	IdleTimeoutS  int32         `json:"idle_timeout_s"`
	VolumeClasses []VolumeClass `json:"volume_classes" doc:"The first is the default."`
	// Credits per unit of each quota dimension and hour.
	Prices map[string]float64 `json:"prices" doc:"Credits per unit of each quota dimension and hour."`
	// When password sign-in asks for a Cloudflare Turnstile challenge.
	Turnstile TurnstileOut `json:"turnstile" doc:"When password sign-in asks for a Cloudflare Turnstile challenge."`
	// Whether teams without credit cannot run compute.
	CreditEnforced bool `json:"credit_enforced" doc:"Whether teams without credit cannot run compute."`
	// The plugins that are on, with what each tells the UI.
	Plugins map[string]any `json:"plugins" doc:"The plugins that are on, with what each tells the UI."`
}

type PluginOut struct {
	Name        string   `json:"name"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Requires    []string `json:"requires"`
	// Turned on in the settings.
	Enabled bool `json:"enabled" doc:"Turned on in the settings."`
	// Turned on with every plugin it requires, so it runs.
	Active bool `json:"active" doc:"Turned on with every plugin it requires, so it runs."`
	// The settings sections it adds.
	Settings    []string `json:"settings" doc:"The settings sections it adds."`
	Permissions []string `json:"permissions"`
}

type PluginUpdate struct {
	Enabled bool `json:"enabled"`
}

type TurnstileOut struct {
	Mode    string `json:"mode" enum:"off,failures,always"`
	SiteKey string `json:"site_key"`
}

type VolumeClass struct {
	Name       string `json:"name"`
	Title      string `json:"title"`
	Expandable bool   `json:"expandable"`
}

type SettingsSection struct {
	Name  string `json:"name"`
	Title string `json:"title"`
	// JSON Schema of value.
	JSONSchema map[string]any `json:"json_schema" doc:"JSON Schema of value."`
	// Secrets are masked; send the mask back unchanged to keep a secret.
	Value   map[string]any `json:"value" doc:"Secrets are masked; send the mask back unchanged to keep a secret."`
	Problem string         `json:"problem,omitempty" required:"false" doc:"Why the stored or deployed settings do not validate; the section keeps its previous value meanwhile."`
}

func section(d settings.Description) SettingsSection {
	return SettingsSection{Name: d.Name, Title: d.Title, JSONSchema: d.Schema, Value: d.Value, Problem: d.Problem}
}

type SystemInfo struct {
	Version string `json:"version"`
	Replica string `json:"replica"`
}

func routes(d *module.Deps, teams *team.Teams, fleet *workers.Workers) func(*api.API) {
	return func(a *api.API) {
		op := func(method, path, id string) api.Op { return api.Operation(method, path, id, "system") }

		meta := op(http.MethodGet, "/v1/meta", "get_meta")
		meta.Description = "Everything the UI needs before anyone is signed in."
		api.Register(a, meta, api.Public, func(ctx context.Context, r *api.Request, _ *struct{}) (*api.Body[Meta], error) {
			authn, ws, challenge := auth.Section.Of(d.Settings), workspace.Section.Of(d.Settings), guard.Section.Of(d.Settings).Turnstile
			offered, err := fleet.Offered(ctx, r.Tx)
			if err != nil {
				return nil, err
			}
			classes := []VolumeClass{}
			for _, c := range offered.VolumeClasses {
				classes = append(classes, VolumeClass{Name: c.Name, Title: cmp.Or(c.Title, c.Name), Expandable: c.Expandable})
			}
			providers := make([]LoginProvider, len(authn.Providers))
			for i, p := range authn.Providers {
				providers[i] = LoginProvider{Name: p.Name, DisplayName: cmp.Or(p.DisplayName, p.Name)}
			}
			return api.Reply(Meta{
				Version: config.Version, SiteName: platform.Section.Of(d.Settings).SiteName,
				Announcement: platform.Section.Of(d.Settings).Announcement, PasswordLogin: authn.PasswordLogin,
				Providers:    providers,
				IdleTimeoutS: ws.IdleTimeoutS, VolumeClasses: classes,
				Prices: teams.PriceList(), CreditEnforced: team.BillingSection.Of(d.Settings).Enforce,
				Turnstile: TurnstileOut{Mode: challenge.Mode, SiteKey: challenge.SiteKey},
				Plugins:   public(d.Plugins),
			}), nil
		})

		api.Register(a, op(http.MethodGet, "/v1/plugins", "list_plugins"), api.Require("settings:read"),
			func(context.Context, *api.Request, *struct{}) (*api.Body[[]PluginOut], error) {
				names := d.Plugins.Names()
				out := make([]PluginOut, len(names))
				for i, name := range names {
					out[i] = pluginOut(d.Plugins, d.Plugins.Section.Of(d.Settings), name)
				}
				return api.Reply(out), nil
			})

		toggle := op(http.MethodPut, "/v1/plugins/{name}", "update_plugin")
		toggle.Description = "Turn a plugin on or off on every replica. A plugin turns on only with the plugins it requires; " +
			"it may refuse to turn off while it still manages something."
		api.Register(a, toggle, api.Require("settings:write"),
			func(ctx context.Context, r *api.Request, in *struct {
				Name string `path:"name"`
				Body PluginUpdate
			},
			) (*api.Body[PluginOut], error) {
				if _, ok := d.Plugins.Info(in.Name); !ok {
					return nil, apierr.NotFound("not_found", "no plugin named %s in this build", in.Name)
				}
				described, err := d.Settings.Update(ctx, r.Tx, d.Plugins.Section.Name(), settings.Doc{in.Name: in.Body.Enabled})
				if err != nil {
					return nil, err
				}
				action := "plugin.disable"
				if in.Body.Enabled {
					action = "plugin.enable"
				}
				if err := d.Audit.Record(ctx, r.Tx, r.Actor, action, in.Name, nil); err != nil {
					return nil, err
				}
				// The replicas, this one included, load the change once it commits.
				enabled := plugin.Enabled{}
				for name, on := range described.Value {
					enabled[name], _ = on.(bool)
				}
				return api.Reply(pluginOut(d.Plugins, enabled, in.Name)), nil
			})

		api.Register(a, op(http.MethodGet, "/v1/settings", "list_settings"), api.Require("settings:read"),
			func(context.Context, *api.Request, *struct{}) (*api.Body[[]SettingsSection], error) {
				described := d.Settings.Describe()
				sections := make([]SettingsSection, len(described))
				for i, s := range described {
					sections[i] = section(s)
				}
				return api.Reply(sections), nil
			})

		update := op(http.MethodPatch, "/v1/settings/{name}", "update_settings")
		update.Description = "Merge `patch` into the section's top-level fields. Takes effect on every replica without a restart."
		api.Register(a, update, api.Require("settings:write"),
			func(ctx context.Context, r *api.Request, in *struct {
				Name string `path:"name"`
				Body map[string]any
			},
			) (*api.Body[SettingsSection], error) {
				described, err := d.Settings.Update(ctx, r.Tx, in.Name, in.Body)
				if err != nil {
					return nil, err
				}
				fields := slices.Sorted(maps.Keys(in.Body))
				err = d.Audit.Record(ctx, r.Tx, r.Actor, "settings.update", in.Name, audit.Detail{"fields": fields})
				return api.Reply(section(described)), err
			})

		check := op(http.MethodPost, "/v1/object-storage/check", "check_object_storage")
		check.Description = "Reach the object store's bucket with the settings it has now."
		api.Register(a, check, api.Require("settings:read"),
			func(ctx context.Context, _ *api.Request, _ *struct{}) (*struct{}, error) {
				return nil, d.Objects.Check(ctx)
			})

		api.Register(a, op(http.MethodGet, "/v1/system", "get_system"), api.Require("settings:read"),
			func(context.Context, *api.Request, *struct{}) (*api.Body[SystemInfo], error) {
				return api.Reply(SystemInfo{Version: config.Version, Replica: d.Config.Replica}), nil
			})
	}
}

// public is what the plugins that are on tell the UI.
func public(plugins *plugin.Registry) map[string]any {
	out := map[string]any{}
	for _, name := range plugins.Names() {
		if !plugins.On(name) {
			continue
		}
		info, _ := plugins.Info(name)
		out[name] = map[string]any{}
		if info.Public != nil {
			out[name] = info.Public()
		}
	}
	return out
}

func pluginOut(plugins *plugin.Registry, enabled plugin.Enabled, name string) PluginOut {
	info, _ := plugins.Info(name)
	owned := plugins.Owns(name)
	return PluginOut{
		Name: name, Title: info.Title, Description: info.Description, Requires: nonNil(info.Requires),
		Enabled: enabled[name], Active: plugins.Runs(enabled, name),
		Settings: nonNil(owned.Settings), Permissions: nonNil(owned.Permissions),
	}
}

func nonNil(list []string) []string {
	if list == nil {
		return []string{}
	}
	return list
}

func New(d *module.Deps, teams *team.Teams, fleet *workers.Workers) *module.Module {
	return &module.Module{
		Name:     "system",
		Actions:  []string{"settings.update", "plugin.enable", "plugin.disable"},
		Routes:   routes(d, teams, fleet),
		Settings: []settings.Entry{platform.Section},
		Permissions: []authz.Permission{
			{Name: "settings:read", Description: "See the runtime settings and the state of the replicas."},
			{Name: "settings:write", Description: "Change the runtime settings; also allows signing in with a password when it is turned off."},
		},
		Grants: map[string][]string{"admin": {"settings:read"}, "operator": {"settings:read"}, "monitor": {"settings:read"}},
	}
}
