package db_test

import (
	"context"
	"testing"
	"time"

	"github.com/idekube-project/idekube-platform/internal/core/db"
	"github.com/idekube-project/idekube-platform/internal/core/db/dbtest"
)

// Short enough to keep the suite fast, far above scheduling noise.
const shortTimeout = 200 * time.Millisecond

// holdRowLock keeps row id=1 of items locked by another connection until the returned release function is called.
func holdRowLock(t *testing.T, dsn string) (release func()) {
	t.Helper()
	holder, _ := openPool(t, dsn, dbtest.SessionConfig())
	locked, done, finished := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		finished <- holder.InTx(context.Background(), db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
			if _, err := tx.Exec(ctx, "SELECT id FROM items WHERE id = 1 FOR UPDATE"); err != nil {
				return err
			}
			close(locked)
			<-done
			return nil
		})
	}()
	select {
	case <-locked:
	case err := <-finished:
		t.Fatalf("lock holder: %v", err)
	}
	return func() {
		close(done)
		if err := <-finished; err != nil {
			t.Errorf("lock holder: %v", err)
		}
	}
}

func lockRow(ctx context.Context, tx db.Tx) error {
	_, err := tx.Exec(ctx, "SELECT id FROM items WHERE id = 1 FOR UPDATE")
	return err
}

// Each session timeout fails its transaction, is classified for UNAVAILABLE mapping, and is counted by kind.
func TestSessionTimeoutsFailTheTransactionAndAreCounted(t *testing.T) {
	tests := []struct {
		kind    db.SessionTimeoutKind
		session db.SessionConfig
		fn      func(ctx context.Context, tx db.Tx) error
		locked  bool
	}{
		{
			kind:    db.SessionTimeoutStatement,
			session: db.SessionConfig{StatementTimeout: shortTimeout, WritebackLockTimeout: shortTimeout},
			fn: func(ctx context.Context, tx db.Tx) error {
				_, err := tx.Exec(ctx, "SELECT pg_sleep(30)")
				return err
			},
		},
		{
			kind:    db.SessionTimeoutLock,
			session: db.SessionConfig{StatementTimeout: time.Minute, LockTimeout: shortTimeout, WritebackLockTimeout: shortTimeout},
			fn:      lockRow,
			locked:  true,
		},
		{
			kind:    db.SessionTimeoutIdleInTransaction,
			session: db.SessionConfig{IdleInTransactionSessionTimeout: shortTimeout, WritebackLockTimeout: shortTimeout},
			fn: func(ctx context.Context, tx db.Tx) error {
				if _, err := tx.Exec(ctx, "SELECT 1"); err != nil {
					return err
				}
				time.Sleep(5 * shortTimeout)
				_, err := tx.Exec(ctx, "SELECT 1")
				return err
			},
		},
	}
	for _, tt := range tests {
		t.Run(string(tt.kind), func(t *testing.T) {
			dsn := dbtest.NewDatabase(t)
			setup, _ := openPool(t, dsn, dbtest.SessionConfig())
			mustExec(t, setup, "CREATE TABLE items (id int PRIMARY KEY)")
			mustExec(t, setup, "INSERT INTO items VALUES (1)")
			if tt.locked {
				defer holdRowLock(t, dsn)()
			}
			pool, registry := openPool(t, dsn, tt.session)
			err := pool.InTx(context.Background(), db.TxOptions{}, tt.fn)
			kind, ok := db.ClassifySessionTimeout(err)
			if !ok || kind != tt.kind {
				t.Fatalf("InTx error %v classified as %q, %v; want %q", err, kind, ok, tt.kind)
			}
			for _, other := range []db.SessionTimeoutKind{db.SessionTimeoutStatement, db.SessionTimeoutLock, db.SessionTimeoutIdleInTransaction} {
				want := 0.0
				if other == tt.kind {
					want = 1
				}
				if got := sessionTimeoutCount(t, registry, other); got != want {
					t.Errorf("idekube_db_session_timeouts_total{kind=%q} = %v, want %v", other, got, want)
				}
			}
			if err := pool.Ping(context.Background()); err != nil {
				t.Fatalf("pool unusable after the timeout: %v", err)
			}
		})
	}
}

func TestCallerCancellationIsNotASessionTimeout(t *testing.T) {
	pool, registry := dbtest.OpenWithRegistry(t, dbtest.SessionConfig())
	ctx, cancel := context.WithTimeout(context.Background(), shortTimeout)
	defer cancel()
	err := pool.InTx(ctx, db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
		_, err := tx.Exec(ctx, "SELECT pg_sleep(30)")
		return err
	})
	if err == nil {
		t.Fatal("statement outlived its context")
	}
	if kind, ok := db.ClassifySessionTimeout(err); ok {
		t.Fatalf("caller cancellation %v classified as session timeout %q", err, kind)
	}
	if got := sessionTimeoutCount(t, registry, db.SessionTimeoutStatement); got != 0 {
		t.Fatalf("statement timeouts counted %v, want 0", got)
	}
}

// The writeback lock timeout applies only inside the transaction that sets it.
func TestSetWritebackLockTimeout(t *testing.T) {
	dsn := dbtest.NewDatabase(t)
	session := db.SessionConfig{StatementTimeout: time.Minute, WritebackLockTimeout: shortTimeout}
	pool, registry := openPool(t, dsn, session)
	mustExec(t, pool, "CREATE TABLE items (id int PRIMARY KEY)")
	mustExec(t, pool, "INSERT INTO items VALUES (1)")
	release := holdRowLock(t, dsn)
	defer release()

	start := time.Now()
	err := pool.InTx(context.Background(), db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
		if err := db.SetWritebackLockTimeout(ctx, tx); err != nil {
			return err
		}
		return lockRow(ctx, tx)
	})
	if kind, ok := db.ClassifySessionTimeout(err); !ok || kind != db.SessionTimeoutLock {
		t.Fatalf("writeback lock wait = %v, want a lock timeout", err)
	}
	if elapsed := time.Since(start); elapsed >= session.StatementTimeout {
		t.Fatalf("lock wait took %s; the writeback timeout did not apply", elapsed)
	}
	if got := sessionTimeoutCount(t, registry, db.SessionTimeoutLock); got != 1 {
		t.Fatalf("lock timeouts counted %v, want 1", got)
	}
	if got := queryString(t, pool, "SELECT setting FROM pg_settings WHERE name = 'lock_timeout'"); got != "0" {
		t.Fatalf("lock_timeout after the transaction = %s, want the session value 0", got)
	}
}

type foreignTx struct{ db.Tx }

func TestSetWritebackLockTimeoutRejectsForeignTransactions(t *testing.T) {
	if err := db.SetWritebackLockTimeout(context.Background(), foreignTx{}); err == nil {
		t.Fatal("accepted a transaction not opened by db.DB")
	}
}
