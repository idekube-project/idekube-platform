package db

import "context"

type ShardLeaseStore interface {
	Acquire(ctx context.Context, shardID string) (bool, error)
}

type store struct{}

func (store) Acquire(context.Context, string) (bool, error) { return true, nil }

func NewShardLeaseStore() ShardLeaseStore { return store{} }
