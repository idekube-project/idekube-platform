package service_test

import (
	"context"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/idekube-project/idekube-platform/internal/core/db"
	"github.com/idekube-project/idekube-platform/internal/core/observability/service"
)

// blockingRunner holds every transaction open until its context ends, announcing the first one on entered.
type blockingRunner struct {
	entered chan struct{}
}

func (r blockingRunner) InTx(ctx context.Context, _ db.TxOptions, _ func(context.Context, db.Tx) error) error {
	select {
	case r.entered <- struct{}{}:
	default:
	}
	<-ctx.Done()
	return ctx.Err()
}

// unusedCursor is never reached before the blocked transaction ends with the run.
type unusedCursor struct {
	db.OutboxCursor
}

func (unusedCursor) Register(ctx context.Context, _ string) error {
	return ctx.Err()
}

func newTestDispatcher(t *testing.T, runner db.TxRunner, config service.DispatcherConfig, sinks ...service.AuditSink) (*service.Dispatcher, error) {
	t.Helper()
	return service.NewDispatcher(runner, unusedCursor{}, noWakeups{}, sinks, config, prometheus.NewRegistry(), discardLogger())
}

func TestNewDispatcherRejectsInvalidSettings(t *testing.T) {
	runner := blockingRunner{entered: make(chan struct{}, 1)}
	valid := testConfig()
	tests := map[string]struct {
		config service.DispatcherConfig
		sinks  []service.AuditSink
	}{
		"zero batch":          {config: service.DispatcherConfig{Interval: time.Second}},
		"zero interval":       {config: service.DispatcherConfig{BatchSize: 1}},
		"negative attempts":   {config: service.DispatcherConfig{BatchSize: 1, Interval: time.Second, MaxAttempts: -1}},
		"sink without name":   {config: valid, sinks: []service.AuditSink{{Client: newFakeSink()}}},
		"sink name syntax":    {config: valid, sinks: []service.AuditSink{{Name: "a b", Client: newFakeSink()}}},
		"sink without client": {config: valid, sinks: []service.AuditSink{{Name: "siem"}}},
		"duplicate sink": {config: valid, sinks: []service.AuditSink{
			{Name: "siem", Client: newFakeSink()}, {Name: "siem", Client: newFakeSink()},
		}},
	}
	for name, tt := range tests {
		if _, err := newTestDispatcher(t, runner, tt.config, tt.sinks...); err == nil {
			t.Errorf("%s: NewDispatcher succeeded", name)
		}
	}
	if _, err := newTestDispatcher(t, runner, valid, service.AuditSink{Name: "siem-1.eu_west", Client: newFakeSink()}); err != nil {
		t.Fatalf("valid settings: %v", err)
	}
}

// Run has a single owner: a second Run while the first is active fails instead of racing on the same cursors.
func TestRunIsExclusive(t *testing.T) {
	runner := blockingRunner{entered: make(chan struct{}, 1)}
	d, err := newTestDispatcher(t, runner, testConfig())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- d.Run(ctx) }()
	<-runner.entered
	if err := d.Run(context.Background()); err == nil {
		t.Fatal("a second concurrent Run succeeded")
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Run = %v, want nil after cancellation", err)
	}
	ctx, cancel = context.WithCancel(context.Background())
	go func() { done <- d.Run(ctx) }()
	<-runner.entered
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Run after the previous one returned = %v", err)
	}
}

func TestSinkConsumerNames(t *testing.T) {
	if got := service.SinkConsumer("siem"); got != "audit.sink.siem" {
		t.Fatalf("SinkConsumer = %q", got)
	}
}
