package agent

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/idekube-project/idekube-platform/backend/worker"
)

func TestSidecarQueueMovesAndCancelsIndexedRetries(t *testing.T) {
	q := newSidecarQueue(8, nil)
	now := time.Now()
	needs := func(worker.SidecarTarget) bool { return true }
	one := worker.SidecarTarget{Workspace: "a", Container: "one"}
	two := worker.SidecarTarget{Workspace: "b", Container: "two"}
	q.applyDelta([]worker.SidecarTarget{one, two}, nil, needs)
	pop := func(want worker.SidecarTarget) {
		t.Helper()
		got, _, ok := q.pop(now)
		if !ok || got.Workspace != want.Workspace || got.Starting != want.Starting {
			t.Fatalf("got %q starting=%t, wanted %q starting=%t", got.Workspace, got.Starting, want.Workspace, want.Starting)
		}
	}
	pop(one)
	pop(two)
	urgent := one
	urgent.Starting = true
	q.applyDelta([]worker.SidecarTarget{urgent, urgent}, nil, needs)
	if q.lanes[laneStarting].depth() != 1 || q.wakeCountLocked() != 0 {
		t.Fatal("in-flight promotion must be counted once but cannot be dispatched")
	}
	q.done(one, errors.New("failed"), now)
	q.done(two, errors.New("failed"), now.Add(-pushRetryMin/2))
	if _, wait, ok := q.pop(now); ok || wait != pushRetryMin/2 {
		t.Fatalf("expected earlier background deadline, got ok=%t wait=%s", ok, wait)
	}
	q.applyDelta([]worker.SidecarTarget{one}, nil, needs)
	q.applyDelta(nil, []string{two.Workspace}, needs)
	if q.lanes[laneStarting].depth() != 0 || q.lanes[laneSteady].depth() != 1 {
		t.Fatal("moving a retry or removing its neighbour left an extra entry")
	}
	if _, wait, ok := q.pop(now); ok || wait != pushRetryMin {
		t.Fatalf("expected remaining retry deadline, got ok=%t wait=%s", ok, wait)
	}
	now = now.Add(pushRetryMin)
	pop(one)
	q.applyDelta([]worker.SidecarTarget{urgent}, nil, needs)
	q.done(one, nil, now)
	pop(urgent)
	q.clear()
	q.done(urgent, errors.New("gone"), now)
	if q.bgInFlight != 0 || len(q.entries) > 0 || q.lanes[laneStarting].depth()+q.lanes[laneSteady].depth() != 0 {
		t.Fatal("queue did not drain")
	}
}

func BenchmarkSidecarQueue(b *testing.B) {
	for _, n := range []int{1000, 5000} {
		targets := make([]worker.SidecarTarget, n)
		for i := range targets {
			targets[i].Workspace = fmt.Sprint(i)
		}
		for _, full := range []bool{true, false} {
			b.Run(fmt.Sprintf("N=%d/full=%t", n, full), func(b *testing.B) {
				q := newSidecarQueue(48, nil)
				now := time.Now()
				q.enqueue(targets, func(worker.SidecarTarget) bool { return false })
				needsPush := func(worker.SidecarTarget) bool { return true }
				b.ReportAllocs()
				for b.Loop() {
					count := 1
					if full {
						q.enqueue(targets, needsPush)
						count = n
					} else {
						q.applyDelta(targets[:1], nil, needsPush)
					}
					for range count {
						target, _, ok := q.pop(now)
						if !ok {
							b.Fatal("missing queued target")
						}
						q.done(target, nil, now)
					}
				}
			})
		}
	}
}
