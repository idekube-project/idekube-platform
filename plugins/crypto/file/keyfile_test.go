package file

import (
	"crypto/rand"
	"encoding/base64"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// AC-NFR-SEC-002: opening a non-regular key file must not block before validating its type.
func TestFIFOKeyFileDoesNotBlock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "keys")
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, err := loadKeyFile(path); done <- err }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("accepted FIFO key file")
		}
	case <-time.After(time.Second):
		writer, err := os.OpenFile(path, os.O_WRONLY|syscall.O_NONBLOCK, 0)
		if err != nil {
			t.Fatal(err)
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		t.Fatalf("key file validation blocked opening a FIFO until a writer opened it: %v", <-done)
	}
}

func randomKey(t *testing.T, size int) string {
	t.Helper()
	key := make([]byte, size)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(key)
}

func writeKeyFile(t *testing.T, dir, content string, perm os.FileMode) string {
	t.Helper()
	path := filepath.Join(dir, "keys")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, perm); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestParseKeyFileAcceptsVersionedKeys(t *testing.T) {
	content := "# KEKs for envelope encryption\n\n3:" + randomKey(t, kekSize) + "\r\n  1:" + randomKey(t, kekSize) + "  \n# trailing comment"
	keys, err := parseKeyFile("/keys", []byte(content))
	if err != nil {
		t.Fatalf("parseKeyFile() error = %v", err)
	}
	if !slices.Equal(keys.versions, []uint64{1, 3}) || keys.current() != 3 {
		t.Fatalf("versions = %v, current = %d, want [1 3] and 3", keys.versions, keys.current())
	}
}

func TestParseKeyFileRejectsInvalidContent(t *testing.T) {
	key := randomKey(t, kekSize)
	for name, content := range map[string]string{
		"no keys":             "# only a comment\n\n",
		"missing separator":   key,
		"version zero":        "0:" + key,
		"leading zero":        "01:" + key,
		"negative version":    "-1:" + key,
		"version not numeric": "v1:" + key,
		"duplicate version":   "1:" + key + "\n2:" + randomKey(t, kekSize) + "\n1:" + randomKey(t, kekSize),
		"bad base64":          "1:" + strings.Replace(key, key[:4], "!!!!", 1),
		"unpadded base64":     "1:" + strings.TrimRight(key, "="),
		"short key":           "1:" + randomKey(t, 16),
		"long key":            "1:" + randomKey(t, 33),
		"key before version":  key + ":1",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := parseKeyFile("/keys", []byte(content))
			if err == nil {
				t.Fatal("parseKeyFile() accepted invalid content")
			}
			for line := range strings.SplitSeq(content, "\n") {
				_, encoded, _ := strings.Cut(line, ":")
				for _, secret := range []string{encoded, strings.Split(line, ":")[0]} {
					if len(secret) >= 16 && strings.Contains(err.Error(), secret) {
						t.Fatalf("error %q echoes key material", err)
					}
				}
			}
		})
	}
}

func TestLoadKeyFileRejectsGroupWriteAndOtherAccess(t *testing.T) {
	content := "1:" + randomKey(t, kekSize) + "\n"
	for _, perm := range []os.FileMode{0o600, 0o400, 0o440, 0o640} {
		if _, err := loadKeyFile(writeKeyFile(t, t.TempDir(), content, perm)); err != nil {
			t.Fatalf("loadKeyFile() with permissions %#o error = %v", perm, err)
		}
	}
	for _, perm := range []os.FileMode{0o644, 0o660, 0o604, 0o602, 0o601, 0o620, 0o610, 0o444} {
		if _, err := loadKeyFile(writeKeyFile(t, t.TempDir(), content, perm)); err == nil {
			t.Fatalf("loadKeyFile() accepted permissions %#o", perm)
		}
	}
}

func TestLoadKeyFileRejectsMissingAndNonRegularFiles(t *testing.T) {
	dir := t.TempDir()
	if _, err := loadKeyFile(filepath.Join(dir, "missing")); err == nil {
		t.Fatal("loadKeyFile() accepted a missing file")
	}
	if _, err := loadKeyFile(dir); err == nil {
		t.Fatal("loadKeyFile() accepted a directory")
	}
}
