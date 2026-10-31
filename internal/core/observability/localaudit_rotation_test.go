package observability

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestLocalAuditRotatesBySize(t *testing.T) {
	config := testAuditConfig(t)
	config.MaxFileSize = 2 * testLineSize(t)
	auditLog := openTestLog(t, config, osFileSystem{}, newFakeClock())

	appendEvents(t, auditLog, 1, 5)

	names := auditFileNames(t, config.Dir)
	var perFile []int
	for _, name := range names {
		info, err := os.Stat(filepath.Join(config.Dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if info.Size() > config.MaxFileSize {
			t.Errorf("%s is %d bytes, above maxFileSize %d", name, info.Size(), config.MaxFileSize)
		}
		perFile = append(perFile, len(fileEventIDs(t, filepath.Join(config.Dir, name))))
	}
	if !slices.Equal(perFile, []int{2, 2, 1}) {
		t.Errorf("events per file = %v, want [2 2 1]", perFile)
	}
	if got := diskEventIDs(t, config.Dir); !slices.Equal(got, eventIDs(1, 5)) {
		t.Errorf("events across files = %v", got)
	}
}

func TestLocalAuditRotatesByAge(t *testing.T) {
	config := testAuditConfig(t)
	clock := newFakeClock()
	auditLog := openTestLog(t, config, osFileSystem{}, clock)

	appendEvents(t, auditLog, 1, 1)
	clock.Advance(config.MaxFileAge - time.Nanosecond)
	appendEvents(t, auditLog, 2, 2)
	if names := auditFileNames(t, config.Dir); len(names) != 1 {
		t.Fatalf("rotated before maxFileAge: %v", names)
	}
	clock.Advance(time.Nanosecond)
	appendEvents(t, auditLog, 3, 3)

	names := auditFileNames(t, config.Dir)
	if len(names) != 2 {
		t.Fatalf("files = %v, want two", names)
	}
	if got := fileEventIDs(t, filepath.Join(config.Dir, names[1])); !slices.Equal(got, eventIDs(3, 3)) {
		t.Errorf("new file holds %v", got)
	}
}

// retentionTimeline writes e1 into file A, e2 into file B, and e3 into file C after A ended more than Retention ago.
func retentionTimeline(t *testing.T, auditLog *LocalAuditLog, clock *fakeClock) {
	t.Helper()
	appendEvents(t, auditLog, 1, 1)
	clock.Advance(auditLog.config.MaxFileAge + time.Minute)
	appendEvents(t, auditLog, 2, 2)
	clock.Advance(2 * auditLog.config.Retention)
	appendEvents(t, auditLog, 3, 3)
}

func retentionConfig(t *testing.T, shipping bool) LocalAuditLogConfig {
	config := testAuditConfig(t)
	config.Shipping = shipping
	config.MaxFileAge = 10 * time.Minute
	config.Retention = time.Hour
	return config
}

func TestLocalAuditRetentionDeletesExpiredFiles(t *testing.T) {
	config := retentionConfig(t, false)
	clock := newFakeClock()
	auditLog := openTestLog(t, config, osFileSystem{}, clock)

	retentionTimeline(t, auditLog, clock)

	if got := diskEventIDs(t, config.Dir); !slices.Equal(got, eventIDs(2, 3)) {
		t.Errorf("events after retention = %v, want e2 and e3", got)
	}
}

// AC-OBS-009 (4), INV-OBS-005: files the shipping cursor has not passed survive retention.
func TestLocalAuditRetentionKeepsUnshippedFiles(t *testing.T) {
	config := retentionConfig(t, true)
	clock := newFakeClock()
	auditLog := openTestLog(t, config, osFileSystem{}, clock)

	retentionTimeline(t, auditLog, clock)
	if got := diskEventIDs(t, config.Dir); !slices.Equal(got, eventIDs(1, 3)) {
		t.Fatalf("unshipped events deleted: %v", got)
	}

	events, cursor, err := auditLog.ReadFrom(t.Context(), Cursor{}, 10)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(idsOf(events), eventIDs(1, 3)) {
		t.Fatalf("shipped %v", idsOf(events))
	}
	if err := auditLog.Commit(t.Context(), cursor); err != nil {
		t.Fatal(err)
	}
	clock.Advance(time.Minute)
	appendEvents(t, auditLog, 4, 4)

	if got := diskEventIDs(t, config.Dir); !slices.Equal(got, eventIDs(2, 4)) {
		t.Errorf("events after shipping and retention = %v, want e2..e4", got)
	}
}

func capConfig(t *testing.T, shipping bool) LocalAuditLogConfig {
	config := testAuditConfig(t)
	config.Shipping = shipping
	config.MaxFileSize = 2 * testLineSize(t)
	config.MaxTotalSize = 5 * testLineSize(t)
	return config
}

// AC-OBS-009 (6): without shipping, reaching maxTotalSize deletes the oldest files and counts them.
func TestLocalAuditCapDeletesOldestFiles(t *testing.T) {
	config := capConfig(t, false)
	auditLog := openTestLog(t, config, osFileSystem{}, newFakeClock())

	appendEvents(t, auditLog, 1, 12)

	got := diskEventIDs(t, config.Dir)
	if len(got) == 0 || got[len(got)-1] != testEvent(12).ID || slices.Contains(got, testEvent(1).ID) {
		t.Fatalf("events within the cap = %v", got)
	}
	if want := eventIDs(13-len(got), 12); !slices.Equal(got, want) {
		t.Errorf("kept events %v are not the newest contiguous run %v", got, want)
	}
	if total := totalBytes(t, config.Dir); total > config.MaxTotalSize {
		t.Errorf("%d bytes on disk, above maxTotalSize %d", total, config.MaxTotalSize)
	}
	if rotated := metricValue(t, auditLog.metrics.rotatedByCap); rotated < 1 {
		t.Errorf("rotated_by_cap = %v", rotated)
	}
	if usage := metricValue(t, auditLog.metrics.diskUsage); usage <= 0 || usage > 1 {
		t.Errorf("disk usage ratio = %v", usage)
	}
	if failures := metricValue(t, auditLog.metrics.writeFailures); failures != 0 {
		t.Errorf("write failures = %v", failures)
	}
}

// AC-OBS-009 (6), INV-OBS-005: with shipping, unshipped data at maxTotalSize fails appends; shipped files make room.
func TestLocalAuditCapFailsClosedWithUnshippedData(t *testing.T) {
	config := capConfig(t, true)
	auditLog := openTestLog(t, config, osFileSystem{}, newFakeClock())

	appendEvents(t, auditLog, 1, 5)
	if err := auditLog.Append(t.Context(), testEvent(6)); !errors.Is(err, ErrLocalAuditCapReached) {
		t.Fatalf("append at the cap = %v, want ErrLocalAuditCapReached", err)
	}
	if got := diskEventIDs(t, config.Dir); !slices.Equal(got, eventIDs(1, 5)) {
		t.Fatalf("events on disk = %v", got)
	}
	if rotated := metricValue(t, auditLog.metrics.rotatedByCap); rotated != 0 {
		t.Errorf("unshipped files deleted: rotated_by_cap = %v", rotated)
	}
	if usage := metricValue(t, auditLog.metrics.diskUsage); usage != 1 {
		t.Errorf("disk usage ratio = %v, want 1", usage)
	}

	events, cursor, err := auditLog.ReadFrom(t.Context(), Cursor{}, 3)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(idsOf(events), eventIDs(1, 3)) {
		t.Fatalf("shipped %v", idsOf(events))
	}
	if err := auditLog.Commit(t.Context(), cursor); err != nil {
		t.Fatal(err)
	}
	if err := auditLog.Append(t.Context(), testEvent(6)); err != nil {
		t.Fatalf("append after shipping: %v", err)
	}
	if got := diskEventIDs(t, config.Dir); !slices.Equal(got, eventIDs(3, 6)) {
		t.Errorf("events after cap deletion = %v, want e3..e6", got)
	}
	if rotated := metricValue(t, auditLog.metrics.rotatedByCap); rotated != 1 {
		t.Errorf("rotated_by_cap = %v, want 1", rotated)
	}
}
