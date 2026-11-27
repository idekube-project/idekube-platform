package sidecar

import (
	"archive/zip"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"
)

const (
	// Under this prefix the gateway sends a workspace's requests to its sidecar.
	Prefix = "/.idekube"
	// The gateway adds the workspace's access token to every request it passes
	// on; the sidecar serves nothing that did not come through it.
	AccessHeader      = "X-Idekube-Container-Access-Token"
	logTail           = 8 << 10
	maxConcurrentZips = 2
)

// Files serves the workspace's volumes and the state of its tasks.
type Files struct {
	// The mount paths of the workspace's volumes, which the sidecar mounts too.
	Mounts []string
	Token  string
	// Where the tasks leave their output.
	TasksDir string
	// The names of the template's tasks.
	Tasks func() []string

	zipOnce sync.Once
	zipSem  chan struct{}
}

func (f *Files) acquireZip(ctx context.Context) bool {
	f.zipOnce.Do(func() {
		f.zipSem = make(chan struct{}, maxConcurrentZips)
	})
	select {
	case f.zipSem <- struct{}{}:
		return true
	case <-ctx.Done():
		return false
	}
}

type Entry struct {
	Name     string    `json:"name"`
	Path     string    `json:"path"`
	Dir      bool      `json:"dir"`
	Size     int64     `json:"size"`
	Modified time.Time `json:"modified"`
}

type Listing struct {
	Path string `json:"path"`
	// The parent directory; empty at the top, where the volumes are listed.
	Parent  string  `json:"parent"`
	Entries []Entry `json:"entries"`
}

type PathIn struct {
	Path string `query:"path" required:"true" doc:"Absolute path inside a volume of the workspace."`
}

type TaskState struct {
	Name     string `json:"name"`
	State    string `json:"state" enum:"pending,running,succeeded,failed"`
	ExitCode *int   `json:"exit_code"`
	Log      string `json:"log" doc:"The end of its output."`
}

type TaskLog struct {
	Name      string `json:"name"`
	State     string `json:"state" enum:"pending,running,succeeded,failed"`
	ExitCode  *int   `json:"exit_code"`
	Log       string `json:"log"`
	Truncated bool   `json:"truncated" doc:"Whether earlier output was dropped by log rotation or tail_bytes."`
}

func init() {
	// Lists are never null in this API either.
	huma.DefaultArrayNullable = false
}

// API describes what Routes serves, for the OpenAPI document.
func API(mux *http.ServeMux, version string) huma.API {
	config := huma.DefaultConfig("IDEKube workspace", version)
	config.OpenAPIPath, config.DocsPath, config.SchemasPath = "", "", ""
	config.CreateHooks = nil
	return humago.New(mux, config)
}

// Routes registers the API on mux.
func (f *Files) Routes(api huma.API, mux *http.ServeMux) {
	op := func(method, route, id string) huma.Operation {
		return huma.Operation{Method: method, Path: Prefix + route, OperationID: id}
	}
	huma.Register(api, op(http.MethodGet, "/api/files", "list_files"),
		func(_ context.Context, in *struct {
			Path string `query:"path" doc:"Absolute path inside a volume; empty lists the volumes."`
		},
		) (*struct{ Body Listing }, error) {
			listing, err := f.list(in.Path)
			return &struct{ Body Listing }{Body: listing}, err
		})
	huma.Register(api, op(http.MethodPost, "/api/folders", "create_folder"),
		func(_ context.Context, in *PathIn) (*struct{}, error) {
			root, rel, err := f.resolve(in.Path)
			if err != nil {
				return nil, err
			}
			defer func() { _ = root.Close() }()
			return nil, refused(root.Mkdir(rel, 0o755))
		})
	huma.Register(api, op(http.MethodDelete, "/api/files", "delete_file"),
		func(_ context.Context, in *PathIn) (*struct{}, error) {
			root, rel, err := f.resolve(in.Path)
			if err != nil {
				return nil, err
			}
			defer func() { _ = root.Close() }()
			if rel == "." {
				return nil, huma.Error400BadRequest("a volume itself cannot be deleted")
			}
			return nil, refused(root.RemoveAll(rel))
		})
	huma.Register(api, op(http.MethodGet, "/api/tasks", "list_tasks"),
		func(context.Context, *struct{}) (*struct{ Body []TaskState }, error) {
			return &struct{ Body []TaskState }{Body: f.tasks()}, nil
		})
	huma.Register(api, op(http.MethodGet, "/api/tasks/{name}/log", "get_task_log"),
		func(_ context.Context, in *struct {
			Name      string `path:"name"`
			TailBytes int64  `query:"tail_bytes" default:"0" minimum:"0" maximum:"8388608" doc:"Return at most this many trailing bytes; 0 returns all retained output."`
		},
		) (*struct{ Body TaskLog }, error) {
			out, err := f.taskLog(in.Name, in.TailBytes)
			return &struct{ Body TaskLog }{Body: out}, err
		})
	mux.HandleFunc("GET "+Prefix+"/api/files/content", f.download)
	mux.HandleFunc("PUT "+Prefix+"/api/files/content", f.upload)
}

