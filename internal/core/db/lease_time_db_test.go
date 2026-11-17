package db_test

import (
	"context"
	"testing"
	"time"

	"github.com/idekube-project/idekube-platform/internal/core/db"
	"github.com/idekube-project/idekube-platform/internal/core/db/dbtest"
)

type timedLease struct {
	pool       *db.DB
	dsn        string
	table      string
	fence      db.Fragment
	acquire    func(context.Context, time.Duration) (bool, error)
	renew      func(context.Context) (bool, error)
	invalidate func(context.Context, db.Tx) (db.ShardLease, error)
}

func newTimedLease(t *testing.T, shard bool) timedLease {
	t.Helper()
	dsn := dbtest.NewDatabase(t)
	pool, registry := openPool(t, dsn, dbtest.SessionConfig())
	mustExec(t, pool, "CREATE TABLE wb (id int PRIMARY KEY, phase text)")
	mustExec(t, pool, "INSERT INTO wb VALUES (1, 'STOPPED')")
	l := timedLease{pool: pool, dsn: dsn}
	if shard {
		store := newShardLeaseStore(t, pool, registry)
		in := db.ShardLeaseAcquire{ShardID: "s1", AgentInstanceID: "a", HolderID: "c0", LocalTerm: 1, StaleAfter: time.Hour, TTL: leaseTTL}
		held := acquireShard(t, pool, store, in)
		l.table, l.fence = "shard_leases", (db.ShardLeaseFence{ShardID: "s1", Holder: in.HolderID, Epoch: held.Epoch}).Predicate()
		l.acquire = func(ctx context.Context, ttl time.Duration) (bool, error) {
			next := in
			next.AgentInstanceID, next.HolderID, next.TTL = "b", "c1", ttl
			var ok bool
			err := pool.InTx(ctx, db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
				var err error
				_, ok, err = store.Acquire(ctx, tx, next)
				return err
			})
			return ok, err
		}
		l.renew = func(ctx context.Context) (bool, error) {
			return store.Renew(ctx, in.ShardID, in.HolderID, held.Epoch, leaseTTL)
		}
		l.invalidate = func(ctx context.Context, tx db.Tx) (db.ShardLease, error) {
			return store.Invalidate(ctx, tx, in.ShardID)
		}
	} else {
		store := newLeaseStore(t, pool, registry)
		holder, ok, err := store.Acquire(t.Context(), db.GlobalLeaseName, "c0", leaseTTL)
		if err != nil || !ok {
			t.Fatalf("acquire global lease: %v, %v", ok, err)
		}
		l.table, l.fence = "leases", (db.GlobalLeaseFence{Holder: holder}).Predicate()
		l.acquire = func(ctx context.Context, ttl time.Duration) (bool, error) {
			_, ok, err := store.Acquire(ctx, db.GlobalLeaseName, "c1", ttl)
			return ok, err
		}
		l.renew = func(ctx context.Context) (bool, error) { return store.Renew(ctx, db.GlobalLeaseName, holder, leaseTTL) }
	}
	return l
}

func (l timedLease) waitForExpiry(ctx context.Context, tx db.Tx) error {
	_, err := tx.Exec(ctx, "SELECT pg_sleep(GREATEST(EXTRACT(EPOCH FROM expires_at - clock_timestamp()), 0) + 0.01) FROM "+l.table)
	return err
}

func (l timedLease) holdAcrossExpiry(t *testing.T, action func() error) error {
	t.Helper()
	mustExec(t, l.pool, "UPDATE "+l.table+" SET expires_at = clock_timestamp() + interval '2 seconds'")
	locker := beginRaw(t, l.dsn)
	if _, err := locker.Exec(t.Context(), "SELECT 1 FROM "+l.table+" FOR UPDATE"); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- action() }()
	waitForLockWait(t, l.pool)
	if err := l.waitForExpiry(t.Context(), locker); err != nil {
		t.Fatal(err)
	}
	locker.commit()
	return <-done
}

// AC-RT-024 (11)-(12), INV-RT-012: expiry is checked at the writeback, after any transaction work or lease-row lock wait.
func TestLeaseFencesRejectExpiryDuringTransactionOrLockWait(t *testing.T) {
	for _, shard := range []bool{false, true} {
		for _, wait := range []bool{false, true} {
			name := "global"
			if shard {
				name = "shard"
			}
			if wait {
				name += "/lock_wait"
			} else {
				name += "/old_transaction"
			}
			t.Run(name, func(t *testing.T) {
				l := newTimedLease(t, shard)
				var n int64
				action := func() error {
					return l.pool.InTx(t.Context(), db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
						if !wait {
							if _, err := tx.Exec(ctx, "UPDATE "+l.table+" SET expires_at = now() + interval '10 milliseconds'"); err != nil {
								return err
							}
							if err := l.waitForExpiry(ctx, tx); err != nil {
								return err
							}
						}
						var err error
						n, err = writeback(ctx, tx, "RUNNING", l.fence)
						return err
					})
				}
				var err error
				if wait {
					err = l.holdAcrossExpiry(t, action)
				} else {
					err = action()
				}
				if err != nil {
					t.Fatal(err)
				}
				if n != 0 {
					t.Fatalf("expired lease authorized %d writeback rows", n)
				}
			})
		}
	}
}

// AC-RT-024 (13): waiting on an unchanged row cannot resurrect an expired lease or shorten a new acquisition's TTL.
func TestLeaseAcquisitionAndRenewalUseTimeAfterRowLock(t *testing.T) {
	for _, shard := range []bool{false, true} {
		for _, acquiring := range []bool{false, true} {
			name := "global"
			if shard {
				name = "shard"
			}
			if acquiring {
				name += "/acquire"
			} else {
				name += "/renew"
			}
			t.Run(name, func(t *testing.T) {
				l := newTimedLease(t, shard)
				var ok bool
				err := l.holdAcrossExpiry(t, func() error {
					var err error
					if acquiring {
						ok, err = l.acquire(t.Context(), time.Second)
					} else {
						ok, err = l.renew(t.Context())
					}
					return err
				})
				if err != nil {
					t.Fatal(err)
				}
				if ok != acquiring {
					t.Fatalf("acquiring=%v succeeded=%v after the lease expired during a lock wait", acquiring, ok)
				}
				if acquiring && queryString(t, l.pool, "SELECT (expires_at > clock_timestamp())::text FROM "+l.table) != "true" {
					t.Fatal("the acquired lease already expired during its lock wait")
				}
			})
		}
	}
}

// AC-RT-024 (14), INV-RT-012: invalidation observes expiry after its lock wait, rather than the transaction's start.
func TestShardLeaseInvalidationUsesTimeAfterRowLock(t *testing.T) {
	l := newTimedLease(t, true)
	var invalidated db.ShardLease
	err := l.holdAcrossExpiry(t, func() error {
		return l.pool.InTx(t.Context(), db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
			var err error
			invalidated, err = l.invalidate(ctx, tx)
			return err
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	if invalidated.HolderID != "" || invalidated.Epoch != 2 {
		t.Fatalf("invalidation did not fence out the expired holder: %+v", invalidated)
	}
}
