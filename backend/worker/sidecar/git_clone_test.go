package sidecar

import (
	"bytes"
	"compress/zlib"
	"crypto/sha1" //nolint:gosec // Test helper constructs synthetic git packfile objects.
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
)

func locateGitHTTPBackend(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("needs git")
	}
	out, err := exec.CommandContext(t.Context(), "git", "--exec-path").Output()
	if err != nil {
		t.Skip("cannot locate git exec-path")
	}
	p := filepath.Join(strings.TrimSpace(string(out)), "git-http-backend")
	if _, err := os.Stat(p); err != nil {
		t.Skip("git-http-backend not available")
	}
	return p
}

func runGitCmd(t *testing.T, dir string, extraEnv []string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", args...)
	cmd.Dir = dir
	cmd.Env = append([]string{
		"PATH=" + os.Getenv("PATH"),
		"GIT_TERMINAL_PROMPT=0",
		"GIT_CONFIG_NOSYSTEM=1",
		"HOME=" + dir,
	}, extraEnv...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return string(out)
}

func TestCloneOnlyInSidecarHandlesDeltasSymlinksTagsDynamicAndCredIsolation(t *testing.T) {
	httpBackend := locateGitHTTPBackend(t)

	repoRoot := t.TempDir()
	seedEnv := []string{
		"GIT_AUTHOR_NAME=Seed", "GIT_AUTHOR_EMAIL=seed@example.test",
		"GIT_COMMITTER_NAME=Seed", "GIT_COMMITTER_EMAIL=seed@example.test",
	}

	// Build a rich repository with multiple commits, deltas, nested dirs,
	// executable scripts, symlinks, a secondary branch, and an annotated tag.
	richBare := filepath.Join(repoRoot, "rich.git")
	runGitCmd(t, repoRoot, seedEnv, "init", "--bare", "-q", "-b", "main", richBare)
	work := t.TempDir()
	runGitCmd(t, work, seedEnv, "init", "-q", "-b", "main")
	if err := os.MkdirAll(filepath.Join(work, "scripts", "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	baseBlob := strings.Repeat("delta-line-0123456789\n", 400)
	if err := os.WriteFile(filepath.Join(work, "data.txt"), []byte(baseBlob+"v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "scripts", "run.sh"), []byte("#!/bin/sh\necho ok\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "scripts", "sub", "note.txt"), []byte("nested\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("scripts/run.sh", filepath.Join(work, "run-link")); err != nil {
		t.Fatal(err)
	}
	runGitCmd(t, work, seedEnv, "add", ".")
	runGitCmd(t, work, seedEnv, "commit", "-q", "-m", "v1")
	runGitCmd(t, work, seedEnv, "tag", "-a", "v1.0", "-m", "release v1.0")

	// Second commit modifies data.txt slightly so git gc creates OFS_DELTA objects.
	if err := os.WriteFile(filepath.Join(work, "data.txt"), []byte(baseBlob+"v2-updated\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitCmd(t, work, seedEnv, "add", "data.txt")
	runGitCmd(t, work, seedEnv, "commit", "-q", "-m", "v2")
	runGitCmd(t, work, seedEnv, "push", "-q", richBare, "main", "--tags")

	// Secondary branch "dev" with its own file.
	runGitCmd(t, work, seedEnv, "checkout", "-q", "-b", "dev")
	if err := os.WriteFile(filepath.Join(work, "branch.txt"), []byte("from-dev\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitCmd(t, work, seedEnv, "add", "branch.txt")
	runGitCmd(t, work, seedEnv, "commit", "-q", "-m", "dev commit")
	runGitCmd(t, work, seedEnv, "push", "-q", richBare, "dev")
	runGitCmd(t, richBare, seedEnv, "gc", "--aggressive", "--prune=now", "-q")

	// Empty bare repository to verify empty repo handling.
	emptyBare := filepath.Join(repoRoot, "empty.git")
	runGitCmd(t, repoRoot, seedEnv, "init", "--bare", "-q", "-b", "main", emptyBare)

	const secretToken = "gho_super_secret_clone_only_token"
	var slowFirst atomic.Bool
	slowFirst.Store(true)
	inClone := make(chan struct{}, 1)
	releaseClone := make(chan struct{})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		raw, ok := strings.CutPrefix(auth, "Basic ")
		if !ok {
			w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
			http.Error(w, "auth required", http.StatusUnauthorized)
			return
		}
		dec, err := base64.StdEncoding.DecodeString(raw)
		if err != nil || string(dec) != "alice:"+secretToken {
			w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
			http.Error(w, "forbidden", http.StatusUnauthorized)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/git-upload-pack") && slowFirst.Swap(false) {
			select {
			case inClone <- struct{}{}:
			default:
			}
			<-releaseClone
		}
		(&cgi.Handler{
			Path: httpBackend,
			Dir:  repoRoot,
			Env:  []string{"GIT_PROJECT_ROOT=" + repoRoot, "GIT_HTTP_EXPORT_ALL=1", "REMOTE_USER=alice"},
		}).ServeHTTP(w, r)
	}))
	defer srv.Close()

	runDir, tasksDir, diskHome, diskData := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	if err := os.MkdirAll(filepath.Join(runDir, "ssh"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := write(filepath.Join(runDir, "run-tasks.sh"), RunTasks, 0o755); err != nil {
		t.Fatal(err)
	}

	s := New(Options{
		Dir:      runDir,
		TasksDir: tasksDir,
		VolumeMounts: []Mount{
			{Path: "/home/idekube", Disk: diskHome},
			{Path: "/mnt/data", Disk: diskData},
		},
		Log: slog.New(slog.DiscardHandler),
	})
	t.Cleanup(s.cloneRunner().closeAndWait)

	gitSrv, _, sockPath, err := s.startGitIPC(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = gitSrv.Close(); _ = os.Remove(sockPath) })

	host := strings.TrimPrefix(srv.URL, "http://")
	richURL := srv.URL + "/rich.git"
	emptyURL := srv.URL + "/empty.git"

	// Revision 1: initial clone_only repos (full main, annotated tag v1.0, empty).
	if err := s.apply(&workerv1.SidecarConfig{
		Revision: 1,
		Provision: []*workerv1.Provision{
			{Id: "git-rich", Dir: "projects/rich", Source: &workerv1.Provision_Git{Git: &workerv1.GitSource{Url: richURL, Mode: "clone_only"}}},
			{Id: "git-tag", Dir: "projects/tag-v1", Source: &workerv1.Provision_Git{Git: &workerv1.GitSource{Url: richURL, Ref: "v1.0", Mode: "clone_only"}}},
			{Id: "git-empty", Dir: "projects/empty", Source: &workerv1.Provision_Git{Git: &workerv1.GitSource{Url: emptyURL, Mode: "clone_only"}}},
		},
		GitRepoCredentials: []*workerv1.GitCredential{
			{Protocol: "http", Host: host, Path: "rich", Username: "alice", Password: secretToken, Mode: "clone_only", StepId: "git-rich"},
			{Protocol: "http", Host: host, Path: "rich", Username: "alice", Password: secretToken, Mode: "clone_only", StepId: "git-tag"},
			{Protocol: "http", Host: host, Path: "empty", Username: "alice", Password: secretToken, Mode: "clone_only", StepId: "git-empty"},
		},
	}); err != nil {
		t.Fatal(err)
	}

	// Wait until git-rich is actively mid-clone and hammer git.sock from an
	// adversarial workspace process trying to steal the clone_only token.
	select {
	case <-inClone:
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for in-flight clone_only request")
	}

	attackerClient := unixHTTPClient(sockPath)
	for _, step := range []string{"", "git-rich", "git-tag", "git-empty"} {
		for _, path := range []string{"rich.git", "rich", "empty.git"} {
			req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://localhost/credential",
				strings.NewReader(fmt.Sprintf("protocol=http\nhost=%s\npath=%s\n\n", host, path)))
			if step != "" {
				req.Header.Set("X-IDEKube-Clone-Step", step)
			}
			resp, err := attackerClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			body, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusNoContent || len(body) != 0 || strings.Contains(string(body), secretToken) {
				t.Fatalf("attacker stole clone_only credential during in-flight clone (step=%q path=%q): %d %q", step, path, resp.StatusCode, body)
			}
		}
	}
	close(releaseClone)

	if err := s.cloneRunner().wait(t.Context()); err != nil {
		t.Fatal(err)
	}

	// Verify rich clone: files, executable mode, symlink, git fsck, clean status, 2 commits.
	richDir := filepath.Join(diskHome, "projects/rich")
	if raw, err := os.ReadFile(filepath.Join(richDir, "data.txt")); err != nil || !strings.HasSuffix(string(raw), "v2-updated\n") {
		t.Fatalf("rich data.txt = (%q, %v)", raw, err)
	}
	if info, err := os.Stat(filepath.Join(richDir, "scripts/run.sh")); err != nil || info.Mode().Perm() != 0o755 {
		t.Fatalf("run.sh mode = %v, err = %v", info, err)
	}
	if link, err := os.Readlink(filepath.Join(richDir, "run-link")); err != nil || link != "scripts/run.sh" {
		t.Fatalf("run-link = (%q, %v)", link, err)
	}
	runGitCmd(t, richDir, nil, "fsck", "--full")
	if st := strings.TrimSpace(runGitCmd(t, richDir, nil, "status", "--porcelain")); st != "" {
		t.Fatalf("rich git status not clean: %q", st)
	}
	if count := strings.TrimSpace(runGitCmd(t, richDir, nil, "rev-list", "--count", "HEAD")); count != "2" {
		t.Fatalf("rich commit count = %q, want 2", count)
	}

	// Verify annotated tag clone checked out v1.0 cleanly.
	tagDir := filepath.Join(diskHome, "projects/tag-v1")
	if raw, err := os.ReadFile(filepath.Join(tagDir, "data.txt")); err != nil || !strings.HasSuffix(string(raw), "v1\n") {
		t.Fatalf("tag-v1 data.txt = (%q, %v)", raw, err)
	}
	runGitCmd(t, tagDir, nil, "fsck", "--full")
	if st := strings.TrimSpace(runGitCmd(t, tagDir, nil, "status", "--porcelain")); st != "" {
		t.Fatalf("tag-v1 git status not clean: %q", st)
	}

	// Verify empty repository initialized cleanly.
	emptyDir := filepath.Join(diskHome, "projects/empty")
	if _, err := os.Stat(filepath.Join(emptyDir, ".git/HEAD")); err != nil {
		t.Fatalf("empty repo missing .git/HEAD: %v", err)
	}

	// Revision 2: dynamically add a clone_only repo targeting a separate mounted
	// volume (/mnt/data/dyn-dev) on branch "dev" with shallow=true!
	if err := s.apply(&workerv1.SidecarConfig{
		Revision: 2,
		Provision: []*workerv1.Provision{
			{Id: "git-rich", Dir: "projects/rich", Source: &workerv1.Provision_Git{Git: &workerv1.GitSource{Url: richURL, Mode: "clone_only"}}},
			{Id: "git-dyn", Dir: "/mnt/data/dyn-dev", Source: &workerv1.Provision_Git{Git: &workerv1.GitSource{Url: richURL, Ref: "dev", Mode: "clone_only", Shallow: true}}},
		},
		GitRepoCredentials: []*workerv1.GitCredential{
			{Protocol: "http", Host: host, Path: "rich", Username: "alice", Password: secretToken, Mode: "clone_only", StepId: "git-rich"},
			{Protocol: "http", Host: host, Path: "rich", Username: "alice", Password: secretToken, Mode: "clone_only", StepId: "git-dyn"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.cloneRunner().wait(t.Context()); err != nil {
		t.Fatal(err)
	}
	dynDir := filepath.Join(diskData, "dyn-dev")
	if raw, err := os.ReadFile(filepath.Join(dynDir, "branch.txt")); err != nil || string(raw) != "from-dev\n" {
		t.Fatalf("dynamic clone_only branch.txt = (%q, %v)", raw, err)
	}
	if count := strings.TrimSpace(runGitCmd(t, dynDir, nil, "rev-list", "--count", "HEAD")); count != "1" {
		t.Fatalf("dynamic shallow clone_only commit count = %q, want 1", count)
	}
	runGitCmd(t, dynDir, nil, "fsck", "--full")

	// Verify ZERO occurrences of secretToken across runDir, tasksDir, and cloned volumes.
	for _, root := range []string{runDir, tasksDir, diskHome, diskData} {
		_ = filepath.WalkDir(root, func(p string, d os.DirEntry, werr error) error {
			if werr == nil && !d.IsDir() && d.Type().IsRegular() {
				raw, _ := os.ReadFile(p)
				if strings.Contains(string(raw), secretToken) {
					t.Errorf("secret token leaked to disk at %s", p)
				}
			}
			return nil
		})
	}
}

func TestCloneOnlyRunTasksPreservesSidecarExitAndWaitsBeforeTasks(t *testing.T) {
	httpBackend := locateGitHTTPBackend(t)

	repoRoot := t.TempDir()
	seedEnv := []string{
		"GIT_AUTHOR_NAME=Seed", "GIT_AUTHOR_EMAIL=seed@example.test",
		"GIT_COMMITTER_NAME=Seed", "GIT_COMMITTER_EMAIL=seed@example.test",
	}
	bare := filepath.Join(repoRoot, "starter.git")
	runGitCmd(t, repoRoot, seedEnv, "init", "--bare", "-q", "-b", "main", bare)
	work := t.TempDir()
	runGitCmd(t, work, seedEnv, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(work, "READY.txt"), []byte("from-sidecar\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitCmd(t, work, seedEnv, "add", ".")
	runGitCmd(t, work, seedEnv, "commit", "-q", "-m", "init")
	runGitCmd(t, work, seedEnv, "push", "-q", bare, "main")

	srv := httptest.NewServer(&cgi.Handler{
		Path: httpBackend,
		Dir:  repoRoot,
		Env:  []string{"GIT_PROJECT_ROOT=" + repoRoot, "GIT_HTTP_EXPORT_ALL=1"},
	})
	defer srv.Close()

	runDir, tasksDir, homeDir := t.TempDir(), t.TempDir(), t.TempDir()
	if err := os.MkdirAll(filepath.Join(runDir, "ssh"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := write(filepath.Join(runDir, "run-tasks.sh"), RunTasks, 0o755); err != nil {
		t.Fatal(err)
	}

	s := New(Options{
		Dir:          runDir,
		TasksDir:     tasksDir,
		VolumeMounts: []Mount{{Path: "/home/idekube", Disk: homeDir}},
		Log:          slog.New(slog.DiscardHandler),
	})
	t.Cleanup(s.cloneRunner().closeAndWait)

	if err := s.apply(&workerv1.SidecarConfig{
		Revision: 1,
		Provision: []*workerv1.Provision{
			{Id: "git-starter", Dir: "starter", Source: &workerv1.Provision_Git{Git: &workerv1.GitSource{
				Url: srv.URL + "/starter.git", Ref: "main", Mode: "clone_only",
			}}},
		},
		Tasks: []*workerv1.Task{
			{Name: "reader", Command: "cat $HOME/starter/READY.txt"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.cloneRunner().wait(t.Context()); err != nil {
		t.Fatal(err)
	}

	// Start run-tasks.sh AFTER sidecar already finished git-starter: run-tasks.sh
	// must NOT delete git-starter.exit / git-starter.log, and reader task sees READY.txt.
	cmd := exec.CommandContext(t.Context(), "/bin/bash", filepath.Join(runDir, "run-tasks.sh"))
	cmd.Dir = homeDir
	cmd.Env = []string{
		"HOME=" + homeDir,
		"PATH=" + os.Getenv("PATH"),
		"IDEKUBE_RUN_DIR=" + runDir,
		"IDEKUBE_TASKS_DIR=" + tasksDir,
		"IDEKUBE_POLL_INTERVAL=0.1",
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Signal(syscall.SIGTERM)
		_ = cmd.Wait()
	})

	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(filepath.Join(tasksDir, "reader.exit")); err == nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if raw, err := os.ReadFile(filepath.Join(tasksDir, "git-starter.exit")); err != nil || strings.TrimSpace(string(raw)) != "0" {
		t.Fatalf("run-tasks.sh clobbered git-starter.exit: (%q, %v)", raw, err)
	}
	if raw, err := os.ReadFile(filepath.Join(tasksDir, "reader.log")); err != nil || strings.TrimSpace(string(raw)) != "from-sidecar" {
		t.Fatalf("reader.log = (%q, %v), want from-sidecar", raw, err)
	}
}

func TestCloneOnlyRejectsSymlinkEscapesCrossOriginRedirectsAndUnsafeTree(t *testing.T) {
	// 1. Symlink escape at parent component inside shared volume is rejected.
	outside := t.TempDir()
	vol := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(vol, "escape-parent")); err != nil {
		t.Fatal(err)
	}
	intraTarget := filepath.Join(vol, "secret-dir")
	if err := os.MkdirAll(intraTarget, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(intraTarget, filepath.Join(vol, "intra-parent")); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(vol)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })

	if err := ensureSafeParentDirs(root, "escape-parent/sub"); err == nil {
		t.Fatal("ensureSafeParentDirs followed symlink escaping volume")
	}
	if err := ensureSafeParentDirs(root, "intra-parent/sub"); err == nil {
		t.Fatal("ensureSafeParentDirs followed intra-volume symlink parent")
	}

	// 2. Hostile TasksDir symlink is never overwritten.
	tasksDir := t.TempDir()
	victim := filepath.Join(outside, "victim.txt")
	if err := os.WriteFile(victim, []byte("untouched"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, filepath.Join(tasksDir, "git-evil.exit")); err != nil {
		t.Fatal(err)
	}
	if err := writeTaskFileInRoot(tasksDir, "git-evil.exit", "0\n"); !errors.Is(err, errNotRegular) {
		t.Fatalf("writeTaskFileInRoot on symlink = %v, want errNotRegular", err)
	}
	if raw, _ := os.ReadFile(victim); string(raw) != "untouched" {
		t.Fatalf("symlink victim was modified: %q", raw)
	}

	// 3. Cross-origin redirect strips Authorization header.
	var mu sync.Mutex
	var gotAuthOnRedirect string
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gotAuthOnRedirect = r.Header.Get("Authorization")
		mu.Unlock()
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer other.Close()

	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/info/refs?service=git-upload-pack", http.StatusFound)
	}))
	defer redirector.Close()

	dstDir := t.TempDir()
	dstRoot, err := os.OpenRoot(dstDir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = dstRoot.Close() }()
	err = gitSmartHTTPClone(t.Context(), redirector.Client(), redirector.URL+"/repo.git", "", false, &gitCredPair{username: "alice", password: "secret"}, dstRoot)
	if err == nil {
		t.Fatal("expected clone against unauthorized redirect target to fail")
	}
	mu.Lock()
	leaked := gotAuthOnRedirect
	mu.Unlock()
	if leaked != "" {
		t.Fatalf("Authorization header leaked across cross-origin redirect: %q", leaked)
	}

	// 4. Malicious git tree containing ".git" entry is rejected during checkout.
	badRootDir := t.TempDir()
	badRoot, err := os.OpenRoot(badRootDir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = badRoot.Close() }()
	blobOID, err := writeLooseGitObject(badRoot, "blob", []byte("pwned"))
	if err != nil {
		t.Fatal(err)
	}
	var treeBuf bytes.Buffer
	treeBuf.WriteString("100644 .git\x00")
	treeBuf.Write(blobOID[:])
	treeOID, err := writeLooseGitObject(badRoot, "tree", treeBuf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	var entries []gitIndexEntry
	if err := checkoutGitTree(badRoot, treeOID, "", 0, &entries); err == nil {
		t.Fatal("checkoutGitTree accepted unsafe .git tree entry")
	}

	// 5. Startup retry recovers when fresh PVC parent dir briefly returns EACCES.
	if os.Geteuid() != 0 {
		permVol := t.TempDir()
		if err := os.Chmod(permVol, 0o555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(permVol, 0o755) })
		permRoot, err := os.OpenRoot(permVol)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = permRoot.Close() }()
		go func() {
			time.Sleep(250 * time.Millisecond)
			_ = os.Chmod(permVol, 0o755)
		}()
		stage, err := createStagingDirWithStartupRetry(t.Context(), permRoot, "work", time.Now())
		if err != nil {
			t.Fatalf("createStagingDirWithStartupRetry failed after chmod recovery: %v", err)
		}
		_ = permRoot.RemoveAll(stage)
	}
}

func TestUnpackGitPackFileRejectsCorruptChecksumAndAppliesRefDelta(t *testing.T) {
	// Construct a minimal valid packfile containing a blob + REF_DELTA object
	// (with REF_DELTA appearing BEFORE its base to exercise deferred resolution).
	baseData := []byte("hello world from base blob\n")
	header := fmt.Sprintf("blob %d\x00", len(baseData))
	baseHash := sha1.New() //nolint:gosec // Git object SHA-1.
	_, _ = baseHash.Write([]byte(header))
	_, _ = baseHash.Write(baseData)
	var baseOID [20]byte
	copy(baseOID[:], baseHash.Sum(nil))

	// Delta: copy "hello " (off 0, len 6), insert "delta!" (6 bytes).
	var delta bytes.Buffer
	delta.WriteByte(byte(len(baseData))) // src size
	delta.WriteByte(12)                  // dst size
	delta.WriteByte(0x80 | 0x10)         // copy, size byte follows (off=0)
	delta.WriteByte(6)
	delta.WriteByte(6) // insert 6 bytes
	delta.WriteString("delta!")

	encodeObj := func(buf *bytes.Buffer, objType byte, extra []byte, payload []byte) {
		n := len(payload)
		first := (objType << 4) | byte(n&0x0f)
		n >>= 4
		if n > 0 {
			first |= 0x80
		}
		buf.WriteByte(first)
		for n > 0 {
			b := byte(n & 0x7f)
			n >>= 7
			if n > 0 {
				b |= 0x80
			}
			buf.WriteByte(b)
		}
		buf.Write(extra)
		zw := zlib.NewWriter(buf)
		_, _ = zw.Write(payload)
		_ = zw.Close()
	}

	var pack bytes.Buffer
	pack.WriteString("PACK")
	_ = binary.Write(&pack, binary.BigEndian, uint32(2))
	_ = binary.Write(&pack, binary.BigEndian, uint32(2))
	encodeObj(&pack, 7, baseOID[:], delta.Bytes())
	encodeObj(&pack, 3, nil, baseData)
	sum := sha1.Sum(pack.Bytes()) //nolint:gosec // Git packfile SHA-1 trailer.
	pack.Write(sum[:])

	dstDir := t.TempDir()
	dstRoot, err := os.OpenRoot(dstDir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = dstRoot.Close() }()

	pf, err := dstRoot.OpenFile(".test.pack", os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = pf.Close() }()
	if _, err := pf.Write(pack.Bytes()); err != nil {
		t.Fatal(err)
	}
	if err := unpackGitPackFile(pf, int64(pack.Len()), dstRoot); err != nil {
		t.Fatalf("unpackGitPackFile valid REF_DELTA failed: %v", err)
	}

	// Verify resolved delta blob exists with exact content "hello delta!".
	wantData := []byte("hello delta!")
	wantHdr := fmt.Sprintf("blob %d\x00", len(wantData))
	wh := sha1.New() //nolint:gosec // Git object SHA-1.
	_, _ = wh.Write([]byte(wantHdr))
	_, _ = wh.Write(wantData)
	var wantOID [20]byte
	copy(wantOID[:], wh.Sum(nil))
	typ, got, err := readLooseGitObject(dstRoot, wantOID)
	if err != nil || typ != "blob" || string(got) != "hello delta!" {
		t.Fatalf("resolved REF_DELTA = (%q, %q, %v), want (blob, hello delta!, nil)", typ, got, err)
	}

	// Corrupt checksum must fail.
	corrupt := append([]byte(nil), pack.Bytes()...)
	corrupt[len(corrupt)-1] ^= 0xff
	cf, err := dstRoot.OpenFile(".corrupt.pack", os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cf.Close() }()
	_, _ = cf.Write(corrupt)
	if err := unpackGitPackFile(cf, int64(len(corrupt)), dstRoot); err == nil {
		t.Fatal("unpackGitPackFile accepted corrupted SHA-1 packfile")
	}
}
