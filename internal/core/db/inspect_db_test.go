package db_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/url"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/idekube-project/idekube-platform/internal/core/db"
	"github.com/idekube-project/idekube-platform/internal/core/db/dbtest"
)

// The preflight inspection reads every setting it reports and never fails on what the instance does not show.
func TestInspectServer(t *testing.T) {
	pool, _ := openPool(t, dbtest.NewDatabase(t), dbtest.SessionConfig())
	inspection, err := db.InspectServer(context.Background(), pool)
	if err != nil {
		t.Fatal(err)
	}
	for name, visible := range map[string]bool{
		"max_prepared_transactions": inspection.MaxPreparedTransactions.Visible,
		"archive_mode":              inspection.ArchiveMode.Visible,
		"wal_level":                 inspection.WALLevel.Visible,
		"archive_command":           inspection.ArchiveCommand.Visible,
		"archive_timeout":           inspection.ArchiveTimeout.Visible,
	} {
		if !visible {
			t.Errorf("%s is not visible to a superuser", name)
		}
	}
	if inspection.WALLevel.Value == "" || inspection.ArchiveMode.Value == "" || inspection.ArchiveTimeout.Value < 0 {
		t.Errorf("inspection = %+v", inspection)
	}
	if inspection.MaxPreparedTransactions.Value == 0 && len(inspection.PreparedTransactions) != 0 {
		t.Errorf("prepared transactions %v without max_prepared_transactions", inspection.PreparedTransactions)
	}
}

// A role that may not run pg_control_system() cannot detect the database identity; a superuser can.
func TestCheckIdentityDetection(t *testing.T) {
	dsn := dbtest.NewDatabase(t)
	pool, _ := openPool(t, dsn, dbtest.SessionConfig())
	if err := db.CheckIdentityDetection(context.Background(), pool); err != nil {
		t.Fatalf("superuser: %v", err)
	}

	role := "idk_test_role_" + randomSuffix(t)
	admin := os.Getenv(dbtest.DSNEnv)
	execAs(t, admin, "CREATE ROLE "+pgx.Identifier{role}.Sanitize()+" LOGIN")
	t.Cleanup(func() { execAs(t, admin, "DROP ROLE IF EXISTS "+pgx.Identifier{role}.Sanitize()) })
	execAs(t, dsn, "REVOKE EXECUTE ON FUNCTION pg_control_system() FROM PUBLIC")
	restricted, _ := openPool(t, withUser(t, dsn, role), dbtest.SessionConfig())
	if err := db.CheckIdentityDetection(context.Background(), restricted); err == nil {
		t.Fatal("a role without EXECUTE on pg_control_system() detected the database identity")
	}
}

func execAs(t *testing.T, dsn, sql string) {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer func() { _ = conn.Close(ctx) }()
	if _, err := conn.Exec(ctx, sql); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func withUser(t *testing.T, dsn, user string) string {
	t.Helper()
	parsed, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	parsed.User = url.User(user)
	return parsed.String()
}

func randomSuffix(t *testing.T) string {
	t.Helper()
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}
