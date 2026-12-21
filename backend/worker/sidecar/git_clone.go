package sidecar

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"context"
	"crypto/rand"
	"crypto/sha1" //nolint:gosec // Git object format and pack/index checksums use SHA-1.
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
)

const (
	// Non-secret marker file inside s.Dir (read-only to the workspace, survives
	// sidecar restarts) recording clone_only step IDs already completed.
	cloneDoneFile = "clone-done"

	// Limits protecting the sidecar's memory and disk budgets against hostile
	// remotes during clone_only fetches (sidecar pod memory limit is 64Mi).
	maxGitPktLine           = 65536
	maxGitDiscovery         = 8 << 20
	maxGitProgressBytes     = 1 << 20
	maxGitPackBytes         = 512 << 20
	maxGitUnpackedBytes     = 1 << 30
	maxGitObjectBytes       = 16 << 20
	maxGitPendingDeltaBytes = 8 << 20
	maxGitObjects           = 200_000
	maxGitCheckoutEntries   = 100_000
	maxGitCheckoutBytes     = 512 << 20
	maxGitTreeDepth         = 128
	maxGitDeltaPasses       = 64
	maxGitRedirects         = 5
	cloneStepTimeout        = 5 * time.Minute
	maxConcurrentClones     = 2
	// Startup retry window when a fresh PVC root is still owned by root until
	// the workspace container's startup hook chowns it to the workspace user.
	clonePermRetryWindow = 45 * time.Second
)

type cloneOnlyTask struct {
	stepID  string
	dir     string
	rawURL  string
	ref     string
	shallow bool
	hasCred bool
	cred    gitCredPair
}

type cloneStepState uint8

const (
	clonePending cloneStepState = iota
	cloneRunning
	cloneSucceeded
	cloneFailed
)

type cloneStepRecord struct {
	state    cloneStepState
	specHash string
}

// cloneOnlyRunner performs clone_only repository clones directly inside the
// trusted sidecar container using os.OpenRoot confinement. Credentials for
// clone_only repositories stay strictly inside this runner and are never
// exposed over /run/idekube/git.sock or written to disk.
type cloneOnlyRunner struct {
	mu       sync.Mutex
	dir      string
	tasksDir string
	mounts   []Mount
	log      *slog.Logger
	started  time.Time
	client   *http.Client

	baseCtx context.Context
	cancel  context.CancelFunc

	steps map[string]cloneStepRecord
	sem   chan struct{}
	wg    sync.WaitGroup
}

