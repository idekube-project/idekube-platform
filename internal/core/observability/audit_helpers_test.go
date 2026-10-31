package observability_test

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/idekube-project/idekube-platform/internal/core/db"
	"github.com/idekube-project/idekube-platform/internal/core/observability"
)

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func openLocalAuditLog(t *testing.T) (*observability.LocalAuditLog, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "audit")
	local, err := observability.NewLocalAuditLog(observability.LocalAuditLogConfig{
		Dir:                    dir,
		Component:              "server",
		Instance:               "server-0",
		QueueSize:              64,
		AppendTimeout:          time.Minute,
		MaxFileSize:            1 << 20,
		MaxFileAge:             time.Hour,
		Retention:              24 * time.Hour,
		MaxTotalSize:           8 << 20,
		UnhealthyAfterFailures: 3,
		DiskUsageAlertRatio:    0.8,
	}, prometheus.NewRegistry(), discardLogger())
	if err != nil {
		t.Fatalf("open local audit log: %v", err)
	}
	t.Cleanup(func() { _ = local.Close(context.Background()) })
	return local, dir
}

// localAuditEvents reads every event the local audit log has written to dir.
func localAuditEvents(t *testing.T, dir string) map[string]observability.AuditEvent {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "audit-*.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	events := map[string]observability.AuditEvent{}
	for _, path := range files {
		file, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		scanner := bufio.NewScanner(file)
		for scanner.Scan() {
			var ev observability.AuditEvent
			if err := json.Unmarshal(scanner.Bytes(), &ev); err != nil {
				t.Fatalf("%s: %v", path, err)
			}
			events[ev.ID] = ev
		}
		if err := scanner.Err(); err != nil {
			t.Fatal(err)
		}
		_ = file.Close()
	}
	return events
}

func newAuditTxRunner(t *testing.T, inner db.TxRunner, local *observability.LocalAuditLog) *observability.AuditTxRunner {
	t.Helper()
	runner, err := observability.NewAuditTxRunner(inner, local, discardLogger())
	if err != nil {
		t.Fatal(err)
	}
	return runner
}

func newAuditor(t *testing.T, outbox db.Outbox) *observability.OutboxAuditor {
	t.Helper()
	auditor, err := observability.NewAuditor(outbox)
	if err != nil {
		t.Fatal(err)
	}
	return auditor
}

func auditEvent(action string) observability.AuditEvent {
	return observability.AuditEvent{
		ID:        observability.NewAuditEventID(),
		Time:      time.Now().UTC(),
		Actor:     observability.AuditActor{Type: db.ActorUser, ID: "01jbx5d5a0000000000000000u", IP: "203.0.113.5", UserAgent: "test"},
		Action:    action,
		Resource:  observability.AuditResource{Type: "workspace", ID: "01jbx5d5a0000000000000000w", TeamID: "01jbx5d5a0000000000000000t", Name: "feature-x"},
		Outcome:   observability.OutcomeSuccess,
		Details:   map[string]any{"workspaceClassId": "large", "password": "hunter2", "note": "Authorization: Bearer abc.def"},
		RequestID: "req-1",
		TraceID:   "4bf92f3577b34da6a3ce929d0e0e4736",
	}
}

// fakeRunner stands in for the database: it commits when fn succeeds unless commitErr is set.
type fakeRunner struct {
	commitErr error
}

func (r fakeRunner) InTx(ctx context.Context, _ db.TxOptions, fn func(context.Context, db.Tx) error) error {
	if err := fn(ctx, fakeTx{}); err != nil {
		return err
	}
	return r.commitErr
}

type fakeTx struct{}

func (fakeTx) Exec(context.Context, string, ...any) (int64, error)    { return 0, nil }
func (fakeTx) Query(context.Context, string, ...any) (db.Rows, error) { return nil, io.EOF }
func (fakeTx) QueryRow(context.Context, string, ...any) db.Row        { return nil }

// fakeOutbox records appended events, or fails every append with err.
type fakeOutbox struct {
	mu     sync.Mutex
	err    error
	events []db.OutboxEvent
}

func (o *fakeOutbox) Append(_ context.Context, _ db.Tx, ev db.OutboxEvent) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.err != nil {
		return o.err
	}
	o.events = append(o.events, ev)
	return nil
}

func (o *fakeOutbox) appended() []db.OutboxEvent {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]db.OutboxEvent(nil), o.events...)
}
