package sidecar

import (
	"archive/zip"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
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

	"github.com/idekube-project/idekube-platform/backend/worker"
)

const (
	// Under this prefix the gateway sends a workspace's requests to its sidecar.
	Prefix = "/.idekube"
	// The gateway adds the workspace's access token to every request it passes
	// on; the sidecar serves nothing that did not come through it.
	AccessHeader      = "X-Idekube-Container-Access-Token"
	logTail           = 8 << 10
	maxTaskLogBytes   = 2 * maxLog
	maxExitFileBytes  = 64
	maxConcurrentZips = 2
	// Default bounds on streaming uploads and non-upload requests.
	defaultMaxUploadBytes     int64 = 10 << 30
	defaultUploadIdleTimeout        = 60 * time.Second
	defaultUploadMaxDuration        = 30 * time.Minute
	defaultControlReadTimeout       = 15 * time.Second
	uploadTempPrefix                = ".upload-"
)

var errNotRegular = errors.New("not a regular file")

// Mount maps a workspace volume's virtual path to where the sidecar mounts it on disk.
type Mount = worker.SidecarMount

// ParseMounts reads IDEKUBE_MOUNTS_JSON (preferred, accepting either a JSON
// array of Mount or a virtualPath -> diskPath object) or falls back to legacy
// comma-separated IDEKUBE_MOUNTS for pods started before isolated sidecar mounts.
func ParseMounts(mountsJSON string, legacy []string) ([]Mount, error) {
	trimmed := strings.TrimSpace(mountsJSON)
	if trimmed == "" {
		out := make([]Mount, 0, len(legacy))
		for _, p := range legacy {
			if p != "" {
				out = append(out, Mount{Path: p, Disk: p})
			}
		}
		return out, nil
	}
	if strings.HasPrefix(trimmed, "[") {
		var list []Mount
		if err := json.Unmarshal([]byte(trimmed), &list); err != nil {
			return nil, fmt.Errorf("parsing IDEKUBE_MOUNTS_JSON: %w", err)
		}
		return list, nil
	}
	var mapping map[string]string
	if err := json.Unmarshal([]byte(trimmed), &mapping); err != nil {
		return nil, fmt.Errorf("parsing IDEKUBE_MOUNTS_JSON: %w", err)
	}
	keys := make([]string, 0, len(mapping))
	for k := range mapping {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	out := make([]Mount, 0, len(keys))
	for _, k := range keys {
		out = append(out, Mount{Path: k, Disk: mapping[k]})
	}
	return out, nil
}

// Files serves the workspace's volumes and the state of its tasks.
type Files struct {
	// Legacy 1:1 mount paths when VolumeMounts is unset (pre-upgrade pods and tests).
	Mounts []string
	// Explicit mapping from virtual workspace mount paths to isolated sidecar disk paths.
	VolumeMounts []Mount
	Token        string
	// Where the tasks leave their output.
	TasksDir string
	// The names of the template's tasks.
	Tasks func() []string
	// Reports whether a task runs as root (its state lives strictly under root/).
	IsRootTask func(name string) bool
	// Optional overrides for request bounds; 0 uses production defaults.
	MaxUploadBytes     int64
	UploadIdleTimeout  time.Duration
	UploadMaxDuration  time.Duration
	ControlReadTimeout time.Duration

	zipOnce sync.Once
	zipSem  chan struct{}
}

func (f *Files) effectiveMounts() []Mount {
	return normalizeMounts(f.VolumeMounts, f.Mounts)
}

func (f *Files) maxUploadBytes() int64 {
	if f.MaxUploadBytes > 0 {
		return f.MaxUploadBytes
	}
	return defaultMaxUploadBytes
}

func (f *Files) uploadIdleTimeout() time.Duration {
	if f.UploadIdleTimeout > 0 {
		return f.UploadIdleTimeout
	}
	return defaultUploadIdleTimeout
}

func (f *Files) uploadMaxDuration() time.Duration {
	if f.UploadMaxDuration > 0 {
		return f.UploadMaxDuration
	}
	return defaultUploadMaxDuration
}

func (f *Files) controlReadTimeout() time.Duration {
	if f.ControlReadTimeout > 0 {
		return f.ControlReadTimeout
	}
	return defaultControlReadTimeout
}

func normalizeMounts(mapped []Mount, legacy []string) []Mount {
	if len(mapped) > 0 {
		out := make([]Mount, 0, len(mapped))
		for _, m := range mapped {
			if m.Path == "" || m.Disk == "" {
				continue
			}
			out = append(out, Mount{Path: path.Clean("/" + m.Path), Disk: path.Clean("/" + m.Disk)})
		}
		return out
	}
	out := make([]Mount, 0, len(legacy))
	for _, p := range legacy {
		if p == "" {
			continue
		}
		clean := path.Clean("/" + p)
		out = append(out, Mount{Path: clean, Disk: clean})
	}
	return out
}

func virtualMountPaths(mapped []Mount, legacy []string) []string {
	mounts := normalizeMounts(mapped, legacy)
	out := make([]string, len(mounts))
	for i, m := range mounts {
		out[i] = m.Path
	}
	return out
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
	Error    string    `json:"error,omitempty" doc:"Why this mount could not be inspected. Its modification time is unknown."`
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
	Root     bool   `json:"root,omitempty" doc:"Whether this task runs as root."`
}

type TaskLog struct {
	Name      string `json:"name"`
	State     string `json:"state" enum:"pending,running,succeeded,failed"`
	ExitCode  *int   `json:"exit_code"`
	Log       string `json:"log"`
	Truncated bool   `json:"truncated" doc:"Whether earlier output was dropped by log rotation or tail_bytes."`
	Root      bool   `json:"root,omitempty" doc:"Whether this task runs as root."`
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
	contentPath := Prefix + "/api/files/content"
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if subtle.ConstantTimeCompare([]byte(r.Header.Get(AccessHeader)), []byte(f.Token)) != 1 {
			http.Error(w, "access denied", http.StatusForbidden)
			return
		}
		// Bound short control requests without poisoning streaming uploads or
		// downloads (Go's connReader.backgroundRead aborts r.Context on read
		// deadline expiry during long response streaming) or reused keep-alive
		// connections.
		if r.URL.Path != contentPath {
			rc := http.NewResponseController(w)
			_ = rc.SetReadDeadline(time.Now().Add(f.controlReadTimeout()))
			defer func() { _ = rc.SetReadDeadline(time.Time{}) }()
		}
		next.ServeHTTP(w, r)
	})
}

