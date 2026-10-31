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
	// Record writes ev to the outbox in the caller's transaction; an error must fail that transaction. tx must be the
	// transaction AuditTxRunner opened for ctx; after it commits, AuditTxRunner appends the same event to the local
	// audit log.
	Record(ctx context.Context, tx db.Tx, ev AuditEvent) error
}

// ErrNestedTx means a transaction was opened while ctx carries another open transaction of AuditTxRunner: the new
// transaction would commit on its own and could wait on the outer transaction's locks.
var ErrNestedTx = errors.New("observability: a transaction was opened inside another open transaction of the same context")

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

// Record fails unless tx is the transaction AuditTxRunner opened for ctx, so every recorded event reaches the local
// audit log exactly when its own transaction commits.
func (a *OutboxAuditor) Record(ctx context.Context, tx db.Tx, ev AuditEvent) error {
	pending := pendingAuditFrom(ctx)
	switch {
	case pending == nil:
		return fmt.Errorf("observability: audit event %s (%s) recorded outside a transaction of AuditTxRunner", ev.ID, ev.Action)
	case !pending.holds(tx):
		return fmt.Errorf("observability: audit event %s (%s) recorded in a transaction other than the open one AuditTxRunner opened for its context",
			ev.ID, ev.Action)
	}
	mirrored, err := a.appendOutbox(ctx, tx, ev)
	if err != nil {
		return err
	}
	pending.add(mirrored)
	return nil
}

// RecordAppended writes ev to the outbox in tx like Record, for an event the caller has already appended to the local
// audit log; no runner appends it there again. tx may come from any runner.
func (a *OutboxAuditor) RecordAppended(ctx context.Context, tx db.Tx, ev AuditEvent) error {
	_, err := a.appendOutbox(ctx, tx, ev)
	return err
}

// appendOutbox returns the event as the outbox payload carries it, which is what the local audit log mirrors.
func (a *OutboxAuditor) appendOutbox(ctx context.Context, tx db.Tx, ev AuditEvent) (AuditEvent, error) {
	message, err := ev.Proto()
	if err != nil {
		return AuditEvent{}, err
	}
	payload, err := proto.Marshal(message)
	if err != nil {
		return AuditEvent{}, fmt.Errorf("observability: encode audit event %s: %w", ev.ID, err)
	}
	mirrored, err := AuditEventFromProto(message)
	if err != nil {
		return AuditEvent{}, err
	}
	err = a.outbox.Append(ctx, tx, db.OutboxEvent{ID: ev.ID, Category: db.OutboxAudit, Name: AuditEventRecorded, Payload: payload})
	if err != nil {
		return AuditEvent{}, fmt.Errorf("observability: record audit event %s (%s): %w", ev.ID, ev.Action, err)
	}
	return mirrored, nil
}

type pendingAuditKey struct{}

// pendingAudit collects the events recorded in one transaction until it ends; fn may hand its context to other goroutines.
type pendingAudit struct {
	tx     db.Tx
	mu     sync.Mutex
	open   bool
	events []AuditEvent
}

func (p *pendingAudit) holds(tx db.Tx) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.open && p.tx == tx
}

func (p *pendingAudit) isOpen() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.open
}

func (p *pendingAudit) add(ev AuditEvent) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.events = append(p.events, ev)
}

func (p *pendingAudit) end() []AuditEvent {
	p.mu.Lock()
	defer p.mu.Unlock()
	events := p.events
	p.open, p.events = false, nil
	return events
}

func pendingAuditFrom(ctx context.Context) *pendingAudit {
	pending, _ := ctx.Value(pendingAuditKey{}).(*pendingAudit)
	return pending
}

// AuditTxRunner is the db.TxRunner that opens transactions for code that runs outside any transaction: the API
// server's RPC transactions and the controller's jobs. Modules and repositories get the joining runner built on it.
// Events that Auditor.Record writes in a transaction are appended to the local audit log once that transaction has
// committed or may have committed (db.ErrCommitOutcomeUnknown), and never when it rolls back. A failed append leaves
// the committed transaction alone; the local audit log counts it and fails readiness after repeated failures. Opening
// a transaction while ctx carries an open one fails with ErrNestedTx, except through Independent.
type AuditTxRunner struct {
	inner       db.TxRunner
	local       *LocalAuditLog
	logger      *slog.Logger
	independent bool
}

var _ db.TxRunner = (*AuditTxRunner)(nil)

func NewAuditTxRunner(inner db.TxRunner, local *LocalAuditLog, logger *slog.Logger) (*AuditTxRunner, error) {
	if inner == nil || local == nil || logger == nil {
		return nil, errors.New("observability: audit transaction runner needs a TxRunner, a local audit log, and a logger")
	}
	return &AuditTxRunner{inner: inner, local: local, logger: logger}, nil
}

// Independent returns a runner whose transactions commit on their own even while ctx carries an open transaction, for
// db.BatchRunner, whose items each commit separately. The events of each such transaction reach the local audit log
// when it commits.
func (r *AuditTxRunner) Independent() *AuditTxRunner {
	independent := *r
	independent.independent = true
	return &independent
}

func (r *AuditTxRunner) InTx(ctx context.Context, opts db.TxOptions, fn func(ctx context.Context, tx db.Tx) error) error {
	if outer := pendingAuditFrom(ctx); outer != nil && outer.isOpen() && !r.independent {
		return fmt.Errorf("%w: join it through the joining runner, or use AuditTxRunner.Independent for a transaction that must commit on its own", ErrNestedTx)
	}
	var pending *pendingAudit
	err := r.inner.InTx(ctx, opts, func(ctx context.Context, tx db.Tx) error {
		pending = &pendingAudit{tx: tx, open: true}
		return fn(context.WithValue(ctx, pendingAuditKey{}, pending), tx)
	})
	var events []AuditEvent
	if pending != nil {
		events = pending.end()
	}
	if err != nil && !errors.Is(err, db.ErrCommitOutcomeUnknown) {
		return err
	}
	// A copy of an event whose commit may not have taken effect is reconciled against audit_events by its id, whereas
	// a committed event missing from the local audit log is lost to it. The caller's cancellation must not lose either.
	appendCtx := context.WithoutCancel(ctx)
	for _, ev := range events {
		if appendErr := r.local.Append(appendCtx, ev); appendErr != nil {
			r.logger.ErrorContext(ctx, "appending a committed audit event to the local audit log failed",
				"audit_event_id", ev.ID, "action", ev.Action, FieldError, appendErr)
		}
	}
	return err
}
