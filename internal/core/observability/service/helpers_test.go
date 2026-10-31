package service_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/emptypb"

	"github.com/idekube-project/idekube-platform/internal/core/db"
	"github.com/idekube-project/idekube-platform/internal/core/db/dbtest"
	"github.com/idekube-project/idekube-platform/internal/core/observability"
	"github.com/idekube-project/idekube-platform/internal/core/observability/service"
	sinkv1 "github.com/idekube-project/idekube-platform/internal/gen/idekube/plugin/audit/v1"
	corev1 "github.com/idekube-project/idekube-platform/internal/gen/idekube/plugin/core/v1"
)

// waitTimeout bounds waits for the dispatcher's asynchronous effects; nothing depends on it except failure detection.
const waitTimeout = 15 * time.Second

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

type env struct {
	t       *testing.T
	dsn     string
	pool    *db.DB
	cursors *db.OutboxCursorStore
	runner  *observability.AuditTxRunner
	auditor *observability.OutboxAuditor
}

func newEnv(t *testing.T) *env {
	t.Helper()
	dsn := dbtest.NewDatabase(t)
	pool, err := db.Open(context.Background(), dsn, dbtest.SessionConfig(), prometheus.NewRegistry())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	cursors, err := db.NewOutboxCursorStore(pool, noEvidence{}, prometheus.NewRegistry())
	if err != nil {
		t.Fatal(err)
	}
	local, err := observability.NewLocalAuditLog(observability.LocalAuditLogConfig{
		Dir: filepath.Join(t.TempDir(), "audit"), Component: "controller", Instance: "controller-0", QueueSize: 64, AppendTimeout: time.Minute,
		MaxFileSize: 1 << 20, MaxFileAge: time.Hour, Retention: 24 * time.Hour, MaxTotalSize: 8 << 20,
		UnhealthyAfterFailures: 3, DiskUsageAlertRatio: 0.8,
	}, prometheus.NewRegistry(), discardLogger())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = local.Close(context.Background()) })
	runner, err := observability.NewAuditTxRunner(pool, local, discardLogger())
	if err != nil {
		t.Fatal(err)
	}
	auditor, err := observability.NewAuditor(db.NewOutbox())
	if err != nil {
		t.Fatal(err)
	}
	return &env{t: t, dsn: dsn, pool: pool, cursors: cursors, runner: runner, auditor: auditor}
}

func auditEvent(at time.Time) observability.AuditEvent {
	return observability.AuditEvent{
		ID:        observability.NewAuditEventID(),
		Time:      at,
		Actor:     observability.AuditActor{Type: db.ActorUser, ID: "01jbx5d5a0000000000000000u", IP: "203.0.113.5", UserAgent: "Mozilla/5.0"},
		Action:    "workspace.start",
		Resource:  observability.AuditResource{Type: "workspace", ID: "01jbx5d5a0000000000000000w", TeamID: "01jbx5d5a0000000000000000t", Name: "acme-app"},
		Outcome:   observability.OutcomeSuccess,
		Details:   map[string]any{"workspaceClassId": "large", "token": "s3cr3t"},
		RequestID: "req-1",
		TraceID:   "4bf92f3577b34da6a3ce929d0e0e4736",
	}
}

// record commits each event in its own business transaction.
func (e *env) record(events ...observability.AuditEvent) []string {
	e.t.Helper()
	var ids []string
	for _, ev := range events {
		err := e.runner.InTx(context.Background(), db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
			return e.auditor.Record(ctx, tx, ev)
		})
		if err != nil {
			e.t.Fatalf("record %s: %v", ev.ID, err)
		}
		ids = append(ids, ev.ID)
	}
	return ids
}

// recordTogether commits n events in one transaction, so every reader sees all of them or none.
func (e *env) recordTogether(n int) []string {
	e.t.Helper()
	var ids []string
	err := e.runner.InTx(context.Background(), db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
		for range n {
			ev := auditEvent(time.Now())
			if err := e.auditor.Record(ctx, tx, ev); err != nil {
				return err
			}
			ids = append(ids, ev.ID)
		}
		return nil
	})
	if err != nil {
		e.t.Fatal(err)
	}
	return ids
}

func (e *env) recordNow(n int) []string {
	e.t.Helper()
	var events []observability.AuditEvent
	for range n {
		events = append(events, auditEvent(time.Now()))
	}
	return e.record(events...)
}

func (e *env) dispatcher(cursors db.OutboxCursor, wakeups service.OutboxWakeups, config service.DispatcherConfig, sinks ...service.AuditSink) (*service.Dispatcher, *prometheus.Registry) {
	e.t.Helper()
	registry := prometheus.NewRegistry()
	d, err := service.NewDispatcher(e.pool, cursors, wakeups, sinks, config, registry, discardLogger())
	if err != nil {
		e.t.Fatal(err)
	}
	return d, registry
}

func testConfig() service.DispatcherConfig {
	return service.DispatcherConfig{BatchSize: 3, Interval: 20 * time.Millisecond}
}