func cloneSpecHash(t cloneOnlyTask) string {
	// Include credential presence/identity without storing plaintext secrets.
	h := sha256.New()
	_, _ = h.Write([]byte(t.rawURL))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(t.ref))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(t.dir))
	_, _ = h.Write([]byte{0})
	if t.shallow {
		_, _ = h.Write([]byte("1"))
	} else {
		_, _ = h.Write([]byte("0"))
	}
	_, _ = h.Write([]byte{0})
	if t.hasCred {
		_, _ = h.Write([]byte(t.cred.username))
		_, _ = h.Write([]byte{0})
		_, _ = h.Write([]byte(t.cred.password))
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

func newCloneOnlyRunner(dir, tasksDir string, mounts []Mount, started time.Time, log *slog.Logger) *cloneOnlyRunner {
	ctx, cancel := context.WithCancel(context.Background())
	r := &cloneOnlyRunner{
		dir:      dir,
		tasksDir: tasksDir,
		mounts:   slices.Clone(mounts),
		log:      log,
		started:  started,
		baseCtx:  ctx,
		cancel:   cancel,
		steps:    map[string]cloneStepRecord{},
		sem:      make(chan struct{}, maxConcurrentClones),
	}
	r.loadDone()
	return r
}

func (r *cloneOnlyRunner) bindContext(ctx context.Context) {
	r.mu.Lock()
	oldCancel := r.cancel
	r.baseCtx, r.cancel = context.WithCancel(ctx)
	r.mu.Unlock()
	if oldCancel != nil {
		oldCancel()
	}
}

func (r *cloneOnlyRunner) closeAndWait() {
	r.mu.Lock()
	cancel := r.cancel
	r.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	r.wg.Wait()
}

func (r *cloneOnlyRunner) wait(ctx context.Context) error {
	done := make(chan struct{})
	go func() {
		r.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (r *cloneOnlyRunner) loadDone() {
	if r.dir == "" {
		return
	}
	raw, err := os.ReadFile(filepath.Join(r.dir, cloneDoneFile))
	if err != nil {
		return
	}
	for line := range strings.SplitSeq(string(raw), "\n") {
		if sid := strings.TrimSpace(line); sid != "" {
			r.steps[sid] = cloneStepRecord{state: cloneSucceeded}
		}
	}
}

func (r *cloneOnlyRunner) persistDoneLocked() {
	if r.dir == "" {
		return
	}
	if _, err := os.Stat(r.dir); err != nil {
		return
	}
	keys := make([]string, 0, len(r.steps))
	for k, rec := range r.steps {
		if rec.state == cloneSucceeded {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	var b strings.Builder
	for _, k := range keys {
		b.WriteString(k)
		b.WriteByte('\n')
	}
	_ = write(filepath.Join(r.dir, cloneDoneFile), b.String(), 0o644)
}

func (r *cloneOnlyRunner) setStepState(stepID string, state cloneStepState, specHash string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	prev := r.steps[stepID]
	if state == clonePending {
		delete(r.steps, stepID)
		if prev.state == cloneSucceeded {
			r.persistDoneLocked()
		}
		return
	}
	r.steps[stepID] = cloneStepRecord{state: state, specHash: specHash}
	if state == cloneSucceeded && prev.state != cloneSucceeded {
		r.persistDoneLocked()
	}
}

// sync inspects cfg for clone_only provisioning steps and launches any pending
// ones inside the sidecar. Existing directories and previously completed steps
// are marked done immediately without retaining credentials.
func (r *cloneOnlyRunner) sync(cfg *workerv1.SidecarConfig) {
	credsByStep := map[string]struct {
		key  gitCredKey
		pair gitCredPair
	}{}
	for _, c := range cfg.GitRepoCredentials {
		if c.Mode != "clone_only" {
			continue
		}
		sid := strings.TrimSpace(c.StepId)
		if sid == "" || !cleanCredValue(c.Username) || !cleanCredValue(c.Password) {
			continue
		}
		key, ok := normalizeGitCoord(c.Protocol, c.Host, c.Path)
		if !ok {
			continue
		}
		credsByStep[sid] = struct {
			key  gitCredKey
			pair gitCredPair
		}{key: key, pair: gitCredPair{username: c.Username, password: c.Password}}
	}

	activeSteps := map[string]bool{}
	var pending []cloneOnlyTask
	for _, p := range cfg.Provision {
		g := p.GetGit()
		if g == nil || g.Mode != "clone_only" {
			continue
		}
		sid := strings.TrimSpace(p.Id)
		if sid == "" {
			continue
		}
		activeSteps[sid] = true
		task := cloneOnlyTask{
			stepID:  sid,
			dir:     p.Dir,
			rawURL:  g.Url,
			ref:     g.Ref,
			shallow: g.Shallow,
		}
		if entry, ok := credsByStep[sid]; ok {
			if urlKey, ok := gitCoordFromURL(g.Url); ok && urlKey == entry.key {
				task.hasCred = true
				task.cred = entry.pair
			}
		}
		pending = append(pending, task)
	}

	r.mu.Lock()
	doneChanged := false
	for sid, rec := range r.steps {
		if !activeSteps[sid] && rec.state != cloneRunning {
			if rec.state == cloneSucceeded {
				doneChanged = true
			}
			delete(r.steps, sid)
		}
	}
	if doneChanged {
		r.persistDoneLocked()
	}

	type scheduledClone struct {
		task     cloneOnlyTask
		specHash string
	}
	var toRun []scheduledClone
	for _, task := range pending {
		specHash := cloneSpecHash(task)
		rec := r.steps[task.stepID]
		switch rec.state {
		case cloneSucceeded, cloneRunning:
			continue
		case cloneFailed:
			// Only retry a failed clone when its spec (URL, branch, dir, or credentials) changes.
			if rec.specHash == specHash {
				continue
			}
		case clonePending:
		}
		if targetExistsInMounts(task.dir, r.mounts) {
			r.steps[task.stepID] = cloneStepRecord{state: cloneSucceeded, specHash: specHash}
			r.persistDoneLocked()
			_ = writeTaskFileInRoot(r.tasksDir, task.stepID+".exit", "0\n")
			continue
		}
		r.steps[task.stepID] = cloneStepRecord{state: cloneRunning, specHash: specHash}
		toRun = append(toRun, scheduledClone{task: task, specHash: specHash})
	}
	baseCtx := r.baseCtx
	r.mu.Unlock()

	for _, item := range toRun {
		r.wg.Add(1)
		go func(t cloneOnlyTask, specHash string) {
			defer r.wg.Done()
			outcome := clonePending
			defer func() {
				if rec := recover(); rec != nil {
					if r.log != nil {
						r.log.Error("clone_only worker panicked", "step", t.stepID, "panic", rec)
					}
					_ = appendTaskLogInRoot(r.tasksDir, t.stepID+".log", "clone failed: internal error\n")
					_ = writeTaskFileInRoot(r.tasksDir, t.stepID+".exit", "1\n")
					outcome = cloneFailed
				}
				// Ensure credentials cannot linger in the task struct.
				t.cred = gitCredPair{}
				t.hasCred = false
				r.setStepState(t.stepID, outcome, specHash)
			}()

			select {
			case r.sem <- struct{}{}:
				defer func() { <-r.sem }()
			case <-baseCtx.Done():
				return
			}
			outcome = r.execute(baseCtx, &t)
		}(item.task, item.specHash)
	}
}

func (r *cloneOnlyRunner) execute(ctx context.Context, task *cloneOnlyTask) cloneStepState {
	cloneCtx, cancel := context.WithTimeout(ctx, cloneStepTimeout)
	defer cancel()

	// Clear any stale exit marker and record start in the step's log so the UI
	// reflects "running" while the clone proceeds.
	removeTaskFileInRoot(r.tasksDir, task.stepID+".exit")
	safeURL := sanitizeURLForLog(task.rawURL)
	_ = appendTaskLogInRoot(r.tasksDir, task.stepID+".log", fmt.Sprintf("cloning %s into %s\n", safeURL, task.dir))

	err := r.cloneIntoVolume(cloneCtx, task)
	// Scrub credentials immediately once network/clone work finishes.
	task.cred = gitCredPair{}
	task.hasCred = false

	if err != nil {
		if errors.Is(err, context.Canceled) && ctx.Err() != nil {
			// Sidecar is shutting down; leave state clean for next start.
			return clonePending
		}
		if r.log != nil {
			r.log.Warn("clone_only repository failed", "step", task.stepID, "dir", task.dir, "error", err)
		}
		_ = appendTaskLogInRoot(r.tasksDir, task.stepID+".log", fmt.Sprintf("error: %s\n", err.Error()))
		_ = writeTaskFileInRoot(r.tasksDir, task.stepID+".exit", "1\n")
		return cloneFailed
	}

	_ = appendTaskLogInRoot(r.tasksDir, task.stepID+".log", "clone completed\n")
	_ = writeTaskFileInRoot(r.tasksDir, task.stepID+".exit", "0\n")
	return cloneSucceeded
}

func (r *cloneOnlyRunner) cloneIntoVolume(ctx context.Context, task *cloneOnlyTask) error {
	mount, targetRel, err := resolveProvisionTarget(task.dir, r.mounts)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(mount.Disk)
	if err != nil {
		return fmt.Errorf("opening volume root: %w", err)
	}
	defer func() { _ = root.Close() }()

	parentRel := path.Dir(targetRel)
	targetName := path.Base(targetRel)

	parentRoot, stageName, alreadyExists, err := openParentAndCreateStagingWithStartupRetry(ctx, root, parentRel, targetName, r.started)
	if err != nil {
		return err
	}
	if parentRoot != nil && parentRoot != root {
		defer func() { _ = parentRoot.Close() }()
	}
	if alreadyExists {
		return nil
	}
	committed := false
	defer func() {
		if !committed {
			_ = parentRoot.RemoveAll(stageName)
		}
	}()

	subRoot, err := openVerifiedSubRoot(parentRoot, stageName)
	if err != nil {
		return fmt.Errorf("opening staging root: %w", err)
	}

	var cred *gitCredPair
	if task.hasCred {
		c := task.cred
		cred = &c
	}
	httpClient := r.client
	if httpClient == nil {
		httpClient = defaultGitCloneClient()
		defer httpClient.CloseIdleConnections()
	}
	cloneErr := gitSmartHTTPClone(ctx, httpClient, task.rawURL, task.ref, task.shallow, cred, subRoot)
	_ = subRoot.Close()
	if cloneErr != nil {
		return cloneErr
	}

	// Re-verify target does not exist inside the pinned parentRoot before atomic
	// publish so we never overwrite files created concurrently in the workspace.
	if _, err := parentRoot.Lstat(targetName); err == nil {
		return nil
	}
	if err := parentRoot.Rename(stageName, targetName); err != nil {
		if _, statErr := parentRoot.Lstat(targetName); statErr == nil {
			return nil
		}
		return fmt.Errorf("publishing cloned repository: %w", err)
	}
	committed = true
	return nil
}

// openVerifiedSubRoot opens a single-component child directory as an *os.Root
// after verifying via Lstat + SameFile that it is a real directory and was not
// swapped for an intra-volume symlink.
func openVerifiedSubRoot(parent *os.Root, name string) (*os.Root, error) {
	info1, err := parent.Lstat(name)
	if err != nil {
		return nil, err
	}
	if info1.Mode()&os.ModeSymlink != 0 || !info1.IsDir() {
		return nil, fmt.Errorf("path %q is not a directory", name)
	}
	sub, err := parent.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	dot, err := sub.Open(".")
	if err != nil {
		_ = sub.Close()
		return nil, err
	}
	info2, statErr := dot.Stat()
	_ = dot.Close()
	if statErr != nil {
		_ = sub.Close()
		return nil, statErr
	}
	if !info2.IsDir() || !os.SameFile(info1, info2) {
		_ = sub.Close()
		return nil, fmt.Errorf("path %q changed during open", name)
	}
	return sub, nil
}

// openSafeParentRoot steps through parentRel one component at a time, creating
// missing directories and pinning each verified real directory as an *os.Root
// so subsequent operations use single-component names immune to parent-symlink
// TOCTOU swaps by a hostile workspace container.
func openSafeParentRoot(root *os.Root, parentRel string) (*os.Root, error) {
	if parentRel == "" || parentRel == "." {
		return root, nil
	}
	parts := strings.Split(parentRel, "/")
	cur := root
	for _, part := range parts {
		if part == "" || part == "." || part == ".." {
			if cur != root {
				_ = cur.Close()
			}
			return nil, fmt.Errorf("invalid parent directory segment %q", part)
		}
		if _, err := cur.Lstat(part); errors.Is(err, os.ErrNotExist) {
			if mkErr := cur.Mkdir(part, 0o755); mkErr != nil && !errors.Is(mkErr, os.ErrExist) {
				if cur != root {
					_ = cur.Close()
				}
				return nil, mkErr
			}
		} else if err != nil {
			if cur != root {
				_ = cur.Close()
			}
			return nil, err
		}
		next, err := openVerifiedSubRoot(cur, part)
		if cur != root {
			_ = cur.Close()
		}
		if err != nil {
			return nil, fmt.Errorf("parent path %q: %w", part, err)
		}
		cur = next
	}
	return cur, nil
}

// openParentAndCreateStagingWithStartupRetry opens the verified parentRoot and
// allocates a random single-component staging directory inside it. On a freshly
// started pod, Kubernetes PVCs may briefly be owned by root:root 0755 until
// the workspace container's startup hook chowns the mount root.
func openParentAndCreateStagingWithStartupRetry(
	ctx context.Context,
	root *os.Root,
	parentRel, targetName string,
	started time.Time,
) (parentRoot *os.Root, stageName string, alreadyExists bool, err error) {
	deadline := started.Add(clonePermRetryWindow)
	delay := 200 * time.Millisecond
	for {
		pr, err := openSafeParentRoot(root, parentRel)
		if err == nil {
			if _, statErr := pr.Lstat(targetName); statErr == nil {
				return pr, "", true, nil
			} else if !errors.Is(statErr, os.ErrNotExist) {
				if pr != root {
					_ = pr.Close()
				}
				return nil, "", false, fmt.Errorf("checking target directory: %w", statErr)
			}
			stage, mkErr := createStagingName(pr)
			if mkErr == nil {
				return pr, stage, false, nil
			}
			if pr != root {
				_ = pr.Close()
			}
			err = mkErr
		}
		// Never retry read-only volumes or symlink/path violations.
		if !errors.Is(err, os.ErrPermission) || errors.Is(err, syscall.EROFS) || time.Now().After(deadline) {
			return nil, "", false, err
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, "", false, ctx.Err()
		case <-timer.C:
		}
		delay = min(delay*2, 2*time.Second)
	}
}

func createStagingName(parentRoot *os.Root) (string, error) {
	for range 8 {
		name := ".idekube-clone-" + rand.Text()
		if err := parentRoot.Mkdir(name, 0o700); err != nil {
			if errors.Is(err, os.ErrExist) {
				continue
			}
			return "", err
		}
		return name, nil
	}
	return "", errors.New("could not allocate unique staging directory")
}

func isHomeMount(m string) bool {
	m = path.Clean(m)
	return m == "/root" || (strings.HasPrefix(m, "/home/") && len(m) > len("/home/"))
}

// resolveProvisionTarget maps a provisioning step's target dir (relative to the
// workspace home mount, or absolute inside a mounted volume) to its isolated
// sidecar Mount and relative path inside Mount.Disk. Never escapes configured
// mounts.
func resolveProvisionTarget(dir string, mounts []Mount) (Mount, string, error) {
	if dir == "" || strings.ContainsRune(dir, 0) {
		return Mount{}, "", errors.New("empty or invalid target directory")
	}
	if len(mounts) == 0 {
		return Mount{}, "", fmt.Errorf("no mounted volumes available for target %q", dir)
	}
	if strings.HasPrefix(dir, "/") {
		cleanAbs := path.Clean(dir)
		var best Mount
		for _, m := range mounts {
			if m.Path == "" || m.Disk == "" {
				continue
			}
			if cleanAbs != m.Path && !strings.HasPrefix(cleanAbs, m.Path+"/") {
				continue
			}
			if len(m.Path) > len(best.Path) {
				best = m
			}
		}
		if best.Path == "" {
			return Mount{}, "", fmt.Errorf("target path %q is not inside any mounted volume", dir)
		}
		rel := strings.TrimPrefix(strings.TrimPrefix(cleanAbs, best.Path), "/")
		if rel == "" || rel == "." {
			return Mount{}, "", fmt.Errorf("target path %q cannot replace a volume mount root", dir)
		}
		return best, rel, nil
	}
	clean := path.Clean(dir)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || strings.HasPrefix(clean, "/") {
		return Mount{}, "", fmt.Errorf("invalid relative target directory %q", dir)
	}
	for _, m := range mounts {
		if m.Path != "" && m.Disk != "" && isHomeMount(m.Path) {
			return m, clean, nil
		}
	}
	for _, m := range mounts {
		if m.Path != "" && m.Disk != "" {
			return m, clean, nil
		}
	}
	return Mount{}, "", fmt.Errorf("no mounted volumes available for target %q", dir)
}

func targetExistsInMounts(dir string, mounts []Mount) bool {
	m, rel, err := resolveProvisionTarget(dir, mounts)
	if err != nil {
		return false
	}
	root, err := os.OpenRoot(m.Disk)
	if err != nil {
		return false
	}
	defer func() { _ = root.Close() }()
	_, err = root.Lstat(rel)
	return err == nil
}

func gitCoordFromURL(raw string) (gitCredKey, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return gitCredKey{}, false
	}
	return normalizeGitCoord(u.Scheme, u.Host, u.Path)
}

func sanitizeURLForLog(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "<invalid-url>"
	}
	u.User = nil
	u.RawQuery = ""
	u.Fragment = ""
	return u.String()
}

func writeTaskFileInRoot(tasksDir, name, content string) error {
	if tasksDir == "" || name == "" {
		return nil
	}
	root, err := os.OpenRoot(tasksDir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	if info, err := root.Lstat(name); err == nil && (info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular()) {
		return errNotRegular
	}
	tmp := ".sidecar-" + rand.Text()
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	renamed := false
	defer func() {
		if f != nil {
			_ = f.Close()
		}
		if !renamed {
			_ = root.Remove(tmp)
		}
	}()
	if _, err := f.WriteString(content); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		f = nil
		return err
	}
	f = nil
	if err := root.Rename(tmp, name); err != nil {
		return err
	}
	renamed = true
	return nil
}

func appendTaskLogInRoot(tasksDir, name, line string) error {
	if tasksDir == "" || name == "" {
		return nil
	}
	root, err := os.OpenRoot(tasksDir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	if info, err := root.Lstat(name); err == nil && (info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular()) {
		return errNotRegular
	}
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_APPEND|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0o644)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return errNotRegular
	}
	_, err = f.WriteString(line)
	return err
}

func removeTaskFileInRoot(tasksDir, name string) {
	if tasksDir == "" || name == "" {
		return
	}
	root, err := os.OpenRoot(tasksDir)
	if err != nil {
		return
	}
	defer func() { _ = root.Close() }()
	if info, err := root.Lstat(name); err == nil && info.Mode().IsRegular() {
		_ = root.Remove(name)
	}
}

// --- Pure-Go Git Smart HTTP v1 cloner confined to *os.Root ---

func defaultGitCloneClient() *http.Client {
	transport := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   15 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		TLSHandshakeTimeout:   15 * time.Second,
		ResponseHeaderTimeout: 60 * time.Second,
		IdleConnTimeout:       30 * time.Second,
		ForceAttemptHTTP2:     true,
	}
	return &http.Client{Transport: transport}
}

func sameGitOrigin(a, b *url.URL) bool {
	p1, h1, ok1 := normalizeGitHost(a.Scheme, a.Host)
	p2, h2, ok2 := normalizeGitHost(b.Scheme, b.Host)
	return ok1 && ok2 && p1 == p2 && h1 == h2
}

func cloneHTTPClientForOrigin(base *http.Client, initial *url.URL) *http.Client {
	c := *base
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= maxGitRedirects {
			return errors.New("too many redirects")
		}
		scheme := strings.ToLower(req.URL.Scheme)
		if scheme != "http" && scheme != "https" {
			return fmt.Errorf("disallowed redirect scheme %q", req.URL.Scheme)
		}
		if strings.EqualFold(initial.Scheme, "https") && scheme != "https" {
			return errors.New("refusing https to http redirect downgrade")
		}
		if !sameGitOrigin(initial, req.URL) {
			req.Header.Del("Authorization")
		}
		return nil
	}
	return &c
}

