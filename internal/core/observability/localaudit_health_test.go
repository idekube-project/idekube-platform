package observability

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"
)

func gatedTestLog(t *testing.T, config LocalAuditLogConfig) (*LocalAuditLog, *recordingFS, func()) {
	t.Helper()
	fsys := newRecordingFS().withSyncGate()
	auditLog := openTestLog(t, config, fsys, newFakeClock())
	release := sync.OnceFunc(func() { close(fsys.gate) })
	t.Cleanup(release)
	return auditLog, fsys, release
}

// within fails the test when call does not return in time, so a regression that blocks fails instead of hanging.
func within(t *testing.T, call func() error) error {
	t.Helper()
	result := make(chan error, 1)
	go func() { result <- call() }()
	select {
	case err := <-result:
		return err
	case <-time.After(10 * time.Second):
		t.Fatal("the call did not return")
		return nil
	}
}

// AC-OBS-009 (5): an fsync that hangs fails each waiting append after appendTimeout; every timeout counts toward the
// threshold, an append whose caller gave up before the writer reached it is never written, and the write probe
// restores readiness once the fsync returns.
func TestLocalAuditAppendTimeoutCountsAsAFailure(t *testing.T) {
	config := testAuditConfig(t)
	config.AppendTimeout = 50 * time.Millisecond
	auditLog, fsys, release := gatedTestLog(t, config)

	first := make(chan error, 1)
	go func() { first <- auditLog.Append(context.Background(), testEvent(1)) }()
	<-fsys.entered
	for n := 2; n <= config.UnhealthyAfterFailures; n++ {
		err := within(t, func() error { return auditLog.Append(context.Background(), testEvent(n)) })
		if !errors.Is(err, ErrLocalAuditAppendTimeout) {
			t.Fatalf("append %d behind a hanging fsync = %v, want ErrLocalAuditAppendTimeout", n, err)
		}
	}
	if err := within(t, func() error { return <-first }); !errors.Is(err, ErrLocalAuditAppendTimeout) {
		t.Fatalf("append in the hanging fsync = %v, want ErrLocalAuditAppendTimeout", err)
	}
	if got := metricValue(t, auditLog.metrics.writeFailures); got != float64(config.UnhealthyAfterFailures) {
		t.Errorf("write failures = %v, want %d", got, config.UnhealthyAfterFailures)
	}
	if err := within(t, func() error { return auditLog.CheckReady(t.Context()) }); !errors.Is(err, ErrLocalAuditAppendTimeout) {
		t.Fatalf("readiness behind a hanging fsync = %v", err)
	}

	release()
	waitFor(t, "the write probe to restore readiness", func() bool { return auditLog.CheckReady(t.Context()) == nil })
	if got := diskEventIDs(t, config.Dir); !slices.Equal(got, eventIDs(1, 1)) {
		t.Errorf("events on disk = %v, want only the one the writer had started", got)
	}
	if got := metricValue(t, auditLog.metrics.writeFailures); got != float64(config.UnhealthyAfterFailures) {
		t.Errorf("write failures = %v; the writer counted timed-out appends again", got)
	}
}

func TestLocalAuditCloseHonorsItsContext(t *testing.T) {
	auditLog, fsys, release := gatedTestLog(t, testAuditConfig(t))
	appended := make(chan error, 1)
	go func() { appended <- auditLog.Append(context.Background(), testEvent(1)) }()
	<-fsys.entered

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := within(t, func() error { return auditLog.Close(ctx) }); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Close behind a hanging fsync = %v, want the context's deadline", err)
	}
	release()
	if err := within(t, func() error { return auditLog.Close(context.Background()) }); err != nil {
		t.Fatalf("Close after the fsync returned: %v", err)
	}
	if err := <-appended; err != nil {
		t.Errorf("append queued before Close: %v", err)
	}
}

