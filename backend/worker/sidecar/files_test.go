package sidecar

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

type served struct {
	*testing.T
	server *httptest.Server
	home   string
	tasks  string
}

func serve(t *testing.T) served {
	t.Helper()
	home, data, outside, tasks := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret"), []byte("not yours"), 0o600); err != nil {
		t.Fatal(err)
	}
	// A link that points out of the volume leads nowhere.
	if err := os.Symlink(outside, filepath.Join(home, "escape")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, "project", "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "project", "src", "main.py"), []byte("print('hi')\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	files := &Files{
		Mounts: []string{home, data}, Token: "t0ken", TasksDir: tasks,
		Tasks: func() []string { return []string{"build", "serve", "later"} },
	}
	mux := http.NewServeMux()
	files.Routes(API(mux, "test"), mux)
	server := httptest.NewServer(files.Guard(mux))
	t.Cleanup(server.Close)
	return served{T: t, server: server, home: home, tasks: tasks}
}

// reply is what came back, the body read and closed.
type reply struct {
	StatusCode int
	Header     http.Header
}

func (s served) do(method, path string, query url.Values, body io.Reader) (reply, []byte) {
	s.Helper()
	request, err := http.NewRequestWithContext(s.Context(), method, s.server.URL+Prefix+path+"?"+query.Encode(), body)
	if err != nil {
		s.Fatal(err)
	}
	request.Header.Set(AccessHeader, "t0ken")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		s.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	raw, _ := io.ReadAll(response.Body)
	return reply{StatusCode: response.StatusCode, Header: response.Header}, raw
}

func at(p string) url.Values { return url.Values{"path": {p}} }

func TestOnlyWhatComesThroughTheGatewayIsServed(t *testing.T) {
	s := serve(t)
	request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, s.server.URL+Prefix+"/api/files?path="+s.home, nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(response.Body)
	_ = response.Body.Close()
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("got %d", response.StatusCode)
	}
	if strings.Contains(string(raw), "gateway") || !strings.Contains(string(raw), "access denied") {
		t.Fatalf("unexpected forbidden body: %q", string(raw))
	}
}

func TestRefusedSanitizesFilesystemErrors(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{os.ErrNotExist, "no such file or folder"},
		{os.ErrPermission, "permission denied"},
		{syscall.EROFS, "the volume is mounted read-only"},
		{syscall.EISDIR, "target is a folder"},
		{syscall.ENOTEMPTY, "folder is not empty"},
		{syscall.ENOSPC, "not enough disk space"},
		{errors.New("openat2 /var/lib/kubelet/secret: invalid argument"), "file operation failed"},
	}
	for _, tc := range cases {
		got := refused(tc.err).Error()
		if got != tc.want {
			t.Errorf("refused(%v) = %q, want %q", tc.err, got, tc.want)
		}
	}
}

func TestFilesAreListedWithinTheVolumes(t *testing.T) {
	s := serve(t)
	response, raw := s.do(http.MethodGet, "/api/files", nil, nil)
	var top Listing
	_ = json.Unmarshal(raw, &top)
	if response.StatusCode != http.StatusOK || len(top.Entries) != 2 || top.Entries[0].Path != s.home {
		t.Fatalf("got %d %s", response.StatusCode, raw)
	}
	_, raw = s.do(http.MethodGet, "/api/files", at(s.home), nil)
	var home Listing
	_ = json.Unmarshal(raw, &home)
	if home.Parent != "/" || len(home.Entries) != 2 || home.Entries[0].Name != "project" {
		t.Fatalf("got %s", raw)
	}
	for _, path := range []string{"/etc", s.home + "/../" + filepath.Base(s.home) + "x", s.home + "/escape", s.home + "/escape/secret"} {
		if response, raw := s.do(http.MethodGet, "/api/files", at(path), nil); response.StatusCode == http.StatusOK {
			t.Errorf("%s was listed: %s", path, raw)
		}
		if response, raw := s.do(http.MethodGet, "/api/files/content", at(path), nil); response.StatusCode == http.StatusOK {
			t.Errorf("%s was read: %s", path, raw)
		}
	}
}