func parseAndValidateCloneURL(raw string) (*url.URL, string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.ContainsAny(trimmed, " \t\r\n\x00") {
		return nil, "", errors.New("invalid git repository URL")
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Host == "" || u.Hostname() == "" {
		return nil, "", errors.New("invalid git repository URL")
	}
	if u.User != nil {
		return nil, "", errors.New("repository URL must not contain embedded credentials")
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, "", fmt.Errorf("unsupported git URL scheme %q", u.Scheme)
	}
	u.Scheme = scheme
	u.RawQuery = ""
	u.Fragment = ""
	base := strings.TrimRight(u.String(), "/")
	return u, base, nil
}

type gitDiscovery struct {
	effectiveBase string
	refs          map[string][20]byte
	symrefs       map[string]string
	caps          map[string]bool
}

func gitSmartHTTPClone(ctx context.Context, baseClient *http.Client, rawURL, wantRef string, shallow bool, cred *gitCredPair, dst *os.Root) error {
	parsedURL, baseURL, err := parseAndValidateCloneURL(rawURL)
	if err != nil {
		return err
	}
	httpClient := cloneHTTPClientForOrigin(baseClient, parsedURL)

	authHeader := ""
	if cred != nil && (cred.username != "" || cred.password != "") {
		authHeader = "Basic " + base64.StdEncoding.EncodeToString([]byte(cred.username+":"+cred.password))
	}

	disc, err := gitDiscoverRefs(ctx, httpClient, parsedURL, baseURL, authHeader)
	if err != nil {
		return err
	}

	// Prepare base .git directory structure inside dst.
	for _, d := range []string{".git", ".git/objects", ".git/refs", ".git/refs/heads", ".git/refs/tags", ".git/refs/remotes", ".git/refs/remotes/origin"} {
		if err := dst.MkdirAll(d, 0o755); err != nil {
			return fmt.Errorf("creating %s: %w", d, err)
		}
	}

	wantOID, branchName, defaultBranch, emptyRepo, err := resolveGitTargetRef(disc, wantRef)
	if err != nil {
		return err
	}
	if emptyRepo {
		headBranch := branchName
		if headBranch == "" {
			headBranch = "main"
		}
		if !isSafeGitRef("refs/heads/" + headBranch) {
			return fmt.Errorf("unsafe git branch name %q", headBranch)
		}
		if err := writeGitFile(dst, ".git/HEAD", "ref: refs/heads/"+headBranch+"\n"); err != nil {
			return err
		}
		return writeGitConfig(dst, baseURL, headBranch)
	}

	// Select OIDs to fetch.
	wantOIDs := [][20]byte{wantOID}
	seenWant := map[[20]byte]bool{wantOID: true}
	if !shallow {
		refNames := make([]string, 0, len(disc.refs))
		for name := range disc.refs {
			refNames = append(refNames, name)
		}
		slices.Sort(refNames)
		for _, name := range refNames {
			if strings.HasSuffix(name, "^{}") {
				continue
			}
			if !strings.HasPrefix(name, "refs/heads/") && !strings.HasPrefix(name, "refs/tags/") {
				continue
			}
			oid := disc.refs[name]
			if !seenWant[oid] {
				seenWant[oid] = true
				wantOIDs = append(wantOIDs, oid)
			}
		}
	}

	shallowCommits, err := gitFetchAndUnpackPack(ctx, httpClient, parsedURL, disc, authHeader, wantOIDs, shallow, dst)
	if err != nil {
		return err
	}

	// Dereference annotated tags to reach the commit object.
	commitOID, treeOID, err := resolveCommitAndTree(dst, wantOID)
	if err != nil {
		return err
	}
	commitHex := hex.EncodeToString(commitOID[:])

	// Write HEAD and refs.
	if branchName != "" {
		if err := writeGitFile(dst, ".git/HEAD", "ref: refs/heads/"+branchName+"\n"); err != nil {
			return err
		}
		if err := writeGitRef(dst, "refs/heads/"+branchName, commitHex); err != nil {
			return err
		}
	} else {
		if err := writeGitFile(dst, ".git/HEAD", commitHex+"\n"); err != nil {
			return err
		}
	}

	for name, oid := range disc.refs {
		if strings.HasSuffix(name, "^{}") {
			continue
		}
		if !gitObjectExists(dst, oid) {
			continue
		}
		if b, ok := strings.CutPrefix(name, "refs/heads/"); ok {
			if err := writeGitRef(dst, "refs/remotes/origin/"+b, hex.EncodeToString(oid[:])); err != nil {
				return err
			}
		} else if t, ok := strings.CutPrefix(name, "refs/tags/"); ok {
			if err := writeGitRef(dst, "refs/tags/"+t, hex.EncodeToString(oid[:])); err != nil {
				return err
			}
		}
	}
	if defaultBranch != "" {
		if _, ok := disc.refs["refs/heads/"+defaultBranch]; ok && gitObjectExists(dst, disc.refs["refs/heads/"+defaultBranch]) {
			_ = writeGitFile(dst, ".git/refs/remotes/origin/HEAD", "ref: refs/remotes/origin/"+defaultBranch+"\n")
		}
	}
	if len(shallowCommits) > 0 {
		slices.Sort(shallowCommits)
		shallowCommits = slices.Compact(shallowCommits)
		if err := writeGitFile(dst, ".git/shallow", strings.Join(shallowCommits, "\n")+"\n"); err != nil {
			return err
		}
	}
	if err := writeGitConfig(dst, baseURL, branchName); err != nil {
		return err
	}

	// Checkout working tree strictly inside dst (*os.Root) with entry and byte
	// budgets against exponential Git tree DAG bombs, and build .git/index.
	var indexEntries []gitIndexEntry
	budget := &gitCheckoutBudget{maxEntries: maxGitCheckoutEntries, maxBytes: maxGitCheckoutBytes}
	if err := checkoutGitTree(ctx, dst, treeOID, "", 0, budget, &indexEntries); err != nil {
		return err
	}
	return writeGitIndex(dst, indexEntries)
}

func gitDiscoverRefs(ctx context.Context, client *http.Client, initialURL *url.URL, baseURL, authHeader string) (*gitDiscovery, error) {
	reqURL := baseURL + "/info/refs?service=git-upload-pack"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "git/2.47.0")
	req.Header.Set("Accept", "*/*")
	if authHeader != "" && sameGitOrigin(initialURL, req.URL) {
		req.Header.Set("Authorization", authHeader)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetching git refs: %w", unwrapURL(err))
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("git ref discovery returned HTTP %d", resp.StatusCode)
	}

	effectiveBase := baseURL
	if resp.Request != nil && resp.Request.URL != nil {
		final := *resp.Request.URL
		final.RawQuery = ""
		final.Fragment = ""
		if trimmed, ok := strings.CutSuffix(final.Path, "/info/refs"); ok {
			final.Path = trimmed
			effectiveBase = strings.TrimRight(final.String(), "/")
		}
	}

	disc := &gitDiscovery{
		effectiveBase: effectiveBase,
		refs:          map[string][20]byte{},
		symrefs:       map[string]string{},
		caps:          map[string]bool{},
	}

	br := bufio.NewReader(io.LimitReader(resp.Body, maxGitDiscovery))
	firstPkt, isFlush, err := readPktLine(br)
	if err != nil {
		return nil, fmt.Errorf("reading git ref advertisement: %w", err)
	}
	if !isFlush && strings.HasPrefix(string(firstPkt), "# service=git-upload-pack") {
		// Smart HTTP header is followed by a flush packet (0000).
		for {
			_, flush, err := readPktLine(br)
			if err != nil {
				return nil, fmt.Errorf("reading git service header: %w", err)
			}
			if flush {
				break
			}
		}
	} else if !isFlush {
		// Some servers omit the service header; parse firstPkt directly as a ref line.
		parseRefAdvLine(firstPkt, disc)
	}

	for {
		pkt, flush, err := readPktLine(br)
		if errors.Is(err, io.EOF) || flush {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("reading git refs: %w", err)
		}
		parseRefAdvLine(pkt, disc)
	}
	return disc, nil
}

