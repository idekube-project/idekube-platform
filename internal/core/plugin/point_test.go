package plugin_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"reflect"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"go.opentelemetry.io/otel/trace/noop"

	"github.com/idekube-project/idekube-platform/internal/core/plugin"
	"github.com/idekube-project/idekube-platform/internal/core/plugin/plugintest"
	fakev1 "github.com/idekube-project/idekube-platform/internal/core/plugin/plugintest/gen/idekube/plugin/fake/v1"
	"github.com/idekube-project/idekube-platform/internal/core/plugin/plugintest/gen/idekube/plugin/fake/v1/fakev1plugin"
)

// AC-PLG-007: a duplicate Register and a Register after Build fail, and so does a second Build.
func TestRegisterRejectsDuplicatesAndSealedPoint(t *testing.T) {
	h := newHarness(t)
	point := h.point(fakev1plugin.FakePluginPointSpec())
	if err := point.Register(h.builtin()); err != nil {
		t.Fatal(err)
	}
	err := point.Register(h.builtin())
	if !errors.Is(err, plugin.ErrDuplicatePlugin) || plugin.Reason(err) != plugin.ReasonDuplicate {
		t.Fatalf("duplicate Register = %v (reason %q), want ErrDuplicatePlugin", err, plugin.Reason(err))
	}
	if err := point.Build(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	other := h.builtin()
	other.Name = "other"
	err = point.Register(other)
	if !errors.Is(err, plugin.ErrPointSealed) || plugin.Reason(err) != plugin.ReasonPointSealed {
		t.Fatalf("Register after Build = %v (reason %q), want ErrPointSealed", err, plugin.Reason(err))
	}
	if err := point.Build(context.Background(), nil); !errors.Is(err, plugin.ErrPointSealed) {
		t.Fatalf("second Build = %v, want ErrPointSealed", err)
	}
}

func TestRegisterRejectsIncompleteBuiltins(t *testing.T) {
	h := newHarness(t)
	tests := map[string]func(*plugin.Builtin[fakev1.FakePluginServer]){
		"no name":        func(b *plugin.Builtin[fakev1.FakePluginServer]) { b.Name = "" },
		"no constructor": func(b *plugin.Builtin[fakev1.FakePluginServer]) { b.New = nil },
		"no schema":      func(b *plugin.Builtin[fakev1.FakePluginServer]) { b.ConfigSchema = nil },
		"broken schema":  func(b *plugin.Builtin[fakev1.FakePluginServer]) { b.ConfigSchema = []byte(`{"type": 7}`) },
		"remote $ref": func(b *plugin.Builtin[fakev1.FakePluginServer]) {
			b.ConfigSchema = []byte(`{"$ref": "https://example.com/s.json"}`)
		},
	}
	for name, mutate := range tests {
		t.Run(name, func(t *testing.T) {
			builtin := h.builtin()
			mutate(&builtin)
			if err := h.point(fakev1plugin.FakePluginPointSpec()).Register(builtin); err == nil {
				t.Fatal("Register accepted an incomplete builtin")
			}
		})
	}
}

// AC-PLG-007: enabling a builtin that this process did not register fails the build and names plugins[i].name.
func TestBuildRejectsUnregisteredBuiltin(t *testing.T) {
	h := newHarness(t)
	point := h.point(fakev1plugin.FakePluginPointSpec())
	if err := point.Register(h.builtin()); err != nil {
		t.Fatal(err)
	}
	ldap := fakeEntry(2, "ldap-corp")
	ldap.Type = "ldap"
	err := point.Build(context.Background(), []plugin.PluginConfig{fakeEntry(1, plugintest.Name), ldap})
	if !errors.Is(err, plugin.ErrNotRegistered) || plugin.Reason(err) != plugin.ReasonNotRegistered {
		t.Fatalf("Build = %v (reason %q), want ErrNotRegistered", err, plugin.Reason(err))
	}
	if !strings.Contains(err.Error(), "plugins[2].name") || !strings.Contains(err.Error(), `"ldap-corp"`) {
		t.Fatalf("error %q does not name plugins[2].name and the plugin", err)
	}
	if _, err := point.Get(plugintest.Name); !errors.Is(err, plugin.ErrPluginNotFound) {
		t.Fatalf("a failed Build left instances behind: %v", err)
	}
}

// AC-PLG-004: configuration that violates the plugin's schema fails the build with plugins[i].config.<path>.
func TestBuildReportsConfigSchemaViolationsByPath(t *testing.T) {
	tests := []struct {
		name   string
		config string
		want   []string
	}{
		{"missing required key", `{}`, []string{"plugins[3].config.endpoint: required"}},
		{"absent config", ``, []string{"plugins[3].config.endpoint: required"}},
		{"unknown key", `{"endpoint": "e", "storageClass": "x"}`, []string{"plugins[3].config.storageClass: unknown key"}},
		{"nested wrong type", `{"endpoint": "e", "tls": {"caFile": 7}}`, []string{"plugins[3].config.tls.caFile: "}},
		{"array item", `{"endpoint": "e", "headers": [{"name": "a"}, {"token": "t"}]}`, []string{"plugins[3].config.headers[1].name: required"}},
		{"several problems", `{"tls": {"bogus": true}}`, []string{"plugins[3].config.endpoint: required", "plugins[3].config.tls.bogus: unknown key"}},
		{"not json", `{`, []string{"plugins[3].config: not valid JSON"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t)
			point := h.point(fakev1plugin.FakePluginPointSpec())
			if err := point.Register(h.builtin()); err != nil {
				t.Fatal(err)
			}
			entry := fakeEntry(3, plugintest.Name)
			entry.Config = json.RawMessage(tt.config)
			err := point.Build(context.Background(), []plugin.PluginConfig{entry})
			if !errors.Is(err, plugin.ErrConfigInvalid) || plugin.Reason(err) != plugin.ReasonConfigInvalid {
				t.Fatalf("Build = %v, want ErrConfigInvalid", err)
			}
			for _, want := range tt.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q does not contain %q", err, want)
				}
			}
			if h.fake.Config() != nil {
				t.Error("New ran despite an invalid configuration")
			}
		})
	}
}

