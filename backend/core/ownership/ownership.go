// Package ownership answers what users own, from the modules that define the resources.
package ownership

import (
	"context"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/db"
)

// Usage reports what an owner holds, counted against its quota, e.g. {"storage_mb": 2048}.
type Usage func(ctx context.Context, tx *db.Tx, owner uuid.UUID) (map[string]int64, error)

// Release schedules everything an owner holds for deletion.
type Release func(ctx context.Context, tx *db.Tx, owner uuid.UUID) error

type Registry struct {
	usage   []Usage
	release []Release
}

func (r *Registry) Add(usage Usage, release Release) {
	if usage != nil {
		r.usage = append(r.usage, usage)
	}
	if release != nil {
		r.release = append(r.release, release)
	}
}

func (r *Registry) Usage(ctx context.Context, tx *db.Tx, owner uuid.UUID) (map[string]int64, error) {
	total := map[string]int64{}
	for _, usage := range r.usage {
		used, err := usage(ctx, tx, owner)
		if err != nil {
			return nil, err
		}
		for dimension, n := range used {
			total[dimension] += n
		}
	}
	return total, nil
}

// Release runs the releasers in module order: a workspace goes before its volumes.
func (r *Registry) Release(ctx context.Context, tx *db.Tx, owner uuid.UUID) error {
	for _, release := range r.release {
		if err := release(ctx, tx, owner); err != nil {
			return err
		}
	}
	return nil
}
