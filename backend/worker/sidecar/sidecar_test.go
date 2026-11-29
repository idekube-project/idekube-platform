package sidecar

import (
	"context"
	"io"
	"log/slog"
	"net"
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
// a newer control plane adds is ignored, an older revision is left, and a
// restarted sidecar starts at revision 0 so the agent immediately re-pushes
// in-memory state (git credentials and task names).
func TestOnlyTheAgentConfiguresTheSidecar(t *testing.T) {
	dir, tasks := t.TempDir(), t.TempDir()
	s := New(Options{Dir: dir, TasksDir: tasks, Token: "access", AgentToken: "agent", Listen: "127.0.0.1:0",
		Log: slog.New(slog.DiscardHandler)})
	mux := http.NewServeMux()
	mux.HandleFunc("GET /revision", s.agent(s.current))
	mux.HandleFunc("PUT /config", s.agent(s.configure))
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	if err := os.Mkdir(filepath.Join(dir, "ssh"), 0o700); err != nil {
		t.Fatal(err)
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
	// A restarted sidecar keeps revision=0 in memory even though <dir>/revision
	// still holds "7" from the previous process, prompting the agent to re-push.
	restarted := New(Options{Dir: dir, TasksDir: tasks, AgentToken: "agent", Listen: "127.0.0.1:0", Log: slog.New(slog.DiscardHandler)})
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- restarted.Run(ctx) }()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(filepath.Join(dir, "git.sock")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for restarted sidecar git.sock")
		}
	}
	if got := restarted.revision.Load(); got != 0 {
		t.Fatalf("restarted sidecar revision = %d, want 0 so agent re-pushes in-memory state", got)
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
	if info, err := os.Stat(log + ".1"); err != nil || info.Size() != maxLog {
		t.Fatalf("got %v, %v", info, err)
	}
}

func unixHTTPClient(sockPath string) *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, "unix", sockPath)
			},
		},
	}
}

