package cluster

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/apierr"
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
func stopping(c store.WatchedRow, idle time.Duration, now time.Time) string {
	switch {
	// One of its nodes was stopped by the platform, e.g. its team ran out
	// of credit: the others are of no use without it.
	case c.Stopped > 0:
		return reasonNode
	case c.Overdue:
		return reasonUnschedulable
	case idle > 0 && now.Sub(c.LastActiveAt) > idle:
		return reasonIdle
	}
	return ""
}

func shorterDuration(timeoutS int32, maxIdle time.Duration) time.Duration {
	d := time.Duration(timeoutS) * time.Second
	if d == 0 || maxIdle != 0 && maxIdle < d {
		return maxIdle
	}
	return d
}

func idleCache(lookup func(uuid.UUID) (time.Duration, error)) func(uuid.UUID, int32) (time.Duration, error) {
	maxByTeam := map[uuid.UUID]time.Duration{}
	return func(teamID uuid.UUID, timeoutS int32) (time.Duration, error) {
		maxIdle, ok := maxByTeam[teamID]
		if !ok {
			var err error
			maxIdle, err = lookup(teamID)
			if err != nil {
				return 0, err
			}
			maxByTeam[teamID] = maxIdle
		}
		return shorterDuration(timeoutS, maxIdle), nil
	}
}

// watch stops whole the clusters whose nodes did not all get to run in time,
// that nobody used for their idle timeout, or that lost a node to the
// platform, each in a transaction of its own; and forgets those whose nodes
// are all gone.
func (c *Clusters) watch(ctx context.Context, _ *jobs.Job) error {
	q := store.New(c.d.Pool)
	watched, err := q.Watched(ctx, c.watchedParams(nil))
	if err != nil {
		return err
	}
	idleFor := idleCache(func(teamID uuid.UUID) (time.Duration, error) {
		return c.workspaces.IdleAfter(ctx, c.d.Pool, teamID, 0)
	})
	var errs []error
	for _, w := range watched {
		idle, err := idleFor(w.TeamID, w.IdleTimeoutS)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if reason := stopping(w, idle, time.Now()); reason != "" {
			errs = append(errs, db.In(ctx, c.d.Pool, func(tx *db.Tx) error { return c.stopFor(ctx, tx, w, idle, reason) }))
		}
	}
	return errors.Join(append(errs, q.DeleteOrphans(ctx))...)
}

func (c *Clusters) watchedParams(id *string) store.WatchedParams {
	return store.WatchedParams{TimeoutS: float64(Section.Of(c.d.Settings).StartTimeoutS), ID: id}
}

// stopFor stops a cluster as the platform, if, looked at again under its
// lock, it is still to be stopped for reason: it may have been changed,
// e.g. grown, since it was seen.
func (c *Clusters) stopFor(ctx context.Context, tx *db.Tx, seen store.WatchedRow, idle time.Duration, reason string) error {
	if _, err := c.teams.Lock(ctx, tx, seen.TeamID); err != nil {
		return err
	}
	q := store.New(tx)
	cluster, err := q.LockCluster(ctx, seen.ID)
	if db.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	now, err := q.Watched(ctx, c.watchedParams(&seen.ID))
	if err != nil || len(now) == 0 || stopping(now[0], idle, time.Now()) != reason {
		return err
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
	var started int64
	if cluster.StartedAt != nil {
		started = cluster.StartedAt.UnixMicro()
	}
	return c.d.Events.Publish(ctx, tx, events.Event{
		ID:   fmt.Sprintf("cluster.unschedulable:%s:%d", cluster.ID, started),
		Type: "cluster.unschedulable", Target: cluster.ID, Detail: detail,
	})
}

// onWorkspaceStop stops a running cluster immediately when one of its nodes
// was stopped outside the cluster's own stop flow (e.g. volume lost, credit,
// or worker drain), rather than waiting for the periodic watch sweep.
func (c *Clusters) onWorkspaceStop(ctx context.Context, e events.Event) error {
	if reason, _ := e.Detail["reason"].(string); reason == Name {
		return nil
	}
	return db.In(ctx, c.d.Pool, func(tx *db.Tx) error {
		q := store.New(tx)
		ref, err := q.ClusterOfWorkspace(ctx, e.Target)
		if db.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if _, err := c.teams.Lock(ctx, tx, ref.TeamID); err != nil {
			if apierr.IsNotFound(err) {
				return nil
			}
			return err
		}
		cl, err := q.LockCluster(ctx, ref.ClusterID)
		if db.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if cl.DeletedAt != nil || Desired(cl.Desired) != DesiredRunning {
			return nil
		}
		stopped, err := q.StoppedMember(ctx, store.StoppedMemberParams{ClusterID: cl.ID, WorkspaceID: e.Target})
		if err != nil || !stopped {
			return err
		}
		_, err = c.stop(ctx, tx, nil, cl, reasonNode)
		return err
	})
}
