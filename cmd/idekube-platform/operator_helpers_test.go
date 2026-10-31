package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/idekube-project/idekube-platform/internal/core/db"
	"github.com/idekube-project/idekube-platform/internal/core/db/dbtest"
	"github.com/idekube-project/idekube-platform/internal/core/observability"
)

// operatorEnv is what an operator subcommand runs with: a configuration file naming a database, a KEK, an enabled stdout
// audit sink, and a local audit directory.
type operatorEnv struct {
	dsn        string
	keyFile    string
	auditDir   string
	configFile string
}

func newOperatorEnv(t *testing.T, dsn string) *operatorEnv {
	t.Helper()
	dir := t.TempDir()
	e := &operatorEnv{dsn: dsn, keyFile: writeKeyFile(t), auditDir: filepath.Join(dir, "audit"), configFile: filepath.Join(dir, "idekube-platform.yaml")}
	e.writeConfig(t, e.keyFile)
	return e
}

func (e *operatorEnv) writeConfig(t *testing.T, keyFile string) {
	t.Helper()
	writeFile(t, e.configFile, fmt.Sprintf("db:\n  dsn: %q\nobservability:\n  audit:\n    localFile: {dir: %q}\n    sinks:\n      - {name: stdout, type: stdout}\n",
		e.dsn, e.auditDir)+keyProviderPlugin(keyFile))
}

func (e *operatorEnv) run(t *testing.T, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	return execute(t, append([]string{"--config", e.configFile}, args...)...)
}

// auditFiles lists the local audit files; a directory that was never created holds none.
func auditFiles(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

// operatorEvents returns the distinct events of action in dir, in file order. The local audit file holds an operator
// event twice: before the command runs, and again after its database copy commits.
func operatorEvents(t *testing.T, dir, action string) []observability.AuditEvent {
	t.Helper()
	var events []observability.AuditEvent
	seen := map[string]observability.AuditEvent{}
	for _, ev := range readLocalAuditEvents(t, dir) {
		if ev.Action != action {
			continue
		}
		if first, ok := seen[ev.ID]; ok {
			if fmt.Sprint(first) != fmt.Sprint(ev) {
				t.Fatalf("local audit copies of event %s differ:\n%+v\n%+v", ev.ID, first, ev)
			}
			continue
		}
		seen[ev.ID] = ev
		events = append(events, ev)
	}
	return events
}

// operatorID is <OS user>@<hostname>; a user without a name is its numeric uid.
func operatorID(t *testing.T) string {
	t.Helper()
	host, err := os.Hostname()
	if err != nil {
		t.Fatal(err)
	}
	name := strconv.Itoa(os.Getuid())
	if u, err := user.Current(); err == nil && u.Username != "" {
		name = u.Username
	}
	return name + "@" + host
}

func assertOperatorActor(t *testing.T, ev observability.AuditEvent) {
	t.Helper()
	if ev.Actor.Type != db.ActorOperator || ev.Actor.ID != operatorID(t) || ev.Outcome != observability.OutcomeSuccess {
		t.Fatalf("event %+v: want actor OPERATOR %s and outcome SUCCESS", ev, operatorID(t))
	}
}

func skipIfRoot(t *testing.T) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory and file permissions")
	}
}

func readOnlyDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "audit")
	if err := os.Mkdir(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	return dir
}

func openTestDB(t *testing.T, dsn string) *db.DB {
	t.Helper()
	database, err := db.Open(context.Background(), dsn, dbtest.SessionConfig(), prometheus.NewRegistry())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(database.Close)
	return database
}

func schemaVersion(t *testing.T, dsn string) uint {
	t.Helper()
	status, err := openTestDB(t, dsn).SchemaStatus(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return status.Current
}
