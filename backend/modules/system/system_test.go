package system

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/plugin"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
)

func TestSettingsAndPluginUpdatesRejectImpersonation(t *testing.T) {
	st := settings.NewStore(nil, "")
	plugins := plugin.New(st)
	plugins.Declare("demo", plugin.Info{Title: "Demo"}, plugin.Owned{})
	if err := st.Register(plugins.Section); err != nil {
		t.Fatal(err)
	}
	d := &module.Deps{Settings: st, Plugins: plugins}
	m := New(d)
	for _, s := range m.Settings {
		if err := st.Register(s); err != nil {
			t.Fatal(err)
		}
	}

	a := api.New(nil, st, apierr.NewErrors(), "test")
	a.Authenticate(func(_ context.Context, _ db.DBTX, token string) (*authz.Principal, error) {
		p := authz.NewPrincipal(uuid.New(), "admin", []string{authz.SuperAdmin}, nil)
		if token == "impersonated" {
			p.Impersonator = &authz.Impersonator{ID: uuid.New(), Username: "operator"}
		}
		return p, nil
	})
	m.Routes(a)

	for _, tc := range []struct {
		name, method, path string
		body               map[string]any
	}{
		{"update_settings", http.MethodPatch, "/v1/settings/platform", map[string]any{"site_name": "Pwned"}},
		{"update_plugin", http.MethodPut, "/v1/plugins/demo", map[string]any{"enabled": true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, _ := json.Marshal(tc.body)
			req := httptest.NewRequestWithContext(t.Context(), tc.method, tc.path, bytes.NewReader(raw))
			req.Header.Set("Authorization", "Bearer impersonated")
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			a.Mux.ServeHTTP(rec, req)
			if rec.Code != http.StatusForbidden {
				t.Fatalf("status = %d, want 403 (body=%s)", rec.Code, rec.Body.String())
			}
			var errResp struct {
				Code string `json:"code"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &errResp); err != nil {
				t.Fatal(err)
			}
			if errResp.Code != "impersonating" {
				t.Fatalf("code = %q, want impersonating", errResp.Code)
			}
		})
	}
}