func parseRefAdvLine(pkt []byte, disc *gitDiscovery) {
	line := strings.TrimRight(string(pkt), "\r\n")
	if line == "" {
		return
	}
	refPart, capPart, hasCaps := strings.Cut(line, "\x00")
	if hasCaps {
		for tok := range strings.FieldsSeq(capPart) {
			if target, ok := strings.CutPrefix(tok, "symref="); ok {
				if src, dst, ok := strings.Cut(target, ":"); ok {
					disc.symrefs[src] = dst
				}
			} else {
				disc.caps[tok] = true
			}
		}
	}
	oidHex, refName, ok := strings.Cut(refPart, " ")
	if !ok || len(oidHex) != 40 || refName == "" {
		return
	}
	if oidHex == "0000000000000000000000000000000000000000" && refName == "capabilities^{}" {
		return
	}
	raw, err := hex.DecodeString(oidHex)
	if err != nil || len(raw) != 20 {
		return
	}
	var oid [20]byte
	copy(oid[:], raw)
	disc.refs[refName] = oid
}

func resolveGitTargetRef(disc *gitDiscovery, wantRef string) (wantOID [20]byte, branchName, defaultBranch string, emptyRepo bool, err error) {
	if len(disc.refs) == 0 {
		return [20]byte{}, wantRef, wantRef, true, nil
	}
	if sym, ok := disc.symrefs["HEAD"]; ok {
		defaultBranch = strings.TrimPrefix(sym, "refs/heads/")
	}
	if wantRef == "" {
		headOID, ok := disc.refs["HEAD"]
		if !ok {
			return [20]byte{}, "", "", false, errors.New("remote repository has no HEAD ref")
		}
		if defaultBranch != "" {
			if bOID, ok := disc.refs["refs/heads/"+defaultBranch]; ok && bOID == headOID {
				return headOID, defaultBranch, defaultBranch, false, nil
			}
		}
		// Fall back to matching a branch with the same OID as HEAD.
		for _, preferred := range []string{"main", "master"} {
			if bOID, ok := disc.refs["refs/heads/"+preferred]; ok && bOID == headOID {
				return headOID, preferred, preferred, false, nil
			}
		}
		var branches []string
		for name, oid := range disc.refs {
			if b, ok := strings.CutPrefix(name, "refs/heads/"); ok && oid == headOID {
				branches = append(branches, b)
			}
		}
		slices.Sort(branches)
		if len(branches) > 0 {
			return headOID, branches[0], branches[0], false, nil
		}
		return headOID, "", "", false, nil
	}

	if oid, ok := disc.refs["refs/heads/"+wantRef]; ok {
		return oid, wantRef, defaultBranch, false, nil
	}
	if oid, ok := disc.refs["refs/tags/"+wantRef]; ok {
		return oid, "", defaultBranch, false, nil
	}
	if strings.HasPrefix(wantRef, "refs/") {
		if oid, ok := disc.refs[wantRef]; ok {
			b := strings.TrimPrefix(wantRef, "refs/heads/")
			if !strings.HasPrefix(wantRef, "refs/heads/") {
				b = ""
			}
			return oid, b, defaultBranch, false, nil
		}
	}
	return [20]byte{}, "", "", false, fmt.Errorf("remote ref %q not found", wantRef)
}

