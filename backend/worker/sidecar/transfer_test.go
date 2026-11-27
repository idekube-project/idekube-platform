package sidecar

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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
	write := func(name string, body []byte, mode os.FileMode) {
		path := filepath.Join(from, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, body, mode); err != nil {
			t.Fatal(err)
		}
	}
	// Incompressible payload split across multiple parts exercises part chunking and reassembly.
	const testPartSize = 4 << 10
	big := make([]byte, testPartSize*3+512)
	rng := rand.New(rand.NewPCG(1, 2))
	for i := range big {
		big[i] = byte(rng.Uint32())
	}
	write("notes.txt", []byte("hello"), 0o644)
	write("project/run.sh", []byte("#!/bin/sh\necho hi\n"), 0o755)
	write("big.bin", big, 0o600)
	if err := os.Symlink("project/run.sh", filepath.Join(from, "run")); err != nil {
		t.Fatal(err)
	}
	if err := transferOut(context.Background(), from, where, server.Client(), testPartSize); err != nil {
		t.Fatal(err)
	}
	rawManifest, ok := b.objects["/t/manifest"]
	if !ok {
		t.Fatal("no manifest")
	}
	var manifest Manifest
	if err := json.Unmarshal(rawManifest, &manifest); err != nil {
		t.Fatal(err)
	}
	if manifest.Parts < 2 {
		t.Fatalf("parts = %d, want >= 2 to exercise multi-part transfer", manifest.Parts)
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
	if gotBig, err := os.ReadFile(filepath.Join(to, "big.bin")); err != nil || !bytes.Equal(gotBig, big) {
		t.Errorf("big.bin mismatch: err=%v len=%d", err, len(gotBig))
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

func TestUnpackEnforcesByteAndEntryLimits(t *testing.T) {
	makeArchive := func(files int, size int) *bytes.Buffer {
		var raw bytes.Buffer
		z, _ := zstd.NewWriter(&raw)
		w := tar.NewWriter(z)
		body := bytes.Repeat([]byte("A"), size)
		for i := range files {
			_ = w.WriteHeader(&tar.Header{
				Name:     filepath.Join("dir", string(rune('a'+i%26))+string(rune('0'+i/26))+".bin"),
				Typeflag: tar.TypeReg,
				Size:     int64(len(body)),
				Mode:     0o644,
			})
			_, _ = w.Write(body)
		}
		_ = w.Close()
		_ = z.Close()
		return &raw
	}

	// Byte cap exceeded (archive bomb protection).
	if err := unpackLimited(makeArchive(2, 1024), t.TempDir(), 1500, 100); err == nil {
		t.Fatal("unpackLimited accepted archive exceeding byte limit")
	}
	// Entry count cap exceeded.
	if err := unpackLimited(makeArchive(5, 16), t.TempDir(), 10<<20, 3); err == nil {
		t.Fatal("unpackLimited accepted archive exceeding entry limit")
	}
	// Within both limits succeeds.
	if err := unpackLimited(makeArchive(2, 512), t.TempDir(), 2048, 10); err != nil {
		t.Fatalf("unpackLimited rejected valid archive: %v", err)
	}
}
