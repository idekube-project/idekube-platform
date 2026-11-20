package kubernetes

import (
	"context"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/tools/leaderelection"
	"k8s.io/client-go/tools/leaderelection/resourcelock"
)

// Lead tells leading, until ctx ends, whether this agent leads its worker's
// agents in the cluster: the one that does alone removes orphans, checks the
// network, reports the inventory and configures sidecars, which the others
// would only repeat. Without a lease to hold, e.g. one agent run by hand, it
// leads.
func (d *Driver) Lead(ctx context.Context, identity string, leading func(bool)) {
	if d.agent.Lease == "" {
		leading(true)
		<-ctx.Done()
		return
	}
	lock := &resourcelock.LeaseLock{
		LeaseMeta:  metav1.ObjectMeta{Name: d.agent.Lease, Namespace: d.agent.Namespace},
		Client:     d.client.CoordinationV1(),
		LockConfig: resourcelock.ResourceLockConfig{Identity: identity},
	}
	for ctx.Err() == nil {
		leaderelection.RunOrDie(ctx, leaderelection.LeaderElectionConfig{
			Lock: lock, ReleaseOnCancel: true,
			LeaseDuration: 15 * time.Second, RenewDeadline: 10 * time.Second, RetryPeriod: 2 * time.Second,
			Callbacks: leaderelection.LeaderCallbacks{
				OnStartedLeading: func(context.Context) { leading(true) },
				OnStoppedLeading: func() { leading(false) },
			},
		})
	}
}
