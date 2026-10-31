package observability

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/idekube-project/idekube-platform/internal/core/db"
)

// AC-OBS-009 (1), INV-OBS-007: each event lands as one redacted JSON line in a 0600 file inside a 0700 directory.
func TestLocalAuditAppendWritesPrivateJSONL(t *testing.T) {
	config := testAuditConfig(t)
	clock := newFakeClock()
	auditLog := openTestLog(t, config, osFileSystem{}, clock)

	withSecret := testEvent(2)
	withSecret.Details = map[string]any{"password": "hunter2", "port": 8080}
	for _, event := range []AuditEvent{testEvent(1), withSecret, testEvent(3)} {
		if err := auditLog.Append(t.Context(), event); err != nil {
			t.Fatal(err)
		}
	}

	dirInfo, err := os.Stat(config.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if dirInfo.Mode().Perm() != 0o700 {
		t.Errorf("dir mode = %04o, want 0700", dirInfo.Mode().Perm())
	}
	names := auditFileNames(t, config.Dir)
	if len(names) != 1 {
		t.Fatalf("files = %v, want one", names)
	}
	if want := auditFileName("server", "server-0", clock.Now()); names[0] != want {
		t.Errorf("file name = %s, want %s", names[0], want)
	}
	path := filepath.Join(config.Dir, names[0])
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("file mode = %04o, want 0600", info.Mode().Perm())
	}
	if got := fileEventIDs(t, path); !slices.Equal(got, eventIDs(1, 3)) {
		t.Errorf("events on disk = %v", got)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte("hunter2")) || !bytes.Contains(raw, []byte(`"password":"[REDACTED]"`)) {
		t.Errorf("details not redacted on disk: %s", raw)
	}
}

func TestLocalAuditPreparesDirectory(t *testing.T) {
	loose := filepath.Join(t.TempDir(), "loose")
	if err := os.Mkdir(loose, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(loose, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := prepareAuditDir(osFileSystem{}, loose); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(loose); err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("world-accessible dir not restricted: %v %v", info.Mode(), err)
	}

	notDir := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(notDir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := prepareAuditDir(osFileSystem{}, notDir); err == nil {
		t.Error("a regular file was accepted as the audit dir")
	}
}

// Group commit: concurrent appends share fsyncs, and each returns only once an fsync covered its line.
func TestLocalAuditGroupCommit(t *testing.T) {
	config := testAuditConfig(t)
	config.FsyncWindow = 200 * time.Millisecond
	fsys := newRecordingFS()
	auditLog := openTestLog(t, config, fsys, newFakeClock())

	const appenders = 24
	start := make(chan struct{})
	var wg sync.WaitGroup
	for n := 1; n <= appenders; n++ {
		wg.Go(func() {
			<-start
			event := testEvent(n)
			if err := auditLog.Append(context.Background(), event); err != nil {
				t.Errorf("append %d: %v", n, err)
				return
			}
			names := auditFileNames(t, config.Dir)
			path := filepath.Join(config.Dir, names[len(names)-1])
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Error(err)
				return
			}
			if synced := fsys.syncedBytes(path); !bytes.Contains(raw[:synced], []byte(event.ID)) {
				t.Errorf("append %d returned before an fsync covered it", n)
			}
		})
	}
	close(start)
	wg.Wait()

	if got := len(diskEventIDs(t, config.Dir)); got != appenders {
		t.Errorf("%d events on disk, want %d", got, appenders)
	}
	if syncs := fsys.syncCount(); syncs >= appenders {
		t.Errorf("%d fsyncs for %d appends; group commit did not batch", syncs, appenders)
	}
}

// Queue overflow fails the append instead of dropping the event.
func TestLocalAuditQueueFullFailsInsteadOfDropping(t *testing.T) {
	config := testAuditConfig(t)
	config.QueueSize = 1
	fsys := newRecordingFS().withSyncGate()
	auditLog := openTestLog(t, config, fsys, newFakeClock())

	results := make(chan error, 2)
	go func() { results <- auditLog.Append(context.Background(), testEvent(1)) }()
	<-fsys.entered
	go func() { results <- auditLog.Append(context.Background(), testEvent(2)) }()
	waitFor(t, "the second append to be queued", func() bool { return len(auditLog.requests) == 1 })

	if err := auditLog.Append(t.Context(), testEvent(3)); !errors.Is(err, ErrLocalAuditQueueFull) {
		t.Fatalf("append on a full queue = %v, want ErrLocalAuditQueueFull", err)
	}
	close(fsys.gate)
	for range 2 {
		if err := <-results; err != nil {
			t.Errorf("queued append: %v", err)
		}
	}
	if got := diskEventIDs(t, config.Dir); !slices.Equal(got, eventIDs(1, 2)) {
		t.Errorf("events on disk = %v", got)
	}
	if got := metricValue(t, auditLog.metrics.writeFailures); got != 1 {
		t.Errorf("write failures = %v, want 1", got)
	}
}

func TestLocalAuditCloseDrainsQueuedAppends(t *testing.T) {
	config := testAuditConfig(t)
	fsys := newRecordingFS().withSyncGate()
	auditLog := openTestLog(t, config, fsys, newFakeClock())

	const queued = 8
	results := make(chan error, queued+1)
	go func() { results <- auditLog.Append(context.Background(), testEvent(0)) }()
	<-fsys.entered
	for n := 1; n <= queued; n++ {
		go func() { results <- auditLog.Append(context.Background(), testEvent(n)) }()
	}
	waitFor(t, "appends to be queued", func() bool { return len(auditLog.requests) == queued })
	closed := make(chan error, 1)
	go func() { closed <- auditLog.Close(context.Background()) }()
	waitFor(t, "Close to stop the queue", auditLog.isClosed)
	close(fsys.gate)

	for range queued + 1 {
		if err := <-results; err != nil {
			t.Errorf("append queued before Close: %v", err)
		}
	}
	if err := <-closed; err != nil {
		t.Fatal(err)
	}
	if got := len(diskEventIDs(t, config.Dir)); got != queued+1 {
		t.Errorf("%d events on disk, want %d", got, queued+1)
	}
	if err := auditLog.Append(t.Context(), testEvent(99)); !errors.Is(err, ErrLocalAuditClosed) {
		t.Errorf("append after Close = %v", err)
	}
}

func TestLocalAuditAppendRejectsInvalidEvents(t *testing.T) {
	auditLog := openTestLog(t, testAuditConfig(t), osFileSystem{}, newFakeClock())
	invalid := testEvent(1)
	invalid.Outcome = ""
	if err := auditLog.Append(t.Context(), invalid); err == nil {
		t.Error("invalid event appended")
	}
	if err := auditLog.CheckReady(t.Context()); err != nil {
		t.Errorf("a rejected event counts as a write failure: %v", err)
	}
}

// FR-ADM-008: operator subcommands append one OPERATOR event with fsync and refuse to run when that fails.
func TestAppendOperatorEvent(t *testing.T) {
	config := testAuditConfig(t)
	config.Component, config.Instance = "operator", "alice@build-host"
	event := testEvent(1)
	event.Actor = AuditActor{Type: db.ActorOperator, ID: "alice@build-host"}
	event.Action, event.Resource = "platform.migration.applied", AuditResource{Type: "database"}

	if err := AppendOperatorEvent(t.Context(), config, discardLogger(), event); err != nil {
		t.Fatal(err)
	}
	names := auditFileNames(t, config.Dir)
	if len(names) != 1 || !strings.HasPrefix(names[0], "audit-operator-alice@build-host-") {
		t.Fatalf("files = %v", names)
	}
	raw, err := os.ReadFile(filepath.Join(config.Dir, names[0]))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(raw, []byte(`"actor":{"type":"OPERATOR","id":"alice@build-host"}`)) {
		t.Errorf("operator event = %s", raw)
	}

	notOperator := testEvent(2)
	if err := AppendOperatorEvent(t.Context(), config, discardLogger(), notOperator); err == nil {
		t.Error("a USER event was accepted on the operator path")
	}

	skipIfRoot(t)
	if err := os.Chmod(config.Dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(config.Dir, 0o700) })
	if err := AppendOperatorEvent(t.Context(), config, discardLogger(), event); err == nil {
		t.Error("operator event reported durable in a read-only directory")
	}
}

