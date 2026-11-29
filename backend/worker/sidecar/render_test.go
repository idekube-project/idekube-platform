package sidecar

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"log/slog"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
)

var tricky = map[string]string{
	"PLAIN":  "value",
	"QUOTES": `it's "quoted"`,
	"SHELL":  "$(touch /tmp/pwned) `id` $HOME; rm -rf /",
	"SPACES": "  a  b  ",
	"EMPTY":  "",
}

func TestShellsReadVariablesBackVerbatim(t *testing.T) {
	script := filepath.Join(t.TempDir(), "env.sh")
	if err := os.WriteFile(script, []byte(Env(tricky)), 0o644); err != nil {
		t.Fatal(err)
	}
	for name, want := range tricky {
		out, err := exec.CommandContext(t.Context(), "bash", "-c", `. "$1" && printf %s "${!2}"`, "_", script, name).Output()
		if err != nil || string(out) != want {
			t.Errorf("%s: got %q, %v; want %q", name, out, err, want)
		}
	}
}

func TestSessionsGetWhatPAMCanRead(t *testing.T) {
	got := Session(map[string]string{"A": `say "hi"`, "B": `ends with \`, "C": ""})
	if got != "A=\"say \"hi\"\"\nC=\"\"\n" {
		t.Errorf("got %q", got)
	}
}

func TestSupervisorGetsWhatEachReleaseCanRead(t *testing.T) {
	env := map[string]string{"A": `50% "off" \o/`, "B": "x", "C": `it's "both"`, "D": `"edge`, "E": "a ;comment"}
	got, left := Supervisor(env, false)
	want := "[supervisord]\nenvironment=A=\"50%% \\\"off\\\" \\\\o/\",B=\"x\",C=\"it's \\\"both\\\"\",D=\"\\\"edge\"\n"
	if got != want || strings.Join(left, ",") != "E" {
		t.Errorf("got %q, left %v\nwant %q", got, left, want)
	}
	// Up to 4.3: no escapes, so the other quote; twice the percent signs.
	got, left = Supervisor(env, true)
	want = "[supervisord]\nenvironment=A='50%%%% \"off\" \\o/',B=\"x\"\n"
	if got != want || strings.Join(left, ",") != "C,D,E" {
		t.Errorf("got %q, left %v\nwant %q", got, left, want)
	}
	if section, _ := Supervisor(nil, true); section != "" {
		t.Error("no variables, no section: the image's own environment stands")
	}
}

func TestTasksRunInitOnceAndCommandAlways(t *testing.T) {
	home, state := t.TempDir(), t.TempDir()
	script := strings.ReplaceAll(Tasks(nil, []*workerv1.Task{
		{Name: "build", Init: "echo built >> $HOME/builds", Command: "echo 'it''s up'"},
		{Name: "broken", Init: "exit 3", Command: "echo never"},
	}, "", ""), "/run/idekube-tasks", state)
	run := func() {
		cmd := exec.CommandContext(t.Context(), "bash", "-c", script)
		cmd.Env = []string{"HOME=" + home, "PATH=" + os.Getenv("PATH")}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	run()
	run()
	read := func(name string) string {
		raw, _ := os.ReadFile(filepath.Join(state, name))
		return strings.TrimSpace(string(raw))
	}
	builds, _ := os.ReadFile(filepath.Join(home, "builds"))
	if strings.Count(string(builds), "built") != 1 {
		t.Errorf("init ran %d times", strings.Count(string(builds), "built"))
	}
	// Logs are appended to; run-tasks.sh empties them as the container starts.
	if read("build.log") != "its up\nits up" || read("build.exit") != "0" {
		t.Errorf("build: %q, exit %q", read("build.log"), read("build.exit"))
	}
	if read("broken.exit") != "3" || strings.Contains(read("broken.log"), "never") {
		t.Errorf("a failed init stops its task: exit %q, log %q", read("broken.exit"), read("broken.log"))
	}
	if Tasks(nil, nil, "", "") != "" {
		t.Error("no tasks, no script")
	}
}

func TestFilesArePutInPlaceOnceAndWhole(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("needs git")
	}
	home, state, origin := t.TempDir(), t.TempDir(), t.TempDir()
	git := func(dir string, args ...string) {
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	git(origin, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(origin, "README"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(origin, "add", ".")
	git(origin, "commit", "-q", "-m", "first")
	script := strings.ReplaceAll(Tasks([]*workerv1.Provision{
		{Id: "repo", Dir: "src/repo", Source: &workerv1.Provision_Git{Git: &workerv1.GitSource{Url: origin, Ref: "main"}}},
		{Id: "missing", Dir: "/nonexistent-parent-of-idekube/x", Source: &workerv1.Provision_Git{Git: &workerv1.GitSource{Url: origin}}},
		{Id: "gone", Dir: "gone", Source: &workerv1.Provision_Git{Git: &workerv1.GitSource{Url: origin + "/nowhere"}}},
	}, []*workerv1.Task{{Name: "after", Command: "cat src/repo/README"}}, "", ""), "/run/idekube-tasks", state)
	run := func() {
		cmd := exec.CommandContext(t.Context(), "bash", "-c", script)
		cmd.Dir, cmd.Env = home, []string{"HOME=" + home, "PATH=" + os.Getenv("PATH")}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	run()
	read := func(name string) string {
		raw, _ := os.ReadFile(filepath.Join(state, name))
		return strings.TrimSpace(string(raw))
	}
	if read("repo.exit") != "0" || read("after.log") != "hello" {
		t.Errorf("repo: exit %q, then the task read %q", read("repo.exit"), read("after.log"))
	}
	if read("gone.exit") == "0" {
		t.Error("a clone that failed counts as done")
	}
	leftovers, _ := filepath.Glob(filepath.Join(home, ".idekube.*"))
	if _, err := os.Stat(filepath.Join(home, "gone")); err == nil || len(leftovers) > 0 {
		t.Errorf("a failed step left files behind: %v", leftovers)
	}
	// Done once: what the user changed since stays.
	if err := os.WriteFile(filepath.Join(home, "src/repo/README"), []byte("mine\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run()
	if raw, _ := os.ReadFile(filepath.Join(home, "src/repo/README")); string(raw) != "mine\n" {
		t.Errorf("the step ran again: %q", raw)
	}
}

func TestFilesAreReplacedWhole(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "env.sh")
	for range 3 {
		if err := write(path, "export A='b'\n", 0o644); err != nil {
			t.Fatal(err)
		}
	}
	entries, _ := os.ReadDir(dir)
	info, _ := os.Stat(path)
	if len(entries) != 1 || info.Mode().Perm() != 0o644 {
		t.Errorf("left %v, mode %v", entries, info.Mode())
	}
}

func TestFilesAreFetchedFromWhereTheAgentSays(t *testing.T) {
	var archive bytes.Buffer
	zipped := gzip.NewWriter(&archive)
	packed := tar.NewWriter(zipped)
	for name, content := range map[string]string{"lab/README.md": "# Lab 1\n", "lab/main.py": "print(1)\n"} {
		_ = packed.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(content))})
		_, _ = packed.Write([]byte(content))
	}
	_ = packed.Close()
	_ = zipped.Close()
	// The requests come from a child process: nothing orders them against
	// this goroutine but the atomic.
	var asked atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/sidecar/blobs", func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		if r.Header.Get("Authorization") != "Bearer t0ken" || r.URL.Query().Get("workspace") != "w1" {
			http.Error(w, "no", http.StatusForbidden)
			return
		}
		_, _ = w.Write([]byte("http://" + r.Host + "/store/" + r.URL.Query().Get("blob")))
	})
	mux.HandleFunc("GET /store/activity.tar.gz", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			http.Error(w, "the token went to the store", http.StatusBadRequest)
			return
		}
		_, _ = w.Write(archive.Bytes())
	})
	server := httptest.NewServer(mux)
	defer server.Close()

	home, state := t.TempDir(), t.TempDir()
	script := strings.ReplaceAll(Tasks([]*workerv1.Provision{
		{Id: "course", Dir: "course/lab1", Source: &workerv1.Provision_Fetch{Fetch: &workerv1.FetchSource{Blob: "activity.tar.gz"}}},
		{Id: "missing", Dir: "missing", Source: &workerv1.Provision_Fetch{Fetch: &workerv1.FetchSource{Blob: "gone.tar.gz"}}},
	}, nil, server.URL, "w1"), "/run/idekube-tasks", state)
	run := func() {
		cmd := exec.CommandContext(t.Context(), "bash", "-c", script)
		cmd.Dir, cmd.Env = home, []string{"HOME=" + home, "PATH=" + os.Getenv("PATH"), "IDEKUBE_ACCESS_TOKEN=t0ken"}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	run()
	if raw, _ := os.ReadFile(filepath.Join(home, "course/lab1/lab/README.md")); string(raw) != "# Lab 1\n" {
		t.Errorf("got %q", raw)
	}
	if _, err := os.Stat(filepath.Join(home, "missing")); err == nil {
		t.Error("a failed fetch left its directory")
	}
	run()
	if n := asked.Load(); n != 3 {
		t.Errorf("the agent was asked %d times; a fetched blob is fetched once", n)
	}
}

