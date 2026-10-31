package operator

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/idekube-project/idekube-platform/internal/bootstrap"
	"github.com/idekube-project/idekube-platform/internal/core/db"
	"github.com/idekube-project/idekube-platform/internal/core/observability"
	"github.com/idekube-project/idekube-platform/internal/core/observability/service"
)

const (
	ConsumerUnregisteredAction = "platform.outbox.consumer_unregistered"
	outboxConsumerResourceType = "outbox_consumer"
)

// ErrCursorMoved means the cursor advanced between reading it for the audit event and unregistering it: a running
// controller still delivers to the sink.
var ErrCursorMoved = errors.New("operator: the outbox cursor moved while it was being unregistered; is the sink still enabled on a running controller?")

// UnregisterConsumer deletes the durable outbox cursor of an audit sink the configuration no longer enables, so outbox
// cleanup stops waiting for it. The sink permanently misses every audit event after the cursor's position; the audit
// event records that position and the command prints it. The audit_events copy of the event commits in the
// transaction that deletes the cursor; when that transaction fails, a FAILURE event follows the event in both copies.
func (o *Operator) UnregisterConsumer(ctx context.Context, invocation Invocation, consumer, reason string) error {
	if strings.TrimSpace(reason) == "" {
		return errors.New("operator: --reason must say why the consumer is unregistered")
	}
	if err := o.checkUnregistrable(consumer); err != nil {
		return err
	}
	database, err := o.openDB(ctx)
	if err != nil {
		return err
	}
	defer database.Close()
	if err := database.CheckSchema(ctx); err != nil {
		return err
	}
	cursors, err := db.NewOutboxCursorStore(joiningRunner{inner: database}, bootstrap.EvidenceLogger(o.logger), o.registry)
	if err != nil {
		return err
	}
	var position db.OutboxPosition
	err = database.InTx(ctx, db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
		var readErr error
		position, readErr = cursors.CursorPosition(ctx, tx, consumer)
		return readErr
	})
	if err != nil {
		return err
	}

	ev := o.event(ConsumerUnregisteredAction, observability.AuditResource{Type: outboxConsumerResourceType, Name: consumer}, invocation,
		map[string]any{
			"consumer": consumer,
			"reason":   reason,
			"cursorPosition": map[string]any{
				"generation": position.Generation,
				"txid":       position.TxID,
				"id":         position.ID,
			},
		})
	if err := o.auditLocally(ctx, ev); err != nil {
		return err
	}
	err = database.InTx(ctx, db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
		ctx = context.WithValue(ctx, joinedTxKey{}, tx)
		current, err := cursors.CursorPosition(ctx, tx, consumer)
		if err != nil {
			return err
		}
		if current != position {
			return ErrCursorMoved
		}
		if err := o.auditor.RecordAppended(ctx, tx, ev); err != nil {
			return err
		}
		return cursors.Unregister(ctx, consumer)
	})
	if err != nil {
		return errors.Join(err, o.recordFailure(ctx, database, ev, bootstrap.FailureEvent(ev, err)))
	}
	return o.printf("unregistered outbox consumer %s\nmissing interval: every audit event after outbox position generation=%d txid=%d id=%q\naudit event: %s (%s)\n",
		consumer, position.Generation, position.TxID, position.ID, ev.ID, ev.Action)
}

// checkUnregistrable admits only audit sink cursors: the platform's own durable consumers register themselves again at
// startup, so unregistering one would only lose events. A sink the configuration enables would lose events too.
func (o *Operator) checkUnregistrable(consumer string) error {
	prefix := service.SinkConsumer("")
	name, isSink := strings.CutPrefix(consumer, prefix)
	if !isSink || name == "" {
		return fmt.Errorf("operator: %q is not an audit sink consumer; only the cursors of removed audit sinks (%s<name>) can be unregistered", consumer, prefix)
	}
	for _, sink := range o.config.Observability.Audit.Sinks {
		if sink.Enabled && sink.Name == name {
			return fmt.Errorf("operator: audit sink %q is enabled in observability.audit.sinks; remove or disable it and restart the controllers before unregistering %s",
				name, consumer)
		}
	}
	return nil
}

type joinedTxKey struct{}

// joiningRunner runs fn in the transaction the context carries, so a store's own InTx joins the caller's transaction.
type joiningRunner struct {
	inner db.TxRunner
}

func (r joiningRunner) InTx(ctx context.Context, opts db.TxOptions, fn func(ctx context.Context, tx db.Tx) error) error {
	if tx, ok := ctx.Value(joinedTxKey{}).(db.Tx); ok {
		return fn(ctx, tx)
	}
	return r.inner.InTx(ctx, opts, fn)
}
