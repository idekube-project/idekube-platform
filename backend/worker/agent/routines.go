package agent

import (
	"context"
	"time"

	"github.com/idekube-project/idekube-platform/backend/core/safe"
	"github.com/idekube-project/idekube-platform/backend/worker"
)

// routine is a feature's routine and what wakes it.
type routine struct {
	worker.Routine
	wake chan struct{}
}

// repeat runs a routine whenever the cluster's objects change and every so
// often besides, while this agent leads and the cluster is not held as it
// is, until ctx ends. One that fails or panics is tried again at its next
// turn.
func (a *Agent) repeat(ctx context.Context, r routine) {
	tick := time.NewTicker(r.Every)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-r.wake:
		case <-tick.C:
		}
		if !a.leading.Load() || a.Held() != "" || a.draining.Load() {
			continue
		}
		if err := safe.Do("routine "+r.Name, func() error { return r.Do(ctx) }); err != nil && ctx.Err() == nil {
			a.Log.Warn("a routine failed", "feature", r.Name, "error", err)
		}
	}
}
