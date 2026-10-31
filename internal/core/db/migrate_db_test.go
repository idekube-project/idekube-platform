package db_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/idekube-project/idekube-platform/internal/core/db"
	"github.com/idekube-project/idekube-platform/internal/core/db/dbtest"
)

func migrationFS(files map[string]string) fstest.MapFS {
	fsys := fstest.MapFS{}
	for name, sql := range files {
		fsys["m/"+name] = &fstest.MapFile{Data: []byte(sql)}
	}
	return fsys
}

func fixtureMigrator(t *testing.T, dsn string, files map[string]string) *db.Migrator {
	t.Helper()
	m, err := db.NewMigratorFromFS(dsn, dbtest.SessionConfig(), dbtest.MigrationConfig(), migrationFS(files), "m")
	if err != nil {
		t.Fatalf("NewMigratorFromFS: %v", err)
	}
	return m
}

func status(t *testing.T, m *db.Migrator) db.SchemaStatus {
	t.Helper()
	s, err := m.Status(context.Background())
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	return s
}

// AC-ADM-009: migrations apply on an empty database, Up and Status are idempotent, and readiness names both versions.
func TestEmbeddedMigrationsApplyOnceAndReadinessFollows(t *testing.T) {
	ctx := context.Background()
	dsn := dbtest.NewEmptyDatabase(t)
	migrator, err := db.NewMigrator(dsn, dbtest.SessionConfig(), dbtest.MigrationConfig())
	if err != nil {
		t.Fatal(err)
	}
	latest := migrator.Latest()
	if want, err := db.LatestSchemaVersion(); err != nil || latest != want || latest == 0 {
		t.Fatalf("Latest = %d, LatestSchemaVersion = %d, %v", latest, want, err)
	}
	pool, _ := openPool(t, dsn, dbtest.SessionConfig())

	if got := status(t, migrator); got != (db.SchemaStatus{Current: 0, Latest: latest}) {
		t.Fatalf("status before = %+v", got)
	}
	err = pool.CheckSchema(ctx)
	var versionErr *db.SchemaVersionError
	if !errors.As(err, &versionErr) || versionErr.Current != 0 || versionErr.Latest != latest {
		t.Fatalf("CheckSchema before migrating = %v, want a SchemaVersionError for 0 and %d", err, latest)
	}
	if !strings.Contains(err.Error(), "0") || !strings.Contains(err.Error(), fmt.Sprint(latest)) {
		t.Fatalf("CheckSchema error %q does not name both versions", err)
	}

	if from, to, err := migrator.Up(ctx); err != nil || from != 0 || to != latest {
		t.Fatalf("first Up = %d, %d, %v; want 0, %d", from, to, err, latest)
	}
	for range 2 {
		if from, to, err := migrator.Up(ctx); err != nil || from != latest || to != latest {
			t.Fatalf("repeated Up = %d, %d, %v; want no change at %d", from, to, err, latest)
		}
		if got := status(t, migrator); got != (db.SchemaStatus{Current: latest, Latest: latest}) {
			t.Fatalf("status after = %+v", got)
		}
	}
	if err := pool.CheckSchema(ctx); err != nil {
		t.Fatalf("CheckSchema after migrating: %v", err)
	}
}

// Replicas that start together race on Up: exactly one applies each migration, the others see no change.
func TestConcurrentUpAppliesEachMigrationOnce(t *testing.T) {
	dsn := dbtest.NewEmptyDatabase(t)
	files := map[string]string{
		"000001_db_log.up.sql":   "CREATE TABLE applied (version int PRIMARY KEY); INSERT INTO applied VALUES (1);",
		"000002_db_slow.up.sql":  "SELECT pg_sleep(0.5); INSERT INTO applied VALUES (2);",
		"000003_db_third.up.sql": "INSERT INTO applied VALUES (3);",
	}
	const replicas = 8
	type result struct {
		from, to uint
		err      error
	}
	results := make(chan result, replicas)
	var wg sync.WaitGroup
	for range replicas {
		m := fixtureMigrator(t, dsn, files)
		wg.Go(func() {
			from, to, err := m.Up(context.Background())
			results <- result{from, to, err}
		})
	}
	wg.Wait()
	close(results)
	applied := 0
	for r := range results {
		switch {
		case r.err != nil:
			t.Errorf("Up: %v", r.err)
		case r.from == 0 && r.to == 3:
			applied++
		case r.from != 3 || r.to != 3:
			t.Errorf("Up = %d, %d; want 0, 3 or no change at 3", r.from, r.to)
		}
	}
	if applied != 1 {
		t.Fatalf("%d callers reported applying the migrations, want exactly 1", applied)
	}
	pool, _ := openPool(t, dsn, dbtest.SessionConfig())
	if got := queryString(t, pool, "SELECT string_agg(version::text, ',' ORDER BY version) FROM applied"); got != "1,2,3" {
		t.Fatalf("applied = %s", got)
	}
}