// resolve finds the volume a path is in, and the path inside it. The volume
// is opened as a root at its isolated sidecar disk path, so that nothing, not
// even a symbolic link, leads out.
func (f *Files) resolve(p string) (*os.Root, string, error) {
	clean := path.Clean("/" + p)
	var best Mount
	for _, mount := range f.effectiveMounts() {
		if clean != mount.Path && !strings.HasPrefix(clean, mount.Path+"/") {
			continue
		}
		if len(mount.Path) > len(best.Path) {
			best = mount
		}
	}
	if best.Path == "" {
		return nil, "", huma.Error404NotFound(clean + " is in no volume of the workspace")
	}
	root, err := os.OpenRoot(best.Disk)
	if err != nil {
		return nil, "", refused(err)
	}
	rel := strings.TrimPrefix(strings.TrimPrefix(clean, best.Path), "/")
	if rel == "" {
		rel = "."
	}
	return root, rel, nil
}

// refused turns what the file system says into what the client is told.
func refused(err error) error {
	if err == nil {
		return nil
	}
	if _, ok := errors.AsType[huma.StatusError](err); ok {
		return err
	}
	if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
		return huma.NewError(http.StatusRequestEntityTooLarge, "file exceeds maximum upload size")
	}
	if netErr, ok := errors.AsType[net.Error](err); ok && netErr.Timeout() {
		return huma.NewError(http.StatusRequestTimeout, "request timed out")
	}
	switch {
	case errors.Is(err, errNotRegular):
		return huma.Error400BadRequest("target is not a regular file")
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
	case errors.Is(err, syscall.EIO):
		return huma.Error500InternalServerError("volume I/O error")
	case errors.Is(err, syscall.ESTALE):
		return huma.Error500InternalServerError("stale file handle")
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
		for _, mount := range f.effectiveMounts() {
			entry := Entry{Name: mount.Path, Path: mount.Path, Dir: true}
			info, err := os.Stat(mount.Disk)
			switch {
			case err != nil:
				entry.Error = refused(err).Error()
			case !info.IsDir():
				entry.Error = refused(syscall.ENOTDIR).Error()
			default:
				entry.Modified = info.ModTime()
			}
			out.Entries = append(out.Entries, entry)
		}
		return out, nil
	}
	root, rel, err := f.resolve(p)
	if err != nil {
		return Listing{}, err
	}
	defer func() { _ = root.Close() }()
	dir, err := root.OpenFile(rel, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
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

// zipStreamWriter defers committing HTTP 200 ZIP headers until the first bytes
// are written so pre-stream failures still return proper HTTP error statuses,
// and tracks whether bytes have left the wire so mid-stream failures abort the
// connection instead of finishing a truncated HTTP 200 ZIP.
type zipStreamWriter struct {
	w           http.ResponseWriter
	disposition string
	started     bool
}

func (z *zipStreamWriter) Write(p []byte) (int, error) {
	if !z.started {
		z.w.Header().Set("Content-Type", "application/zip")
		z.w.Header().Set("Content-Disposition", z.disposition)
		z.started = true
	}
	return z.w.Write(p)
}

// download sends a regular file, or a folder as a zip archive made as it is sent.
func (f *Files) download(w http.ResponseWriter, r *http.Request) {
	// Ensure no stale read deadline from an earlier keep-alive request aborts
	// backgroundRead during long streaming downloads.
	_ = http.NewResponseController(w).SetReadDeadline(time.Time{})
	root, rel, err := f.resolve(r.URL.Query().Get("path"))
	if err != nil {
		fail(w, err)
		return
	}
	defer func() { _ = root.Close() }()
	info, err := root.Lstat(rel)
	if err != nil {
		fail(w, err)
		return
	}
	if info.Mode()&os.ModeSymlink != 0 {
		fail(w, errNotRegular)
		return
	}
	name := path.Base(path.Clean("/" + r.URL.Query().Get("path")))
	if !info.IsDir() {
		file, finfo, err := openRegularInRoot(root, rel, os.O_RDONLY)
		if err != nil {
			fail(w, err)
			return
		}
		defer func() { _ = file.Close() }()
		w.Header().Set("Content-Disposition", disposition(name))
		http.ServeContent(w, r, name, finfo.ModTime(), file)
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
	tw := &zipStreamWriter{w: w, disposition: disposition(name + ".zip")}
	archive := zip.NewWriter(tw)
	walkErr := fs.WalkDir(sub.FS(), ".", func(entryPath string, entry fs.DirEntry, err error) error {
		if ctxErr := r.Context().Err(); ctxErr != nil {
			return ctxErr
		}
		if err != nil {
			return err
		}
		if entry.IsDir() || !entry.Type().IsRegular() {
			return nil
		}
		file, finfo, err := openRegularInRoot(sub, entryPath, os.O_RDONLY)
		if err != nil {
			return err
		}
		defer func() { _ = file.Close() }()
		header, err := zip.FileInfoHeader(finfo)
		if err != nil {
			return err
		}
		header.Name, header.Method = entryPath, zip.Deflate
		out, err := archive.CreateHeader(header)
		if err != nil {
			return err
		}
		_, err = io.Copy(out, file)
		return err
	})
	if walkErr != nil {
		// Never write a valid ZIP central directory after an error.
		if !tw.started {
			fail(w, walkErr)
			return
		}
		panic(http.ErrAbortHandler)
	}
	if err := archive.Close(); err != nil {
		if !tw.started {
			fail(w, err)
			return
		}
		panic(http.ErrAbortHandler)
	}
}

func disposition(name string) string {
	return "attachment; filename*=UTF-8''" + strings.ReplaceAll(url.QueryEscape(name), "+", "%20")
}

// deadlineReader refreshes the underlying connection's read deadline before each
// read, enforcing both an idle per-chunk timeout and a hard overall cap.
type deadlineReader struct {
	r    io.Reader
	rc   *http.ResponseController
	idle time.Duration
	hard time.Time
}

func (d *deadlineReader) Read(p []byte) (int, error) {
	now := time.Now()
	if !now.Before(d.hard) {
		return 0, context.DeadlineExceeded
	}
	next := now.Add(d.idle)
	if next.After(d.hard) {
		next = d.hard
	}
	_ = d.rc.SetReadDeadline(next)
	return d.r.Read(p)
}

func isLinkUnsupported(err error) bool {
	return errors.Is(err, syscall.EPERM) ||
		errors.Is(err, syscall.EOPNOTSUPP) ||
		errors.Is(err, syscall.ENOSYS) ||
		errors.Is(err, syscall.EXDEV)
}

// publishNoReplace atomically publishes partial to rel without replacing an
// existing target, using root.Link (linkat) when supported and falling back to
// O_CREAT|O_EXCL copy on filesystems without hard links.
func publishNoReplace(root *os.Root, partial, rel string) error {
	err := root.Link(partial, rel)
	if err == nil {
		_ = root.Remove(partial)
		return nil
	}
	if !isLinkUnsupported(err) {
		return err
	}
	src, _, err := openRegularInRoot(root, partial, os.O_RDONLY)
	if err != nil {
		return err
	}
	defer func() { _ = src.Close() }()
	dst, err := root.OpenFile(rel, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o644)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(dst, src)
	closeErr := dst.Close()
	if err := errors.Join(copyErr, closeErr); err != nil {
		_ = root.Remove(rel)
		return err
	}
	_ = root.Remove(partial)
	return nil
}

// upload writes the body to a file, whole or not at all: it is written
// beside the target and published atomically once complete.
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
	overwrite := r.URL.Query().Get("overwrite") == "true"
	if !overwrite {
		if _, err := root.Lstat(rel); err == nil {
			fail(w, fs.ErrExist)
			return
		}
	}
	if err := r.Context().Err(); err != nil {
		fail(w, err)
		return
	}
	partial := path.Join(path.Dir(rel), uploadTempPrefix+rand.Text())
	file, err := root.OpenFile(partial, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o644)
	if err != nil {
		fail(w, err)
		return
	}
	published := false
	defer func() {
		if file != nil {
			_ = file.Close()
		}
		if !published {
			_ = root.Remove(partial)
		}
	}()

	rc := http.NewResponseController(w)
	idle := f.uploadIdleTimeout()
	hard := time.Now().Add(f.uploadMaxDuration())
	firstDeadline := time.Now().Add(idle)
	if firstDeadline.After(hard) {
		firstDeadline = hard
	}
	_ = rc.SetReadDeadline(firstDeadline)

	limited := http.MaxBytesReader(w, r.Body, f.maxUploadBytes())
	reader := &deadlineReader{r: limited, rc: rc, idle: idle, hard: hard}
	_, err = io.Copy(file, reader)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	file = nil
	if err == nil {
		err = r.Context().Err()
	}
	if err == nil {
		if overwrite {
			err = root.Rename(partial, rel)
		} else {
			err = publishNoReplace(root, partial, rel)
		}
	}
	if err != nil {
		fail(w, err)
		return
	}
	published = true
	w.WriteHeader(http.StatusNoContent)
}

func maybeRemoveStaleUpload(root *os.Root, rel string, now time.Time, maxAge time.Duration) {
	info, err := root.Lstat(rel)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return
	}
	if now.Sub(info.ModTime()) >= maxAge {
		_ = root.Remove(rel)
	}
}

