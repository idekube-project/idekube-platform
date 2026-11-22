package sidecar

import (
	"os"
	"path/filepath"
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
