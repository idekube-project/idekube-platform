package bootstrap

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/idekube-project/idekube-platform/internal/core/db"
	"github.com/idekube-project/idekube-platform/internal/core/observability"
)

type fakeMigrator struct {
	from, to uint
	err      error
}

func (m fakeMigrator) Up(context.Context) (uint, uint, error) {
	return m.from, m.to, m.err
}

// flakyRunner fails its first failures attempts as a lost connection would; like a database it refuses a context
// that has ended.
type flakyRunner struct {
	mu       sync.Mutex
	failures int
	attempts int
}

func (r *flakyRunner) InTx(ctx context.Context, _ db.TxOptions, fn func(context.Context, db.Tx) error) error {
	r.mu.Lock()
	r.attempts++
	attempt := r.attempts
	r.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if attempt <= r.failures {
		return errors.New("connection reset by peer")
	}
	return fn(ctx, noopTx{})
}

type noopTx struct{}

func (noopTx) Exec(context.Context, string, ...any) (int64, error)    { return 0, nil }
func (noopTx) Query(context.Context, string, ...any) (db.Rows, error) { return nil, io.EOF }
func (noopTx) QueryRow(context.Context, string, ...any) db.Row        { return nil }

type memoryOutbox struct {
	mu  sync.Mutex
	ids []string
}

func (o *memoryOutbox) Append(_ context.Context, _ db.Tx, ev db.OutboxEvent) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.ids = append(o.ids, ev.ID)
	return nil
}

func (o *memoryOutbox) appended() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]string(nil), o.ids...)
}

func newMigrationAudit(t *testing.T, runner db.TxRunner, outbox db.Outbox, budget time.Duration) (migrationAudit, string) {
	t.Helper()
	logger := slog.New(slog.DiscardHandler)
	dir := filepath.Join(t.TempDir(), "audit")
	local, err := observability.NewLocalAuditLog(observability.LocalAuditLogConfig{
		Dir: dir, Component: ComponentServer, Instance: "server-0", QueueSize: 8, AppendTimeout: time.Minute, MaxFileSize: 1 << 20,
		MaxFileAge: time.Hour, Retention: time.Hour, MaxTotalSize: 1 << 20, UnhealthyAfterFailures: 1, DiskUsageAlertRatio: 0.8,
	}, prometheus.NewRegistry(), logger)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = local.Close(context.Background()) })
	auditor, err := observability.NewAuditor(outbox)
	if err != nil {
		t.Fatal(err)
	}
	return migrationAudit{
		local: local, runner: runner, auditor: auditor, retry: AuditRetry{Budget: budget, Backoff: time.Millisecond},
		logger: logger, component: ComponentServer, instance: "server-0",
	}, dir
}

func localEvents(t *testing.T, dir string) []observability.AuditEvent {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(dir, "audit-*.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var events []observability.AuditEvent
	for _, path := range paths {
		file, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		scanner := bufio.NewScanner(file)
		for scanner.Scan() {
			var ev observability.AuditEvent
			if err := json.Unmarshal(scanner.Bytes(), &ev); err != nil {
				t.Fatal(err)
			}
			events = append(events, ev)
		}
		_ = file.Close()
	}
	return events
}

// AC-ADM-009, FR-ADM-007: a run that moved the schema version records platform.migration.applied with the versions Up
// returned in the local audit log and the outbox, also when the run was interrupted, when ctx is canceled, and when
// one attempt to reach the database fails; a run that moved nothing records nothing.
func TestMigrationIsRecordedWheneverTheVersionMoved(t *testing.T) {
	interrupted := errors.New("db: migration interrupted: context canceled")
	tests := []struct {
		name     string
		migrator fakeMigrator
		cancel   bool
		outcome  observability.Outcome
	}{
		{name: "applied", migrator: fakeMigrator{from: 5, to: 7}, outcome: observability.OutcomeSuccess},
		{name: "interrupted after applying some", migrator: fakeMigrator{from: 5, to: 6, err: interrupted}, cancel: true,
			outcome: observability.OutcomeFailure},
		{name: "current", migrator: fakeMigrator{from: 7, to: 7}},
		{name: "failed before applying any", migrator: fakeMigrator{from: 5, to: 5, err: interrupted}, cancel: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			outbox := &memoryOutbox{}
			audit, dir := newMigrationAudit(t, &flakyRunner{failures: 1}, outbox, time.Minute)
			ctx, cancel := context.WithCancel(context.Background())
			if tt.cancel {
				cancel()
			}
			defer cancel()

			err := audit.migrate(ctx, tt.migrator)
			if !errors.Is(err, tt.migrator.err) || (err == nil) != (tt.migrator.err == nil) {
				t.Fatalf("migrate = %v, want %v", err, tt.migrator.err)
			}
			events := localEvents(t, dir)
			if tt.migrator.to == tt.migrator.from {
				if len(events) != 0 || len(outbox.appended()) != 0 {
					t.Fatalf("a run that moved nothing recorded %v locally and %v in the outbox", events, outbox.appended())
				}
				return
			}
			if len(events) != 1 {
				t.Fatalf("local audit log holds %d events, want 1", len(events))
			}
			ev := events[0]
			if ids := outbox.appended(); len(ids) != 1 || ids[0] != ev.ID {
				t.Fatalf("outbox holds %v, want %s", ids, ev.ID)
			}
			if ev.Action != MigrationAppliedAction || ev.Outcome != tt.outcome || ev.Actor.Type != db.ActorSystem ||
				fmt.Sprint(ev.Details["fromVersion"], ev.Details["toVersion"]) != fmt.Sprint(tt.migrator.from, tt.migrator.to) {
				t.Fatalf("recorded %+v", ev)
			}
			if tt.migrator.err != nil && !strings.Contains(fmt.Sprint(ev.Details["error"]), "interrupted") {
				t.Errorf("details %v lack the error", ev.Details)
			}
		})
	}
}

