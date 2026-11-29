package sidecar

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"google.golang.org/protobuf/encoding/protojson"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/worker"
)

const (
	// The workspace's container waits this long at most for the first
	// configuration, so that dense startup bursts finish before opening
	// /healthz while still starting if the control plane is unreachable.
	defaultPatience = 60 * time.Second
	// What a pushed configuration may weigh.
	maxConfig = 4 << 20
	// A task's log is rotated past this size, keeping one older part.
	maxLog = 4 << 20
	// What the sidecar serves its agent, apart from what the gateway routes.
	agentPrefix = "/agent/v1"
	// How often stale orphan .upload-* files are swept from mounted volumes.
	uploadSweepInterval = 15 * time.Minute
	// Maximum age after which an abandoned .upload-* file is removed.
	defaultStaleUploadAge = time.Hour
)

type Options struct {
	// Where the worker's agent serves sidecars; the workspace's tasks ask it
	// for what they fetch.
	AgentURL  string
	Workspace string
	// The workspace's access token, which the gateway adds to what it routes here.
	Token string
	// What only the agent holds: it alone may configure the sidecar.
	AgentToken string
	// Shared with the workspace's container, which mounts it read-only.
	Dir string
	// Where the workspace's tasks leave their output.
	TasksDir string
	// Legacy mount paths of the workspace's volumes when VolumeMounts is unset.
	Mounts []string
	// Explicit mapping from workspace virtual mount paths to sidecar disk paths.
	VolumeMounts []Mount
	// How long /healthz waits for initial configuration before opening; 0 uses defaultPatience.
	Patience time.Duration
	Listen   string
	// Where the sidecar serves /agent/v1 over mTLS when TLSDir is set.
	AgentListen string
	// Directory holding ca.crt, tls.crt and tls.key for the agent mTLS listener.
	// When set, /agent/v1 is served exclusively over mTLS on AgentListen.
	TLSDir  string
	Version string
	Log     *slog.Logger
}

type taskIndex struct {
	names []string
	root  map[string]bool
}

// Sidecar is told by its worker's agent what to write, and makes no request
// of its own: what it may do reaches no further than its workspace.
type Sidecar struct {
	Options
	started          time.Time
	mu               sync.Mutex
	unconfiguredWarn sync.Once
	// The revision of what was applied in this process, 0 before anything was.
	// Starting at 0 ensures the agent re-pushes configuration into memory after
	// a sidecar restart.
	revision  atomic.Int64
	tasks     atomic.Pointer[taskIndex]
	httpAddr  atomic.Pointer[string]
	agentAddr atomic.Pointer[string]
	git       *gitCredStore
	clones    *cloneOnlyRunner
	peerUIDFn func(*net.UnixConn) (uint32, error)
}

func New(o Options) *Sidecar {
	started := time.Now()
	mounts := normalizeMounts(o.VolumeMounts, o.Mounts)
	return &Sidecar{
		Options: o,
		started: started,
		git:     newGitCredStore(),
		clones:  newCloneOnlyRunner(o.Dir, o.TasksDir, mounts, started, o.Log),
	}
}

func (s *Sidecar) cloneRunner() *cloneOnlyRunner {
	if s.clones == nil {
		s.clones = newCloneOnlyRunner(s.Dir, s.TasksDir, normalizeMounts(s.VolumeMounts, s.Mounts), s.started, s.Log)
	}
	return s.clones
}

// HTTPAddr returns the bound address of the plain HTTP listener once started.
func (s *Sidecar) HTTPAddr() string {
	if addr := s.httpAddr.Load(); addr != nil {
		return *addr
	}
	return ""
}

// AgentAddr returns the bound address of the mTLS agent listener once started.
func (s *Sidecar) AgentAddr() string {
	if addr := s.agentAddr.Load(); addr != nil {
		return *addr
	}
	return ""
}

