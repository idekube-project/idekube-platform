package db_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/idekube-project/idekube-platform/internal/core/db"
	"github.com/idekube-project/idekube-platform/internal/core/db/dbtest"
)

const leaseTTL = time.Minute

func newLeaseStore(t *testing.T, runner db.TxRunner, registerer prometheus.Registerer) db.LeaseStore {
	t.Helper()
	store, err := db.NewLeaseStore(runner, registerer)
	if err != nil {
		t.Fatal(err)
	}
	return store
}

// writeback runs the fenced UPDATE of a reconcile writeback: lock the row first, the fenced UPDATE last.
func writeback(ctx context.Context, tx db.Tx, phase string, fence db.Fragment) (int64, error) {
	if _, err := tx.Exec(ctx, "SELECT id FROM wb WHERE id = 1 FOR UPDATE"); err != nil {
		return 0, err
	}
	where, err := db.And(db.Fragment{SQL: "id = $1", Args: []any{1}}, fence)
	if err != nil {
		return 0, err
	}
	q, err := db.Join(" ", db.Fragment{SQL: "UPDATE wb SET phase = $1 WHERE", Args: []any{phase}}, where)
	if err != nil {
		return 0, err
	}
	return tx.Exec(ctx, q.SQL, q.Args...)
}

func writebackRows(t *testing.T, runner db.TxRunner, fence db.Fragment) int64 {
	t.Helper()
	var n int64
	err := runner.InTx(context.Background(), db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
		var err error
		n, err = writeback(ctx, tx, "RUNNING", fence)
		return err
	})
	if err != nil {
		t.Fatalf("writeback: %v", err)
	}
	return n
}

func TestGlobalLeaseAcquireRenewRelease(t *testing.T) {
	pool, registry := dbtest.OpenWithRegistry(t, dbtest.SessionConfig())
	store := newLeaseStore(t, pool, registry)
	ctx := context.Background()

	holder, ok, err := store.Acquire(ctx, db.GlobalLeaseName, "controller-0", leaseTTL)
	if err != nil || !ok || !strings.HasPrefix(holder, "controller-0") {
		t.Fatalf("Acquire = %q, %v, %v", holder, ok, err)
	}
	if got := metricValue(t, registry, "idekube_db_lease_holder", map[string]string{"lease": db.GlobalLeaseName}); got != 1 {
		t.Fatalf("lease_holder = %v, want 1", got)
	}
	if _, ok, err := store.Acquire(ctx, db.GlobalLeaseName, "controller-1", leaseTTL); err != nil || ok {
		t.Fatalf("Acquire of a held lease = %v, %v", ok, err)
	}
	if ok, err := store.Renew(ctx, db.GlobalLeaseName, holder, leaseTTL); err != nil || !ok {
		t.Fatalf("Renew by the holder = %v, %v", ok, err)
	}
	if ok, err := store.Renew(ctx, db.GlobalLeaseName, "controller-1/x", leaseTTL); err != nil || ok {
		t.Fatalf("Renew by another holder = %v, %v", ok, err)
	}
	if got := metricValue(t, registry, "idekube_db_lease_renew_duration_seconds", map[string]string{"lease": db.GlobalLeaseName}); got != 2 {
		t.Fatalf("renewals observed = %v, want 2", got)
	}
	if err := store.Release(ctx, db.GlobalLeaseName, holder); err != nil {
		t.Fatal(err)
	}
	if got := metricValue(t, registry, "idekube_db_lease_holder", map[string]string{"lease": db.GlobalLeaseName}); got != 0 {
		t.Fatalf("lease_holder after Release = %v, want 0", got)
	}
	if ok, err := store.Renew(ctx, db.GlobalLeaseName, holder, leaseTTL); err != nil || ok {
		t.Fatalf("Renew after Release = %v, %v", ok, err)
	}
	if _, ok, err := store.Acquire(ctx, db.GlobalLeaseName, "controller-1", leaseTTL); err != nil || !ok {
		t.Fatalf("Acquire after Release = %v, %v", ok, err)
	}
	for _, bad := range []struct {
		name, replica string
		ttl           time.Duration
	}{{"", "r", leaseTTL}, {"x", "", leaseTTL}, {"x", "r", 0}} {
		if _, _, err := store.Acquire(ctx, bad.name, bad.replica, bad.ttl); err == nil {
			t.Errorf("Acquire accepted %+v", bad)
		}
	}
}