func gitFetchAndUnpackPack(
	ctx context.Context,
	client *http.Client,
	initialURL *url.URL,
	disc *gitDiscovery,
	authHeader string,
	wantOIDs [][20]byte,
	shallow bool,
	dst *os.Root,
) ([]string, error) {
	var caps []string
	if disc.caps["ofs-delta"] {
		caps = append(caps, "ofs-delta")
	}
	useSideband := false
	if disc.caps["side-band-64k"] {
		caps = append(caps, "side-band-64k")
		useSideband = true
	} else if disc.caps["side-band"] {
		caps = append(caps, "side-band")
		useSideband = true
	}
	if disc.caps["no-progress"] {
		caps = append(caps, "no-progress")
	}
	caps = append(caps, "agent=idekube-sidecar")

	var body bytes.Buffer
	for i, oid := range wantOIDs {
		line := "want " + hex.EncodeToString(oid[:])
		if i == 0 && len(caps) > 0 {
			line += " " + strings.Join(caps, " ")
		}
		writePktLine(&body, line+"\n")
	}
	if shallow {
		writePktLine(&body, "deepen 1\n")
	}
	body.WriteString("0000")
	writePktLine(&body, "done\n")

	reqURL := disc.effectiveBase + "/git-upload-pack"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, reqURL, bytes.NewReader(body.Bytes()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "git/2.47.0")
	req.Header.Set("Content-Type", "application/x-git-upload-pack-request")
	req.Header.Set("Accept", "application/x-git-upload-pack-result")
	if authHeader != "" && sameGitOrigin(initialURL, req.URL) {
		req.Header.Set("Authorization", authHeader)
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetching git packfile: %w", unwrapURL(err))
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("git-upload-pack returned HTTP %d", resp.StatusCode)
	}

	br := bufio.NewReaderSize(resp.Body, 64<<10)
	var shallowCommits []string

	// Parse pre-pack pkt-lines: shallow/unshallow lines (if shallow) and NAK.
	for {
		pkt, flush, err := readPktLine(br)
		if err != nil {
			return nil, fmt.Errorf("reading upload-pack negotiation: %w", err)
		}
		if flush {
			continue
		}
		line := strings.TrimRight(string(pkt), "\r\n")
		if oid, ok := strings.CutPrefix(line, "shallow "); ok && len(oid) == 40 {
			shallowCommits = append(shallowCommits, oid)
			continue
		}
		if strings.HasPrefix(line, "unshallow ") {
			continue
		}
		if line == "NAK" {
			break
		}
		if msg, ok := strings.CutPrefix(line, "ERR "); ok {
			return nil, fmt.Errorf("remote git error: %s", msg)
		}
		return nil, fmt.Errorf("unexpected upload-pack response line %q", line)
	}

	// Stream packfile to an unlinked temp file inside dst so memory stays
	// bounded, the workspace container cannot tamper with it on the shared
	// volume between verification and unpack, and the kernel reclaims it on crash.
	packTmp := ".pack-" + rand.Text()
	packFile, err := dst.OpenFile(packTmp, os.O_RDWR|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	defer func() { _ = packFile.Close() }()
	if err := dst.Remove(packTmp); err != nil {
		return nil, err
	}

	var packSize int64
	var progressBytes int64
	if useSideband {
		for {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			pkt, flush, err := readPktLine(br)
			if errors.Is(err, io.EOF) || flush {
				break
			}
			if err != nil {
				return nil, fmt.Errorf("reading side-band pack stream: %w", err)
			}
			if len(pkt) == 0 {
				continue
			}
			switch pkt[0] {
			case 1:
				chunk := pkt[1:]
				packSize += int64(len(chunk))
				if packSize > maxGitPackBytes {
					return nil, fmt.Errorf("packfile exceeds maximum size (%d bytes)", maxGitPackBytes)
				}
				if _, err := packFile.Write(chunk); err != nil {
					return nil, err
				}
			case 2:
				progressBytes += int64(len(pkt) - 1)
				if progressBytes > maxGitProgressBytes {
					return nil, fmt.Errorf("remote progress output exceeds limit (%d bytes)", maxGitProgressBytes)
				}
			case 3:
				return nil, fmt.Errorf("remote git error: %s", strings.TrimSpace(string(pkt[1:])))
			default:
				return nil, fmt.Errorf("unknown side-band channel %d", pkt[0])
			}
		}
	} else {
		n, err := io.Copy(packFile, io.LimitReader(br, maxGitPackBytes+1))
		if err != nil {
			return nil, fmt.Errorf("reading packfile: %w", err)
		}
		if n > maxGitPackBytes {
			return nil, fmt.Errorf("packfile exceeds maximum size (%d bytes)", maxGitPackBytes)
		}
		packSize = n
	}

	if err := unpackGitPackFile(ctx, packFile, packSize, dst); err != nil {
		return nil, err
	}
	return shallowCommits, nil
}

func writePktLine(w *bytes.Buffer, s string) {
	fmt.Fprintf(w, "%04x%s", len(s)+4, s)
}

func readPktLine(r *bufio.Reader) (payload []byte, flush bool, err error) {
	var lenHex [4]byte
	if _, err := io.ReadFull(r, lenHex[:]); err != nil {
		return nil, false, err
	}
	n, err := strconv.ParseInt(string(lenHex[:]), 16, 32)
	if err != nil {
		return nil, false, fmt.Errorf("invalid pkt-line length %q", string(lenHex[:]))
	}
	if n == 0 {
		return nil, true, nil
	}
	if n < 4 || n > maxGitPktLine {
		return nil, false, fmt.Errorf("pkt-line length %d out of range", n)
	}
	payload = make([]byte, n-4)
	if _, err := io.ReadFull(r, payload); err != nil {
		return nil, false, err
	}
	return payload, false, nil
}

type pendingPackDelta struct {
	objOffset  int64
	isOFS      bool
	baseOffset int64
	baseOID    [20]byte
	delta      []byte
}

func unpackGitPackFile(ctx context.Context, f *os.File, packSize int64, dst *os.Root) error {
	if packSize < 32 {
		return fmt.Errorf("packfile too small (%d bytes)", packSize)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	// Verify SHA-1 pack trailer over all bytes preceding the final 20 bytes.
	hasher := sha1.New() //nolint:gosec // Git packfile format requires SHA-1 verification.
	if _, err := io.CopyN(hasher, f, packSize-20); err != nil {
		return fmt.Errorf("hashing packfile: %w", err)
	}
	var wantSum [20]byte
	if _, err := io.ReadFull(f, wantSum[:]); err != nil {
		return fmt.Errorf("reading packfile checksum: %w", err)
	}
	if !bytes.Equal(hasher.Sum(nil), wantSum[:]) {
		return errors.New("packfile SHA-1 checksum mismatch")
	}

	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	var hdr [12]byte
	if _, err := io.ReadFull(f, hdr[:]); err != nil {
		return err
	}
	if string(hdr[:4]) != "PACK" {
		return errors.New("invalid packfile signature")
	}
	version := binary.BigEndian.Uint32(hdr[4:8])
	if version != 2 {
		return fmt.Errorf("unsupported packfile version %d", version)
	}
	numObjects := binary.BigEndian.Uint32(hdr[8:12])
	if numObjects > maxGitObjects {
		return fmt.Errorf("packfile exceeds maximum object count (%d)", maxGitObjects)
	}

	// Cap initial map pre-allocation hint against untrusted 4-byte headers.
	offsetToOID := make(map[int64][20]byte, min(int(numObjects), 4096))
	var pending []pendingPackDelta
	var pendingBytes int64
	var unpackedTotal int64

	bodyEnd := packSize - 20
	cr := &countingReader{r: io.LimitReader(f, bodyEnd-12)}
	br := bufio.NewReaderSize(cr, 32<<10)

	for range numObjects {
		if err := ctx.Err(); err != nil {
			return err
		}
		objOffset := int64(12) + cr.n - int64(br.Buffered())
		if objOffset >= bodyEnd {
			return errors.New("unexpected end of packfile")
		}
		b, err := br.ReadByte()
		if err != nil {
			return err
		}
		objType := (b >> 4) & 0x7
		size := int64(b & 0x0f)
		shift := uint(4)
		for b&0x80 != 0 {
			b, err = br.ReadByte()
			if err != nil {
				return err
			}
			if shift >= 60 {
				return errors.New("pack object size overflow")
			}
			size |= int64(b&0x7f) << shift
			shift += 7
		}
		if size > maxGitObjectBytes {
			return fmt.Errorf("pack object size %d exceeds limit (%d)", size, maxGitObjectBytes)
		}

		var baseOffset int64
		var baseOID [20]byte
		switch objType {
		case 1, 2, 3, 4:
		case 6: // OBJ_OFS_DELTA
			c, err := br.ReadByte()
			if err != nil {
				return err
			}
			ofs := int64(c & 0x7f)
			for c&0x80 != 0 {
				c, err = br.ReadByte()
				if err != nil {
					return err
				}
				ofs = ((ofs + 1) << 7) | int64(c&0x7f)
				if ofs > objOffset {
					return errors.New("invalid OFS_DELTA offset")
				}
			}
			baseOffset = objOffset - ofs
		case 7: // OBJ_REF_DELTA
			if _, err := io.ReadFull(br, baseOID[:]); err != nil {
				return err
			}
		default:
			return fmt.Errorf("unsupported pack object type %d", objType)
		}

		// Inflate zlib stream. Because br implements io.ByteReader, zlib reads
		// the exact compressed stream without over-consuming from br.
		zr, err := zlib.NewReader(br)
		if err != nil {
			return fmt.Errorf("inflating pack object: %w", err)
		}
		data, readErr := io.ReadAll(io.LimitReader(zr, maxGitObjectBytes+1))
		closeErr := zr.Close()
		if readErr != nil {
			return fmt.Errorf("reading pack object: %w", readErr)
		}
		if closeErr != nil {
			return fmt.Errorf("closing pack object stream: %w", closeErr)
		}
		if int64(len(data)) != size {
			return fmt.Errorf("pack object size mismatch: inflated %d bytes, header said %d", len(data), size)
		}

		switch objType {
		case 1, 2, 3, 4:
			typeName := gitObjectTypeName(objType)
			unpackedTotal += int64(len(data))
			if unpackedTotal > maxGitUnpackedBytes {
				return fmt.Errorf("repository exceeds maximum unpacked size (%d bytes)", maxGitUnpackedBytes)
			}
			oid, err := writeLooseGitObject(dst, typeName, data)
			if err != nil {
				return err
			}
			offsetToOID[objOffset] = oid
		case 6: // OBJ_OFS_DELTA
			if refOID, ok := offsetToOID[baseOffset]; ok {
				baseType, baseData, err := readLooseGitObject(dst, refOID)
				if err != nil {
					return err
				}
				resolved, err := applyGitDelta(baseData, data, maxGitObjectBytes)
				if err != nil {
					return err
				}
				unpackedTotal += int64(len(resolved))
				if unpackedTotal > maxGitUnpackedBytes {
					return fmt.Errorf("repository exceeds maximum unpacked size (%d bytes)", maxGitUnpackedBytes)
				}
				oid, err := writeLooseGitObject(dst, baseType, resolved)
				if err != nil {
					return err
				}
				offsetToOID[objOffset] = oid
			} else {
				pendingBytes += int64(len(data))
				if pendingBytes > maxGitPendingDeltaBytes {
					return fmt.Errorf("pending delta buffer exceeds limit (%d bytes)", maxGitPendingDeltaBytes)
				}
				pending = append(pending, pendingPackDelta{objOffset: objOffset, isOFS: true, baseOffset: baseOffset, delta: data})
			}
		case 7: // OBJ_REF_DELTA
			if gitObjectExists(dst, baseOID) {
				baseType, baseData, err := readLooseGitObject(dst, baseOID)
				if err != nil {
					return err
				}
				resolved, err := applyGitDelta(baseData, data, maxGitObjectBytes)
				if err != nil {
					return err
				}
				unpackedTotal += int64(len(resolved))
				if unpackedTotal > maxGitUnpackedBytes {
					return fmt.Errorf("repository exceeds maximum unpacked size (%d bytes)", maxGitUnpackedBytes)
				}
				oid, err := writeLooseGitObject(dst, baseType, resolved)
				if err != nil {
					return err
				}
				offsetToOID[objOffset] = oid
			} else {
				pendingBytes += int64(len(data))
				if pendingBytes > maxGitPendingDeltaBytes {
					return fmt.Errorf("pending delta buffer exceeds limit (%d bytes)", maxGitPendingDeltaBytes)
				}
				pending = append(pending, pendingPackDelta{objOffset: objOffset, baseOID: baseOID, delta: data})
			}
		}
	}

	// Resolve any out-of-order REF_DELTA (and OFS_DELTA chains built on top of
	// them) in bounded passes, wiring resolved offsets back into offsetToOID.
	for pass := 0; len(pending) > 0 && pass < maxGitDeltaPasses; pass++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		var next []pendingPackDelta
		progressed := false
		for _, p := range pending {
			var targetBase [20]byte
			if p.isOFS {
				oid, ok := offsetToOID[p.baseOffset]
				if !ok {
					next = append(next, p)
					continue
				}
				targetBase = oid
			} else {
				if !gitObjectExists(dst, p.baseOID) {
					next = append(next, p)
					continue
				}
				targetBase = p.baseOID
			}
			baseType, baseData, err := readLooseGitObject(dst, targetBase)
			if err != nil {
				return err
			}
			resolved, err := applyGitDelta(baseData, p.delta, maxGitObjectBytes)
			if err != nil {
				return err
			}
			unpackedTotal += int64(len(resolved))
			if unpackedTotal > maxGitUnpackedBytes {
				return fmt.Errorf("repository exceeds maximum unpacked size (%d bytes)", maxGitUnpackedBytes)
			}
			oid, err := writeLooseGitObject(dst, baseType, resolved)
			if err != nil {
				return err
			}
			offsetToOID[p.objOffset] = oid
			progressed = true
		}
		if !progressed {
			return errors.New("unresolved delta base object in packfile")
		}
		pending = next
	}
	if len(pending) > 0 {
		return errors.New("delta chain exceeded maximum depth")
	}
	return nil
}

func gitObjectTypeName(t byte) string {
	switch t {
	case 1:
		return "commit"
	case 2:
		return "tree"
	case 3:
		return "blob"
	case 4:
		return "tag"
	default:
		return ""
	}
}

func readDeltaSize(data []byte, pos *int) (int64, error) {
	var size int64
	var shift uint
	for {
		if *pos >= len(data) {
			return 0, errors.New("truncated git delta size")
		}
		b := data[*pos]
		*pos++
		if shift >= 60 {
			return 0, errors.New("git delta size overflow")
		}
		size |= int64(b&0x7f) << shift
		shift += 7
		if b&0x80 == 0 {
			return size, nil
		}
	}
}

func applyGitDelta(base, delta []byte, maxSize int64) ([]byte, error) {
	pos := 0
	srcSize, err := readDeltaSize(delta, &pos)
	if err != nil {
		return nil, err
	}
	if srcSize != int64(len(base)) {
		return nil, fmt.Errorf("git delta source size mismatch: base=%d delta expects %d", len(base), srcSize)
	}
	dstSize, err := readDeltaSize(delta, &pos)
	if err != nil {
		return nil, err
	}
	if dstSize < 0 || dstSize > maxSize {
		return nil, fmt.Errorf("git delta target size %d exceeds limit (%d)", dstSize, maxSize)
	}
	out := make([]byte, 0, dstSize)
	for pos < len(delta) {
		cmd := delta[pos]
		pos++
		if cmd&0x80 != 0 {
			var cpOff, cpSize uint64
			if cmd&0x01 != 0 {
				if pos >= len(delta) {
					return nil, errors.New("truncated delta copy offset")
				}
				cpOff |= uint64(delta[pos])
				pos++
			}
			if cmd&0x02 != 0 {
				if pos >= len(delta) {
					return nil, errors.New("truncated delta copy offset")
				}
				cpOff |= uint64(delta[pos]) << 8
				pos++
			}
			if cmd&0x04 != 0 {
				if pos >= len(delta) {
					return nil, errors.New("truncated delta copy offset")
				}
				cpOff |= uint64(delta[pos]) << 16
				pos++
			}
			if cmd&0x08 != 0 {
				if pos >= len(delta) {
					return nil, errors.New("truncated delta copy offset")
				}
				cpOff |= uint64(delta[pos]) << 24
				pos++
			}
			if cmd&0x10 != 0 {
				if pos >= len(delta) {
					return nil, errors.New("truncated delta copy size")
				}
				cpSize |= uint64(delta[pos])
				pos++
			}
			if cmd&0x20 != 0 {
				if pos >= len(delta) {
					return nil, errors.New("truncated delta copy size")
				}
				cpSize |= uint64(delta[pos]) << 8
				pos++
			}
			if cmd&0x40 != 0 {
				if pos >= len(delta) {
					return nil, errors.New("truncated delta copy size")
				}
				cpSize |= uint64(delta[pos]) << 16
				pos++
			}
			if cpSize == 0 {
				cpSize = 0x10000
			}
			if cpOff > uint64(len(base)) || cpSize > uint64(len(base))-cpOff {
				return nil, errors.New("delta copy out of base bounds")
			}
			if int64(len(out))+int64(cpSize) > dstSize {
				return nil, errors.New("delta output exceeds declared target size")
			}
			out = append(out, base[cpOff:cpOff+cpSize]...)
		} else if cmd != 0 {
			n := int(cmd)
			if pos+n > len(delta) {
				return nil, errors.New("truncated delta insert")
			}
			if int64(len(out))+int64(n) > dstSize {
				return nil, errors.New("delta output exceeds declared target size")
			}
			out = append(out, delta[pos:pos+n]...)
			pos += n
		} else {
			return nil, errors.New("invalid git delta opcode 0")
		}
	}
	if int64(len(out)) != dstSize {
		return nil, fmt.Errorf("git delta output size %d != expected %d", len(out), dstSize)
	}
	return out, nil
}

func gitObjectRelPath(oid [20]byte) (dir, full string) {
	h := hex.EncodeToString(oid[:])
	dir = path.Join(".git/objects", h[:2])
	return dir, path.Join(dir, h[2:])
}

func gitObjectExists(dst *os.Root, oid [20]byte) bool {
	_, full := gitObjectRelPath(oid)
	_, err := dst.Lstat(full)
	return err == nil
}

func writeLooseGitObject(dst *os.Root, typeName string, data []byte) ([20]byte, error) {
	header := fmt.Sprintf("%s %d\x00", typeName, len(data))
	h := sha1.New() //nolint:gosec // Git loose object IDs use SHA-1.
	_, _ = h.Write([]byte(header))
	_, _ = h.Write(data)
	var oid [20]byte
	copy(oid[:], h.Sum(nil))

	dir, full := gitObjectRelPath(oid)
	if _, err := dst.Lstat(full); err == nil {
		return oid, nil
	}
	if err := dst.MkdirAll(dir, 0o755); err != nil {
		return [20]byte{}, err
	}
	f, err := dst.OpenFile(full, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o444)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return oid, nil
		}
		return [20]byte{}, err
	}
	zw := zlib.NewWriter(f)
	_, err1 := zw.Write([]byte(header))
	_, err2 := zw.Write(data)
	err3 := zw.Close()
	err4 := f.Close()
	if err := errors.Join(err1, err2, err3, err4); err != nil {
		_ = dst.Remove(full)
		return [20]byte{}, err
	}
	return oid, nil
}

