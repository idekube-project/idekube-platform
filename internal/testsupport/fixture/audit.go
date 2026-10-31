package fixture

import (
	"context"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/idekube-project/idekube-platform/internal/bootstrap"
	"github.com/idekube-project/idekube-platform/internal/core/db"
	"github.com/idekube-project/idekube-platform/internal/core/observability"
)

const (
	auditComponent = "fixture"
	auditInstance  = "fixture-0"
	fixtureName    = "fixture"
	fixtureAction  = "fixture.recorded"
)

// NewID returns a fresh entity ID: a lowercase ULID.
func NewID() string {
	return strings.ToLower(ulid.Make().String())
}

// AuditEvent returns a valid audit event: a fresh ID, the current time at the database's precision, and a SYSTEM actor
// succeeding at the action fixture.recorded on a resource of type fixture. Change its fields to describe the event a
// test needs.
func AuditEvent() observability.AuditEvent {
	return observability.AuditEvent{
		ID:       observability.NewAuditEventID(),
		Time:     time.Now().UTC().Truncate(time.Microsecond),
		Actor:    observability.AuditActor{Type: db.ActorSystem, ID: fixtureName},
		Action:   fixtureAction,
		Resource: observability.AuditResource{Type: fixtureName},
		Outcome:  observability.OutcomeSuccess,
	}
}

// AuditRecorder records audit events the way RPCs and system actions do: through the Auditor in a transaction of an
// AuditTxRunner, which mirrors committed events to a local audit log.
type AuditRecorder struct {
	// Runner is the transaction runner process assembly hands to modules; Auditor works only in its transactions.
	Runner  *observability.AuditTxRunner
	Auditor observability.Auditor
	// LocalDir holds the local audit log, with the schema defaults of observability.audit.localFile.
	LocalDir string
}

// NewAuditRecorder wraps inner, usually a pool from dbtest, and closes the local audit log when the test ends.
func NewAuditRecorder(t testing.TB, inner db.TxRunner) *AuditRecorder {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "audit")
	defaults, err := Config().Set("observability.audit.localFile.dir", dir).Load()
	if err != nil {
		t.Fatalf("fixture: %v", err)
	}
	logger := slog.New(slog.DiscardHandler)
	localConfig := bootstrap.LocalAuditLogConfig(defaults.Observability.Audit.LocalFile, auditComponent, auditInstance)
	local, err := observability.NewLocalAuditLog(localConfig, prometheus.NewRegistry(), logger)
	if err != nil {
		t.Fatalf("fixture: %v", err)
	}
	t.Cleanup(func() {
		if err := local.Close(context.Background()); err != nil {
			t.Errorf("fixture: close the local audit log: %v", err)
		}
	})
	runner, err := observability.NewAuditTxRunner(inner, local, logger)
	if err != nil {
		t.Fatalf("fixture: %v", err)
	}
	auditor, err := observability.NewAuditor(db.NewOutbox())
	if err != nil {
		t.Fatalf("fixture: %v", err)
	}
	return &AuditRecorder{Runner: runner, Auditor: auditor, LocalDir: dir}
}

// Record commits events in one transaction.
func (r *AuditRecorder) Record(t testing.TB, events ...observability.AuditEvent) {
	t.Helper()
	err := r.Runner.InTx(t.Context(), db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
		for _, ev := range events {
			if err := r.Auditor.Record(ctx, tx, ev); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("fixture: record audit events: %v", err)
	}
}
