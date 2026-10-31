package observability

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"

	"google.golang.org/protobuf/proto"

	"github.com/idekube-project/idekube-platform/internal/core/db"
)

// AuditEventRecorded is the outbox event name of every audit event; its payload is an idekube.audit.v1.AuditEvent.
const AuditEventRecorded = "audit.event.recorded"

type Auditor interface {
	// Record writes ev to the outbox in the caller's transaction; an error must fail that transaction. After the
	// transaction commits, AuditTxRunner appends the same event to the local audit log.
	Record(ctx context.Context, tx db.Tx, ev AuditEvent) error
}

// OutboxAuditor is the Auditor of every process that writes the database.
type OutboxAuditor struct {
	outbox db.Outbox
}

var _ Auditor = (*OutboxAuditor)(nil)

func NewAuditor(outbox db.Outbox) (*OutboxAuditor, error) {
	if outbox == nil {
		return nil, errors.New("observability: auditor needs an outbox")
	}
	return &OutboxAuditor{outbox: outbox}, nil
}

// Record fails unless ctx comes from a transaction of AuditTxRunner, so no recorded event can miss the local audit log.
func (a *OutboxAuditor) Record(ctx context.Context, tx db.Tx, ev AuditEvent) error {
	pending := pendingAuditFrom(ctx)
	if pending == nil {
		return fmt.Errorf("observability: audit event %s (%s) recorded outside a transaction of AuditTxRunner", ev.ID, ev.Action)
	}
	message, err := ev.Proto()
	if err != nil {
		return err
	}
	payload, err := proto.Marshal(message)
	if err != nil {
		return fmt.Errorf("observability: encode audit event %s: %w", ev.ID, err)
	}
	mirrored, err := AuditEventFromProto(message)
	if err != nil {
		return err
	}
	err = a.outbox.Append(ctx, tx, db.OutboxEvent{ID: ev.ID, Category: db.OutboxAudit, Name: AuditEventRecorded, Payload: payload})
	if err != nil {
		return fmt.Errorf("observability: record audit event %s (%s): %w", ev.ID, ev.Action, err)
	}
	pending.add(mirrored)
	return nil
}

type pendingAuditKey struct{}

// pendingAudit collects the events recorded in one transaction until it ends; fn may hand its context to other goroutines.
type pendingAudit struct {
	mu     sync.Mutex
	events []AuditEvent
}

func (p *pendingAudit) add(ev AuditEvent) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.events = append(p.events, ev)
}

func (p *pendingAudit) take() []AuditEvent {
	p.mu.Lock()
	defer p.mu.Unlock()
	events := p.events
	p.events = nil
	return events
}

func pendingAuditFrom(ctx context.Context) *pendingAudit {
	pending, _ := ctx.Value(pendingAuditKey{}).(*pendingAudit)
	return pending
}

// AuditTxRunner is the db.TxRunner that process assembly hands to modules in place of the bare pool. Events that
// Auditor.Record writes in a transaction are appended to the local audit log once the transaction has committed, and
// never when it rolls back. A failed append leaves the committed transaction alone; the local audit log counts it
// and fails readiness after repeated failures.
type AuditTxRunner struct {
	inner  db.TxRunner
	local  *LocalAuditLog
	logger *slog.Logger
}

var _ db.TxRunner = (*AuditTxRunner)(nil)

func NewAuditTxRunner(inner db.TxRunner, local *LocalAuditLog, logger *slog.Logger) (*AuditTxRunner, error) {
	if inner == nil || local == nil || logger == nil {
		return nil, errors.New("observability: audit transaction runner needs a TxRunner, a local audit log, and a logger")
	}
	return &AuditTxRunner{inner: inner, local: local, logger: logger}, nil
}

func (r *AuditTxRunner) InTx(ctx context.Context, opts db.TxOptions, fn func(ctx context.Context, tx db.Tx) error) error {
	pending := &pendingAudit{}
	if err := r.inner.InTx(context.WithValue(ctx, pendingAuditKey{}, pending), opts, fn); err != nil {
		return err
	}
	// The transaction has committed, so the caller's cancellation must not lose the redundant copy.
	appendCtx := context.WithoutCancel(ctx)
	for _, ev := range pending.take() {
		if err := r.local.Append(appendCtx, ev); err != nil {
			r.logger.ErrorContext(ctx, "appending a committed audit event to the local audit log failed",
				"audit_event_id", ev.ID, "action", ev.Action, FieldError, err)
		}
	}
	return nil
}
