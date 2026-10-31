package db

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

// Owning modules allowed as migration file prefixes: the core modules of the layered module graph.
func migrationModules() map[string]bool {
	return map[string]bool{
		"db": true, "crypto": true, "plugin": true, "observability": true, "iam": true, "tenancy": true,
		"runtime": true, "scm": true, "storage": true, "workspace": true, "gateway": true,
	}
}

func TestEmbeddedMigrationsFollowTheConvention(t *testing.T) {
	set, err := loadMigrationSet(embeddedMigrations, embeddedMigrationsDir)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := fs.ReadDir(embeddedMigrations, embeddedMigrationsDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		module := migrationFileName.FindStringSubmatch(entry.Name())[2]
		if !migrationModules()[module] {
			t.Errorf("migration %s: %q is not a core module", entry.Name(), module)
		}
	}
	latest, err := LatestSchemaVersion()
	if err != nil || latest != set.latest || latest != uint(len(entries)) {
		t.Fatalf("LatestSchemaVersion = %d, %v; want %d", latest, err, len(entries))
	}
}

func TestLoadMigrationSetRejectsMalformedSets(t *testing.T) {
	ok := &fstest.MapFile{Data: []byte("SELECT 1;")}
	tests := map[string]fstest.MapFS{
		"empty":            {"m": &fstest.MapFile{Mode: fs.ModeDir}},
		"down migration":   {"m/000001_db_a.up.sql": ok, "m/000001_db_a.down.sql": ok},
		"missing module":   {"m/000001_a.up.sql": ok},
		"short version":    {"m/0001_db_a.up.sql": ok},
		"gap":              {"m/000001_db_a.up.sql": ok, "m/000003_db_c.up.sql": ok},
		"not starting at1": {"m/000002_db_b.up.sql": ok},
		"duplicate":        {"m/000001_db_a.up.sql": ok, "m/000001_iam_a.up.sql": ok},
		"stray file":       {"m/000001_db_a.up.sql": ok, "m/README.md": ok},
		"subdirectory":     {"m/000001_db_a.up.sql": ok, "m/sub/000002_db_b.up.sql": ok},
	}
	for name, fsys := range tests {
		if _, err := loadMigrationSet(fsys, "m"); err == nil {
			t.Errorf("%s: loadMigrationSet succeeded", name)
		}
	}
	set, err := loadMigrationSet(fstest.MapFS{"m/000001_db_a.up.sql": ok, "m/000002_iam_b.up.sql": ok}, "m")
	if err != nil || set.latest != 2 {
		t.Fatalf("loadMigrationSet = %+v, %v; want latest 2", set, err)
	}
}

// AC-ADM-009: migrate status lists exactly the migration files above the current version, oldest first.
func TestMigratorPending(t *testing.T) {
	ok := &fstest.MapFile{Data: []byte("SELECT 1;")}
	set, err := loadMigrationSet(fstest.MapFS{"m/000001_db_a.up.sql": ok, "m/000002_iam_b.up.sql": ok, "m/000003_db_c.up.sql": ok}, "m")
	if err != nil {
		t.Fatal(err)
	}
	session := SessionConfig{WritebackLockTimeout: time.Second}
	migrator, err := newMigrator("postgres://nobody@127.0.0.1:1/none", session, MigrationConfig{StatementTimeout: time.Minute}, set)
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		current uint
		want    []Migration
	}{
		{0, []Migration{{1, "000001_db_a.up.sql"}, {2, "000002_iam_b.up.sql"}, {3, "000003_db_c.up.sql"}}},
		{2, []Migration{{3, "000003_db_c.up.sql"}}},
		{3, nil},
		{4, nil},
	}
	for _, tt := range tests {
		got := migrator.Pending(SchemaStatus{Current: tt.current, Latest: migrator.Latest()})
		if fmt.Sprint(got) != fmt.Sprint(tt.want) {
			t.Errorf("Pending(current %d) = %v, want %v", tt.current, got, tt.want)
		}
	}
}

// AC-ADM-009: readiness fails while the schema lags the binary or is dirty, and the error names both versions.
func TestSchemaStatusCheck(t *testing.T) {
	tests := []struct {
		status  SchemaStatus
		wantErr bool
	}{
		{SchemaStatus{Current: 0, Latest: 3}, true},
		{SchemaStatus{Current: 2, Latest: 3}, true},
		{SchemaStatus{Current: 3, Latest: 3}, false},
		{SchemaStatus{Current: 4, Latest: 3}, false},
		{SchemaStatus{Current: 3, Latest: 3, Dirty: true}, true},
		{SchemaStatus{Current: 4, Latest: 3, Dirty: true}, true},
	}
	for _, tt := range tests {
		err := tt.status.Check()
		if (err != nil) != tt.wantErr {
			t.Errorf("%+v.Check() = %v, wantErr %v", tt.status, err, tt.wantErr)
			continue
		}
		if err == nil {
			continue
		}
		var versionErr *SchemaVersionError
		if !errors.As(err, &versionErr) || versionErr.Current != tt.status.Current || versionErr.Latest != tt.status.Latest {
			t.Errorf("%+v.Check() = %#v", tt.status, err)
		}
		for _, v := range []uint{tt.status.Current, tt.status.Latest} {
			if !strings.Contains(err.Error(), fmt.Sprint(v)) {
				t.Errorf("error %q does not name version %d", err, v)
			}
		}
	}
}

func TestClassifySessionTimeout(t *testing.T) {
	tests := []struct {
		err  error
		want SessionTimeoutKind
	}{
		{&pgconn.PgError{Code: "25P03"}, SessionTimeoutIdleInTransaction},
		{fmt.Errorf("wrapped: %w", &pgconn.PgError{Code: "57014"}), SessionTimeoutStatement},
		{&pgconn.PgError{Code: "55P03"}, SessionTimeoutLock},
		{&pgconn.PgError{Code: "23505"}, ""},
		{errors.New("plain"), ""},
		{nil, ""},
		{errors.Join(context.Canceled, &pgconn.PgError{Code: "57014"}), ""},
		{errors.Join(context.DeadlineExceeded, &pgconn.PgError{Code: "57014"}), ""},
	}
	for _, tt := range tests {
		kind, ok := ClassifySessionTimeout(tt.err)
		if kind != tt.want || ok != (tt.want != "") {
			t.Errorf("ClassifySessionTimeout(%v) = %q, %v; want %q", tt.err, kind, ok, tt.want)
		}
	}
}

func TestSessionConfigValidation(t *testing.T) {
	valid := SessionConfig{IdleInTransactionSessionTimeout: time.Minute, StatementTimeout: 30 * time.Second, LockTimeout: 10 * time.Second, WritebackLockTimeout: 2 * time.Second}
	if err := valid.validate(); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
	disabled := SessionConfig{WritebackLockTimeout: 2 * time.Second}
	if err := disabled.validate(); err != nil {
		t.Fatalf("zero (disabled) timeouts rejected: %v", err)
	}
	for name, mutate := range map[string]func(*SessionConfig){
		"negative":                      func(c *SessionConfig) { c.StatementTimeout = -1 },
		"sub-millisecond":               func(c *SessionConfig) { c.LockTimeout = 500 * time.Microsecond },
		"no writeback lock timeout":     func(c *SessionConfig) { c.WritebackLockTimeout = 0 },
		"writeback longer than session": func(c *SessionConfig) { c.WritebackLockTimeout = c.LockTimeout + time.Millisecond },
	} {
		c := valid
		mutate(&c)
		if err := c.validate(); err == nil {
			t.Errorf("%s: accepted %+v", name, c)
		}
	}
}
