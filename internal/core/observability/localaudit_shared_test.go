package observability

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func ownerEventIDs(t *testing.T, dir, component, instance string) []string {
	t.Helper()
	var ids []string
	for _, name := range auditFileNames(t, dir) {
		if strings.HasPrefix(name, auditFilePrefix+auditFileOwner(component, instance)+"-") {
			ids = append(ids, fileEventIDs(t, filepath.Join(dir, name))...)
		}
	}
	return ids
}

// AC-OBS-009 (6): replicas sharing one directory each manage only their own files; one replica reaching maxTotalSize
// never deletes another's live file, so the other's later appends stay on disk.
func TestLocalAuditReplicasSharingADirectoryKeepEachOthersFiles(t *testing.T) {
	config := capConfig(t, false)
	clock := newFakeClock()
	b := config
	b.Instance = "server-b"
	replicaB := openTestLog(t, b, osFileSystem{}, clock)
	appendEvents(t, replicaB, 1, 1)

	a := config
	a.Instance = "server-a"
	replicaA := openTestLog(t, a, osFileSystem{}, clock)
	appendEvents(t, replicaA, 10, 30)
	appendEvents(t, replicaB, 2, 2)

	if got := ownerEventIDs(t, config.Dir, b.Component, b.Instance); !slices.Equal(got, eventIDs(1, 2)) {
		t.Fatalf("replica b's events on disk = %v, want e1 and e2", got)
	}
	var aTotal int64
	for _, file := range replicaA.files {
		aTotal += file.size
	}
	if aTotal > config.MaxTotalSize || metricValue(t, replicaA.metrics.rotatedByCap) < 1 {
		t.Errorf("replica a holds %d bytes with maxTotalSize %d after %v cap deletions", aTotal, config.MaxTotalSize,
			metricValue(t, replicaA.metrics.rotatedByCap))
	}
}

func writeForeignAuditFile(t *testing.T, dir, component, instance string, start, modified time.Time) string {
	t.Helper()
	name := auditFileName(component, instance, start)
	raw, err := json.Marshal(testEvent(1))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, append(raw, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, modified, modified); err != nil {
		t.Fatal(err)
	}
	return name
}

// AC-OBS-009 (3): files that other processes left in a shared directory are deleted once retention has passed; an
// owner's newest file goes only when its last write is older than both retention and maxFileAge.
func TestLocalAuditReapsExpiredFilesOfOtherProcesses(t *testing.T) {
	config := testAuditConfig(t)
	config.Retention = time.Hour
	config.MaxFileAge = 2 * time.Hour
	clock := newFakeClock()
	now := clock.Now()
	if err := os.MkdirAll(config.Dir, 0o700); err != nil {
		t.Fatal(err)
	}
	ago := func(d time.Duration) time.Time { return now.Add(-d) }
	writeForeignAuditFile(t, config.Dir, "server", "server-gone", ago(5*time.Hour), ago(4*time.Hour))
	writeForeignAuditFile(t, config.Dir, "server", "server-gone", ago(4*time.Hour), ago(3*time.Hour))
	writeForeignAuditFile(t, config.Dir, "controller", "controller-1", ago(3*time.Hour), ago(2*time.Hour))
	live := writeForeignAuditFile(t, config.Dir, "controller", "controller-1", ago(90*time.Minute), ago(10*time.Minute))
	idle := writeForeignAuditFile(t, config.Dir, "operator", "host-1", ago(100*time.Minute), ago(90*time.Minute))
	own := writeForeignAuditFile(t, config.Dir, config.Component, config.Instance, ago(5*time.Hour), ago(4*time.Hour))

	auditLog := openTestLog(t, config, osFileSystem{}, clock)
	want := []string{live, idle, own}
	slices.Sort(want)
	if got := auditFileNames(t, config.Dir); !slices.Equal(got, want) {
		t.Fatalf("files after opening = %v, want %v", got, want)
	}

	late := writeForeignAuditFile(t, config.Dir, "server", "server-gone", ago(6*time.Hour), ago(5*time.Hour))
	appendEvents(t, auditLog, 2, 2)
	if slices.Contains(auditFileNames(t, config.Dir), late) {
		t.Errorf("opening a new file left the expired %s", late)
	}
}

// INV-OBS-005: next to a shipping cursor nothing of another process is reaped, since its data may be unshipped.
func TestLocalAuditReapsNothingNextToAShippingCursor(t *testing.T) {
	config := testAuditConfig(t)
	config.Retention = time.Hour
	clock := newFakeClock()
	if err := os.MkdirAll(config.Dir, 0o700); err != nil {
		t.Fatal(err)
	}
	old := clock.Now().Add(-48 * time.Hour)
	unshipped := writeForeignAuditFile(t, config.Dir, "gateway", "gateway-0", old, old)
	if err := writeCursorFile(osFileSystem{}, config.Dir, Cursor{}); err != nil {
		t.Fatal(err)
	}
	openTestLog(t, config, osFileSystem{}, clock)
	if !slices.Contains(auditFileNames(t, config.Dir), unshipped) {
		t.Errorf("%s was deleted next to a shipping cursor", unshipped)
	}
}
