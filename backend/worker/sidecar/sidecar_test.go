package sidecar

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
)

// Only the agent configures the sidecar, with the token only they hold; what
// a newer control plane adds is ignored, an older revision is left, and the
// revision outlives a restart of the sidecar.
func TestOnlyTheAgentConfiguresTheSidecar(t *testing.T) {
	dir, tasks := t.TempDir(), t.TempDir()
	s := New(Options{Dir: dir, TasksDir: tasks, Token: "access", AgentToken: "agent", Listen: "127.0.0.1:0",
		Log: slog.New(slog.DiscardHandler)})
	mux := http.NewServeMux()
	mux.HandleFunc("GET /revision", s.agent(s.current))
	mux.HandleFunc("PUT /config", s.agent(s.configure))
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	for _, sub := range []string{"ssh", "git"} {
		if err := os.Mkdir(filepath.Join(dir, sub), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	push := func(token, body string) (int, string) {
		t.Helper()
		request, _ := http.NewRequestWithContext(t.Context(), http.MethodPut, server.URL+"/config", strings.NewReader(body))
		request.Header.Set("Authorization", "Bearer "+token)
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = response.Body.Close() }()
		raw, _ := io.ReadAll(response.Body)
		return response.StatusCode, strings.TrimSpace(string(raw))
	}
	if status, _ := push("access", `{"revision":"7"}`); status != http.StatusForbidden {
		t.Fatalf("the workspace's own token configured the sidecar: %d", status)
	}
	if status, body := push("agent", `{"revision":"7","env":{"A":"1"},"addedLater":[{"id":"x"}]}`); status != http.StatusOK || body != `{"revision":7}` {
		t.Fatalf("got %d %s", status, body)
	}
	if status, body := push("agent", `{"revision":"5","env":{"A":"old"}}`); status != http.StatusOK || body != `{"revision":7}` {
		t.Fatalf("got %d %s", status, body)
	}
	if raw, _ := os.ReadFile(filepath.Join(dir, "env.sh")); !strings.Contains(string(raw), "A='1'") {
		t.Fatalf("an older revision was written: %s", raw)
	}
	restarted := New(Options{Dir: dir, TasksDir: tasks, Listen: "127.0.0.1:0", Log: slog.New(slog.DiscardHandler)})
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- restarted.Run(ctx) }()
	for deadline := time.Now().Add(5 * time.Second); restarted.revision.Load() != 7; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("a restarted sidecar forgot its revision")
		}
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

// A task's log is kept under its bound, with one older part.
func TestATasksLogIsRotated(t *testing.T) {
	tasks := t.TempDir()
	log := filepath.Join(tasks, "serve.log")
	if err := os.WriteFile(log, make([]byte, maxLog+1), 0o644); err != nil {
		t.Fatal(err)
	}
	New(Options{TasksDir: tasks, Log: slog.New(slog.DiscardHandler)}).rotate()
	if info, _ := os.Stat(log); info.Size() != 0 {
		t.Fatalf("still %d bytes", info.Size())
	}
	if info, err := os.Stat(log + ".1"); err != nil || info.Size() != maxLog+1 {
		t.Fatalf("got %v, %v", info, err)
	}
}

func TestGitCredentialsAreForTheUserAlone(t *testing.T) {
	dir := t.TempDir()
	for _, sub := range []string{"ssh", "git"} {
		if err := os.Mkdir(filepath.Join(dir, sub), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	s := New(Options{Dir: dir, Mounts: []string{"/home/idekube", "/mnt/data"}, Log: slog.New(slog.DiscardHandler)})
	if err := s.apply(&workerv1.SidecarConfig{
		GitCredentials: "https://alice:t0ken@git.example.org\n",
		GitIdentity:    &workerv1.GitIdentity{Name: "Alice", Email: "alice@example.org"},
	}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "git", "credentials")
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("got %v, %v", info, err)
	}
	if raw, _ := os.ReadFile(path); string(raw) != "https://alice:t0ken@git.example.org\n" {
		t.Errorf("got %q", raw)
	}
	cfgPath := filepath.Join(dir, "gitconfig")
	cfgInfo, err := os.Stat(cfgPath)
	if err != nil || cfgInfo.Mode().Perm() != 0o644 {
		t.Fatalf("gitconfig mode: %v, %v", cfgInfo, err)
	}
	if raw, _ := os.ReadFile(cfgPath); !strings.Contains(string(raw), `name = "Alice"`) || !strings.Contains(string(raw), `email = "alice@example.org"`) {
		t.Errorf("gitconfig = %q", raw)
	}
}

func TestSidecarRunInstallsGitHelperAndMountsList(t *testing.T) {
	dir, tasks := t.TempDir(), t.TempDir()
	s := New(Options{
		Dir: dir, TasksDir: tasks, Mounts: []string{"/home/idekube", "/mnt/data"},
		Listen: "127.0.0.1:0", Log: slog.New(slog.DiscardHandler),
	})
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx) }()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(filepath.Join(dir, "mounts")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for sidecar startup files")
		}
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	helperInfo, err := os.Stat(filepath.Join(dir, "git-credential.sh"))
	if err != nil || helperInfo.Mode().Perm() != 0o755 {
		t.Fatalf("git-credential.sh = %v, %v", helperInfo, err)
	}
	rawMounts, err := os.ReadFile(filepath.Join(dir, "mounts"))
	if err != nil || string(rawMounts) != "/home/idekube\n/mnt/data\n" {
		t.Fatalf("mounts = %q, %v", rawMounts, err)
	}
}

func TestTheSSHClientReachesThePeersWithTheirIdentity(t *testing.T) {
	dir := t.TempDir()
	for _, sub := range []string{"ssh", "git"} {
		if err := os.Mkdir(filepath.Join(dir, sub), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	s := New(Options{Dir: dir, Log: slog.New(slog.DiscardHandler)})
	if err := s.apply(&workerv1.SidecarConfig{Ssh: &workerv1.SshClient{
		Identity: "-----BEGIN OPENSSH PRIVATE KEY-----\n",
		Hosts: []*workerv1.SshHost{
			{Alias: "node-1", Hostname: "ws-b-0.ws-b"}, {Alias: "node-2", Hostname: "ws-c-0.ws-c"},
		},
	}}); err != nil {
		t.Fatal(err)
	}
	key := filepath.Join(dir, "ssh", "id_idekube")
	if info, err := os.Stat(key); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("the identity is %v, %v", info, err)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, "ssh", "config"))
	want := "Host node-1\n  HostName ws-b-0.ws-b\n  IdentityFile " + key + "\n"
	if !strings.HasPrefix(string(raw), want) {
		t.Errorf("got %q", raw)
	}
	if hosts, _ := os.ReadFile(filepath.Join(dir, "ssh", "hosts")); string(hosts) != "node-1\nnode-2\n" {
		t.Errorf("the hostfile holds %q", hosts)
	}
}
