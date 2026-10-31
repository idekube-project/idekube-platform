package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"time"

	"github.com/idekube-project/idekube-platform/internal/config"
	"github.com/idekube-project/idekube-platform/internal/core/db"
	"github.com/idekube-project/idekube-platform/internal/core/observability"
)

// AuditRetry bounds recording audit events whose action has already happened: attempts repeat, the pause between them
// doubling from Backoff, until one commits or Budget has passed since the first.
type AuditRetry struct {
	Budget  time.Duration
	Backoff time.Duration
}

// AuditRetryConfig bounds the attempts by db.session.statementTimeout and paces them by
// observability.audit.dispatcher.interval, the first retry backoff of audit delivery.
func AuditRetryConfig(c *config.PlatformConfig) AuditRetry {
	return AuditRetry{Budget: c.DB.Session.StatementTimeout, Backoff: c.Observability.Audit.Dispatcher.Interval}
}

// RecordAppended records events, which the caller has already appended to the local audit log, in the outbox in one
// transaction of runner. The cancellation of ctx does not stop it, and a failed attempt is retried within retry. An
// event the outbox already holds counts as recorded: an earlier attempt whose commit was reported as failed, or the
// caller's own transaction, committed it.
func RecordAppended(ctx context.Context, runner db.TxRunner, auditor *observability.OutboxAuditor, retry AuditRetry, logger *slog.Logger,
	events ...observability.AuditEvent) error {
	if len(events) == 0 {
		return errors.New("bootstrap: no audit event to record")
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), retry.Budget)
	defer cancel()
	pending := slices.Clone(events)
	pause := retry.Backoff
	for attempt := 1; ; attempt++ {
		var recorded string
		err := runner.InTx(ctx, db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
			for _, ev := range pending {
				if err := auditor.RecordAppended(ctx, tx, ev); err != nil {
					if errors.Is(err, db.ErrOutboxEventExists) {
						recorded = ev.ID
					}
					return err
				}
			}
			return nil
		})
		if err == nil {
			return nil
		}
		if recorded != "" {
			logger.InfoContext(ctx, "the database already holds the audit event", "audit_event_id", recorded)
			pending = slices.DeleteFunc(pending, func(ev observability.AuditEvent) bool { return ev.ID == recorded })
			if len(pending) == 0 {
				return nil
			}
			continue
		}
		logger.WarnContext(ctx, "recording audit events in the database failed; retrying", "attempt", attempt, "retry_in", pause,
			"audit_event_id", pending[0].ID, observability.FieldError, err)
		timer := time.NewTimer(pause)
		select {
		case <-ctx.Done():
			timer.Stop()
			return fmt.Errorf("bootstrap: record audit event %s in the database: %d attempts within %s failed: %w", pending[0].ID, attempt, retry.Budget, err)
		case <-timer.C:
		}
		pause *= 2
	}
}

// FailureEvent reports that the action ev announced failed: a new event with its own id and time, outcome FAILURE, and
// ev's details plus the error.
func FailureEvent(ev observability.AuditEvent, cause error) observability.AuditEvent {
	failure := ev
	failure.ID = observability.NewAuditEventID()
	failure.Time = time.Now()
	failure.Outcome = observability.OutcomeFailure
	failure.Details = maps.Clone(ev.Details)
	if failure.Details == nil {
		failure.Details = map[string]any{}
	}
	failure.Details["error"] = cause.Error()
	return failure
}