// Run installs the startup hook and serves the agent, the probes, the git
// credential socket and the gateway until ctx ends; it keeps the tasks' logs
// bounded meanwhile.
func (s *Sidecar) Run(ctx context.Context) error {
	s.cloneRunner().bindContext(ctx)
	defer s.cloneRunner().closeAndWait()

	if err := os.MkdirAll(filepath.Join(s.Dir, "ssh"), 0o755); err != nil {
		return err
	}
	// Remove any legacy on-disk credential file left by an earlier sidecar.
	_ = os.Remove(filepath.Join(s.Dir, "git", "credentials"))
	if err := write(filepath.Join(s.Dir, "hook.sh"), Hook, 0o755); err != nil {
		return err
	}
	if err := write(filepath.Join(s.Dir, "run-tasks.sh"), RunTasks, 0o755); err != nil {
		return err
	}
	if err := write(filepath.Join(s.Dir, "run-root-tasks.sh"), RunRootTasks, 0o755); err != nil {
		return err
	}
	if err := write(filepath.Join(s.Dir, "git-credential.sh"), GitCredentialHelper, 0o755); err != nil {
		return err
	}
	if err := write(filepath.Join(s.Dir, "mounts"), MountsList(virtualMountPaths(s.VolumeMounts, s.Mounts)), 0o644); err != nil {
		return err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.healthz)
	if s.TLSDir == "" {
		mux.HandleFunc("GET "+agentPrefix+"/revision", s.agent(s.current))
		mux.HandleFunc("PUT "+agentPrefix+"/config", s.agent(s.configure))
	}
	files := &Files{
		Mounts: s.Mounts, VolumeMounts: s.VolumeMounts, Token: s.Token, TasksDir: s.TasksDir,
		Tasks: s.taskNames, IsRootTask: s.isRootTask,
	}
	served := http.NewServeMux()
	files.Routes(API(served, s.Version), served)
	mux.Handle(Prefix+"/", files.Guard(served))

	var lc net.ListenConfig
	httpLn, err := lc.Listen(ctx, "tcp", s.Listen)
	if err != nil {
		return fmt.Errorf("listening on %s: %w", s.Listen, err)
	}
	boundHTTP := httpLn.Addr().String()
	s.httpAddr.Store(&boundHTTP)

	server := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    64 << 10,
	}

	var agentServer *http.Server
	var agentLn net.Listener
	if s.TLSDir != "" {
		loader, err := newTLSLoader(s.TLSDir, s.Log)
		if err != nil {
			_ = httpLn.Close()
			return fmt.Errorf("initializing sidecar mTLS: %w", err)
		}
		agentListen := cmp.Or(s.AgentListen, fmt.Sprintf(":%d", worker.SidecarAgentPort))
		tcpLn, err := lc.Listen(ctx, "tcp", agentListen)
		if err != nil {
			_ = httpLn.Close()
			return fmt.Errorf("listening on %s: %w", agentListen, err)
		}
		boundAgent := tcpLn.Addr().String()
		s.agentAddr.Store(&boundAgent)
		agentLn = tls.NewListener(tcpLn, loader.serverTLSConfig())
		agentMux := http.NewServeMux()
		agentMux.HandleFunc("GET "+agentPrefix+"/revision", s.agent(s.current))
		agentMux.HandleFunc("PUT "+agentPrefix+"/config", s.agent(s.configure))
		agentServer = &http.Server{
			Handler:           agentMux,
			ReadHeaderTimeout: 10 * time.Second,
			ReadTimeout:       15 * time.Second,
			WriteTimeout:      15 * time.Second,
			IdleTimeout:       2 * time.Minute,
			MaxHeaderBytes:    64 << 10,
		}
	}

	gitSrv, gitErrs, sockPath, err := s.startGitIPC(ctx)
	if err != nil {
		_ = httpLn.Close()
		if agentLn != nil {
			_ = agentLn.Close()
		}
		return err
	}
	defer func() { _ = os.Remove(sockPath) }()

	// Sweep orphan .upload-* files left behind by an earlier sidecar crash
	// without delaying startup.
	mounts := normalizeMounts(s.VolumeMounts, s.Mounts)
	sweepDone := make(chan struct{})
	go func() {
		defer close(sweepDone)
		cleanupStaleUploads(ctx, mounts, defaultStaleUploadAge)
	}()

	listening := make(chan error, 2)
	go func() {
		if err := server.Serve(httpLn); err != nil && !errors.Is(err, http.ErrServerClosed) {
			listening <- err
		}
	}()
	if agentServer != nil {
		go func() {
			if err := agentServer.Serve(agentLn); err != nil && !errors.Is(err, http.ErrServerClosed) {
				listening <- err
			}
		}()
	}

	shutdownAll := func() error {
		shutdown, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		err := errors.Join(gitSrv.Shutdown(shutdown), server.Shutdown(shutdown))
		if agentServer != nil {
			err = errors.Join(err, agentServer.Shutdown(shutdown))
		}
		return err
	}

	rotate := time.NewTicker(30 * time.Second)
	defer rotate.Stop()
	sweep := time.NewTicker(uploadSweepInterval)
	defer sweep.Stop()
	for {
		select {
		case err := <-listening:
			_ = shutdownAll()
			return fmt.Errorf("serving: %w", err)
		case err := <-gitErrs:
			_ = shutdownAll()
			return fmt.Errorf("git ipc: %w", err)
		case <-rotate.C:
			s.rotate()
		case <-sweep.C:
			cleanupStaleUploads(ctx, mounts, defaultStaleUploadAge)
		case <-ctx.Done():
			err := shutdownAll()
			<-sweepDone
			return err
		}
	}
}

