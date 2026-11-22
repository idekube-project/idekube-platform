package cluster

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/events"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	"github.com/idekube-project/idekube-platform/backend/modules/cluster/store"
)

// Why the platform stops a cluster whole.
const (
	reasonNode          = "node"
	reasonUnschedulable = "unschedulable"
	reasonIdle          = "idle"
)

// stopping says why a cluster meant to run is to be stopped whole, if it is.
func stopping(c store.WatchedRow, timeout, idle time.Duration, now time.Time) string {
	switch {
	// One of its nodes was stopped by the platform, e.g. its team ran out
	// of credit: the others are of no use without it.
	case c.Stopped > 0:
		return reasonNode
	case c.Running < c.Nodes && c.StartedAt != nil && now.Sub(*c.StartedAt) > timeout:
		return reasonUnschedulable
	case idle > 0 && now.Sub(c.LastActiveAt) > idle:
		return reasonIdle
	}
	return ""
}

// watch stops whole the clusters whose nodes did not all get to run in time,
// that nobody used for their idle timeout, or that lost a node to the
// platform, each in a transaction of its own; and forgets those whose nodes
// are all gone.
func (c *Clusters) watch(ctx context.Context, _ *jobs.Job) error {
	q := store.New(c.d.Pool)
	timeout := time.Duration(Section.Of(c.d.Settings).StartTimeoutS) * time.Second
	watched, err := q.Watched(ctx)
	if err != nil {
		return err
	}
	var errs []error
	now := time.Now()
	for _, w := range watched {
		idle, err := c.workspaces.IdleAfter(ctx, c.d.Pool, w.TeamID, w.IdleTimeoutS)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if reason := stopping(w, timeout, idle, now); reason != "" {
			errs = append(errs, db.In(ctx, c.d.Pool, func(tx *db.Tx) error { return c.stopFor(ctx, tx, w, reason) }))
		}
	}
	gone, err := q.Orphans(ctx)
	for _, id := range gone {
		errs = append(errs, q.DeleteCluster(ctx, id))
	}
	return errors.Join(append(errs, err)...)
}

// stopFor stops a cluster as the platform, if it is still as it was seen.
func (c *Clusters) stopFor(ctx context.Context, tx *db.Tx, seen store.WatchedRow, reason string) error {
	if _, err := c.teams.Lock(ctx, tx, seen.TeamID); err != nil {
		return err
	}
	cluster, err := store.New(tx).LockCluster(ctx, seen.ID)
	if db.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if cluster.Desired != "running" || !cluster.StartedAt.Equal(*seen.StartedAt) {
		return nil
	}
	if _, err := c.stop(ctx, tx, nil, cluster, reason); err != nil {
		return err
	}
	if reason != reasonUnschedulable {
		return nil
	}
	detail := map[string]any{"name": cluster.Name, "team": cluster.TeamID}
	if cluster.CreatedBy != nil {
		detail["creator"] = *cluster.CreatedBy
	}
	return c.d.Events.Publish(ctx, tx, events.Event{
		ID:   fmt.Sprintf("cluster.unschedulable:%s:%d", cluster.ID, cluster.StartedAt.UnixMicro()),
		Type: "cluster.unschedulable", Target: cluster.ID, Detail: detail,
	})
}
