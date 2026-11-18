package sidecar

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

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
	script := strings.ReplaceAll(Tasks([]*workerv1.Task{
		{Name: "build", Init: "echo built >> $HOME/builds", Command: "echo 'it''s up'"},
		{Name: "broken", Init: "exit 3", Command: "echo never"},
	}), "/run/idekube-tasks", state)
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
	if read("build.log") != "its up" || read("build.exit") != "0" {
		t.Errorf("build: %q, exit %q", read("build.log"), read("build.exit"))
	}
	if read("broken.exit") != "3" || strings.Contains(read("broken.log"), "never") {
		t.Errorf("a failed init stops its task: exit %q, log %q", read("broken.exit"), read("broken.log"))
	}
	if Tasks(nil) != "" {
		t.Error("no tasks, no script")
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
