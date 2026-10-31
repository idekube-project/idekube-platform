package operator

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/idekube-project/idekube-platform/internal/bootstrap"
	"github.com/idekube-project/idekube-platform/internal/core/db"
	"github.com/idekube-project/idekube-platform/internal/core/db/dbtest"
	"github.com/idekube-project/idekube-platform/internal/core/observability"
	"github.com/idekube-project/idekube-platform/internal/testsupport/fixture"
)

// scriptedMigrator reports a fixed status and Up result; interrupt, when set, is called inside Up as a SIGINT would be.
type scriptedMigrator struct {
	status    db.SchemaStatus
	from, to  uint
	err       error
	interrupt func()
	ran       bool
}

func (m *scriptedMigrator) Status(context.Context) (db.SchemaStatus, error) {
	return m.status, nil
}

func (m *scriptedMigrator) Up(context.Context) (uint, uint, error) {
	m.ran = true
	if m.interrupt != nil {
		m.interrupt()
	}
	return m.from, m.to, m.err
}

func newTestOperator(t *testing.T, dsn string) (*Operator, string) {
	t.Helper()
	auditDir := filepath.Join(t.TempDir(), "audit")
	platformConfig, err := fixture.Config().
		Set("db.dsn", dsn).
		Set("observability.audit.localFile.dir", auditDir).
		Set("observability.audit.dispatcher.interval", "10ms").
		Load()
	if err != nil {
		t.Fatal(err)
	}
	op, err := New(platformConfig, io.Discard, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	return op, auditDir
}

func localAuditEvents(t *testing.T, dir string) []observability.AuditEvent {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(dir, "audit-*.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(paths)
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

func auditOutboxIDs(t *testing.T, dsn string) []string {
	t.Helper()
	pool, err := db.Open(context.Background(), dsn, dbtest.SessionConfig(), prometheus.NewRegistry())
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var ids []string
	for _, ev := range fixture.OutboxEvents(t, pool, db.OutboxFilter{Categories: []db.OutboxCategory{db.OutboxAudit}}) {
		ids = append(ids, ev.ID)
	}
	slices.Sort(ids)
	return ids
}

// AC-ADM-008, AC-ADM-009: migrate up writes its event to the local audit file once before it migrates. When the run
// moved the schema as announced, the same event reaches audit_events; when it failed, was interrupted, or met another
// migrator, a FAILURE event with the reason follows in both, carrying the versions Up returned when the run moved the
// schema.
func TestMigrateUpRecordsWhatTheRunDid(t *testing.T) {
	interrupted := errors.New("db: migration interrupted: context canceled")
	pending := db.SchemaStatus{Current: 3, Latest: 5}
	tests := []struct {
		name            string
		migrator        *scriptedMigrator
		interrupt       bool
		wantErr         string
		wantFailureFrom uint
		wantFailureTo   uint
	}{
		{name: "applied as announced", migrator: &scriptedMigrator{status: pending, from: 3, to: 5}},
		{name: "interrupted after applying some", migrator: &scriptedMigrator{status: pending, from: 3, to: 4, err: interrupted},
			interrupt: true, wantErr: "interrupted", wantFailureFrom: 3, wantFailureTo: 4},
		{name: "another migrator applied everything", migrator: &scriptedMigrator{status: pending, from: 5, to: 5},
			wantErr: "another migrator ran concurrently", wantFailureFrom: 3, wantFailureTo: 5},
		{name: "failed before applying any", migrator: &scriptedMigrator{status: pending, from: 3, to: 3, err: interrupted},
			wantErr: "interrupted", wantFailureFrom: 3, wantFailureTo: 5},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dsn := dbtest.NewDatabase(t)
			op, auditDir := newTestOperator(t, dsn)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tt.interrupt {
				tt.migrator.interrupt = cancel
			}

			err := op.migrateUp(ctx, Invocation{Command: "idekube-platform migrate up"}, tt.migrator)
			if (tt.wantErr == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), tt.wantErr)) {
				t.Fatalf("migrate up = %v, want an error containing %q", err, tt.wantErr)
			}
			events := localAuditEvents(t, auditDir)
			if len(events) == 0 {
				t.Fatal("the local audit file holds no event")
			}
			gate := events[0]
			if gate.Outcome != observability.OutcomeSuccess || fmt.Sprint(gate.Details["fromVersion"], gate.Details["toVersion"]) != "3 5" {
				t.Fatalf("event before migrating = %+v, want SUCCESS from 3 to 5", gate)
			}
			if tt.wantErr == "" {
				if len(events) != 1 {
					t.Fatalf("the local audit file holds %d events, want the one event once", len(events))
				}
				if ids := auditOutboxIDs(t, dsn); !slices.Equal(ids, []string{gate.ID}) {
					t.Fatalf("audit outbox holds %v, want %s", ids, gate.ID)
				}
				return
			}
			if len(events) != 2 {
				t.Fatalf("the local audit file holds %d events, want the announced one and its failure", len(events))
			}
			failure := events[1]
			wantVersions := fmt.Sprint(tt.wantFailureFrom, " ", tt.wantFailureTo)
			if failure.ID == gate.ID || failure.Outcome != observability.OutcomeFailure || failure.Action != bootstrap.MigrationAppliedAction ||
				fmt.Sprint(failure.Details["fromVersion"], " ", failure.Details["toVersion"]) != wantVersions ||
				!strings.Contains(fmt.Sprint(failure.Details["error"]), tt.wantErr) || failure.Details["command"] != gate.Details["command"] {
				t.Fatalf("failure event = %+v, want FAILURE from %s with the error", failure, wantVersions)
			}
			want := []string{gate.ID, failure.ID}
			slices.Sort(want)
			if ids := auditOutboxIDs(t, dsn); !slices.Equal(ids, want) {
				t.Fatalf("audit outbox holds %v, want %v", ids, want)
			}
		})
	}
}

func TestMigrateUpWithNothingPendingRecordsNothing(t *testing.T) {
	dsn := dbtest.NewDatabase(t)
	op, auditDir := newTestOperator(t, dsn)
	migrator := &scriptedMigrator{status: db.SchemaStatus{Current: 5, Latest: 5}}
	if err := op.migrateUp(context.Background(), Invocation{Command: "idekube-platform migrate up"}, migrator); err != nil {
		t.Fatal(err)
	}
	if migrator.ran || len(localAuditEvents(t, auditDir)) != 0 || len(auditOutboxIDs(t, dsn)) != 0 {
		t.Fatalf("migrate up with nothing pending ran %t or recorded something", migrator.ran)
	}
}
