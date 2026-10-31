package db

import "context"

type ShardLeaseStore interface {
	Acquire(ctx context.Context, shardID string) (bool, error)
	Release(ctx context.Context, shardID string) error
}

type LeaseStore interface {
	Acquire(ctx context.Context, name, replicaID string) (string, bool, error)
}

type PgShardLeaseStore struct{}

func (*PgShardLeaseStore) Acquire(context.Context, string) (bool, error) { return true, nil }
func (*PgShardLeaseStore) Release(context.Context, string) error         { return nil }

func NewShardLeaseStore() *PgShardLeaseStore { return &PgShardLeaseStore{} }