// cleanupStaleUploads removes abandoned .upload-* temporary regular files
// older than maxAge across all mounted volumes, strictly within os.OpenRoot.
func cleanupStaleUploads(ctx context.Context, mounts []Mount, maxAge time.Duration) {
	now := time.Now()
	for _, m := range mounts {
		if ctx.Err() != nil {
			return
		}
		if m.Disk == "" {
			continue
		}
		root, err := os.OpenRoot(m.Disk)
		if err != nil {
			continue
		}
		_ = fs.WalkDir(root.FS(), ".", func(rel string, entry fs.DirEntry, walkErr error) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if walkErr == nil && !entry.IsDir() && entry.Type().IsRegular() && strings.HasPrefix(entry.Name(), uploadTempPrefix) {
				maybeRemoveStaleUpload(root, rel, now, maxAge)
			}
			return nil
		})
		_ = root.Close()
	}
}

// openRegularInRoot opens a regular file inside root without following
// symlinks or blocking on FIFOs/devices.
func openRegularInRoot(root *os.Root, name string, flags int) (*os.File, os.FileInfo, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return nil, nil, errNotRegular
	}
	f, err := root.OpenFile(name, flags|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		if errors.Is(err, syscall.ELOOP) {
			return nil, nil, errNotRegular
		}
		return nil, nil, err
	}
	finfo, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, nil, err
	}
	if !finfo.Mode().IsRegular() || !os.SameFile(info, finfo) {
		_ = f.Close()
		return nil, nil, errNotRegular
	}
	return f, finfo, nil
}

