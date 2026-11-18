// Package worker is the boundary between the control plane and the clusters
// workspaces run on. The contract is the protobuf in proto/; a driver turns
// it into cluster objects.
package worker

import (
	"context"
	"fmt"
	"sync"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
)

// Driver makes one cluster match the given specs.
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

// Registry maps cluster names to their drivers.
type Registry struct {
	mu      sync.RWMutex
	drivers map[string]Driver
}

func NewRegistry() *Registry {
	return &Registry{drivers: map[string]Driver{}}
}

func (r *Registry) Register(cluster string, driver Driver) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.drivers[cluster] = driver
}

func (r *Registry) Get(cluster string) (Driver, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	driver, ok := r.drivers[cluster]
	if !ok {
		return nil, fmt.Errorf("no driver for cluster %q", cluster)
	}
	return driver, nil
}

// Seen is an observation; the message is capped to what a row can hold.
func Seen(phase workerv1.Phase, message string) *workerv1.Observation {
	if runes := []rune(message); len(runes) > 500 {
		message = string(runes[:500])
	}
	return &workerv1.Observation{Phase: phase, Message: message}
}
