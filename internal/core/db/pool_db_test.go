package db_test

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/idekube-project/idekube-platform/internal/core/db"
	"github.com/idekube-project/idekube-platform/internal/core/db/dbtest"
)

func TestOpenValidatesItsInputs(t *testing.T) {
	ctx := context.Background()
	const dsn = "postgres://nobody@127.0.0.1:1/none"
	session := dbtest.SessionConfig()
	if _, err := db.Open(ctx, dsn, db.SessionConfig{StatementTimeout: -time.Second, WritebackLockTimeout: time.Second}, prometheus.NewRegistry()); err == nil {
		t.Error("Open accepted a negative timeout")
	}
	if _, err := db.Open(ctx, "postgres://%zz", session, prometheus.NewRegistry()); err == nil {
		t.Error("Open accepted a malformed DSN")
	}
	if _, err := db.Open(ctx, dsn, session, nil); err == nil {
		t.Error("Open accepted a nil registerer")
	}
	if _, err := db.Open(ctx, dsn, session, prometheus.NewRegistry(), nil); err == nil {
		t.Error("Open accepted a nil connect hook")
	}
	shared := prometheus.NewRegistry()
	for range 2 {
		pool, err := db.Open(ctx, dsn, session, shared)
		if err != nil {
			t.Fatalf("second pool on a shared registry: %v", err)
		}
		pool.Close()
	}
}

