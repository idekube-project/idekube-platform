// Package controller assembles the controller role of idekube-platform: the global lease and the leader-only tasks
// (audit dispatch, outbox cleanup and sampling, Idempotency-Key purge), and the outbox wake-up listener.
package controller

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/idekube-project/idekube-platform/internal/bootstrap"
	"github.com/idekube-project/idekube-platform/internal/core/db"
	"github.com/idekube-project/idekube-platform/internal/core/observability"
	"github.com/idekube-project/idekube-platform/internal/core/observability/service"
)

// idempotencyPurgeBatch bounds the expired Idempotency-Key records one purge transaction deletes.
const idempotencyPurgeBatch = 1000

const (
	taskAuditDispatcher  = "audit_dispatcher"
	taskOutboxCleanup    = "outbox_cleanup"
	taskOutboxSample     = "outbox_sample"
	taskIdempotencyPurge = "idempotency_purge"
)

type Controller struct {
	logger   *slog.Logger
	listener *db.OutboxListener
	leader   *leader
}

var _ bootstrap.Role = (*Controller)(nil)

// New builds the controller role on process, which must host the audit sinks.
func New(process *bootstrap.Process) (*Controller, error) {
	c := process.Config
	runner := process.TxRunner
	listener, err := db.NewOutboxListener(bootstrap.ListenDSN(c.DB), bootstrap.SessionConfig(c.DB.Session), db.OutboxListenerConfig{
		ReconnectMinBackoff: c.DB.Listener.ReconnectMinBackoff,
		ReconnectMaxBackoff: c.DB.Listener.ReconnectMaxBackoff,
		PingInterval:        c.DB.Listener.PingInterval,
	}, process.Registry, process.Logger)
	if err != nil {
		return nil, err
	}
	cursors, err := db.NewOutboxCursorStore(runner, process.Evidence, process.Registry)
	if err != nil {
		return nil, err
	}
	audit := c.Observability.Audit.Dispatcher
	dispatcher, err := service.NewDispatcher(runner, cursors, listener, process.AuditSinks, service.DispatcherConfig{
		BatchSize:   audit.BatchSize,
		Interval:    audit.Interval,
		MaxAttempts: audit.MaxAttempts,
	}, process.Registry, process.Logger)
	if err != nil {
		return nil, err
	}
	cleaner, err := db.NewOutboxCleaner(runner, db.OutboxCleanupConfig{BatchSize: c.DB.Outbox.CleanupBatchSize, RetentionFloor: c.DB.Outbox.RetentionFloor}, process.Registry)
	if err != nil {
		return nil, err
	}
	sampler, err := db.NewSampler(runner, process.Registry)
	if err != nil {
		return nil, err
	}
	failures := prometheus.NewCounterVec(prometheus.CounterOpts{
		Namespace: "idekube",
		Subsystem: "db",
		Name:      "maintenance_failures_total",
		Help:      "Failed rounds of the global lease holder's periodic database tasks, by task.",
	}, []string{"task"})
	if err := process.Registry.Register(failures); err != nil {
		return nil, err
	}
	periodic := periodicRunner{failures: failures, logger: process.Logger}
	sample := &outboxSample{sampler: sampler, sinks: dispatcher.SinkConsumers(), interval: c.DB.Outbox.SampleInterval, logger: process.Logger}
	tasks := []task{
		{name: taskAuditDispatcher, run: func(ctx context.Context) {
			if err := dispatcher.Run(ctx); err != nil {
				process.Logger.ErrorContext(ctx, "the audit dispatcher stopped", observability.FieldError, err)
			}
		}},
		periodic.task(taskOutboxCleanup, c.DB.Outbox.CleanupInterval, func(ctx context.Context) error {
			result, err := cleaner.Cleanup(ctx)
			process.Logger.DebugContext(ctx, "outbox cleanup round", "deleted", result.Deleted, "batches", result.Batches,
				"no_durable_consumer", result.NoDurableConsumer)
			return err
		}).withReset(cleaner.Reset),
		periodic.task(taskOutboxSample, c.DB.Outbox.SampleInterval, sample.run).withReset(sampler.Reset),
		periodic.task(taskIdempotencyPurge, c.DB.Idempotency.PurgeInterval, func(ctx context.Context) error {
			return purgeIdempotencyKeys(ctx, runner)
		}),
	}
	leases, err := db.NewLeaseStore(runner, process.Registry)
	if err != nil {
		return nil, err
	}
	lead, err := newLeader(leases, process.Instance, LeaseConfig{TTL: c.Controller.GlobalLease.TTL, RenewInterval: c.Controller.GlobalLease.RenewInterval},
		tasks, process.Logger)
	if err != nil {
		return nil, err
	}
	if err := process.Health.RegisterInformationalCheck("global-lease", lead.check); err != nil {
		return nil, err
	}
	return &Controller{logger: process.Logger, listener: listener, leader: lead}, nil
}

