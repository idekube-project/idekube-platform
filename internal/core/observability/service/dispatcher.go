// Package service is the service part of observability: it runs on the global lease holder or the server and may
// depend on the domain modules below it.
package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/idekube-project/idekube-platform/internal/core/db"
	"github.com/idekube-project/idekube-platform/internal/core/observability"
	sinkv1 "github.com/idekube-project/idekube-platform/internal/gen/idekube/plugin/audit/v1"
)

const (
	// DispatcherConsumer is the durable outbox cursor that moves audit events into audit_events.
	DispatcherConsumer = "audit.dispatcher"
	sinkConsumerPrefix = "audit.sink."
	// retryBackoffCap bounds the wait after consecutive failed passes of the dispatcher or of one sink.
	retryBackoffCap = 5 * time.Minute
)

var sinkNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// SinkConsumer is the durable outbox cursor of the external audit sink called name.
func SinkConsumer(name string) string {
	return sinkConsumerPrefix + name
}

type DispatcherConfig struct {
	// BatchSize bounds the outbox rows read per round.
	BatchSize int
	// Interval is the polling period without outbox wake-ups and the first retry backoff.
	Interval time.Duration
	// MaxAttempts is how often an external sink is offered the same batch before it is skipped; 0 retries forever.
	MaxAttempts int
}

func (c DispatcherConfig) validate() error {
	if c.BatchSize < 1 || c.Interval <= 0 || c.MaxAttempts < 0 {
		return fmt.Errorf("service: audit dispatcher config %+v needs batchSize >= 1, interval > 0, and maxAttempts >= 0", c)
	}
	return nil
}

// AuditSink is one enabled audit.sink.v1 plugin; Client is the decorated client process assembly builds.
type AuditSink struct {
	Name   string
	Client sinkv1.AuditSinkClient
}

// OutboxWakeups is satisfied by db.OutboxListener.
type OutboxWakeups interface {
	Subscribe(buffer int) (<-chan string, func(), error)
}

// Dispatcher moves audit events from the outbox into audit_events and delivers them to every external sink, each
// through its own durable cursor. Process assembly creates it once and calls Run only while it holds the global
// lease; Run returns when its context ends.
type Dispatcher struct {
	runner  db.TxRunner
	cursors db.OutboxCursor
	wakeups OutboxWakeups
	config  DispatcherConfig
	logger  *slog.Logger
	metrics *dispatcherMetrics
	sinks   []*sinkConsumer
	// registered and partitions are owned by the goroutine of the dispatcher loop.
	registered bool
	partitions partitionMaintenance

	mu      sync.Mutex
	running bool
}

func NewDispatcher(runner db.TxRunner, cursors db.OutboxCursor, wakeups OutboxWakeups, sinks []AuditSink, config DispatcherConfig,
	registerer prometheus.Registerer, logger *slog.Logger) (*Dispatcher, error) {
	if runner == nil || cursors == nil || wakeups == nil || registerer == nil || logger == nil {
		return nil, errors.New("service: audit dispatcher needs a TxRunner, an OutboxCursor, outbox wake-ups, a metrics registerer, and a logger")
	}
	if err := config.validate(); err != nil {
		return nil, err
	}
	consumers := make([]*sinkConsumer, 0, len(sinks))
	names := map[string]bool{}
	for _, sink := range sinks {
		if !sinkNamePattern.MatchString(sink.Name) || sink.Client == nil {
			return nil, fmt.Errorf("service: audit sink %q needs a name matching %s and a client", sink.Name, sinkNamePattern)
		}
		if names[sink.Name] {
			return nil, fmt.Errorf("service: audit sink %q is configured more than once", sink.Name)
		}
		names[sink.Name] = true
		consumers = append(consumers, &sinkConsumer{name: sink.Name, consumer: SinkConsumer(sink.Name), client: sink.Client})
	}
	metrics, err := newDispatcherMetrics(registerer, consumers)
	if err != nil {
		return nil, err
	}
	return &Dispatcher{
		runner:  runner,
		cursors: cursors,
		wakeups: wakeups,
		config:  config,
		logger:  logger,
		metrics: metrics,
		sinks:   consumers,
	}, nil
}

