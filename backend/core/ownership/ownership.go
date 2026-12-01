// Package ownership answers what teams hold, from the modules that define the resources.
package ownership

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/db"
)

// Usage reports what a team holds, counted against its quota, e.g.
// {"storage_mb": 2048}: all of it, or what one of its members made.
type Usage func(ctx context.Context, tx *db.Tx, team uuid.UUID, creator *uuid.UUID) (map[string]int64, error)

// Settlement computes unsampled billable resource deltas (in unit-hours
// matching team billing dimensions) since the previous checkpoint and advances
// settled state atomically within tx.
type Settlement func(ctx context.Context, tx *db.Tx, team uuid.UUID, now time.Time) (map[string]float64, error)

// Release acts on everything a team holds, e.g. schedules it for deletion.
type Release func(ctx context.Context, tx *db.Tx, team uuid.UUID) error

type Registry struct {
	usage    []Usage
	billable []Usage
	settle   []Settlement
	release  []Release
	suspend  []Release
}

// Add registers a module's hooks; a module without billable is charged for its usage.
func (r *Registry) Add(usage, billable Usage, release, suspend Release) {
	if usage != nil {
		r.usage = append(r.usage, usage)
	}
	if billable == nil {
		billable = usage
	}
	if billable != nil {
		r.billable = append(r.billable, billable)
	}
	if release != nil {
		r.release = append(r.release, release)
	}
	if suspend != nil {
		r.suspend = append(r.suspend, suspend)
	}
}

// AddSettlement registers a module's checkpointed billing settlement hook.
func (r *Registry) AddSettlement(fn Settlement) {
	if fn != nil {
		r.settle = append(r.settle, fn)
	}
}

// Settle sums unsampled billable resource deltas (in unit-hours) across all
// registered settlement hooks inside tx.
func (r *Registry) Settle(ctx context.Context, tx *db.Tx, team uuid.UUID, now time.Time) (map[string]float64, error) {
	total := map[string]float64{}
	for _, fn := range r.settle {
		used, err := fn(ctx, tx, team, now)
		if err != nil {
			return nil, err
		}
		for dimension, n := range used {
			total[dimension] += n
		}
	}
	return total, nil
}

// Usage is what a team holds; with creator, what that member of it made.
func (r *Registry) Usage(ctx context.Context, tx *db.Tx, team uuid.UUID, creator *uuid.UUID) (map[string]int64, error) {
	return sum(ctx, tx, team, creator, r.usage)
}

// Billable is what a team is charged for, which may be less than what it holds.
func (r *Registry) Billable(ctx context.Context, tx *db.Tx, team uuid.UUID) (map[string]int64, error) {
	return sum(ctx, tx, team, nil, r.billable)
}

func sum(ctx context.Context, tx *db.Tx, team uuid.UUID, creator *uuid.UUID, hooks []Usage) (map[string]int64, error) {
	total := map[string]int64{}
	for _, usage := range hooks {
		used, err := usage(ctx, tx, team, creator)
		if err != nil {
			return nil, err
		}
		for dimension, n := range used {
			total[dimension] += n
		}
	}
	return total, nil
}

func each(ctx context.Context, tx *db.Tx, team uuid.UUID, hooks []Release) error {
	for _, hook := range hooks {
		if err := hook(ctx, tx, team); err != nil {
			return err
		}
	}
	return nil
}

// Release runs the releasers in module order: a workspace goes before its volumes.
func (r *Registry) Release(ctx context.Context, tx *db.Tx, team uuid.UUID) error {
	return each(ctx, tx, team, r.release)
}

// Suspend stops what the team runs, keeping its data.
func (r *Registry) Suspend(ctx context.Context, tx *db.Tx, team uuid.UUID) error {
	return each(ctx, tx, team, r.suspend)
}
