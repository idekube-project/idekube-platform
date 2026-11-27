package sidecar

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
)

const (
	// Standard Linux nobody UID (e.g. sshd AuthorizedKeysCommandUser nobody)
	// must never obtain workspace Git credentials over the Unix socket.
	nobodyUID uint32 = 65534
	// Maximum size of a single git-credential stdin request.
	maxCredentialQuery = 16 << 10
	// Non-secret marker file inside s.Dir (read-only to the workspace, survives
	// sidecar restarts) recording clone_only step IDs already purged.
	cloneDoneFile = "clone-done"
)

type gitCredKey struct {
	protocol string
	host     string
	path     string
}

type gitHostKey struct {
	protocol string
	host     string
}

type gitCredPair struct {
	username string
	password string
}

type cloneOnlyCred struct {
	key  gitCredKey
	cred gitCredPair
	dir  string
}

// gitCredStore keeps workspace Git credentials strictly in memory. Nothing is
// ever written to disk.
type gitCredStore struct {
	mu             sync.RWMutex
	dir            string
	tasksDir       string
	mounts         []Mount
	runtime        map[gitCredKey]gitCredPair
	cloneOnly      map[string]cloneOnlyCred
	knownCloneOnly map[string]bool
	purged         map[string]bool
	// Populated only during rolling upgrades when an older control plane sends
	// legacy git_credentials without git_repo_credentials.
	legacy map[gitHostKey]gitCredPair
}

func newGitCredStore(dir, tasksDir string, mounts []Mount) *gitCredStore {
	g := &gitCredStore{
		dir:            dir,
		tasksDir:       tasksDir,
		mounts:         slices.Clone(mounts),
		runtime:        map[gitCredKey]gitCredPair{},
		cloneOnly:      map[string]cloneOnlyCred{},
		knownCloneOnly: map[string]bool{},
		purged:         map[string]bool{},
		legacy:         map[gitHostKey]gitCredPair{},
	}
	g.loadPurged()
	return g
}

func (g *gitCredStore) loadPurged() {
	if g.dir == "" {
		return
	}
	raw, err := os.ReadFile(filepath.Join(g.dir, cloneDoneFile))
	if err != nil {
		return
	}
	for line := range strings.SplitSeq(string(raw), "\n") {
		if sid := strings.TrimSpace(line); sid != "" {
			g.purged[sid] = true
		}
	}
}

func (g *gitCredStore) persistPurgedLocked() {
	if g.dir == "" {
		return
	}
	if _, err := os.Stat(g.dir); err != nil {
		return
	}
	keys := make([]string, 0, len(g.purged))
	for k := range g.purged {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	var b strings.Builder
	for _, k := range keys {
		b.WriteString(k)
		b.WriteByte('\n')
	}
	_ = write(filepath.Join(g.dir, cloneDoneFile), b.String(), 0o644)
}

func normalizeGitHost(protocol, host string) (string, string, bool) {
	protocol = strings.ToLower(strings.TrimSpace(protocol))
	host = strings.ToLower(strings.TrimSpace(host))
	switch protocol {
	case "https":
		host = strings.TrimSuffix(host, ":443")
	case "http":
		host = strings.TrimSuffix(host, ":80")
	default:
		return "", "", false
	}
	if host == "" {
		return "", "", false
	}
	return protocol, host, true
}

func normalizeGitCoord(protocol, host, repoPath string) (gitCredKey, bool) {
	protocol, host, ok := normalizeGitHost(protocol, host)
	if !ok {
		return gitCredKey{}, false
	}
	p := strings.TrimSpace(repoPath)
	p = strings.Trim(p, "/")
	p = strings.TrimSuffix(p, ".git")
	if p == "" {
		return gitCredKey{}, false
	}
	return gitCredKey{protocol: protocol, host: host, path: p}, true
}

func cleanCredValue(s string) bool {
	return !strings.ContainsAny(s, "\r\n\x00")
}

func isStepDone(tasksDir, stepID string) bool {
	if tasksDir == "" || stepID == "" {
		return false
	}
	root, err := os.OpenRoot(tasksDir)
	if err != nil {
		return false
	}
	defer func() { _ = root.Close() }()
	code, ok, err := readExitInRoot(root, stepID)
	return err == nil && ok && code == 0
}

func isHomeMount(m string) bool {
	m = filepath.Clean(m)
	return m == "/root" || (strings.HasPrefix(m, "/home/") && len(m) > len("/home/"))
}

// isTargetDirExisting checks whether a provisioning step's target directory
// already exists on disk, covering both absolute mount paths and relative paths
// under a mounted home directory, mapped through isolated sidecar disk roots.
func isTargetDirExisting(dir string, mounts []Mount) bool {
	if dir == "" {
		return false
	}
	if filepath.IsAbs(dir) {
		cleanAbs := filepath.Clean(dir)
		var best Mount
		for _, m := range mounts {
			if cleanAbs != m.Path && !strings.HasPrefix(cleanAbs, m.Path+"/") {
				continue
			}
			if len(m.Path) > len(best.Path) {
				best = m
			}
		}
		if best.Path != "" {
			root, err := os.OpenRoot(best.Disk)
			if err != nil {
				return false
			}
			defer func() { _ = root.Close() }()
			rel := strings.TrimPrefix(strings.TrimPrefix(cleanAbs, best.Path), "/")
			if rel == "" {
				rel = "."
			}
			_, err = root.Stat(rel)
			return err == nil
		}
		if len(mounts) == 0 {
			_, err := os.Stat(cleanAbs)
			return err == nil
		}
		return false
	}
	clean := filepath.Clean(dir)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return false
	}
	var homeMounts []Mount
	for _, m := range mounts {
		if m.Path != "" && m.Disk != "" && isHomeMount(m.Path) {
			homeMounts = append(homeMounts, m)
		}
	}
	candidates := homeMounts
	if len(candidates) == 0 && len(mounts) > 0 {
		candidates = mounts[:1]
	}
	for _, base := range candidates {
		if base.Disk == "" {
			continue
		}
		root, err := os.OpenRoot(base.Disk)
		if err != nil {
			continue
		}
		_, err = root.Stat(clean)
		_ = root.Close()
		if err == nil {
			return true
		}
	}
	return false
}