func readExitInRoot(root *os.Root, name string) (code int, ok bool, err error) {
	f, _, err := openRegularInRoot(root, name+".exit", os.O_RDONLY)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0, false, nil
		}
		return 0, false, err
	}
	defer func() { _ = f.Close() }()
	raw, err := io.ReadAll(io.LimitReader(f, maxExitFileBytes))
	if err != nil {
		return 0, false, err
	}
	parsed, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		return 0, false, nil
	}
	return parsed, true, nil
}

// readTailRegular reads at most limit trailing bytes from an open regular file.
func readTailRegular(f *os.File, size, limit int64) ([]byte, bool, error) {
	truncated := false
	if size > limit {
		if _, err := f.Seek(size-limit, io.SeekStart); err != nil {
			return nil, false, err
		}
		truncated = true
	}
	data, err := io.ReadAll(io.LimitReader(f, limit))
	if err != nil {
		return nil, false, err
	}
	return data, truncated, nil
}

func (f *Files) isRootTask(name string) bool {
	return f.IsRootTask != nil && f.IsRootTask(name)
}

// openRootTasksDir opens the confined root/ subdirectory inside TasksDir
// without following symlinks. Returns (nil, nil) when root/ does not exist yet.
func openRootTasksDir(root *os.Root) (*os.Root, error) {
	if root == nil {
		return nil, nil
	}
	info, err := root.Lstat("root")
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return nil, errNotRegular
	}
	return root.OpenRoot("root")
}