func TestFilesGoUpAndDownWhole(t *testing.T) {
	s := serve(t)
	target := s.home + "/project/notes.md"
	if response, raw := s.do(http.MethodPut, "/api/files/content", at(target), strings.NewReader("# Notes\n")); response.StatusCode != http.StatusNoContent {
		t.Fatalf("got %d %s", response.StatusCode, raw)
	}
	if response, _ := s.do(http.MethodPut, "/api/files/content", at(target), strings.NewReader("again")); response.StatusCode != http.StatusConflict {
		t.Errorf("an existing file was replaced without asking: %d", response.StatusCode)
	}
	again := at(target)
	again.Set("overwrite", "true")
	if response, _ := s.do(http.MethodPut, "/api/files/content", again, strings.NewReader("# Again\n")); response.StatusCode != http.StatusNoContent {
		t.Errorf("got %d", response.StatusCode)
	}
	response, raw := s.do(http.MethodGet, "/api/files/content", at(target), nil)
	if string(raw) != "# Again\n" || !strings.Contains(response.Header.Get("Content-Disposition"), "notes.md") {
		t.Errorf("got %q, %v", raw, response.Header)
	}
	entries, _ := os.ReadDir(filepath.Join(s.home, "project"))
	if len(entries) != 2 {
		t.Errorf("an upload left something behind: %v", entries)
	}

	// A folder comes down as a zip archive.
	response, raw = s.do(http.MethodGet, "/api/files/content", at(s.home+"/project"), nil)
	archive, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil || response.Header.Get("Content-Type") != "application/zip" {
		t.Fatalf("got %v, %v", response.Header, err)
	}
	var names []string
	for _, f := range archive.File {
		names = append(names, f.Name)
	}
	if strings.Join(names, ",") != "notes.md,src/main.py" {
		t.Errorf("got %v", names)
	}
}

func TestFoldersAreMadeAndRemoved(t *testing.T) {
	s := serve(t)
	if response, raw := s.do(http.MethodPost, "/api/folders", at(s.home+"/new"), nil); response.StatusCode != http.StatusNoContent {
		t.Fatalf("got %d %s", response.StatusCode, raw)
	}
	if response, _ := s.do(http.MethodPost, "/api/folders", at(s.home+"/new"), nil); response.StatusCode != http.StatusConflict {
		t.Errorf("got %d", response.StatusCode)
	}
	if response, _ := s.do(http.MethodDelete, "/api/files", at(s.home+"/project"), nil); response.StatusCode != http.StatusNoContent {
		t.Errorf("got %d", response.StatusCode)
	}
	if response, _ := s.do(http.MethodDelete, "/api/files", at(s.home), nil); response.StatusCode != http.StatusBadRequest {
		t.Errorf("a volume itself was deleted: %d", response.StatusCode)
	}
	if _, err := os.Stat(filepath.Join(s.home, "project")); !os.IsNotExist(err) {
		t.Errorf("still there: %v", err)
	}
}

