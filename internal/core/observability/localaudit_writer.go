package observability

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// batch is one group commit: every request is answered only after the fsync that covers its line.
type batch struct {
	requests []*appendRequest
	results  []error
	pending  []int
}

func (l *LocalAuditLog) run() {
	defer close(l.stopped)
	for first := range l.requests {
		l.writeBatch(l.collect(first))
	}
	l.closeErr = l.closeActive()
}

// collect gathers the requests that arrive within FsyncWindow of the first one; Close ends the window early.
func (l *LocalAuditLog) collect(first *appendRequest) []*appendRequest {
	requests := []*appendRequest{first}
	var window <-chan time.Time
	if l.config.FsyncWindow > 0 {
		timer := time.NewTimer(l.config.FsyncWindow)
		defer timer.Stop()
		window = timer.C
	}
	for len(requests) < l.config.QueueSize {
		if window == nil {
			select {
			case request, ok := <-l.requests:
				if !ok {
					return requests
				}
				requests = append(requests, request)
			default:
				return requests
			}
			continue
		}
		select {
		case request, ok := <-l.requests:
			if !ok {
				return requests
			}
			requests = append(requests, request)
		case <-window:
			return requests
		}
	}
	return requests
}

func (l *LocalAuditLog) writeBatch(requests []*appendRequest) {
	now := l.now().UTC()
	l.enforceRetention(now)
	b := &batch{requests: requests, results: make([]error, len(requests))}
	for i, request := range requests {
		if err := l.writeOne(now, b, i, request.line); err != nil {
			for j := i; j < len(requests); j++ {
				b.results[j] = err
			}
			break
		}
	}
	l.flush(b)
	l.updateUsage()
	for i, request := range requests {
		l.recordOutcome(b.results[i])
		request.done <- b.results[i]
	}
}

func (l *LocalAuditLog) writeOne(now time.Time, b *batch, index int, line []byte) error {
	need := int64(len(line))
	if l.writer.file != nil && l.shouldRotate(now, need) {
		l.flush(b)
		if err := l.closeActive(); err != nil {
			return err
		}
	}
	if err := l.ensureCapacity(b, need); err != nil {
		return err
	}
	if l.writer.file == nil {
		if err := l.openActive(now); err != nil {
			return err
		}
	}
	written, err := l.writer.file.Write(line)
	l.writer.size += int64(written)
	l.mu.Lock()
	l.files[len(l.files)-1].size = l.writer.size
	l.mu.Unlock()
	if err != nil {
		err = fmt.Errorf("observability: write local audit file: %w", err)
		l.abandonActive(b, err)
		return err
	}
	b.pending = append(b.pending, index)
	return nil
}

func (l *LocalAuditLog) shouldRotate(now time.Time, need int64) bool {
	full := l.writer.size > 0 && l.writer.size+need > l.config.MaxFileSize
	return full || !now.Before(l.writer.start.Add(l.config.MaxFileAge))
}

func (l *LocalAuditLog) flush(b *batch) {
	if len(b.pending) == 0 {
		return
	}
	if err := l.writer.file.Sync(); err != nil {
		l.abandonActive(b, fmt.Errorf("observability: fsync local audit file: %w", err))
		return
	}
	l.mu.Lock()
	l.files[len(l.files)-1].readable = l.writer.size
	l.mu.Unlock()
	b.pending = b.pending[:0]
}

// abandonActive fails the unsynced lines and retires the file; its readable length stays at the last fsync,
// so shipping never reads lines whose append was reported as failed.
func (l *LocalAuditLog) abandonActive(b *batch, err error) {
	for _, i := range b.pending {
		b.results[i] = err
	}
	b.pending = b.pending[:0]
	if closeErr := l.closeActive(); closeErr != nil {
		l.logger.Error("close local audit file after a failed write", FieldError, closeErr)
	}
}