func readLooseGitObject(dst *os.Root, oid [20]byte) (string, []byte, error) {
	_, full := gitObjectRelPath(oid)
	f, _, err := openRegularInRoot(dst, full, os.O_RDONLY)
	if err != nil {
		return "", nil, err
	}
	defer func() { _ = f.Close() }()
	zr, err := zlib.NewReader(f)
	if err != nil {
		return "", nil, err
	}
	defer func() { _ = zr.Close() }()
	raw, err := io.ReadAll(io.LimitReader(zr, maxGitObjectBytes+64))
	if err != nil {
		return "", nil, err
	}
	nul := bytes.IndexByte(raw, 0)
	if nul < 0 {
		return "", nil, errors.New("corrupt loose git object: missing NUL header")
	}
	typeName, sizeStr, ok := strings.Cut(string(raw[:nul]), " ")
	if !ok {
		return "", nil, errors.New("corrupt loose git object header")
	}
	wantSize, err := strconv.Atoi(sizeStr)
	if err != nil || wantSize != len(raw)-nul-1 {
		return "", nil, errors.New("corrupt loose git object size")
	}
	return typeName, raw[nul+1:], nil
}

func resolveCommitAndTree(dst *os.Root, startOID [20]byte) (commitOID, treeOID [20]byte, err error) {
	cur := startOID
	for range 16 {
		typ, data, err := readLooseGitObject(dst, cur)
		if err != nil {
			return [20]byte{}, [20]byte{}, fmt.Errorf("reading object %x: %w", cur, err)
		}
		switch typ {
		case "tag":
			next, ok := parseGitHeaderOID(data, "object ")
			if !ok {
				return [20]byte{}, [20]byte{}, errors.New("malformed git tag object")
			}
			cur = next
		case "commit":
			tree, ok := parseGitHeaderOID(data, "tree ")
			if !ok {
				return [20]byte{}, [20]byte{}, errors.New("malformed git commit object: missing tree")
			}
			return cur, tree, nil
		default:
			return [20]byte{}, [20]byte{}, fmt.Errorf("expected commit or tag object, got %q", typ)
		}
	}
	return [20]byte{}, [20]byte{}, errors.New("tag indirection depth exceeded")
}

