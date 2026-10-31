package db

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
)

// ErrCommitOutcomeUnknown marks a COMMIT that may or may not have taken effect: the connection failed after the
// commit was sent and before the server answered.
var ErrCommitOutcomeUnknown = errors.New("db: commit outcome unknown")

// SessionConfig holds the per-connection timeouts; zero disables a timeout, except WritebackLockTimeout which must be set.
type SessionConfig struct {
	IdleInTransactionSessionTimeout, StatementTimeout, LockTimeout, WritebackLockTimeout time.Duration
}

func (c SessionConfig) validate() error {
	for _, d := range []struct {
		name  string
		value time.Duration
	}{
		{"idleInTransactionSessionTimeout", c.IdleInTransactionSessionTimeout},
		{"statementTimeout", c.StatementTimeout},
		{"lockTimeout", c.LockTimeout},
		{"writebackLockTimeout", c.WritebackLockTimeout},
	} {
		if err := validateTimeout(d.name, d.value); err != nil {
			return err
		}
	}
	if c.WritebackLockTimeout == 0 {
		return errors.New("db: session writebackLockTimeout must be set")
	}
	if c.LockTimeout > 0 && c.WritebackLockTimeout > c.LockTimeout {
		return fmt.Errorf("db: session writebackLockTimeout %s must not exceed lockTimeout %s", c.WritebackLockTimeout, c.LockTimeout)
	}
	return nil
}

func validateTimeout(name string, d time.Duration) error {
	if d < 0 || (d > 0 && d < time.Millisecond) {
		return fmt.Errorf("db: session %s %s must be 0 (disabled) or at least 1ms", name, d)
	}
	return nil
}

func (c SessionConfig) runtimeParams() map[string]string {
	return map[string]string{
		"idle_in_transaction_session_timeout": millis(c.IdleInTransactionSessionTimeout),
		"statement_timeout":                   millis(c.StatementTimeout),
		"lock_timeout":                        millis(c.LockTimeout),
	}
}

func millis(d time.Duration) string {
	return strconv.FormatInt(d.Milliseconds(), 10)
}

// ConnectHook runs on every new connection before the pool hands it out; an error discards the connection.
type ConnectHook interface {
	AfterConnect(ctx context.Context, conn *pgx.Conn) error
}

// DB is the platform's connection pool; every connection carries the session timeouts of its SessionConfig.
type DB struct {
	pool    *pgxpool.Pool
	session SessionConfig
	metrics *metrics
}

var _ TxRunner = (*DB)(nil)

// Open creates the pool without connecting; pool sizing comes from the DSN (pool_max_conns and friends).
func Open(ctx context.Context, dsn string, session SessionConfig, registerer prometheus.Registerer, hooks ...ConnectHook) (*DB, error) {
	if err := session.validate(); err != nil {
		return nil, err
	}
	poolConfig, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("db: parse DSN: %w", err)
	}
	for name, value := range session.runtimeParams() {
		poolConfig.ConnConfig.RuntimeParams[name] = value
	}
	for _, hook := range hooks {
		if hook == nil {
			return nil, errors.New("db: nil connect hook")
		}
	}
	if len(hooks) > 0 {
		poolConfig.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
			for _, hook := range hooks {
				if err := hook.AfterConnect(ctx, conn); err != nil {
					return fmt.Errorf("db: connect hook: %w", err)
				}
			}
			return nil
		}
	}
	m, err := newMetrics(registerer)
	if err != nil {
		return nil, err
	}
	pool, err := pgxpool.NewWithConfig(ctx, poolConfig)
	if err != nil {
		return nil, fmt.Errorf("db: create pool: %w", err)
	}
	return &DB{pool: pool, session: session, metrics: m}, nil
}

func (d *DB) Close() {
	d.pool.Close()
}

// Ping checks that a connection can be acquired and the server answers; /readyz uses it.
func (d *DB) Ping(ctx context.Context) error {
	if err := d.pool.Ping(ctx); err != nil {
		return fmt.Errorf("db: ping: %w", err)
	}
	return nil
}

func (d *DB) InTx(ctx context.Context, opts TxOptions, fn func(ctx context.Context, tx Tx) error) error {
	access := pgx.ReadWrite
	if opts.ReadOnly {
		access = pgx.ReadOnly
	}
	ptx, err := d.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted, AccessMode: access})
	if err != nil {
		return d.observe(ctx, fmt.Errorf("db: begin transaction: %w", err))
	}
	returned := false
	defer func() {
		if !returned {
			// fn panicked: release the connection while the panic propagates.
			_ = ptx.Rollback(context.WithoutCancel(ctx))
		}
	}()
	err = fn(ctx, &pgTx{tx: ptx, session: d.session})
	returned = true
	if err != nil {
		if rbErr := ptx.Rollback(context.WithoutCancel(ctx)); rbErr != nil && !errors.Is(rbErr, pgx.ErrTxClosed) {
			err = errors.Join(err, fmt.Errorf("db: rollback: %w", rbErr))
		}
		return d.observe(ctx, err)
	}
	if err := d.commit(ctx, ptx); err != nil {
		return d.observe(ctx, err)
	}
	return nil
}

// commit is not canceled with the caller, which may go away while the server commits, but it is bounded by the
// statement timeout when one is set.
func (d *DB) commit(ctx context.Context, ptx pgx.Tx) error {
	ctx = context.WithoutCancel(ctx)
	if d.session.StatementTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, d.session.StatementTimeout)
		defer cancel()
	}
	err := ptx.Commit(ctx)
	if err == nil {
		return nil
	}
	if commitNotApplied(err) {
		return fmt.Errorf("db: commit: %w", err)
	}
	return fmt.Errorf("db: commit: %w: %w", ErrCommitOutcomeUnknown, err)
}

// commitNotApplied reports a COMMIT that certainly did not take effect: it was never sent, or the server answered it
// with an ERROR, which ends the session's transaction without committing. A FATAL answer does not count: a backend
// terminated while waiting for synchronous replication has already committed locally.
func commitNotApplied(err error) bool {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.SeverityUnlocalized == "ERROR"
	}
	return errors.Is(err, pgx.ErrTxCommitRollback) || errors.Is(err, pgx.ErrTxClosed) || pgconn.SafeToRetry(err)
}

func (d *DB) observe(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return err
	}
	if kind, ok := ClassifySessionTimeout(err); ok {
		d.metrics.sessionTimeouts.WithLabelValues(string(kind)).Inc()
	}
	return err
}
