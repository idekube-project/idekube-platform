package operator

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/idekube-project/idekube-platform/internal/bootstrap"
	"github.com/idekube-project/idekube-platform/internal/config"
	"github.com/idekube-project/idekube-platform/internal/core/db"
)

func visible[T any](value T) db.Setting[T] {
	return db.Setting[T]{Value: value, Visible: true}
}

func archiving(mode, level, command, library string, timeout time.Duration) db.ServerInspection {
	return db.ServerInspection{
		ArchiveMode:    visible(mode),
		WALLevel:       visible(level),
		ArchiveCommand: visible(command),
		ArchiveLibrary: visible(library),
		ArchiveTimeout: visible(timeout),
	}
}

func TestCheckWALArchiving(t *testing.T) {
	tests := map[string]struct {
		inspection db.ServerInspection
		problems   []string
	}{
		"archiving with a command":   {archiving("on", "replica", "cp %p /archive/%f", "", 60*time.Second), nil},
		"archiving with a library":   {archiving("always", "logical", "", "basic_archive", 300*time.Second), nil},
		"archiving off":              {archiving("off", "replica", "(disabled)", "", 60*time.Second), []string{"archive_mode is off"}},
		"no destination":             {archiving("on", "replica", "", "", 60*time.Second), []string{"neither archive_command nor archive_library"}},
		"minimal WAL":                {archiving("on", "minimal", "cp", "", 60*time.Second), []string{"wal_level is minimal"}},
		"no forced switch":           {archiving("on", "replica", "cp", "", 0), []string{"archive_timeout is 0"}},
		"switch interval above tier": {archiving("on", "replica", "cp", "", 301*time.Second), []string{"archive_timeout is 301s, above the 300s"}},
		"nothing readable":           {db.ServerInspection{}, []string{"archive_mode is not readable", "wal_level is not readable", "archive_timeout is not readable"}},
	}
	for name, tt := range tests {
		check := checkWALArchiving(tt.inspection)
		if len(tt.problems) == 0 {
			if check.Status != CheckPass {
				t.Errorf("%s: %s %q, want PASS", name, check.Status, check.Message)
			}
			continue
		}
		if check.Status != CheckWarn {
			t.Errorf("%s: %s, want WARN", name, check.Status)
		}
		for _, problem := range tt.problems {
			if !strings.Contains(check.Message, problem) {
				t.Errorf("%s: message %q lacks %q", name, check.Message, problem)
			}
		}
	}
}

func TestCheckPreparedTransactions(t *testing.T) {
	none := checkPreparedTransactions(db.ServerInspection{MaxPreparedTransactions: visible(10)})
	if none.Status != CheckPass || !strings.Contains(none.Message, "max_prepared_transactions = 10") {
		t.Errorf("no prepared transactions: %s %q", none.Status, none.Message)
	}
	started := time.Date(2026, 10, 1, 8, 0, 0, 0, time.UTC)
	left := checkPreparedTransactions(db.ServerInspection{
		MaxPreparedTransactions: visible(10),
		PreparedTransactions:    []db.PreparedTransaction{{Database: "billing", Prepared: started}, {Database: "idekube", Prepared: started.Add(time.Hour)}},
	})
	if left.Status != CheckWarn || !strings.Contains(left.Message, `2 prepared transactions`) || !strings.Contains(left.Message, `"billing" since 2026-10-01T08:00:00Z`) {
		t.Errorf("leftover prepared transactions: %s %q", left.Status, left.Message)
	}
}

// The oldest transaction is reported by database, application, and start time only: it has no statement to leak.
func TestCheckOldestTransaction(t *testing.T) {
	check := checkOldestTransaction(db.ServerInspection{OldestTransaction: &db.WatermarkBlocker{
		Database: "idekube", ApplicationName: "psql", Started: time.Date(2026, 10, 1, 8, 0, 0, 0, time.UTC),
	}})
	if check.Status != CheckPass || !strings.Contains(check.Message, `database "idekube" (application "psql") started at 2026-10-01T08:00:00Z`) {
		t.Errorf("oldest transaction: %s %q", check.Status, check.Message)
	}
	if hidden := checkOldestTransaction(db.ServerInspection{}); hidden.Status != CheckPass || !strings.Contains(hidden.Message, "pg_read_all_stats") {
		t.Errorf("no visible transaction: %s %q", hidden.Status, hidden.Message)
	}
}

// Warnings never fail preflight; a failed KeyProvider start surfaces as the *bootstrap.PluginError behind exit code 3.
func TestPreflightReportResult(t *testing.T) {
	warned := &PreflightReport{}
	warned.add(Check{Name: CheckDatabase, Status: CheckPass})
	warned.add(Check{Name: CheckWALArchiving, Status: CheckWarn})
	warned.add(Check{Name: CheckSchema, Status: CheckSkip})
	warned.conclude()
	if warned.Result != CheckPass || warned.Warnings != 1 || warned.err() != nil {
		t.Fatalf("report with a warning = %+v, %v; want PASS without an error", warned, warned.err())
	}

	pluginErr := &bootstrap.PluginError{Host: "test", Err: errors.New("unavailable")}
	failed := &PreflightReport{}
	failed.add(Check{Name: CheckKeyProvider, Status: CheckFail, Message: "cannot start", err: pluginErr})
	failed.add(Check{Name: CheckDatabase, Status: CheckFail, Message: "unreachable", err: errors.New("refused")})
	failed.conclude()
	err := failed.err()
	var asPlugin *bootstrap.PluginError
	if failed.Result != CheckFail || !errors.As(err, &asPlugin) || !strings.Contains(err.Error(), "keyProvider, database") {
		t.Fatalf("failed report = %s, %v", failed.Result, err)
	}

	var out bytes.Buffer
	if err := failed.write(&out, true); err != nil {
		t.Fatal(err)
	}
	var decoded PreflightReport
	if err := json.Unmarshal(out.Bytes(), &decoded); err != nil || decoded.Result != CheckFail || len(decoded.Checks) != 2 {
		t.Fatalf("JSON report %s: %+v, %v", out.String(), decoded, err)
	}
}

func TestCheckUnregistrable(t *testing.T) {
	o := &Operator{config: &config.PlatformConfig{Observability: config.ObservabilityConfig{Audit: config.AuditConfig{
		Sinks: []config.AuditSinkConfig{{Name: "live", Enabled: true}, {Name: "paused", Enabled: false}},
	}}}}
	for consumer, allowed := range map[string]bool{
		"audit.sink.old":    true,
		"audit.sink.paused": true,
		"audit.sink.live":   false,
		"audit.sink.":       false,
		"audit.dispatcher":  false,
		"notifier":          false,
	} {
		if err := o.checkUnregistrable(consumer); (err == nil) != allowed {
			t.Errorf("checkUnregistrable(%q) = %v, want allowed %t", consumer, err, allowed)
		}
	}
}
