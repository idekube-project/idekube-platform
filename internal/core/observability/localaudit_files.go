package observability

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	auditDirPerm       fs.FileMode = 0o700
	auditFilePerm      fs.FileMode = 0o600
	auditFilePrefix                = "audit-"
	auditFileExt                   = ".jsonl"
	auditStartLayout               = "20060102T150405.000000000Z"
	cursorFileName                 = ".cursor"
	cursorTempFileName             = ".cursor.tmp"
	probeFilePrefix                = ".probe-"
)

type fileSystem interface {
	MkdirAll(path string, perm fs.FileMode) error
	Stat(path string) (fs.FileInfo, error)
	Chmod(path string, perm fs.FileMode) error
	OpenFile(path string, flag int, perm fs.FileMode) (fileHandle, error)
	ReadDir(path string) ([]fs.DirEntry, error)
	Remove(path string) error
	Rename(oldPath, newPath string) error
	SyncDir(path string) error
}

type fileHandle interface {
	io.Reader
	io.Writer
	io.Seeker
	Truncate(size int64) error
	Sync() error
	Close() error
}

type osFileSystem struct{}

func (osFileSystem) MkdirAll(path string, perm fs.FileMode) error { return os.MkdirAll(path, perm) }
func (osFileSystem) Stat(path string) (fs.FileInfo, error)        { return os.Stat(path) }
func (osFileSystem) Chmod(path string, perm fs.FileMode) error    { return os.Chmod(path, perm) }
func (osFileSystem) ReadDir(path string) ([]fs.DirEntry, error)   { return os.ReadDir(path) }
func (osFileSystem) Remove(path string) error                     { return os.Remove(path) }
func (osFileSystem) Rename(oldPath, newPath string) error         { return os.Rename(oldPath, newPath) }

func (osFileSystem) OpenFile(path string, flag int, perm fs.FileMode) (fileHandle, error) {
	file, err := os.OpenFile(path, flag, perm)
	if err != nil {
		return nil, err
	}
	return file, nil
}

func (osFileSystem) SyncDir(path string) error {
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	return errors.Join(dir.Sync(), dir.Close())
}

// auditFile is one local audit file. size counts every byte written; readable counts only bytes known to be durable.
type auditFile struct {
	name     string
	start    time.Time
	modified time.Time
	size     int64
	readable int64
	active   bool
}

// auditFileOwner is the <component>-<instance> part of a file name: the process that writes the file.
func auditFileOwner(component, instance string) string {
	return component + "-" + instance
}

func auditFileName(component, instance string, start time.Time) string {
	return auditFilePrefix + auditFileOwner(component, instance) + "-" + start.UTC().Format(auditStartLayout) + auditFileExt
}

// splitAuditFileName reads the owner and the start time of audit-<owner>-<start>.jsonl; the start is the last
// dash-separated segment, since instance names may contain dashes.
func splitAuditFileName(name string) (owner string, start time.Time, ok bool) {
	rest, ok := strings.CutPrefix(name, auditFilePrefix)
	if !ok {
		return "", time.Time{}, false
	}
	rest, ok = strings.CutSuffix(rest, auditFileExt)
	if !ok {
		return "", time.Time{}, false
	}
	dash := strings.LastIndexByte(rest, '-')
	if dash <= 0 {
		return "", time.Time{}, false
	}
	start, err := time.Parse(auditStartLayout, rest[dash+1:])
	if err != nil {
		return "", time.Time{}, false
	}
	return rest[:dash], start, true
}

// prepareAuditDir creates the directory 0700 or tightens an existing one to 0700, refusing a directory it cannot tighten.
func prepareAuditDir(fsys fileSystem, dir string) error {
	info, err := fsys.Stat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		if err := fsys.MkdirAll(dir, auditDirPerm); err != nil {
			return fmt.Errorf("observability: create local audit dir: %w", err)
		}
		info, err = fsys.Stat(dir)
	}
	if err != nil {
		return fmt.Errorf("observability: local audit dir: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("observability: local audit dir %s is not a directory", dir)
	}
	if info.Mode().Perm()&^auditDirPerm == 0 {
		return nil
	}
	if err := fsys.Chmod(dir, auditDirPerm); err != nil {
		return fmt.Errorf("observability: local audit dir %s has mode %04o and cannot be restricted to %04o: %w", dir, info.Mode().Perm(), auditDirPerm, err)
	}
	return nil
}

