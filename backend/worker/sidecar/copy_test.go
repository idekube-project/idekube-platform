package sidecar

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestACopyKeepsFilesLinksModesAndTimes(t *testing.T) {
	from, to := t.TempDir(), t.TempDir()
	// What the root of to is stays, as a volume's root another user owns would.
	if err := os.Chmod(to, 0o711); err != nil {
		t.Fatal(err)
	}
	when := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := os.MkdirAll(filepath.Join(from, "data", "nested"), 0o750); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(from, "data", "run.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho hi\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(script, when, when); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("data/run.sh", filepath.Join(from, "run")); err != nil {
		t.Fatal(err)
	}
	// Something already there is replaced, as when a copy runs again.
	if err := os.WriteFile(filepath.Join(to, "run"), []byte("stale"), 0o644); err != nil {
		t.Fatal(err)
	}

	for range 2 {
		if err := Copy(from, to); err != nil {
			t.Fatal(err)
		}
	}
	info, err := os.Stat(filepath.Join(to, "data", "run.sh"))
	if err != nil || info.Mode().Perm() != 0o755 || !info.ModTime().Equal(when) {
		t.Fatalf("copied script: %v, %v", info, err)
	}
	if link, err := os.Readlink(filepath.Join(to, "run")); err != nil || link != "data/run.sh" {
		t.Fatalf("link: %q, %v", link, err)
	}
	if root, err := os.Stat(to); err != nil || root.Mode().Perm() != 0o711 {
		t.Fatalf("root: %v, %v", root, err)
	}
	if dir, err := os.Stat(filepath.Join(to, "data", "nested")); err != nil || dir.Mode().Perm() != 0o750 {
		t.Fatalf("directory: %v, %v", dir, err)
	}
}

func TestCopyHandlesReadOnlyDirsAndConfinesSymlinksAndFIFOs(t *testing.T) {
	from, to, outside := t.TempDir(), t.TempDir(), t.TempDir()

	// Create nested read-only directories (0555) with read-only files (0444) inside.
	roDir := filepath.Join(from, "ro-parent")
	roNested := filepath.Join(roDir, "ro-child")
	if err := os.MkdirAll(roNested, 0o755); err != nil {
		t.Fatal(err)
	}
	roFile := filepath.Join(roNested, "immutable.txt")
	if err := os.WriteFile(roFile, []byte("locked\n"), 0o444); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(roNested, 0o555); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(roDir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = os.Chmod(roDir, 0o755)
		_ = os.Chmod(roNested, 0o755)
		_ = os.Chmod(filepath.Join(to, "ro-parent"), 0o755)
		_ = os.Chmod(filepath.Join(to, "ro-parent", "ro-child"), 0o755)
	})

	// Place a FIFO in source; Copy must skip it cleanly without hanging.
	if err := syscall.Mkfifo(filepath.Join(from, "pipe.fifo"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Place an outside victim and a pre-existing symlink in destination pointing to it,
	// while source has a regular file at the same relative path.
	victim := filepath.Join(outside, "victim.txt")
	if err := os.WriteFile(victim, []byte("precious"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(from, "replace.txt"), []byte("new-content"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, filepath.Join(to, "replace.txt")); err != nil {
		t.Fatal(err)
	}

	// Run Copy twice to verify both initial copy and idempotent retry over 0555/0444 work.
	for i := range 2 {
		if err := Copy(from, to); err != nil {
			t.Fatalf("Copy run %d failed: %v", i+1, err)
		}
	}

	// Verify read-only files and modes were preserved in destination.
	got, err := os.ReadFile(filepath.Join(to, "ro-parent", "ro-child", "immutable.txt"))
	if err != nil || string(got) != "locked\n" {
		t.Fatalf("ro file = (%q, %v)", got, err)
	}
	if info, err := os.Stat(filepath.Join(to, "ro-parent")); err != nil || info.Mode().Perm() != 0o555 {
		t.Fatalf("ro-parent mode = %v, err = %v", info, err)
	}
	if info, err := os.Stat(filepath.Join(to, "ro-parent", "ro-child")); err != nil || info.Mode().Perm() != 0o555 {
		t.Fatalf("ro-child mode = %v, err = %v", info, err)
	}
	if _, err := os.Lstat(filepath.Join(to, "pipe.fifo")); !os.IsNotExist(err) {
		t.Fatalf("FIFO should not be copied: %v", err)
	}
	if v, _ := os.ReadFile(victim); string(v) != "precious" {
		t.Fatalf("Copy followed destination symlink and modified outside victim: %q", v)
	}
	if got, _ := os.ReadFile(filepath.Join(to, "replace.txt")); string(got) != "new-content" {
		t.Fatalf("replace.txt = %q, want new-content", got)
	}
}
