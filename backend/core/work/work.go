// Package work runs leased work items, the jobs of the queue and the rows
// reconcilers converge, on a number of slots per replica.
//
// A queue leases items to a replica; the loop renews the leases while the
// items run and cancels an item whose lease it may have lost, so that work
// never goes on past its lease, when another replica may hold it. A slot
// that frees is filled at once: a slow item delays no other. On shutdown the
// loop gives in-flight items a grace period, then cancels them and hands
// them back to the queue, due at once.
package work

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"sync"
	"sync/atomic"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/idekube-project/idekube-platform/backend/core/logging"
	"github.com/idekube-project/idekube-platform/backend/core/safe"
)

var (
	// ErrLost cancels an item whose lease another replica may hold by now.
	ErrLost = errors.New("the lease was lost")
	// ErrShutdown cancels an item when the replica stops.
	ErrShutdown = errors.New("the replica is shutting down")
	// ErrTimeout cancels an item that ran longer than it may.
	ErrTimeout = errors.New("the work took too long")
)

var (
	running = prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "idekube_work_running", Help: "Items a loop runs on this replica",
	}, []string{"loop"})
	finished = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "idekube_work_items_total",
		Help: "Items a loop ran, by outcome: done, failed, lost (its lease) or released (on shutdown)",
	}, []string{"loop", "outcome"})
	took = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name: "idekube_work_duration_seconds", Help: "How long items ran",
		Buckets: []float64{.05, .25, 1, 5, 15, 60, 300, 1800},
	}, []string{"loop"})
	// Metrics are the loops' metrics. Every registry of the process may
	// register them.
	Metrics = []prometheus.Collector{running, finished, took}
)

// Queue is where a loop takes its items from and records them back.
type Queue[T any] interface {
	// Claim leases up to n due items.
	Claim(ctx context.Context, n int) ([]T, error)
	// Renew extends the leases of held items and returns those still held.
	Renew(ctx context.Context, held []T) ([]T, error)
	// Do does an item's work; ctx ends when the item is cancelled.
	Do(ctx context.Context, item T) error
	// Record keeps what Do returned, unless the lease was lost meanwhile.
	Record(ctx context.Context, item T, err error) error
	// Release hands items back, due at once, as if never claimed.
	Release(ctx context.Context, items []T) error
	// Key tells held items apart.
	Key(item T) string
}

type Loop[T any] struct {
	Name  string
	Queue Queue[T]
	// How many items run at once; read whenever slots are filled.
	Slots func() int
	// How long a lease lasts once claimed or renewed.
	Lease time.Duration
	// How long an item may run, whatever its lease.
	Timeout func(T) time.Duration
	// How often to look for due items without being woken.
	Poll time.Duration
	// How long in-flight items may finish once the replica stops.
	Grace time.Duration

	wake, check chan struct{}
	log         *slog.Logger
}

func New[T any](name string, queue Queue[T], slots func() int, lease time.Duration, timeout func(T) time.Duration) *Loop[T] {
	return &Loop[T]{
		Name: name, Queue: queue, Slots: slots, Lease: lease, Timeout: timeout,
		Poll: 10 * time.Second, Grace: 15 * time.Second,
		wake: make(chan struct{}, 1), check: make(chan struct{}, 1), log: logging.For(name),
	}
}

// Wake has the loop look for due items now.
func (l *Loop[T]) Wake(context.Context) error {
	signal(l.wake)
	return nil
}

// Check has the loop renew its leases now, e.g. because one was cancelled.
func (l *Loop[T]) Check(context.Context) error {
	signal(l.check)
	return nil
}

func signal(c chan struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}

// itemState is the explicit lifecycle state of a leased item in flight.
type itemState int32

const (
	itemRunning   itemState = iota // Do is running under an active lease
	itemFinishing                  // Do completed cleanly; recording outcome
	itemDraining                   // cancelled by shutdown drain; will be released
	itemLost                       // lease lost; work will be discarded
)

