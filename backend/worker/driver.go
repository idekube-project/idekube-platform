// Package worker is the boundary between the control plane and the clusters
// workspaces run on. The contract is the protobuf in proto/; an agent in each
// worker turns it into cluster objects.
package worker

import (
	"context"
	"slices"
	"sync"

	"github.com/idekube-project/idekube-platform/backend/core/text"

	"github.com/google/uuid"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
)

// Driver makes one worker's cluster match the given specs.
//
// Every method is idempotent and returns what it observes after acting, so
// the caller converges by calling again until the observation is the one it
// wants. Apply* never returns ABSENT; Delete* returns ABSENT once nothing is left.
// A stopped workspace keeps nothing in the cluster but its volumes.
type Driver interface {
	ApplyWorkspace(ctx context.Context, spec *workerv1.WorkspaceSpec) (*workerv1.Observation, error)
	DeleteWorkspace(ctx context.Context, id string) (*workerv1.Observation, error)
	ApplyVolume(ctx context.Context, spec *workerv1.VolumeSpec) (*workerv1.Observation, error)
	DeleteVolume(ctx context.Context, id string) (*workerv1.Observation, error)
}

// ErrUnreachable is returned for a worker no agent of which is connected to
// this replica.
var ErrUnreachable error = unreachable{}

type unreachable struct{}

func (unreachable) Error() string { return "the worker is not connected to this replica" }
func (unreachable) Public() (code, message string) {
	return "worker_unreachable", "the worker is not connected; it is tried again once it is"
}

type attached struct {
	worker uuid.UUID
	driver Driver
}

// Registry holds the drivers of the workers this replica reaches, one per
// connected agent. A worker may have several agents; any of them will do.
type Registry struct {
	mu       sync.Mutex
	drivers  []*attached
	next     int
	onAttach []func()
}

func NewRegistry() *Registry {
	return &Registry{}
}

// Attach makes driver reach worker until detach is called.
func (r *Registry) Attach(worker uuid.UUID, driver Driver) (detach func()) {
	entry := &attached{worker: worker, driver: driver}
	r.mu.Lock()
	r.drivers = append(r.drivers, entry)
	callbacks := slices.Clone(r.onAttach)
	r.mu.Unlock()
	for _, callback := range callbacks {
		callback()
	}
	return func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.drivers = slices.DeleteFunc(r.drivers, func(a *attached) bool { return a == entry })
	}
}

// OnAttach calls f whenever a driver attaches, e.g. to look for work now
// that more of it can be done here.
func (r *Registry) OnAttach(f func()) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.onAttach = append(r.onAttach, f)
}

// Get returns a driver of worker, taking turns between its agents.
func (r *Registry) Get(worker uuid.UUID) (Driver, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var drivers []Driver
	for _, a := range r.drivers {
		if a.worker == worker {
			drivers = append(drivers, a.driver)
		}
	}
	if len(drivers) == 0 {
		return nil, ErrUnreachable
	}
	r.next++
	return drivers[r.next%len(drivers)], nil
}

// Held lists the workers this replica reaches.
func (r *Registry) Held() []uuid.UUID {
	r.mu.Lock()
	defer r.mu.Unlock()
	held := []uuid.UUID{}
	for _, a := range r.drivers {
		if !slices.Contains(held, a.worker) {
			held = append(held, a.worker)
		}
	}
	return held
}

// Seen is an observation; the message is capped to what a row can hold.
func Seen(phase workerv1.Phase, message string) *workerv1.Observation {
	return &workerv1.Observation{Phase: phase, Message: text.Clip(message, 500)}
}
