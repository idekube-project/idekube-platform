package db

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/golang-migrate/migrate/v4"
	migratepgx "github.com/golang-migrate/migrate/v4/database/pgx/v5"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
)

type MigrationConfig struct {
	// StatementTimeout bounds each migration transaction and every lock wait of a migration session.
	StatementTimeout time.Duration
}

type SchemaStatus struct {
	// Current is 0 before the first migration.
	Current uint
	// Dirty means migration Current failed; a migration file runs as one transaction, so nothing of it was applied.
	Dirty  bool
	Latest uint
}

// Check fails when the database lags this binary or is dirty. A newer schema passes: during a rolling upgrade the
// previous release keeps serving on the next release's schema.
func (s SchemaStatus) Check() error {
	if s.Dirty || s.Current < s.Latest {
		return &SchemaVersionError{Current: s.Current, Latest: s.Latest, Dirty: s.Dirty}
	}
	return nil
}

type SchemaVersionError struct {
	Current, Latest uint
	Dirty           bool
}

func (e *SchemaVersionError) Error() string {
	if e.Dirty {
		return fmt.Sprintf("db: schema version %d is dirty after a failed migration; this binary requires version %d", e.Current, e.Latest)
	}
	return fmt.Sprintf("db: schema version %d does not match version %d required by this binary", e.Current, e.Latest)
}

const schemaMigrationsTable = "schema_migrations"

// The platform's advisory locks share one class of the two-key space, which never overlaps golang-migrate's single-key
// lock.
const (
	advisoryLockClass       int32 = 0x69646b75
	migrationLockObject     int32 = 1
	outboxCursorsLockObject int32 = 2
)

const sqlStateUndefinedTable = "42P01"

// Migrator applies the embedded forward-only migrations on its own connections, whose session timeouts come from
// MigrationConfig instead of the request-path SessionConfig.
type Migrator struct {
	connConfig *pgx.ConnConfig
	migration  MigrationConfig
	set        migrationSet
}

func NewMigrator(dsn string, session SessionConfig, migration MigrationConfig) (*Migrator, error) {
	set, err := loadMigrationSet(embeddedMigrations, embeddedMigrationsDir)
	if err != nil {
		return nil, err
	}
	return newMigrator(dsn, session, migration, set)
}

func newMigrator(dsn string, session SessionConfig, migration MigrationConfig, set migrationSet) (*Migrator, error) {
	if err := session.validate(); err != nil {
		return nil, err
	}
	if migration.StatementTimeout < time.Millisecond {
		return nil, fmt.Errorf("db: migration statementTimeout %s must be at least 1ms", migration.StatementTimeout)
	}
	poolConfig, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("db: parse DSN: %w", err)
	}
	connConfig := poolConfig.ConnConfig
	connConfig.RuntimeParams["idle_in_transaction_session_timeout"] = millis(session.IdleInTransactionSessionTimeout)
	connConfig.RuntimeParams["statement_timeout"] = millis(migration.StatementTimeout)
	connConfig.RuntimeParams["lock_timeout"] = millis(migration.StatementTimeout)
	return &Migrator{connConfig: connConfig, migration: migration, set: set}, nil
}

func (m *Migrator) Latest() uint {
	return m.set.latest
}

// Pending lists the embedded migrations above status.Current, oldest first.
func (m *Migrator) Pending(status SchemaStatus) []Migration {
	var pending []Migration
	for _, file := range m.set.files {
		if file.Version > status.Current {
			pending = append(pending, file)
		}
	}
	return pending
}

func (m *Migrator) Status(ctx context.Context) (SchemaStatus, error) {
	conn, err := pgx.ConnectConfig(ctx, m.connConfig)
	if err != nil {
		return SchemaStatus{}, fmt.Errorf("db: connect for migration status: %w", err)
	}
	current, dirty, err := readSchemaVersion(ctx, conn)
	if closeErr := conn.Close(context.WithoutCancel(ctx)); closeErr != nil {
		err = errors.Join(err, fmt.Errorf("db: close migration connection: %w", closeErr))
	}
	if err != nil {
		return SchemaStatus{}, err
	}
	return SchemaStatus{Current: current, Dirty: dirty, Latest: m.set.latest}, nil
}

