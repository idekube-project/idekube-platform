package db

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

// GlobalLeaseName is the lease held by the replica that runs global jobs and coordinates Shard-less workspaces.
const GlobalLeaseName = "global"

type LeaseStore interface {
	// Acquire takes an expired or released lease; holder is replicaID plus a value unique to this acquisition.
	Acquire(ctx context.Context, name, replicaID string, ttl time.Duration) (holder string, ok bool, err error)
	// Renew extends a lease that holder still holds and that has not expired.
	Renew(ctx context.Context, name, holder string, ttl time.Duration) (bool, error)
	// Release frees the lease if holder still holds it. The caller has stopped using the lease whether or not it fails.
	Release(ctx context.Context, name, holder string) error
}

// GlobalLeaseFence makes a writeback conditional on still holding the global lease.
type GlobalLeaseFence struct {
	Holder string
}

// Predicate share-locks the lease row, so a takeover waits for writebacks already in their last statement. Append it
// with And to the writeback UPDATE, the last statement of the transaction.
func (f GlobalLeaseFence) Predicate() Fragment {
	return Fragment{
		SQL:  "EXISTS (WITH held AS MATERIALIZED (SELECT expires_at FROM leases WHERE name = $1 AND holder = $2 FOR SHARE) SELECT 1 FROM held WHERE expires_at > clock_timestamp())",
		Args: []any{GlobalLeaseName, f.Holder},
	}
}

type leaseStore struct {
	runner  TxRunner
	metrics *leaseMetrics
}

var _ LeaseStore = (*leaseStore)(nil)

func NewLeaseStore(runner TxRunner, registerer prometheus.Registerer) (LeaseStore, error) {
	if runner == nil {
		return nil, errors.New("db: lease store needs a TxRunner")
	}
	m, err := newLeaseMetrics(registerer)
	if err != nil {
		return nil, err
	}
	return &leaseStore{runner: runner, metrics: m}, nil
}

func (s *leaseStore) Acquire(ctx context.Context, name, replicaID string, ttl time.Duration) (string, bool, error) {
	if name == "" || replicaID == "" {
		return "", false, errors.New("db: lease acquisition needs a lease name and a replica ID")
	}
	if err := validateTTL(ttl); err != nil {
		return "", false, err
	}
	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		return "", false, fmt.Errorf("db: lease holder nonce: %w", err)
	}
	holder := replicaID + "/" + hex.EncodeToString(nonce)
	var n int64
	err := s.runner.InTx(ctx, TxOptions{}, func(ctx context.Context, tx Tx) error {
		if _, err := tx.Exec(ctx, "INSERT INTO leases (name, holder, expires_at) VALUES ($1, NULL, '-infinity') ON CONFLICT (name) DO NOTHING", name); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "SELECT name FROM leases WHERE name = $1 FOR UPDATE", name); err != nil {
			return err
		}
		var err error
		n, err = tx.Exec(ctx, `
			UPDATE leases SET holder = $2, expires_at = clock_timestamp() + $3::bigint * interval '1 microsecond'
			 WHERE name = $1 AND (holder IS NULL OR expires_at <= clock_timestamp())`, name, holder, ttl.Microseconds())
		return err
	})
	if err != nil {
		return "", false, fmt.Errorf("db: acquire lease %q: %w", name, err)
	}
	if n == 0 {
		return "", false, nil
	}
	s.metrics.holder.WithLabelValues(name).Set(1)
	return holder, true, nil
}

func (s *leaseStore) Renew(ctx context.Context, name, holder string, ttl time.Duration) (bool, error) {
	if err := validateTTL(ttl); err != nil {
		return false, err
	}
	lock := Fragment{SQL: "SELECT name FROM leases WHERE name = $1 FOR UPDATE", Args: []any{name}}
	ok, err := renew(ctx, s.runner, s.metrics, name, lock, `
		UPDATE leases SET expires_at = clock_timestamp() + $3::bigint * interval '1 microsecond'
		 WHERE name = $1 AND holder = $2 AND expires_at > clock_timestamp()`, name, holder, ttl.Microseconds())
	if err != nil {
		return false, fmt.Errorf("db: renew lease %q: %w", name, err)
	}
	if !ok {
		s.metrics.holder.WithLabelValues(name).Set(0)
	}
	return ok, nil
}

// Release reports this process as no longer holding the lease even when the update fails: the caller has stopped
// using it, and the lease expires after its TTL.
func (s *leaseStore) Release(ctx context.Context, name, holder string) error {
	s.metrics.holder.WithLabelValues(name).Set(0)
	err := s.runner.InTx(ctx, TxOptions{}, func(ctx context.Context, tx Tx) error {
		_, err := tx.Exec(ctx, "UPDATE leases SET holder = NULL, expires_at = clock_timestamp() WHERE name = $1 AND holder = $2", name, holder)
		return err
	})
	if err != nil {
		return fmt.Errorf("db: release lease %q: %w", name, err)
	}
	return nil
}

// renew runs a renewal statement under the writeback lock timeout, so a renewal gives up instead of queueing behind row
// locks, and records its duration and lock-timeout failures under the lease label.
func renew(ctx context.Context, runner TxRunner, m *leaseMetrics, label string, lock Fragment, sql string, args ...any) (bool, error) {
	start := time.Now()
	var n int64
	err := runner.InTx(ctx, TxOptions{}, func(ctx context.Context, tx Tx) error {
		if err := SetWritebackLockTimeout(ctx, tx); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, lock.SQL, lock.Args...); err != nil {
			return err
		}
		var err error
		n, err = tx.Exec(ctx, sql, args...)
		return err
	})
	m.renew.WithLabelValues(label).Observe(time.Since(start).Seconds())
	if kind, ok := ClassifySessionTimeout(err); ok && kind == SessionTimeoutLock {
		m.renewLockWaits.WithLabelValues(label).Inc()
	}
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

func validateTTL(ttl time.Duration) error {
	if ttl < time.Microsecond {
		return fmt.Errorf("db: lease TTL %s must be positive", ttl)
	}
	return nil
}