func TestInTxCommitsRollsBackAndReportsRows(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.Open(t, dbtest.SessionConfig())
	mustExec(t, pool, "CREATE TABLE items (id int PRIMARY KEY, name text NOT NULL)")

	err := pool.InTx(ctx, db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
		n, err := tx.Exec(ctx, "INSERT INTO items VALUES (1, 'a'), (2, 'b')")
		if err == nil && n != 2 {
			t.Errorf("insert affected %d rows, want 2", n)
		}
		return err
	})
	if err != nil {
		t.Fatalf("commit: %v", err)
	}

	boom := errors.New("boom")
	err = pool.InTx(ctx, db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
		if _, err := tx.Exec(ctx, "INSERT INTO items VALUES (3, 'c')"); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("InTx error = %v, want fn's error", err)
	}

	func() {
		defer func() {
			if recover() == nil {
				t.Error("InTx swallowed the panic")
			}
		}()
		_ = pool.InTx(ctx, db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
			if _, err := tx.Exec(ctx, "INSERT INTO items VALUES (4, 'd')"); err != nil {
				return err
			}
			panic("bug")
		})
	}()

	if got := queryString(t, pool, "SELECT string_agg(id::text, ',' ORDER BY id) FROM items"); got != "1,2" {
		t.Fatalf("rows after rollback = %s, want 1,2", got)
	}

	err = pool.InTx(ctx, db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
		n, err := tx.Exec(ctx, "UPDATE items SET name = 'x' WHERE id = 99")
		if err == nil && n != 0 {
			t.Errorf("update of a missing row affected %d rows", n)
		}
		var name string
		if err := tx.QueryRow(ctx, "SELECT name FROM items WHERE id = 99").Scan(&name); !errors.Is(err, db.ErrNotFound) {
			t.Errorf("Scan of no row = %v, want ErrNotFound", err)
		}
		rows, err := tx.Query(ctx, "SELECT id FROM items ORDER BY id")
		if err != nil {
			return err
		}
		defer rows.Close()
		var ids []int
		for rows.Next() {
			var id int
			if err := rows.Scan(&id); err != nil {
				return err
			}
			ids = append(ids, id)
		}
		if len(ids) != 2 {
			t.Errorf("Query returned %v", ids)
		}
		return rows.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestInTxReadOnly(t *testing.T) {
	pool := dbtest.Open(t, dbtest.SessionConfig())
	mustExec(t, pool, "CREATE TABLE items (id int)")
	err := pool.InTx(context.Background(), db.TxOptions{ReadOnly: true}, func(ctx context.Context, tx db.Tx) error {
		_, err := tx.Exec(ctx, "INSERT INTO items VALUES (1)")
		return err
	})
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "25006" {
		t.Fatalf("write in a read-only transaction = %v, want SQLSTATE 25006", err)
	}
}

// Statements of one transaction see rows committed in between, even when the database default is stricter.
func TestInTxIsReadCommittedRegardlessOfDatabaseDefault(t *testing.T) {
	ctx := context.Background()
	dsn := dbtest.NewDatabase(t)
	setup, _ := openPool(t, dsn, dbtest.SessionConfig())
	name := queryString(t, setup, "SELECT current_database()")
	mustExec(t, setup, "ALTER DATABASE "+pgx.Identifier{name}.Sanitize()+" SET default_transaction_isolation = 'repeatable read'")
	mustExec(t, setup, "CREATE TABLE counter (v int)")
	mustExec(t, setup, "INSERT INTO counter VALUES (1)")
	setup.Close()

	pool, _ := openPool(t, dsn, dbtest.SessionConfig())
	err := pool.InTx(ctx, db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
		var isolation, dflt string
		if err := tx.QueryRow(ctx, "SELECT current_setting('transaction_isolation'), current_setting('default_transaction_isolation')").Scan(&isolation, &dflt); err != nil {
			return err
		}
		if isolation != "read committed" || dflt != "repeatable read" {
			t.Errorf("isolation %q with database default %q", isolation, dflt)
		}
		var before, after int
		if err := tx.QueryRow(ctx, "SELECT v FROM counter").Scan(&before); err != nil {
			return err
		}
		mustExec(t, pool, "UPDATE counter SET v = 2")
		if err := tx.QueryRow(ctx, "SELECT v FROM counter").Scan(&after); err != nil {
			return err
		}
		if before != 1 || after != 2 {
			t.Errorf("read %d then %d, want 1 then the concurrently committed 2", before, after)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestConnectionsCarryTheSessionTimeouts(t *testing.T) {
	session := db.SessionConfig{
		IdleInTransactionSessionTimeout: 61 * time.Second,
		StatementTimeout:                31 * time.Second,
		LockTimeout:                     11 * time.Second,
		WritebackLockTimeout:            3 * time.Second,
	}
	hook := &recordingHook{}
	pool, _ := openPool(t, dbtest.NewDatabase(t), session, hook)
	want := map[string]time.Duration{
		"idle_in_transaction_session_timeout": session.IdleInTransactionSessionTimeout,
		"statement_timeout":                   session.StatementTimeout,
		"lock_timeout":                        session.LockTimeout,
	}
	for name, d := range want {
		if got := queryString(t, pool, "SELECT setting FROM pg_settings WHERE name = $1", name); got != strconv.FormatInt(d.Milliseconds(), 10) {
			t.Errorf("%s = %sms, want %s", name, got, d)
		}
	}
	hook.mu.Lock()
	defer hook.mu.Unlock()
	if hook.calls == 0 || hook.statementTimeout != strconv.FormatInt(session.StatementTimeout.Milliseconds(), 10) {
		t.Fatalf("connect hook ran %d times and saw statement_timeout %q; want it to run with the session timeouts in effect", hook.calls, hook.statementTimeout)
	}
}

type recordingHook struct {
	mu               sync.Mutex
	calls            int
	statementTimeout string
	err              error
}

func (h *recordingHook) AfterConnect(ctx context.Context, conn *pgx.Conn) error {
	var setting string
	if err := conn.QueryRow(ctx, "SELECT setting FROM pg_settings WHERE name = 'statement_timeout'").Scan(&setting); err != nil {
		return err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.calls++
	h.statementTimeout = setting
	return h.err
}

func TestConnectHookFailureDiscardsTheConnection(t *testing.T) {
	hookErr := errors.New("identity check failed")
	pool, _ := openPool(t, dbtest.NewDatabase(t), dbtest.SessionConfig(), &recordingHook{err: hookErr})
	if err := pool.Ping(context.Background()); !errors.Is(err, hookErr) {
		t.Fatalf("Ping = %v, want the hook error", err)
	}
}

func TestPing(t *testing.T) {
	if err := dbtest.Open(t, dbtest.SessionConfig()).Ping(context.Background()); err != nil {
		t.Fatal(err)
	}
}