// TaskStatus is the explicit lifecycle state of a workspace setup task.
type TaskStatus string

const (
	TaskPending   TaskStatus = "pending"
	TaskRunning   TaskStatus = "running"
	TaskSucceeded TaskStatus = "succeeded"
	TaskFailed    TaskStatus = "failed"
)

func classifyTaskStatus(exitCode *int, hasLog bool) TaskStatus {
	if exitCode != nil {
		if *exitCode == 0 {
			return TaskSucceeded
		}
		return TaskFailed
	}
	if hasLog {
		return TaskRunning
	}
	return TaskPending
}

func (f *Files) tasks() []TaskState {
	out := []TaskState{}
	var root, rootSub *os.Root
	if f.TasksDir != "" {
		root, _ = os.OpenRoot(f.TasksDir)
		if root != nil {
			defer func() { _ = root.Close() }()
			if sub, err := openRootTasksDir(root); err == nil && sub != nil {
				rootSub = sub
				defer func() { _ = rootSub.Close() }()
			}
		}
	}
	for _, name := range f.Tasks() {
		isRoot := f.isRootTask(name)
		state := TaskState{Name: name, State: string(TaskPending), Root: isRoot}
		// Root tasks strictly read from root/ and never fall back to the
		// user-writable top-level tasks directory.
		dir := root
		if isRoot {
			dir = rootSub
		}
		if dir == nil {
			out = append(out, state)
			continue
		}
		var exitCode *int
		if code, ok, err := readExitInRoot(dir, name); err == nil && ok {
			exitCode = &code
		}
		hasLog := false
		if logFile, info, err := openRegularInRoot(dir, name+".log", os.O_RDONLY); err == nil {
			hasLog = true
			tail, _, _ := readTailRegular(logFile, info.Size(), logTail)
			_ = logFile.Close()
			state.Log = string(tail)
		} else if prevFile, _, err := openRegularInRoot(dir, name+".log.1", os.O_RDONLY); err == nil {
			hasLog = true
			_ = prevFile.Close()
		}
		state.ExitCode = exitCode
		state.State = string(classifyTaskStatus(exitCode, hasLog))
		out = append(out, state)
	}
	return out
}

