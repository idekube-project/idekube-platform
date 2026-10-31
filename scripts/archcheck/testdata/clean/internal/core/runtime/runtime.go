package runtime

import (
	"context"

	"fixture.test/clean/internal/core/db"
	xv1 "fixture.test/clean/internal/gen/idekube/plugin/x/v1"
)

type Service struct {
	leases db.ShardLeaseStore
	client xv1.Client
}

func New(leases db.ShardLeaseStore, client xv1.Client) *Service {
	return &Service{leases: leases, client: client}
}

func (s *Service) Take(ctx context.Context) (bool, error) { return s.leases.Acquire(ctx, "shard") }