func TestTasksReportTheirState(t *testing.T) {
	s := serve(t)
	write := func(name, content string) {
		if err := os.WriteFile(filepath.Join(s.tasks, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("build.log", "compiled\n")
	write("build.exit", "0\n")
	write("serve.log", strings.Repeat("x", logTail+10)+"listening\n")
	_, raw := s.do(http.MethodGet, "/api/tasks", nil, nil)
	var tasks []TaskState
	if err := json.Unmarshal(raw, &tasks); err != nil {
		t.Fatal(err)
	}
	if len(tasks) != 3 || tasks[0].State != "succeeded" || *tasks[0].ExitCode != 0 || tasks[0].Log != "compiled\n" {
		t.Errorf("build: %+v", tasks[0])
	}
	if tasks[1].State != "running" || len(tasks[1].Log) != logTail || !strings.HasSuffix(tasks[1].Log, "listening\n") {
		t.Errorf("serve: %s %d", tasks[1].State, len(tasks[1].Log))
	}
	if tasks[2].State != "pending" {
		t.Errorf("later: %+v", tasks[2])
	}

	write("serve.log.1", "rotated\n")
	resp, raw := s.do(http.MethodGet, "/api/tasks/serve/log", nil, nil)
	var full TaskLog
	if err := json.Unmarshal(raw, &full); err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK || full.State != "running" || !strings.HasPrefix(full.Log, "rotated\n") || !strings.HasSuffix(full.Log, "listening\n") || full.Truncated {
		t.Errorf("full log: status=%d state=%s len=%d truncated=%v", resp.StatusCode, full.State, len(full.Log), full.Truncated)
	}
	tailQuery := url.Values{"tail_bytes": {"10"}}
	_, raw = s.do(http.MethodGet, "/api/tasks/serve/log", tailQuery, nil)
	var tailed TaskLog
	if err := json.Unmarshal(raw, &tailed); err != nil {
		t.Fatal(err)
	}
	if tailed.Log != "listening\n" || !tailed.Truncated {
		t.Errorf("tailed log: %+v", tailed)
	}
	if missing, _ := s.do(http.MethodGet, "/api/tasks/unknown/log", nil, nil); missing.StatusCode != http.StatusNotFound {
		t.Errorf("unknown task: got %d", missing.StatusCode)
	}
}

func TestConcurrentZipDownloadsAreBounded(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, "dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "dir", "a.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	files := &Files{Mounts: []string{home}, Token: "t0ken"}
	for range maxConcurrentZips {
		if !files.acquireZip(t.Context()) {
			t.Fatal("failed to acquire initial zip slot")
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	req := httptest.NewRequestWithContext(ctx, http.MethodGet, Prefix+"/api/files/content?path="+url.QueryEscape(home+"/dir"), nil)
	rec := httptest.NewRecorder()
	files.download(rec, req)
	if rec.Code != http.StatusRequestTimeout {
		t.Fatalf("got %d, want %d when zip slots are full", rec.Code, http.StatusRequestTimeout)
	}
	for range maxConcurrentZips {
		<-files.zipSem
	}
	req = httptest.NewRequestWithContext(t.Context(), http.MethodGet, Prefix+"/api/files/content?path="+url.QueryEscape(home+"/dir"), nil)
	rec = httptest.NewRecorder()
	files.download(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("got %d after releasing zip slots", rec.Code)
	}
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("connection reset") }

func TestFailedUploadCleansUpPartialFile(t *testing.T) {
	home := t.TempDir()
	project := filepath.Join(home, "project")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	files := &Files{Mounts: []string{home}, Token: "t0ken"}
	target := home + "/project/broken.bin"

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPut, Prefix+"/api/files/content?"+at(target).Encode(), failingReader{})
	rec := httptest.NewRecorder()
	files.upload(rec, req)
	if rec.Code == http.StatusNoContent {
		t.Fatal("broken upload succeeded")
	}

	// Also verify context cancellation cleans up partial files even if body returns EOF.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	canceledReq := httptest.NewRequestWithContext(ctx, http.MethodPut, Prefix+"/api/files/content?"+at(target).Encode(), strings.NewReader("partial"))
	canceledRec := httptest.NewRecorder()
	files.upload(canceledRec, canceledReq)
	if canceledRec.Code == http.StatusNoContent {
		t.Fatal("canceled upload succeeded")
	}

	entries, err := os.ReadDir(project)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".upload-") || e.Name() == "broken.bin" {
			t.Errorf("leftover file after failed upload: %s", e.Name())
		}
	}
}

func TestIsolatedVolumeMountsAndSymlinkTaskLogRejection(t *testing.T) {
	diskHome, diskData, outside, tasks := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	secretPath := filepath.Join(outside, "passwd")
	if err := os.WriteFile(secretPath, []byte("root:x:0:0:secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(diskHome, "hello.txt"), []byte("isolated-ok"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(diskHome, "escape")); err != nil {
		t.Fatal(err)
	}
	files := &Files{
		VolumeMounts: []Mount{
			{Path: "/home/idekube", Disk: diskHome},
			{Path: "/mnt/data", Disk: diskData},
		},
		Token:    "t0ken",
		TasksDir: tasks,
		Tasks:    func() []string { return []string{"sym1", "sym2", "big"} },
	}
	mux := http.NewServeMux()
	files.Routes(API(mux, "test"), mux)
	server := httptest.NewServer(files.Guard(mux))
	t.Cleanup(server.Close)
	s := served{T: t, server: server, home: "/home/idekube", tasks: tasks}

	// Listing root shows virtual mount paths and NEVER leaks disk paths.
	resp, raw := s.do(http.MethodGet, "/api/files", nil, nil)
	if resp.StatusCode != http.StatusOK || strings.Contains(string(raw), diskHome) {
		t.Fatalf("root listing leaked disk path or failed: %d %s", resp.StatusCode, raw)
	}
	var top Listing
	_ = json.Unmarshal(raw, &top)
	if len(top.Entries) != 2 || top.Entries[0].Path != "/home/idekube" || top.Entries[1].Path != "/mnt/data" {
		t.Fatalf("unexpected virtual roots: %+v", top.Entries)
	}
	// Reading a file via virtual path resolves to isolated disk root.
	resp, raw = s.do(http.MethodGet, "/api/files/content", at("/home/idekube/hello.txt"), nil)
	if resp.StatusCode != http.StatusOK || string(raw) != "isolated-ok" {
		t.Fatalf("virtual file read: %d %q", resp.StatusCode, raw)
	}
	// Direct disk path and symlink escape are rejected.
	for _, bad := range []string{diskHome + "/hello.txt", "/home/idekube/escape/passwd"} {
		if r, _ := s.do(http.MethodGet, "/api/files/content", at(bad), nil); r.StatusCode == http.StatusOK {
			t.Fatalf("forbidden path %q was read", bad)
		}
	}

	// Symlinked .log.1 and .log inside TasksDir must be rejected without leaking secrets.
	if err := os.WriteFile(filepath.Join(tasks, "sym1.log"), []byte("normal\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secretPath, filepath.Join(tasks, "sym1.log.1")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secretPath, filepath.Join(tasks, "sym2.log")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"sym1", "sym2"} {
		r, body := s.do(http.MethodGet, "/api/tasks/"+name+"/log", nil, nil)
		if r.StatusCode != http.StatusForbidden {
			t.Fatalf("symlink taskLog %s status = %d, want 403 (body=%q)", name, r.StatusCode, body)
		}
		if strings.Contains(string(body), "secret") {
			t.Fatalf("symlink taskLog %s leaked secret content!", name)
		}
	}
	_, tasksRaw := s.do(http.MethodGet, "/api/tasks", nil, nil)
	if strings.Contains(string(tasksRaw), "secret") {
		t.Fatalf("/api/tasks leaked symlinked secret: %s", tasksRaw)
	}

	// Oversized regular log only reads tail_bytes cleanly without full-file OOM.
	bigData := strings.Repeat("a", maxLog+1024) + "END-MARKER\n"
	if err := os.WriteFile(filepath.Join(tasks, "big.log"), []byte(bigData), 0o644); err != nil {
		t.Fatal(err)
	}
	r, body := s.do(http.MethodGet, "/api/tasks/big/log", url.Values{"tail_bytes": {"11"}}, nil)
	var tl TaskLog
	if err := json.Unmarshal(body, &tl); err != nil {
		t.Fatal(err)
	}
	if r.StatusCode != http.StatusOK || tl.Log != "END-MARKER\n" || !tl.Truncated {
		t.Fatalf("bounded tail taskLog = (%d, %+v)", r.StatusCode, tl)
	}
}

func TestParseMountsPrefersJSONAndFallsBackToLegacy(t *testing.T) {
	want := []Mount{
		{Path: "/home/idekube", Disk: "/volumes/0"},
		{Path: "/mnt/data", Disk: "/volumes/1"},
	}
	got, err := ParseMounts(`[{"path":"/home/idekube","disk":"/volumes/0"},{"path":"/mnt/data","disk":"/volumes/1"}]`, []string{"/ignored"})
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("array form = (%+v, %v), want %+v", got, err, want)
	}
	got, err = ParseMounts(`{"/mnt/data":"/volumes/1","/home/idekube":"/volumes/0"}`, nil)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("object form = (%+v, %v), want %+v", got, err, want)
	}
	got, err = ParseMounts("", []string{"/home/idekube", "", "/mnt/data"})
	wantLegacy := []Mount{
		{Path: "/home/idekube", Disk: "/home/idekube"},
		{Path: "/mnt/data", Disk: "/mnt/data"},
	}
	if err != nil || !reflect.DeepEqual(got, wantLegacy) {
		t.Fatalf("legacy fallback = (%+v, %v), want %+v", got, err, wantLegacy)
	}
	if _, err := ParseMounts("{not-json", nil); err == nil {
		t.Fatal("malformed JSON was accepted")
	}
}

func TestDownloadRejectsFIFOAndSymlinkWithoutBlocking(t *testing.T) {
	s := serve(t)
	fifoPath := filepath.Join(s.home, "hang.fifo")
	if err := syscall.Mkfifo(fifoPath, 0o644); err != nil {
		t.Fatal(err)
	}
	// Intra-volume symlink must also be refused by O_NOFOLLOW.
	if err := os.Symlink("project/src/main.py", filepath.Join(s.home, "intra-link")); err != nil {
		t.Fatal(err)
	}

	done := make(chan int, 1)
	go func() {
		resp, _ := s.do(http.MethodGet, "/api/files/content", at(fifoPath), nil)
		done <- resp.StatusCode
	}()
	select {
	case code := <-done:
		if code != http.StatusBadRequest {
			t.Fatalf("FIFO download status = %d, want 400", code)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("FIFO download blocked instead of failing immediately with O_NONBLOCK")
	}

	if resp, _ := s.do(http.MethodGet, "/api/files/content", at(filepath.Join(s.home, "intra-link")), nil); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("symlink download status = %d, want 400", resp.StatusCode)
	}

	// Files.list must also reject a FIFO immediately without blocking (O_DIRECTORY|O_NONBLOCK).
	listDone := make(chan int, 1)
	go func() {
		resp, _ := s.do(http.MethodGet, "/api/files", at(fifoPath), nil)
		listDone <- resp.StatusCode
	}()
	select {
	case code := <-listDone:
		if code != http.StatusBadRequest {
			t.Fatalf("FIFO list status = %d, want 400", code)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("FIFO list blocked instead of failing immediately with O_DIRECTORY|O_NONBLOCK")
	}
}

func TestStreamingDownloadExceedingControlReadTimeoutCompletes(t *testing.T) {
	home := t.TempDir()
	// Make the file large enough that throttled reads span > 3x ControlReadTimeout.
	payload := bytes.Repeat([]byte("0123456789abcdef"), 16<<10) // 256 KiB
	target := filepath.Join(home, "stream.bin")
	if err := os.WriteFile(target, payload, 0o644); err != nil {
		t.Fatal(err)
	}
	files := &Files{
		Mounts:             []string{home},
		Token:              "t0ken",
		ControlReadTimeout: 80 * time.Millisecond,
	}
	mux := http.NewServeMux()
	files.Routes(API(mux, "test"), mux)
	srv := httptest.NewServer(files.Guard(mux))
	defer srv.Close()

	// Use one keep-alive client so a prior control request's deadline would leak
	// onto the reused connection if Guard didn't clear it.
	client := srv.Client()

	listReq, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL+Prefix+"/api/files?"+at(home).Encode(), nil)
	if err != nil {
		t.Fatal(err)
	}
	listReq.Header.Set(AccessHeader, "t0ken")
	listResp, err := client.Do(listReq)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, listResp.Body)
	_ = listResp.Body.Close()
	if listResp.StatusCode != http.StatusOK {
		t.Fatalf("list status = %d, want 200", listResp.StatusCode)
	}

	dlReq, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL+Prefix+"/api/files/content?"+at(target).Encode(), nil)
	if err != nil {
		t.Fatal(err)
	}
	dlReq.Header.Set(AccessHeader, "t0ken")
	dlResp, err := client.Do(dlReq)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = dlResp.Body.Close() }()
	if dlResp.StatusCode != http.StatusOK {
		t.Fatalf("download status = %d, want 200", dlResp.StatusCode)
	}

	// Read slowly across >250ms (> 3x ControlReadTimeout=80ms) to prove
	// backgroundRead does not cancel r.Context() mid-download.
	var got bytes.Buffer
	chunk := make([]byte, 32<<10)
	for {
		n, rerr := dlResp.Body.Read(chunk)
		if n > 0 {
			got.Write(chunk[:n])
			time.Sleep(40 * time.Millisecond)
		}
		if errors.Is(rerr, io.EOF) {
			break
		}
		if rerr != nil {
			t.Fatalf("streaming download failed mid-stream: %v", rerr)
		}
	}
	if !bytes.Equal(got.Bytes(), payload) {
		t.Fatalf("downloaded %d bytes, want %d exact bytes", got.Len(), len(payload))
	}
}

