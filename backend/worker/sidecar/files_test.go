package sidecar

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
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
