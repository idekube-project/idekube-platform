// Package db holds the PostgreSQL pool and the transaction every request and
// background job runs in.
package db

import (
	"context"
	"errors"
	"fmt"
	neturl "net/url"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

// DBTX is what sqlc-generated queries run against.
type DBTX interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Timeouts are what Open sets on every connection unless its URL does.
var Timeouts = map[string]string{
	"lock_timeout":                        "30s",
	"idle_in_transaction_session_timeout": "5min",
	"statement_timeout":                   "5min",
}

func Open(ctx context.Context, url string) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("database url: %w", err)
	}
	// Unless the URL says, e.g. with pool_max_conns=10 for several replicas
	// that share a server's connection limit.
	if parsed, err := neturl.Parse(url); err != nil || !parsed.Query().Has("pool_max_conns") {
		cfg.MaxConns = 40
	}
	// Unless the URL says, nothing waits for a lock, idles in a transaction
	// or runs for long: a request stuck behind a stuck transaction would hold
	// its connection forever, and a pool runs out of connections.
	for param, value := range Timeouts {
		if _, ok := cfg.ConnConfig.RuntimeParams[param]; !ok {
			cfg.ConnConfig.RuntimeParams[param] = value
		}
	}
	cfg.AfterConnect = func(_ context.Context, conn *pgx.Conn) error {
		// Timestamps leave the API in UTC whatever the server's time zone.
		conn.TypeMap().RegisterType(&pgtype.Type{
			Name: "timestamptz", OID: pgtype.TimestamptzOID, Codec: &pgtype.TimestamptzCodec{ScanLocation: time.UTC},
		})
		return nil
	}
	return pgxpool.NewWithConfig(ctx, cfg)
}

// Tx is a transaction that begins on its first statement, so handlers that
// never touch the database cost nothing. Hooks registered with OnCommit run
// once it is durable.
type Tx struct {
	pool  *pgxpool.Pool
	tx    pgx.Tx
	hooks []func(context.Context)
	// Committed or rolled back: a statement now would run in a transaction of
	// its own that nobody commits.
	done bool
}

// ErrFinished is what a statement on a finished transaction fails with.
var ErrFinished = errors.New("the transaction has finished")

func Begin(pool *pgxpool.Pool) *Tx {
	return &Tx{pool: pool}
}

func (t *Tx) begin(ctx context.Context) (pgx.Tx, error) {
	if t.done {
		return nil, ErrFinished
	}
	if t.tx == nil {
		tx, err := t.pool.Begin(ctx)
		if err != nil {
			return nil, err
		}
		t.tx = tx
	}
	return t.tx, nil
}

func (t *Tx) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	tx, err := t.begin(ctx)
	if err != nil {
		return pgconn.CommandTag{}, err
	}
	return tx.Exec(ctx, sql, args...)
}

func (t *Tx) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	tx, err := t.begin(ctx)
	if err != nil {
		return nil, err
	}
	return tx.Query(ctx, sql, args...)
}

func (t *Tx) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	tx, err := t.begin(ctx)
	if err != nil {
		return errRow{err}
	}
	return tx.QueryRow(ctx, sql, args...)
}

// OnCommit runs hook after the transaction commits, e.g. to notify other replicas.
func (t *Tx) OnCommit(hook func(context.Context)) {
	t.hooks = append(t.hooks, hook)
}

// Commit makes the work durable, then runs the hooks.
func (t *Tx) Commit(ctx context.Context) error {
	t.done = true
	if t.tx != nil {
		err := t.tx.Commit(ctx)
		t.tx = nil
		if err != nil {
			return err
		}
	}
	for _, hook := range t.hooks {
		hook(context.WithoutCancel(ctx))
	}
	t.hooks = nil
	return nil
}

// Rollback discards the work unless it was committed already.
func (t *Tx) Rollback(ctx context.Context) {
	t.done = true
	if t.tx != nil {
		_ = t.tx.Rollback(context.WithoutCancel(ctx))
		t.tx = nil
	}
	t.hooks = nil
}

// Nested runs fn in a savepoint: its work and hooks are dropped if it fails,
// while the enclosing transaction carries on.
func (t *Tx) Nested(ctx context.Context, fn func(*Tx) error) error {
	tx, err := t.begin(ctx)
	if err != nil {
		return err
	}
	savepoint, err := tx.Begin(ctx)
	if err != nil {
		return err
	}
	inner := &Tx{pool: t.pool, tx: savepoint}
	if err := fn(inner); err != nil {
		_ = savepoint.Rollback(ctx)
		return err
	}
	if err := savepoint.Commit(ctx); err != nil {
		return err
	}
	t.hooks = append(t.hooks, inner.hooks...)
	return nil
}

// In runs fn in its own transaction, for work outside a request.
func In(ctx context.Context, pool *pgxpool.Pool, fn func(*Tx) error) error {
	tx := Begin(pool)
	defer tx.Rollback(ctx)
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

type errRow struct{ err error }

func (r errRow) Scan(...any) error { return r.err }

// IsUniqueViolation reports a statement that broke a unique constraint.
func IsUniqueViolation(err error) bool {
	pgErr, ok := errors.AsType[*pgconn.PgError](err)
	return ok && pgErr.Code == "23505"
}

// IsForeignKeyViolation reports a statement that broke a foreign key.
func IsForeignKeyViolation(err error) bool {
	pgErr, ok := errors.AsType[*pgconn.PgError](err)
	return ok && pgErr.Code == "23503"
}

// IsNotFound reports a query that matched no row.
func IsNotFound(err error) bool {
	return errors.Is(err, pgx.ErrNoRows)
}
