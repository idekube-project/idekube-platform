package sidecar

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"time"

	"google.golang.org/protobuf/encoding/protojson"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
)

const (
	// The workspace's container waits this long at most for the first
	// configuration, so that it starts without its variables rather than
	// not at all when the control plane is out of reach.
	patience   = 20 * time.Second
	minBackoff = time.Second
	maxBackoff = 30 * time.Second
	// The agent holds a request this long for a change, so the client waits longer.
	pollTimeout = 90 * time.Second
)

type Options struct {
	// Where the worker's agent serves sidecars.
	AgentURL  string
	Workspace string
	// The workspace's access token, which proves to the agent who is asking.
	Token string
	// Shared with the workspace's container, which mounts it read-only.
	Dir string
	// Where the workspace's tasks leave their output.
	TasksDir string
	// Mount paths of the workspace's volumes, which the sidecar serves.
	Mounts  []string
	Listen  string
	Version string
	Log     *slog.Logger
}

type Sidecar struct {
	Options
	client  *http.Client
	started time.Time
	ready   atomic.Bool
	tasks   atomic.Pointer[[]string]
}

func New(o Options) *Sidecar {
	return &Sidecar{Options: o, client: &http.Client{Timeout: pollTimeout}, started: time.Now()}
}

// Run installs the startup hook, serves the probes and keeps the shared
// directory up to date until ctx ends.
func (s *Sidecar) Run(ctx context.Context) error {
	if err := os.MkdirAll(filepath.Join(s.Dir, "ssh"), 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(s.Dir, "git"), 0o700); err != nil {
		return err
	}
	if err := write(filepath.Join(s.Dir, "hook.sh"), Hook, 0o755); err != nil {
		return err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.healthz)
	files := &Files{Mounts: s.Mounts, Token: s.Token, TasksDir: s.TasksDir, Tasks: s.taskNames}
	served := http.NewServeMux()
	files.Routes(API(served, s.Version), served)
	mux.Handle(Prefix+"/", files.Guard(served))
	server := &http.Server{Addr: s.Listen, Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		if err := server.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
			s.Log.Error("serving failed", "error", err)
		}
	}()
	s.follow(ctx)
	shutdown, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return server.Shutdown(shutdown)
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
	if !s.ready.Load() && time.Since(s.started) < patience {
		http.Error(w, "waiting for the configuration", http.StatusServiceUnavailable)
		return
	}
	_, _ = w.Write([]byte("ok"))
}

func (s *Sidecar) follow(ctx context.Context) {
	after := ""
	backoff := minBackoff
	for ctx.Err() == nil {
		cfg, err := s.fetch(ctx, after)
		if err == nil && cfg != nil {
			err = s.apply(cfg)
		}
		if err != nil {
			if ctx.Err() == nil {
				s.Log.Warn("following the configuration failed", "error", err, "retry_in", backoff)
			}
			select {
			case <-ctx.Done():
			case <-time.After(backoff):
			}
			backoff = min(2*backoff, maxBackoff)
			continue
		}
		backoff = minBackoff
		if cfg != nil {
			after = strconv.FormatInt(cfg.Revision, 10)
			s.ready.Store(true)
		}
	}
}

// fetch asks the agent for the configuration once it is newer than after;
// nil means that it did not change while the agent held the request.
func (s *Sidecar) fetch(ctx context.Context, after string) (*workerv1.SidecarConfig, error) {
	query := url.Values{"workspace": {s.Workspace}}
	if after != "" {
		query.Set("after", after)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, s.AgentURL+"/v1/sidecar/config?"+query.Encode(), nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Authorization", "Bearer "+s.Token)
	response, err := s.client.Do(request)
	if err != nil {
		return nil, err
	}
	defer func() { _ = response.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(response.Body, 4<<20))
	switch {
	case err != nil:
		return nil, err
	case response.StatusCode == http.StatusNotModified:
		return nil, nil
	case response.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("the agent answered %s: %s", response.Status, body)
	}
	cfg := &workerv1.SidecarConfig{}
	return cfg, newer.Unmarshal(body, cfg)
}

// A sidecar lives as long as its workspace runs, through upgrades of the
// control plane that add to what it is sent.
var newer = protojson.UnmarshalOptions{DiscardUnknown: true}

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
		// Readable by the workspace's user, who is the sidecar's.
		{"git/credentials", cfg.GitCredentials, 0o600},
		{"tasks.sh", Tasks(cfg.Provision, cfg.Tasks, s.AgentURL, s.Workspace), 0o755},
	}
	for _, f := range files {
		if err := write(filepath.Join(s.Dir, f.name), f.content, f.mode); err != nil {
			return err
		}
	}
	names := make([]string, 0, len(cfg.Provision)+len(cfg.Tasks))
	for _, p := range cfg.Provision {
		names = append(names, p.Id)
	}
	for _, t := range cfg.Tasks {
		names = append(names, t.Name)
	}
	s.tasks.Store(&names)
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