// AC-RT-024 (8): every acquisition gets a new holder, so writebacks computed under a previous term fail even when the
// same replica holds the lease again; expiry lets another replica take over.
func TestGlobalLeaseHolderIsUniquePerAcquisition(t *testing.T) {
	pool, registry := dbtest.OpenWithRegistry(t, dbtest.SessionConfig())
	store := newLeaseStore(t, pool, registry)
	ctx := context.Background()
	mustExec(t, pool, "CREATE TABLE wb (id int PRIMARY KEY, phase text)")
	mustExec(t, pool, "INSERT INTO wb VALUES (1, 'PENDING')")

	first, ok, err := store.Acquire(ctx, db.GlobalLeaseName, "controller-0", leaseTTL)
	if err != nil || !ok {
		t.Fatalf("Acquire = %v, %v", ok, err)
	}
	if n := writebackRows(t, pool, db.GlobalLeaseFence{Holder: first}.Predicate()); n != 1 {
		t.Fatalf("fenced writeback of the holder affected %d rows, want 1", n)
	}
	mustExec(t, pool, "UPDATE leases SET expires_at = now() - interval '1 second' WHERE name = $1", db.GlobalLeaseName)
	if n := writebackRows(t, pool, db.GlobalLeaseFence{Holder: first}.Predicate()); n != 0 {
		t.Fatalf("fenced writeback after expiry affected %d rows, want 0", n)
	}
	if ok, err := store.Renew(ctx, db.GlobalLeaseName, first, leaseTTL); err != nil || ok {
		t.Fatalf("Renew of an expired lease = %v, %v", ok, err)
	}
	second, ok, err := store.Acquire(ctx, db.GlobalLeaseName, "controller-0", leaseTTL)
	if err != nil || !ok || second == first {
		t.Fatalf("re-Acquire = %q, %v, %v; want a new holder", second, ok, err)
	}
	if n := writebackRows(t, pool, db.GlobalLeaseFence{Holder: first}.Predicate()); n != 0 {
		t.Fatalf("writeback of the previous term affected %d rows, want 0", n)
	}
	if n := writebackRows(t, pool, db.GlobalLeaseFence{Holder: second}.Predicate()); n != 1 {
		t.Fatalf("writeback of the current term affected %d rows, want 1", n)
	}
}

// AC-RT-024 (8): a takeover waits for a writeback that already share-locked the lease row, and fences it out afterwards.
func TestLeaseTakeoverWaitsForInFlightWriteback(t *testing.T) {
	dsn := dbtest.NewDatabase(t)
	pool, registry := openPool(t, dsn, dbtest.SessionConfig())
	shards := newShardLeaseStore(t, pool, registry)
	ctx := context.Background()
	mustExec(t, pool, "CREATE TABLE wb (id int PRIMARY KEY, phase text)")
	mustExec(t, pool, "INSERT INTO wb VALUES (1, 'PENDING')")
	held := acquireShard(t, pool, shards, db.ShardLeaseAcquire{ShardID: "s1", AgentInstanceID: "agent-a", HolderID: "c0", LocalTerm: 1, StaleAfter: time.Minute, TTL: leaseTTL})
	fence := db.ShardLeaseFence{ShardID: "s1", Holder: "c0", Epoch: held.Epoch}

	inFlight := beginRaw(t, dsn)
	if n, err := writeback(ctx, inFlight, "RUNNING", fence.Predicate()); err != nil || n != 1 {
		t.Fatalf("in-flight writeback = %d, %v", n, err)
	}
	type acquired struct {
		lease db.ShardLease
		ok    bool
		err   error
	}
	done := make(chan acquired, 1)
	go func() {
		var a acquired
		a.err = pool.InTx(ctx, db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
			var err error
			a.lease, a.ok, err = shards.Acquire(ctx, tx, db.ShardLeaseAcquire{ShardID: "s1", AgentInstanceID: "agent-b", HolderID: "c1", LocalTerm: 2, StaleAfter: time.Minute, TTL: leaseTTL})
			return err
		})
		done <- a
	}()
	waitForLockWait(t, pool)
	select {
	case a := <-done:
		t.Fatalf("takeover finished while a writeback held the lease row: %+v", a)
	default:
	}
	inFlight.commit()
	a := <-done
	if a.err != nil || !a.ok || a.lease.Epoch != held.Epoch+1 {
		t.Fatalf("takeover = %+v", a)
	}
	if n := writebackRows(t, pool, fence.Predicate()); n != 0 {
		t.Fatalf("writeback of the old holder after the takeover affected %d rows, want 0", n)
	}
}

func TestLeaseRenewalGivesUpOnLockWaitsAndCountsThem(t *testing.T) {
	dsn := dbtest.NewDatabase(t)
	session := db.SessionConfig{StatementTimeout: time.Minute, LockTimeout: time.Minute, WritebackLockTimeout: shortTimeout}
	pool, registry := openPool(t, dsn, session)
	global := newLeaseStore(t, pool, registry)
	shards := newShardLeaseStore(t, pool, registry)
	ctx := context.Background()
	holder, _, err := global.Acquire(ctx, db.GlobalLeaseName, "controller-0", leaseTTL)
	if err != nil {
		t.Fatal(err)
	}
	lease := acquireShard(t, pool, shards, db.ShardLeaseAcquire{ShardID: "s1", AgentInstanceID: "a", HolderID: "c0", LocalTerm: 1, StaleAfter: time.Minute, TTL: leaseTTL})

	locker := beginRaw(t, dsn)
	if _, err := locker.Exec(ctx, "SELECT 1 FROM leases, shard_leases FOR UPDATE"); err != nil {
		t.Fatal(err)
	}
	if ok, err := global.Renew(ctx, db.GlobalLeaseName, holder, leaseTTL); ok || !isLockTimeout(err) {
		t.Fatalf("global Renew under a row lock = %v, %v; want a lock timeout", ok, err)
	}
	if ok, err := shards.Renew(ctx, "s1", "c0", lease.Epoch, leaseTTL); ok || !isLockTimeout(err) {
		t.Fatalf("shard Renew under a row lock = %v, %v; want a lock timeout", ok, err)
	}
	locker.rollback()
	for _, label := range []string{db.GlobalLeaseName, "shard"} {
		if got := metricValue(t, registry, "idekube_db_lease_renew_lock_waits_total", map[string]string{"lease": label}); got != 1 {
			t.Errorf("renew lock waits{lease=%s} = %v, want 1", label, got)
		}
	}
}

func isLockTimeout(err error) bool {
	kind, ok := db.ClassifySessionTimeout(err)
	return ok && kind == db.SessionTimeoutLock
}