// Up applies pending migrations and reports the version before and the last version this call applied, also when it
// then fails or ctx ends; from == to means this call applied nothing. When ctx ends, the migration in progress
// finishes and no further one starts. Concurrent callers serialize on an advisory lock, so exactly one of them applies
// each migration.
func (m *Migrator) Up(ctx context.Context) (from, to uint, err error) {
	conn, err := pgx.ConnectConfig(ctx, m.connConfig)
	if err != nil {
		return 0, 0, fmt.Errorf("db: connect for migration: %w", err)
	}
	defer func() {
		if closeErr := conn.Close(context.WithoutCancel(ctx)); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("db: close migration connection: %w", closeErr))
		}
	}()
	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock($1, $2)", advisoryLockClass, migrationLockObject); err != nil {
		return 0, 0, fmt.Errorf("db: acquire migration lock: %w", err)
	}
	defer func() {
		if _, unlockErr := conn.Exec(context.WithoutCancel(ctx), "SELECT pg_advisory_unlock($1, $2)", advisoryLockClass, migrationLockObject); unlockErr != nil {
			err = errors.Join(err, fmt.Errorf("db: release migration lock: %w", unlockErr))
		}
	}()
	from, dirty, err := readSchemaVersion(ctx, conn)
	if err != nil {
		return 0, 0, err
	}
	if dirty {
		return from, from, &SchemaVersionError{Current: from, Latest: m.set.latest, Dirty: true}
	}
	if from >= m.set.latest {
		return from, from, nil
	}
	to, err = m.apply(ctx, from)
	if err != nil {
		return from, to, err
	}
	current, dirty, err := readSchemaVersion(context.WithoutCancel(ctx), conn)
	switch {
	case err != nil:
		return from, to, err
	case current != to || dirty:
		return from, to, fmt.Errorf("db: the schema version is %d (dirty: %t) after applying the migrations up to %d", current, dirty, to)
	}
	return from, to, nil
}

// apply runs the migrations above from one at a time and returns the last version it applied, so the caller learns
// how far the schema moved even when a later migration fails.
func (m *Migrator) apply(ctx context.Context, from uint) (applied uint, err error) {
	applied = from
	sqlDB := stdlib.OpenDB(*m.connConfig)
	driver, err := migratepgx.WithInstance(sqlDB, &migratepgx.Config{
		MigrationsTable:  schemaMigrationsTable,
		StatementTimeout: m.migration.StatementTimeout,
	})
	if err != nil {
		return applied, errors.Join(fmt.Errorf("db: open migration driver: %w", err), sqlDB.Close())
	}
	source, err := iofs.New(m.set.fsys, m.set.dir)
	if err != nil {
		return applied, errors.Join(fmt.Errorf("db: open migration source: %w", err), driver.Close())
	}
	migrator, err := migrate.NewWithInstance("iofs", source, "pgx5", driver)
	if err != nil {
		return applied, errors.Join(fmt.Errorf("db: create migrator: %w", err), source.Close(), driver.Close())
	}
	defer func() {
		sourceErr, driverErr := migrator.Close()
		err = errors.Join(err, sourceErr, driverErr)
	}()
	migrator.LockTimeout = m.migration.StatementTimeout
	for _, next := range m.Pending(SchemaStatus{Current: from}) {
		if ctx.Err() != nil {
			return applied, fmt.Errorf("db: migration interrupted: %w", ctx.Err())
		}
		// One step at a time, always upwards: the advisory lock keeps the schema at applied between the steps.
		if err := migrator.Steps(1); err != nil {
			return applied, fmt.Errorf("db: apply migration %s: %w", next.File, err)
		}
		applied = next.Version
	}
	return applied, nil
}

type rowQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func readSchemaVersion(ctx context.Context, q rowQuerier) (uint, bool, error) {
	var version int64
	var dirty bool
	err := q.QueryRow(ctx, "SELECT version, dirty FROM "+schemaMigrationsTable+" LIMIT 1").Scan(&version, &dirty)
	var pgErr *pgconn.PgError
	switch {
	case errors.Is(err, pgx.ErrNoRows), errors.As(err, &pgErr) && pgErr.Code == sqlStateUndefinedTable:
		return 0, false, nil
	case err != nil:
		return 0, false, fmt.Errorf("db: read schema version: %w", err)
	case version < 0:
		return 0, dirty, nil
	}
	return uint(version), dirty, nil
}

// SchemaStatus reads the schema version through the pool, for readiness checks when automatic migration is disabled.
func (d *DB) SchemaStatus(ctx context.Context) (SchemaStatus, error) {
	latest, err := LatestSchemaVersion()
	if err != nil {
		return SchemaStatus{}, err
	}
	current, dirty, err := readSchemaVersion(ctx, d.pool)
	if err != nil {
		return SchemaStatus{}, err
	}
	return SchemaStatus{Current: current, Dirty: dirty, Latest: latest}, nil
}

// CheckSchema returns a *SchemaVersionError naming both versions when the database cannot serve this binary.
func (d *DB) CheckSchema(ctx context.Context) error {
	status, err := d.SchemaStatus(ctx)
	if err != nil {
		return err
	}
	return status.Check()
}
