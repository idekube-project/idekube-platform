package observability

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

func shippingConfig(t *testing.T) LocalAuditLogConfig {
	config := testAuditConfig(t)
	config.Component, config.Instance, config.Shipping = "gateway", "gateway-7c9f-x2", true
	return config
}

func TestLocalAuditCursorSurvivesReopen(t *testing.T) {
	config := shippingConfig(t)
	clock := newFakeClock()
	first := openTestLog(t, config, osFileSystem{}, clock)
	appendEvents(t, first, 1, 3)

	events, cursor, err := first.ReadFrom(t.Context(), Cursor{}, 2)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(idsOf(events), eventIDs(1, 2)) {
		t.Fatalf("first batch = %v", idsOf(events))
	}
	if err := first.Commit(t.Context(), cursor); err != nil {
		t.Fatal(err)
	}
	if err := first.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(filepath.Join(config.Dir, cursorFileName)); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("cursor file: %v %v", info, err)
	}

	config.Instance = "gateway-7c9f-y3"
	clock.Advance(time.Second)
	second := openTestLog(t, config, osFileSystem{}, clock)
	if got := second.CommittedCursor(); got != cursor {
		t.Fatalf("committed cursor after reopen = %+v, want %+v", got, cursor)
	}
	appendEvents(t, second, 4, 5)
	events, next, err := second.ReadFrom(t.Context(), second.CommittedCursor(), 10)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(idsOf(events), eventIDs(3, 5)) {
		t.Errorf("events after reopen = %v, want e3..e5", idsOf(events))
	}
	if !strings.Contains(next.File, "gateway-7c9f-y3") {
		t.Errorf("cursor after reading = %+v", next)
	}
	if more, same, err := second.ReadFrom(t.Context(), next, 10); err != nil || len(more) != 0 || same != next {
		t.Errorf("read at the end = %v %+v %v", idsOf(more), same, err)
	}
}

func TestLocalAuditCommitRejectsInvalidCursors(t *testing.T) {
	config := shippingConfig(t)
	config.MaxFileSize = 2 * testLineSize(t)
	auditLog := openTestLog(t, config, osFileSystem{}, newFakeClock())
	appendEvents(t, auditLog, 1, 3)
	_, cursor, err := auditLog.ReadFrom(t.Context(), Cursor{}, 3)
	if err != nil {
		t.Fatal(err)
	}
	if err := auditLog.Commit(t.Context(), cursor); err != nil {
		t.Fatal(err)
	}
	if err := auditLog.Commit(t.Context(), cursor); err != nil {
		t.Errorf("re-committing the same cursor: %v", err)
	}
	first := auditFileNames(t, config.Dir)[0]
	for name, bad := range map[string]Cursor{
		"backwards":       {File: first, Offset: 0},
		"unknown file":    {File: "audit-gateway-x-20260101T000000.000000000Z.jsonl"},
		"beyond the data": {File: cursor.File, Offset: cursor.Offset + 1},
		"negative offset": {File: cursor.File, Offset: -1},
	} {
		if err := auditLog.Commit(t.Context(), bad); err == nil {
			t.Errorf("%s: commit accepted %+v", name, bad)
		}
	}
	if auditLog.CommittedCursor() != cursor {
		t.Errorf("a rejected commit moved the cursor to %+v", auditLog.CommittedCursor())
	}

	server := openTestLog(t, testAuditConfig(t), osFileSystem{}, newFakeClock())
	if _, _, err := server.ReadFrom(t.Context(), Cursor{}, 1); !errors.Is(err, errNotShipping) {
		t.Errorf("ReadFrom without shipping = %v", err)
	}
	if err := server.Commit(t.Context(), cursor); !errors.Is(err, errNotShipping) {
		t.Errorf("Commit without shipping = %v", err)
	}
}