// listAuditFiles returns the local audit files in dir by owner, each list sorted by start.
func listAuditFiles(fsys fileSystem, dir string) (map[string][]auditFile, error) {
	entries, err := fsys.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("observability: list local audit dir: %w", err)
	}
	owners := map[string][]auditFile{}
	for _, entry := range entries {
		if !entry.Type().IsRegular() {
			continue
		}
		owner, start, ok := splitAuditFileName(entry.Name())
		if !ok {
			continue
		}
		info, err := entry.Info()
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("observability: stat local audit file %s: %w", entry.Name(), err)
		}
		owners[owner] = append(owners[owner], auditFile{name: entry.Name(), start: start, modified: info.ModTime(), size: info.Size(), readable: info.Size()})
	}
	for _, files := range owners {
		sortAuditFiles(files)
	}
	return owners, nil
}

// ownFiles are the files the process manages: with shipping every file of its component, since the gateway takes over
// what an earlier instance left unshipped; otherwise only its own, so replicas sharing the directory never delete or
// count each other's files.
func ownFiles(owners map[string][]auditFile, config LocalAuditLogConfig) []auditFile {
	if !config.Shipping {
		return owners[auditFileOwner(config.Component, config.Instance)]
	}
	var files []auditFile
	for owner, list := range owners {
		if strings.HasPrefix(owner, config.Component+"-") {
			files = append(files, list...)
		}
	}
	sortAuditFiles(files)
	return files
}

func sortAuditFiles(files []auditFile) {
	slices.SortFunc(files, func(a, b auditFile) int {
		if c := a.start.Compare(b.start); c != 0 {
			return c
		}
		return strings.Compare(a.name, b.name)
	})
}

func readCursorFile(fsys fileSystem, dir string) (Cursor, error) {
	file, err := fsys.OpenFile(filepath.Join(dir, cursorFileName), os.O_RDONLY, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return Cursor{}, nil
	}
	if err != nil {
		return Cursor{}, fmt.Errorf("observability: open local audit cursor: %w", err)
	}
	raw, err := io.ReadAll(file)
	if err = errors.Join(err, file.Close()); err != nil {
		return Cursor{}, fmt.Errorf("observability: read local audit cursor: %w", err)
	}
	var cursor Cursor
	if err := json.Unmarshal(raw, &cursor); err != nil {
		return Cursor{}, fmt.Errorf("observability: parse local audit cursor: %w", err)
	}
	return cursor, nil
}

func writeCursorFile(fsys fileSystem, dir string, cursor Cursor) error {
	raw, err := json.Marshal(cursor)
	if err != nil {
		return fmt.Errorf("observability: encode local audit cursor: %w", err)
	}
	tempPath := filepath.Join(dir, cursorTempFileName)
	file, err := fsys.OpenFile(tempPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, auditFilePerm)
	if err != nil {
		return fmt.Errorf("observability: write local audit cursor: %w", err)
	}
	_, err = file.Write(raw)
	if err = errors.Join(err, file.Sync(), file.Close()); err != nil {
		return fmt.Errorf("observability: write local audit cursor: %w", err)
	}
	if err := fsys.Rename(tempPath, filepath.Join(dir, cursorFileName)); err != nil {
		return fmt.Errorf("observability: replace local audit cursor: %w", err)
	}
	if err := fsys.SyncDir(dir); err != nil {
		return fmt.Errorf("observability: sync local audit dir: %w", err)
	}
	return nil
}

// readAuditLines decodes up to maxEvents complete lines in [offset, limit) and returns the offset after the last one;
// a trailing partial line is left unread.
func readAuditLines(fsys fileSystem, path string, offset, limit int64, maxEvents int) (events []AuditEvent, next int64, err error) {
	file, err := fsys.OpenFile(path, os.O_RDONLY, 0)
	if err != nil {
		return nil, 0, fmt.Errorf("observability: open local audit file: %w", err)
	}
	defer func() {
		if closeErr := file.Close(); closeErr != nil && err == nil {
			err = fmt.Errorf("observability: close local audit file: %w", closeErr)
		}
	}()
	if _, err := file.Seek(offset, io.SeekStart); err != nil {
		return nil, 0, fmt.Errorf("observability: seek local audit file: %w", err)
	}
	reader := bufio.NewReader(io.LimitReader(file, limit-offset))
	next = offset
	for len(events) < maxEvents {
		line, err := reader.ReadBytes('\n')
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, 0, fmt.Errorf("observability: read local audit file %s: %w", filepath.Base(path), err)
		}
		var event AuditEvent
		if err := json.Unmarshal(line, &event); err != nil {
			return nil, 0, fmt.Errorf("observability: decode local audit file %s at offset %d: %w", filepath.Base(path), next, err)
		}
		events = append(events, event)
		next += int64(len(line))
	}
	return events, next, nil
}
