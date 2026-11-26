package app

import (
	"context"
	"strings"
	"testing"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/config"
	"github.com/idekube-project/idekube-platform/backend/core/events"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/plugin"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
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
