package controller

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/idekube-project/idekube-platform/internal/core/db"
	"github.com/idekube-project/idekube-platform/internal/core/observability"
)

type LeaseConfig struct {
	TTL           time.Duration
	RenewInterval time.Duration
}

func (c LeaseConfig) validate() error {
	if c.TTL <= 0 || c.RenewInterval <= 0 || c.RenewInterval >= c.TTL {
		return errors.New("controller: the global lease needs a positive renew interval shorter than its TTL")
	}
	return nil
}

// task is one leader-only job; run returns soon after its context ends. reset, when set, runs after every task has
// stopped and withdraws the gauges the task exports, so a replica that no longer leads reports none of its last values.
type task struct {
	name  string
	run   func(ctx context.Context)
	reset func()
}

func (t task) withReset(reset func()) task {
	t.reset = reset
	return t
}

// leader holds the global lease and runs the leader-only tasks while, and only while, it holds it. Run's goroutine
// owns the lease; holder is read by health checks under mu.
type leader struct {
	store     db.LeaseStore
	replicaID string
	config    LeaseConfig
	tasks     []task
	logger    *slog.Logger

	mu     sync.Mutex
	holder string
}

func newLeader(store db.LeaseStore, replicaID string, config LeaseConfig, tasks []task, logger *slog.Logger) (*leader, error) {
	if store == nil || replicaID == "" || logger == nil {
		return nil, errors.New("controller: the global lease needs a lease store, a replica ID, and a logger")
	}
	if err := config.validate(); err != nil {
		return nil, err
	}
	return &leader{store: store, replicaID: replicaID, config: config, tasks: tasks, logger: logger}, nil
}

// Run tries to acquire the lease every renew interval and leads while it holds it. When ctx ends it stops the tasks,
// releases the lease, and returns nil.
func (l *leader) Run(ctx context.Context) error {
	ticker := time.NewTicker(l.config.RenewInterval)
	defer ticker.Stop()
	for {
		attempted := time.Now()
		holder, acquired, err := l.store.Acquire(ctx, db.GlobalLeaseName, l.replicaID, l.config.TTL)
		switch {
		case err != nil && ctx.Err() == nil:
			l.logger.WarnContext(ctx, "acquiring the global lease failed; retrying", observability.FieldError, err)
		case acquired:
			l.lead(ctx, holder, attempted, ticker.C)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

// lead runs the tasks until the lease is lost or ctx ends, and releases the lease after they stopped. A failed renewal
// keeps the tasks running only while the lease is certain to outlast the next attempt. renewedAt is when the last
// successful acquisition or renewal started, on the monotonic clock: the lease lasts at least until renewedAt plus the
// TTL, and the tasks never run past it.
func (l *leader) lead(ctx context.Context, holder string, renewedAt time.Time, tick <-chan time.Time) {
	l.setHolder(holder)
	defer l.setHolder("")
	l.logger.InfoContext(ctx, "acquired the global lease; starting the leader tasks", "holder", holder)
	tasksCtx, cancel := context.WithCancel(ctx)
	expired := make(chan struct{})
	// A timer rather than the renewal loop ends the tasks at expiry, so a renewal that does not return cannot extend them.
	expiry := time.AfterFunc(time.Until(renewedAt.Add(l.config.TTL)), func() {
		cancel()
		close(expired)
	})
	var wg sync.WaitGroup
	for _, t := range l.tasks {
		wg.Go(func() { t.run(tasksCtx) })
	}
	stop := func() {
		expiry.Stop()
		cancel()
		wg.Wait()
		l.resetTasks()
		l.release(ctx, holder)
	}
	for {
		select {
		case <-ctx.Done():
			stop()
			return
		case <-expired:
			l.logger.ErrorContext(ctx, "no renewal of the global lease succeeded before it may have expired; stopped the leader tasks",
				"holder", holder)
			stop()
			return
		case <-tick:
		}
		attempted := time.Now()
		renewed, err := l.renew(ctx, holder, renewedAt.Add(l.config.TTL))
		switch {
		case ctx.Err() != nil:
			continue
		case err == nil && renewed:
			if expiry.Stop() {
				renewedAt = attempted
				expiry.Reset(time.Until(renewedAt.Add(l.config.TTL)))
				continue
			}
			l.logger.ErrorContext(ctx, "renewed the global lease only after it may have expired; stopping the leader tasks", "holder", holder)
		case err == nil:
			l.logger.WarnContext(ctx, "lost the global lease; stopping the leader tasks", "holder", holder)
		case time.Since(renewedAt)+l.config.RenewInterval < l.config.TTL:
			l.logger.WarnContext(ctx, "renewing the global lease failed; retrying before it expires", "holder", holder, observability.FieldError, err)
			continue
		default:
			l.logger.ErrorContext(ctx, "renewing the global lease failed until it may have expired; stopping the leader tasks",
				"holder", holder, observability.FieldError, err)
		}
		stop()
		return
	}
}

// renew gives up after a renew interval, or at expires if that is sooner: a renewal that ends after the lease may have
// expired cannot keep the tasks running.
func (l *leader) renew(ctx context.Context, holder string, expires time.Time) (bool, error) {
	deadline := time.Now().Add(l.config.RenewInterval)
	if expires.Before(deadline) {
		deadline = expires
	}
	ctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	return l.store.Renew(ctx, db.GlobalLeaseName, holder, l.config.TTL)
}

func (l *leader) resetTasks() {
	for _, t := range l.tasks {
		if t.reset != nil {
			t.reset()
		}
	}
}

// release hands the lease over whenever this replica stops leading. After a lost renewal it is a no-op; after a
// renewal that failed, hung, or succeeded too late, it frees a lease the database may still hold for this acquisition.
// If it fails, the lease simply expires after its TTL.
func (l *leader) release(ctx context.Context, holder string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), l.config.TTL)
	defer cancel()
	if err := l.store.Release(ctx, db.GlobalLeaseName, holder); err != nil {
		l.logger.ErrorContext(ctx, "releasing the global lease failed; another replica takes over when it expires",
			"holder", holder, observability.FieldError, err)
		return
	}
	l.logger.InfoContext(ctx, "released the global lease", "holder", holder)
}

func (l *leader) setHolder(holder string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.holder = holder
}

// Leading reports whether this replica holds the global lease and runs the leader tasks.
func (l *leader) Leading() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.holder != ""
}

func (l *leader) check(context.Context) error {
	if l.Leading() {
		return nil
	}
	return errors.New("standby: this replica does not hold the global lease")
}
