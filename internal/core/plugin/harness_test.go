package plugin_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/idekube-project/idekube-platform/internal/core/plugin"
	"github.com/idekube-project/idekube-platform/internal/core/plugin/plugintest"
	fakev1 "github.com/idekube-project/idekube-platform/internal/core/plugin/plugintest/gen/idekube/plugin/fake/v1"
	"github.com/idekube-project/idekube-platform/internal/core/plugin/plugintest/gen/idekube/plugin/fake/v1/fakev1plugin"
)

// keepalive matches the keepalive_interval that fake.proto declares for AcquireLeadership.
const keepalive = 50 * time.Millisecond

type fakePoint = plugin.Point[fakev1.FakePluginServer, fakev1.FakePluginClient]

type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

type harness struct {
	fake     *plugintest.FakeServer
	registry *prometheus.Registry
	clock    *clock
	invokers plugin.InvokerFactory
}

type harnessOption func(*harnessConfig)

type harnessConfig struct {
	options        plugin.InvokerOptions
	tracerProvider trace.TracerProvider
}

func withOptions(mutate func(*plugin.InvokerOptions)) harnessOption {
	return func(config *harnessConfig) { mutate(&config.options) }
}

func withTracerProvider(provider trace.TracerProvider) harnessOption {
	return func(config *harnessConfig) { config.tracerProvider = provider }
}

func newHarness(t *testing.T, opts ...harnessOption) *harness {
	t.Helper()
	config := harnessConfig{options: plugin.DefaultInvokerOptions(), tracerProvider: noop.NewTracerProvider()}
	for _, opt := range opts {
		opt(&config)
	}
	h := &harness{
		fake:     plugintest.NewFakeServer(keepalive),
		registry: prometheus.NewRegistry(),
		clock:    &clock{now: time.Unix(1_700_000_000, 0)},
	}
	invokers, err := plugin.NewInvokerFactoryAt(h.registry, config.tracerProvider, slog.New(slog.DiscardHandler), config.options, h.clock.Now)
	if err != nil {
		t.Fatal(err)
	}
	h.invokers = invokers
	t.Cleanup(h.fake.Unblock)
	return h
}

func (h *harness) point(spec plugin.ExtensionPointSpec) *fakePoint {
	return plugin.NewPoint(spec, fakev1plugin.NewFakePluginBinding(), h.invokers)
}

func (h *harness) builtin() plugin.Builtin[fakev1.FakePluginServer] {
	return plugin.Builtin[fakev1.FakePluginServer]{Name: plugintest.Name, ConfigSchema: plugintest.ConfigSchema(), New: h.fake.New}
}

// client builds a MANY point with the fake as its only plugin and returns the decorated client.
func (h *harness) client(t *testing.T, timeout time.Duration) fakev1.FakePluginClient {
	t.Helper()
	point := h.point(fakev1plugin.FakePluginPointSpec())
	if err := point.Register(h.builtin()); err != nil {
		t.Fatal(err)
	}
	entry := fakeEntry(0, plugintest.Name)
	entry.Timeout = timeout
	if err := point.Build(context.Background(), []plugin.PluginConfig{entry}); err != nil {
		t.Fatal(err)
	}
	client, err := point.Get(plugintest.Name)
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func fakeEntry(index int, name string) plugin.PluginConfig {
	return plugin.PluginConfig{
		Index:          index,
		Name:           name,
		Type:           plugintest.Name,
		ExtensionPoint: fakev1plugin.FakePluginPointSpec().Name,
		Mode:           plugin.PluginModeBuiltin,
		Enabled:        true,
		Config:         json.RawMessage(`{"endpoint": "fake.example"}`),
	}
}

// metric returns the value of the series of name whose labels include labels, or 0 when there is none.
func (h *harness) metric(t *testing.T, name string, labels map[string]string) float64 {
	t.Helper()
	families, err := h.registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	for _, family := range families {
		if family.GetName() != name {
			continue
		}
	series:
		for _, m := range family.GetMetric() {
			have := map[string]string{}
			for _, pair := range m.GetLabel() {
				have[pair.GetName()] = pair.GetValue()
			}
			for key, value := range labels {
				if have[key] != value {
					continue series
				}
			}
			switch {
			case m.GetCounter() != nil:
				return m.GetCounter().GetValue()
			case m.GetGauge() != nil:
				return m.GetGauge().GetValue()
			case m.GetHistogram() != nil:
				return float64(m.GetHistogram().GetSampleCount())
			}
		}
	}
	return 0
}

func (h *harness) calls(t *testing.T, method, outcome string) float64 {
	t.Helper()
	return h.metric(t, "idekube_plugin_calls_total", map[string]string{"plugin": plugintest.Name, "method": method, "outcome": outcome})
}

func (h *harness) gauge(t *testing.T, name string) float64 {
	t.Helper()
	return h.metric(t, name, map[string]string{"plugin": plugintest.Name})
}

func requireStatus(t *testing.T, err error, code codes.Code, reason string) {
	t.Helper()
	if status.Code(err) != code || plugin.Reason(err) != reason {
		t.Fatalf("error = %v (code %s, reason %q), want code %s and reason %q", err, status.Code(err), plugin.Reason(err), code, reason)
	}
}

// eventually polls cond until it holds or a generous bound passes.
func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}