// inFlight is an item in flight.
type inFlight[T any] struct {
	item   T
	cancel context.CancelCauseFunc
	// Cancels the item shortly before its lease may run out, unless a
	// renewal pushes it back first.
	deadline *time.Timer
	state    atomic.Int32
}

// markLost transitions Running or Draining -> Lost and cancels the item.
// Once Finishing is entered, DB fencing (claims/attempts) arbitrates Record.
func (r *inFlight[T]) markLost() {
	for {
		cur := itemState(r.state.Load())
		if cur == itemLost || cur == itemFinishing {
			return
		}
		if r.state.CompareAndSwap(int32(cur), int32(itemLost)) {
			r.cancel(ErrLost)
			return
		}
	}
}

// markDraining transitions Running -> Draining and cancels the item for release.
// An item that already finished Do (itemFinishing) or lost its lease (itemLost) is untouched.
func (r *inFlight[T]) markDraining() {
	if r.state.CompareAndSwap(int32(itemRunning), int32(itemDraining)) {
		r.cancel(ErrShutdown)
	}
}

// settle transitions Running -> Finishing when Do returns and reports the
// terminal disposition (Finishing, Draining, or Lost).
func (r *inFlight[T]) settle() itemState {
	if r.state.CompareAndSwap(int32(itemRunning), int32(itemFinishing)) {
		return itemFinishing
	}
	return itemState(r.state.Load())
}

// flight is what a loop runs at a time.
type flight[T any] struct {
	l     *Loop[T]
	mu    sync.Mutex
	items map[string]*inFlight[T]
	wg    sync.WaitGroup
	done  chan struct{}
}

func (l *Loop[T]) flight() *flight[T] {
	return &flight[T]{l: l, items: map[string]*inFlight[T]{}, done: make(chan struct{}, 1)}
}

func (f *flight[T]) size() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.items)
}

// claim fills free slots.
func (f *flight[T]) claim(ctx context.Context) (int, error) {
	free := f.l.Slots() - f.size()
	if free <= 0 {
		return 0, nil
	}
	sent := time.Now()
	items, err := f.l.Queue.Claim(ctx, free)
	if err != nil {
		return 0, err
	}
	for _, item := range items {
		f.start(item, sent)
	}
	return len(items), nil
}

// left is how long an item may still run on a lease claimed or renewed by
// a statement sent at sent: the lease less a margin for the clocks and the
// statement's own way back.
func (l *Loop[T]) left(sent time.Time) time.Duration {
	return l.Lease - l.Lease/6 - time.Since(sent)
}

func (f *flight[T]) start(item T, sent time.Time) {
	ctx, cancel := context.WithCancelCause(context.Background())
	key := f.l.Queue.Key(item)
	entry := &inFlight[T]{item: item, cancel: cancel}
	entry.deadline = time.AfterFunc(f.l.left(sent), entry.markLost)
	f.mu.Lock()
	f.items[key] = entry
	f.mu.Unlock()
	f.wg.Go(func() {
		defer func() {
			entry.deadline.Stop()
			f.mu.Lock()
			if f.items[key] == entry {
				delete(f.items, key)
			}
			f.mu.Unlock()
			cancel(nil)
			signal(f.done)
		}()
		f.l.process(ctx, entry)
	})
}

// process does an item, then records it, releases it or lets it go.
func (l *Loop[T]) process(ctx context.Context, entry *inFlight[T]) {
	item := entry.item
	gauge := running.WithLabelValues(l.Name)
	gauge.Inc()
	defer gauge.Dec()
	start := time.Now()
	timed, stop := context.WithTimeoutCause(ctx, l.Timeout(item), ErrTimeout)
	err := safe.Do(l.Name, func() error { return l.Queue.Do(timed, item) })
	stop()
	took.WithLabelValues(l.Name).Observe(time.Since(start).Seconds())
	// Recording outlives the replica's shutdown, briefly.
	record, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	switch entry.settle() {
	case itemLost:
		finished.WithLabelValues(l.Name, "lost").Inc()
		l.log.Warn("work let go: its lease was lost", "item", l.Queue.Key(item))
	case itemDraining:
		finished.WithLabelValues(l.Name, "released").Inc()
		if err := l.Queue.Release(record, []T{item}); err != nil {
			l.log.Error("handing work back failed", "item", l.Queue.Key(item), "error", err)
		}
	case itemFinishing:
		outcome := "done"
		if err != nil {
			outcome = "failed"
		}
		finished.WithLabelValues(l.Name, outcome).Inc()
		if err != nil && errors.Is(context.Cause(timed), ErrTimeout) {
			err = errors.Join(ErrTimeout, err)
		}
		if err := l.Queue.Record(record, item, err); err != nil {
			l.log.Error("recording work failed", "item", l.Queue.Key(item), "error", err)
		}
	}
}

