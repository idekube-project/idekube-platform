package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/idekube-project/idekube-platform/internal/core/db/dbtest"
	"github.com/idekube-project/idekube-platform/internal/operator"
)

func preflightJSON(t *testing.T, env *operatorEnv, args ...string) (operator.PreflightReport, map[string]operator.Check, error) {
	t.Helper()
	stdout, _, err := env.run(t, append([]string{"admin", "preflight", "--json"}, args...)...)
	var report operator.PreflightReport
	if decodeErr := json.Unmarshal([]byte(stdout), &report); decodeErr != nil {
		t.Fatalf("preflight --json printed %q: %v", stdout, decodeErr)
	}
	checks := map[string]operator.Check{}
	for _, check := range report.Checks {
		checks[check.Name] = check
	}
	return report, checks, err
}

func assertStatus(t *testing.T, checks map[string]operator.Check, name string, want operator.CheckStatus) {
	t.Helper()
	if got := checks[name]; got.Status != want {
		t.Errorf("check %s = %s (%s), want %s", name, got.Status, got.Message, want)
	}
}

// AC-ADM-008, AC-NFR-SEC-002 (preflight): preflight passes with a healthy KeyProvider and exits non-zero with a report
// when the KeyProvider cannot load the keys, the database is unreachable, or the schema is dirty; warnings alone exit 0.
func TestPreflight(t *testing.T) {
	dsn := dbtest.NewDatabase(t)
	env := newOperatorEnv(t, dsn)

	report, checks, err := preflightJSON(t, env)
	if err != nil || exitCode(err) != 0 || report.Result != operator.CheckPass {
		t.Fatalf("healthy preflight = %+v, %v; want PASS and exit 0", report, err)
	}
	for _, name := range []string{operator.CheckKeyProvider, operator.CheckDatabase, operator.CheckSchema, operator.CheckOldestTransaction} {
		assertStatus(t, checks, name, operator.CheckPass)
	}
	for _, name := range []string{operator.CheckPreparedTransactions, operator.CheckWALArchiving, operator.CheckDatabaseIdentity} {
		if status := checks[name].Status; status != operator.CheckPass && status != operator.CheckWarn {
			t.Errorf("check %s = %s (%s), want PASS or WARN", name, status, checks[name].Message)
		}
	}
	text, _, err := env.run(t, "admin", "preflight")
	if err != nil || !strings.Contains(text, "does not guard rolling restarts") || !strings.Contains(text, "PASS  keyProvider") {
		t.Fatalf("text preflight = %q, %v", text, err)
	}

	env.writeConfig(t, filepath.Join(t.TempDir(), "absent-keys"))
	report, checks, err = preflightJSON(t, env)
	if exitCode(err) != exitPluginFailure || report.Result != operator.CheckFail {
		t.Fatalf("preflight without a key file = %s, exit %d (%v); want FAIL and exit %d", report.Result, exitCode(err), err, exitPluginFailure)
	}
	assertStatus(t, checks, operator.CheckKeyProvider, operator.CheckFail)
	assertStatus(t, checks, operator.CheckDatabase, operator.CheckPass)

	env.writeConfig(t, env.keyFile)
	report, checks, err = preflightJSON(t, env, "--set", "db.dsn=postgres://nobody@127.0.0.1:1/none?connect_timeout=1")
	if exitCode(err) != exitFailure || report.Result != operator.CheckFail {
		t.Fatalf("preflight without a database = %s, exit %d (%v); want FAIL and exit %d", report.Result, exitCode(err), err, exitFailure)
	}
	assertStatus(t, checks, operator.CheckKeyProvider, operator.CheckPass)
	assertStatus(t, checks, operator.CheckDatabase, operator.CheckFail)
	assertStatus(t, checks, operator.CheckSchema, operator.CheckSkip)

	execSQL(t, dsn, "UPDATE schema_migrations SET version = version - 1")
	report, checks, err = preflightJSON(t, env, "--set", "db.migration.auto=false")
	if err != nil || report.Result != operator.CheckPass {
		t.Fatalf("preflight with a schema behind and automatic migration off = %s, %v; want PASS with a warning", report.Result, err)
	}
	assertStatus(t, checks, operator.CheckSchema, operator.CheckWarn)
	execSQL(t, dsn, "UPDATE schema_migrations SET version = version + 1, dirty = true")
	report, checks, err = preflightJSON(t, env)
	if exitCode(err) != exitFailure || report.Result != operator.CheckFail {
		t.Fatalf("preflight on a dirty schema = %s, exit %d (%v); want FAIL and exit %d", report.Result, exitCode(err), err, exitFailure)
	}
	assertStatus(t, checks, operator.CheckSchema, operator.CheckFail)
}

// AC-ADM-008: an unreadable key file makes the KeyProvider unhealthy, and preflight exits non-zero.
func TestPreflightUnreadableKeyFile(t *testing.T) {
	skipIfRoot(t)
	env := newOperatorEnv(t, dbtest.NewDatabase(t))
	if err := os.Chmod(env.keyFile, 0); err != nil {
		t.Fatal(err)
	}
	report, checks, err := preflightJSON(t, env)
	if exitCode(err) == 0 || report.Result != operator.CheckFail {
		t.Fatalf("preflight with an unreadable key file = %s, %v; want FAIL and a non-zero exit", report.Result, err)
	}
	assertStatus(t, checks, operator.CheckKeyProvider, operator.CheckFail)
	if !strings.Contains(checks[operator.CheckKeyProvider].Message, "permission denied") {
		t.Errorf("keyProvider message %q does not say why", checks[operator.CheckKeyProvider].Message)
	}
}