// SinkConsumers returns the durable cursors of the sinks this dispatcher delivers to, for db.Sampler.Sample.
func (d *Dispatcher) SinkConsumers() []string {
	consumers := make([]string, len(d.sinks))
	for i, sink := range d.sinks {
		consumers[i] = sink.consumer
	}
	return consumers
}

// Run dispatches until ctx ends and then returns nil. The dispatcher and every sink run on their own goroutine, so a
// failing sink delays neither audit_events nor the other sinks.
func (d *Dispatcher) Run(ctx context.Context) error {
	d.mu.Lock()
	if d.running {
		d.mu.Unlock()
		return errors.New("service: audit dispatcher is already running")
	}
	d.running = true
	d.mu.Unlock()
	defer func() {
		d.mu.Lock()
		d.running = false
		d.mu.Unlock()
	}()

	d.registered = false
	for _, sink := range d.sinks {
		sink.ready = false
	}
	var wg sync.WaitGroup
	wg.Go(func() { d.consume(ctx, DispatcherConsumer, d.dispatchPass) })
	for _, sink := range d.sinks {
		sink.setRunning(true)
		wg.Go(func() {
			defer sink.setRunning(false)
			d.consume(ctx, sink.consumer, func(ctx context.Context) error { return d.sinkPass(ctx, sink) })
		})
	}
	wg.Wait()
	return nil
}

// consume runs pass at start, on every outbox wake-up, and every interval until ctx ends. After a failed pass it
// waits out a backoff that doubles from interval up to retryBackoffCap and ignores wake-ups meanwhile.
func (d *Dispatcher) consume(ctx context.Context, consumer string, pass func(context.Context) error) {
	logger := d.logger.With("consumer", consumer)
	wake, unsubscribe, err := d.wakeups.Subscribe(d.config.BatchSize)
	if err != nil {
		logger.WarnContext(ctx, "outbox wake-ups are unavailable; polling every interval", observability.FieldError, err)
	} else {
		defer unsubscribe()
	}
	ticker := time.NewTicker(d.config.Interval)
	defer ticker.Stop()
	failures := 0
	for {
		err := pass(ctx)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			failures++
			backoff := retryBackoff(d.config.Interval, failures)
			logger.ErrorContext(ctx, "audit outbox consumer pass failed; retrying", "attempt", failures, "backoff", backoff, observability.FieldError, err)
			if !sleep(ctx, backoff) {
				return
			}
			continue
		}
		failures = 0
		select {
		case <-ctx.Done():
			return
		case _, open := <-wake:
			if !open {
				wake = nil
			}
			wake = drain(wake)
		case <-ticker.C:
		}
	}
}

func retryBackoff(interval time.Duration, failures int) time.Duration {
	backoff := interval
	for i := 1; i < failures && backoff < retryBackoffCap; i++ {
		backoff *= 2
	}
	return min(backoff, retryBackoffCap)
}

func sleep(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// drain discards buffered wake-ups: the pass that follows reads everything they announced. A closed channel becomes nil.
func drain(wake <-chan string) <-chan string {
	for wake != nil {
		select {
		case _, open := <-wake:
			if !open {
				return nil
			}
		default:
			return wake
		}
	}
	return nil
}

// untilStable repeats round until the position it returns stops moving, the durable-cursor convention: the
// position includes rows the filter dropped, so an unchanged position means nothing is left below the watermark.
func untilStable(ctx context.Context, round func(context.Context) (db.OutboxPosition, error)) error {
	var previous *db.OutboxPosition
	for {
		last, err := round(ctx)
		if err != nil {
			return err
		}
		if previous != nil && *previous == last {
			return nil
		}
		previous = &last
	}
}

func auditFilter() db.OutboxFilter {
	return db.OutboxFilter{Categories: []db.OutboxCategory{db.OutboxAudit}}
}
