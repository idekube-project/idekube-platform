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
	"strings"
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
	_ = response.Body.Close()
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("got %d", response.StatusCode)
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
	s := serve(t)
	target := s.home + "/project/broken.bin"
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPut, s.server.URL+Prefix+"/api/files/content?"+at(target).Encode(), io.NopCloser(failingReader{}))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set(AccessHeader, "t0ken")
	// Force chunked body transfer so the handler observes the read error from failingReader.
	req.ContentLength = -1
	resp, err := http.DefaultClient.Do(req)
	if err == nil {
		_ = resp.Body.Close()
		if resp.StatusCode == http.StatusNoContent {
			t.Fatal("broken upload succeeded")
		}
	}
	// Also verify context cancellation cleans up partial files even if body returns EOF.
	files := &Files{Mounts: []string{s.home}, Token: "t0ken"}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	canceledReq := httptest.NewRequestWithContext(ctx, http.MethodPut, Prefix+"/api/files/content?"+at(target).Encode(), strings.NewReader("partial"))
	rec := httptest.NewRecorder()
	files.upload(rec, canceledReq)
	if rec.Code == http.StatusNoContent {
		t.Fatal("canceled upload succeeded")
	}

	entries, err := os.ReadDir(filepath.Join(s.home, "project"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".upload-") || e.Name() == "broken.bin" {
			t.Errorf("leftover file after failed upload: %s", e.Name())
		}
	}
}