// A failed fsync abandons the file; its unsynced lines are never shipped, and the next append starts a new file.
func TestLocalAuditFailedSyncIsNotShipped(t *testing.T) {
	config := shippingConfig(t)
	fsys := newRecordingFS()
	auditLog := openTestLog(t, config, fsys, newFakeClock())

	appendEvents(t, auditLog, 1, 1)
	fsys.failSyncs.Store(true)
	if err := auditLog.Append(t.Context(), testEvent(2)); !errors.Is(err, errInjected) {
		t.Fatalf("append with a failing fsync = %v", err)
	}
	fsys.failSyncs.Store(false)
	appendEvents(t, auditLog, 3, 3)

	events, _, err := auditLog.ReadFrom(t.Context(), Cursor{}, 10)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{testEvent(1).ID, testEvent(3).ID}; !slices.Equal(idsOf(events), want) {
		t.Errorf("shipped %v, want %v", idsOf(events), want)
	}
	if names := auditFileNames(t, config.Dir); len(names) != 2 {
		t.Errorf("files = %v, want the abandoned file and a new one", names)
	}
}

// AC-OBS-009 (5): consecutive failed appends reach the threshold and fail /readyz; /healthz stays up; a success recovers.
func TestLocalAuditConsecutiveFailuresFailReadiness(t *testing.T) {
	config := testAuditConfig(t)
	fsys := newRecordingFS()
	auditLog := openTestLog(t, config, fsys, newFakeClock())
	health, err := NewHealth(time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if err := health.RegisterReadinessCheck("audit-local-file", auditLog.CheckReady); err != nil {
		t.Fatal(err)
	}
	ops := NewOpsHandler(prometheus.NewRegistry(), health)
	status := func(path string) (int, string) {
		recorder := httptest.NewRecorder()
		ops.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
		return recorder.Code, recorder.Body.String()
	}

	appendEvents(t, auditLog, 1, 1)
	fsys.failWrites.Store(true)
	for n := 2; n <= 1+config.UnhealthyAfterFailures; n++ {
		if code, body := status("/readyz"); code != http.StatusOK {
			t.Fatalf("/readyz after %d failures = %d %s", n-2, code, body)
		}
		if err := auditLog.Append(t.Context(), testEvent(n)); err == nil {
			t.Fatalf("append %d succeeded with failing writes", n)
		}
	}
	if code, body := status("/readyz"); code != http.StatusServiceUnavailable || !strings.Contains(body, "audit-local-file") {
		t.Errorf("/readyz at the threshold = %d %s", code, body)
	}
	if code, body := status("/healthz"); code != http.StatusOK {
		t.Errorf("/healthz = %d %s", code, body)
	}
	if got := metricValue(t, auditLog.metrics.writeFailures); got != float64(config.UnhealthyAfterFailures) {
		t.Errorf("write failures = %v", got)
	}

	fsys.failWrites.Store(false)
	appendEvents(t, auditLog, 10, 10)
	if code, body := status("/readyz"); code != http.StatusOK {
		t.Errorf("/readyz after a successful append = %d %s", code, body)
	}
}

// AC-OBS-009 (2)/(5), INV-OBS-005: a read-only directory fails appends in both modes, so the gateway can deny access.
func TestLocalAuditReadOnlyDirectoryFailsAppends(t *testing.T) {
	skipIfRoot(t)
	for _, shipping := range []bool{false, true} {
		t.Run(map[bool]string{false: "server", true: "gateway"}[shipping], func(t *testing.T) {
			config := testAuditConfig(t)
			config.Shipping = shipping
			auditLog := openTestLog(t, config, osFileSystem{}, newFakeClock())
			if err := os.Chmod(config.Dir, 0o500); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(config.Dir, 0o700) })

			for n := 1; n <= config.UnhealthyAfterFailures; n++ {
				if err := auditLog.Append(t.Context(), testEvent(n)); err == nil {
					t.Fatalf("append %d reported durable in a read-only directory", n)
				}
			}
			if err := auditLog.CheckReady(t.Context()); err == nil {
				t.Error("readiness still passes after reaching the failure threshold")
			}
			if err := os.Chmod(config.Dir, 0o700); err != nil {
				t.Fatal(err)
			}
			appendEvents(t, auditLog, 9, 9)
			if err := auditLog.CheckReady(t.Context()); err != nil {
				t.Errorf("readiness after recovery: %v", err)
			}
		})
	}
}

