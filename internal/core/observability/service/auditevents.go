package service

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/idekube-project/idekube-platform/internal/core/db"
	"github.com/idekube-project/idekube-platform/internal/core/observability"
	auditv1 "github.com/idekube-project/idekube-platform/internal/gen/idekube/audit/v1"
)

const (
	ensurePartitionsSQL = "SELECT idk_audit_events_ensure_partitions($1::timestamptz[])"

	// Duplicates of an event share its id and time, so ON CONFLICT drops replays of the same event.
	insertAuditEventsSQL = `
		INSERT INTO audit_events (id, time, actor_type, actor_id, actor_ip, actor_user_agent, action, resource_type,
		                          resource_id, team_id, resource_name, outcome, details, request_id, trace_id)
		SELECT e.id, e.time, e.actor_type, e.actor_id, NULLIF(e.actor_ip, ''), NULLIF(e.actor_user_agent, ''), e.action,
		       e.resource_type, NULLIF(e.resource_id, ''), NULLIF(e.team_id, ''), NULLIF(e.resource_name, ''), e.outcome,
		       NULLIF(e.details, '')::jsonb, NULLIF(e.request_id, ''), NULLIF(e.trace_id, '')
		  FROM unnest($1::text[], $2::timestamptz[], $3::text[], $4::text[], $5::text[], $6::text[], $7::text[], $8::text[],
		              $9::text[], $10::text[], $11::text[], $12::text[], $13::text[], $14::text[], $15::text[])
		       AS e(id, time, actor_type, actor_id, actor_ip, actor_user_agent, action, resource_type, resource_id, team_id,
		            resource_name, outcome, details, request_id, trace_id)
		ON CONFLICT (id, time) DO NOTHING
		RETURNING action, outcome`
)

type storedEvent struct {
	action, outcome string
}

// partitionMaintenance schedules the creation of next month's partition: once a month after success, with backoff
// after a failure. Inserts never depend on it, since each round first creates the partitions its events need.
type partitionMaintenance struct {
	next     time.Time
	failures int
}

func (d *Dispatcher) dispatchPass(ctx context.Context) error {
	d.maintainPartitions(ctx)
	if !d.registered {
		if err := d.cursors.Register(ctx, DispatcherConsumer); err != nil {
			return err
		}
		d.registered = true
	}
	return untilStable(ctx, d.dispatchRound)
}

func (d *Dispatcher) dispatchRound(ctx context.Context) (db.OutboxPosition, error) {
	var last db.OutboxPosition
	var stored []storedEvent
	err := d.runner.InTx(ctx, db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
		events, pos, err := d.cursors.Next(ctx, tx, DispatcherConsumer, auditFilter(), d.config.BatchSize)
		if err != nil {
			return err
		}
		if stored, err = storeAuditEvents(ctx, tx, events); err != nil {
			return err
		}
		last = pos
		return d.cursors.Advance(ctx, tx, DispatcherConsumer, pos)
	})
	if err != nil {
		return db.OutboxPosition{}, fmt.Errorf("service: dispatch audit events: %w", err)
	}
	for _, ev := range stored {
		d.metrics.stored(ev.action, ev.outcome)
	}
	return last, nil
}

func (d *Dispatcher) maintainPartitions(ctx context.Context) {
	now := time.Now()
	if now.Before(d.partitions.next) {
		return
	}
	nextMonth := monthStart(now).AddDate(0, 1, 0)
	var created int
	err := d.runner.InTx(ctx, db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
		return tx.QueryRow(ctx, ensurePartitionsSQL, []time.Time{now, nextMonth}).Scan(&created)
	})
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		d.partitions.failures++
		backoff := retryBackoff(d.config.Interval, d.partitions.failures)
		d.partitions.next = now.Add(backoff)
		d.logger.ErrorContext(ctx, "creating the audit_events partitions of this and next month failed",
			"attempt", d.partitions.failures, "backoff", backoff, observability.FieldError, err)
		return
	}
	d.partitions = partitionMaintenance{next: nextMonth}
	if created > 0 {
		d.logger.InfoContext(ctx, "created audit_events partitions", "created", created)
	}
}

