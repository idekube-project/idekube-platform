package sidecar

import (
	"cmp"
	"context"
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
	// configuration, so that it starts without its variables rather than
	// not at all when the control plane is out of reach.
	patience = 20 * time.Second
	// What a pushed configuration may weigh.
	maxConfig = 4 << 20
	// A task's log is rotated past this size, keeping one older part.
	maxLog = 4 << 20
	// What the sidecar serves its agent, apart from what the gateway routes.
	agentPrefix = "/agent/v1"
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
	// Mount paths of the workspace's volumes, which the sidecar serves.
	Mounts []string
	Listen string
	// Where the sidecar serves /agent/v1 over mTLS when TLSDir is set.
	AgentListen string
	// Directory holding ca.crt, tls.crt and tls.key for the agent mTLS listener.
	// When set, /agent/v1 is served exclusively over mTLS on AgentListen.
	TLSDir  string
	Version string
	Log     *slog.Logger
}

// Sidecar is told by its worker's agent what to write, and makes no request
// of its own: what it may do reaches no further than its workspace.
type Sidecar struct {
	Options
	started time.Time
	mu      sync.Mutex
	// The revision of what was applied in this process, 0 before anything was.
	// Starting at 0 ensures the agent re-pushes configuration into memory after
	// a sidecar restart.
	revision  atomic.Int64
	tasks     atomic.Pointer[[]string]
	httpAddr  atomic.Pointer[string]
	agentAddr atomic.Pointer[string]
	git       *gitCredStore
	peerUIDFn func(*net.UnixConn) (uint32, error)
}

func New(o Options) *Sidecar {
	return &Sidecar{Options: o, started: time.Now(), git: newGitCredStore(o.Dir, o.TasksDir, o.Mounts)}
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
	if err := write(filepath.Join(s.Dir, "git-credential.sh"), GitCredentialHelper, 0o755); err != nil {
		return err
	}
	if err := write(filepath.Join(s.Dir, "mounts"), MountsList(s.Mounts), 0o644); err != nil {
		return err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.healthz)
	if s.TLSDir == "" {
		mux.HandleFunc("GET "+agentPrefix+"/revision", s.agent(s.current))
		mux.HandleFunc("PUT "+agentPrefix+"/config", s.agent(s.configure))
	}
	files := &Files{Mounts: s.Mounts, Token: s.Token, TasksDir: s.TasksDir, Tasks: s.taskNames}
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
		case <-ctx.Done():
			return shutdownAll()
		}
	}
}

func (s *Sidecar) taskNames() []string {
	if names := s.tasks.Load(); names != nil {
		return *names
	}
	return nil
}

// healthz lets the workspace's container start once the configuration is
// written, or once it has waited long enough for it.
func (s *Sidecar) healthz(w http.ResponseWriter, _ *http.Request) {
	if s.revision.Load() == 0 && time.Since(s.started) < patience {
		http.Error(w, "waiting for the configuration", http.StatusServiceUnavailable)
		return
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
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxConfig))
	if err != nil {
		http.Error(w, err.Error(), http.StatusRequestEntityTooLarge)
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
			s.Log.Error("writing the configuration failed", "error", err)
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
func (s *Sidecar) rotate() {
	logs, _ := filepath.Glob(filepath.Join(s.TasksDir, "*.log"))
	for _, log := range logs {
		info, err := os.Stat(log)
		if err != nil || !info.Mode().IsRegular() || info.Size() <= maxLog {
			continue
		}
		if err := copyFile(log, log+".1"); err != nil {
			s.Log.Warn("rotating a task's log failed", "log", log, "error", err)
			continue
		}
		if err := os.Truncate(log, 0); err != nil {
			s.Log.Warn("rotating a task's log failed", "log", log, "error", err)
		}
	}
}

func copyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.Create(to)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

// apply writes the configuration where the hook and the shells read it.
func (s *Sidecar) apply(cfg *workerv1.SidecarConfig) error {
	current, _ := Supervisor(cfg.Env, false)
	older, left := Supervisor(cfg.Env, true)
	if len(left) > 0 {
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
		{"provision.sh", Provision(cfg.Provision, s.AgentURL, s.Workspace), 0o755},
		{"tasks.sh", Tasks(cfg.Provision, cfg.Tasks, s.AgentURL, s.Workspace), 0o755},
	}
	for _, f := range files {
		if err := write(filepath.Join(s.Dir, f.name), f.content, f.mode); err != nil {
			return err
		}
	}
	s.gitStore().update(cfg)
	names := make([]string, 0, len(cfg.Provision)+len(cfg.Tasks))
	for _, p := range cfg.Provision {
		names = append(names, p.Id)
	}
	for _, t := range cfg.Tasks {
		names = append(names, t.Name)
	}
	s.tasks.Store(&names)
	// The revision is written last: the tasks start once it is.
	if err := write(filepath.Join(s.Dir, "revision"), strconv.FormatInt(cfg.Revision, 10), 0o644); err != nil {
		return err
	}
	s.revision.Store(cfg.Revision)
	s.Log.Info("configuration written", "revision", cfg.Revision, "variables", len(cfg.Env), "tasks", len(cfg.Tasks))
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