// AC-OBS-009 (5): after the threshold, readiness recovers through the write probe alone, because a replica taken out
// of service receives no appends; probes never count as write failures or touch the audit files.
func TestLocalAuditReadinessRecoversWithoutAppends(t *testing.T) {
	skipIfRoot(t)
	config := testAuditConfig(t)
	config.MaxFileSize = testLineSize(t)
	auditLog := openTestLog(t, config, osFileSystem{}, newFakeClock())
	health, err := NewHealth(time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if err := health.RegisterReadinessCheck("audit-local-file", auditLog.CheckReady); err != nil {
		t.Fatal(err)
	}
	ops := NewOpsHandler(prometheus.NewRegistry(), health)
	readyz := func() int {
		recorder := httptest.NewRecorder()
		ops.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/readyz", nil))
		return recorder.Code
	}

	appendEvents(t, auditLog, 1, 1)
	if err := os.Chmod(config.Dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(config.Dir, 0o700) })
	for n := 2; n <= 1+config.UnhealthyAfterFailures; n++ {
		if err := auditLog.Append(t.Context(), testEvent(n)); err == nil {
			t.Fatalf("append %d reported durable in an unwritable directory", n)
		}
	}
	for range 3 {
		if err := auditLog.CheckReady(t.Context()); err == nil || !strings.Contains(err.Error(), "write probe") {
			t.Fatalf("readiness with an unwritable directory = %v", err)
		}
	}
	if code := readyz(); code != http.StatusServiceUnavailable {
		t.Errorf("/readyz with an unwritable directory = %d", code)
	}

	if err := os.Chmod(config.Dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if code := readyz(); code != http.StatusOK {
		t.Errorf("/readyz after the directory became writable = %d", code)
	}
	if err := auditLog.CheckReady(t.Context()); err != nil {
		t.Errorf("readiness after recovery: %v", err)
	}
	if got := metricValue(t, auditLog.metrics.writeFailures); got != float64(config.UnhealthyAfterFailures) {
		t.Errorf("write failures = %v; probes must not count", got)
	}
	entries, err := os.ReadDir(config.Dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), auditFilePrefix) {
			t.Errorf("probe left %s behind", entry.Name())
		}
	}
	if got := diskEventIDs(t, config.Dir); !slices.Equal(got, eventIDs(1, 1)) {
		t.Errorf("audit files hold %v; probes must not write events", got)
	}
}

func TestLocalAuditFailingProbeKeepsReadinessFailing(t *testing.T) {
	config := testAuditConfig(t)
	fsys := newRecordingFS()
	auditLog := openTestLog(t, config, fsys, newFakeClock())

	fsys.failSyncs.Store(true)
	for n := 1; n <= config.UnhealthyAfterFailures; n++ {
		if err := auditLog.Append(t.Context(), testEvent(n)); err == nil {
			t.Fatalf("append %d succeeded with failing fsyncs", n)
		}
	}
	for range 3 {
		if err := auditLog.CheckReady(t.Context()); !errors.Is(err, errInjected) {
			t.Fatalf("readiness while the probe fsync fails = %v", err)
		}
	}
	if got := metricValue(t, auditLog.metrics.writeFailures); got != float64(config.UnhealthyAfterFailures) {
		t.Errorf("write failures = %v; failed probes must not count", got)
	}

	fsys.failSyncs.Store(false)
	if err := auditLog.CheckReady(t.Context()); err != nil {
		t.Errorf("readiness after fsync recovered: %v", err)
	}
	if _, err := os.Stat(filepath.Join(config.Dir, probeFilePrefix+auditFileOwner(config.Component, config.Instance))); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("probe file left behind: %v", err)
	}
}
