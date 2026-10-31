package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/idekube-project/idekube-platform/internal/bootstrap"
	"github.com/idekube-project/idekube-platform/internal/core/db"
	"github.com/idekube-project/idekube-platform/internal/core/db/dbtest"
	"github.com/idekube-project/idekube-platform/internal/core/observability"
	"github.com/idekube-project/idekube-platform/internal/core/observability/obstest"
)

func allInOne(t *testing.T, dsn string, sets ...string) processSpec {
	return processSpec{
		component: bootstrap.ComponentAllInOne,
		instance:  "all-in-one-test",
		roles:     processRoles{server: true, controller: true},
		dsn:       dsn,
		keyFile:   writeKeyFile(t),
		sets:      sets,
	}
}

// recordMarker records an audit event through the process's AuditTxRunner, as a module's write would.
func (p *testProcess) recordMarker(t *testing.T) string {
	t.Helper()
	process := p.assembly.process
	ev := observability.AuditEvent{
		ID:       observability.NewAuditEventID(),
		Time:     time.Now(),
		Actor:    observability.AuditActor{Type: db.ActorSystem, ID: "system"},
		Action:   "test.marker.recorded",
		Resource: observability.AuditResource{Type: "test"},
		Outcome:  observability.OutcomeSuccess,
	}
	err := process.TxRunner.InTx(context.Background(), db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
		return process.Auditor.Record(ctx, tx, ev)
	})
	if err != nil {
		t.Fatal(err)
	}
	return ev.ID
}

func (p *testProcess) waitStored(t *testing.T, dsn, id string) {
	t.Helper()
	waitFor(t, "audit event "+id+" reaches audit_events", func() bool {
		var n int
		queryRow(t, dsn, "SELECT count(*) FROM audit_events WHERE id = $1", []any{id}, &n)
		return n == 1
	})
}