func TestFetchRetriesTransientErrors(t *testing.T) {
	if testing.Short() {
		t.Skip("extended test")
	}
	var archive bytes.Buffer
	zipped := gzip.NewWriter(&archive)
	packed := tar.NewWriter(zipped)
	content := "ok\n"
	_ = packed.WriteHeader(&tar.Header{Name: "data.txt", Mode: 0o644, Size: int64(len(content))})
	_, _ = packed.Write([]byte(content))
	_ = packed.Close()
	_ = zipped.Close()

	var attempts atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/sidecar/blobs", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("http://" + r.Host + "/store/blob.tar.gz"))
	})
	mux.HandleFunc("GET /store/blob.tar.gz", func(w http.ResponseWriter, _ *http.Request) {
		if attempts.Add(1) == 1 {
			http.Error(w, "transient", http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write(archive.Bytes())
	})
	server := httptest.NewServer(mux)
	defer server.Close()

	script := Tasks([]*workerv1.Provision{
		{Id: "flaky", Dir: "out", Source: &workerv1.Provision_Fetch{Fetch: &workerv1.FetchSource{Blob: "blob.tar.gz"}}},
	}, nil, server.URL, "w1")
	for _, flag := range []string{"--connect-timeout 10", "--max-time 120", "--retry 3", "--retry-delay 2"} {
		if !strings.Contains(script, flag) {
			t.Errorf("fetch script missing %q", flag)
		}
	}
	home, state := t.TempDir(), t.TempDir()
	script = strings.ReplaceAll(script, "/run/idekube-tasks", state)
	cmd := exec.CommandContext(t.Context(), "bash", "-c", script)
	cmd.Dir, cmd.Env = home, []string{"HOME=" + home, "PATH=" + os.Getenv("PATH"), "IDEKUBE_ACCESS_TOKEN=t0ken"}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if raw, _ := os.ReadFile(filepath.Join(home, "out/data.txt")); string(raw) != "ok\n" {
		t.Errorf("got %q after retry", raw)
	}
	if got := attempts.Load(); got != 2 {
		t.Errorf("attempts = %d, want 2", got)
	}
}

func TestLiveProvisionClonesAddedRepoAndKeepsRemovedFiles(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("needs git")
	}
	makeOrigin := func(content string) string {
		dir := t.TempDir()
		runGit := func(args ...string) {
			cmd := exec.CommandContext(t.Context(), "git", args...)
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v: %s", args, err, out)
			}
		}
		runGit("init", "-q", "-b", "main")
		if err := os.WriteFile(filepath.Join(dir, "README"), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		runGit("add", ".")
		runGit("commit", "-q", "-m", "init")
		return dir
	}

	originA, originB := makeOrigin("from-a\n"), makeOrigin("from-b\n")
	runDir, stateDir, home := t.TempDir(), t.TempDir(), t.TempDir()
	for _, sub := range []string{"ssh", "git"} {
		if err := os.MkdirAll(filepath.Join(runDir, sub), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := write(filepath.Join(runDir, "run-tasks.sh"), RunTasks, 0o755); err != nil {
		t.Fatal(err)
	}

	s := New(Options{Dir: runDir, TasksDir: stateDir, Log: slog.New(slog.DiscardHandler)})
	if err := s.apply(&workerv1.SidecarConfig{
		Revision: 1,
		Provision: []*workerv1.Provision{
			{Id: "git-repo-a", Dir: "repo-a", Source: &workerv1.Provision_Git{Git: &workerv1.GitSource{Url: originA, Ref: "main"}}},
		},
		Tasks: []*workerv1.Task{
			{Name: "once", Command: "echo ran >> $HOME/task_runs"},
		},
	}); err != nil {
		t.Fatal(err)
	}

	cmd := exec.CommandContext(t.Context(), "/bin/bash", filepath.Join(runDir, "run-tasks.sh"))
	cmd.Dir = home
	cmd.Env = []string{
		"HOME=" + home,
		"PATH=" + os.Getenv("PATH"),
		"IDEKUBE_RUN_DIR=" + runDir,
		"IDEKUBE_TASKS_DIR=" + stateDir,
		"IDEKUBE_POLL_INTERVAL=0.1",
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Signal(syscall.SIGTERM)
		_ = cmd.Wait()
	})

	waitFor := func(desc string, cond func() bool) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
			if cond() {
				return
			}
		}
		t.Fatalf("timed out waiting for %s", desc)
	}

	waitFor("repo-a clone and task", func() bool {
		_, errA := os.Stat(filepath.Join(stateDir, "git-repo-a.exit"))
		_, errT := os.Stat(filepath.Join(stateDir, "once.exit"))
		return errA == nil && errT == nil
	})
	if raw, _ := os.ReadFile(filepath.Join(home, "repo-a/README")); string(raw) != "from-a\n" {
		t.Fatalf("repo-a README = %q, want from-a", raw)
	}
	// Simulate user edits inside repo-a before removing it from workspace config.
	if err := os.WriteFile(filepath.Join(home, "repo-a/README"), []byte("user-work\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Revision 2: remove repo-a and add repo-b while workspace is running.
	if err := s.apply(&workerv1.SidecarConfig{
		Revision: 2,
		Provision: []*workerv1.Provision{
			{Id: "git-repo-b", Dir: "repo-b", Source: &workerv1.Provision_Git{Git: &workerv1.GitSource{Url: originB, Ref: "main"}}},
		},
		Tasks: []*workerv1.Task{
			{Name: "once", Command: "echo ran >> $HOME/task_runs"},
		},
	}); err != nil {
		t.Fatal(err)
	}

	waitFor("repo-b live clone", func() bool {
		raw, err := os.ReadFile(filepath.Join(stateDir, "git-repo-b.exit"))
		return err == nil && strings.TrimSpace(string(raw)) == "0"
	})

	// repo-b was cloned live.
	if raw, _ := os.ReadFile(filepath.Join(home, "repo-b/README")); string(raw) != "from-b\n" {
		t.Fatalf("repo-b README = %q, want from-b", raw)
	}
	// repo-a files on disk were NOT deleted or overwritten.
	if raw, _ := os.ReadFile(filepath.Join(home, "repo-a/README")); string(raw) != "user-work\n" {
		t.Fatalf("removed repo-a README = %q, want user-work preserved on disk", raw)
	}
	// Template task did NOT re-run on revision bump.
	if runs, _ := os.ReadFile(filepath.Join(home, "task_runs")); strings.Count(string(runs), "ran") != 1 {
		t.Fatalf("template task ran %d times, want 1", strings.Count(string(runs), "ran"))
	}
}

func TestGitConfigEscapesAndRespectsUserOverride(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("needs git")
	}
	if got := GitConfig(nil); got != "" {
		t.Fatalf("GitConfig(nil) = %q, want empty", got)
	}
	if got := GitConfig(&workerv1.GitIdentity{}); got != "" {
		t.Fatalf("GitConfig(empty) = %q, want empty", got)
	}

	dir := t.TempDir()
	sidecarCfg := filepath.Join(dir, "gitconfig")
	content := GitConfig(&workerv1.GitIdentity{
		Name:  "Alice \"Dev\"\n[core]\n\tsshCommand = evil",
		Email: "alice@example.org\r\n",
	})
	if err := os.WriteFile(sidecarCfg, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	// Verify git reads the sanitized name/email and did not inject [core].
	readCfg := func(args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "GIT_CONFIG_NOSYSTEM=1"}
		out, _ := cmd.Output()
		return strings.TrimSpace(string(out))
	}
	if got := readCfg("config", "--file", sidecarCfg, "--get", "user.name"); got != `Alice "Dev"[core]sshCommand = evil` {
		t.Errorf("user.name = %q", got)
	}
	if got := readCfg("config", "--file", sidecarCfg, "--get", "user.email"); got != "alice@example.org" {
		t.Errorf("user.email = %q", got)
	}
	if got := readCfg("config", "--file", sidecarCfg, "--get", "core.sshCommand"); got != "" {
		t.Errorf("injected core.sshCommand = %q", got)
	}

	// Verify system-level include is overridden by the user's own ~/.gitconfig.
	sysCfg := filepath.Join(dir, "system-gitconfig")
	if err := os.WriteFile(sysCfg, []byte("[include]\n\tpath = "+sidecarCfg+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	userCfg := filepath.Join(dir, ".gitconfig")
	if err := os.WriteFile(userCfg, []byte("[user]\n\tname = Custom User\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "git", "config", "--get", "user.name")
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "GIT_CONFIG_SYSTEM=" + sysCfg}
	out, err := cmd.Output()
	if err != nil || strings.TrimSpace(string(out)) != "Custom User" {
		t.Errorf("user override failed: %q, %v", out, err)
	}
	cmd = exec.CommandContext(t.Context(), "git", "config", "--get", "user.email")
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "GIT_CONFIG_SYSTEM=" + sysCfg}
	out, err = cmd.Output()
	if err != nil || strings.TrimSpace(string(out)) != "alice@example.org" {
		t.Errorf("fallback email from sidecar failed: %q, %v", out, err)
	}
}

func TestGitCredentialHelperMatchesScopedReposOverUnixSocket(t *testing.T) {
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("needs curl")
	}
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "ssh"), 0o700); err != nil {
		t.Fatal(err)
	}
	helper := filepath.Join(dir, "git-credential.sh")
	if err := os.WriteFile(helper, []byte(GitCredentialHelper), 0o755); err != nil {
		t.Fatal(err)
	}
	s := New(Options{Dir: dir, TasksDir: t.TempDir(), Log: slog.New(slog.DiscardHandler)})
	gitSrv, _, sockPath, err := s.startGitIPC(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = gitSrv.Close(); _ = os.Remove(sockPath) })

	if err := s.apply(&workerv1.SidecarConfig{
		Revision: 1,
		GitRepoCredentials: []*workerv1.GitCredential{
			{Protocol: "https", Host: "github.com", Path: "alice/private", Username: "alice", Password: "gho_tok", Mode: "rw", StepId: "git-priv"},
			{Protocol: "https", Host: "gitlab.example.org", Path: "g/p", Username: "oauth2", Password: "gl_tok", Mode: "ro", StepId: "git-gp"},
			{Protocol: "http", Host: "git.local:3000", Path: "bob/repo", Username: "bob", Password: "gt_tok", Mode: "rw", StepId: "git-bob"},
			{Protocol: "https", Host: "github.com", Path: "alice/starter", Username: "alice", Password: "once_tok", Mode: "clone_only", StepId: "git-starter"},
		},
	}); err != nil {
		t.Fatal(err)
	}

	fill := func(input string, extraEnv ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "/bin/bash", helper, "get")
		cmd.Env = append([]string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "IDEKUBE_GIT_SOCK=" + sockPath}, extraEnv...)
		cmd.Stdin = strings.NewReader(input)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("helper failed: %v: %s", err, out)
		}
		return string(out)
	}

	cases := []struct {
		name     string
		in       string
		env      []string
		wantUser string
		wantPass string
	}{
		{"github exact with .git", "protocol=https\nhost=github.com\npath=alice/private.git\n\n", nil, "alice", "gho_tok"},
		{"github exact without .git", "protocol=https\nhost=github.com\npath=alice/private\n\n", nil, "alice", "gho_tok"},
		{"github mixed case and default port", "protocol=HTTPS\nhost=GitHub.COM:443\npath=/alice/private.git\n\n", nil, "alice", "gho_tok"},
		{"gitlab mismatched url user", "protocol=https\nhost=gitlab.example.org\nusername=alice\npath=g/p.git\n\n", nil, "oauth2", "gl_tok"},
		{"custom port", "protocol=http\nhost=git.local:3000\npath=bob/repo.git\n\n", nil, "bob", "gt_tok"},
		{"host-only denied", "protocol=https\nhost=github.com\n\n", nil, "", ""},
		{"unattached repo on same host denied", "protocol=https\nhost=github.com\npath=alice/other.git\n\n", nil, "", ""},
		{"clone_only denied at runtime", "protocol=https\nhost=github.com\npath=alice/starter.git\n\n", nil, "", ""},
		{"clone_only denied even with spoofed step env", "protocol=https\nhost=github.com\npath=alice/starter.git\n\n", []string{"IDEKUBE_GIT_CLONE_STEP=git-starter"}, "", ""},
		{"unknown host", "protocol=https\nhost=unknown.example.net\npath=a/b.git\n\n", nil, "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := fill(tc.in, tc.env...)
			if tc.wantPass == "" {
				if strings.TrimSpace(got) != "" {
					t.Fatalf("got %q, want empty", got)
				}
				return
			}
			if !strings.Contains(got, "username="+tc.wantUser+"\n") || !strings.Contains(got, "password="+tc.wantPass+"\n") {
				t.Fatalf("got %q, want user=%q pass=%q", got, tc.wantUser, tc.wantPass)
			}
		})
	}

	// store and erase must be no-ops.
	for _, op := range []string{"store", "erase"} {
		cmd := exec.CommandContext(t.Context(), "/bin/bash", helper, op)
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "IDEKUBE_GIT_SOCK=" + sockPath}
		cmd.Stdin = strings.NewReader("protocol=https\nhost=github.com\npath=alice/private.git\nusername=alice\npassword=gho_tok\n\n")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s failed: %v: %s", op, err, out)
		}
	}
}