// AC-ADM-009: a migration file is one transaction: a failure applies none of it and leaves the version dirty until
// fixed, and Up reports the version the run reached before it.
func TestFailedMigrationAppliesNothingAndMarksDirty(t *testing.T) {
	ctx := context.Background()
	dsn := dbtest.NewEmptyDatabase(t)
	m := fixtureMigrator(t, dsn, map[string]string{
		"000001_db_ok.up.sql":     "CREATE TABLE first (id int);",
		"000002_db_broken.up.sql": "CREATE TABLE half_done (id int); SELECT no_such_function();",
	})
	if from, to, err := m.Up(ctx); err == nil || from != 0 || to != 1 {
		t.Fatalf("Up with a broken migration = %d, %d, %v; want the error and version 1, the last one applied", from, to, err)
	}
	if got := status(t, m); got != (db.SchemaStatus{Current: 2, Dirty: true, Latest: 2}) {
		t.Fatalf("status = %+v, want dirty at 2", got)
	}
	pool, _ := openPool(t, dsn, dbtest.SessionConfig())
	if got := queryString(t, pool, "SELECT coalesce(to_regclass('half_done')::text, 'absent') || ' ' || coalesce(to_regclass('first')::text, 'absent')"); got != "absent first" {
		t.Fatalf("tables after the failure: %s", got)
	}
	from, to, err := m.Up(ctx)
	var versionErr *db.SchemaVersionError
	if !errors.As(err, &versionErr) || !versionErr.Dirty || from != 2 || to != 2 {
		t.Fatalf("Up on a dirty schema = %d, %d, %v", from, to, err)
	}
	if err := status(t, m).Check(); err == nil || !strings.Contains(err.Error(), "dirty") {
		t.Fatalf("Check on a dirty schema = %v", err)
	}
}

// AC-ADM-009: Up reports the last version it applied although it cannot read the version back at the end, so the
// caller can record the migration: here the last migration ends the session that holds the migration lock.
func TestUpReportsTheAppliedVersionWhenTheFinalReadFails(t *testing.T) {
	dsn := dbtest.NewEmptyDatabase(t)
	m := fixtureMigrator(t, dsn, map[string]string{
		"000001_db_a.up.sql": "CREATE TABLE a (id int);",
		"000002_db_end_lock_session.up.sql": fmt.Sprintf(`SELECT pg_terminate_backend(pid) FROM pg_locks
			 WHERE locktype = 'advisory' AND granted AND classid = %d AND objid = %d AND objsubid = 2
			   AND database = (SELECT oid FROM pg_database WHERE datname = current_database());`, db.MigrationLockClass, db.MigrationLockObject),
	})
	from, to, err := m.Up(context.Background())
	if err == nil || from != 0 || to != 2 {
		t.Fatalf("Up = %d, %d, %v; want versions 0 and 2 and the error of the lost session", from, to, err)
	}
	if got := status(t, m); got != (db.SchemaStatus{Current: 2, Latest: 2}) {
		t.Fatalf("status = %+v, want version 2", got)
	}
}

// AC-ADM-009: an interrupted Up finishes the migration in progress, applies no further one, and reports the version
// it reached.
func TestInterruptedUpReportsTheVersionItReached(t *testing.T) {
	dsn := dbtest.NewEmptyDatabase(t)
	m := fixtureMigrator(t, dsn, map[string]string{
		"000001_db_a.up.sql":    "CREATE TABLE a (id int);",
		"000002_db_slow.up.sql": "SELECT pg_sleep(1); CREATE TABLE b (id int);",
		"000003_db_c.up.sql":    "CREATE TABLE c (id int);",
	})
	pool, _ := openPool(t, dsn, dbtest.SessionConfig())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	watched := make(chan error, 1)
	go func() {
		defer cancel()
		for {
			var running bool
			err := pool.InTx(ctx, db.TxOptions{ReadOnly: true}, func(ctx context.Context, tx db.Tx) error {
				return tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE datname = current_database() AND query LIKE 'SELECT pg_sleep(1)%')").Scan(&running)
			})
			if err != nil || running {
				watched <- err
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()
	from, to, err := m.Up(ctx)
	if watchErr := <-watched; watchErr != nil {
		t.Fatalf("watching for the slow migration: %v", watchErr)
	}
	if !errors.Is(err, context.Canceled) || from != 0 || to != 2 {
		t.Fatalf("interrupted Up = %d, %d, %v; want versions 0 and 2 and the cancellation", from, to, err)
	}
	if got := status(t, m); got != (db.SchemaStatus{Current: 2, Latest: 3}) {
		t.Fatalf("status = %+v, want version 2 of 3", got)
	}
}

// During a rolling upgrade the previous release starts against the next release's schema.
func TestOlderBinaryAcceptsNewerSchema(t *testing.T) {
	dsn := dbtest.NewEmptyDatabase(t)
	newer := map[string]string{"000001_db_a.up.sql": "CREATE TABLE a (id int);", "000002_db_b.up.sql": "CREATE TABLE b (id int);"}
	if _, _, err := fixtureMigrator(t, dsn, newer).Up(context.Background()); err != nil {
		t.Fatal(err)
	}
	older := fixtureMigrator(t, dsn, map[string]string{"000001_db_a.up.sql": newer["000001_db_a.up.sql"]})
	if from, to, err := older.Up(context.Background()); err != nil || from != 2 || to != 2 {
		t.Fatalf("older Up = %d, %d, %v; want no change at 2", from, to, err)
	}
	if err := status(t, older).Check(); err != nil {
		t.Fatalf("older binary on newer schema: %v", err)
	}
}

func TestMigrationSessionsUseTheMigrationStatementTimeout(t *testing.T) {
	dsn := dbtest.NewEmptyDatabase(t)
	migration := db.MigrationConfig{StatementTimeout: shortTimeout}
	m, err := db.NewMigratorFromFS(dsn, dbtest.SessionConfig(), migration, migrationFS(map[string]string{
		"000001_db_slow.up.sql": "SELECT pg_sleep(30);",
	}), "m")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if _, _, err := m.Up(context.Background()); err == nil {
		t.Fatal("a migration outlived the migration statement timeout")
	}
	if elapsed := time.Since(start); elapsed > dbtest.SessionConfig().StatementTimeout {
		t.Fatalf("migration ran %s", elapsed)
	}
	if _, err := db.NewMigrator(dsn, dbtest.SessionConfig(), db.MigrationConfig{}); err == nil {
		t.Fatal("NewMigrator accepted a migration without a statement timeout")
	}
}