// When the database stays unreachable for the whole retry budget, startup fails loudly and the event stays in the
// local audit log.
func TestMigrationRecordFailureFailsStartup(t *testing.T) {
	outbox := &memoryOutbox{}
	audit, dir := newMigrationAudit(t, &flakyRunner{failures: 1 << 30}, outbox, 50*time.Millisecond)
	err := audit.migrate(context.Background(), fakeMigrator{from: 5, to: 7})
	if err == nil || !strings.Contains(err.Error(), "record "+MigrationAppliedAction) {
		t.Fatalf("migrate with an unreachable outbox = %v", err)
	}
	if events := localEvents(t, dir); len(events) != 1 || events[0].Outcome != observability.OutcomeSuccess {
		t.Fatalf("local audit log holds %v", events)
	}
}

// AC-ADM-008: an event whose action already happened is recorded although the caller's context was canceled, and a
// failed attempt is retried.
func TestRecordAppendedOutlivesCancellation(t *testing.T) {
	outbox := &memoryOutbox{}
	auditor, err := observability.NewAuditor(outbox)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	ev := MigrationAppliedEvent(observability.AuditActor{Type: db.ActorOperator, ID: "alice@host"}, 5, 7, "operator", "host")
	retry := AuditRetry{Budget: time.Minute, Backoff: time.Millisecond}
	if err := RecordAppended(ctx, &flakyRunner{failures: 1}, auditor, retry, slog.New(slog.DiscardHandler), ev); err != nil {
		t.Fatalf("RecordAppended with a canceled context: %v", err)
	}
	if ids := outbox.appended(); len(ids) != 1 || ids[0] != ev.ID {
		t.Fatalf("outbox holds %v, want %s", ids, ev.ID)
	}
}

// uniqueOutbox rejects an event id it already holds, as the outbox's primary key does; a transaction's appends become
// visible when landingRunner commits it.
type uniqueOutbox struct {
	mu  sync.Mutex
	ids []string
}

type stagingTx struct {
	noopTx
	ids []string
}

func (o *uniqueOutbox) Append(_ context.Context, tx db.Tx, ev db.OutboxEvent) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if slices.Contains(o.ids, ev.ID) {
		return fmt.Errorf("append %s: %w", ev.ID, db.ErrOutboxEventExists)
	}
	staging, ok := tx.(*stagingTx)
	if !ok {
		return fmt.Errorf("transaction %T is not a stagingTx", tx)
	}
	staging.ids = append(staging.ids, ev.ID)
	return nil
}

func (o *uniqueOutbox) held() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return slices.Sorted(slices.Values(o.ids))
}

// landingRunner commits every transaction whose function succeeds into outbox; the first commit also reports a lost
// connection when lost is set, as when the connection fails after the server committed.
type landingRunner struct {
	outbox   *uniqueOutbox
	lost     bool
	mu       sync.Mutex
	attempts int
}

func (r *landingRunner) InTx(ctx context.Context, _ db.TxOptions, fn func(context.Context, db.Tx) error) error {
	r.mu.Lock()
	r.attempts++
	attempt := r.attempts
	r.mu.Unlock()
	tx := &stagingTx{}
	if err := fn(ctx, tx); err != nil {
		return err
	}
	r.outbox.mu.Lock()
	r.outbox.ids = append(r.outbox.ids, tx.ids...)
	r.outbox.mu.Unlock()
	if r.lost && attempt == 1 {
		return fmt.Errorf("db: commit: %w: connection reset by peer", db.ErrCommitOutcomeUnknown)
	}
	return nil
}

// AC-ADM-008, AC-ADM-009: an event the outbox already holds counts as recorded, whether an earlier attempt committed it
// although its commit was reported as failed or the caller's own transaction did; the events not yet held are still
// recorded.
func TestRecordAppendedTreatsAHeldEventAsRecorded(t *testing.T) {
	actor := observability.AuditActor{Type: db.ActorOperator, ID: "alice@host"}
	gate := MigrationAppliedEvent(actor, 5, 7, "operator", "host")
	failure := FailureEvent(gate, errors.New("migration interrupted"))
	tests := []struct {
		name   string
		lost   bool
		held   []string
		record []observability.AuditEvent
	}{
		{name: "retry after a commit that took effect", lost: true, record: []observability.AuditEvent{gate}},
		{name: "retry of two events after a commit that took effect", lost: true, record: []observability.AuditEvent{gate, failure}},
		{name: "one event committed by the caller's transaction", held: []string{gate.ID}, record: []observability.AuditEvent{gate, failure}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			outbox := &uniqueOutbox{ids: tt.held}
			auditor, err := observability.NewAuditor(outbox)
			if err != nil {
				t.Fatal(err)
			}
			// The retry budget outlasts the test's deadline, so retrying a held event until the budget ends fails the test.
			retry := AuditRetry{Budget: time.Minute, Backoff: time.Millisecond}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			done := make(chan error, 1)
			go func() {
				done <- RecordAppended(ctx, &landingRunner{outbox: outbox, lost: tt.lost}, auditor, retry, slog.New(slog.DiscardHandler), tt.record...)
			}()
			select {
			case err := <-done:
				if err != nil {
					t.Fatalf("RecordAppended = %v", err)
				}
			case <-ctx.Done():
				t.Fatal("RecordAppended kept retrying an event the outbox holds")
			}
			var want []string
			for _, ev := range tt.record {
				want = append(want, ev.ID)
			}
			if got := outbox.held(); !slices.Equal(got, slices.Sorted(slices.Values(want))) {
				t.Fatalf("outbox holds %v, want each of %v once", got, want)
			}
		})
	}
}
