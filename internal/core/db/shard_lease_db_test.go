package db_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/idekube-project/idekube-platform/internal/core/db"
	"github.com/idekube-project/idekube-platform/internal/core/db/dbtest"
)

func newShardLeaseStore(t *testing.T, runner db.TxRunner, registerer prometheus.Registerer) db.ShardLeaseStore {
	t.Helper()
	store, err := db.NewShardLeaseStore(runner, registerer)
	if err != nil {
		t.Fatal(err)
	}
	return store
}

func tryAcquireShard(t *testing.T, runner db.TxRunner, store db.ShardLeaseStore, in db.ShardLeaseAcquire) (db.ShardLease, bool) {
	t.Helper()
	var lease db.ShardLease
	var ok bool
	err := runner.InTx(context.Background(), db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
		var err error
		lease, ok, err = store.Acquire(ctx, tx, in)
		return err
	})
	if err != nil {
		t.Fatalf("Acquire(%+v): %v", in, err)
	}
	return lease, ok
}

func acquireShard(t *testing.T, runner db.TxRunner, store db.ShardLeaseStore, in db.ShardLeaseAcquire) db.ShardLease {
	t.Helper()
	lease, ok := tryAcquireShard(t, runner, store, in)
	if !ok {
		t.Fatalf("Acquire(%+v) refused; lease %+v", in, lease)
	}
	return lease
}

// AC-RT-024 / INV-RT-012: acquisition succeeds only under (a) expiry, (b) the same agent instance with a holder that
// stopped renewing, or (c) a higher local term, and every acquisition raises epoch to GREATEST(epoch, lastKnownEpoch)+1.
func TestShardLeaseAcquireConditions(t *testing.T) {
	const staleAfter = time.Minute
	tests := []struct {
		name    string
		setup   string
		in      db.ShardLeaseAcquire
		ok      bool
		wantEpo int64
	}{
		{name: "held by another agent", in: db.ShardLeaseAcquire{AgentInstanceID: "agent-b", HolderID: "c1", LocalTerm: 3}, ok: false, wantEpo: 5},
		{name: "same agent, holder still renewing", in: db.ShardLeaseAcquire{AgentInstanceID: "agent-a", HolderID: "c1", LocalTerm: 3}, ok: false, wantEpo: 5},
		{name: "lower local term", in: db.ShardLeaseAcquire{AgentInstanceID: "agent-b", HolderID: "c1", LocalTerm: 2}, ok: false, wantEpo: 5},
		{name: "(a) expired", setup: "UPDATE shard_leases SET expires_at = now() - interval '1 second'", in: db.ShardLeaseAcquire{AgentInstanceID: "agent-b", HolderID: "c1", LocalTerm: 1}, ok: true, wantEpo: 6},
		{name: "(b) same agent, holder stale", setup: "UPDATE shard_leases SET renewed_at = now() - interval '2 minutes'", in: db.ShardLeaseAcquire{AgentInstanceID: "agent-a", HolderID: "c1", LocalTerm: 3}, ok: true, wantEpo: 6},
		{name: "(b) does not apply to another agent", setup: "UPDATE shard_leases SET renewed_at = now() - interval '2 minutes'", in: db.ShardLeaseAcquire{AgentInstanceID: "agent-b", HolderID: "c1", LocalTerm: 3}, ok: false, wantEpo: 5},
		{name: "(c) higher local term", in: db.ShardLeaseAcquire{AgentInstanceID: "agent-b", HolderID: "c1", LocalTerm: 4}, ok: true, wantEpo: 6},
		{name: "last known epoch above the database", setup: "UPDATE shard_leases SET expires_at = now() - interval '1 second'", in: db.ShardLeaseAcquire{AgentInstanceID: "agent-a", HolderID: "c1", LocalTerm: 3, LastKnownEpoch: 9}, ok: true, wantEpo: 10},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pool, registry := dbtest.OpenWithRegistry(t, dbtest.SessionConfig())
			store := newShardLeaseStore(t, pool, registry)
			mustExec(t, pool, "INSERT INTO shard_leases VALUES ('s1', 'agent-a', 3, 'c0', 5, now() + interval '1 minute', now())")
			if tt.setup != "" {
				mustExec(t, pool, tt.setup)
			}
			in := tt.in
			in.ShardID, in.StaleAfter, in.TTL = "s1", staleAfter, leaseTTL
			lease, ok := tryAcquireShard(t, pool, store, in)
			if ok != tt.ok || lease.Epoch != tt.wantEpo {
				t.Fatalf("Acquire = %+v, %v; want ok %v at epoch %d", lease, ok, tt.ok, tt.wantEpo)
			}
			wantHolder, wantAgent := "c0", "agent-a"
			if ok {
				wantHolder, wantAgent = in.HolderID, in.AgentInstanceID
			}
			if lease.HolderID != wantHolder || lease.AgentInstanceID != wantAgent {
				t.Fatalf("lease = %+v, want holder %s of %s", lease, wantHolder, wantAgent)
			}
		})
	}
}