func TestSchemaViolationOfSecretDoesNotPrintTheValue(t *testing.T) {
	h := newHarness(t)
	point := h.point(fakev1plugin.FakePluginPointSpec())
	if err := point.Register(h.builtin()); err != nil {
		t.Fatal(err)
	}
	entry := fakeEntry(0, plugintest.Name)
	entry.Config = json.RawMessage(`{"endpoint": "e", "password": "hunter2 with spaces"}`)
	err := point.Build(context.Background(), []plugin.PluginConfig{entry})
	if !errors.Is(err, plugin.ErrConfigInvalid) || !strings.Contains(err.Error(), "plugins[0].config.password: ") {
		t.Fatalf("Build = %v, want a problem at plugins[0].config.password", err)
	}
	if strings.Contains(err.Error(), "hunter2") {
		t.Fatalf("error %q leaks the secret value", err)
	}
}

// Secret properties never reach the builtin constructor, wherever the schema marks them.
func TestBuildStripsSecretPropertiesBeforeNew(t *testing.T) {
	h := newHarness(t)
	point := h.point(fakev1plugin.FakePluginPointSpec())
	if err := point.Register(h.builtin()); err != nil {
		t.Fatal(err)
	}
	entry := fakeEntry(0, plugintest.Name)
	entry.Config = json.RawMessage(`{
		"endpoint": "fake.example",
		"password": "p4ss",
		"tls": {"caFile": "/ca.pem", "keyPassphrase": "k3y"},
		"headers": [{"name": "a", "token": "t0k3n"}, {"name": "b"}]
	}`)
	if err := point.Build(context.Background(), []plugin.PluginConfig{entry}); err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(h.fake.Config(), &got); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"endpoint": "fake.example",
		"tls":      map[string]any{"caFile": "/ca.pem"},
		"headers":  []any{map[string]any{"name": "a"}, map[string]any{"name": "b"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("New received %v, want %v", got, want)
	}
}

// INV-OBS-007: a selector's explicit secret marker applies even when the selector does not match.
func TestBuildStripsIfSelectorSecretsBeforeNew(t *testing.T) {
	for _, branch := range []string{"then", "else"} {
		t.Run(branch, func(t *testing.T) {
			h := newHarness(t)
			point := h.point(fakev1plugin.FakePluginPointSpec())
			builtin := h.builtin()
			builtin.ConfigSchema = []byte(`{"if":{"properties":{"token":{"const":"selector-secret","x-idekube-secret":true}}},"then":{"properties":{"choice":{"const":"then"}}},"else":{"properties":{"choice":{"const":"else"}}}}`)
			if err := point.Register(builtin); err != nil {
				t.Fatal(err)
			}
			token := "selector-secret"
			if branch == "else" {
				token = "unmatched-secret"
			}
			entry := fakeEntry(0, plugintest.Name)
			config, err := json.Marshal(map[string]string{"token": token, "choice": branch})
			if err != nil {
				t.Fatal(err)
			}
			entry.Config = config
			if err := point.Build(context.Background(), []plugin.PluginConfig{entry}); err != nil {
				t.Fatal(err)
			}
			var got map[string]any
			if err := json.Unmarshal(h.fake.Config(), &got); err != nil {
				t.Fatal(err)
			}
			if want := map[string]any{"choice": branch}; !reflect.DeepEqual(got, want) {
				t.Fatalf("New received %v, want %v", got, want)
			}
		})
	}
}

func TestBuildValidatesEntries(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*plugin.PluginConfig)
		is     error
		want   string
	}{
		{"other extension point", func(c *plugin.PluginConfig) { c.ExtensionPoint = "scm.provider.v1" }, plugin.ErrConfigInvalid, "plugins[0].extensionPoint"},
		{"unknown mode", func(c *plugin.PluginConfig) { c.Mode = "sidecar" }, plugin.ErrConfigInvalid, "plugins[0].mode"},
		{"required but disabled", func(c *plugin.PluginConfig) { c.Required, c.Enabled = true, false }, plugin.ErrConfigInvalid, "plugins[0].enabled"},
		{"negative timeout", func(c *plugin.PluginConfig) { c.Timeout = -1 }, plugin.ErrConfigInvalid, "plugins[0].timeout"},
		{"external mode", func(c *plugin.PluginConfig) { c.Mode = plugin.PluginModeExternal }, plugin.ErrPluginUnavailable, "plugins[0].mode"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t)
			point := h.point(fakev1plugin.FakePluginPointSpec())
			if err := point.Register(h.builtin()); err != nil {
				t.Fatal(err)
			}
			entry := fakeEntry(0, plugintest.Name)
			tt.mutate(&entry)
			err := point.Build(context.Background(), []plugin.PluginConfig{entry})
			if !errors.Is(err, tt.is) || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("Build = %v, want %v naming %s", err, tt.is, tt.want)
			}
		})
	}
}

