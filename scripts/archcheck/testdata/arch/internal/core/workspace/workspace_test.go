package workspace

import (
	"context"
	"testing"

	"fixture.test/arch/internal/core/db"
)

func TestTestsMayUseTheStore(t *testing.T) {
	var store db.ShardLeaseStore = db.NewShardLeaseStore()
	if _, err := store.Acquire(context.Background(), "shard"); err != nil {
		t.Fatal(err)
	}
}