func TestGitCredentialsLiveInMemoryOverUDSAndNeverTouchDisk(t *testing.T) {
	dir, tasks := t.TempDir(), t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "ssh"), 0o700); err != nil {
		t.Fatal(err)
	}
	s := New(Options{Dir: dir, TasksDir: tasks, Mounts: []string{"/home/idekube", "/mnt/data"}, Log: slog.New(slog.DiscardHandler)})
	gitSrv, _, sockPath, err := s.startGitIPC(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = gitSrv.Close(); _ = os.Remove(sockPath) })

	if err := s.apply(&workerv1.SidecarConfig{
		Revision: 1,
		GitRepoCredentials: []*workerv1.GitCredential{
			{Protocol: "https", Host: "git.example.org", Path: "alice/app", Username: "alice", Password: "t0ken-rw", Mode: "rw", StepId: "git-app"},
			{Protocol: "https", Host: "git.example.org", Path: "alice/once", Username: "alice", Password: "t0ken-once", Mode: "clone_only", StepId: "git-once"},
		},
		GitIdentity: &workerv1.GitIdentity{Name: "Alice", Email: "alice@example.org"},
	}); err != nil {
		t.Fatal(err)
	}

	// Zero credentials on disk: neither git/credentials nor any other file holds a token.
	if _, err := os.Stat(filepath.Join(dir, "git", "credentials")); !os.IsNotExist(err) {
		t.Fatalf("git/credentials file must not exist on disk, stat err = %v", err)
	}
	if err := filepath.WalkDir(dir, func(p string, d os.DirEntry, werr error) error {
		if werr != nil {
			return werr
		}
		if d.IsDir() || !d.Type().IsRegular() {
			return nil
		}
		raw, _ := os.ReadFile(p)
		if strings.Contains(string(raw), "t0ken-") {
			t.Errorf("secret git token leaked to disk file %s", p)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// Socket exists with 0666 mode (world-connectable across UIDs; SO_PEERCRED enforces UID policy).
	info, err := os.Stat(sockPath)
	if err != nil || info.Mode()&os.ModeSocket == 0 || info.Mode().Perm() != 0o666 {
		t.Fatalf("git.sock mode = %v, err = %v", info, err)
	}

	// Default gitconfig still written cleanly.
	cfgPath := filepath.Join(dir, "gitconfig")
	if raw, _ := os.ReadFile(cfgPath); !strings.Contains(string(raw), `name = "Alice"`) || !strings.Contains(string(raw), `email = "alice@example.org"`) {
		t.Errorf("gitconfig = %q", raw)
	}

	client := unixHTTPClient(sockPath)
	ask := func(body, step string) (int, string) {
		t.Helper()
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://localhost/credential", strings.NewReader(body))
		if step != "" {
			req.Header.Set("X-IDEKube-Clone-Step", step)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		raw, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(raw)
	}

	// Exact repo match succeeds (with or without .git suffix).
	if code, out := ask("protocol=https\nhost=git.example.org\npath=alice/app.git\n\n", ""); code != http.StatusOK || out != "username=alice\npassword=t0ken-rw\n" {
		t.Fatalf("attached rw repo: %d %q", code, out)
	}
	// Unattached repo on the SAME host receives no credentials.
	if code, out := ask("protocol=https\nhost=git.example.org\npath=alice/other.git\n\n", ""); code != http.StatusNoContent || out != "" {
		t.Fatalf("unattached repo on same host got %d %q, want 204 empty", code, out)
	}
	// Host-only query (missing path) receives no credentials.
	if code, out := ask("protocol=https\nhost=git.example.org\n\n", ""); code != http.StatusNoContent || out != "" {
		t.Fatalf("host-only query got %d %q, want 204 empty", code, out)
	}
	// clone_only repo receives NOTHING on normal runtime queries AND NOTHING
	// even if a workspace process spoofs X-IDEKube-Clone-Step.
	if code, out := ask("protocol=https\nhost=git.example.org\npath=alice/once.git\n\n", ""); code != http.StatusNoContent || out != "" {
		t.Fatalf("clone_only runtime query got %d %q, want 204 empty", code, out)
	}
	if code, out := ask("protocol=https\nhost=git.example.org\npath=alice/once.git\n\n", "git-once"); code != http.StatusNoContent || out != "" {
		t.Fatalf("clone_only spoofed step query got %d %q, want 204 empty", code, out)
	}
	doneReq, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://localhost/clone-done", nil)
	doneReq.Header.Set("X-IDEKube-Clone-Step", "git-once")
	doneResp, err := client.Do(doneReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = doneResp.Body.Close()
	if doneResp.StatusCode != http.StatusNotFound {
		t.Fatalf("/clone-done status = %d, want 404 (endpoint removed)", doneResp.StatusCode)
	}

	// SO_PEERCRED rejects nobody (UID 65534).
	nobodyDir := t.TempDir()
	if err := os.Mkdir(filepath.Join(nobodyDir, "ssh"), 0o700); err != nil {
		t.Fatal(err)
	}
	nobodySidecar := New(Options{Dir: nobodyDir, TasksDir: t.TempDir(), Log: slog.New(slog.DiscardHandler)})
	nobodySidecar.peerUIDFn = func(*net.UnixConn) (uint32, error) { return nobodyUID, nil }
	nobodySrv, _, nobodySock, err := nobodySidecar.startGitIPC(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = nobodySrv.Close(); _ = os.Remove(nobodySock) })
	if err := nobodySidecar.apply(&workerv1.SidecarConfig{
		Revision: 1,
		GitRepoCredentials: []*workerv1.GitCredential{
			{Protocol: "https", Host: "git.example.org", Path: "alice/app", Username: "alice", Password: "t0ken-rw", Mode: "rw", StepId: "git-app"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	freshClient := unixHTTPClient(nobodySock)
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://localhost/credential", strings.NewReader("protocol=https\nhost=git.example.org\npath=alice/app.git\n\n"))
	resp, err := freshClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("nobody UID got %d, want 403", resp.StatusCode)
	}

	// hook.sh must configure credential.useHttpPath and never mirror credentials to disk.
	if strings.Contains(Hook, "idekube-git-sync") || strings.Contains(Hook, "git/credentials") {
		t.Error("hook.sh still contains legacy on-disk credential mirroring")
	}
	if !strings.Contains(Hook, "credential.useHttpPath true") || !strings.Contains(Hook, "IDEKUBE_GIT_SOCK") {
		t.Error("hook.sh missing credential.useHttpPath or IDEKUBE_GIT_SOCK")
	}
}

func TestCloneOnlyCannotBeRecoveredAcrossRevisionBumpRestartOrExistingDir(t *testing.T) {
	dir, tasks := t.TempDir(), t.TempDir()
	homeDir := filepath.Join(t.TempDir(), "home", "idekube")
	if err := os.MkdirAll(filepath.Join(dir, "ssh"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(homeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Pre-create work/once so no network request is attempted while verifying
	// clone_only credentials never appear on git.sock across revisions/restarts.
	if err := os.MkdirAll(filepath.Join(homeDir, "work/once"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfgFor := func(rev int64) *workerv1.SidecarConfig {
		return &workerv1.SidecarConfig{
			Revision: rev,
			Provision: []*workerv1.Provision{
				{Id: "git-once", Dir: "work/once", Source: &workerv1.Provision_Git{Git: &workerv1.GitSource{
					Url: "https://git.example.org/alice/once.git", Mode: "clone_only",
				}}},
			},
			GitRepoCredentials: []*workerv1.GitCredential{
				{Protocol: "https", Host: "git.example.org", Path: "alice/once", Username: "alice", Password: "secret-once", Mode: "clone_only", StepId: "git-once"},
			},
		}
	}
	askStep := func(sock string) int {
		t.Helper()
		c := unixHTTPClient(sock)
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://localhost/credential",
			strings.NewReader("protocol=https\nhost=git.example.org\npath=alice/once.git\n\n"))
		req.Header.Set("X-IDEKube-Clone-Step", "git-once")
		resp, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}

	// 1. Initial apply and revision bump must never expose clone_only creds on git.sock.
	s := New(Options{Dir: dir, TasksDir: tasks, VolumeMounts: []Mount{{Path: "/home/idekube", Disk: homeDir}}, Log: slog.New(slog.DiscardHandler)})
	t.Cleanup(s.cloneRunner().closeAndWait)
	srv1, _, sock1, err := s.startGitIPC(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.apply(cfgFor(1)); err != nil {
		t.Fatal(err)
	}
	if code := askStep(sock1); code != http.StatusNoContent {
		t.Fatalf("clone_only lookup over git.sock = %d, want 204", code)
	}
	_ = os.Remove(filepath.Join(tasks, "git-once.exit"))
	if err := s.apply(cfgFor(2)); err != nil {
		t.Fatal(err)
	}
	if code := askStep(sock1); code != http.StatusNoContent {
		t.Fatalf("clone_only recovered after revision bump + deleted .exit: %d, want 204", code)
	}
	_ = srv1.Close()

	// 2. Sidecar restarts in the same pod (s.Dir persists, .exit deleted):
	// re-pushing config still keeps git-once done via RO clone-done marker and never exposes creds.
	restarted := New(Options{Dir: dir, TasksDir: tasks, VolumeMounts: []Mount{{Path: "/home/idekube", Disk: homeDir}}, Log: slog.New(slog.DiscardHandler)})
	t.Cleanup(restarted.cloneRunner().closeAndWait)
	srv2, _, sock2, err := restarted.startGitIPC(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := restarted.apply(cfgFor(2)); err != nil {
		t.Fatal(err)
	}
	if code := askStep(sock2); code != http.StatusNoContent {
		t.Fatalf("clone_only exposed after sidecar restart: %d, want 204", code)
	}
	_ = srv2.Close()

	// 3. Workspace restarts with persistent home volume (fresh s.Dir and tasksDir):
	// sidecar detects existing dir via os.OpenRoot, marks done, and never serves creds on git.sock.
	freshDir, freshTasks := t.TempDir(), t.TempDir()
	if err := os.MkdirAll(filepath.Join(freshDir, "ssh"), 0o700); err != nil {
		t.Fatal(err)
	}
	wsRestart := New(Options{Dir: freshDir, TasksDir: freshTasks, VolumeMounts: []Mount{{Path: "/home/idekube", Disk: homeDir}}, Log: slog.New(slog.DiscardHandler)})
	t.Cleanup(wsRestart.cloneRunner().closeAndWait)
	srv3, _, sock3, err := wsRestart.startGitIPC(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := wsRestart.apply(cfgFor(1)); err != nil {
		t.Fatal(err)
	}
	if code := askStep(sock3); code != http.StatusNoContent {
		t.Fatalf("clone_only exposed despite existing dir on persistent home volume: %d, want 204", code)
	}
	if raw, err := os.ReadFile(filepath.Join(freshTasks, "git-once.exit")); err != nil || strings.TrimSpace(string(raw)) != "0" {
		t.Fatalf("existing clone_only dir exit file = (%q, %v), want 0", raw, err)
	}
	_ = srv3.Close()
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
		if _, err := os.Stat(filepath.Join(dir, "git.sock")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for sidecar startup files and git.sock")
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "git", "credentials")); !os.IsNotExist(err) {
		t.Fatalf("git/credentials must not be created: %v", err)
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
	if err := os.Mkdir(filepath.Join(dir, "ssh"), 0o700); err != nil {
		t.Fatal(err)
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

func TestRotateRejectsSymlinksAndTruncatesToMaxLog(t *testing.T) {
	tasks, outside := t.TempDir(), t.TempDir()
	victim := filepath.Join(outside, "victim.txt")
	if err := os.WriteFile(victim, []byte("precious"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Case 1: .log.1 is a symlink to outside victim; .log exceeds maxLog.
	if err := os.WriteFile(filepath.Join(tasks, "a.log"), make([]byte, maxLog+100), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, filepath.Join(tasks, "a.log.1")); err != nil {
		t.Fatal(err)
	}
	// Case 2: .log itself is a symlink to outside victim.
	if err := os.Symlink(victim, filepath.Join(tasks, "b.log")); err != nil {
		t.Fatal(err)
	}
	// Case 3: regular oversized log (2*maxLog + 64) retains only trailing maxLog bytes.
	tail := strings.Repeat("Z", 64)
	payload := strings.Repeat("A", 2*maxLog) + tail
	if err := os.WriteFile(filepath.Join(tasks, "c.log"), []byte(payload), 0o644); err != nil {
		t.Fatal(err)
	}

	s := New(Options{TasksDir: tasks, Log: slog.New(slog.DiscardHandler)})
	if s.patience() != defaultPatience || defaultPatience != 60*time.Second {
		t.Fatalf("default patience = %v, want 60s", s.patience())
	}
	s.rotate()

	gotVictim, err := os.ReadFile(victim)
	if err != nil || string(gotVictim) != "precious" {
		t.Fatalf("symlink target was modified by rotate: %q, %v", gotVictim, err)
	}
	if info, err := os.Stat(filepath.Join(tasks, "c.log")); err != nil || info.Size() != 0 {
		t.Fatalf("c.log after rotate: %v, %v", info, err)
	}
	rotated, err := os.ReadFile(filepath.Join(tasks, "c.log.1"))
	if err != nil || len(rotated) != maxLog || !strings.HasSuffix(string(rotated), tail) {
		t.Fatalf("c.log.1 len=%d err=%v (want %d ending with tail)", len(rotated), err, maxLog)
	}

	// Verify targetExistsInMounts resolves isolated VolumeMounts cleanly.
	diskHome := t.TempDir()
	if err := os.MkdirAll(filepath.Join(diskHome, "repo"), 0o755); err != nil {
		t.Fatal(err)
	}
	mounts := []Mount{{Path: "/home/idekube", Disk: diskHome}}
	if !targetExistsInMounts("/home/idekube/repo", mounts) || !targetExistsInMounts("repo", mounts) {
		t.Fatal("targetExistsInMounts failed to find existing repo inside isolated VolumeMount")
	}
	if targetExistsInMounts("/home/idekube/missing", mounts) {
		t.Fatal("targetExistsInMounts falsely reported missing repo as existing")
	}
}

func TestSidecarApplyWritesRootTaskScriptsAndRotateSkipsRootDir(t *testing.T) {
	dir, tasksDir := t.TempDir(), t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "ssh"), 0o755); err != nil {
		t.Fatal(err)
	}
	s := New(Options{Dir: dir, TasksDir: tasksDir, Token: "access", AgentToken: "agent", Listen: "127.0.0.1:0",
		Log: slog.New(slog.DiscardHandler)})

	if err := s.apply(&workerv1.SidecarConfig{
		Revision: 1,
		Tasks: []*workerv1.Task{
			{Name: "user-init", Init: "echo user"},
			{Name: "sys-init", Init: "echo root-init", Command: "echo root-cmd", Root: true},
		},
	}); err != nil {
		t.Fatal(err)
	}

	if got := s.taskNames(); len(got) != 2 || got[0] != "user-init" || got[1] != "sys-init" {
		t.Fatalf("taskNames = %v", got)
	}
	if s.isRootTask("user-init") || !s.isRootTask("sys-init") || s.isRootTask("missing") {
		t.Fatalf("isRootTask mismatch: user=%v sys=%v missing=%v",
			s.isRootTask("user-init"), s.isRootTask("sys-init"), s.isRootTask("missing"))
	}
	for _, script := range []string{"tasks.sh", "root-init.sh", "root-tasks.sh"} {
		info, err := os.Stat(filepath.Join(dir, script))
		if err != nil || info.Mode().Perm() != 0o755 || info.Size() == 0 {
			t.Fatalf("%s: info=%v err=%v", script, info, err)
		}
	}

	// Sidecar.Run writes run-root-tasks.sh (0755) alongside run-tasks.sh.
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx) }()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(filepath.Join(dir, "run-root-tasks.sh")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for run-root-tasks.sh")
		}
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(filepath.Join(dir, "run-root-tasks.sh")); err != nil || info.Mode().Perm() != 0o755 {
		t.Fatalf("run-root-tasks.sh mode = %v, err = %v", info, err)
	}

	// Sidecar.rotate() rotates top-level user logs and skips root/ cleanly.
	rootDir := filepath.Join(tasksDir, "root")
	if err := os.Mkdir(rootDir, 0o755); err != nil {
		t.Fatal(err)
	}
	rootLog := filepath.Join(rootDir, "sys-init.log")
	if err := os.WriteFile(rootLog, make([]byte, maxLog+128), 0o644); err != nil {
		t.Fatal(err)
	}
	userLog := filepath.Join(tasksDir, "user-init.log")
	if err := os.WriteFile(userLog, make([]byte, maxLog+128), 0o644); err != nil {
		t.Fatal(err)
	}
	s.rotate()
	if info, err := os.Stat(userLog); err != nil || info.Size() != 0 {
		t.Fatalf("user-init.log after rotate: %v, %v", info, err)
	}
	if info, err := os.Stat(rootLog); err != nil || info.Size() != maxLog+128 {
		t.Fatalf("root/sys-init.log should be skipped by sidecar.rotate: %v, %v", info, err)
	}
	if _, err := os.Stat(rootLog + ".1"); !os.IsNotExist(err) {
		t.Fatalf("sidecar.rotate unexpectedly rotated root/sys-init.log: %v", err)
	}
}
