package bootstrap

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"testing"
	"time"

	"github.com/idekube-project/idekube-platform/internal/core/observability"
)

type processRoleFunc func(context.Context) error

func (f processRoleFunc) Run(ctx context.Context) error { return f(ctx) }

// AC-OBS-007: losing the health listener must terminate the process and its roles.
func TestOpsListenerFailureStopsTheProcess(t *testing.T) {
	for _, beforeRun := range []bool{true, false} {
		t.Run(map[bool]string{true: "during startup", false: "while running"}[beforeRun], func(t *testing.T) {
			c := load(t, keyProviderEntry)
			c.Observability.Metrics.Listen = "127.0.0.1:0"
			lifetime, stop := context.WithCancel(t.Context())
			health, err := observability.NewHealth(c.Observability.Health.CheckTimeout)
			if err != nil {
				t.Fatal(err)
			}
			p := &Process{Config: c, Logger: slog.New(slog.DiscardHandler), Registry: observability.NewMetricsRegistry(), Health: health, stop: stop}
			t.Cleanup(func() {
				if err := p.Close(context.Background()); err != nil {
					t.Error(err)
				}
			})
			if err := p.serveOps(t.Context(), lifetime); err != nil {
				t.Fatal(err)
			}
			if beforeRun {
				if err := p.opsListener.Close(); err != nil {
					t.Fatal(err)
				}
			}
			started, stopped := make(chan struct{}), make(chan struct{})
			role := processRoleFunc(func(ctx context.Context) error {
				close(started)
				<-ctx.Done()
				close(stopped)
				return nil
			})
			result := make(chan error, 1)
			go func() { result <- p.Run(t.Context(), role) }()
			<-started
			if !beforeRun {
				if err := p.opsListener.Close(); err != nil {
					t.Fatal(err)
				}
			}
			select {
			case err := <-result:
				if !errors.Is(err, net.ErrClosed) {
					t.Fatalf("Run = %v, want the listener failure", err)
				}
			case <-time.After(time.Second):
				t.Fatal("process kept running after its health listener failed")
			}
			select {
			case <-stopped:
			default:
				t.Fatal("process returned before its role stopped")
			}
		})
	}
}