// Run listens for outbox wake-ups for the life of the process and leads while it holds the global lease. When ctx
// ends it stops the leader tasks and releases the lease before returning.
func (c *Controller) Run(ctx context.Context) error {
	var wg sync.WaitGroup
	var listenErr error
	wg.Go(func() { listenErr = c.listener.Run(ctx) })
	err := c.leader.Run(ctx)
	wg.Wait()
	return errors.Join(err, listenErr)
}

// Leading reports whether this replica holds the global lease and runs the leader tasks.
func (c *Controller) Leading() bool {
	return c.leader.Leading()
}

type periodicRunner struct {
	failures *prometheus.CounterVec
	logger   *slog.Logger
}

// task runs round at once and then every interval; a failed round is logged and counted, and the next one still runs.
func (r periodicRunner) task(name string, interval time.Duration, round func(ctx context.Context) error) task {
	failures := r.failures.WithLabelValues(name)
	return task{name: name, run: func(ctx context.Context) {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			if err := round(ctx); err != nil && ctx.Err() == nil {
				failures.Inc()
				r.logger.ErrorContext(ctx, "a leader task failed; it runs again at its next interval", "task", name, "interval", interval,
					observability.FieldError, err)
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}}
}

func purgeIdempotencyKeys(ctx context.Context, runner db.TxRunner) error {
	for {
		var purged int64
		err := runner.InTx(ctx, db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
			var err error
			purged, err = db.PurgeExpiredIdempotencyKeys(ctx, tx, idempotencyPurgeBatch)
			return err
		})
		if err != nil || purged < idempotencyPurgeBatch {
			return err
		}
	}
}

// outboxSample refreshes the outbox gauges and logs what needs an operator: a transaction that has held back the
// commit watermark for a whole interval, and audit sink cursors the configuration no longer names. unregistered is
// owned by the task's goroutine.
type outboxSample struct {
	sampler      *db.Sampler
	sinks        []string
	interval     time.Duration
	logger       *slog.Logger
	unregistered []string
}

func (s *outboxSample) run(ctx context.Context) error {
	report, err := s.sampler.Sample(ctx, s.sinks)
	if err != nil {
		return err
	}
	if blocker := report.Blocker; blocker != nil && time.Since(blocker.Started) >= s.interval {
		s.logger.WarnContext(ctx, "a long-running transaction holds back the outbox commit watermark", "database", blocker.Database,
			"application_name", blocker.ApplicationName, "started", blocker.Started, "prepared", blocker.Prepared)
	}
	if !slices.Equal(report.UnregisteredCursors, s.unregistered) {
		s.unregistered = report.UnregisteredCursors
		if len(s.unregistered) > 0 {
			s.logger.WarnContext(ctx, "audit sink cursors that the configuration no longer names hold back outbox cleanup; unregister them with idekube-platform admin outbox unregister-consumer",
				"consumers", s.unregistered)
		}
	}
	return nil
}
