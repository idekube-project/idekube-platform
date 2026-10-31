package controller

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/idekube-project/idekube-platform/internal/core/db"
)

const (
	testRenewInterval = 20 * time.Millisecond
	testTTL           = 200 * time.Millisecond
	waitLimit         = 5 * time.Second
)

// fakeLeases scripts the lease store: acquire and renew answer each call; holder is what Acquire hands out.
type fakeLeases struct {
	mu       sync.Mutex
	acquire  func(call int) (bool, error)
	renew    func(call int) (bool, error)
	acquires int
	renews   int
	released []string
	// releasedWhileRunning records whether a task was still running at Release.
	releasedWhileRunning bool
	tasks                *taskProbe
}

var _ db.LeaseStore = (*fakeLeases)(nil)

func (f *fakeLeases) Acquire(_ context.Context, name, replicaID string, _ time.Duration) (string, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.acquires++
	ok, err := f.acquire(f.acquires)
	if name != db.GlobalLeaseName || err != nil || !ok {
		return "", false, err
	}
	return replicaID + "/nonce", true, nil
}

func (f *fakeLeases) Renew(_ context.Context, _, _ string, _ time.Duration) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.renews++
	return f.renew(f.renews)
}

func (f *fakeLeases) Release(_ context.Context, _, holder string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.released = append(f.released, holder)
	f.releasedWhileRunning = f.tasks.isRunning()
	return nil
}

func (f *fakeLeases) snapshot() (acquires int, released []string, whileRunning bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.acquires, append([]string(nil), f.released...), f.releasedWhileRunning
}

// taskProbe is a leader task that records when it starts and stops.
type taskProbe struct {
	mu      sync.Mutex
	running bool
	starts  int
	stopped []time.Time
}

func (p *taskProbe) task() task {
	return task{name: "probe", run: func(ctx context.Context) {
		p.mu.Lock()
		p.running, p.starts = true, p.starts+1
		p.mu.Unlock()
		<-ctx.Done()
		p.mu.Lock()
		p.running, p.stopped = false, append(p.stopped, time.Now())
		p.mu.Unlock()
	}}
}

func (p *taskProbe) isRunning() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.running
}

func (p *taskProbe) counts() (starts, stops int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.starts, len(p.stopped)
}

func always(ok bool, err error) func(int) (bool, error) {
	return func(int) (bool, error) { return ok, err }
}

func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(waitLimit)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting until %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

func startLeader(t *testing.T, leases *fakeLeases) (*leader, *taskProbe, func()) {
	t.Helper()
	probe := &taskProbe{}
	leases.tasks = probe
	l, err := newLeader(leases, "replica-a", LeaseConfig{TTL: testTTL, RenewInterval: testRenewInterval}, []task{probe.task()}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- l.Run(ctx) }()
	stop := func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("Run = %v, want nil", err)
			}
		case <-time.After(waitLimit):
			t.Fatal("Run did not return after cancellation")
		}
	}
	t.Cleanup(cancel)
	return l, probe, stop
}

func TestStandbyNeverRunsLeaderTasks(t *testing.T) {
	for name, acquire := range map[string]func(int) (bool, error){
		"lease held elsewhere": always(false, nil),
		"database unavailable": always(false, errors.New("connection refused")),
	} {
		t.Run(name, func(t *testing.T) {
			leases := &fakeLeases{acquire: acquire, renew: always(true, nil)}
			l, probe, stop := startLeader(t, leases)
			waitUntil(t, "several acquisition attempts", func() bool { n, _, _ := leases.snapshot(); return n >= 5 })
			if starts, _ := probe.counts(); starts != 0 || l.Leading() || l.check(context.Background()) == nil {
				t.Fatalf("standby: starts = %d, leading = %v; want no task and a failing lease check", starts, l.Leading())
			}
			stop()
			if _, released, _ := leases.snapshot(); len(released) != 0 {
				t.Fatalf("a standby released %v", released)
			}
		})
	}
}

// Losing the lease stops the leader tasks at once, and the replica competes for the lease again.
func TestLeaderStopsTasksWhenTheLeaseIsLost(t *testing.T) {
	tests := []struct {
		name  string
		renew func(int) (bool, error)
	}{
		{"renewal rejected", always(false, nil)},
		{"renewals fail until the lease may have expired", always(false, errors.New("timeout"))},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			leases := &fakeLeases{acquire: func(call int) (bool, error) { return call == 1, nil }, renew: tt.renew}
			acquired := time.Now()
			l, probe, stop := startLeader(t, leases)
			waitUntil(t, "the tasks stop", func() bool { _, stops := probe.counts(); return stops == 1 })
			probe.mu.Lock()
			stoppedAfter := probe.stopped[0].Sub(acquired)
			probe.mu.Unlock()
			if stoppedAfter >= testTTL {
				t.Errorf("tasks stopped %s after acquisition, not before the %s lease could expire", stoppedAfter, testTTL)
			}
			waitUntil(t, "a new acquisition attempt", func() bool { n, _, _ := leases.snapshot(); return n >= 2 })
			if l.Leading() {
				t.Error("still leading after losing the lease")
			}
			stop()
			if starts, _ := probe.counts(); starts != 1 {
				t.Errorf("tasks started %d times, want 1", starts)
			}
		})
	}
}

func TestTransientRenewalFailureKeepsLeading(t *testing.T) {
	leases := &fakeLeases{
		acquire: always(true, nil),
		renew: func(call int) (bool, error) {
			if call == 2 {
				return false, errors.New("blip")
			}
			return true, nil
		},
	}
	l, probe, stop := startLeader(t, leases)
	waitUntil(t, "renewals past the failure", func() bool { leases.mu.Lock(); defer leases.mu.Unlock(); return leases.renews >= 6 })
	if _, stops := probe.counts(); stops != 0 || !l.Leading() || l.check(context.Background()) != nil {
		t.Fatalf("stops = %d, leading = %v after one failed renewal; want the tasks to keep running", stops, l.Leading())
	}
	stop()
}

// Shutdown stops every leader task before it releases the lease, so a successor never overlaps with them.
func TestShutdownStopsTasksThenReleasesTheLease(t *testing.T) {
	leases := &fakeLeases{acquire: always(true, nil), renew: always(true, nil)}
	l, probe, stop := startLeader(t, leases)
	waitUntil(t, "leadership", l.Leading)
	stop()
	_, released, whileRunning := leases.snapshot()
	if len(released) != 1 || released[0] != "replica-a/nonce" || whileRunning {
		t.Fatalf("released %v (tasks running: %v), want one release of replica-a/nonce after the tasks stopped", released, whileRunning)
	}
	if starts, stops := probe.counts(); starts != 1 || stops != 1 || l.Leading() {
		t.Fatalf("starts = %d, stops = %d, leading = %v", starts, stops, l.Leading())
	}
}

func TestLeaseConfigMustRenewBeforeExpiry(t *testing.T) {
	for _, config := range []LeaseConfig{{TTL: time.Second}, {RenewInterval: time.Second}, {TTL: time.Second, RenewInterval: time.Second}} {
		if _, err := newLeader(&fakeLeases{}, "r", config, nil, slog.New(slog.DiscardHandler)); err == nil {
			t.Errorf("newLeader accepted %+v", config)
		}
	}
}
