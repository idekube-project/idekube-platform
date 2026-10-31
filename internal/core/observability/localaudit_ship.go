package observability

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
)

var errNotShipping = errors.New("observability: local audit log was not opened for shipping")

func (l *LocalAuditLog) loadCursor() (Cursor, error) {
	cursor, err := readCursorFile(l.fs, l.config.Dir)
	if err != nil {
		return Cursor{}, err
	}
	if cursor == (Cursor{}) {
		return cursor, nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.checkCursorLocked(cursor); err != nil {
		return Cursor{}, fmt.Errorf("observability: stored local audit cursor: %w", err)
	}
	return cursor, nil
}

func (l *LocalAuditLog) checkCursorLocked(cursor Cursor) error {
	index := l.indexLocked(cursor.File)
	if index < 0 {
		return fmt.Errorf("cursor names file %q, which is not a local audit file of %s", cursor.File, l.config.Component)
	}
	if cursor.Offset < 0 || cursor.Offset > l.files[index].readable {
		return fmt.Errorf("cursor offset %d is outside the %d durable bytes of %s", cursor.Offset, l.files[index].readable, cursor.File)
	}
	return nil
}

// CommittedCursor is the last position Commit made durable; shipping resumes from it after a restart.
func (l *LocalAuditLog) CommittedCursor() Cursor {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.committed
}

// ReadFrom returns up to maxEvents durable events after cursor, oldest file first, and the cursor after the last
// one. The zero Cursor starts at the oldest file. Only a log opened with Shipping supports it.
func (l *LocalAuditLog) ReadFrom(ctx context.Context, cursor Cursor, maxEvents int) ([]AuditEvent, Cursor, error) {
	if !l.config.Shipping {
		return nil, Cursor{}, errNotShipping
	}
	if maxEvents < 1 {
		return nil, Cursor{}, fmt.Errorf("observability: read local audit: maxEvents %d must be at least 1", maxEvents)
	}
	if l.isClosed() {
		return nil, Cursor{}, ErrLocalAuditClosed
	}
	l.mu.Lock()
	files := slices.Clone(l.files)
	l.mu.Unlock()
	index := 0
	if cursor.File != "" {
		index = slices.IndexFunc(files, func(file auditFile) bool { return file.name == cursor.File })
		if index < 0 {
			return nil, Cursor{}, fmt.Errorf("observability: read local audit: cursor file %q no longer exists", cursor.File)
		}
	} else if cursor.Offset != 0 {
		return nil, Cursor{}, fmt.Errorf("observability: read local audit: cursor offset %d without a file", cursor.Offset)
	}
	var events []AuditEvent
	for index < len(files) && len(events) < maxEvents {
		if err := ctx.Err(); err != nil {
			return nil, Cursor{}, err
		}
		file := files[index]
		cursor.File = file.name
		if cursor.Offset > file.readable {
			return nil, Cursor{}, fmt.Errorf("observability: read local audit: cursor offset %d is beyond the %d durable bytes of %s", cursor.Offset, file.readable, file.name)
		}
		read, next, err := readAuditLines(l.fs, filepath.Join(l.config.Dir, file.name), cursor.Offset, file.readable, maxEvents-len(events))
		if err != nil {
			return nil, Cursor{}, err
		}
		events = append(events, read...)
		cursor.Offset = next
		if len(events) >= maxEvents || file.active || index+1 == len(files) {
			break
		}
		index++
		cursor.Offset = 0
	}
	return events, cursor, nil
}

// Commit durably records that everything before cursor has been shipped; it never moves backwards. Retention
// and maxTotalSize may delete a file only once the committed cursor is in a later file.
func (l *LocalAuditLog) Commit(ctx context.Context, cursor Cursor) error {
	if !l.config.Shipping {
		return errNotShipping
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if l.isClosed() {
		return ErrLocalAuditClosed
	}
	l.commitMu.Lock()
	defer l.commitMu.Unlock()
	advance, err := l.checkCommit(cursor)
	if err != nil || !advance {
		return err
	}
	if err := writeCursorFile(l.fs, l.config.Dir, cursor); err != nil {
		return err
	}
	l.mu.Lock()
	l.committed = cursor
	l.mu.Unlock()
	return nil
}

func (l *LocalAuditLog) checkCommit(cursor Cursor) (bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if cursor == l.committed {
		return false, nil
	}
	if err := l.checkCursorLocked(cursor); err != nil {
		return false, fmt.Errorf("observability: commit local audit cursor: %w", err)
	}
	index, committed := l.indexLocked(cursor.File), l.indexLocked(l.committed.File)
	if index < committed || (index == committed && cursor.Offset < l.committed.Offset) {
		return false, fmt.Errorf("observability: commit local audit cursor: %+v is before the committed %+v", cursor, l.committed)
	}
	return true, nil
}
