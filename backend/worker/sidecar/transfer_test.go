package sidecar

import (
	"archive/tar"
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/klauspost/compress/zstd"
)

// bucket keeps what is put and serves it back, as an object store would
// through presigned URLs.
type bucket struct {
	mu      sync.Mutex
	objects map[string][]byte
}

func (b *bucket) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	defer b.mu.Unlock()
	switch r.Method {
	case http.MethodPut:
		raw, _ := io.ReadAll(r.Body)
		b.objects[r.URL.Path] = raw
	case http.MethodGet:
		raw, ok := b.objects[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(raw)
	}
}

func TestAVolumeComesBackAsItWent(t *testing.T) {
	b := &bucket{objects: map[string][]byte{}}
	server := httptest.NewServer(b)
	defer server.Close()
	where := func(_ context.Context, object string) (string, error) { return server.URL + "/t/" + object, nil }

	from := t.TempDir()
	write := func(name, body string, mode os.FileMode) {
		path := filepath.Join(from, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), mode); err != nil {
			t.Fatal(err)
		}
	}
	write("notes.txt", "hello", 0o644)
	write("project/run.sh", "#!/bin/sh\necho hi\n", 0o755)
	write("big.bin", strings.Repeat("x", PartSize+1024), 0o600)
	if err := os.Symlink("project/run.sh", filepath.Join(from, "run")); err != nil {
		t.Fatal(err)
	}
	if err := TransferOut(context.Background(), from, where, server.Client()); err != nil {
		t.Fatal(err)
	}
	if _, ok := b.objects["/t/manifest"]; !ok {
		t.Fatal("no manifest")
	}

	to := t.TempDir()
	if err := TransferIn(context.Background(), to, where, server.Client()); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"notes.txt": "hello", "project/run.sh": "#!/bin/sh\necho hi\n"} {
		got, err := os.ReadFile(filepath.Join(to, name))
		if err != nil || string(got) != want {
			t.Errorf("%s: %q %v", name, got, err)
		}
	}
	if info, err := os.Stat(filepath.Join(to, "project/run.sh")); err != nil || info.Mode().Perm() != 0o755 {
		t.Errorf("mode: %v %v", info, err)
	}
	if info, err := os.Stat(filepath.Join(to, "big.bin")); err != nil || info.Size() != PartSize+1024 {
		t.Errorf("big: %v %v", info, err)
	}
	if link, err := os.Readlink(filepath.Join(to, "run")); err != nil || link != "project/run.sh" {
		t.Errorf("link: %q %v", link, err)
	}

	// Without its manifest, an archive is not read as whole.
	delete(b.objects, "/t/manifest")
	if err := TransferIn(context.Background(), t.TempDir(), where, server.Client()); err == nil {
		t.Error("an archive without its manifest was read")
	}
}

func TestAnArchiveWritesNothingOutsideItsVolume(t *testing.T) {
	var raw bytes.Buffer
	z, _ := zstd.NewWriter(&raw)
	w := tar.NewWriter(z)
	_ = w.WriteHeader(&tar.Header{Name: "escape", Typeflag: tar.TypeSymlink, Linkname: "/tmp", Mode: 0o777})
	_ = w.WriteHeader(&tar.Header{Name: "escape/owned", Typeflag: tar.TypeReg, Size: 2, Mode: 0o644})
	_, _ = w.Write([]byte("no"))
	_ = w.WriteHeader(&tar.Header{Name: "../up", Typeflag: tar.TypeReg, Size: 2, Mode: 0o644})
	_, _ = w.Write([]byte("no"))
	_ = w.Close()
	_ = z.Close()
	dir := t.TempDir()
	if err := unpack(&raw, dir); err == nil {
		t.Error("an archive wrote outside the volume")
	}
	if _, err := os.Stat("/tmp/owned"); err == nil {
		t.Fatal("wrote /tmp/owned")
	}
}