// AC-OBS-002, AC-OBS-003, AC-OBS-007: the probes, the metrics of every MS-00 subsystem, and JSON logs with request_id.
func TestAllInOneProbesMetricsAndLogs(t *testing.T) {
	dsn := dbtest.NewDatabase(t)
	p := startProcess(t, allInOne(t, dsn))
	p.waitReady()
	if code, body := get(t, p.opsURL("/healthz")); code != http.StatusOK {
		t.Fatalf("/healthz = %d %s", code, body)
	}
	if code, _ := get(t, p.apiURL("/")); code != http.StatusNotFound {
		t.Errorf("GET / = %d, want 404 until the console is served", code)
	}

	opsURL, err := url.Parse(p.opsURL("/"))
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the controller leads", func() bool { return p.assembly.controller.Leading() })
	obstest.AssertMetricsExposed(t, httputil.NewSingleHostReverseProxy(opsURL),
		"idekube_api_forwarded_host_ignored_total",
		"idekube_crypto_keys_loaded",
		"idekube_db_lease_holder",
		"idekube_db_maintenance_failures_total",
		"idekube_db_session_timeouts_total",
		"idekube_observability_audit_local_write_failures_total",
		"idekube_plugin_health",
	)
	obstest.AssertMetricNaming(t, p.assembly.process.Registry)

	request, err := http.NewRequest(http.MethodPost, p.apiURL("/api/idekube.example.v1.Missing/Call"), strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-Forwarded-For", "password=hunter2")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	requestID := response.Header.Get("X-Request-Id")
	if response.StatusCode != http.StatusBadRequest || requestID == "" {
		t.Fatalf("API request = %d with request ID %q, want 400 with one", response.StatusCode, requestID)
	}
	var logged map[string]any
	waitFor(t, "the rejected request is logged", func() bool {
		for _, record := range p.logs.records(t) {
			if record["request_id"] == requestID {
				logged = record
				return true
			}
		}
		return false
	})
	if detail := fmt.Sprint(logged["err"]); strings.Contains(detail, "hunter2") || !strings.Contains(detail, observability.RedactedValue) {
		t.Errorf("log record %v does not redact the password", logged)
	}
	if logged["component"] != bootstrap.ComponentAllInOne || logged["level"] == nil || logged["ts"] == nil {
		t.Errorf("log record %v lacks the platform fields", logged)
	}

	name := databaseName(t, dsn)
	admin := os.Getenv(dbtest.DSNEnv)
	execSQL(t, admin, "ALTER DATABASE "+name+" WITH ALLOW_CONNECTIONS false")
	execSQL(t, admin, "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = $1 AND pid <> pg_backend_pid()", name)
	waitFor(t, "/readyz fails on the database check", func() bool {
		code, body := get(t, p.opsURL("/readyz"))
		return code == http.StatusServiceUnavailable && strings.Contains(body, `{"name":"db","status":"fail"`)
	})
	if code, body := get(t, p.opsURL("/healthz")); code != http.StatusOK {
		t.Errorf("/healthz without the database = %d %s, want 200", code, body)
	}
	execSQL(t, admin, "ALTER DATABASE "+name+" WITH ALLOW_CONNECTIONS true")
	p.waitReady()
}

// AC-ADM-009: the start that migrates an empty database records platform.migration.applied once in its local audit
// log and, through the dispatcher, in audit_events; a start on a current schema records none.
func TestMigrationAppliedIsRecordedOnce(t *testing.T) {
	dsn := dbtest.NewEmptyDatabase(t)
	latest, err := db.LatestSchemaVersion()
	if err != nil {
		t.Fatal(err)
	}
	first := startProcess(t, allInOne(t, dsn))
	first.waitReady()
	var migrations []observability.AuditEvent
	for _, ev := range first.localAuditEvents(t) {
		if ev.Action == bootstrap.MigrationAppliedAction {
			migrations = append(migrations, ev)
		}
	}
	if len(migrations) != 1 {
		t.Fatalf("local audit log holds %d %s events, want 1", len(migrations), bootstrap.MigrationAppliedAction)
	}
	ev := migrations[0]
	wantDetails := map[string]any{"fromVersion": float64(0), "toVersion": float64(latest), "component": bootstrap.ComponentAllInOne, "instance": "all-in-one-test"}
	if ev.Actor.Type != db.ActorSystem || ev.Outcome != observability.OutcomeSuccess || fmt.Sprint(ev.Details) != fmt.Sprint(wantDetails) {
		t.Fatalf("migration event = %+v, want actor SYSTEM and details %v", ev, wantDetails)
	}
	first.waitStored(t, dsn, ev.ID)
	first.stop()

	second := startProcess(t, allInOne(t, dsn))
	second.waitReady()
	marker := second.recordMarker(t)
	second.waitStored(t, dsn, marker)
	if n := countAuditEvents(t, dsn, bootstrap.MigrationAppliedAction); n != 1 {
		t.Fatalf("audit_events holds %d %s events after a start on a current schema, want 1", n, bootstrap.MigrationAppliedAction)
	}
	for _, ev := range second.localAuditEvents(t) {
		if ev.Action == bootstrap.MigrationAppliedAction {
			t.Fatalf("a start on a current schema recorded %+v", ev)
		}
	}
	waitFor(t, "the stdout sink delivers the marker", func() bool { return strings.Contains(second.stdout.String(), marker) })
}

// AC-ADM-009: with automatic migration off, a schema behind the binary keeps /readyz at 503 naming both versions.
func TestDisabledAutoMigrationGatesReadinessOnTheSchema(t *testing.T) {
	dsn := dbtest.NewDatabase(t)
	latest, err := db.LatestSchemaVersion()
	if err != nil {
		t.Fatal(err)
	}
	execSQL(t, dsn, "UPDATE schema_migrations SET version = $1", latest-1)
	p := startProcess(t, allInOne(t, dsn, "db.migration.auto=false"))
	want := fmt.Sprintf("schema version %d does not match version %d", latest-1, latest)
	waitFor(t, "/readyz names both schema versions", func() bool {
		code, body := get(t, p.opsURL("/readyz"))
		return code == http.StatusServiceUnavailable && strings.Contains(body, want)
	})
	execSQL(t, dsn, "UPDATE schema_migrations SET version = $1", latest)
	p.waitReady()
	if n := countAuditEvents(t, dsn, bootstrap.MigrationAppliedAction); n != 0 {
		t.Fatalf("a process with automatic migration off recorded %d migrations", n)
	}
}

// FR-OBS-003: SIGHUP reloads the configuration and applies a changed log level; an invalid file keeps the old level.
func TestSIGHUPReloadsTheLogLevel(t *testing.T) {
	dsn := dbtest.NewDatabase(t)
	spec := allInOne(t, dsn)
	p := startProcess(t, spec)
	p.waitReady()
	debugLogged := func(after int) bool {
		records := p.logs.records(t)
		for _, record := range records[min(after, len(records)):] {
			if record["level"] == "DEBUG" {
				return true
			}
		}
		return false
	}
	if debugLogged(0) {
		t.Fatal("debug records at level info")
	}

	writeFile(t, p.configFile, processConfig(dsn, spec.keyFile, p.auditDir, "debug"))
	if err := syscall.Kill(os.Getpid(), syscall.SIGHUP); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the level changes to debug", func() bool { return p.logs.hasMessage(t, "configuration reloaded; changing the log level") })
	waitFor(t, "debug records", func() bool { return debugLogged(0) })

	writeFile(t, p.configFile, processConfig(dsn, spec.keyFile, p.auditDir, "verbose"))
	if err := syscall.Kill(os.Getpid(), syscall.SIGHUP); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the invalid reload is reported", func() bool {
		return p.logs.hasMessage(t, "configuration reload failed; keeping the current log level")
	})
	after := len(p.logs.records(t))
	waitFor(t, "debug records after the failed reload", func() bool { return debugLogged(after) })
}
