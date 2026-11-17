package db

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

var ErrLeaseHeld = errors.New("db: shard lease is still held")

// shardLeaseLabel is the lease label of every shard lease in the lease metrics; a label per Shard would be unbounded.
const shardLeaseLabel = "shard"

type ShardLeaseAcquire struct {
	ShardID, AgentInstanceID, HolderID string
	LocalTerm, LastKnownEpoch          int64
	StaleAfter, TTL                    time.Duration
}

func (in ShardLeaseAcquire) validate() error {
	if in.ShardID == "" || in.AgentInstanceID == "" || in.HolderID == "" {
		return errors.New("db: shard lease acquisition needs a shard, an agent instance, and a holder")
	}
	if in.LocalTerm < 0 || in.LastKnownEpoch < 0 {
		return fmt.Errorf("db: shard lease acquisition with negative local term %d or epoch %d", in.LocalTerm, in.LastKnownEpoch)
	}
	if in.StaleAfter < time.Microsecond {
		return fmt.Errorf("db: shard lease staleAfter %s must be positive", in.StaleAfter)
	}
	return validateTTL(in.TTL)
}

// ShardLease is a shard_leases row; AgentInstanceID and HolderID are empty while nobody holds it.
type ShardLease struct {
	ShardID, AgentInstanceID, HolderID string
	LocalTerm, Epoch                   int64
	ExpiresAt, RenewedAt               time.Time
}

// ShardLeaseStore is called only by runtime, which first locks and checks the shards row in the same transaction.
type ShardLeaseStore interface {
	// Acquire takes the lease when it expired, when the same agent instance's holder stopped renewing, or for a higher
	// local term, and is the only statement that raises epoch: GREATEST(epoch, LastKnownEpoch) + 1. When ok is false,
	// lease is the current row.
	Acquire(ctx context.Context, tx Tx, in ShardLeaseAcquire) (lease ShardLease, ok bool, err error)
	// Renew keeps epoch; false means the lease is lost.
	Renew(ctx context.Context, shardID, holderID string, epoch int64, ttl time.Duration) (bool, error)
	// Release gives up the lease only at epoch: holderID names a controller replica, which may hold a newer epoch.
	Release(ctx context.Context, shardID, holderID string, epoch int64) error
	// Invalidate fences out the last holder of an expired lease: ErrLeaseHeld while it is valid, ErrNotFound without a row.
	Invalidate(ctx context.Context, tx Tx, shardID string) (ShardLease, error)
	Get(ctx context.Context, shardID string) (ShardLease, error)
}

// ShardLeaseFence makes a writeback conditional on the Shard's current holder and epoch.
type ShardLeaseFence struct {
	ShardID, Holder string
	Epoch           int64
}

// Predicate share-locks the lease row, so a takeover waits for writebacks already in their last statement. Lock the
// workspace row first and append the predicate with And to the UPDATE that is the transaction's last statement.
func (f ShardLeaseFence) Predicate() Fragment {
	return Fragment{
		SQL:  "EXISTS (WITH held AS MATERIALIZED (SELECT expires_at FROM shard_leases WHERE shard_id = $1 AND holder_id = $2 AND epoch = $3 FOR SHARE) SELECT 1 FROM held WHERE expires_at > clock_timestamp())",
		Args: []any{f.ShardID, f.Holder, f.Epoch},
	}
}

type shardLeaseStore struct {
	runner  TxRunner
	metrics *leaseMetrics
}

var _ ShardLeaseStore = (*shardLeaseStore)(nil)

func NewShardLeaseStore(runner TxRunner, registerer prometheus.Registerer) (ShardLeaseStore, error) {
	if runner == nil {
		return nil, errors.New("db: shard lease store needs a TxRunner")
	}
	m, err := newLeaseMetrics(registerer)
	if err != nil {
		return nil, err
	}
	return &shardLeaseStore{runner: runner, metrics: m}, nil
}

const shardLeaseColumns = "shard_id, COALESCE(agent_instance_id, ''), COALESCE(holder_id, ''), local_term, epoch, expires_at, renewed_at"

func scanShardLease(row Row) (ShardLease, error) {
	var l ShardLease
	err := row.Scan(&l.ShardID, &l.AgentInstanceID, &l.HolderID, &l.LocalTerm, &l.Epoch, &l.ExpiresAt, &l.RenewedAt)
	return l, err
}