// AC-PLG-004, AC-PLG-007: Validate reports what Build would, without constructing a plugin or sealing the point.
func TestValidateChecksLikeBuildWithoutConstructing(t *testing.T) {
	h := newHarness(t)
	point := h.point(fakev1plugin.FakePluginPointSpec())
	if err := point.Register(h.builtin()); err != nil {
		t.Fatal(err)
	}
	invalid := fakeEntry(0, plugintest.Name)
	invalid.Config = json.RawMessage(`{}`)
	unregistered := fakeEntry(1, "ldap-corp")
	unregistered.Type = "ldap"
	elsewhere := fakeEntry(0, plugintest.Name)
	elsewhere.Path = "observability.audit.sinks[2]"
	elsewhere.Config = json.RawMessage(`{"endpoint": "e", "bogus": true}`)
	tests := []struct {
		name    string
		entries []plugin.PluginConfig
		is      error
		want    string
	}{
		{"schema violation", []plugin.PluginConfig{invalid}, plugin.ErrConfigInvalid, "plugins[0].config.endpoint: required"},
		{"unregistered builtin", []plugin.PluginConfig{unregistered}, plugin.ErrNotRegistered, "plugins[1].name"},
		{"entry path overrides plugins[i]", []plugin.PluginConfig{elsewhere}, plugin.ErrConfigInvalid, "observability.audit.sinks[2].config.bogus: unknown key"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := point.Validate(tt.entries)
			if !errors.Is(err, tt.is) || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("Validate = %v, want %v naming %s", err, tt.is, tt.want)
			}
		})
	}
	if err := point.Validate([]plugin.PluginConfig{fakeEntry(0, plugintest.Name)}); err != nil {
		t.Fatalf("Validate(valid) = %v", err)
	}
	if h.fake.Config() != nil {
		t.Fatal("Validate constructed a plugin")
	}
	if err := point.Build(context.Background(), []plugin.PluginConfig{fakeEntry(0, plugintest.Name)}); err != nil {
		t.Fatalf("Build after Validate = %v, want the point still open", err)
	}
}

func TestBuildRejectsDuplicateNamesAndSkipsDisabledEntries(t *testing.T) {
	h := newHarness(t)
	point := h.point(fakev1plugin.FakePluginPointSpec())
	if err := point.Register(h.builtin()); err != nil {
		t.Fatal(err)
	}
	err := point.Build(context.Background(), []plugin.PluginConfig{fakeEntry(0, "a"), fakeEntry(1, "a")})
	if !errors.Is(err, plugin.ErrConfigInvalid) || !strings.Contains(err.Error(), "plugins[1].name") {
		t.Fatalf("Build = %v, want a duplicate name at plugins[1].name", err)
	}

	h = newHarness(t)
	point = h.point(fakev1plugin.FakePluginPointSpec())
	if err := point.Register(h.builtin()); err != nil {
		t.Fatal(err)
	}
	disabled := fakeEntry(1, "off")
	disabled.Enabled = false
	disabled.Config = json.RawMessage(`{"not": "validated"}`)
	if err := point.Build(context.Background(), []plugin.PluginConfig{fakeEntry(0, "on"), disabled}); err != nil {
		t.Fatal(err)
	}
	if got := point.All(); len(got) != 1 || got["on"] == nil {
		t.Fatalf("All() = %v, want only the enabled plugin", got)
	}
	if _, err := point.Get("off"); !errors.Is(err, plugin.ErrPluginNotFound) {
		t.Fatalf("Get(disabled) = %v, want ErrPluginNotFound", err)
	}
}