func TestZipDownloadAbortsStreamOnMidStreamReadError(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("chmod 000 does not deny reads when running as root")
	}
	home := t.TempDir()
	dir := filepath.Join(home, "bundle")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Write a large first file so HTTP headers and ZIP bytes are flushed onto the
	// wire before WalkDir reaches the unreadable file.
	firstPayload := bytes.Repeat([]byte("ABCDEF0123456789"), 16<<10)
	if err := os.WriteFile(filepath.Join(dir, "01-good.bin"), firstPayload, 0o644); err != nil {
		t.Fatal(err)
	}
	badFile := filepath.Join(dir, "99-unreadable.txt")
	if err := os.WriteFile(badFile, []byte("secret"), 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(badFile, 0o644) })

	files := &Files{Mounts: []string{home}, Token: "t0ken"}
	mux := http.NewServeMux()
	files.Routes(API(mux, "test"), mux)
	srv := httptest.NewServer(files.Guard(mux))
	defer srv.Close()

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL+Prefix+"/api/files/content?"+at(dir).Encode(), nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set(AccessHeader, "t0ken")
	resp, err := srv.Client().Do(req)
	if err != nil {
		// Aborted stream before response completed is an expected failure mode.
		return
	}
	defer func() { _ = resp.Body.Close() }()
	raw, readErr := io.ReadAll(resp.Body)
	if readErr != nil {
		// Connection reset / unexpected EOF confirms the stream was aborted!
		return
	}
	// Even if bytes were buffered before close, it must NEVER be a valid HTTP 200 ZIP.
	if resp.StatusCode == http.StatusOK {
		if _, zipErr := zip.NewReader(bytes.NewReader(raw), int64(len(raw))); zipErr == nil {
			t.Fatal("directory ZIP download with unreadable child produced a valid HTTP 200 ZIP")
		}
	}

	// Pre-stream error (only unreadable subdir) must return a non-200 HTTP status.
	onlyBad := filepath.Join(home, "only-bad")
	unreadableSub := filepath.Join(onlyBad, "locked")
	if err := os.MkdirAll(unreadableSub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(unreadableSub, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(unreadableSub, 0o755) })
	req2, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL+Prefix+"/api/files/content?"+at(onlyBad).Encode(), nil)
	req2.Header.Set(AccessHeader, "t0ken")
	resp2, err := srv.Client().Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp2.Body.Close()
	if resp2.StatusCode == http.StatusOK {
		t.Fatalf("pre-stream unreadable subdir returned HTTP 200, want error status")
	}
}