// renew extends the leases of the items in flight, pushing their deadlines
// back, and cancels those that are no longer held. A renewal that fails
// leaves each item the deadline of the last that succeeded.
func (f *flight[T]) renew(ctx context.Context) {
	f.mu.Lock()
	// What this round renews: an item that starts meanwhile, in a slot that
	// freed, was not asked about and is left alone.
	round := maps.Clone(f.items)
	held := make([]T, 0, len(round))
	for _, r := range round {
		held = append(held, r.item)
	}
	f.mu.Unlock()
	if len(held) == 0 {
		return
	}
	sent := time.Now()
	still, err := f.l.Queue.Renew(ctx, held)
	f.mu.Lock()
	defer f.mu.Unlock()
	if err != nil {
		if ctx.Err() == nil {
			f.l.log.Warn("renewing leases failed", "error", err)
		}
		return
	}
	kept := map[string]bool{}
	for _, item := range still {
		kept[f.l.Queue.Key(item)] = true
	}
	for key, r := range round {
		switch {
		case f.items[key] != r:
		case !kept[key]:
			r.markLost()
		case r.deadline.Stop():
			r.deadline.Reset(f.l.left(sent))
		}
	}
}

// supervise renews leases until stop closes, or at once when checked.
func (f *flight[T]) supervise(ctx context.Context, stop <-chan struct{}) {
	ticker := time.NewTicker(f.l.Lease / 3)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
		case <-f.l.check:
		}
		f.renew(ctx)
	}
}

// drain lets the items in flight finish within Grace, then cancels them for
// the queue to have them back.
func (f *flight[T]) drain() {
	finished := make(chan struct{})
	go func() {
		f.wg.Wait()
		close(finished)
	}()
	select {
	case <-finished:
		return
	case <-time.After(f.l.Grace):
	}
	f.mu.Lock()
	for _, r := range f.items {
		r.markDraining()
	}
	f.mu.Unlock()
	<-finished
}

// Run claims and runs items until ctx ends, then drains them.
func (l *Loop[T]) Run(ctx context.Context) {
	f := l.flight()
	stop := make(chan struct{})
	var supervising sync.WaitGroup
	supervising.Go(func() { f.supervise(context.WithoutCancel(ctx), stop) })
	defer func() {
		f.drain()
		close(stop)
		supervising.Wait()
	}()
	for ctx.Err() == nil {
		n, err := f.claim(ctx)
		if err != nil && ctx.Err() == nil {
			l.log.Error("claiming work failed", "error", err)
		}
		if n > 0 && f.size() < l.Slots() {
			continue
		}
		select {
		case <-ctx.Done():
		case <-l.wake:
		case <-f.done:
		case <-time.After(l.Poll):
		}
	}
}

// RunOnce claims what the slots have room for, runs it and waits for it;
// it returns how many items it claimed. Tests drive loops with it.
func (l *Loop[T]) RunOnce(ctx context.Context) (int, error) {
	f := l.flight()
	n, err := f.claim(ctx)
	if err != nil || n == 0 {
		return n, err
	}
	stop := make(chan struct{})
	var supervising sync.WaitGroup
	supervising.Go(func() { f.supervise(ctx, stop) })
	f.wg.Wait()
	close(stop)
	supervising.Wait()
	return n, nil
}