func TestCardinalityOneNeedsExactlyOneEnabledPlugin(t *testing.T) {
	spec := fakev1plugin.FakePluginPointSpec()
	spec.Cardinality = plugin.CardinalityOne
	for _, enabled := range []int{0, 2} {
		h := newHarness(t)
		point := h.point(spec)
		if err := point.Register(h.builtin()); err != nil {
			t.Fatal(err)
		}
		var entries []plugin.PluginConfig
		for i := range enabled {
			entries = append(entries, fakeEntry(i, string(rune('a'+i))))
		}
		err := point.Build(context.Background(), entries)
		if !errors.Is(err, plugin.ErrCardinality) || plugin.Reason(err) != plugin.ReasonCardinalityViolation {
			t.Fatalf("Build with %d enabled = %v, want ErrCardinality", enabled, err)
		}
	}

	h := newHarness(t)
	point := h.point(spec)
	if err := point.Register(h.builtin()); err != nil {
		t.Fatal(err)
	}
	if err := point.Build(context.Background(), []plugin.PluginConfig{fakeEntry(0, "only")}); err != nil {
		t.Fatal(err)
	}
	client, err := point.One()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Describe(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
}

func TestConstructorFailureFailsRequiredAndDegradesOptionalPlugins(t *testing.T) {
	boom := errors.New("boom")
	failing := func(h *harness) plugin.Builtin[fakev1.FakePluginServer] {
		builtin := h.builtin()
		builtin.New = func(context.Context, json.RawMessage) (fakev1.FakePluginServer, error) { return nil, boom }
		return builtin
	}

	h := newHarness(t)
	point := h.point(fakev1plugin.FakePluginPointSpec())
	if err := point.Register(failing(h)); err != nil {
		t.Fatal(err)
	}
	required := fakeEntry(4, plugintest.Name)
	required.Required = true
	if err := point.Build(context.Background(), []plugin.PluginConfig{required}); !errors.Is(err, boom) || !strings.Contains(err.Error(), "plugins[4]") {
		t.Fatalf("Build with a failing required plugin = %v, want boom at plugins[4]", err)
	}

	h = newHarness(t)
	point = h.point(fakev1plugin.FakePluginPointSpec())
	if err := point.Register(failing(h)); err != nil {
		t.Fatal(err)
	}
	if err := point.Build(context.Background(), []plugin.PluginConfig{fakeEntry(0, plugintest.Name)}); err != nil {
		t.Fatalf("Build with a failing optional plugin = %v, want success", err)
	}
	if _, err := point.Get(plugintest.Name); !errors.Is(err, plugin.ErrPluginUnavailable) || !errors.Is(err, boom) {
		t.Fatalf("Get = %v, want ErrPluginUnavailable caused by boom", err)
	}
	if len(point.All()) != 0 {
		t.Fatal("All() lists an unavailable plugin")
	}
	if got := h.gauge(t, "idekube_plugin_health"); got != 0 {
		t.Fatalf("health = %v, want 0", got)
	}
}

func TestNewInvokerFactoryValidatesItsInputs(t *testing.T) {
	logger := slog.New(slog.DiscardHandler)
	tracer := noop.NewTracerProvider()
	bad := []plugin.InvokerOptions{
		{BreakerFailureThreshold: 0, BreakerOpenDuration: 1, ReadRetries: 0, IdleTimeoutMultiplier: 1},
		{BreakerFailureThreshold: 1, BreakerOpenDuration: 0, ReadRetries: 0, IdleTimeoutMultiplier: 1},
		{BreakerFailureThreshold: 1, BreakerOpenDuration: 1, ReadRetries: -1, IdleTimeoutMultiplier: 1},
		{BreakerFailureThreshold: 1, BreakerOpenDuration: 1, ReadRetries: 0, IdleTimeoutMultiplier: 0},
	}
	for _, options := range bad {
		if _, err := plugin.NewInvokerFactory(prometheus.NewRegistry(), tracer, logger, options); err == nil {
			t.Errorf("NewInvokerFactory accepted %+v", options)
		}
	}
	if _, err := plugin.NewInvokerFactory(nil, tracer, logger, plugin.DefaultInvokerOptions()); err == nil {
		t.Error("NewInvokerFactory accepted a nil registerer")
	}
	registry := prometheus.NewRegistry()
	for range 2 {
		if _, err := plugin.NewInvokerFactory(registry, tracer, logger, plugin.DefaultInvokerOptions()); err != nil {
			t.Fatalf("a second factory on one registry: %v", err)
		}
	}
}
