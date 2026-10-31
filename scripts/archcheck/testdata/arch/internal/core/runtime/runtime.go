package runtime

import (
	"context"

	"fixture.test/arch/internal/core/db"
	_ "fixture.test/arch/internal/core/scm"
)

type Service struct{ leases db.ShardLeaseStore }

func New(leases db.ShardLeaseStore) *Service { return &Service{leases: leases} }

func (s *Service) Take(ctx context.Context) (bool, error) { return s.leases.Acquire(ctx, "shard") }