// Guard refuses every request that did not come through the gateway.
func (f *Files) Guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if subtle.ConstantTimeCompare([]byte(r.Header.Get(AccessHeader)), []byte(f.Token)) != 1 {
			http.Error(w, "access denied", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// resolve finds the volume a path is in, and the path inside it. The volume
// is opened as a root, so that nothing, not even a symbolic link, leads out.
func (f *Files) resolve(p string) (*os.Root, string, error) {
	clean := path.Clean("/" + p)
	for _, mount := range f.Mounts {
		if clean != mount && !strings.HasPrefix(clean, mount+"/") {
			continue
		}
		root, err := os.OpenRoot(mount)
		if err != nil {
			return nil, "", refused(err)
		}
		rel := strings.TrimPrefix(strings.TrimPrefix(clean, mount), "/")
		if rel == "" {
			rel = "."
		}
		return root, rel, nil
	}
	return nil, "", huma.Error404NotFound(clean + " is in no volume of the workspace")
}

// refused turns what the file system says into what the client is told.
func refused(err error) error {
	if err == nil {
		return nil
	}
	if _, ok := errors.AsType[huma.StatusError](err); ok {
		return err
	}
	switch {
	case errors.Is(err, syscall.ENOTEMPTY):
		return huma.Error409Conflict("folder is not empty")
	case errors.Is(err, os.ErrNotExist):
		return huma.Error404NotFound("no such file or folder")
	case errors.Is(err, os.ErrExist):
		return huma.Error409Conflict("it exists already")
	case errors.Is(err, os.ErrPermission):
		return huma.Error403Forbidden("permission denied")
	case errors.Is(err, syscall.EROFS):
		return huma.Error403Forbidden("the volume is mounted read-only")
	case errors.Is(err, syscall.EISDIR):
		return huma.Error400BadRequest("target is a folder")
	case errors.Is(err, syscall.ENOTDIR):
		return huma.Error400BadRequest("target is not a folder")
	case errors.Is(err, syscall.ENOSPC):
		return huma.NewError(http.StatusInsufficientStorage, "not enough disk space")
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return huma.NewError(http.StatusRequestTimeout, "request timed out")
	}
	return huma.Error400BadRequest("file operation failed")
}

func (f *Files) list(p string) (Listing, error) {
	if strings.Trim(p, "/") == "" {
		out := Listing{Path: "/", Entries: []Entry{}}
		for _, mount := range f.Mounts {
			info, err := os.Stat(mount)
			if err != nil {
				return out, refused(err)
			}
			out.Entries = append(out.Entries, Entry{
				Name: mount, Path: mount, Dir: true, Modified: info.ModTime(),
			})
		}
		return out, nil
	}
	root, rel, err := f.resolve(p)
	if err != nil {
		return Listing{}, err
	}
	defer func() { _ = root.Close() }()
	dir, err := root.Open(rel)
	if err != nil {
		return Listing{}, refused(err)
	}
	defer func() { _ = dir.Close() }()
	entries, err := dir.ReadDir(-1)
	if err != nil {
		return Listing{}, refused(err)
	}
	clean := path.Clean("/" + p)
	out := Listing{Path: clean, Parent: path.Dir(clean), Entries: make([]Entry, 0, len(entries))}
	if rel == "." {
		out.Parent = "/"
	}
	for _, e := range entries {
		info, err := e.Info()
		if err != nil {
			continue
		}
		out.Entries = append(out.Entries, Entry{
			Name: e.Name(), Path: path.Join(clean, e.Name()), Dir: e.IsDir(), Size: info.Size(), Modified: info.ModTime(),
		})
	}
	slices.SortFunc(out.Entries, func(a, b Entry) int {
		if a.Dir != b.Dir {
			if a.Dir {
				return -1
			}
			return 1
		}
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return out, nil
}

func fail(w http.ResponseWriter, err error) {
	var status huma.StatusError
	if !errors.As(refused(err), &status) {
		http.Error(w, "file operation failed", http.StatusInternalServerError)
		return
	}
	http.Error(w, status.Error(), status.GetStatus())
}

// download sends a file, or a folder as a zip archive made as it is sent.
func (f *Files) download(w http.ResponseWriter, r *http.Request) {
	root, rel, err := f.resolve(r.URL.Query().Get("path"))
	if err != nil {
		fail(w, err)
		return
	}
	defer func() { _ = root.Close() }()
	info, err := root.Stat(rel)
	if err != nil {
		fail(w, err)
		return
	}
	name := path.Base(path.Clean("/" + r.URL.Query().Get("path")))
	if !info.IsDir() {
		file, err := root.Open(rel)
		if err != nil {
			fail(w, err)
			return
		}
		defer func() { _ = file.Close() }()
		w.Header().Set("Content-Disposition", disposition(name))
		http.ServeContent(w, r, name, info.ModTime(), file)
		return
	}
	if !f.acquireZip(r.Context()) {
		http.Error(w, "request timed out", http.StatusRequestTimeout)
		return
	}
	defer func() { <-f.zipSem }()
	sub, err := root.OpenRoot(rel)
	if err != nil {
		fail(w, err)
		return
	}
	defer func() { _ = sub.Close() }()
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", disposition(name+".zip"))
	archive := zip.NewWriter(w)
	// Once the archive has started, an error can only cut it short.
	_ = fs.WalkDir(sub.FS(), ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return nil
		}
		header, err := zip.FileInfoHeader(info)
		if err != nil {
			return err
		}
		header.Name, header.Method = name, zip.Deflate
		out, err := archive.CreateHeader(header)
		if err != nil {
			return err
		}
		file, err := sub.Open(name)
		if err != nil {
			return nil
		}
		defer func() { _ = file.Close() }()
		_, err = io.Copy(out, file)
		return err
	})
	_ = archive.Close()
}

func disposition(name string) string {
	return "attachment; filename*=UTF-8''" + strings.ReplaceAll(url.QueryEscape(name), "+", "%20")
}

// upload writes the body to a file, whole or not at all: it is written
// beside the target and renamed over it once complete.
func (f *Files) upload(w http.ResponseWriter, r *http.Request) {
	root, rel, err := f.resolve(r.URL.Query().Get("path"))
	if err != nil {
		fail(w, err)
		return
	}
	defer func() { _ = root.Close() }()
	if rel == "." {
		http.Error(w, "a volume itself cannot be replaced", http.StatusBadRequest)
		return
	}
	if r.URL.Query().Get("overwrite") != "true" {
		if _, err := root.Lstat(rel); err == nil {
			fail(w, fs.ErrExist)
			return
		}
	}
	if err := r.Context().Err(); err != nil {
		fail(w, err)
		return
	}
	partial := path.Join(path.Dir(rel), ".upload-"+rand.Text())
	file, err := root.OpenFile(partial, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		fail(w, err)
		return
	}
	renamed := false
	defer func() {
		if file != nil {
			_ = file.Close()
		}
		if !renamed {
			_ = root.Remove(partial)
		}
	}()
	_, err = io.Copy(file, r.Body)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	file = nil
	if err == nil {
		err = r.Context().Err()
	}
	if err == nil {
		err = root.Rename(partial, rel)
	}
	if err != nil {
		fail(w, err)
		return
	}
	renamed = true
	w.WriteHeader(http.StatusNoContent)
}

func (f *Files) tasks() []TaskState {
	out := []TaskState{}
	for _, name := range f.Tasks() {
		state := TaskState{Name: name, State: "pending"}
		if raw, err := os.ReadFile(path.Join(f.TasksDir, name+".exit")); err == nil {
			if code, err := strconv.Atoi(strings.TrimSpace(string(raw))); err == nil {
				state.ExitCode, state.State = &code, "failed"
				if code == 0 {
					state.State = "succeeded"
				}
			}
		}
		if log, err := os.Open(path.Join(f.TasksDir, name+".log")); err == nil {
			if state.State == "pending" {
				state.State = "running"
			}
			if info, err := log.Stat(); err == nil && info.Size() > logTail {
				_, _ = log.Seek(-logTail, io.SeekEnd)
			}
			tail, _ := io.ReadAll(log)
			_ = log.Close()
			state.Log = string(tail)
		}
		out = append(out, state)
	}
	return out
}

func (f *Files) taskLog(name string, tailBytes int64) (TaskLog, error) {
	if f.Tasks == nil || !slices.Contains(f.Tasks(), name) {
		return TaskLog{}, huma.Error404NotFound("no such task")
	}
	out := TaskLog{Name: name, State: "pending"}
	if raw, err := os.ReadFile(path.Join(f.TasksDir, name+".exit")); err == nil {
		if code, err := strconv.Atoi(strings.TrimSpace(string(raw))); err == nil {
			out.ExitCode, out.State = &code, "failed"
			if code == 0 {
				out.State = "succeeded"
			}
		}
	}
	prevPath := path.Join(f.TasksDir, name+".log.1")
	currPath := path.Join(f.TasksDir, name+".log")
	prev, prevErr := os.ReadFile(prevPath)
	curr, currErr := os.ReadFile(currPath)
	if (prevErr == nil || currErr == nil) && out.State == "pending" {
		out.State = "running"
	}
	combined := make([]byte, 0, len(prev)+len(curr))
	combined = append(combined, prev...)
	combined = append(combined, curr...)
	if tailBytes > 0 && int64(len(combined)) > tailBytes {
		combined = combined[int64(len(combined))-tailBytes:]
		out.Truncated = true
	}
	out.Log = string(combined)
	return out, nil
}
