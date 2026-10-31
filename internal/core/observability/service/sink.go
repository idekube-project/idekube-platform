package service

import (
	"context"
	"fmt"
	"sync"
	"time"

	"google.golang.org/protobuf/types/known/emptypb"

	"github.com/idekube-project/idekube-platform/internal/core/db"
	"github.com/idekube-project/idekube-platform/internal/core/observability"
	auditv1 "github.com/idekube-project/idekube-platform/internal/gen/idekube/audit/v1"
	sinkv1 "github.com/idekube-project/idekube-platform/internal/gen/idekube/plugin/audit/v1"
)

// sinkConsumer delivers audit events to one external sink. Its batch, ready, and attempts fields are owned by the
// sink's goroutine; the lag collector reads running and pending under mu.
type sinkConsumer struct {
	name     string
	consumer string
	client   sinkv1.AuditSinkClient

	ready    bool
	batch    int
	attempts int

	mu      sync.Mutex
	running bool
	pending time.Time
}

// oldestPending reports the creation time of the oldest event read but not acknowledged, zero when caught up, and
// false while this replica does not deliver to the sink.
func (s *sinkConsumer) oldestPending() (time.Time, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pending, s.running
}

func (s *sinkConsumer) setOldestPending(t time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pending = t
}

func (s *sinkConsumer) setRunning(running bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.running, s.pending = running, time.Time{}
}

// sinkPass registers the sink's cursor and reads its batch limit once per run, then delivers until caught up.
func (d *Dispatcher) sinkPass(ctx context.Context, s *sinkConsumer) error {
	if !s.ready {
		if err := d.cursors.Register(ctx, s.consumer); err != nil {
			return err
		}
		descriptor, err := s.client.Describe(ctx, &emptypb.Empty{})
		if err != nil {
			return fmt.Errorf("service: describe audit sink %s: %w", s.name, err)
		}
		s.batch = d.config.BatchSize
		if limit := int(descriptor.GetMaxBatch()); limit > 0 && limit < s.batch {
			s.batch = limit
		}
		s.ready = true
	}
	err := untilStable(ctx, func(ctx context.Context) (db.OutboxPosition, error) { return d.sinkRound(ctx, s) })
	if err == nil {
		s.setOldestPending(time.Time{})
	}
	return err
}

// sinkRound reads a batch in one short transaction and delivers it outside any transaction: a plugin call inside one
// would hold back the outbox commit watermark for every consumer. The cursor advances only after the sink acknowledged
// the whole batch; replicas that overlap during a lease handover may deliver a batch twice, which the sink
// deduplicates by event id.
func (d *Dispatcher) sinkRound(ctx context.Context, s *sinkConsumer) (db.OutboxPosition, error) {
	var events []db.OutboxEvent
	var last db.OutboxPosition
	err := d.runner.InTx(ctx, db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
		var err error
		events, last, err = d.cursors.Next(ctx, tx, s.consumer, auditFilter(), s.batch)
		return err
	})
	if err != nil {
		return db.OutboxPosition{}, fmt.Errorf("service: read audit events for sink %s: %w", s.name, err)
	}
	if len(events) == 0 {
		return last, d.advance(ctx, s.consumer, last)
	}
	messages := make([]*auditv1.AuditEvent, len(events))
	for i, row := range events {
		if _, messages[i], err = decodeAuditEvent(row); err != nil {
			return db.OutboxPosition{}, err
		}
	}
	s.setOldestPending(events[0].CreatedAt)
	response, err := s.client.Deliver(ctx, &sinkv1.DeliverRequest{Events: messages})
	if err == nil && len(response.GetFailedIds()) == 0 {
		s.attempts = 0
		d.metrics.delivered(s.name, deliveryDelivered, len(events))
		s.setOldestPending(time.Time{})
		return last, d.advance(ctx, s.consumer, last)
	}
	failed := len(events)
	if err == nil {
		failed = len(response.GetFailedIds())
		err = fmt.Errorf("events %v were not delivered", response.GetFailedIds())
	}
	s.attempts++
	d.metrics.delivered(s.name, deliveryFailed, failed)
	if d.config.MaxAttempts == 0 || s.attempts < d.config.MaxAttempts {
		return db.OutboxPosition{}, fmt.Errorf("service: deliver %d audit events to sink %s (attempt %d): %w", len(events), s.name, s.attempts, err)
	}
	d.logger.ErrorContext(ctx, "skipping audit events an external sink did not accept within maxAttempts",
		"sink", s.name, "attempts", s.attempts, "first_event_id", events[0].ID, "last_event_id", events[len(events)-1].ID,
		"skipped", failed, observability.FieldError, err)
	s.attempts = 0
	d.metrics.delivered(s.name, deliveryDropped, failed)
	return last, d.advance(ctx, s.consumer, last)
}

func (d *Dispatcher) advance(ctx context.Context, consumer string, pos db.OutboxPosition) error {
	err := d.runner.InTx(ctx, db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
		return d.cursors.Advance(ctx, tx, consumer, pos)
	})
	if err != nil {
		return fmt.Errorf("service: advance %s: %w", consumer, err)
	}
	return nil
}