func (s *Sidecar) taskNames() []string {
	if idx := s.tasks.Load(); idx != nil {
		return idx.names
	}
	return nil
}

func (s *Sidecar) isRootTask(name string) bool {
	if idx := s.tasks.Load(); idx != nil {
		return idx.root[name]
	}
	return false
}

func (s *Sidecar) patience() time.Duration {
	if s.Patience > 0 {
		return s.Patience
	}
	return defaultPatience
}

// healthz lets the workspace's container start once the configuration is
// written, or once it has waited long enough for it.
func (s *Sidecar) healthz(w http.ResponseWriter, _ *http.Request) {
	if s.revision.Load() == 0 {
		wait := s.patience()
		if time.Since(s.started) < wait {
			http.Error(w, "waiting for the configuration", http.StatusServiceUnavailable)
			return
		}
		s.unconfiguredWarn.Do(func() {
			if s.Log != nil {
				s.Log.Warn("starting workspace without configuration after waiting", "waited", wait)
			}
		})
	}
	_, _ = w.Write([]byte("ok"))
}

// agent serves only the agent, which proves itself with the token only it
// and the sidecar hold: not the workspace's, which any of its shells reads.
func (s *Sidecar) agent(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if s.AgentToken == "" || subtle.ConstantTimeCompare([]byte(token), []byte(s.AgentToken)) != 1 {
			http.Error(w, "not the agent", http.StatusForbidden)
			return
		}
		next(w, r)
	}
}

// Revision is what the sidecar tells its agent it has.
type Revision struct {
	Revision int64 `json:"revision"`
}

func (s *Sidecar) current(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(Revision{Revision: s.revision.Load()})
}

// configure writes what the agent pushed, unless it is older than what was.
func (s *Sidecar) configure(w http.ResponseWriter, r *http.Request) {
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Now().Add(15 * time.Second))
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxConfig))
	if err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			http.Error(w, err.Error(), http.StatusRequestEntityTooLarge)
			return
		}
		if netErr, ok := errors.AsType[net.Error](err); ok && netErr.Timeout() {
			http.Error(w, "request timed out", http.StatusRequestTimeout)
			return
		}
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	cfg := &workerv1.SidecarConfig{}
	if err := newer.Unmarshal(body, cfg); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if cfg.Revision > s.revision.Load() {
		if err := s.apply(cfg); err != nil {
			if s.Log != nil {
				s.Log.Error("writing the configuration failed", "error", err)
			}
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}
	s.current(w, r)
}

// A sidecar lives as long as its workspace runs, through upgrades of the
// control plane that add to what it is sent.
var newer = protojson.UnmarshalOptions{DiscardUnknown: true}

// rotate keeps every task's log under maxLog, with one older part: a
// chatty task must not fill the directory, which would evict the pod.
// Tasks append, so a log truncated under them goes on from its start.
// Everything runs inside os.OpenRoot(s.TasksDir) without following symlinks,
// copying only the tail maxLog bytes via an atomic temp file + rename.
func (s *Sidecar) rotate() {
	if s.TasksDir == "" {
		return
	}
	root, err := os.OpenRoot(s.TasksDir)
	if err != nil {
		return
	}
	defer func() { _ = root.Close() }()
	dir, err := root.Open(".")
	if err != nil {
		return
	}
	entries, err := dir.ReadDir(-1)
	_ = dir.Close()
	if err != nil {
		return
	}
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".log") {
			continue
		}
		if entry.Type()&os.ModeSymlink != 0 || !entry.Type().IsRegular() {
			if s.Log != nil {
				s.Log.Warn("refusing to rotate non-regular task log", "log", name)
			}
			continue
		}
		if err := s.rotateOne(root, name); err != nil && s.Log != nil {
			s.Log.Warn("rotating a task's log failed", "log", name, "error", err)
		}
	}
}