func TestUploadEnforcesSizeLimitReadDeadlineAndAtomicNoReplace(t *testing.T) {
	home := t.TempDir()
	files := &Files{
		Mounts:            []string{home},
		Token:             "t0ken",
		MaxUploadBytes:    1024,
		UploadIdleTimeout: 150 * time.Millisecond,
		UploadMaxDuration: 2 * time.Second,
	}
	mux := http.NewServeMux()
	files.Routes(API(mux, "test"), mux)
	srv := httptest.NewServer(files.Guard(mux))
	defer srv.Close()

	put := func(target string, body io.Reader, overwrite bool) int {
		q := at(target)
		if overwrite {
			q.Set("overwrite", "true")
		}
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPut, srv.URL+Prefix+"/api/files/content?"+q.Encode(), body)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set(AccessHeader, "t0ken")
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		return resp.StatusCode
	}

	// 1. Oversized upload is rejected with 413 and cleans up temp file.
	if code := put(filepath.Join(home, "too-big.bin"), bytes.NewReader(make([]byte, 2048)), false); code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized upload status = %d, want 413", code)
	}
	if _, err := os.Stat(filepath.Join(home, "too-big.bin")); !os.IsNotExist(err) {
		t.Fatalf("oversized upload created target file: %v", err)
	}
	// Exact limit succeeds.
	if code := put(filepath.Join(home, "exact.bin"), bytes.NewReader(bytes.Repeat([]byte("x"), 1024)), false); code != http.StatusNoContent {
		t.Fatalf("exact-limit upload status = %d, want 204", code)
	}

	// 2. Stalled upload hits read deadline (408) and cleans up temp file.
	pr, pw := io.Pipe()
	defer func() { _ = pw.Close() }()
	go func() {
		_, _ = pw.Write([]byte("hello"))
		// Stall past UploadIdleTimeout (150ms) without closing.
	}()
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodPut, srv.URL+Prefix+"/api/files/content?"+at(filepath.Join(home, "slow.bin")).Encode(), pr)
	req.Header.Set(AccessHeader, "t0ken")
	resp, err := srv.Client().Do(req)
	if err == nil {
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusRequestTimeout {
			t.Fatalf("stalled upload status = %d, want 408", resp.StatusCode)
		}
	}
	_ = pw.Close()

	// 3. Mid-upload race with overwrite=false: target is created after upload
	// passes initial Lstat; atomic publishNoReplace must return 409 without overwriting.
	raceTarget := filepath.Join(home, "raced.txt")
	pr2, pw2 := io.Pipe()
	resCh := make(chan int, 1)
	go func() {
		resCh <- put(raceTarget, pr2, false)
	}()
	_, _ = pw2.Write([]byte("from-upload"))
	// Give the handler time to open the .upload-* file, then create the target concurrently.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		entries, _ := os.ReadDir(home)
		found := false
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), uploadTempPrefix) {
				found = true
				break
			}
		}
		if found {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := os.WriteFile(raceTarget, []byte("existing-winner"), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = pw2.Close()
	if code := <-resCh; code != http.StatusConflict {
		t.Fatalf("raced overwrite=false upload status = %d, want 409", code)
	}
	if got, _ := os.ReadFile(raceTarget); string(got) != "existing-winner" {
		t.Fatalf("raced target was overwritten: %q", got)
	}

	// 4. Concurrent overwrite=false uploads: strictly one wins, all others get 409.
	const workers = 12
	concTarget := filepath.Join(home, "concurrent.txt")
	var wg sync.WaitGroup
	codes := make([]int, workers)
	for i := range workers {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			codes[idx] = put(concTarget, strings.NewReader(fmt.Sprintf("worker-%d", idx)), false)
		}(i)
	}
	wg.Wait()
	wins, conflicts := 0, 0
	for _, c := range codes {
		switch c {
		case http.StatusNoContent:
			wins++
		case http.StatusConflict:
			conflicts++
		default:
			t.Errorf("unexpected status %d", c)
		}
	}
	if wins != 1 || conflicts != workers-1 {
		t.Fatalf("concurrent overwrite=false: wins=%d conflicts=%d, want 1 and %d", wins, conflicts, workers-1)
	}

	// Zero leftover .upload-* temp files remain.
	entries, _ := os.ReadDir(home)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), uploadTempPrefix) {
			t.Errorf("leftover temp upload file: %s", e.Name())
		}
	}
}

