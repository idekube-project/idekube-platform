// Package dbtest gives DB-backed tests a fresh database per test on the server named by IDEKUBE_TEST_DB_DSN.
// Tests skip when the variable is unset, so the fast gate runs without PostgreSQL; make test-db sets it.
package dbtest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/idekube-project/idekube-platform/internal/core/db"
)

const (
	DSNEnv         = "IDEKUBE_TEST_DB_DSN"
	databasePrefix = "idk_test_"
)

// SessionConfig returns timeouts generous enough that only tests that lower them on purpose ever hit one.
func SessionConfig() db.SessionConfig {
	return db.SessionConfig{
		IdleInTransactionSessionTimeout: time.Minute,
		StatementTimeout:                time.Minute,
		LockTimeout:                     30 * time.Second,
		WritebackLockTimeout:            10 * time.Second,
	}
}

func MigrationConfig() db.MigrationConfig {
	return db.MigrationConfig{StatementTimeout: time.Minute}
}

// NewDatabase creates a database with every migration applied, drops it when the test ends, and returns its DSN.
func NewDatabase(t testing.TB) string {
	t.Helper()
	dsn := NewEmptyDatabase(t)
	migrator, err := db.NewMigrator(dsn, SessionConfig(), MigrationConfig())
	if err != nil {
		t.Fatalf("dbtest: %v", err)
	}
	if _, _, err := migrator.Up(context.Background()); err != nil {
		t.Fatalf("dbtest: migrate: %v", err)
	}
	return dsn
}

// NewEmptyDatabase creates a database without migrations, drops it when the test ends, and returns its DSN.
func NewEmptyDatabase(t testing.TB) string {
	t.Helper()
	serverDSN := os.Getenv(DSNEnv)
	if serverDSN == "" {
		t.Skipf("dbtest: %s is not set; run make test-db", DSNEnv)
	}
	name := uniqueName(t)
	exec(t, serverDSN, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize())
	t.Cleanup(func() {
		exec(t, serverDSN, "DROP DATABASE IF EXISTS "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)")
	})
	dsn, err := withDatabase(serverDSN, name)
	if err != nil {
		t.Fatalf("dbtest: %v", err)
	}
	return dsn
}

// Open returns a pool on a fresh migrated database with a private metrics registry, closed when the test ends.
func Open(t testing.TB, session db.SessionConfig) *db.DB {
	t.Helper()
	pool, _ := OpenWithRegistry(t, session)
	return pool
}

func OpenWithRegistry(t testing.TB, session db.SessionConfig) (*db.DB, *prometheus.Registry) {
	t.Helper()
	registry := prometheus.NewRegistry()
	pool, err := db.Open(context.Background(), NewDatabase(t), session, registry)
	if err != nil {
		t.Fatalf("dbtest: open: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool, registry
}

func uniqueName(t testing.TB) string {
	t.Helper()
	suffix := make([]byte, 8)
	if _, err := rand.Read(suffix); err != nil {
		t.Fatalf("dbtest: random database name: %v", err)
	}
	return databasePrefix + hex.EncodeToString(suffix)
}

func exec(t testing.TB, dsn, sql string) {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("dbtest: connect to %s: %v", DSNEnv, err)
	}
	defer func() {
		if err := conn.Close(ctx); err != nil {
			t.Errorf("dbtest: close: %v", err)
		}
	}()
	if _, err := conn.Exec(ctx, sql); err != nil {
		t.Fatalf("dbtest: %s: %v", sql, err)
	}
}

// withDatabase points a URL or keyword/value DSN at another database on the same server.
func withDatabase(dsn, name string) (string, error) {
	if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
		u, err := url.Parse(dsn)
		if err != nil {
			return "", fmt.Errorf("parse %s: %w", DSNEnv, err)
		}
		u.Path = "/" + name
		return u.String(), nil
	}
	return dsn + " dbname=" + name, nil
}