func monthStart(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
}

type auditEventColumns struct {
	id, actorType, actorID, actorIP, actorUserAgent, action, resourceType, resourceID, teamID, resourceName []string
	outcome, details, requestID, traceID                                                                    []string
	time                                                                                                    []time.Time
}

func (c *auditEventColumns) add(ev observability.AuditEvent) error {
	details := ""
	if len(ev.Details) > 0 {
		encoded, err := json.Marshal(ev.Details)
		if err != nil {
			return fmt.Errorf("service: encode details of audit event %s: %w", ev.ID, err)
		}
		details = string(encoded)
	}
	c.id = append(c.id, ev.ID)
	c.time = append(c.time, ev.Time)
	c.actorType = append(c.actorType, string(ev.Actor.Type))
	c.actorID = append(c.actorID, ev.Actor.ID)
	c.actorIP = append(c.actorIP, ev.Actor.IP)
	c.actorUserAgent = append(c.actorUserAgent, ev.Actor.UserAgent)
	c.action = append(c.action, ev.Action)
	c.resourceType = append(c.resourceType, ev.Resource.Type)
	c.resourceID = append(c.resourceID, ev.Resource.ID)
	c.teamID = append(c.teamID, ev.Resource.TeamID)
	c.resourceName = append(c.resourceName, ev.Resource.Name)
	c.outcome = append(c.outcome, string(ev.Outcome))
	c.details = append(c.details, details)
	c.requestID = append(c.requestID, ev.RequestID)
	c.traceID = append(c.traceID, ev.TraceID)
	return nil
}

func (c *auditEventColumns) args() []any {
	return []any{c.id, c.time, c.actorType, c.actorID, c.actorIP, c.actorUserAgent, c.action, c.resourceType, c.resourceID,
		c.teamID, c.resourceName, c.outcome, c.details, c.requestID, c.traceID}
}

// storeAuditEvents inserts the batch with one statement after creating any partition it needs.
func storeAuditEvents(ctx context.Context, tx db.Tx, events []db.OutboxEvent) ([]storedEvent, error) {
	if len(events) == 0 {
		return nil, nil
	}
	var columns auditEventColumns
	for _, row := range events {
		ev, _, err := decodeAuditEvent(row)
		if err != nil {
			return nil, err
		}
		if err := columns.add(ev); err != nil {
			return nil, err
		}
	}
	if _, err := tx.Exec(ctx, ensurePartitionsSQL, columns.time); err != nil {
		return nil, fmt.Errorf("service: create audit_events partitions: %w", err)
	}
	rows, err := tx.Query(ctx, insertAuditEventsSQL, columns.args()...)
	if err != nil {
		return nil, fmt.Errorf("service: insert into audit_events: %w", err)
	}
	defer rows.Close()
	var stored []storedEvent
	for rows.Next() {
		var ev storedEvent
		if err := rows.Scan(&ev.action, &ev.outcome); err != nil {
			return nil, fmt.Errorf("service: insert into audit_events: %w", err)
		}
		stored = append(stored, ev)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("service: insert into audit_events: %w", err)
	}
	return stored, nil
}

// decodeAuditEvent fails on a payload that is not a valid audit event of the row's id: such a row stops its consumer
// rather than being skipped, because skipping would lose an audit record.
func decodeAuditEvent(row db.OutboxEvent) (observability.AuditEvent, *auditv1.AuditEvent, error) {
	var message auditv1.AuditEvent
	if err := proto.Unmarshal(row.Payload, &message); err != nil {
		return observability.AuditEvent{}, nil, fmt.Errorf("service: decode audit outbox row %s (%s): %w", row.ID, row.Name, err)
	}
	ev, err := observability.AuditEventFromProto(&message)
	if err != nil {
		return observability.AuditEvent{}, nil, fmt.Errorf("service: audit outbox row %s: %w", row.ID, err)
	}
	if ev.ID != row.ID {
		return observability.AuditEvent{}, nil, fmt.Errorf("service: audit outbox row %s carries event id %s", row.ID, ev.ID)
	}
	return ev, &message, nil
}