// AC-OBS-009 (5): a full queue keeps readiness failing although the directory itself is writable; it recovers once
// the queue drains, without another append.
func TestLocalAuditQueueFullKeepsReadinessFailing(t *testing.T) {
	config := testAuditConfig(t)
	config.QueueSize = 1
	auditLog, fsys, release := gatedTestLog(t, config)

	results := make(chan error, 2)
	go func() { results <- auditLog.Append(context.Background(), testEvent(1)) }()
	<-fsys.entered
	go func() { results <- auditLog.Append(context.Background(), testEvent(2)) }()
	waitFor(t, "the second append to be queued", func() bool { return len(auditLog.requests) == 1 })
	for n := 3; n < 3+config.UnhealthyAfterFailures; n++ {
		if err := auditLog.Append(t.Context(), testEvent(n)); !errors.Is(err, ErrLocalAuditQueueFull) {
			t.Fatalf("append %d on a full queue = %v", n, err)
		}
	}
	for range 3 {
		if err := within(t, func() error { return auditLog.CheckReady(t.Context()) }); err == nil {
			t.Fatal("readiness passed while every append fails with a full queue")
		}
	}

	release()
	for range 2 {
		if err := <-results; err != nil {
			t.Errorf("queued append: %v", err)
		}
	}
	waitFor(t, "the write probe to restore readiness", func() bool { return auditLog.CheckReady(t.Context()) == nil })
	if got := metricValue(t, auditLog.metrics.writeFailures); got != float64(config.UnhealthyAfterFailures) {
		t.Errorf("write failures = %v; probes must not count", got)
	}
}

// AC-OBS-009 (5), INV-OBS-005: unshipped data at maxTotalSize keeps readiness failing; shipping makes room and the
// write probe restores it.
func TestLocalAuditCapReachedKeepsReadinessFailing(t *testing.T) {
	config := capConfig(t, true)
	auditLog := openTestLog(t, config, osFileSystem{}, newFakeClock())
	appendEvents(t, auditLog, 1, 5)
	for n := 6; n < 6+config.UnhealthyAfterFailures; n++ {
		if err := auditLog.Append(t.Context(), testEvent(n)); !errors.Is(err, ErrLocalAuditCapReached) {
			t.Fatalf("append %d at the cap = %v", n, err)
		}
	}
	for range 3 {
		if err := auditLog.CheckReady(t.Context()); !errors.Is(err, ErrLocalAuditCapReached) {
			t.Fatalf("readiness at the cap = %v", err)
		}
	}

	_, cursor, err := auditLog.ReadFrom(t.Context(), Cursor{}, 3)
	if err != nil {
		t.Fatal(err)
	}
	if err := auditLog.Commit(t.Context(), cursor); err != nil {
		t.Fatal(err)
	}
	if err := auditLog.CheckReady(t.Context()); err != nil {
		t.Errorf("readiness after shipping made room: %v", err)
	}
}

// AC-OBS-009 (4): a line whose fsync failed is cut from the file, so a restarted process never ships it.
func TestLocalAuditFailedSyncIsNotReadableAfterRestart(t *testing.T) {
	config := shippingConfig(t)
	clock := newFakeClock()
	fsys := newRecordingFS()
	first := openTestLog(t, config, fsys, clock)
	appendEvents(t, first, 1, 1)
	fsys.failSyncs.Store(true)
	if err := first.Append(t.Context(), testEvent(2)); !errors.Is(err, errInjected) {
		t.Fatalf("append with a failing fsync = %v", err)
	}
	fsys.failSyncs.Store(false)
	if err := first.Close(t.Context()); err != nil {
		t.Fatal(err)
	}

	clock.Advance(time.Second)
	second := openTestLog(t, config, osFileSystem{}, clock)
	events, _, err := second.ReadFrom(t.Context(), Cursor{}, 10)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(idsOf(events), eventIDs(1, 1)) {
		t.Errorf("shipped after a restart %v, want only the event whose fsync succeeded", idsOf(events))
	}
	if got := diskEventIDs(t, config.Dir); !slices.Equal(got, eventIDs(1, 1)) {
		t.Errorf("events on disk = %v", got)
	}
}
