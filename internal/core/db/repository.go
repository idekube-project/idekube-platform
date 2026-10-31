package db

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/idekube-project/idekube-platform/internal/core/db/sqlscan"
)

// Repository is the base that module repositories embed. Tenant-table SQL names its team column with a
// {scope:<column>} marker and runs through Exec, Query, or QueryRow, which require a TenantScope, replace each marker
// with the scope's predicate, and audit GlobalScope in the same transaction before the statement runs. PostgreSQL
// rejects unexpanded markers, and the tenant SQL static check rejects tenant-table SQL without one.
type Repository struct {
	runner TxRunner
	audit  ScopeAuditHook
}

func NewRepository(runner TxRunner, audit ScopeAuditHook) (Repository, error) {
	if runner == nil {
		return Repository{}, errors.New("db: repository needs a TxRunner")
	}
	if audit == nil {
		return Repository{}, errors.New("db: repository needs a ScopeAuditHook")
	}
	return Repository{runner: runner, audit: audit}, nil
}

func (r Repository) InTx(ctx context.Context, opts TxOptions, fn func(ctx context.Context, tx Tx) error) error {
	if r.runner == nil {
		return errUnconstructedRepository
	}
	return r.runner.InTx(ctx, opts, fn)
}

func (r Repository) Exec(ctx context.Context, tx Tx, scope TenantScope, sql string, args ...any) (int64, error) {
	sql, args, err := r.scoped(ctx, tx, scope, sql, args)
	if err != nil {
		return 0, err
	}
	return tx.Exec(ctx, sql, args...)
}

func (r Repository) Query(ctx context.Context, tx Tx, scope TenantScope, sql string, args ...any) (Rows, error) {
	sql, args, err := r.scoped(ctx, tx, scope, sql, args)
	if err != nil {
		return nil, err
	}
	return tx.Query(ctx, sql, args...)
}

func (r Repository) QueryRow(ctx context.Context, tx Tx, scope TenantScope, sql string, args ...any) Row {
	sql, args, err := r.scoped(ctx, tx, scope, sql, args)
	if err != nil {
		return errRow{err: err}
	}
	return tx.QueryRow(ctx, sql, args...)
}

var errUnconstructedRepository = errors.New("db: Repository used without NewRepository")

func (r Repository) scoped(ctx context.Context, tx Tx, scope TenantScope, sql string, args []any) (string, []any, error) {
	if r.audit == nil {
		return "", nil, errUnconstructedRepository
	}
	if tx == nil {
		return "", nil, errors.New("db: scoped statement without a transaction")
	}
	global, err := checkScope(scope)
	if err != nil {
		return "", nil, err
	}
	expanded, all, err := expandScope(sql, args, scope)
	if err != nil {
		return "", nil, err
	}
	if global != nil {
		if err := requireReadWrite(ctx, tx); err != nil {
			return "", nil, err
		}
		if err := r.audit.OnGlobalScope(ctx, tx, global.reason, global.actor); err != nil {
			return "", nil, fmt.Errorf("db: audit GlobalScope use: %w", err)
		}
	}
	return expanded, all, nil
}

const readOnlyCheckSQL = "SELECT current_setting('transaction_read_only') = 'on'"

// requireReadWrite asks the server rather than trusting the caller's TxOptions: a joining runner may hand out a
// transaction opened elsewhere.
func requireReadWrite(ctx context.Context, tx Tx) error {
	var readOnly bool
	if err := tx.QueryRow(ctx, readOnlyCheckSQL).Scan(&readOnly); err != nil {
		return fmt.Errorf("db: check the transaction access mode for GlobalScope: %w", err)
	}
	if readOnly {
		return errors.New("db: GlobalScope in a read-only transaction: its use is audited in the same transaction, which needs a read-write transaction")
	}
	return nil
}

func checkScope(scope TenantScope) (*globalScope, error) {
	switch s := scope.(type) {
	case nil:
		return nil, errors.New("db: nil TenantScope")
	case teamScope:
		return nil, s.validate()
	case subtreeScope:
		return nil, s.validate()
	case globalScope:
		if err := s.validate(); err != nil {
			return nil, err
		}
		return &s, nil
	default:
		return nil, fmt.Errorf("db: unsupported TenantScope %T; build it with TeamScope, SubtreeScope, or GlobalScope", scope)
	}
}

// expandScope replaces every scope marker with the parenthesized predicate; predicate arguments follow the caller's.
func expandScope(sql string, args []any, scope TenantScope) (string, []any, error) {
	tokens, err := sqlscan.Scan(sql)
	if err != nil {
		return "", nil, fmt.Errorf("db: scoped statement: %w", err)
	}
	all := append([]any(nil), args...)
	var b strings.Builder
	last, markers := 0, 0
	for _, t := range tokens {
		switch t.Kind {
		case sqlscan.Param:
			if _, err := paramIndex(t, len(args)); err != nil {
				return "", nil, fmt.Errorf("db: scoped statement: %w", err)
			}
		case sqlscan.ScopeMarker:
			predicate := scope.Predicate(t.Text)
			shifted, err := renumber(predicate.SQL, len(all), len(predicate.Args))
			if err != nil {
				return "", nil, fmt.Errorf("db: scope predicate: %w", err)
			}
			b.WriteString(sql[last:t.Start])
			b.WriteString("(" + shifted + ")")
			last = t.End
			all = append(all, predicate.Args...)
			markers++
		}
	}
	if markers == 0 {
		return "", nil, errors.New("db: scoped statement has no {scope:<column>} marker")
	}
	b.WriteString(sql[last:])
	return b.String(), all, nil
}