func TestCleanupStaleUploadsRemovesOnlyExpiredRegularTempFiles(t *testing.T) {
	vol, outside := t.TempDir(), t.TempDir()
	nested := filepath.Join(vol, "sub")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	stale1 := filepath.Join(vol, ".upload-stale-1")
	stale2 := filepath.Join(nested, ".upload-stale-2")
	fresh := filepath.Join(vol, ".upload-fresh")
	keep := filepath.Join(vol, "keep.txt")
	victim := filepath.Join(outside, "victim.txt")
	link := filepath.Join(vol, ".upload-symlink")

	for _, f := range []string{stale1, stale2, fresh, keep, victim} {
		if err := os.WriteFile(f, []byte("data"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(victim, link); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-2 * time.Hour)
	for _, f := range []string{stale1, stale2, keep} {
		if err := os.Chtimes(f, old, old); err != nil {
			t.Fatal(err)
		}
	}

	cleanupStaleUploads(t.Context(), []Mount{{Path: "/home/idekube", Disk: vol}}, time.Hour)

	for _, gone := range []string{stale1, stale2} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Errorf("stale upload %s was not removed: %v", gone, err)
		}
	}
	for _, stay := range []string{fresh, keep, victim} {
		if _, err := os.Stat(stay); err != nil {
			t.Errorf("file %s should have been preserved: %v", stay, err)
		}
	}
	if _, err := os.Lstat(link); err != nil {
		t.Errorf("symlink %s should not have been removed or followed: %v", link, err)
	}
}

