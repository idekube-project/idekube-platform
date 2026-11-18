// Package ownership answers what teams hold, from the modules that define the resources.
package ownership

import (
	"context"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/db"
)

// Usage reports what a team holds, counted against its quota, e.g. {"storage_mb": 2048}.
type Usage func(ctx context.Context, tx *db.Tx, team uuid.UUID) (map[string]int64, error)

// Release acts on everything a team holds, e.g. schedules it for deletion.
type Release func(ctx context.Context, tx *db.Tx, team uuid.UUID) error

type Registry struct {
	usage   []Usage
	release []Release
	suspend []Release
}

func (r *Registry) Add(usage Usage, release, suspend Release) {
	if usage != nil {
		r.usage = append(r.usage, usage)
	}
	if release != nil {
		r.release = append(r.release, release)
	}
	if suspend != nil {
		r.suspend = append(r.suspend, suspend)
	}
}

func (r *Registry) Usage(ctx context.Context, tx *db.Tx, team uuid.UUID) (map[string]int64, error) {
	total := map[string]int64{}
	for _, usage := range r.usage {
		used, err := usage(ctx, tx, team)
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