func (g *gitCredStore) update(cfg *workerv1.SidecarConfig) {
	dirByStep := make(map[string]string, len(cfg.Provision))
	for _, p := range cfg.Provision {
		dirByStep[p.Id] = p.Dir
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	runtime := map[gitCredKey]gitCredPair{}
	cloneOnly := map[string]cloneOnlyCred{}
	knownCloneOnly := map[string]bool{}
	legacy := map[gitHostKey]gitCredPair{}
	purgedChanged := false

	for _, c := range cfg.GitRepoCredentials {
		if c.Mode == "clone_only" {
			if sid := strings.TrimSpace(c.StepId); sid != "" {
				knownCloneOnly[sid] = true
			}
		}
	}
	// Keep purged step IDs permanently purged across revision bumps; drop an
	// entry only after the repository is removed from the workspace config.
	for sid := range g.purged {
		if !knownCloneOnly[sid] {
			delete(g.purged, sid)
			purgedChanged = true
		}
	}

	if len(cfg.GitRepoCredentials) > 0 {
		for _, c := range cfg.GitRepoCredentials {
			if !cleanCredValue(c.Username) || !cleanCredValue(c.Password) {
				continue
			}
			key, ok := normalizeGitCoord(c.Protocol, c.Host, c.Path)
			if !ok {
				continue
			}
			pair := gitCredPair{username: c.Username, password: c.Password}
			if c.Mode == "clone_only" {
				stepID := strings.TrimSpace(c.StepId)
				if stepID == "" || g.purged[stepID] {
					continue
				}
				dir := dirByStep[stepID]
				if isStepDone(g.tasksDir, stepID) || isTargetDirExisting(dir, g.mounts) {
					g.purged[stepID] = true
					purgedChanged = true
					continue
				}
				cloneOnly[stepID] = cloneOnlyCred{key: key, cred: pair, dir: dir}
				continue
			}
			runtime[key] = pair
		}
	} else if cfg.GitCredentials != "" {
		for line := range strings.SplitSeq(cfg.GitCredentials, "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			u, err := url.Parse(line)
			if err != nil || u.User == nil {
				continue
			}
			pass, ok := u.User.Password()
			user := u.User.Username()
			if !ok || !cleanCredValue(user) || !cleanCredValue(pass) {
				continue
			}
			proto, host, ok := normalizeGitHost(u.Scheme, u.Host)
			if !ok {
				continue
			}
			legacy[gitHostKey{protocol: proto, host: host}] = gitCredPair{username: user, password: pass}
		}
	}

	g.runtime = runtime
	g.cloneOnly = cloneOnly
	g.knownCloneOnly = knownCloneOnly
	g.legacy = legacy
	if purgedChanged {
		g.persistPurgedLocked()
	}
}

func (g *gitCredStore) lookup(protocol, host, repoPath, stepID string) (gitCredPair, bool) {
	key, hasCoord := normalizeGitCoord(protocol, host, repoPath)

	if stepID != "" && hasCoord {
		g.mu.Lock()
		entry, exists := g.cloneOnly[stepID]
		if exists && entry.key == key {
			if g.purged[stepID] || isStepDone(g.tasksDir, stepID) || isTargetDirExisting(entry.dir, g.mounts) {
				delete(g.cloneOnly, stepID)
				if !g.purged[stepID] {
					g.purged[stepID] = true
					g.persistPurgedLocked()
				}
				g.mu.Unlock()
				return gitCredPair{}, false
			}
			cred := entry.cred
			g.mu.Unlock()
			return cred, true
		}
		g.mu.Unlock()
	}

	g.mu.RLock()
	defer g.mu.RUnlock()

	if hasCoord {
		if pair, ok := g.runtime[key]; ok {
			return pair, true
		}
	}
	if len(g.legacy) > 0 {
		if proto, h, ok := normalizeGitHost(protocol, host); ok {
			if pair, found := g.legacy[gitHostKey{protocol: proto, host: h}]; found {
				return pair, true
			}
		}
	}
	return gitCredPair{}, false
}

func (g *gitCredStore) purgeCloneStep(stepID string) {
	if stepID == "" {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.knownCloneOnly[stepID] {
		return
	}
	delete(g.cloneOnly, stepID)
	if !g.purged[stepID] {
		g.purged[stepID] = true
		g.persistPurgedLocked()
	}
}

type peerUIDKey struct{}

type peerUIDResult struct {
	uid uint32
	err error
}

func unixPeerUID(c *net.UnixConn) (uint32, error) {
	raw, err := c.SyscallConn()
	if err != nil {
		return 0, err
	}
	var uid uint32
	var sockErr error
	if err := raw.Control(func(fd uintptr) {
		cred, err := syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
		if err != nil {
			sockErr = err
			return
		}
		uid = cred.Uid
	}); err != nil {
		return 0, err
	}
	if sockErr != nil {
		return 0, sockErr
	}
	return uid, nil
}

func isAllowedPeerUID(uid uint32) bool {
	return uid != nobodyUID
}

func (s *Sidecar) peerUIDConnContext(ctx context.Context, c net.Conn) context.Context {
	uc, ok := c.(*net.UnixConn)
	if !ok {
		return context.WithValue(ctx, peerUIDKey{}, peerUIDResult{err: errors.New("not a unix socket peer")})
	}
	fn := s.peerUIDFn
	if fn == nil {
		fn = unixPeerUID
	}
	uid, err := fn(uc)
	return context.WithValue(ctx, peerUIDKey{}, peerUIDResult{uid: uid, err: err})
}

func peerAllowed(ctx context.Context) bool {
	res, ok := ctx.Value(peerUIDKey{}).(peerUIDResult)
	if !ok || res.err != nil {
		return false
	}
	return isAllowedPeerUID(res.uid)
}

func parseGitCredentialInput(r io.Reader) (protocol, host, repoPath string) {
	scanner := bufio.NewScanner(io.LimitReader(r, maxCredentialQuery))
	for scanner.Scan() {
		line := strings.TrimSuffix(scanner.Text(), "\r")
		if line == "" {
			break
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		switch k {
		case "protocol":
			protocol = v
		case "host":
			host = v
		case "path":
			repoPath = v
		}
	}
	return protocol, host, repoPath
}

func (s *Sidecar) gitIPCHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /credential", func(w http.ResponseWriter, r *http.Request) {
		if !peerAllowed(r.Context()) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		proto, host, repoPath := parseGitCredentialInput(r.Body)
		stepID := strings.TrimSpace(r.Header.Get("X-IDEKube-Clone-Step"))
		if stepID == "" {
			stepID = strings.TrimSpace(r.URL.Query().Get("step"))
		}
		cred, ok := s.gitStore().lookup(proto, host, repoPath, stepID)
		if !ok {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = fmt.Fprintf(w, "username=%s\npassword=%s\n", cred.username, cred.password)
	})
	mux.HandleFunc("POST /clone-done", func(w http.ResponseWriter, r *http.Request) {
		if !peerAllowed(r.Context()) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		stepID := strings.TrimSpace(r.Header.Get("X-IDEKube-Clone-Step"))
		if stepID == "" {
			stepID = strings.TrimSpace(r.URL.Query().Get("step"))
		}
		s.gitStore().purgeCloneStep(stepID)
		w.WriteHeader(http.StatusNoContent)
	})
	return mux
}

func (s *Sidecar) gitStore() *gitCredStore {
	if s.git == nil {
		s.git = newGitCredStore(s.Dir, s.TasksDir, normalizeMounts(s.VolumeMounts, s.Mounts))
	}
	return s.git
}

// startGitIPC binds the Unix domain socket at <Dir>/git.sock for in-memory
// repo-scoped Git credentials.
func (s *Sidecar) startGitIPC(ctx context.Context) (*http.Server, <-chan error, string, error) {
	sockPath := filepath.Join(s.Dir, "git.sock")
	_ = os.Remove(sockPath)
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "unix", sockPath)
	if err != nil {
		return nil, nil, "", fmt.Errorf("listening on git socket: %w", err)
	}
	// Workspace container mounts /run/idekube read-only and may run under a
	// different UID than the sidecar; peer UIDs are verified via SO_PEERCRED.
	if err := os.Chmod(sockPath, 0o666); err != nil {
		_ = ln.Close()
		_ = os.Remove(sockPath)
		return nil, nil, "", fmt.Errorf("chmod git socket: %w", err)
	}
	srv := &http.Server{
		Handler:           s.gitIPCHandler(),
		ConnContext:       s.peerUIDConnContext,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       5 * time.Second,
		WriteTimeout:      5 * time.Second,
		IdleTimeout:       30 * time.Second,
		MaxHeaderBytes:    8 << 10,
	}
	errs := make(chan error, 1)
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errs <- err
		}
	}()
	return srv, errs, sockPath, nil
}