func (s *Sidecar) rotateOne(root *os.Root, name string) error {
	f, info, err := openRegularInRoot(root, name, os.O_RDWR)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	defer func() { _ = f.Close() }()
	if info.Size() <= maxLog {
		return nil
	}
	if _, err := f.Seek(info.Size()-maxLog, io.SeekStart); err != nil {
		return err
	}
	target := name + ".1"
	if prevInfo, err := root.Lstat(target); err == nil && (prevInfo.Mode()&os.ModeSymlink != 0 || !prevInfo.Mode().IsRegular()) {
		if s.Log != nil {
			s.Log.Warn("refusing to follow non-regular rotated task log target", "target", target)
		}
		return errNotRegular
	}
	tmp := ".rotate-" + rand.Text()
	out, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	renamed := false
	defer func() {
		if out != nil {
			_ = out.Close()
		}
		if !renamed {
			_ = root.Remove(tmp)
		}
	}()
	if _, err := io.Copy(out, io.LimitReader(f, maxLog)); err != nil {
		return err
	}
	if err := out.Close(); err != nil {
		out = nil
		return err
	}
	out = nil
	if err := root.Rename(tmp, target); err != nil {
		return err
	}
	renamed = true
	return f.Truncate(0)
}

// apply writes the configuration where the hook and the shells read it.
func (s *Sidecar) apply(cfg *workerv1.SidecarConfig) error {
	current, _ := Supervisor(cfg.Env, false)
	older, left := Supervisor(cfg.Env, true)
	if len(left) > 0 && s.Log != nil {
		s.Log.Warn("variables only shells get: supervisord up to 4.3 cannot express their values", "variables", left)
	}
	files := []struct {
		name    string
		content string
		mode    os.FileMode
	}{
		{"env.sh", Env(cfg.Env), 0o644},
		{"environment", Session(cfg.Env), 0o644},
		{"supervisord.conf", current, 0o644},
		{"supervisord-4.3.conf", older, 0o644},
		{"ssh/authorized_keys", cfg.AuthorizedKeys, 0o644},
		{"gitconfig", GitConfig(cfg.GetGitIdentity()), 0o644},
		{"ssh/id_idekube", cfg.GetSsh().GetIdentity(), 0o600},
		{"ssh/config", SSHConfig(cfg.GetSsh(), filepath.Join(s.Dir, "ssh/id_idekube")), 0o644},
		{"ssh/hosts", Hosts(cfg.GetSsh()), 0o644},
		{"sidecar-steps", SidecarStepsList(cfg.Provision), 0o644},
		{"provision.sh", Provision(cfg.Provision, s.AgentURL, s.Workspace), 0o755},
		{"tasks.sh", Tasks(cfg.Provision, cfg.Tasks, s.AgentURL, s.Workspace), 0o755},
		{"root-init.sh", RootInitTasks(cfg.Tasks), 0o755},
		{"root-tasks.sh", RootCommandTasks(cfg.Tasks), 0o755},
	}
	for _, f := range files {
		if err := write(filepath.Join(s.Dir, f.name), f.content, f.mode); err != nil {
			return err
		}
	}
	s.gitStore().update(cfg)
	s.cloneRunner().sync(cfg)
	idx := &taskIndex{
		names: make([]string, 0, len(cfg.Provision)+len(cfg.Tasks)),
		root:  map[string]bool{},
	}
	for _, p := range cfg.Provision {
		idx.names = append(idx.names, p.Id)
	}
	for _, t := range cfg.Tasks {
		idx.names = append(idx.names, t.Name)
		if t.GetRoot() {
			idx.root[t.Name] = true
		}
	}
	s.tasks.Store(idx)
	// The revision is written last: the tasks start once it is.
	if err := write(filepath.Join(s.Dir, "revision"), strconv.FormatInt(cfg.Revision, 10), 0o644); err != nil {
		return err
	}
	s.revision.Store(cfg.Revision)
	if s.Log != nil {
		s.Log.Info("configuration written", "revision", cfg.Revision, "variables", len(cfg.Env), "tasks", len(cfg.Tasks))
	}
	return nil
}

// write replaces a file at once, so that no reader sees half of it.
func write(path, content string, mode os.FileMode) error {
	temporary, err := os.CreateTemp(filepath.Dir(path), ".write-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(temporary.Name()) }()
	if _, err := temporary.WriteString(content); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Chmod(mode); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	return os.Rename(temporary.Name(), path)
}
