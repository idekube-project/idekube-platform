package agent

import (
	"context"
	"time"
)

// ungate lets gangs be scheduled once all their members' pods exist,
// whenever pods change and every minute besides. A member's pod that is
// made again, e.g. after its node failed, finds the others there and goes
// at once.
func (a *Agent) ungate(ctx context.Context) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-a.regate:
		case <-tick.C:
		}
		if !a.leading.Load() || a.Held() != "" {
			continue
		}
		if err := a.Cluster.Ungate(ctx); err != nil && ctx.Err() == nil {
			a.Log.Warn("letting gangs be scheduled failed", "error", err)
		}
	}
}