// run starts d and returns a function that stops it and waits for Run to return.
func run(t *testing.T, d *service.Dispatcher) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- d.Run(ctx) }()
	var once sync.Once
	stop = func() {
		once.Do(func() {
			cancel()
			select {
			case err := <-done:
				if err != nil {
					t.Errorf("Run = %v", err)
				}
			case <-time.After(waitTimeout):
				t.Error("Run did not return after cancellation")
			}
		})
	}
	t.Cleanup(stop)
	return stop
}

func waitFor(t *testing.T, what string, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(waitTimeout)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (e *env) query(sql string, args []any, dest ...any) {
	e.t.Helper()
	err := e.pool.InTx(context.Background(), db.TxOptions{ReadOnly: true}, func(ctx context.Context, tx db.Tx) error {
		return tx.QueryRow(ctx, sql, args...).Scan(dest...)
	})
	if err != nil {
		e.t.Fatalf("%s: %v", sql, err)
	}
}

func (e *env) exec(sql string, args ...any) error {
	return e.pool.InTx(context.Background(), db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
		_, err := tx.Exec(ctx, sql, args...)
		return err
	})
}

func (e *env) storedIDs() []string {
	e.t.Helper()
	var ids []string
	e.query("SELECT COALESCE(array_agg(id ORDER BY id), '{}') FROM audit_events", nil, &ids)
	return ids
}

func (e *env) cursorID(consumer string) string {
	e.t.Helper()
	var id string
	e.query("SELECT last_id FROM outbox_cursors WHERE consumer = $1", []any{consumer}, &id)
	return id
}

func (e *env) lastOutboxID() string {
	e.t.Helper()
	var id string
	e.query("SELECT id FROM outbox ORDER BY generation DESC, txid DESC, id DESC LIMIT 1", nil, &id)
	return id
}

func sorted(ids []string) []string {
	return slices.Sorted(slices.Values(ids))
}

type noEvidence struct{}

func (noEvidence) ReportEvidence(context.Context, db.Evidence) error {
	return errors.New("unexpected database generation evidence")
}

// noWakeups leaves the dispatcher to its polling interval.
type noWakeups struct{}

func (noWakeups) Subscribe(int) (<-chan string, func(), error) {
	return make(chan string), func() {}, nil
}

// fakeSink records what it accepts; while failing it rejects every delivery, by error or by failed ids.
type fakeSink struct {
	mu        sync.Mutex
	failing   bool
	failIDs   bool
	maxBatch  int32
	attempts  int
	delivered map[string]int
	batches   []int
}

func newFakeSink() *fakeSink {
	return &fakeSink{delivered: map[string]int{}}
}

func (s *fakeSink) setFailing(failing bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failing = failing
}

func (s *fakeSink) snapshot() (delivered map[string]int, attempts int, batches []int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delivered = map[string]int{}
	for id, n := range s.delivered {
		delivered[id] = n
	}
	return delivered, s.attempts, slices.Clone(s.batches)
}

func (s *fakeSink) Describe(context.Context, *emptypb.Empty, ...grpc.CallOption) (*sinkv1.SinkDescriptor, error) {
	return &sinkv1.SinkDescriptor{Type: "fake", MaxBatch: s.maxBatch}, nil
}

func (s *fakeSink) ValidateConfig(context.Context, *sinkv1.ValidateConfigRequest, ...grpc.CallOption) (*sinkv1.ValidateConfigResponse, error) {
	return &sinkv1.ValidateConfigResponse{}, nil
}

func (s *fakeSink) Deliver(_ context.Context, request *sinkv1.DeliverRequest, _ ...grpc.CallOption) (*sinkv1.DeliverResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.attempts++
	s.batches = append(s.batches, len(request.GetEvents()))
	if s.failing && !s.failIDs {
		return nil, errors.New("sink unreachable")
	}
	response := &sinkv1.DeliverResponse{}
	for _, ev := range request.GetEvents() {
		if s.failing {
			response.FailedIds = append(response.FailedIds, ev.GetId())
			continue
		}
		s.delivered[ev.GetId()]++
	}
	return response, nil
}

func (s *fakeSink) Health(context.Context, *emptypb.Empty, ...grpc.CallOption) (*sinkv1.HealthResponse, error) {
	return &sinkv1.HealthResponse{Status: &corev1.HealthStatus{State: corev1.HealthStatus_HEALTHY}}, nil
}

// metricValue sums the samples of a counter or gauge family whose labels include labels.
func metricValue(t *testing.T, gatherer prometheus.Gatherer, name string, labels map[string]string) float64 {
	t.Helper()
	families, err := gatherer.Gather()
	if err != nil {
		t.Fatal(err)
	}
	total := 0.0
	for _, family := range families {
		if family.GetName() != name {
			continue
		}
		for _, metric := range family.GetMetric() {
			matched := 0
			for _, label := range metric.GetLabel() {
				if value, ok := labels[label.GetName()]; ok && value == label.GetValue() {
					matched++
				}
			}
			if matched == len(labels) {
				total += metric.GetCounter().GetValue() + metric.GetGauge().GetValue()
			}
		}
	}
	return total
}
