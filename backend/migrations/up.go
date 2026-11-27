package migrations

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"
)

// Set is the migrations of one module, applied in module order after the
// server's own and recorded in a version table of the module's, goose_<name>.
// A plugin's tables are named <name>_..., so that plugins never collide, and
// reference other tables ON DELETE CASCADE or SET NULL: the platform deletes
// rows of its own outright, and a plugin must never stop it.
type Set struct {
	Name   string
	FS     fs.FS
	Plugin bool
}

// Up brings the schema up to date: the server's own migrations, then those
// of each module. Concurrent runs, e.g. replicas starting together,
// serialize on one PostgreSQL session advisory lock spanning the entire loop.
func Up(ctx context.Context, pool *pgxpool.Pool, modules ...Set) error {
	// A migration may rewrite a large table: it runs as long as it takes,
	// though it still waits for no lock longer than the pool's connections.
	cfg := pool.Config().ConnConfig.Copy()
	cfg.RuntimeParams["statement_timeout"] = "0"
	db := stdlib.OpenDB(*cfg)
	defer func() { _ = db.Close() }()

	// Hold one session advisory lock from before the first tables() snapshot
	// through the final confined() check, using goose's default lock ID so
	// concurrent replicas (including older releases) serialize completely and
	// wake immediately when the holder finishes.
	lockConn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = lockConn.Close() }()
	if _, err := lockConn.ExecContext(ctx, "SET lock_timeout = '0'"); err != nil {
		return err
	}
	if _, err := lockConn.ExecContext(ctx, "SELECT pg_advisory_lock($1)", lock.DefaultLockID); err != nil {
		return err
	}
	defer func() {
		unlockCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		_, _ = lockConn.ExecContext(unlockCtx, "SELECT pg_advisory_unlock($1)", lock.DefaultLockID)
	}()

	sets := append([]Set{{FS: FS}}, modules...)
	for _, set := range sets {
		before, err := tables(ctx, db)
		if err != nil {
			return err
		}
		var options []goose.ProviderOption
		if set.Name != "" {
			options = append(options, goose.WithTableName("goose_"+set.Name))
		}
		provider, err := goose.NewProvider(goose.DialectPostgres, db, set.FS, options...)
		if err != nil {
			return err
		}
		results, err := provider.Up(ctx)
		for _, result := range results {
			slog.Info("applied migration", "logger", "migrations", "module", set.Name,
				"version", result.Source.Version, "path", result.Source.Path, "took", result.Duration)
		}
		if err != nil {
			return err
		}
		if set.Plugin {
			if err := confined(ctx, db, set.Name, before); err != nil {
				return err
			}
		}
	}
	return nil
}

func tables(ctx context.Context, db *sql.DB) (map[string]bool, error) {
	rows, err := db.QueryContext(ctx, "SELECT tablename FROM pg_tables WHERE schemaname = current_schema()")
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	names := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		names[name] = true
	}
	return names, rows.Err()
}

// confined checks that a plugin's migrations kept to its own tables.
func confined(ctx context.Context, db *sql.DB, plugin string, before map[string]bool) error {
	after, err := tables(ctx, db)
	if err != nil {
		return err
	}
	prefix := plugin + "_"
	for name := range after {
		if !before[name] && !strings.HasPrefix(name, prefix) && name != "goose_"+plugin {
			return fmt.Errorf("plugin %s created table %s; its tables are named %s<something>", plugin, name, prefix)
		}
	}
	rows, err := db.QueryContext(ctx, `
		SELECT src.relname, c.conname
		FROM pg_constraint c
		JOIN pg_class src ON src.oid = c.conrelid
		JOIN pg_namespace ns ON ns.oid = src.relnamespace
		JOIN pg_class dst ON dst.oid = c.confrelid
		WHERE c.contype = 'f'
			AND c.confdeltype NOT IN ('c', 'n')
			AND ns.nspname = current_schema()
			AND starts_with(src.relname, $1)
			AND NOT starts_with(dst.relname, $1)`, prefix)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	var errs []error
	for rows.Next() {
		var table, constraint string
		if err := rows.Scan(&table, &constraint); err != nil {
			return err
		}
		errs = append(errs, fmt.Errorf("plugin %s: %s.%s must be ON DELETE CASCADE or SET NULL", plugin, table, constraint))
	}
	return errors.Join(append(errs, rows.Err())...)
}
