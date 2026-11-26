package sidecar

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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