func TestLocalAuditConfigValidation(t *testing.T) {
	tests := map[string]func(*LocalAuditLogConfig){
		"empty dir":              func(c *LocalAuditLogConfig) { c.Dir = "" },
		"component with slash":   func(c *LocalAuditLogConfig) { c.Component = "server/x" },
		"uppercase component":    func(c *LocalAuditLogConfig) { c.Component = "Server" },
		"instance with slash":    func(c *LocalAuditLogConfig) { c.Instance = "../x" },
		"empty instance":         func(c *LocalAuditLogConfig) { c.Instance = "" },
		"zero queue":             func(c *LocalAuditLogConfig) { c.QueueSize = 0 },
		"zero append timeout":    func(c *LocalAuditLogConfig) { c.AppendTimeout = 0 },
		"negative window":        func(c *LocalAuditLogConfig) { c.FsyncWindow = -time.Millisecond },
		"zero file size":         func(c *LocalAuditLogConfig) { c.MaxFileSize = 0 },
		"total below file size":  func(c *LocalAuditLogConfig) { c.MaxTotalSize = c.MaxFileSize - 1 },
		"zero file age":          func(c *LocalAuditLogConfig) { c.MaxFileAge = 0 },
		"zero retention":         func(c *LocalAuditLogConfig) { c.Retention = 0 },
		"zero failure threshold": func(c *LocalAuditLogConfig) { c.UnhealthyAfterFailures = 0 },
		"alert ratio above one":  func(c *LocalAuditLogConfig) { c.DiskUsageAlertRatio = 1.5 },
		"negative alert ratio":   func(c *LocalAuditLogConfig) { c.DiskUsageAlertRatio = -1 },
	}
	for name, mutate := range tests {
		t.Run(name, func(t *testing.T) {
			config := testAuditConfig(t)
			mutate(&config)
			if _, err := NewLocalAuditLog(config, prometheus.NewRegistry(), discardLogger()); err == nil {
				t.Error("config accepted")
			}
		})
	}
}
