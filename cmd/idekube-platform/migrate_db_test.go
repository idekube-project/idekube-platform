package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/idekube-project/idekube-platform/internal/bootstrap"
	"github.com/idekube-project/idekube-platform/internal/core/db"
	"github.com/idekube-project/idekube-platform/internal/core/db/dbtest"
	"github.com/idekube-project/idekube-platform/internal/operator"
)

// AC-ADM-009, AC-ADM-008: migrate status only reads; migrate up records platform.migration.applied with actor
// OPERATOR in the local audit file, the same event reaches audit_events through the dispatcher, and a repeated
// migrate up applies and records nothing.
func TestMigrateUpIsAuditedAndIdempotent(t *testing.T) {
	dsn := dbtest.NewEmptyDatabase(t)
	latest, err := db.LatestSchemaVersion()
	if err != nil {
		t.Fatal(err)
	}
	env := newOperatorEnv(t, dsn)

	status, _, err := env.run(t, "migrate", "status")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"current version: 0\n", "dirty:           false\n", fmt.Sprintf("latest version:  %d\n", latest),
		fmt.Sprintf("pending:         %d\n", latest), "  000001_db_identity.up.sql\n"} {
		if !strings.Contains(status, want) {
			t.Errorf("migrate status = %q, lacks %q", status, want)
		}
	}
	if again, _, err := env.run(t, "migrate", "status"); err != nil || again != status {
		t.Fatalf("second migrate status = %q, %v; want the same %q", again, err, status)
	}
	if files := auditFiles(t, env.auditDir); len(files) != 0 {
		t.Fatalf("migrate status wrote local audit files %v", files)
	}

	stdout, _, err := env.run(t, "migrate", "up")
	if err != nil {
		t.Fatal(err)
	}
	if want := fmt.Sprintf("migrated the database schema from version 0 to %d\n", latest); !strings.HasPrefix(stdout, want) {
		t.Fatalf("migrate up = %q, want %q first", stdout, want)
	}
	events := operatorEvents(t, env.auditDir, bootstrap.MigrationAppliedAction)
	if len(events) != 1 {
		t.Fatalf("local audit file holds %d %s events, want 1", len(events), bootstrap.MigrationAppliedAction)
	}
	ev := events[0]
	assertOperatorActor(t, ev)
	wantDetails := map[string]any{"fromVersion": float64(0), "toVersion": float64(latest), "component": operator.Component,
		"command": "idekube-platform migrate up", "arguments": []any{}}
	for key, want := range wantDetails {
		if fmt.Sprint(ev.Details[key]) != fmt.Sprint(want) {
			t.Errorf("details[%s] = %v, want %v (details %v)", key, ev.Details[key], want, ev.Details)
		}
	}
	if !strings.Contains(stdout, ev.ID) {
		t.Errorf("migrate up = %q does not name audit event %s", stdout, ev.ID)
	}

	controller := startProcess(t, controllerSpec(t, dsn, "controller-test"))
	controller.waitStored(t, dsn, ev.ID)
	var actorType, actorID string
	queryRow(t, dsn, "SELECT actor_type, actor_id FROM audit_events WHERE id = $1", []any{ev.ID}, &actorType, &actorID)
	if actorType != string(db.ActorOperator) || actorID != operatorID(t) {
		t.Fatalf("audit_events actor = %s %s, want OPERATOR %s", actorType, actorID, operatorID(t))
	}
	controller.stop()

	lines := len(readLocalAuditEvents(t, env.auditDir))
	stdout, _, err = env.run(t, "migrate", "up")
	if err != nil || stdout != fmt.Sprintf("the database schema is at version %d; no pending migrations\n", latest) {
		t.Fatalf("second migrate up = %q, %v", stdout, err)
	}
	if after := len(readLocalAuditEvents(t, env.auditDir)); after != lines {
		t.Fatalf("a migrate up with nothing pending appended %d local audit events", after-lines)
	}
	if n := countAuditEvents(t, dsn, bootstrap.MigrationAppliedAction); n != 1 {
		t.Fatalf("audit_events holds %d %s events, want 1", n, bootstrap.MigrationAppliedAction)
	}
	status, _, err = env.run(t, "migrate", "status")
	if err != nil || !strings.Contains(status, fmt.Sprintf("current version: %d\n", latest)) || !strings.Contains(status, "pending:         0\n") {
		t.Fatalf("migrate status after migrate up = %q, %v", status, err)
	}
}

// AC-ADM-008: with a read-only local audit directory migrate up does not run and exits non-zero; pointing
// observability.audit.localFile.dir at a writable directory through the environment makes the same command succeed
// and write its event there.
func TestMigrateUpFailsClosedWithoutTheLocalAuditFile(t *testing.T) {
	skipIfRoot(t)
	dsn := dbtest.NewEmptyDatabase(t)
	env := newOperatorEnv(t, dsn)
	env.auditDir = readOnlyDir(t)
	env.writeConfig(t, env.keyFile)

	_, stderr, err := env.run(t, "migrate", "up")
	var auditErr *operator.AuditError
	if !errors.As(err, &auditErr) || exitCode(err) != exitFailure || !strings.Contains(stderr, "the command did not run") {
		t.Fatalf("migrate up with a read-only audit directory = %v (exit %d), stderr %q; want an AuditError and exit %d", err, exitCode(err), stderr, exitFailure)
	}
	if version := schemaVersion(t, dsn); version != 0 {
		t.Fatalf("schema version %d after the refused migrate up, want 0", version)
	}

	writable := filepath.Join(t.TempDir(), "audit")
	t.Setenv("IDEKUBE_OBSERVABILITY_AUDIT_LOCAL_FILE_DIR", writable)
	if _, _, err := env.run(t, "migrate", "up"); err != nil {
		t.Fatalf("migrate up with a writable audit directory from the environment: %v", err)
	}
	latest, err := db.LatestSchemaVersion()
	if err != nil {
		t.Fatal(err)
	}
	if version := schemaVersion(t, dsn); version != latest {
		t.Fatalf("schema version %d, want %d", version, latest)
	}
	if events := operatorEvents(t, writable, bootstrap.MigrationAppliedAction); len(events) != 1 {
		t.Fatalf("the writable directory holds %d migration events, want 1", len(events))
	}
	if files := auditFiles(t, env.auditDir); len(files) != 0 {
		t.Fatalf("the read-only directory holds %v", files)
	}
}

// AC-ADM-008: config validate, migrate status, and admin preflight write no audit event.
func TestReadOnlySubcommandsWriteNoAudit(t *testing.T) {
	dsn := dbtest.NewDatabase(t)
	env := newOperatorEnv(t, dsn)
	for _, args := range [][]string{{"config", "validate"}, {"migrate", "status"}, {"admin", "preflight"}, {"admin", "preflight", "--json"}} {
		if _, stderr, err := env.run(t, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, stderr)
		}
	}
	if files := auditFiles(t, env.auditDir); len(files) != 0 {
		t.Fatalf("read-only subcommands wrote local audit files %v", files)
	}
	var n int
	queryRow(t, dsn, "SELECT count(*) FROM outbox", nil, &n)
	if n != 0 {
		t.Fatalf("read-only subcommands wrote %d outbox rows", n)
	}
}
