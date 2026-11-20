package worker

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
)

type driver struct{ name string }

func (driver) Apply(context.Context, *workerv1.Apply) (*workerv1.Observation, error) { return nil, nil }
func (driver) Delete(context.Context, *workerv1.Object) (*workerv1.Observation, error) {
	return nil, nil
}

// A resource goes to an agent of its worker that applies its kind; with
// none, the worker is unreachable, or its agents too old for it.
func TestAResourceGoesToAnAgentThatAppliesItsKind(t *testing.T) {
	r := NewRegistry()
	one, other := uuid.New(), uuid.New()
	if _, err := r.Get(one, Workspace); !errors.Is(err, ErrUnreachable) {
		t.Fatalf("got %v", err)
	}
	older, newer := driver{"older"}, driver{"newer"}
	r.Attach(one, "older", older, []string{Workspace})
	detach := r.Attach(one, "newer", newer, []string{Workspace, Volume})
	r.Attach(other, "other", driver{"other"}, []string{Volume})
	for range 4 {
		if got, err := r.Get(one, Volume); err != nil || got != newer {
			t.Fatalf("got %v, %v", got, err)
		}
	}
	detach()
	if _, err := r.Get(one, Volume); !errors.Is(err, ErrOutdated) {
		t.Fatalf("got %v", err)
	}
	if got, err := r.Get(one, Workspace); err != nil || got != older {
		t.Fatalf("got %v, %v", got, err)
	}
}

// A replica claims a worker's rows of a kind only while one of its agents
// here applies that kind.
func TestAWorkerIsHeldForTheKindsItsAgentsHereApply(t *testing.T) {
	r := NewRegistry()
	one, other := uuid.New(), uuid.New()
	r.Attach(one, "older", driver{"older"}, []string{Workspace})
	detach := r.Attach(one, "newer", driver{"newer"}, []string{Workspace, Volume})
	r.Attach(other, "other", driver{"other"}, []string{Volume})
	if got := r.Held(Workspace); len(got) != 1 || got[0] != one {
		t.Fatalf("workspaces held for %v", got)
	}
	if got := r.Held(Volume); len(got) != 2 {
		t.Fatalf("volumes held for %v", got)
	}
	detach()
	if got := r.Held(Volume); len(got) != 1 || got[0] != other {
		t.Fatalf("volumes held for %v once the newer agent left", got)
	}
}

// A newer driver of an agent instance replaces its older one at once,
// whose link may not yet be noticed dead.
func TestANewerDriverOfAnInstanceReplacesTheOlder(t *testing.T) {
	r := NewRegistry()
	one := uuid.New()
	detachStale := r.Attach(one, "agent-0", driver{"stale"}, []string{Workspace})
	r.Attach(one, "agent-0", driver{"fresh"}, []string{Workspace})
	for range 3 {
		if got, err := r.Get(one, Workspace); err != nil || got != (driver{"fresh"}) {
			t.Fatalf("got %v, %v", got, err)
		}
	}
	detachStale()
	if got, err := r.Get(one, Workspace); err != nil || got != (driver{"fresh"}) {
		t.Fatalf("the stale link's end detached the fresh one: %v, %v", got, err)
	}
}

// An agent that holds its cluster as it is is sent nothing: its worker's
// rows are not claimed here until it is resumed.
func TestAWorkerInMaintenanceIsSentNothing(t *testing.T) {
	r := NewRegistry()
	one := uuid.New()
	r.Attach(one, "agent-0", driver{"held"}, []string{Workspace})
	resumed := 0
	r.OnAttach(func() { resumed++ })
	r.Hold(one, "agent-0", true)
	if _, err := r.Get(one, Workspace); !errors.Is(err, ErrMaintenance) {
		t.Fatalf("got %v", err)
	}
	if got := r.Held(Workspace); len(got) != 0 {
		t.Fatalf("held %v", got)
	}
	r.Hold(one, "agent-0", false)
	if got := r.Held(Workspace); len(got) != 1 || resumed != 1 {
		t.Fatalf("held %v after a resume, woken %d times", got, resumed)
	}
}
