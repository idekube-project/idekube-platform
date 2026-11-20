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
	r.Attach(one, older, []string{Workspace})
	detach := r.Attach(one, newer, []string{Workspace, Volume})
	r.Attach(other, driver{"other"}, []string{Volume})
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
	r.Attach(one, driver{"older"}, []string{Workspace})
	detach := r.Attach(one, driver{"newer"}, []string{Workspace, Volume})
	r.Attach(other, driver{"other"}, []string{Volume})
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
