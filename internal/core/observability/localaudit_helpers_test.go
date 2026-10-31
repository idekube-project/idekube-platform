package observability

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"

	"github.com/idekube-project/idekube-platform/internal/core/db"
)

var errInjected = errors.New("injected I/O error")

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func newFakeClock() *fakeClock {
	return &fakeClock{now: time.Date(2026, 10, 31, 12, 0, 0, 0, time.UTC)}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// recordingFS wraps the real filesystem to count file fsyncs, remember how much of each file they covered, and
// inject or stall write and sync failures.
type recordingFS struct {
	osFileSystem
	failWrites atomic.Bool
	failSyncs  atomic.Bool
	gate       chan struct{}
	entered    chan struct{}

	mu     sync.Mutex
	syncs  int
	synced map[string]int64
}

func newRecordingFS() *recordingFS {
	return &recordingFS{synced: map[string]int64{}}
}

// withSyncGate makes every audit file fsync wait until gate is closed, announcing itself on entered first.
func (r *recordingFS) withSyncGate() *recordingFS {
	r.gate = make(chan struct{})
	r.entered = make(chan struct{}, 256)
	return r
}

func (r *recordingFS) OpenFile(path string, flag int, perm fs.FileMode) (fileHandle, error) {
	handle, err := r.osFileSystem.OpenFile(path, flag, perm)
	if err != nil || flag&(os.O_WRONLY|os.O_RDWR) == 0 {
		return handle, err
	}
	return &recordingFile{fileHandle: handle, fs: r, path: path}, nil
}

func (r *recordingFS) syncCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.syncs
}

func (r *recordingFS) syncedBytes(path string) int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.synced[path]
}

type recordingFile struct {
	fileHandle
	fs      *recordingFS
	path    string
	written int64
}

func (f *recordingFile) Write(p []byte) (int, error) {
	if f.fs.failWrites.Load() {
		return 0, errInjected
	}
	n, err := f.fileHandle.Write(p)
	f.written += int64(n)
	return n, err
}

func (f *recordingFile) Sync() error {
	if f.fs.gate != nil && strings.HasPrefix(filepath.Base(f.path), auditFilePrefix) {
		f.fs.entered <- struct{}{}
		<-f.fs.gate
	}
	if f.fs.failSyncs.Load() {
		return errInjected
	}
	if err := f.fileHandle.Sync(); err != nil {
		return err
	}
	f.fs.mu.Lock()
	defer f.fs.mu.Unlock()
	f.fs.syncs++
	f.fs.synced[f.path] = f.written
	return nil
}

func testAuditConfig(t *testing.T) LocalAuditLogConfig {
	t.Helper()
	return LocalAuditLogConfig{
		Dir:                    filepath.Join(t.TempDir(), "audit"),
		Component:              "server",
		Instance:               "server-0",
		QueueSize:              64,
		AppendTimeout:          time.Minute,
		MaxFileSize:            1 << 20,
		MaxFileAge:             time.Hour,
		Retention:              24 * time.Hour,
		MaxTotalSize:           8 << 20,
		UnhealthyAfterFailures: 3,
		DiskUsageAlertRatio:    0.8,
	}
}

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func openTestLog(t *testing.T, config LocalAuditLogConfig, fsys fileSystem, clock *fakeClock) *LocalAuditLog {
	t.Helper()
	auditLog, err := newLocalAuditLog(config, prometheus.NewRegistry(), discardLogger(), fsys, clock.Now)
	if err != nil {
		t.Fatalf("open local audit log: %v", err)
	}
	t.Cleanup(func() { _ = auditLog.Close(context.Background()) })
	return auditLog
}

func testEvent(n int) AuditEvent {
	return AuditEvent{
		ID:       fmt.Sprintf("01j9e%021d", n),
		Time:     time.Date(2026, 10, 31, 12, 0, 0, 0, time.UTC),
		Actor:    AuditActor{Type: db.ActorUser, ID: "01j9a000000000000000000000"},
		Action:   "workspace.access.granted",
		Resource: AuditResource{Type: "workspace", ID: "01j9x000000000000000000000"},
		Outcome:  OutcomeSuccess,
	}
}

func testLineSize(t *testing.T) int64 {
	t.Helper()
	raw, err := json.Marshal(testEvent(1))
	if err != nil {
		t.Fatal(err)
	}
	return int64(len(raw) + 1)
}

func appendEvents(t *testing.T, auditLog *LocalAuditLog, from, to int) {
	t.Helper()
	for n := from; n <= to; n++ {
		if err := auditLog.Append(t.Context(), testEvent(n)); err != nil {
			t.Fatalf("append event %d: %v", n, err)
		}
	}
}

func auditFileNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), auditFileExt) {
			names = append(names, entry.Name())
		}
	}
	slices.Sort(names)
	return names
}

func fileEventIDs(t *testing.T, path string) []string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	for scanner.Scan() {
		var event AuditEvent
		if err := json.Unmarshal(scanner.Bytes(), &event); err != nil {
			t.Fatalf("%s holds a line that is not an audit event: %q: %v", filepath.Base(path), scanner.Text(), err)
		}
		ids = append(ids, event.ID)
	}
	return ids
}

func diskEventIDs(t *testing.T, dir string) []string {
	t.Helper()
	var ids []string
	for _, name := range auditFileNames(t, dir) {
		ids = append(ids, fileEventIDs(t, filepath.Join(dir, name))...)
	}
	return ids
}

func eventIDs(from, to int) []string {
	var ids []string
	for n := from; n <= to; n++ {
		ids = append(ids, testEvent(n).ID)
	}
	return ids
}

func idsOf(events []AuditEvent) []string {
	ids := make([]string, len(events))
	for i, event := range events {
		ids[i] = event.ID
	}
	return ids
}

func metricValue(t *testing.T, metric prometheus.Metric) float64 {
	t.Helper()
	var out dto.Metric
	if err := metric.Write(&out); err != nil {
		t.Fatal(err)
	}
	switch {
	case out.Counter != nil:
		return out.GetCounter().GetValue()
	case out.Gauge != nil:
		return out.GetGauge().GetValue()
	}
	t.Fatalf("metric %s is neither a counter nor a gauge", out.String())
	return 0
}

func totalBytes(t *testing.T, dir string) int64 {
	t.Helper()
	var total int64
	for _, name := range auditFileNames(t, dir) {
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		total += info.Size()
	}
	return total
}

func skipIfRoot(t *testing.T) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("permission checks do not apply to root")
	}
}

func waitFor(t *testing.T, what string, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}
