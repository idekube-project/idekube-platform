package plugin

import (
	"log/slog"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"go.opentelemetry.io/otel/trace/noop"
)

func TestInvokerDeadlineAndIdleTimeoutPrecedence(t *testing.T) {
	factory, err := newInvokerFactory(prometheus.NewRegistry(), noop.NewTracerProvider(), slog.New(slog.DiscardHandler), DefaultInvokerOptions(), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	point := ExtensionPointSpec{Name: "fake.plugin.v1", Cardinality: CardinalityMany, DefaultTimeout: 10 * time.Second}
	tests := []struct {
		name         string
		entryTimeout time.Duration
		method       MethodSpec
		want         time.Duration
	}{
		{"point default", 0, MethodSpec{}, 10 * time.Second},
		{"entry timeout over point default", 3 * time.Second, MethodSpec{}, 3 * time.Second},
		{"method deadline over entry timeout", 3 * time.Second, MethodSpec{DefaultDeadline: time.Minute}, time.Minute},
	}
	for _, tt := range tests {
		inv := factory.For(point, PluginConfig{Name: "p", Timeout: tt.entryTimeout})
		if got := inv.deadline(tt.method); got != tt.want {
			t.Errorf("%s: deadline = %s, want %s", tt.name, got, tt.want)
		}
	}
	inv := factory.For(point, PluginConfig{Name: "p"})
	if got := inv.idleTimeout(MethodSpec{KeepaliveInterval: time.Second}); got != 3*time.Second {
		t.Errorf("idle timeout from keepalive = %s, want 3s", got)
	}
	if got := inv.idleTimeout(MethodSpec{KeepaliveInterval: time.Second, IdleTimeout: 5 * time.Second}); got != 5*time.Second {
		t.Errorf("declared idle timeout = %s, want 5s", got)
	}
}