func parseGitHeaderOID(data []byte, prefix string) ([20]byte, bool) {
	for line := range strings.SplitSeq(string(data), "\n") {
		if line == "" {
			break
		}
		if rest, ok := strings.CutPrefix(line, prefix); ok && len(rest) == 40 {
			raw, err := hex.DecodeString(rest)
			if err == nil && len(raw) == 20 {
				var oid [20]byte
				copy(oid[:], raw)
				return oid, true
			}
		}
	}
	return [20]byte{}, false
}

func writeGitFile(dst *os.Root, rel, content string) error {
	dir := path.Dir(rel)
	if dir != "." {
		if err := dst.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	if info, err := dst.Lstat(rel); err == nil && (info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular()) {
		return errNotRegular
	}
	tmp := path.Join(dir, ".tmp-"+rand.Text())
	f, err := dst.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o644)
	if err != nil {
		return err
	}
	renamed := false
	defer func() {
		if f != nil {
			_ = f.Close()
		}
		if !renamed {
			_ = dst.Remove(tmp)
		}
	}()
	if _, err := f.WriteString(content); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		f = nil
		return err
	}
	f = nil
	if err := dst.Rename(tmp, rel); err != nil {
		return err
	}
	renamed = true
	return nil
}

func writeGitRef(dst *os.Root, refName, oidHex string) error {
	if !isSafeGitRef(refName) {
		return fmt.Errorf("unsafe git ref name %q", refName)
	}
	return writeGitFile(dst, path.Join(".git", refName), oidHex+"\n")
}

func isSafeGitRef(ref string) bool {
	if !strings.HasPrefix(ref, "refs/") || strings.Contains(ref, "..") || strings.Contains(ref, "@{") || strings.ContainsAny(ref, "\\~^:?*[") {
		return false
	}
	for _, r := range ref {
		if r <= 0x20 || r == 0x7f {
			return false
		}
	}
	for seg := range strings.SplitSeq(ref, "/") {
		if seg == "" || seg == "." || seg == ".." || strings.HasPrefix(seg, ".") || strings.HasSuffix(seg, ".lock") {
			return false
		}
	}
	return true
}

func cleanGitConfigValue(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)
}

func writeGitConfig(dst *os.Root, remoteURL, branch string) error {
	var b strings.Builder
	b.WriteString("[core]\n")
	b.WriteString("\trepositoryformatversion = 0\n")
	b.WriteString("\tfilemode = true\n")
	b.WriteString("\tbare = false\n")
	b.WriteString("\tlogallrefupdates = true\n")
	b.WriteString("[remote \"origin\"]\n")
	fmt.Fprintf(&b, "\turl = %s\n", cleanGitConfigValue(remoteURL))
	b.WriteString("\tfetch = +refs/heads/*:refs/remotes/origin/*\n")
	if branch != "" && !strings.ContainsAny(branch, "\"\\\r\n\x00") {
		fmt.Fprintf(&b, "[branch %q]\n", branch)
		b.WriteString("\tremote = origin\n")
		fmt.Fprintf(&b, "\tmerge = refs/heads/%s\n", branch)
	}
	return writeGitFile(dst, ".git/config", b.String())
}

