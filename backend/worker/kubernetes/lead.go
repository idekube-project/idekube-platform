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
// network, reports the inventory, checks sidecar TLS renewals and upgrades the
// agents, which the others would only repeat. It stands only while eligible,
// and hands the lease back as soon as it no longer is, e.g. once it lost its
// link or leaves. Without a lease to hold, e.g. one agent run by hand, it leads.
func (d *Driver) Lead(ctx context.Context, identity string, eligible func() bool, leading func(bool)) {
	if d.agent.Lease == "" {
		leading(true)
		<-ctx.Done()
		return
	}
	client := d.leadClient
	if client == nil {
		client = d.client
	}
	lock := &resourcelock.LeaseLock{
		LeaseMeta:  metav1.ObjectMeta{Name: d.agent.Lease, Namespace: d.agent.Namespace},
		Client:     client.CoordinationV1(),
		LockConfig: resourcelock.ResourceLockConfig{Identity: identity},
	}
	tick := time.NewTicker(standEach)
	defer tick.Stop()
	for ctx.Err() == nil {
		if !eligible() {
			select {
			case <-ctx.Done():
			case <-tick.C:
			}
			continue
		}
		term, stand := context.WithCancel(ctx)
		go func() {
			defer stand()
			watch := time.NewTicker(standEach)
			defer watch.Stop()
			for eligible() {
				select {
				case <-term.Done():
					return
				case <-watch.C:
				}
			}
		}()
		leaderelection.RunOrDie(term, leaderelection.LeaderElectionConfig{
			Lock: lock, ReleaseOnCancel: true,
			LeaseDuration: 15 * time.Second, RenewDeadline: 10 * time.Second, RetryPeriod: 2 * time.Second,
			Callbacks: leaderelection.LeaderCallbacks{
				OnStartedLeading: func(context.Context) { leading(true) },
				OnStoppedLeading: func() { leading(false) },
			},
		})
		stand()
	}
}

// How often whether the agent may stand is asked.
const standEach = time.Second