func TestRootTaskStateAndLogIsolatedFromUserTasksDir(t *testing.T) {
	tasksDir, outside := t.TempDir(), t.TempDir()
	secret := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(secret, []byte("TOP-SECRET-DATA\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Hostile non-root user plants forged state and a symlink in top-level TasksDir
	// matching the root task's name BEFORE root/ even exists.
	if err := os.WriteFile(filepath.Join(tasksDir, "sys-init.exit"), []byte("0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(tasksDir, "sys-init.log")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tasksDir, "user-task.exit"), []byte("0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tasksDir, "user-task.log"), []byte("user ok\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	files := &Files{
		Token:      "t0ken",
		TasksDir:   tasksDir,
		Tasks:      func() []string { return []string{"user-task", "sys-init"} },
		IsRootTask: func(name string) bool { return name == "sys-init" },
	}
	mux := http.NewServeMux()
	files.Routes(API(mux, "test"), mux)
	srv := httptest.NewServer(files.Guard(mux))
	defer srv.Close()

	get := func(route string) (int, []byte) {
		t.Helper()
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL+Prefix+route, nil)
		req.Header.Set(AccessHeader, "t0ken")
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		raw, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, raw
	}

	// 1. Without root/, root task must stay pending and never fall back to forged top-level files.
	code, raw := get("/api/tasks")
	if code != http.StatusOK {
		t.Fatalf("GET /api/tasks = %d %s", code, raw)
	}
	var listed []TaskState
	if err := json.Unmarshal(raw, &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed) != 2 || listed[0].Name != "user-task" || listed[0].Root || listed[0].State != "succeeded" {
		t.Fatalf("user-task = %+v", listed)
	}
	if listed[1].Name != "sys-init" || !listed[1].Root || listed[1].State != "pending" || listed[1].ExitCode != nil || listed[1].Log != "" {
		t.Fatalf("forged top-level files leaked into root task: %+v", listed[1])
	}

	code, raw = get("/api/tasks/sys-init/log")
	if code != http.StatusOK {
		t.Fatalf("GET /api/tasks/sys-init/log = %d %s", code, raw)
	}
	var logResp TaskLog
	if err := json.Unmarshal(raw, &logResp); err != nil {
		t.Fatal(err)
	}
	if !logResp.Root || logResp.State != "pending" || logResp.Log != "" {
		t.Fatalf("forged top-level log leaked into root taskLog: %+v", logResp)
	}

	// 2. Real root/ state is served exclusively from root/ (including .log.1 + .log).
	rootDir := filepath.Join(tasksDir, "root")
	if err := os.Mkdir(rootDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rootDir, "sys-init.exit"), []byte("0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rootDir, "sys-init.log.1"), []byte("part1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rootDir, "sys-init.log"), []byte("part2\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	code, raw = get("/api/tasks")
	if code != http.StatusOK {
		t.Fatalf("GET /api/tasks = %d", code)
	}
	if err := json.Unmarshal(raw, &listed); err != nil {
		t.Fatal(err)
	}
	if listed[1].State != "succeeded" || !listed[1].Root || listed[1].Log != "part2\n" {
		t.Fatalf("root task from root/: %+v", listed[1])
	}

	code, raw = get("/api/tasks/sys-init/log")
	if code != http.StatusOK {
		t.Fatalf("GET /api/tasks/sys-init/log = %d %s", code, raw)
	}
	if err := json.Unmarshal(raw, &logResp); err != nil {
		t.Fatal(err)
	}
	if !logResp.Root || logResp.State != "succeeded" || logResp.Log != "part1\npart2\n" {
		t.Fatalf("root taskLog from root/: %+v", logResp)
	}

	// 3. Symlinked root/ subdirectory is refused with 403 and never leaks outside files.
	if err := os.RemoveAll(rootDir); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, rootDir); err != nil {
		t.Fatal(err)
	}
	code, _ = get("/api/tasks/sys-init/log")
	if code != http.StatusForbidden {
		t.Fatalf("symlinked root/ returned %d, want 403", code)
	}
	code, raw = get("/api/tasks")
	if code != http.StatusOK || strings.Contains(string(raw), "TOP-SECRET-DATA") {
		t.Fatalf("GET /api/tasks leaked outside data via symlinked root/: %d %s", code, raw)
	}
}

func TestSubPathRootIsolationBlocksSiblingEscape(t *testing.T) {
	// Simulate a shared RWX PVC where student 42's sub_path directory is mounted
	// at /volumes/0 in the sidecar and sibling student 99 holds secret files next door.
	pvcRoot := t.TempDir()
	stu42 := filepath.Join(pvcRoot, "cs101", "lab1", "stu42")
	stu99 := filepath.Join(pvcRoot, "cs101", "lab1", "stu99")
	for _, dir := range []string{stu42, stu99} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(stu42, "mine.txt"), []byte("student-42-work"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stu99, "secret.txt"), []byte("student-99-secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Plant symlinks inside stu42 pointing to sibling student 99 and parent directory.
	if err := os.Symlink(filepath.Join("..", "stu99", "secret.txt"), filepath.Join(stu42, "escape-file")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("..", "stu99"), filepath.Join(stu42, "escape-dir")); err != nil {
		t.Fatal(err)
	}

	files := &Files{
		Token: "t0ken",
		VolumeMounts: []Mount{
			{Path: "/home/idekube/workspace", Disk: stu42},
		},
	}
	mux := http.NewServeMux()
	files.Routes(API(mux, "test"), mux)
	srv := httptest.NewServer(files.Guard(mux))
	defer srv.Close()

	do := func(method, route string) (int, string) {
		t.Helper()
		req, _ := http.NewRequestWithContext(t.Context(), method, srv.URL+Prefix+route, nil)
		req.Header.Set(AccessHeader, "t0ken")
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		raw, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(raw)
	}

	// Own file inside sub_path is readable.
	code, body := do(http.MethodGet, "/api/files/content?path=/home/idekube/workspace/mine.txt")
	if code != http.StatusOK || body != "student-42-work" {
		t.Fatalf("own file read = %d %q, want 200 student-42-work", code, body)
	}

	// Path traversal above mount root and symlink escapes to sibling student must all be blocked.
	for _, route := range []string{
		"/api/files/content?path=/home/idekube/workspace/../stu99/secret.txt",
		"/api/files/content?path=/home/idekube/workspace/escape-file",
		"/api/files/content?path=/home/idekube/workspace/escape-dir/secret.txt",
		"/api/files?path=/home/idekube/workspace/escape-dir",
	} {
		code, body := do(http.MethodGet, route)
		if code == http.StatusOK || strings.Contains(body, "student-99-secret") {
			t.Fatalf("escape request %s succeeded or leaked sibling data: %d %q", route, code, body)
		}
	}

	// Deleting through an escaping symlink must not remove sibling student's file.
	code, _ = do(http.MethodDelete, "/api/files?path=/home/idekube/workspace/escape-dir/secret.txt")
	if code == http.StatusNoContent || code == http.StatusOK {
		t.Fatalf("delete through escaping symlink succeeded with %d", code)
	}
	if _, err := os.Stat(filepath.Join(stu99, "secret.txt")); err != nil {
		t.Fatalf("sibling file was damaged through symlink escape: %v", err)
	}
}

func TestListingReportsBrokenMountsWithoutHidingHealthyOnes(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "private")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	files := Files{VolumeMounts: []Mount{
		{Path: "/missing", Disk: filepath.Join(dir, "secret")},
		{Path: "/file", Disk: file},
		{Path: "/working", Disk: dir},
	}}
	listing, err := files.list("")
	if err != nil || len(listing.Entries) != 3 {
		t.Fatal(listing, err)
	}
	for i, want := range []string{"no such file or folder", "target is not a folder", ""} {
		if got := listing.Entries[i]; got.Error != want || got.Path != files.VolumeMounts[i].Path || got.Modified.IsZero() != (want != "") {
			t.Errorf("mount %d: %+v", i, got)
		}
	}
}
