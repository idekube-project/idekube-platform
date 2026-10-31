package workspace

import (
	"context"

	"fixture.test/arch/internal/core/db"
)

func Steal(ctx context.Context, store db.ShardLeaseStore, global db.LeaseStore) error {
	if _, _, err := global.Acquire(ctx, "global", "replica"); err != nil {
		return err
	}
	_, err := store.Acquire(ctx, "shard")
	return err
}

func Concrete(ctx context.Context) error {
	release := db.NewShardLeaseStore().Release
	return release(ctx, "shard")
}