func (s *shardLeaseStore) Acquire(ctx context.Context, tx Tx, in ShardLeaseAcquire) (ShardLease, bool, error) {
	if tx == nil {
		return ShardLease{}, false, errors.New("db: shard lease acquisition without a transaction")
	}
	if err := in.validate(); err != nil {
		return ShardLease{}, false, err
	}
	_, err := tx.Exec(ctx, `
		INSERT INTO shard_leases (shard_id, expires_at, renewed_at) VALUES ($1, '-infinity', '-infinity')
		ON CONFLICT (shard_id) DO NOTHING`, in.ShardID)
	if err != nil {
		return ShardLease{}, false, fmt.Errorf("db: create shard lease %s: %w", in.ShardID, err)
	}
	if _, err := tx.Exec(ctx, "SELECT shard_id FROM shard_leases WHERE shard_id = $1 FOR UPDATE", in.ShardID); err != nil {
		return ShardLease{}, false, fmt.Errorf("db: lock shard lease %s: %w", in.ShardID, err)
	}
	lease, err := scanShardLease(tx.QueryRow(ctx, `
		UPDATE shard_leases
		   SET agent_instance_id = $2, local_term = $3, holder_id = $4,
		       epoch = GREATEST(epoch, $5) + 1,
		       expires_at = clock_timestamp() + $6::bigint * interval '1 microsecond', renewed_at = clock_timestamp()
		 WHERE shard_id = $1
		   AND (expires_at <= clock_timestamp()
		        OR (agent_instance_id = $2 AND renewed_at <= clock_timestamp() - $7::bigint * interval '1 microsecond')
		        OR local_term < $3)
		RETURNING `+shardLeaseColumns,
		in.ShardID, in.AgentInstanceID, in.LocalTerm, in.HolderID, in.LastKnownEpoch, in.TTL.Microseconds(), in.StaleAfter.Microseconds()))
	if err == nil {
		return lease, true, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return ShardLease{}, false, fmt.Errorf("db: acquire shard lease %s: %w", in.ShardID, err)
	}
	current, err := scanShardLease(tx.QueryRow(ctx, "SELECT "+shardLeaseColumns+" FROM shard_leases WHERE shard_id = $1", in.ShardID))
	if err != nil {
		return ShardLease{}, false, fmt.Errorf("db: read shard lease %s: %w", in.ShardID, err)
	}
	return current, false, nil
}

func (s *shardLeaseStore) Renew(ctx context.Context, shardID, holderID string, epoch int64, ttl time.Duration) (bool, error) {
	if err := validateTTL(ttl); err != nil {
		return false, err
	}
	lock := Fragment{SQL: "SELECT shard_id FROM shard_leases WHERE shard_id = $1 FOR UPDATE", Args: []any{shardID}}
	ok, err := renew(ctx, s.runner, s.metrics, shardLeaseLabel, lock, `
		UPDATE shard_leases SET expires_at = clock_timestamp() + $4::bigint * interval '1 microsecond', renewed_at = clock_timestamp()
		 WHERE shard_id = $1 AND holder_id = $2 AND epoch = $3 AND expires_at > clock_timestamp()`, shardID, holderID, epoch, ttl.Microseconds())
	if err != nil {
		return false, fmt.Errorf("db: renew shard lease %s: %w", shardID, err)
	}
	return ok, nil
}

func (s *shardLeaseStore) Release(ctx context.Context, shardID, holderID string, epoch int64) error {
	err := s.runner.InTx(ctx, TxOptions{}, func(ctx context.Context, tx Tx) error {
		_, err := tx.Exec(ctx, "UPDATE shard_leases SET holder_id = NULL, expires_at = clock_timestamp() WHERE shard_id = $1 AND holder_id = $2 AND epoch = $3",
			shardID, holderID, epoch)
		return err
	})
	if err != nil {
		return fmt.Errorf("db: release shard lease %s: %w", shardID, err)
	}
	return nil
}

func (s *shardLeaseStore) Invalidate(ctx context.Context, tx Tx, shardID string) (ShardLease, error) {
	if tx == nil {
		return ShardLease{}, errors.New("db: shard lease invalidation without a transaction")
	}
	var current ShardLease
	err := tx.QueryRow(ctx, "SELECT "+shardLeaseColumns+" FROM shard_leases WHERE shard_id = $1 FOR UPDATE", shardID).
		Scan(&current.ShardID, &current.AgentInstanceID, &current.HolderID, &current.LocalTerm, &current.Epoch, &current.ExpiresAt, &current.RenewedAt)
	if errors.Is(err, ErrNotFound) {
		return ShardLease{}, fmt.Errorf("db: shard lease %s: %w", shardID, ErrNotFound)
	}
	if err != nil {
		return ShardLease{}, fmt.Errorf("db: lock shard lease %s: %w", shardID, err)
	}
	lease, err := scanShardLease(tx.QueryRow(ctx, `
		UPDATE shard_leases SET holder_id = NULL, expires_at = clock_timestamp(), epoch = epoch + 1
		 WHERE shard_id = $1 AND expires_at <= clock_timestamp() RETURNING `+shardLeaseColumns, shardID))
	if errors.Is(err, ErrNotFound) {
		return ShardLease{}, fmt.Errorf("db: shard lease %s held by %q at epoch %d until %s: %w",
			shardID, current.HolderID, current.Epoch, current.ExpiresAt.UTC().Format(time.RFC3339Nano), ErrLeaseHeld)
	}
	if err != nil {
		return ShardLease{}, fmt.Errorf("db: invalidate shard lease %s: %w", shardID, err)
	}
	return lease, nil
}

func (s *shardLeaseStore) Get(ctx context.Context, shardID string) (ShardLease, error) {
	var lease ShardLease
	err := s.runner.InTx(ctx, TxOptions{ReadOnly: true}, func(ctx context.Context, tx Tx) error {
		var err error
		lease, err = scanShardLease(tx.QueryRow(ctx, "SELECT "+shardLeaseColumns+" FROM shard_leases WHERE shard_id = $1", shardID))
		return err
	})
	if err != nil {
		return ShardLease{}, fmt.Errorf("db: get shard lease %s: %w", shardID, err)
	}
	return lease, nil
}