func TestShardLeaseLifecycle(t *testing.T) {
	pool, registry := dbtest.OpenWithRegistry(t, dbtest.SessionConfig())
	store := newShardLeaseStore(t, pool, registry)
	ctx := context.Background()
	in := db.ShardLeaseAcquire{ShardID: "s1", AgentInstanceID: "agent-a", HolderID: "c0", LocalTerm: 1, LastKnownEpoch: 0, StaleAfter: time.Minute, TTL: leaseTTL}

	if _, err := store.Get(ctx, "s1"); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("Get before the first acquisition = %v, want ErrNotFound", err)
	}
	lease := acquireShard(t, pool, store, in)
	if lease.Epoch != 1 || lease.HolderID != "c0" || lease.LocalTerm != 1 || !lease.ExpiresAt.After(lease.RenewedAt) {
		t.Fatalf("first acquisition = %+v", lease)
	}
	for range 20 {
		if ok, err := store.Renew(ctx, "s1", "c0", lease.Epoch, leaseTTL); err != nil || !ok {
			t.Fatalf("Renew = %v, %v", ok, err)
		}
	}
	if got, err := store.Get(ctx, "s1"); err != nil || got.Epoch != lease.Epoch || got.HolderID != "c0" {
		t.Fatalf("after renewals Get = %+v, %v; renewals must not change epoch", got, err)
	}
	for name, renew := range map[string]struct {
		holder string
		epoch  int64
	}{"other holder": {"c1", lease.Epoch}, "other epoch": {"c0", lease.Epoch + 1}} {
		if ok, err := store.Renew(ctx, "s1", renew.holder, renew.epoch, leaseTTL); err != nil || ok {
			t.Errorf("Renew by %s = %v, %v", name, ok, err)
		}
	}

	if err := store.Release(ctx, "s1", "c1", lease.Epoch); err != nil {
		t.Fatal(err)
	}
	if got, _ := store.Get(ctx, "s1"); got.HolderID != "c0" {
		t.Fatalf("Release by a non-holder changed the lease: %+v", got)
	}
	if err := store.Release(ctx, "s1", "c0", lease.Epoch); err != nil {
		t.Fatal(err)
	}
	if ok, err := store.Renew(ctx, "s1", "c0", lease.Epoch, leaseTTL); err != nil || ok {
		t.Fatalf("Renew after Release = %v, %v", ok, err)
	}
	next := acquireShard(t, pool, store, db.ShardLeaseAcquire{ShardID: "s1", AgentInstanceID: "agent-b", HolderID: "c1", LocalTerm: 1, StaleAfter: time.Minute, TTL: leaseTTL})
	if next.Epoch != lease.Epoch+1 {
		t.Fatalf("acquisition after Release = %+v, want epoch %d", next, lease.Epoch+1)
	}

	for _, bad := range []db.ShardLeaseAcquire{
		{AgentInstanceID: "a", HolderID: "h", StaleAfter: time.Minute, TTL: leaseTTL},
		{ShardID: "s", HolderID: "h", StaleAfter: time.Minute, TTL: leaseTTL},
		{ShardID: "s", AgentInstanceID: "a", StaleAfter: time.Minute, TTL: leaseTTL},
		{ShardID: "s", AgentInstanceID: "a", HolderID: "h", LocalTerm: -1, StaleAfter: time.Minute, TTL: leaseTTL},
		{ShardID: "s", AgentInstanceID: "a", HolderID: "h", TTL: leaseTTL},
		{ShardID: "s", AgentInstanceID: "a", HolderID: "h", StaleAfter: time.Minute},
	} {
		err := pool.InTx(ctx, db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
			_, _, err := store.Acquire(ctx, tx, bad)
			return err
		})
		if err == nil {
			t.Errorf("Acquire accepted %+v", bad)
		}
	}
}

// INV-RT-012: a holder ID names a controller replica, so cleanup of an older stream of the same replica releases only
// the epoch it held and never the lease a newer stream acquired.
func TestShardLeaseReleaseMatchesTheEpoch(t *testing.T) {
	pool, registry := dbtest.OpenWithRegistry(t, dbtest.SessionConfig())
	store := newShardLeaseStore(t, pool, registry)
	ctx := context.Background()
	old := acquireShard(t, pool, store, db.ShardLeaseAcquire{ShardID: "s1", AgentInstanceID: "a", HolderID: "c0", LocalTerm: 1, StaleAfter: time.Minute, TTL: leaseTTL})
	current := acquireShard(t, pool, store, db.ShardLeaseAcquire{ShardID: "s1", AgentInstanceID: "a", HolderID: "c0", LocalTerm: 2, StaleAfter: time.Minute, TTL: leaseTTL})
	if current.Epoch != old.Epoch+1 {
		t.Fatalf("reacquisition = %+v, want epoch %d", current, old.Epoch+1)
	}
	if err := store.Release(ctx, "s1", "c0", old.Epoch); err != nil {
		t.Fatal(err)
	}
	if ok, err := store.Renew(ctx, "s1", "c0", current.Epoch, leaseTTL); err != nil || !ok {
		t.Fatalf("Renew at epoch %d after releasing epoch %d = %v, %v; want the newer lease kept", current.Epoch, old.Epoch, ok, err)
	}
	if err := store.Release(ctx, "s1", "c0", current.Epoch); err != nil {
		t.Fatal(err)
	}
	if got, err := store.Get(ctx, "s1"); err != nil || got.HolderID != "" {
		t.Fatalf("after releasing the current epoch Get = %+v, %v; want no holder", got, err)
	}
}

