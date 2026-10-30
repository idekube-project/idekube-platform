package db

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/jackc/pgx/v5"
)

type Tx interface {
	// Exec returns the number of affected rows; conditional writes treat 0 as a lost race.
	Exec(ctx context.Context, sql string, args ...any) (int64, error)
	Query(ctx context.Context, sql string, args ...any) (Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) Row
}

type Rows interface {
	Next() bool
	Scan(dest ...any) error
	Err() error
	Close()
}

// Row.Scan returns ErrNotFound when the query produced no row.
type Row interface {
	Scan(dest ...any) error
}

// TxOptions has no isolation field: every transaction runs at READ COMMITTED.
type TxOptions struct {
	ReadOnly bool
}

type TxRunner interface {
	// InTx commits when fn returns nil and rolls back otherwise.
	InTx(ctx context.Context, opts TxOptions, fn func(ctx context.Context, tx Tx) error) error
}

type pgTx struct {
	tx      pgx.Tx
	session SessionConfig
}

var _ Tx = (*pgTx)(nil)

func (t *pgTx) Exec(ctx context.Context, sql string, args ...any) (int64, error) {
	tag, err := t.tx.Exec(ctx, sql, args...)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

func (t *pgTx) Query(ctx context.Context, sql string, args ...any) (Rows, error) {
	return t.tx.Query(ctx, sql, args...)
}

func (t *pgTx) QueryRow(ctx context.Context, sql string, args ...any) Row {
	return pgRow{row: t.tx.QueryRow(ctx, sql, args...)}
}

type pgRow struct {
	row pgx.Row
}

func (r pgRow) Scan(dest ...any) error {
	err := r.row.Scan(dest...)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

type errRow struct {
	err error
}

func (r errRow) Scan(...any) error { return r.err }

// SetWritebackLockTimeout lowers lock_timeout to the configured writeback value for the rest of tx.
// Reconcile writebacks and lease renewals call it first so they give up quickly instead of queueing behind row locks.
func SetWritebackLockTimeout(ctx context.Context, tx Tx) error {
	t, ok := tx.(*pgTx)
	if !ok {
		return fmt.Errorf("db: set writeback lock timeout: %T is not a transaction opened by db.DB", tx)
	}
	value := strconv.FormatInt(t.session.WritebackLockTimeout.Milliseconds(), 10)
	if _, err := t.Exec(ctx, "SELECT set_config('lock_timeout', $1, true)", value); err != nil {
		return fmt.Errorf("db: set writeback lock timeout: %w", err)
	}
	return nil
}
