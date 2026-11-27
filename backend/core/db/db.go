// Package db holds the PostgreSQL pool and the transaction every request and
// background job runs in.
package db

import (
	"context"
	"errors"
	"fmt"
	"maps"
	neturl "net/url"
	"strings"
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
// PostgreSQL formats 60s as "1min" in current_setting()/SHOW.
var Timeouts = map[string]string{
	"lock_timeout":                        "30s",
	"idle_in_transaction_session_timeout": "1min",
	"statement_timeout":                   "1min",
}

func Open(ctx context.Context, url string) (*pgxpool.Pool, error) {
	return open(ctx, url, nil)
}

// OpenRead opens a pool for read-only traffic, e.g. against a read replica,
// with every connection defaulting to read-only transactions.
func OpenRead(ctx context.Context, url string) (*pgxpool.Pool, error) {
	return open(ctx, url, map[string]string{"default_transaction_read_only": "on"})
}

func open(ctx context.Context, url string, params map[string]string) (*pgxpool.Pool, error) {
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
	maps.Copy(cfg.ConnConfig.RuntimeParams, params)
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
// never touch the database cost nothing. In read mode (BeginRead), read-only
// queries run directly against readPool in autocommit mode without BEGIN or
// COMMIT, and any write, lock, savepoint or OnCommit hook promotes it to a
// real transaction on the primary pool. Hooks registered with OnCommit run
// once it is durable.
type Tx struct {
	pool     *pgxpool.Pool
	readPool *pgxpool.Pool
	readMode bool
	tx       pgx.Tx
	hooks    []func(context.Context)
	// Committed or rolled back: a statement now would run in a transaction of
	// its own that nobody commits.
	done bool
}

// ErrFinished is what a statement on a finished transaction fails with.
var ErrFinished = errors.New("the transaction has finished")

func Begin(pool *pgxpool.Pool) *Tx {
	return &Tx{pool: pool}
}

// BeginRead starts a read-optimized Tx that executes read-only Query and
// QueryRow calls directly on readPool in autocommit mode (no BEGIN/COMMIT).
// Any mutating or locking statement, Exec, Nested or OnCommit seamlessly
// promotes the Tx to a real transaction on primary.
func BeginRead(primary, readPool *pgxpool.Pool) *Tx {
	if readPool == nil {
		readPool = primary
	}
	return &Tx{pool: primary, readPool: readPool, readMode: true}
}

// Active reports whether a real database transaction has been started on the
// primary pool.
func (t *Tx) Active() bool {
	return t.tx != nil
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
		t.readMode = false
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
	if t.done {
		return nil, ErrFinished
	}
	if t.readMode && t.tx == nil && !needsPrimaryTx(sql) {
		return t.readPool.Query(ctx, sql, args...)
	}
	tx, err := t.begin(ctx)
	if err != nil {
		return nil, err
	}
	return tx.Query(ctx, sql, args...)
}

func (t *Tx) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	if t.done {
		return errRow{ErrFinished}
	}
	if t.readMode && t.tx == nil && !needsPrimaryTx(sql) {
		return t.readPool.QueryRow(ctx, sql, args...)
	}
	tx, err := t.begin(ctx)
	if err != nil {
		return errRow{err}
	}
	return tx.QueryRow(ctx, sql, args...)
}

// OnCommit runs hook after the transaction commits, e.g. to notify other replicas.
func (t *Tx) OnCommit(hook func(context.Context)) {
	t.readMode = false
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

// needsPrimaryTx reports whether sql mutates data, acquires row/advisory locks,
// or advances a sequence, and must therefore run inside a primary transaction
// rather than autocommit on a read pool.
func needsPrimaryTx(sql string) bool {
	i := 0
	first := ""
	isWith := false
	prevFor := false
	for i < len(sql) {
		// Skip whitespace.
		c := sql[i]
		if c <= ' ' {
			i++
			continue
		}
		// Line comment: -- ...\n
		if c == '-' && i+1 < len(sql) && sql[i+1] == '-' {
			i += 2
			for i < len(sql) && sql[i] != '\n' {
				i++
			}
			continue
		}
		// Block comment: /* ... */ (PostgreSQL supports nesting).
		if c == '/' && i+1 < len(sql) && sql[i+1] == '*' {
			i += 2
			depth := 1
			for i < len(sql) && depth > 0 {
				if sql[i] == '/' && i+1 < len(sql) && sql[i+1] == '*' {
					depth++
					i += 2
				} else if sql[i] == '*' && i+1 < len(sql) && sql[i+1] == '/' {
					depth--
					i += 2
				} else {
					i++
				}
			}
			continue
		}
		// Single- or double-quoted literal/identifier.
		if c == '\'' || c == '"' {
			quote := c
			i++
			for i < len(sql) {
				if sql[i] == quote {
					i++
					if i < len(sql) && sql[i] == quote {
						i++
						continue
					}
					break
				}
				i++
			}
			prevFor = false
			continue
		}
		// Dollar-quoted string: $$...$$ or $tag$...$tag$ (not $1 parameter).
		if c == '$' {
			if end, ok := skipDollarQuote(sql, i); ok {
				i = end
				prevFor = false
				continue
			}
		}
		// SQL identifier / keyword.
		if isIdentStart(c) {
			start := i
			i++
			for i < len(sql) && isIdentPart(sql[i]) {
				i++
			}
			word := sql[start:i]
			if first == "" {
				first = word
				if !strings.EqualFold(word, "SELECT") && !strings.EqualFold(word, "WITH") &&
					!strings.EqualFold(word, "VALUES") && !strings.EqualFold(word, "SHOW") {
					return true
				}
				isWith = strings.EqualFold(word, "WITH")
				continue
			}
			if isWith && (strings.EqualFold(word, "INSERT") || strings.EqualFold(word, "UPDATE") ||
				strings.EqualFold(word, "DELETE") || strings.EqualFold(word, "MERGE")) {
				return true
			}
			if prevFor && (strings.EqualFold(word, "UPDATE") || strings.EqualFold(word, "NO") ||
				strings.EqualFold(word, "SHARE") || strings.EqualFold(word, "KEY")) {
				return true
			}
			if strings.EqualFold(word, "NEXTVAL") || strings.EqualFold(word, "SETVAL") ||
				hasPrefixFold(word, "PG_ADVISORY_") || hasPrefixFold(word, "PG_TRY_ADVISORY_") {
				return true
			}
			prevFor = strings.EqualFold(word, "FOR")
			continue
		}
		prevFor = false
		i++
	}
	return false
}

func skipDollarQuote(sql string, start int) (int, bool) {
	j := start + 1
	if j < len(sql) && isIdentStart(sql[j]) {
		j++
		for j < len(sql) && isIdentPart(sql[j]) {
			j++
		}
	}
	if j >= len(sql) || sql[j] != '$' {
		return start, false
	}
	tag := sql[start : j+1]
	rest := sql[j+1:]
	if idx := strings.Index(rest, tag); idx >= 0 {
		return j + 1 + idx + len(tag), true
	}
	return len(sql), true
}

func isIdentStart(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_'
}

func isIdentPart(c byte) bool {
	return isIdentStart(c) || c >= '0' && c <= '9' || c == '$'
}

func hasPrefixFold(s, prefix string) bool {
	return len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix)
}