func (f *Files) taskLog(name string, tailBytes int64) (TaskLog, error) {
	if f.Tasks == nil || !slices.Contains(f.Tasks(), name) {
		return TaskLog{}, huma.Error404NotFound("no such task")
	}
	isRoot := f.isRootTask(name)
	out := TaskLog{Name: name, State: string(TaskPending), Root: isRoot}
	if f.TasksDir == "" {
		return out, nil
	}
	root, err := os.OpenRoot(f.TasksDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return out, nil
		}
		return TaskLog{}, refused(err)
	}
	defer func() { _ = root.Close() }()

	dir := root
	if isRoot {
		sub, err := openRootTasksDir(root)
		if err != nil {
			if errors.Is(err, errNotRegular) {
				return TaskLog{}, huma.Error403Forbidden("invalid root task directory")
			}
			return TaskLog{}, refused(err)
		}
		if sub == nil {
			return out, nil
		}
		defer func() { _ = sub.Close() }()
		dir = sub
	}

	var exitCode *int
	if code, ok, err := readExitInRoot(dir, name); err != nil {
		if errors.Is(err, errNotRegular) {
			return TaskLog{}, huma.Error403Forbidden("invalid task state file")
		}
		return TaskLog{}, refused(err)
	} else if ok {
		exitCode = &code
	}

	limit := tailBytes
	if limit <= 0 || limit > maxTaskLogBytes {
		limit = maxTaskLogBytes
	}

	currFile, currInfo, currErr := openRegularInRoot(dir, name+".log", os.O_RDONLY)
	if currErr != nil && !errors.Is(currErr, os.ErrNotExist) {
		if errors.Is(currErr, errNotRegular) {
			return TaskLog{}, huma.Error403Forbidden("invalid task log file")
		}
		return TaskLog{}, refused(currErr)
	}
	if currFile != nil {
		defer func() { _ = currFile.Close() }()
	}

	prevFile, prevInfo, prevErr := openRegularInRoot(dir, name+".log.1", os.O_RDONLY)
	if prevErr != nil && !errors.Is(prevErr, os.ErrNotExist) {
		if errors.Is(prevErr, errNotRegular) {
			return TaskLog{}, huma.Error403Forbidden("invalid task log file")
		}
		return TaskLog{}, refused(prevErr)
	}
	if prevFile != nil {
		defer func() { _ = prevFile.Close() }()
	}

	out.ExitCode = exitCode
	out.State = string(classifyTaskStatus(exitCode, currFile != nil || prevFile != nil))

	var currData []byte
	if currFile != nil {
		var trunc bool
		currData, trunc, err = readTailRegular(currFile, currInfo.Size(), limit)
		if err != nil {
			return TaskLog{}, refused(err)
		}
		if trunc {
			out.Truncated = true
		}
	}

	rem := limit - int64(len(currData))
	if prevFile != nil {
		if rem <= 0 {
			if prevInfo.Size() > 0 {
				out.Truncated = true
			}
		} else {
			prevData, trunc, err := readTailRegular(prevFile, prevInfo.Size(), rem)
			if err != nil {
				return TaskLog{}, refused(err)
			}
			if trunc {
				out.Truncated = true
			}
			if len(prevData) > 0 {
				combined := make([]byte, 0, len(prevData)+len(currData))
				combined = append(combined, prevData...)
				combined = append(combined, currData...)
				out.Log = string(combined)
				return out, nil
			}
		}
	}
	out.Log = string(currData)
	return out, nil
}
