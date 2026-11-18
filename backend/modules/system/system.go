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
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/config"
	"github.com/idekube-project/idekube-platform/backend/core/guard"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/platform"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
	"github.com/idekube-project/idekube-platform/backend/modules/audit"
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
	Value map[string]any `json:"value" doc:"Secrets are masked; send the mask back unchanged to keep a secret."`
}

func section(d settings.Description) SettingsSection {
	return SettingsSection{Name: d.Name, Title: d.Title, JSONSchema: d.Schema, Value: d.Value}
}

type SystemInfo struct {
	Version string `json:"version"`
	Replica string `json:"replica"`
}

func routes(d *module.Deps) func(*api.API) {
	return func(a *api.API) {
		op := func(method, path, id string) api.Op { return api.Operation(method, path, id, "system") }

		meta := op(http.MethodGet, "/v1/meta", "get_meta")
		meta.Description = "Everything the UI needs before anyone is signed in."
		api.Register(a, meta, api.Public, func(ctx context.Context, r *api.Request, _ *struct{}) (*api.Body[Meta], error) {
			authn, ws, challenge := auth.Section.Get(), workspace.Section.Get(), guard.Section.Get().Turnstile
			offered, err := workers.Offered(ctx, r.Tx)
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
				Version: config.Version, SiteName: platform.Section.Get().SiteName,
				Announcement: platform.Section.Get().Announcement, PasswordLogin: authn.PasswordLogin,
				Providers:    providers,
				IdleTimeoutS: ws.IdleTimeoutS, VolumeClasses: classes,
				Prices: team.PriceList(), CreditEnforced: team.BillingSection.Get().Enforce,
				Turnstile: TurnstileOut{Mode: challenge.Mode, SiteKey: challenge.SiteKey},
			}), nil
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
				err = audit.Record(ctx, r.Tx, r.Actor, "settings.update", in.Name, audit.Detail{"fields": fields})
				return api.Reply(section(described)), err
			})

		api.Register(a, op(http.MethodGet, "/v1/system", "get_system"), api.Require("settings:read"),
			func(context.Context, *api.Request, *struct{}) (*api.Body[SystemInfo], error) {
				return api.Reply(SystemInfo{Version: config.Version, Replica: d.Config.Replica}), nil
			})
	}
}

func New(d *module.Deps) *module.Module {
	return &module.Module{
		Name:     "system",
		Routes:   routes(d),
		Settings: []settings.Entry{platform.Section},
		Permissions: []authz.Permission{
			{Name: "settings:read", Description: "See the runtime settings and the state of the replicas."},
			{Name: "settings:write", Description: "Change the runtime settings; also allows signing in with a password when it is turned off."},
		},
		Grants: map[string][]string{"admin": {"settings:read"}, "operator": {"settings:read"}, "monitor": {"settings:read"}},
	}
}