type gitIndexEntry struct {
	path  string
	mode  uint32
	oid   [20]byte
	ctime time.Time
	mtime time.Time
	dev   uint32
	ino   uint32
	uid   uint32
	gid   uint32
	size  uint32
}

func statForIndex(info os.FileInfo) (ctime, mtime time.Time, dev, ino, uid, gid uint32) {
	mtime = info.ModTime()
	ctime = mtime
	if st, ok := info.Sys().(*syscall.Stat_t); ok && st != nil {
		ctime = time.Unix(st.Ctim.Sec, st.Ctim.Nsec)
		mtime = time.Unix(st.Mtim.Sec, st.Mtim.Nsec)
		dev = uint32(st.Dev)
		ino = uint32(st.Ino)
		uid = st.Uid
		gid = st.Gid
	}
	return ctime, mtime, dev, ino, uid, gid
}

func isSafeTreeEntryName(name string) bool {
	if name == "" || name == "." || name == ".." || strings.EqualFold(name, ".git") {
		return false
	}
	return !strings.ContainsAny(name, "/\\\x00")
}

type gitCheckoutBudget struct {
	entries    int
	bytes      int64
	maxEntries int
	maxBytes   int64
}

func (b *gitCheckoutBudget) addEntry() error {
	b.entries++
	if b.maxEntries > 0 && b.entries > b.maxEntries {
		return fmt.Errorf("git checkout exceeds maximum entry count (%d)", b.maxEntries)
	}
	return nil
}

func (b *gitCheckoutBudget) addBytes(n int64) error {
	b.bytes += n
	if b.maxBytes > 0 && b.bytes > b.maxBytes {
		return fmt.Errorf("git checkout exceeds maximum size (%d bytes)", b.maxBytes)
	}
	return nil
}

func checkoutGitTree(ctx context.Context, dst *os.Root, treeOID [20]byte, prefix string, depth int, budget *gitCheckoutBudget, entries *[]gitIndexEntry) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if depth > maxGitTreeDepth {
		return errors.New("git tree depth limit exceeded")
	}
	typ, data, err := readLooseGitObject(dst, treeOID)
	if err != nil {
		return fmt.Errorf("reading tree %x: %w", treeOID, err)
	}
	if typ != "tree" {
		return fmt.Errorf("expected tree object, got %q", typ)
	}

	pos := 0
	for pos < len(data) {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := budget.addEntry(); err != nil {
			return err
		}
		sp := bytes.IndexByte(data[pos:], ' ')
		if sp <= 0 {
			return errors.New("malformed git tree entry mode")
		}
		modeStr := string(data[pos : pos+sp])
		pos += sp + 1

		nul := bytes.IndexByte(data[pos:], 0)
		if nul <= 0 {
			return errors.New("malformed git tree entry name")
		}
		name := string(data[pos : pos+nul])
		pos += nul + 1

		if pos+20 > len(data) {
			return errors.New("truncated git tree entry OID")
		}
		var oid [20]byte
		copy(oid[:], data[pos:pos+20])
		pos += 20

		if !isSafeTreeEntryName(name) {
			return fmt.Errorf("unsafe git tree entry name %q", name)
		}
		modeVal, err := strconv.ParseUint(modeStr, 8, 32)
		if err != nil {
			return fmt.Errorf("invalid git tree entry mode %q", modeStr)
		}
		rel := name
		if prefix != "" {
			rel = prefix + "/" + name
		}

		switch modeVal {
		case 0o40000:
			if err := dst.Mkdir(rel, 0o755); err != nil {
				return fmt.Errorf("creating directory %q: %w", rel, err)
			}
			if err := checkoutGitTree(ctx, dst, oid, rel, depth+1, budget, entries); err != nil {
				return err
			}
		case 0o100644, 0o100755:
			blobType, blobData, err := readLooseGitObject(dst, oid)
			if err != nil {
				return fmt.Errorf("reading blob %q: %w", rel, err)
			}
			if blobType != "blob" {
				return fmt.Errorf("tree entry %q is not a blob (%q)", rel, blobType)
			}
			if err := budget.addBytes(int64(len(blobData))); err != nil {
				return err
			}
			perm := os.FileMode(0o644)
			if modeVal == 0o100755 {
				perm = 0o755
			}
			f, err := dst.OpenFile(rel, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, perm)
			if err != nil {
				return fmt.Errorf("creating %q: %w", rel, err)
			}
			_, werr := f.Write(blobData)
			info, serr := f.Stat()
			cerr := f.Close()
			if err := errors.Join(werr, serr, cerr); err != nil {
				return fmt.Errorf("writing %q: %w", rel, err)
			}
			ctime, mtime, dev, ino, uid, gid := statForIndex(info)
			*entries = append(*entries, gitIndexEntry{
				path: rel, mode: uint32(modeVal), oid: oid,
				ctime: ctime, mtime: mtime, dev: dev, ino: ino, uid: uid, gid: gid,
				size: uint32(len(blobData)),
			})
		case 0o120000:
			blobType, linkData, err := readLooseGitObject(dst, oid)
			if err != nil {
				return fmt.Errorf("reading symlink %q: %w", rel, err)
			}
			if blobType != "blob" {
				return fmt.Errorf("symlink entry %q is not a blob", rel)
			}
			if err := budget.addBytes(int64(len(linkData))); err != nil {
				return err
			}
			if err := dst.Symlink(string(linkData), rel); err != nil {
				return fmt.Errorf("creating symlink %q: %w", rel, err)
			}
			info, err := dst.Lstat(rel)
			if err != nil {
				return err
			}
			ctime, mtime, dev, ino, uid, gid := statForIndex(info)
			*entries = append(*entries, gitIndexEntry{
				path: rel, mode: uint32(modeVal), oid: oid,
				ctime: ctime, mtime: mtime, dev: dev, ino: ino, uid: uid, gid: gid,
				size: uint32(len(linkData)),
			})
		case 0o160000:
			// Submodule gitlink: create empty mount directory and record gitlink in index.
			if err := dst.Mkdir(rel, 0o755); err != nil {
				return fmt.Errorf("creating submodule dir %q: %w", rel, err)
			}
			*entries = append(*entries, gitIndexEntry{path: rel, mode: uint32(modeVal), oid: oid})
		default:
			return fmt.Errorf("unsupported git tree entry mode %o for %q", modeVal, rel)
		}
	}
	return nil
}

func writeGitIndex(dst *os.Root, entries []gitIndexEntry) error {
	slices.SortFunc(entries, func(a, b gitIndexEntry) int {
		return strings.Compare(a.path, b.path)
	})
	var buf bytes.Buffer
	buf.WriteString("DIRC")
	_ = binary.Write(&buf, binary.BigEndian, uint32(2))
	_ = binary.Write(&buf, binary.BigEndian, uint32(len(entries)))
	var zeroPad [8]byte
	for _, e := range entries {
		_ = binary.Write(&buf, binary.BigEndian, uint32(e.ctime.Unix()))
		_ = binary.Write(&buf, binary.BigEndian, uint32(e.ctime.Nanosecond()))
		_ = binary.Write(&buf, binary.BigEndian, uint32(e.mtime.Unix()))
		_ = binary.Write(&buf, binary.BigEndian, uint32(e.mtime.Nanosecond()))
		_ = binary.Write(&buf, binary.BigEndian, e.dev)
		_ = binary.Write(&buf, binary.BigEndian, e.ino)
		_ = binary.Write(&buf, binary.BigEndian, e.mode)
		_ = binary.Write(&buf, binary.BigEndian, e.uid)
		_ = binary.Write(&buf, binary.BigEndian, e.gid)
		_ = binary.Write(&buf, binary.BigEndian, e.size)
		buf.Write(e.oid[:])
		flags := uint16(min(len(e.path), 0x0fff))
		_ = binary.Write(&buf, binary.BigEndian, flags)
		buf.WriteString(e.path)
		pad := 8 - ((62 + len(e.path)) % 8)
		buf.Write(zeroPad[:pad])
	}
	sum := sha1.Sum(buf.Bytes()) //nolint:gosec // Git index v2 requires SHA-1 trailing checksum.
	buf.Write(sum[:])

	f, err := dst.OpenFile(".git/index", os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o644)
	if err != nil {
		return err
	}
	_, werr := f.Write(buf.Bytes())
	cerr := f.Close()
	return errors.Join(werr, cerr)
}