func TestShardLeaseInvalidate(t *testing.T) {
	pool, registry := dbtest.OpenWithRegistry(t, dbtest.SessionConfig())
	store := newShardLeaseStore(t, pool, registry)
	ctx := context.Background()
	invalidate := func(shardID string) (db.ShardLease, error) {
		var lease db.ShardLease
		err := pool.InTx(ctx, db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
			var err error
			lease, err = store.Invalidate(ctx, tx, shardID)
			return err
		})
		return lease, err
	}
	held := acquireShard(t, pool, store, db.ShardLeaseAcquire{ShardID: "s1", AgentInstanceID: "a", HolderID: "c0", LocalTerm: 1, StaleAfter: time.Minute, TTL: leaseTTL})
	if _, err := invalidate("s1"); !errors.Is(err, db.ErrLeaseHeld) {
		t.Fatalf("Invalidate of a valid lease = %v, want ErrLeaseHeld", err)
	}
	if _, err := invalidate("missing"); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("Invalidate of an unknown shard = %v, want ErrNotFound", err)
	}
	mustExec(t, pool, "UPDATE shard_leases SET expires_at = now() - interval '1 second'")
	lease, err := invalidate("s1")
	if err != nil || lease.Epoch != held.Epoch+1 || lease.HolderID != "" {
		t.Fatalf("Invalidate of an expired lease = %+v, %v", lease, err)
	}
	if ok, err := store.Renew(ctx, "s1", "c0", held.Epoch, leaseTTL); err != nil || ok {
		t.Fatalf("Renew after Invalidate = %v, %v", ok, err)
	}
	next := acquireShard(t, pool, store, db.ShardLeaseAcquire{ShardID: "s1", AgentInstanceID: "a", HolderID: "c1", LocalTerm: 1, StaleAfter: time.Minute, TTL: leaseTTL})
	if next.Epoch != lease.Epoch+1 {
		t.Fatalf("acquisition after Invalidate = %+v, want epoch %d", next, lease.Epoch+1)
	}
}

// AC-INV-RT-002 (epoch) / INV-RT-009 / AC-RT-024 (6): a fenced writeback succeeds only for the Shard's current holder
// and epoch while the lease is valid.
func TestShardLeaseFenceAdmitsOnlyTheCurrentHolderAndEpoch(t *testing.T) {
	pool, registry := dbtest.OpenWithRegistry(t, dbtest.SessionConfig())
	store := newShardLeaseStore(t, pool, registry)
	mustExec(t, pool, "CREATE TABLE wb (id int PRIMARY KEY, phase text)")
	mustExec(t, pool, "INSERT INTO wb VALUES (1, 'PENDING')")
	lease := acquireShard(t, pool, store, db.ShardLeaseAcquire{ShardID: "s1", AgentInstanceID: "a", HolderID: "c0", LocalTerm: 1, StaleAfter: time.Minute, TTL: leaseTTL})
	acquireShard(t, pool, store, db.ShardLeaseAcquire{ShardID: "s2", AgentInstanceID: "b", HolderID: "c0", LocalTerm: 1, StaleAfter: time.Minute, TTL: leaseTTL})

	tests := []struct {
		name  string
		fence db.ShardLeaseFence
		want  int64
	}{
		{"current holder and epoch", db.ShardLeaseFence{ShardID: "s1", Holder: "c0", Epoch: lease.Epoch}, 1},
		{"stale epoch", db.ShardLeaseFence{ShardID: "s1", Holder: "c0", Epoch: lease.Epoch - 1}, 0},
		{"other holder", db.ShardLeaseFence{ShardID: "s1", Holder: "c1", Epoch: lease.Epoch}, 0},
		{"other shard", db.ShardLeaseFence{ShardID: "s3", Holder: "c0", Epoch: lease.Epoch}, 0},
		{"no holder", db.ShardLeaseFence{ShardID: "s1", Epoch: lease.Epoch}, 0},
	}
	for _, tt := range tests {
		if n := writebackRows(t, pool, tt.fence.Predicate()); n != tt.want {
			t.Errorf("%s: writeback affected %d rows, want %d", tt.name, n, tt.want)
		}
	}
	mustExec(t, pool, "UPDATE shard_leases SET expires_at = now() - interval '1 second' WHERE shard_id = 's1'")
	if n := writebackRows(t, pool, db.ShardLeaseFence{ShardID: "s1", Holder: "c0", Epoch: lease.Epoch}.Predicate()); n != 0 {
		t.Fatalf("writeback under an expired lease affected %d rows, want 0", n)
	}
}
