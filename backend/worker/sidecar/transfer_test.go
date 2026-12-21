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

func TestUnpackReplacesLinksAndRetriesReadOnlyFiles(t *testing.T) {
	var raw bytes.Buffer
	z, err := zstd.NewWriter(&raw)
	if err != nil {
		t.Fatal(err)
	}
	w := tar.NewWriter(z)
	for _, h := range []*tar.Header{
		{Name: "objects/", Typeflag: tar.TypeDir, Mode: 0o555},
		{Name: "objects/data", Typeflag: tar.TypeReg, Size: 2, Mode: 0o444},
		{Name: "alias", Typeflag: tar.TypeSymlink, Linkname: "original"},
		{Name: "alias", Typeflag: tar.TypeReg, Size: 2, Mode: 0o444},
	} {
		if err := w.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Size > 0 {
			if _, err := w.Write([]byte("ok")); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(dir, "objects"), 0o755) })
	if err := os.WriteFile(filepath.Join(dir, "original"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := unpack(bytes.NewReader(raw.Bytes()), dir); err != nil {
			t.Fatal(err)
		}
		for name, mode := range map[string]os.FileMode{"objects": 0o555, "objects/data": 0o444, "alias": 0o444} {
			if info, err := os.Lstat(filepath.Join(dir, name)); err != nil || info.Mode().Perm() != mode {
				t.Fatalf("%s: %v, %v", name, info, err)
			}
		}
		if data, err := os.ReadFile(filepath.Join(dir, "original")); err != nil || string(data) != "keep" {
			t.Fatalf("link was followed: %q, %v", data, err)
		}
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

func TestTransferInRejectsEmptyTruncatedAndMismatchedArchives(t *testing.T) {
	b := &bucket{objects: map[string][]byte{}}
	server := httptest.NewServer(b)
	defer server.Close()
	where := func(_ context.Context, object string) (string, error) { return server.URL + "/t/" + object, nil }

	// Seed a valid multi-part archive first with incompressible data so it spans >= 2 parts.
	from := t.TempDir()
	payload := make([]byte, 2048)
	rng := rand.New(rand.NewPCG(7, 11))
	for i := range payload {
		payload[i] = byte(rng.Uint32())
	}
	if err := os.WriteFile(filepath.Join(from, "hello.bin"), payload, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := transferOut(t.Context(), from, where, server.Client(), 512); err != nil {
		t.Fatal(err)
	}
	var validManifest Manifest
	if err := json.Unmarshal(b.objects["/t/manifest"], &validManifest); err != nil {
		t.Fatal(err)
	}
	if validManifest.Parts < 2 {
		t.Fatalf("expected >= 2 parts, got %d", validManifest.Parts)
	}

	// 1. Empty manifest `{}` (Parts=0, Bytes=0) must fail closed.
	b.mu.Lock()
	origManifest := b.objects["/t/manifest"]
	b.objects["/t/manifest"] = []byte(`{}`)
	b.mu.Unlock()
	if err := TransferIn(t.Context(), t.TempDir(), where, server.Client()); err == nil {
		t.Fatal("TransferIn accepted empty {} manifest")
	}

	// 2. Positive Parts with zero Bytes must fail closed.
	b.mu.Lock()
	b.objects["/t/manifest"] = []byte(`{"parts":1,"bytes":0}`)
	b.mu.Unlock()
	if err := TransferIn(t.Context(), t.TempDir(), where, server.Client()); err == nil {
		t.Fatal("TransferIn accepted manifest with bytes=0")
	}

	// 3. Manifest declares more bytes than parts provide (truncated part).
	badBytesManifest, _ := json.Marshal(Manifest{Parts: validManifest.Parts, Bytes: validManifest.Bytes + 10})
	b.mu.Lock()
	b.objects["/t/manifest"] = badBytesManifest
	b.mu.Unlock()
	if err := TransferIn(t.Context(), t.TempDir(), where, server.Client()); err == nil {
		t.Fatal("TransferIn accepted archive shorter than manifest.Bytes")
	}

	// 4. Manifest declares fewer bytes than parts provide (extra trailing bytes).
	shortBytesManifest, _ := json.Marshal(Manifest{Parts: validManifest.Parts, Bytes: validManifest.Bytes - 5})
	b.mu.Lock()
	b.objects["/t/manifest"] = shortBytesManifest
	b.mu.Unlock()
	if err := TransferIn(t.Context(), t.TempDir(), where, server.Client()); err == nil {
		t.Fatal("TransferIn accepted archive longer than manifest.Bytes")
	}

	// 5. Missing trailing part even if earlier bytes already contain tar EOF.
	b.mu.Lock()
	b.objects["/t/manifest"] = origManifest
	lastPartKey := "/t/" + partName(validManifest.Parts-1)
	savedLastPart := b.objects[lastPartKey]
	delete(b.objects, lastPartKey)
	b.mu.Unlock()
	if err := TransferIn(t.Context(), t.TempDir(), where, server.Client()); err == nil {
		t.Fatal("TransferIn accepted archive with missing trailing part")
	}

	// 6. Truncated zstd frame (cut mid-stream with matching manifest.Bytes) must
	// fail when draining zstd.Reader to EOF.
	var fullStream bytes.Buffer
	b.mu.Lock()
	b.objects[lastPartKey] = savedLastPart
	for i := range validManifest.Parts {
		fullStream.Write(b.objects["/t/"+partName(i)])
	}
	truncated := fullStream.Bytes()[:fullStream.Len()-3]
	truncManifest, _ := json.Marshal(Manifest{Parts: 1, Bytes: int64(len(truncated))})
	b.objects["/t/manifest"] = truncManifest
	b.objects["/t/part-00000"] = truncated
	b.mu.Unlock()
	if err := TransferIn(t.Context(), t.TempDir(), where, server.Client()); err == nil {
		t.Fatal("TransferIn accepted zstd-truncated archive")
	}

	// 7. Direct unpackLimited rejects truncated zstd stream even after tar entries read.
	if err := unpackLimited(bytes.NewReader(truncated), t.TempDir(), defaultMaxUnpackBytes, defaultMaxUnpackEntries); err == nil {
		t.Fatal("unpackLimited accepted truncated zstd stream")
	}
}