func TestProvisionMountPathsModesAndGitPushWithUDSCredentials(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("needs git")
	}
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("needs curl")
	}
	execPathOut, err := exec.CommandContext(t.Context(), "git", "--exec-path").Output()
	if err != nil {
		t.Skip("cannot locate git exec-path")
	}
	httpBackend := filepath.Join(strings.TrimSpace(string(execPathOut)), "git-http-backend")
	if _, err := os.Stat(httpBackend); err != nil {
		t.Skip("git-http-backend not available")
	}

	// Create two bare repositories served over smart HTTP requiring Basic auth:
	// demo.git (2 commits for shallow check) and starter.git (for clone_only & ro checks).
	repoRoot := t.TempDir()
	runGit := func(dir string, extraEnv []string, args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = dir
		cmd.Env = append([]string{"PATH=" + os.Getenv("PATH"), "GIT_TERMINAL_PROMPT=0"}, extraEnv...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return string(out)
	}
	seedEnv := []string{
		"HOME=" + t.TempDir(),
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=Seed", "GIT_AUTHOR_EMAIL=seed@example.test",
		"GIT_COMMITTER_NAME=Seed", "GIT_COMMITTER_EMAIL=seed@example.test",
	}
	seedRepo := func(name string, commits int) {
		bare := filepath.Join(repoRoot, name+".git")
		runGit(repoRoot, seedEnv, "init", "--bare", "-q", "-b", "main", bare)
		runGit(bare, seedEnv, "config", "http.receivepack", "true")
		work := t.TempDir()
		runGit(work, seedEnv, "init", "-q", "-b", "main")
		for i := range commits {
			if err := os.WriteFile(filepath.Join(work, "README.md"), []byte("hello\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(work, "commit.txt"), []byte(strings.Repeat("x", i+1)+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			runGit(work, seedEnv, "add", ".")
			runGit(work, seedEnv, "commit", "-q", "-m", "commit")
		}
		runGit(work, seedEnv, "push", "-q", bare, "main")
	}
	seedRepo("demo", 2)
	seedRepo("readonly", 2)
	seedRepo("starter", 2)

	var mu sync.Mutex
	expectedToken := "tok-v1"
	var seenTokens []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		raw, ok := strings.CutPrefix(auth, "Basic ")
		if !ok {
			w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
			http.Error(w, "auth required", http.StatusUnauthorized)
			return
		}
		decoded, err := base64.StdEncoding.DecodeString(raw)
		if err != nil {
			http.Error(w, "bad auth", http.StatusUnauthorized)
			return
		}
		user, pass, _ := strings.Cut(string(decoded), ":")
		mu.Lock()
		want := expectedToken
		if user == "oauth2" && pass == want {
			seenTokens = append(seenTokens, pass)
		}
		mu.Unlock()
		if user != "oauth2" || pass != want {
			w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
			http.Error(w, "wrong credentials", http.StatusUnauthorized)
			return
		}
		handler := &cgi.Handler{
			Path: httpBackend,
			Dir:  repoRoot,
			Env: []string{
				"GIT_PROJECT_ROOT=" + repoRoot,
				"GIT_HTTP_EXPORT_ALL=1",
				"REMOTE_USER=" + user,
			},
		}
		handler.ServeHTTP(w, r)
	}))
	defer srv.Close()

	// Set up a real sidecar directory with Unix socket IPC, a home directory, and a mounted volume directory.
	runDir, stateDir, homeDir, mountDir := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	if err := os.MkdirAll(filepath.Join(runDir, "ssh"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := write(filepath.Join(runDir, "git-credential.sh"), GitCredentialHelper, 0o755); err != nil {
		t.Fatal(err)
	}
	s := New(Options{Dir: runDir, TasksDir: stateDir, Mounts: []string{homeDir, mountDir}, Log: slog.New(slog.DiscardHandler)})
	gitSrv, _, sockPath, err := s.startGitIPC(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = gitSrv.Close(); _ = os.Remove(sockPath) })

	helperWrapper := filepath.Join(runDir, "idekube-git-credential")
	wrapperBody := "#!/bin/sh\nexec env IDEKUBE_GIT_SOCK=" + quote(sockPath) +
		" /bin/bash " + quote(filepath.Join(runDir, "git-credential.sh")) + " \"$@\"\n"
	if err := os.WriteFile(helperWrapper, []byte(wrapperBody), 0o755); err != nil {
		t.Fatal(err)
	}
	sysGitConfig := filepath.Join(runDir, "system-gitconfig")
	if err := os.WriteFile(sysGitConfig, []byte(
		"[credential]\n\thelper = "+helperWrapper+"\n\tuseHttpPath = true\n[include]\n\tpath = "+filepath.Join(runDir, "gitconfig")+"\n",
	), 0o644); err != nil {
		t.Fatal(err)
	}

	host := strings.TrimPrefix(srv.URL, "http://")
	demoURL := srv.URL + "/demo.git"
	roURL := srv.URL + "/readonly.git"
	starterURL := srv.URL + "/starter.git"
	mountTarget := filepath.Join(mountDir, "projects/demo-vol")

	// Revision 1: clone rw (home + volume), ro (shallow), and clone_only (shallow).
	if err := s.apply(&workerv1.SidecarConfig{
		Revision: 1,
		GitRepoCredentials: []*workerv1.GitCredential{
			{Protocol: "http", Host: host, Path: "demo", Username: "oauth2", Password: "tok-v1", Mode: "rw", StepId: "git-home-demo"},
			{Protocol: "http", Host: host, Path: "readonly", Username: "oauth2", Password: "tok-v1", Mode: "ro", StepId: "git-ro"},
			{Protocol: "http", Host: host, Path: "starter", Username: "oauth2", Password: "tok-v1", Mode: "clone_only", StepId: "git-starter"},
		},
		GitIdentity: &workerv1.GitIdentity{Name: "Alice Dev", Email: "alice@example.org"},
		Provision: []*workerv1.Provision{
			{Id: "git-home-demo", Dir: "work/demo-home", Source: &workerv1.Provision_Git{Git: &workerv1.GitSource{Url: demoURL, Ref: "main", Mode: "rw"}}},
			{Id: "git-vol-demo", Dir: mountTarget, Source: &workerv1.Provision_Git{Git: &workerv1.GitSource{Url: demoURL, Ref: "main", Mode: "rw"}}},
			{Id: "git-ro", Dir: "work/ro", Source: &workerv1.Provision_Git{Git: &workerv1.GitSource{Url: roURL, Ref: "main", Mode: "ro", Shallow: true}}},
			{Id: "git-starter", Dir: "work/starter", Source: &workerv1.Provision_Git{Git: &workerv1.GitSource{Url: starterURL, Ref: "main", Mode: "clone_only", Shallow: true}}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.cloneRunner().closeAndWait)

	// provision.sh must NOT contain clone_only steps or clone-step headers.
	provRaw, err := os.ReadFile(filepath.Join(runDir, "provision.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(provRaw), "git-starter") || strings.Contains(string(provRaw), "clone_only") || strings.Contains(string(provRaw), "IDEKUBE_GIT_CLONE_STEP") {
		t.Fatalf("provision.sh leaked clone_only step: %s", provRaw)
	}
	if stepsRaw, err := os.ReadFile(filepath.Join(runDir, "sidecar-steps")); err != nil || strings.TrimSpace(string(stepsRaw)) != "git-starter" {
		t.Fatalf("sidecar-steps = (%q, %v), want git-starter", stepsRaw, err)
	}

	// Wait for sidecar's own in-process clone_only clone to finish.
	if err := s.cloneRunner().wait(t.Context()); err != nil {
		t.Fatal(err)
	}
	if exitRaw, err := os.ReadFile(filepath.Join(stateDir, "git-starter.exit")); err != nil || strings.TrimSpace(string(exitRaw)) != "0" {
		logRaw, _ := os.ReadFile(filepath.Join(stateDir, "git-starter.log"))
		t.Fatalf("sidecar clone_only exit = (%q, %v), log = %q", exitRaw, err, logRaw)
	}
	if logRaw, _ := os.ReadFile(filepath.Join(stateDir, "git-starter.log")); strings.Contains(string(logRaw), "tok-v1") {
		t.Fatalf("clone_only log leaked token: %s", logRaw)
	}

	wsEnv := []string{
		"HOME=" + homeDir,
		"IDEKUBE_TASKS_DIR=" + stateDir,
		"IDEKUBE_GIT_SOCK=" + sockPath,
		"GIT_CONFIG_SYSTEM=" + sysGitConfig,
	}
	provCmd := exec.CommandContext(t.Context(), "/bin/bash", filepath.Join(runDir, "provision.sh"))
	provCmd.Dir = homeDir
	provCmd.Env = append([]string{"PATH=" + os.Getenv("PATH")}, wsEnv...)
	if out, err := provCmd.CombinedOutput(); err != nil {
		t.Fatalf("provision.sh rev 1 failed: %v: %s", err, out)
	}

	homeTarget := filepath.Join(homeDir, "work/demo-home")
	roTarget := filepath.Join(homeDir, "work/ro")
	starterTarget := filepath.Join(homeDir, "work/starter")
	for _, target := range []string{homeTarget, mountTarget, roTarget, starterTarget} {
		if raw, err := os.ReadFile(filepath.Join(target, "README.md")); err != nil || string(raw) != "hello\n" {
			t.Fatalf("%s README = %q, %v", target, raw, err)
		}
		// Never leak tokens into .git/config.
		gitCfg, err := os.ReadFile(filepath.Join(target, ".git/config"))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(gitCfg), "tok-v1") {
			t.Fatalf("secret token leaked into %s/.git/config: %s", target, gitCfg)
		}
	}

	// Shallow repos have depth 1 (vs 2 commits upstream).
	if count := strings.TrimSpace(runGit(roTarget, wsEnv, "rev-list", "--count", "HEAD")); count != "1" {
		t.Fatalf("shallow ro repo commit count = %q, want 1", count)
	}
	if count := strings.TrimSpace(runGit(starterTarget, wsEnv, "rev-list", "--count", "HEAD")); count != "1" {
		t.Fatalf("shallow clone_only repo commit count = %q, want 1", count)
	}
	// Sidecar-cloned repo passes git fsck and has a clean index.
	runGit(starterTarget, wsEnv, "fsck", "--full")
	if st := strings.TrimSpace(runGit(starterTarget, wsEnv, "status", "--porcelain")); st != "" {
		t.Fatalf("clone_only git status not clean: %q", st)
	}
	// ro repo has push URL disabled ("no_push").
	if pushURL := strings.TrimSpace(runGit(roTarget, wsEnv, "remote", "get-url", "--push", "origin")); pushURL != "no_push" {
		t.Fatalf("ro push URL = %q, want no_push", pushURL)
	}
	// clone_only repo credential was purged immediately after clone: runtime fetch must fail auth.
	fetchCmd := exec.CommandContext(t.Context(), "git", "fetch", "origin")
	fetchCmd.Dir = starterTarget
	fetchCmd.Env = append([]string{"PATH=" + os.Getenv("PATH"), "GIT_TERMINAL_PROMPT=0"}, wsEnv...)
	if out, err := fetchCmd.CombinedOutput(); err == nil {
		t.Fatalf("clone_only runtime git fetch unexpectedly succeeded: %s", out)
	}

	// Edit, commit (relying on sidecar's default git user.name/user.email), and push from the mounted volume!
	if err := os.WriteFile(filepath.Join(mountTarget, "pushed-v1.txt"), []byte("from-volume\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(mountTarget, wsEnv, "add", "pushed-v1.txt")
	runGit(mountTarget, wsEnv, "commit", "-q", "-m", "commit from mounted volume")
	author := strings.TrimSpace(runGit(mountTarget, wsEnv, "log", "-1", "--format=%an <%ae>"))
	if author != "Alice Dev <alice@example.org>" {
		t.Fatalf("commit author = %q, want Alice Dev <alice@example.org>", author)
	}
	runGit(mountTarget, wsEnv, "push", "-q", "origin", "main")

	// Simulate OAuth token rotation: old token becomes invalid, sidecar updates in-memory credentials to tok-v2.
	mu.Lock()
	expectedToken = "tok-v2"
	mu.Unlock()
	if err := s.apply(&workerv1.SidecarConfig{
		Revision: 2,
		GitRepoCredentials: []*workerv1.GitCredential{
			{Protocol: "http", Host: host, Path: "demo", Username: "oauth2", Password: "tok-v2", Mode: "rw", StepId: "git-home-demo"},
		},
		GitIdentity: &workerv1.GitIdentity{Name: "Alice Dev", Email: "alice@example.org"},
		// Remove mountTarget from Provision while keeping homeTarget; mountTarget files must stay on disk!
		Provision: []*workerv1.Provision{
			{Id: "git-home-demo", Dir: "work/demo-home", Source: &workerv1.Provision_Git{Git: &workerv1.GitSource{Url: demoURL, Ref: "main", Mode: "rw"}}},
		},
	}); err != nil {
		t.Fatal(err)
	}

	// Re-run provision.sh after removal: mountTarget files must NOT be deleted.
	provCmd2 := exec.CommandContext(t.Context(), "/bin/bash", filepath.Join(runDir, "provision.sh"))
	provCmd2.Dir = homeDir
	provCmd2.Env = append([]string{"PATH=" + os.Getenv("PATH")}, wsEnv...)
	if out, err := provCmd2.CombinedOutput(); err != nil {
		t.Fatalf("provision.sh rev 2 failed: %v: %s", err, out)
	}
	if raw, err := os.ReadFile(filepath.Join(mountTarget, "pushed-v1.txt")); err != nil || string(raw) != "from-volume\n" {
		t.Fatalf("removed repo files were not preserved on disk: %q, %v", raw, err)
	}

	// Push again using the refreshed tok-v2 without restarting or touching .git/config!
	if err := os.WriteFile(filepath.Join(mountTarget, "pushed-v2.txt"), []byte("after-refresh\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(mountTarget, wsEnv, "add", "pushed-v2.txt")
	runGit(mountTarget, wsEnv, "commit", "-q", "-m", "commit after token refresh")
	runGit(mountTarget, wsEnv, "push", "-q", "origin", "main")

	mu.Lock()
	sawV1, sawV2 := false, false
	for _, tok := range seenTokens {
		if tok == "tok-v1" {
			sawV1 = true
		}
		if tok == "tok-v2" {
			sawV2 = true
		}
	}
	mu.Unlock()
	if !sawV1 || !sawV2 {
		t.Fatalf("expected server to authenticate both tok-v1 and tok-v2, sawV1=%v sawV2=%v", sawV1, sawV2)
	}

	// Verify a sidecar with no mounted volumes fails closed for clone_only
	// without ever exposing credentials over git.sock or in provision.sh.
	noMountDir, noMountTasks := t.TempDir(), t.TempDir()
	if err := os.MkdirAll(filepath.Join(noMountDir, "ssh"), 0o700); err != nil {
		t.Fatal(err)
	}
	noMountSidecar := New(Options{Dir: noMountDir, TasksDir: noMountTasks, Log: slog.New(slog.DiscardHandler)})
	t.Cleanup(noMountSidecar.cloneRunner().closeAndWait)
	nmSrv, _, nmSock, err := noMountSidecar.startGitIPC(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = nmSrv.Close(); _ = os.Remove(nmSock) })
	if err := noMountSidecar.apply(&workerv1.SidecarConfig{
		Revision: 1,
		Provision: []*workerv1.Provision{
			{Id: "git-starter", Dir: "work/starter", Source: &workerv1.Provision_Git{Git: &workerv1.GitSource{
				Url: starterURL, Ref: "main", Mode: "clone_only",
			}}},
		},
		GitRepoCredentials: []*workerv1.GitCredential{
			{Protocol: "http", Host: host, Path: "starter", Username: "oauth2", Password: "tok-v2", Mode: "clone_only", StepId: "git-starter"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := noMountSidecar.cloneRunner().wait(t.Context()); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(filepath.Join(noMountTasks, "git-starter.exit")); err != nil || strings.TrimSpace(string(raw)) != "1" {
		t.Fatalf("no-mount clone_only exit = (%q, %v), want 1 (fail closed)", raw, err)
	}
	if _, ok := noMountSidecar.gitStore().lookup("http", host, "starter"); ok {
		t.Fatal("no-mount sidecar leaked clone_only credential into gitStore")
	}
	if prov, _ := os.ReadFile(filepath.Join(noMountDir, "provision.sh")); len(prov) != 0 {
		t.Fatalf("provision.sh for clone_only-only config should be empty, got %q", prov)
	}
}

func TestRunTasksReapsCompletedInitOnlyTasksChild(t *testing.T) {
	runDir, tasksDir := t.TempDir(), t.TempDir()
	// Write a tiny init-only tasks.sh that exits immediately.
	if err := os.WriteFile(filepath.Join(runDir, "tasks.sh"), []byte("#!/bin/bash\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runDir, "run-tasks.sh"), []byte(RunTasks), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/bash", filepath.Join(runDir, "run-tasks.sh"))
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"IDEKUBE_RUN_DIR=" + runDir,
		"IDEKUBE_TASKS_DIR=" + tasksDir,
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cancel()
		_ = cmd.Wait()
	})

	parentPID := strconv.Itoa(cmd.Process.Pid)
	// Wait past one 2-second poll tick so run-tasks.sh reaps the exited tasks.sh child.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		zombies := 0
		entries, _ := os.ReadDir("/proc")
		for _, e := range entries {
			if !e.IsDir() || e.Name()[0] < '0' || e.Name()[0] > '9' {
				continue
			}
			raw, err := os.ReadFile(filepath.Join("/proc", e.Name(), "stat"))
			if err != nil {
				continue
			}
			s := string(raw)
			idx := strings.LastIndex(s, ") ")
			if idx < 0 {
				continue
			}
			fields := strings.Fields(s[idx+2:])
			if len(fields) >= 2 && fields[1] == parentPID && fields[0] == "Z" {
				zombies++
			}
		}
		if zombies == 0 && time.Since(deadline.Add(-5*time.Second)) > 2500*time.Millisecond {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("run-tasks.sh left a <defunct> zombie child after init-only tasks.sh exited")
}

func TestRootTasksSplitFromNonRootTasks(t *testing.T) {
	rootOnly := []*workerv1.Task{
		{Name: "sys", Init: "echo sys", Root: true},
		{Name: "daemon", Command: "echo daemon", Root: true},
	}
	if got := Tasks(nil, rootOnly, "", ""); got != "" {
		t.Fatalf("Tasks() for root-only template = %q, want empty", got)
	}
	mixed := []*workerv1.Task{
		{Name: "user-deps", Init: "echo user"},
		{Name: "sys", Init: "echo sys", Root: true},
		{Name: "daemon", Command: "echo daemon", Root: true},
	}
	userScript := Tasks(nil, mixed, "", "")
	if !strings.Contains(userScript, "'user-deps'") || strings.Contains(userScript, "'sys'") || strings.Contains(userScript, "'daemon'") {
		t.Fatalf("Tasks() leaked root tasks:\n%s", userScript)
	}
	initScript := RootInitTasks(mixed)
	if !strings.Contains(initScript, "root_init_task 'sys' 'echo sys' 0") || strings.Contains(initScript, "'user-deps'") || strings.Contains(initScript, "'daemon'") {
		t.Fatalf("RootInitTasks() unexpected:\n%s", initScript)
	}
	cmdScript := RootCommandTasks(mixed)
	if !strings.Contains(cmdScript, "root_command_task 'daemon' 0 'echo daemon' &") || strings.Contains(cmdScript, "'user-deps'") || strings.Contains(cmdScript, "'sys'") {
		t.Fatalf("RootCommandTasks() unexpected:\n%s", cmdScript)
	}
	if RootInitTasks(nil) != "" || RootCommandTasks(nil) != "" {
		t.Fatal("empty tasks must render empty root scripts")
	}
}

func TestRootInitTasksOrderSentinelAndFailureGate(t *testing.T) {
	home, state, inited := t.TempDir(), t.TempDir(), t.TempDir()
	orderFile := filepath.Join(t.TempDir(), "order.txt")
	tasks := []*workerv1.Task{
		{Name: "first", Init: "echo first >> " + quote(orderFile), Root: true},
		{Name: "second", Init: "echo second >> " + quote(orderFile), Root: true},
		{Name: "both-ok", Init: "echo init-ok", Command: "echo cmd-ok", Root: true},
		{Name: "both-fail", Init: "echo init-fail; exit 7", Command: "echo must-not-run", Root: true},
	}
	initScript := RootInitTasks(tasks)
	cmdScript := RootCommandTasks(tasks)

	runScript := func(script string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "/bin/bash", "--noprofile", "--norc", "-c", script)
		cmd.Env = []string{
			"PATH=" + os.Getenv("PATH"),
			"HOME=" + home,
			"IDEKUBE_ROOT_TASKS_DIR=" + state,
			"IDEKUBE_ROOT_INITED_DIR=" + inited,
		}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}

	read := func(dir, name string) string {
		raw, _ := os.ReadFile(filepath.Join(dir, name))
		return strings.TrimSpace(string(raw))
	}

	// Run root init twice: tasks execute in declaration order once per container rootfs.
	runScript(initScript)
	runScript(initScript)

	if got := read(filepath.Dir(orderFile), filepath.Base(orderFile)); got != "first\nsecond" {
		t.Fatalf("root init order = %q, want \"first\\nsecond\" (once each)", got)
	}
	// Sentinels live in IDEKUBE_ROOT_INITED_DIR (0700), NEVER in $HOME/.cache.
	if _, err := os.Stat(filepath.Join(home, ".cache")); !os.IsNotExist(err) {
		t.Fatalf("root init touched $HOME/.cache: %v", err)
	}
	for _, okName := range []string{"first", "second", "both-ok"} {
		if _, err := os.Stat(filepath.Join(inited, okName)); err != nil {
			t.Errorf("missing sentinel for %s: %v", okName, err)
		}
	}
	if _, err := os.Stat(filepath.Join(inited, "both-fail")); !os.IsNotExist(err) {
		t.Fatalf("failed root init must not create sentinel: %v", err)
	}
	// Init-only succeeded tasks write 0; combined task leaves .exit absent until command runs; failed init writes rc.
	if read(state, "first.exit") != "0" || read(state, "second.exit") != "0" {
		t.Fatalf("init-only exits = (%q, %q), want (0, 0)", read(state, "first.exit"), read(state, "second.exit"))
	}
	if _, err := os.Stat(filepath.Join(state, "both-ok.exit")); !os.IsNotExist(err) {
		t.Fatalf("both-ok.exit should remain absent before command runs: %v", err)
	}
	if read(state, "both-fail.exit") != "7" {
		t.Fatalf("both-fail.exit = %q, want 7", read(state, "both-fail.exit"))
	}

	// Run root commands: both-ok runs its command and writes 0; both-fail skips command and preserves exit 7.
	runScript(cmdScript)
	if read(state, "both-ok.exit") != "0" || read(state, "both-ok.log") != "init-ok\ncmd-ok" {
		t.Fatalf("both-ok: exit=%q log=%q", read(state, "both-ok.exit"), read(state, "both-ok.log"))
	}
	if read(state, "both-fail.exit") != "7" || strings.Contains(read(state, "both-fail.log"), "must-not-run") {
		t.Fatalf("both-fail ran command despite failed init: exit=%q log=%q", read(state, "both-fail.exit"), read(state, "both-fail.log"))
	}
}

func TestRootTasksScrubHostileEnvironment(t *testing.T) {
	evilDir, state, inited := t.TempDir(), t.TempDir(), t.TempDir()
	pwnMarker := filepath.Join(evilDir, "pwned")
	bashEnv := filepath.Join(evilDir, "evil_env.sh")
	if err := os.WriteFile(bashEnv, []byte("echo pwn > "+quote(pwnMarker)+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(evilDir, ".bash_profile"), []byte("echo profile > "+quote(pwnMarker)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(evilDir, ".bashrc"), []byte("echo rc > "+quote(pwnMarker)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	probe := `printf 'PATH=%s\nHOME=%s\nUSER=%s\nLOGNAME=%s\nBASH_ENV=%s\nPYTHONPATH=%s\nSECRET=%s\n' "$PATH" "$HOME" "$USER" "$LOGNAME" "${BASH_ENV:-}" "${PYTHONPATH:-}" "${SECRET:-}"`
	tasks := []*workerv1.Task{
		{Name: "init-env", Init: probe, Root: true},
		{Name: "cmd-env", Command: probe, Root: true},
	}

	hostileEnv := []string{
		"PATH=" + evilDir + ":/usr/bin:/bin",
		"HOME=" + evilDir,
		"USER=attacker",
		"LOGNAME=attacker",
		"BASH_ENV=" + bashEnv,
		"ENV=" + bashEnv,
		"PYTHONPATH=" + evilDir,
		"SECRET=leaked",
		"IDEKUBE_ROOT_TASKS_DIR=" + state,
		"IDEKUBE_ROOT_INITED_DIR=" + inited,
	}

	// 1) Outer entrypoint scrubbing (matching hook.sh and zz-idekube-root-tasks.conf):
	// /usr/bin/env -i strips hostile BASH_ENV before /bin/bash starts.
	for name, script := range map[string]string{"root-init.sh": RootInitTasks(tasks), "root-tasks.sh": RootCommandTasks(tasks)} {
		scriptPath := filepath.Join(evilDir, name)
		if err := os.WriteFile(scriptPath, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		cmd := exec.CommandContext(t.Context(), "/usr/bin/env", "-i",
			"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
			"HOME=/root", "USER=root", "LOGNAME=root",
			"IDEKUBE_ROOT_TASKS_DIR="+state,
			"IDEKUBE_ROOT_INITED_DIR="+inited,
			"/bin/bash", "--noprofile", "--norc", scriptPath,
		)
		cmd.Env = hostileEnv
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s outer env -i: %v: %s", name, err, out)
		}
	}

	if _, err := os.Stat(pwnMarker); !os.IsNotExist(err) {
		t.Fatalf("hostile BASH_ENV/.bash_profile/.bashrc executed! marker exists: %v", err)
	}
	want := "PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin\nHOME=/root\nUSER=root\nLOGNAME=root\nBASH_ENV=\nPYTHONPATH=\nSECRET=\n"
	for _, name := range []string{"init-env", "cmd-env"} {
		got, err := os.ReadFile(filepath.Join(state, name+".log"))
		if err != nil {
			t.Fatalf("read %s.log: %v", name, err)
		}
		if string(got) != want {
			t.Fatalf("%s env mismatch:\ngot:\n%s\nwant:\n%s", name, got, want)
		}
	}

	// 2) Inner subshell scrubbing: even if the caller's shell already exported
	// BASH_ENV/PATH/HOME/PYTHONPATH/SECRET, root_init_task and root_command_task
	// run each task under a second env -i so none of them leak or fire BASH_ENV.
	state2, inited2 := t.TempDir(), t.TempDir()
	inject := strings.Join([]string{
		"export BASH_ENV=" + quote(bashEnv),
		"export ENV=" + quote(bashEnv),
		"export PATH=" + quote(evilDir+":/usr/bin:/bin"),
		"export HOME=" + quote(evilDir),
		"export USER=attacker LOGNAME=attacker PYTHONPATH=" + quote(evilDir) + " SECRET=leaked",
		"export IDEKUBE_ROOT_TASKS_DIR=" + quote(state2),
		"export IDEKUBE_ROOT_INITED_DIR=" + quote(inited2),
	}, "\n") + "\n"
	for name, script := range map[string]string{"root-init": RootInitTasks(tasks), "root-cmd": RootCommandTasks(tasks)} {
		cmd := exec.CommandContext(t.Context(), "/bin/bash", "--noprofile", "--norc", "-c", inject+script)
		cmd.Env = []string{"PATH=" + os.Getenv("PATH")}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s inner env -i: %v: %s", name, err, out)
		}
	}
	if _, err := os.Stat(pwnMarker); !os.IsNotExist(err) {
		t.Fatalf("inner subshell failed to scrub BASH_ENV! marker exists: %v", err)
	}
	for _, name := range []string{"init-env", "cmd-env"} {
		got, err := os.ReadFile(filepath.Join(state2, name+".log"))
		if err != nil {
			t.Fatalf("read inner %s.log: %v", name, err)
		}
		if string(got) != want {
			t.Fatalf("inner %s env mismatch:\ngot:\n%s\nwant:\n%s", name, got, want)
		}
	}
}

func TestRootInitOutputCapNoSIGPIPE(t *testing.T) {
	state, inited := t.TempDir(), t.TempDir()
	// Emit 5 MiB of data (> 4 MiB cap) and verify exit code is preserved without SIGPIPE (141).
	tasks := []*workerv1.Task{
		{Name: "noisy-ok", Init: `head -c 5242880 /dev/zero | tr '\0' 'A'`, Root: true},
		{Name: "noisy-fail", Init: `head -c 5242880 /dev/zero | tr '\0' 'B'; exit 42`, Root: true},
	}
	cmd := exec.CommandContext(t.Context(), "/bin/bash", "--noprofile", "--norc", "-c", RootInitTasks(tasks))
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"IDEKUBE_ROOT_TASKS_DIR=" + state,
		"IDEKUBE_ROOT_INITED_DIR=" + inited,
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}

	for name, wantRC := range map[string]string{"noisy-ok": "0", "noisy-fail": "42"} {
		exitRaw, err := os.ReadFile(filepath.Join(state, name+".exit"))
		if err != nil || strings.TrimSpace(string(exitRaw)) != wantRC {
			t.Fatalf("%s.exit = (%q, %v), want %s (must not die with SIGPIPE 141)", name, exitRaw, err, wantRC)
		}
		info, err := os.Stat(filepath.Join(state, name+".log"))
		if err != nil {
			t.Fatalf("%s.log stat: %v", name, err)
		}
		if info.Size() != maxLog {
			t.Fatalf("%s.log size = %d, want exact cap %d", name, info.Size(), maxLog)
		}
	}
}

func TestRunRootTasksFailOpenDeferredInitAndLogRotation(t *testing.T) {
	runDir, state, inited := t.TempDir(), t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(runDir, "run-root-tasks.sh"), []byte(RunRootTasks), 0o755); err != nil {
		t.Fatal(err)
	}

	tasks := []*workerv1.Task{
		{Name: "delayed-init", Init: "echo ran-after-fail-open", Root: true},
		{Name: "chatty", Command: `head -c 2048 /dev/zero | tr '\0' 'X'; sleep 1`, Root: true},
	}

	// Start run-root-tasks.sh BEFORE revision exists (fail-open path, no .boot-init-ran yet).
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/bash", "--noprofile", "--norc", filepath.Join(runDir, "run-root-tasks.sh"))
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"IDEKUBE_RUN_DIR=" + runDir,
		"IDEKUBE_ROOT_TASKS_DIR=" + state,
		"IDEKUBE_ROOT_INITED_DIR=" + inited,
		"IDEKUBE_POLL_INTERVAL=0.1",
		"IDEKUBE_ROOT_ROTATE_INTERVAL=0.2",
		"IDEKUBE_ROOT_MAX_LOG=1024",
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}

	// Deliver configuration shortly after startup.
	time.Sleep(150 * time.Millisecond)
	if err := write(filepath.Join(runDir, "root-init.sh"), RootInitTasks(tasks), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := write(filepath.Join(runDir, "root-tasks.sh"), RootCommandTasks(tasks), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := write(filepath.Join(runDir, "revision"), "1", 0o644); err != nil {
		t.Fatal(err)
	}

	if err := cmd.Wait(); err != nil {
		t.Fatalf("run-root-tasks.sh failed: %v", err)
	}

	// Deferred root init ran and wrote .boot-init-ran.
	if _, err := os.Stat(filepath.Join(inited, ".boot-init-ran")); err != nil {
		t.Fatalf("missing .boot-init-ran after fail-open catch-up: %v", err)
	}
	if got, _ := os.ReadFile(filepath.Join(state, "delayed-init.exit")); strings.TrimSpace(string(got)) != "0" {
		t.Fatalf("delayed-init.exit = %q, want 0", got)
	}
	if got, _ := os.ReadFile(filepath.Join(state, "delayed-init.log")); strings.TrimSpace(string(got)) != "ran-after-fail-open" {
		t.Fatalf("delayed-init.log = %q", got)
	}
	// Oversized root command log was rotated to chatty.log.1 (capped at 1024) and truncated.
	if info, err := os.Stat(filepath.Join(state, "chatty.log.1")); err != nil || info.Size() != 1024 {
		t.Fatalf("chatty.log.1 = (%v, %v), want size 1024", info, err)
	}
	if info, err := os.Stat(filepath.Join(state, "chatty.log")); err != nil || info.Size() != 0 {
		t.Fatalf("chatty.log = (%v, %v), want size 0 after rotation", info, err)
	}
	if got, _ := os.ReadFile(filepath.Join(state, "chatty.exit")); strings.TrimSpace(string(got)) != "0" {
		t.Fatalf("chatty.exit = %q, want 0", got)
	}

	// When .boot-init-ran already exists and root-tasks.sh is empty, run-root-tasks.sh exits 0 immediately without re-running init.
	if err := write(filepath.Join(runDir, "root-tasks.sh"), "", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runDir, "root-init.sh"), []byte("#!/bin/bash\nexit 99\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd2 := exec.CommandContext(t.Context(), "/bin/bash", "--noprofile", "--norc", filepath.Join(runDir, "run-root-tasks.sh"))
	cmd2.Env = cmd.Env
	if out, err := cmd2.CombinedOutput(); err != nil {
		t.Fatalf("run-root-tasks.sh with .boot-init-ran failed: %v: %s", err, out)
	}
}

func TestHookScriptHardensTasksDirsAndRootEntrypoints(t *testing.T) {
	if strings.Contains(Hook, `chown "$user" /run/idekube-tasks`) {
		t.Fatal("hook.sh must not give /run/idekube-tasks ownership to $user (enables rename attack against root/)")
	}
	for _, want := range []string{
		"chown 0:0 /run/idekube-tasks",
		"chmod 1777 /run/idekube-tasks",
		"rm -rf /run/idekube-tasks/root",
		"mkdir -m 0755 /run/idekube-tasks/root",
		"mkdir -p -m 0700 /var/lib/idekube/tasks",
		"chown 0:0 /var/lib/idekube/tasks",
		"chmod 0700 /var/lib/idekube/tasks",
		"for _ in 1 2 3 4 5 6 7 8 9 10",
		"/usr/bin/env -i",
		"/bin/bash --noprofile --norc \"$run/root-init.sh\"",
		"/var/lib/idekube/tasks/.boot-init-ran",
		"zz-idekube-root-tasks.conf",
		"[program:idekube-root-tasks]",
		"user=root",
		"/bin/bash --noprofile --norc $run/run-root-tasks.sh",
		"stdout_logfile=/run/idekube-tasks/root/.supervisor.log",
	} {
		if !strings.Contains(Hook, want) {
			t.Errorf("hook.sh missing required hardening line %q", want)
		}
	}
}
