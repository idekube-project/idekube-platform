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

// gitCredStore keeps runtime workspace Git credentials strictly in memory.
// Nothing is ever written to disk, and clone_only credentials are never stored
// or served here (they are consumed exclusively inside the sidecar's own
// cloneOnlyRunner).
type gitCredStore struct {
	mu      sync.RWMutex
	runtime map[gitCredKey]gitCredPair
	// Populated only during rolling upgrades when an older control plane sends
	// legacy git_credentials without git_repo_credentials.
	legacy map[gitHostKey]gitCredPair
}

func newGitCredStore() *gitCredStore {
	return &gitCredStore{
		runtime: map[gitCredKey]gitCredPair{},
		legacy:  map[gitHostKey]gitCredPair{},
	}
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

func (g *gitCredStore) update(cfg *workerv1.SidecarConfig) {
	runtime := map[gitCredKey]gitCredPair{}
	legacy := map[gitHostKey]gitCredPair{}

	if len(cfg.GitRepoCredentials) > 0 {
		for _, c := range cfg.GitRepoCredentials {
			// clone_only credentials stay strictly inside the sidecar's
			// cloneOnlyRunner and are never exposed over git.sock.
			if c.Mode == "clone_only" {
				continue
			}
			if !cleanCredValue(c.Username) || !cleanCredValue(c.Password) {
				continue
			}
			key, ok := normalizeGitCoord(c.Protocol, c.Host, c.Path)
			if !ok {
				continue
			}
			runtime[key] = gitCredPair{username: c.Username, password: c.Password}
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

	g.mu.Lock()
	g.runtime = runtime
	g.legacy = legacy
	g.mu.Unlock()
}

func (g *gitCredStore) lookup(protocol, host, repoPath string) (gitCredPair, bool) {
	key, hasCoord := normalizeGitCoord(protocol, host, repoPath)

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
		cred, ok := s.gitStore().lookup(proto, host, repoPath)
		if !ok {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = fmt.Fprintf(w, "username=%s\npassword=%s\n", cred.username, cred.password)
	})
	return mux
}

func (s *Sidecar) gitStore() *gitCredStore {
	if s.git == nil {
		s.git = newGitCredStore()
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
