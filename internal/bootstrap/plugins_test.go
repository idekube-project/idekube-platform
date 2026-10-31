package bootstrap

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/idekube-project/idekube-platform/internal/config"
	"github.com/idekube-project/idekube-platform/internal/core/plugin"
)

func source(t *testing.T, yaml string) *config.Source {
	t.Helper()
	path := filepath.Join(t.TempDir(), "idekube-platform.yaml")
	if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	return &config.Source{File: path, LookupEnv: func(string) (string, bool) { return "", false }, ReadFile: os.ReadFile}
}

func load(t *testing.T, yaml string) *config.PlatformConfig {
	t.Helper()
	loaded, err := config.Load(source(t, yaml))
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	return loaded
}

const keyProviderEntry = `
plugins:
  - name: file
    extensionPoint: crypto.keyprovider.v1
    mode: builtin
    required: true
    config:
      keyFile: /etc/idekube/kek/keys
`

// AC-PLG-004, AC-PLG-007: config validate and startup report invalid plugin entries by path and reason without
// constructing a plugin.
func TestValidatePlugins(t *testing.T) {
	tests := []struct {
		name    string
		yaml    string
		reasons []string
		want    []string
	}{
		{name: "valid", yaml: keyProviderEntry + "observability:\n  audit:\n    sinks:\n      - {name: out, type: stdout}\n"},
		{
			name:    "no KeyProvider",
			yaml:    "plugins: []\n",
			reasons: []string{plugin.ReasonCardinalityViolation},
			want:    []string{"crypto.keyprovider.v1 accepts exactly one enabled plugin, 0 configured"},
		},
		{
			name:    "missing required plugin setting",
			yaml:    "plugins:\n  - {name: file, extensionPoint: crypto.keyprovider.v1, mode: builtin, required: true}\n",
			reasons: []string{plugin.ReasonConfigInvalid},
			want:    []string{"plugins[0].config.keyFile: required"},
		},
		{
			name:    "schema violation",
			yaml:    "plugins:\n  - {name: file, extensionPoint: crypto.keyprovider.v1, mode: builtin, config: {keyFile: relative/keys}}\n",
			reasons: []string{plugin.ReasonConfigInvalid},
			want:    []string{"plugins[0].config.keyFile: "},
		},
		{
			name:    "unregistered builtin",
			yaml:    "plugins:\n  - {name: vault, extensionPoint: crypto.keyprovider.v1, mode: builtin, required: true}\n",
			reasons: []string{plugin.ReasonNotRegistered},
			want:    []string{`plugins[0].name: "vault"`},
		},
		{
			name:    "extension point not configured through plugins",
			yaml:    keyProviderEntry + "  - {name: stdout, extensionPoint: audit.sink.v1, mode: builtin}\n",
			reasons: []string{plugin.ReasonExtensionPointUnknown},
			want:    []string{`plugins[1].extensionPoint: "audit.sink.v1"`},
		},
		{
			name:    "audit sink setting",
			yaml:    keyProviderEntry + "observability:\n  audit:\n    sinks:\n      - {name: out, type: stdout, config: {format: xml}}\n",
			reasons: []string{plugin.ReasonConfigInvalid},
			want:    []string{"observability.audit.sinks[0].config.format: unknown key"},
		},
		{
			name:    "unregistered audit sink",
			yaml:    keyProviderEntry + "observability:\n  audit:\n    sinks:\n      - {name: siem, type: webhook}\n",
			reasons: []string{plugin.ReasonNotRegistered},
			want:    []string{`observability.audit.sinks[0].name: "siem" (type "webhook")`},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidatePlugins(load(t, tt.yaml))
			if tt.reasons == nil {
				if err != nil {
					t.Fatalf("ValidatePlugins = %v, want nil", err)
				}
				return
			}
			var pluginErr *PluginError
			if !errors.As(err, &pluginErr) {
				t.Fatalf("ValidatePlugins = %v, want *PluginError", err)
			}
			if got := pluginErr.Reasons(); !slices.Equal(got, tt.reasons) {
				t.Errorf("reasons = %v, want %v", got, tt.reasons)
			}
			for _, want := range append(tt.want, tt.reasons...) {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q lacks %q", err, want)
				}
			}
		})
	}
}

func TestPluginConfigsKeepThePositionAndEverySetting(t *testing.T) {
	loaded := load(t, `
plugins:
  - {name: file, extensionPoint: crypto.keyprovider.v1, mode: builtin, config: {keyFile: /k}}
  - name: ldap-corp
    type: ldap
    extensionPoint: identity.provider.v1
    mode: external
    enabled: false
    required: false
    timeout: 15s
    external:
      endpoint: ldap.example:9500
      tls: {caFile: /ca, certFile: /crt, keyFile: /key}
      startupTimeout: 30s
`)
	got, err := PluginConfigs(loaded.Plugins)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Index != 0 || got[1].Index != 1 || got[0].Path != "" {
		t.Fatalf("entries = %+v, want indices 0 and 1 without a path override", got)
	}
	if string(got[0].Config) != `{"keyFile":"/k"}` || got[0].Type != "file" || !got[0].Enabled {
		t.Errorf("entry 0 = %+v", got[0])
	}
	want := plugin.PluginConfig{
		Index: 1, Name: "ldap-corp", Type: "ldap", ExtensionPoint: "identity.provider.v1", Mode: plugin.PluginModeExternal,
		Timeout: 15 * time.Second, Config: json.RawMessage("null"),
		External: plugin.ExternalPluginConfig{
			Endpoint: "ldap.example:9500", StartupTimeout: 30 * time.Second,
			TLS: plugin.PluginTLSConfig{CAFile: "/ca", CertFile: "/crt", KeyFile: "/key"},
		},
	}
	if !equalEntries(got[1], want) {
		t.Errorf("entry 1 = %+v, want %+v", got[1], want)
	}
}

func equalEntries(a, b plugin.PluginConfig) bool {
	return a.Index == b.Index && a.Path == b.Path && a.Name == b.Name && a.Type == b.Type && a.ExtensionPoint == b.ExtensionPoint &&
		a.Mode == b.Mode && a.Enabled == b.Enabled && a.Required == b.Required && a.Timeout == b.Timeout &&
		slices.Equal(a.External.Command, b.External.Command) && a.External.Endpoint == b.External.Endpoint &&
		a.External.TLS == b.External.TLS && a.External.StartupTimeout == b.External.StartupTimeout && string(a.Config) == string(b.Config)
}

func TestAuditSinkEntriesAreRequiredWhenEnabledAndNamedBySinkPath(t *testing.T) {
	loaded := load(t, keyProviderEntry+"observability:\n  audit:\n    sinks:\n      - {name: a, type: stdout}\n      - {name: b, type: stdout, enabled: false}\n")
	got, err := AuditSinkConfigs(loaded.Observability.Audit.Sinks)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Path != "observability.audit.sinks[0]" || got[1].Path != "observability.audit.sinks[1]" {
		t.Fatalf("entries = %+v, want sink paths", got)
	}
	if !got[0].Required || got[1].Required || got[1].Enabled || got[0].ExtensionPoint != "audit.sink.v1" || got[0].Mode != plugin.PluginModeBuiltin {
		t.Fatalf("entries = %+v, want builtin audit.sink.v1 entries required exactly when enabled", got)
	}
}
