package work

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

// queue holds items in memory; renew fails while broken.
type queue struct {
	mu       sync.Mutex
	due      []string
	broken   bool
	recorded map[string]error
	released []string
	started  chan struct{}
	cause    chan error
}

func newQueue(due ...string) *queue {
	return &queue{due: due, recorded: map[string]error{},
		started: make(chan struct{}, len(due)), cause: make(chan error, len(due))}
}

func (q *queue) Claim(_ context.Context, n int) ([]string, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	n = min(n, len(q.due))
	claimed := q.due[:n]
	q.due = q.due[n:]
	return claimed, nil
}

func (q *queue) Renew(_ context.Context, held []string) ([]string, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.broken {
		return nil, errors.New("the database is away")
	}
	return held, nil
}

func (q *queue) Do(ctx context.Context, _ string) error {
	q.started <- struct{}{}
	<-ctx.Done()
	q.cause <- context.Cause(ctx)
	return ctx.Err()
}

func (q *queue) Record(_ context.Context, item string, err error) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.recorded[item] = err
	return nil
}

func (q *queue) Release(_ context.Context, items []string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.released = append(q.released, items...)
	return nil
}

func (q *queue) Key(item string) string { return item }

func loop(q *queue, lease time.Duration) *Loop[string] {
	return New("test", Queue[string](q), func() int { return 4 }, lease,
		func(string) time.Duration { return time.Minute })
}

// An item whose lease cannot be renewed is cancelled before the lease may
// have run out, and nothing of it is recorded.
func TestAnItemStopsBeforeItsLeaseMayRunOut(t *testing.T) {
	q := newQueue("a")
	q.broken = true
	lease := 600 * time.Millisecond
	start := time.Now()
	done := make(chan struct{})
	go func() {
		_, _ = loop(q, lease).RunOnce(t.Context())
		close(done)
	}()
	if cause := <-q.cause; !errors.Is(cause, ErrLost) {
		t.Fatal("cancelled for", cause)
	}
	if took := time.Since(start); took >= lease {
		t.Fatal("cancelled after the lease may have run out:", took)
	}
	<-done
	if len(q.recorded) != 0 {
		t.Fatal("a lost item was recorded:", q.recorded)
	}
}

// A replica that stops gives its items a grace period, then hands them back.
func TestAStoppingLoopHandsItsItemsBack(t *testing.T) {
	q := newQueue("a", "b")
	l := loop(q, time.Minute)
	l.Grace = 50 * time.Millisecond
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		l.Run(ctx)
		close(done)
	}()
	for range 2 {
		<-q.started
	}
	stop()
	<-done
	if len(q.released) != 2 || len(q.recorded) != 0 {
		t.Fatal("released", q.released, "recorded", q.recorded)
	}
}

// renewing answers held items as they were asked about while it waited
type renewing struct {
	*queue
	asked  chan []string
	answer chan []string
}

func (r *renewing) Renew(_ context.Context, held []string) ([]string, error) {
	r.asked <- held
	return <-r.answer, nil
}

// An item that starts while a renewal is on its way, in a slot that freed,
// was not asked about: the renewal does not take it for lost.
func TestARenewalLeavesWhatStartedMeanwhile(t *testing.T) {
	held := &queue{recorded: map[string]error{}, started: make(chan struct{}, 2), cause: make(chan error, 2)}
	q := &renewing{queue: held, asked: make(chan []string), answer: make(chan []string)}
	l := New("test", Queue[string](q), func() int { return 4 }, time.Minute,
		func(string) time.Duration { return time.Minute })
	f := l.flight()
	f.start("a", time.Now())
	<-q.started
	renewed := make(chan struct{})
	go func() {
		f.renew(t.Context())
		close(renewed)
	}()
	<-q.asked
	f.start("b", time.Now())
	<-q.started
	q.answer <- []string{"a"}
	<-renewed
	f.mu.Lock()
	for _, r := range f.items {
		r.markDraining()
	}
	f.mu.Unlock()
	f.wg.Wait()
	for range 2 {
		if cause := <-q.cause; !errors.Is(cause, ErrShutdown) {
			t.Fatal("an item was cancelled for", cause)
		}
	}
}

type finishingQueue struct {
	*queue
	doGate     chan struct{}
	recordHold chan struct{}
	recording  chan struct{}
	doCalls    int
}

func (q *finishingQueue) Do(ctx context.Context, _ string) error {
	q.mu.Lock()
	q.doCalls++
	call := q.doCalls
	q.mu.Unlock()
	if call == 1 {
		<-q.doGate
		return nil
	}
	q.started <- struct{}{}
	<-ctx.Done()
	q.cause <- context.Cause(ctx)
	return ctx.Err()
}

func (q *finishingQueue) Record(_ context.Context, item string, err error) error {
	q.recording <- struct{}{}
	<-q.recordHold
	return q.queue.Record(context.Background(), item, err)
}

// A finishing goroutine whose key was already re-claimed in a new entry must
// not delete the newer entry from flight.items when its defer runs.
func TestFinishingItemDoesNotDeleteReclaimedEntry(t *testing.T) {
	base := &queue{recorded: map[string]error{}, started: make(chan struct{}, 2), cause: make(chan error, 2)}
	q := &finishingQueue{
		queue:      base,
		doGate:     make(chan struct{}),
		recordHold: make(chan struct{}),
		recording:  make(chan struct{}, 1),
	}
	l := New("test", Queue[string](q), func() int { return 4 }, time.Minute,
		func(string) time.Duration { return time.Minute })
	f := l.flight()

	f.start("a", time.Now())
	close(q.doGate)
	<-q.recording

	// Re-claim the same key while the first goroutine is still finishing Record.
	f.start("a", time.Now())
	<-q.started

	f.mu.Lock()
	second := f.items["a"]
	f.mu.Unlock()

	// Let the first goroutine finish and run its defer.
	close(q.recordHold)
	<-f.done

	f.mu.Lock()
	got := f.items["a"]
	f.mu.Unlock()
	if got != second {
		t.Fatalf("f.items[\"a\"] = %p, want active entry %p", got, second)
	}
	if size := f.size(); size != 1 {
		t.Fatalf("f.size() = %d, want 1", size)
	}

	second.markDraining()
	f.wg.Wait()
	if cause := <-q.cause; !errors.Is(cause, ErrShutdown) {
		t.Fatalf("second entry cancelled for %v, want ErrShutdown", cause)
	}
}

func TestItemStatePreventsDrainFromDiscardingFinishedWork(t *testing.T) {
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	entry := &inFlight[string]{item: "a", cancel: cancel}

	// Clean completion wins over a concurrent drain.
	if got := entry.settle(); got != itemFinishing {
		t.Fatalf("settle() = %v, want itemFinishing", got)
	}
	entry.markDraining()
	if got := itemState(entry.state.Load()); got != itemFinishing {
		t.Fatalf("state after markDraining on finishing item = %v, want itemFinishing", got)
	}
	if ctx.Err() != nil {
		t.Fatalf("markDraining cancelled an already-finishing item: %v", context.Cause(ctx))
	}

	// Lost lease supersedes draining.
	ctx2, cancel2 := context.WithCancelCause(context.Background())
	defer cancel2(nil)
	entry2 := &inFlight[string]{item: "b", cancel: cancel2}
	entry2.markDraining()
	entry2.markLost()
	if got := entry2.settle(); got != itemLost {
		t.Fatalf("settle() after drain+lost = %v, want itemLost", got)
	}
	_ = ctx2
}