func (l *LocalAuditLog) openActive(now time.Time) error {
	start := now
	if !start.After(l.writer.lastStart) {
		start = l.writer.lastStart.Add(time.Nanosecond)
	}
	name := auditFileName(l.config.Component, l.config.Instance, start)
	file, err := l.fs.OpenFile(filepath.Join(l.config.Dir, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL|os.O_APPEND, auditFilePerm)
	if err != nil {
		return fmt.Errorf("observability: create local audit file: %w", err)
	}
	l.writer.file, l.writer.start, l.writer.lastStart, l.writer.size = file, start, start, 0
	l.mu.Lock()
	l.files = append(l.files, auditFile{name: name, start: start, active: true})
	l.mu.Unlock()
	if err := l.fs.SyncDir(l.config.Dir); err != nil {
		if closeErr := l.closeActive(); closeErr != nil {
			l.logger.Error("close local audit file after a failed directory sync", FieldError, closeErr)
		}
		return fmt.Errorf("observability: sync local audit dir: %w", err)
	}
	return nil
}

func (l *LocalAuditLog) closeActive() error {
	if l.writer.file == nil {
		return nil
	}
	err := l.writer.file.Close()
	l.writer.file = nil
	l.mu.Lock()
	l.files[len(l.files)-1].active = false
	l.mu.Unlock()
	if err != nil {
		return fmt.Errorf("observability: close local audit file: %w", err)
	}
	return nil
}

// ensureCapacity keeps the files within MaxTotalSize. Without shipping the oldest files go first, the active one
// last; with shipping only files the committed cursor has passed may go, and running out of them fails the append.
func (l *LocalAuditLog) ensureCapacity(b *batch, need int64) error {
	if err := l.deleteForCap(need); err != nil {
		return err
	}
	if l.fits(need) {
		return nil
	}
	if l.config.Shipping {
		return ErrLocalAuditCapReached
	}
	if l.writer.file != nil && l.writer.size > 0 {
		l.flush(b)
		if err := l.closeActive(); err != nil {
			return err
		}
		if err := l.deleteForCap(need); err != nil {
			return err
		}
		if l.fits(need) {
			return nil
		}
	}
	return fmt.Errorf("observability: audit event of %d bytes does not fit in maxTotalSize %d", need, l.config.MaxTotalSize)
}

func (l *LocalAuditLog) deleteForCap(need int64) error {
	for !l.fits(need) {
		name, ok := l.oldestDeletable(time.Time{}, false)
		if !ok {
			return nil
		}
		if err := l.removeOldest(name); err != nil {
			return err
		}
		l.metrics.rotatedByCap.Inc()
		l.logger.Warn("deleted local audit file to stay within maxTotalSize", "file", name)
	}
	return nil
}

func (l *LocalAuditLog) enforceRetention(now time.Time) {
	cutoff := now.Add(-l.config.Retention)
	for {
		name, ok := l.oldestDeletable(cutoff, true)
		if !ok {
			return
		}
		if err := l.removeOldest(name); err != nil {
			l.logger.Error("delete expired local audit file", "file", name, FieldError, err)
			return
		}
		l.logger.Info("deleted expired local audit file", "file", name)
	}
}

// oldestDeletable names the oldest file if it is closed, shipped when shipping applies, and, when expiring, ended
// (the next file started) at or before cutoff.
func (l *LocalAuditLog) oldestDeletable(cutoff time.Time, expiring bool) (string, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.files) == 0 || l.files[0].active {
		return "", false
	}
	if expiring && (len(l.files) < 2 || l.files[1].start.After(cutoff)) {
		return "", false
	}
	if l.config.Shipping && l.indexLocked(l.committed.File) <= 0 {
		return "", false
	}
	return l.files[0].name, true
}

func (l *LocalAuditLog) removeOldest(name string) error {
	if err := l.fs.Remove(filepath.Join(l.config.Dir, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("observability: delete local audit file %s: %w", name, err)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.files) > 0 && l.files[0].name == name {
		l.files = slices.Delete(l.files, 0, 1)
	}
	return nil
}

func (l *LocalAuditLog) fits(need int64) bool {
	return l.totalSize()+need <= l.config.MaxTotalSize
}

func (l *LocalAuditLog) totalSize() int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	var total int64
	for _, file := range l.files {
		total += file.size
	}
	return total
}

func (l *LocalAuditLog) updateUsage() {
	ratio := float64(l.totalSize()) / float64(l.config.MaxTotalSize)
	l.metrics.diskUsage.Set(ratio)
	alerting := ratio >= l.config.DiskUsageAlertRatio
	if alerting && !l.writer.alerting {
		l.logger.Warn("local audit files reached the disk usage alert ratio", "ratio", ratio, "alert_ratio", l.config.DiskUsageAlertRatio)
	}
	l.writer.alerting = alerting
}

func (l *LocalAuditLog) indexLocked(name string) int {
	if name == "" {
		return -1
	}
	return slices.IndexFunc(l.files, func(file auditFile) bool { return file.name == name })
}
