package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/ssh"

	"github.com/idekube-project/idekube-platform/backend/client"
)

func TestSSHValidationRejectsInjection(t *testing.T) {
	t.Parallel()
	c := client.New("https://idekube.example.org", "idk_tok")

	for _, badID := range []string{"", "ws;id", "ws$(id)", "WS123", "ws-1", "ws_1", "ws 1", strings.Repeat("a", 33)} {
		env := &cliEnv{stdout: &bytes.Buffer{}, stderr: &bytes.Buffer{}}
		if _, _, err := buildSSHInvocation("/usr/bin/idkctl", env, c, client.Workspace{ID: badID, Name: "box"}, "idekube", "", nil); err == nil {
			t.Errorf("buildSSHInvocation accepted invalid ws.ID %q", badID)
		}
	}

	for _, badURL := range []string{
		"https://evil.test/$(id)",
		"https://evil.test/`id`",
		"https://evil.test/;id",
		"https://evil.test/%h",
		"file:///etc/passwd",
		"https://user:pass@evil.test",
		"https://evil.test/foo bar",
		"https://evil.test\nProxyCommand=id",
	} {
		env := &cliEnv{urlFlag: badURL, stdout: &bytes.Buffer{}, stderr: &bytes.Buffer{}}
		if _, _, err := buildSSHInvocation("/usr/bin/idkctl", env, c, client.Workspace{ID: "ws123", Name: "box"}, "idekube", "", nil); err == nil {
			t.Errorf("buildSSHInvocation accepted unsafe --url %q", badURL)
		}
	}

	for _, badUser := range []string{"", "-oProxyCommand=id", "root\nHost *", "a b", "alice@bob"} {
		env := &cliEnv{stdout: &bytes.Buffer{}, stderr: &bytes.Buffer{}}
		if _, _, err := buildSSHInvocation("/usr/bin/idkctl", env, c, client.Workspace{ID: "ws123", Name: "box"}, badUser, "", nil); err == nil {
			t.Errorf("buildSSHInvocation accepted unsafe user %q", badUser)
		}
	}

	// Unsafe ws.Name in buildSSHInvocation falls back to validated ws.ID and never passes metachars or leading dash.
	env := &cliEnv{stdout: &bytes.Buffer{}, stderr: &bytes.Buffer{}}
	sshArgs, _, err := buildSSHInvocation("/usr/bin/idkctl", env, c, client.Workspace{ID: "ws123", Name: "-oProxyCommand=id\r\n*"}, "idekube", "", nil)
	if err != nil {
		t.Fatalf("buildSSHInvocation with valid ID failed: %v", err)
	}
	if !strings.Contains(strings.Join(sshArgs, " "), "-- idekube@idekube.ws123") {
		t.Fatalf("expected fallback to ws.ID, got %v", sshArgs)
	}

	// Shell metacharacters in executable/config paths are escaped inside double quotes.
	quoted, err := shDoubleQuote(`/tmp/$HOME/dir` + "`id`" + `/%h/idkctl`)
	if err != nil {
		t.Fatalf("shDoubleQuote: %v", err)
	}
	wantQuoted := `"/tmp/\$HOME/dir\` + "`id\\`" + `/%%h/idkctl"`
	if quoted != wantQuoted {
		t.Fatalf("unexpected shDoubleQuote output: got %s, want %s", quoted, wantQuoted)
	}
}

func TestConfigSSHRejectsBadIDsAndSkipsUnsafeNames(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cfgFile := filepath.Join(dir, "config.json")
	sshFile := filepath.Join(dir, "ssh_config")

	var workspaces []client.Workspace
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/workspaces", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(client.Page[client.Workspace]{Items: workspaces, Total: int64(len(workspaces))})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	env := &cliEnv{configPath: cfgFile}
	if err := env.saveConfig(FileConfig{
		CurrentContext: "dev",
		Contexts:       map[string]ContextConfig{"dev": {URL: srv.URL, Token: "idk_tok"}},
	}); err != nil {
		t.Fatal(err)
	}

	// Hostile names with CR, quotes, #, wildcards, leading dash must be excluded from ~/.ssh/config.
	workspaces = []client.Workspace{
		{ID: "ws01", Name: "good-box_1.dev"},
		{ID: "ws02", Name: "bad\rProxyCommand=id"},
		{ID: "ws03", Name: `bad"quote`},
		{ID: "ws04", Name: "bad#comment"},
		{ID: "ws05", Name: "wild*card"},
		{ID: "ws06", Name: "quest?mark"},
		{ID: "ws07", Name: "-leading-dash"},
	}
	var out, errBuf bytes.Buffer
	if err := run(t.Context(), []string{"--config", cfgFile, "config-ssh", "--file", sshFile}, strings.NewReader(""), &out, &errBuf); err != nil {
		t.Fatalf("config-ssh failed: %v", err)
	}
	raw, err := os.ReadFile(sshFile)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if !strings.Contains(text, "Host idekube.good-box_1.dev") {
		t.Fatalf("missing valid host in ssh config:\n%s", text)
	}
	for _, bad := range []string{"ws02", "ws03", "ws04", "ws05", "ws06", "ws07", "ProxyCommand=id", "leading-dash"} {
		if strings.Contains(text, bad) {
			t.Fatalf("ssh config must not contain %q:\n%s", bad, text)
		}
	}

	// Malicious ws.ID returned by a compromised server fails closed.
	workspaces = []client.Workspace{{ID: "ws1;id", Name: "normal"}}
	if err := run(t.Context(), []string{"--config", cfgFile, "config-ssh", "--file", sshFile}, strings.NewReader(""), &out, &errBuf); err == nil {
		t.Fatal("expected config-ssh to reject malicious ws.ID")
	}
}

func TestValidateBrowserURLAndCommandEnforcement(t *testing.T) {
	t.Parallel()
	for _, bad := range []string{
		"",
		"-a",
		"-a/Applications/Calculator.app",
		"file:///etc/passwd",
		"javascript:alert(1)",
		"ssh://user@host",
		"https:///no-host",
		"http://",
		"https://example.com\nfoo",
		" https://example.com",
		"http:opaque",
	} {
		if _, err := validateBrowserURL(bad); err == nil {
			t.Errorf("validateBrowserURL accepted %q", bad)
		}
		if err := openBrowser(t.Context(), bad); err == nil {
			t.Errorf("openBrowser accepted %q", bad)
		}
	}
	for _, good := range []string{
		"https://idekube.example.org/device?code=ABCD",
		"http://127.0.0.1:8080/ws?ticket=1",
	} {
		if got, err := validateBrowserURL(good); err != nil || got != good {
			t.Errorf("validateBrowserURL(%q) = (%q, %v)", good, got, err)
		}
	}

	// ws open must reject malicious session URLs returned by a hostile server.
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/workspaces/ws1", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(client.Workspace{ID: "ws1", Name: "box", Phase: "running"})
	})
	mux.HandleFunc("POST /v1/workspaces/ws1/session", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(client.SessionOut{URL: "file:///etc/passwd"})
	})
	mux.HandleFunc("POST /v1/auth/device", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(client.DeviceChallenge{
			DeviceCode:              "dc",
			UserCode:                "UC",
			VerificationURIComplete: "-a /Applications/Calculator.app",
			ExpiresIn:               60,
			Interval:                1,
		})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	cfgFile := filepath.Join(t.TempDir(), "config.json")
	var out, errBuf bytes.Buffer
	err := run(t.Context(), []string{"--config", cfgFile, "--url", srv.URL, "--token", "idk_tok", "ws", "open", "--no-browser", "ws1"}, strings.NewReader(""), &out, &errBuf)
	if err == nil || !strings.Contains(err.Error(), "unsafe workspace URL") {
		t.Fatalf("ws open with file:// URL = %v, want unsafe workspace URL error", err)
	}
	err = run(t.Context(), []string{"--config", cfgFile, "login", "--no-browser", srv.URL}, strings.NewReader(""), &out, &errBuf)
	if err == nil || !strings.Contains(err.Error(), "unsafe verification URL") {
		t.Fatalf("login with leading-dash URL = %v, want unsafe verification URL error", err)
	}
}

func TestParseMountSpecRejectsInvalidOptions(t *testing.T) {
	t.Parallel()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/volumes/vol1", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(client.Volume{ID: "vol1", Name: "data"})
	})
	c := client.NewInProcess(mux, "idk_tok", "127.0.0.1", "test")

	m, err := parseMountSpec(c, t.Context(), "vol1:/data", "")
	if err != nil || m.VolumeID != "vol1" || m.MountPath != "/data" || m.ReadOnly {
		t.Fatalf("valid rw mount = (%+v, %v)", m, err)
	}
	m, err = parseMountSpec(c, t.Context(), "vol1:/data:ro", "")
	if err != nil || !m.ReadOnly {
		t.Fatalf("valid ro mount = (%+v, %v)", m, err)
	}
	for _, bad := range []string{"vol1:/data:readonly", "vol1:/data:rw", "vol1:/data:", "vol1:relative", ":data", "vol1:/a:ro:extra"} {
		if _, err := parseMountSpec(c, t.Context(), bad, ""); err == nil {
			t.Errorf("parseMountSpec accepted invalid spec %q", bad)
		}
	}
}

func TestPublishDownloadedFileAtomicFallbackNoReplace(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	noHardLinks := func(string, string) error { return syscall.EPERM }

	// 1. Fresh target succeeds via O_CREAT|O_EXCL fallback and removes temp file.
	tmp1 := filepath.Join(dir, "tmp1")
	out1 := filepath.Join(dir, "out1.bin")
	if err := os.WriteFile(tmp1, []byte("payload-1"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := publishDownloadedFile(tmp1, out1, false, noHardLinks); err != nil {
		t.Fatalf("fallback publish failed: %v", err)
	}
	got, err := os.ReadFile(out1)
	if err != nil || string(got) != "payload-1" {
		t.Fatalf("out1 = (%q, %v)", got, err)
	}
	if _, err := os.Stat(tmp1); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("temp file not removed: %v", err)
	}

	// 2. Existing target is never overwritten when link is unsupported.
	tmp2 := filepath.Join(dir, "tmp2")
	if err := os.WriteFile(tmp2, []byte("attacker-payload"), 0o600); err != nil {
		t.Fatal(err)
	}
	err = publishDownloadedFile(tmp2, out1, false, noHardLinks)
	if err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("expected already exists error, got %v", err)
	}
	got, _ = os.ReadFile(out1)
	if string(got) != "payload-1" {
		t.Fatalf("existing file clobbered: %q", got)
	}

	// 3. Concurrent racing publishers with no hard links: exactly one wins.
	raceOut := filepath.Join(dir, "race.bin")
	const workers = 12
	var wins atomic.Int32
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range workers {
		tmp := filepath.Join(dir, fmt.Sprintf("race-tmp-%d", i))
		if err := os.WriteFile(tmp, fmt.Appendf(nil, "winner-%d", i), 0o600); err != nil {
			t.Fatal(err)
		}
		wg.Go(func() {
			<-start
			if err := publishDownloadedFile(tmp, raceOut, false, noHardLinks); err == nil {
				wins.Add(1)
			}
		})
	}
	close(start)
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatalf("concurrent O_EXCL wins = %d, want 1", wins.Load())
	}
}

func TestConcurrentConfigWritesPreserveAllContexts(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	env := &cliEnv{configPath: cfgPath}

	const writers = 16
	var wg sync.WaitGroup
	errs := make(chan error, writers)
	for i := range writers {
		wg.Go(func() {
			name := fmt.Sprintf("ctx-%02d", i)
			err := env.updateConfig(func(cfg *FileConfig) error {
				cfg.Contexts[name] = ContextConfig{
					URL:   fmt.Sprintf("https://%s.example.org", name),
					Token: "idk_" + name,
				}
				cfg.CurrentContext = name
				return nil
			})
			if err != nil {
				errs <- err
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent updateConfig failed: %v", err)
	}

	loaded, err := env.loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if len(loaded.Contexts) != writers {
		t.Fatalf("len(Contexts) = %d, want %d (lost update!)", len(loaded.Contexts), writers)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".tmp") {
			t.Errorf("leftover temp file: %s", entry.Name())
		}
	}
}

func TestRunSSHSessionCancelWaitsForOutputCopyWithoutRace(t *testing.T) {
	t.Parallel()
	_, hostPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	hostSigner, err := ssh.NewSignerFromKey(hostPriv)
	if err != nil {
		t.Fatal(err)
	}
	srvCfg := &ssh.ServerConfig{NoClientAuth: true}
	srvCfg.AddHostKey(hostSigner)

	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	go func() {
		conn, acceptErr := ln.Accept()
		if acceptErr != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		sConn, chans, reqs, hsErr := ssh.NewServerConn(conn, srvCfg)
		if hsErr != nil {
			return
		}
		defer func() { _ = sConn.Close() }()
		go ssh.DiscardRequests(reqs)
		for newChan := range chans {
			if newChan.ChannelType() != "session" {
				_ = newChan.Reject(ssh.UnknownChannelType, "unsupported")
				continue
			}
			ch, requests, err := newChan.Accept()
			if err != nil {
				continue
			}
			go func() {
				defer func() { _ = ch.Close() }()
				for req := range requests {
					if req.Type == "exec" {
						_ = req.Reply(true, nil)
						// Stream stdout/stderr continuously until closed by cancellation.
						go func() {
							for {
								if _, werr := ch.Write([]byte("stdout-chunk\n")); werr != nil {
									return
								}
								if _, werr := ch.Stderr().Write([]byte("stderr-chunk\n")); werr != nil {
									return
								}
								time.Sleep(time.Millisecond)
							}
						}()
					} else if req.WantReply {
						_ = req.Reply(false, nil)
					}
				}
			}()
		}
	}()

	clientCfg := &ssh.ClientConfig{
		User:            "idekube",
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         5 * time.Second,
	}
	sshClient, err := ssh.Dial("tcp", ln.Addr().String(), clientCfg)
	if err != nil {
		t.Fatalf("ssh.Dial: %v", err)
	}
	defer func() { _ = sshClient.Close() }()

	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	stdout, stderr, code, _, runErr := runSSHSession(ctx, sshClient, "stream", 4096)
	if !errors.Is(runErr, context.DeadlineExceeded) {
		t.Fatalf("runErr = %v, want DeadlineExceeded", runErr)
	}
	if code != -1 {
		t.Fatalf("exitCode = %d, want -1", code)
	}
	if !strings.Contains(stdout, "stdout-chunk") && !strings.Contains(stderr, "stderr-chunk") {
		t.Fatalf("expected streamed output before cancel, got stdout=%q stderr=%q", stdout, stderr)
	}
}

func TestAdminListPaginationFlags(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	users := []client.User{
		{ID: uuid.New(), Username: "u1", Status: "active", Source: "local"},
		{ID: uuid.New(), Username: "u2", Status: "active", Source: "local"},
		{ID: uuid.New(), Username: "u3", Status: "active", Source: "local"},
	}
	jobsList := []client.Job{
		{ID: 1, Kind: "k1", Status: "succeeded"},
		{ID: 2, Kind: "k2", Status: "failed"},
		{ID: 3, Kind: "k3", Status: "queued"},
	}
	backups := []client.Backup{
		{ID: 10, Status: "succeeded", Key: "b1", StartedAt: now},
		{ID: 11, Status: "succeeded", Key: "b2", StartedAt: now},
		{ID: 12, Status: "succeeded", Key: "b3", StartedAt: now},
	}
	audits := []client.AuditLog{
		{ID: 100, Action: "a1", ActorName: "alice", Target: "t1", At: now},
		{ID: 101, Action: "a2", ActorName: "bob", Target: "t2", At: now},
		{ID: 102, Action: "a3", ActorName: "carol", Target: "t3", At: now},
	}

	slicePage := func(r *http.Request, total int) (int, int) {
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		if limit <= 0 {
			limit = 100
		}
		start := min(max(offset, 0), total)
		end := min(start+limit, total)
		return start, end
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/users", func(w http.ResponseWriter, r *http.Request) {
		s, e := slicePage(r, len(users))
		_ = json.NewEncoder(w).Encode(client.Page[client.User]{Items: users[s:e], Total: int64(len(users))})
	})
	mux.HandleFunc("GET /v1/jobs", func(w http.ResponseWriter, r *http.Request) {
		s, e := slicePage(r, len(jobsList))
		_ = json.NewEncoder(w).Encode(client.Page[client.Job]{Items: jobsList[s:e], Total: int64(len(jobsList))})
	})
	mux.HandleFunc("GET /v1/backups", func(w http.ResponseWriter, r *http.Request) {
		s, e := slicePage(r, len(backups))
		_ = json.NewEncoder(w).Encode(client.Page[client.Backup]{Items: backups[s:e], Total: int64(len(backups))})
	})
	mux.HandleFunc("GET /v1/audit", func(w http.ResponseWriter, r *http.Request) {
		s, e := slicePage(r, len(audits))
		_ = json.NewEncoder(w).Encode(client.Page[client.AuditLog]{Items: audits[s:e], Total: int64(len(audits))})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	cfgFile := filepath.Join(t.TempDir(), "config.json")
	runCmd := func(args ...string) (string, string, error) {
		var out, errBuf bytes.Buffer
		full := append([]string{"--config", cfgFile, "--url", srv.URL, "--token", "idk_tok"}, args...)
		err := run(t.Context(), full, strings.NewReader(""), &out, &errBuf)
		return out.String(), errBuf.String(), err
	}

	// Single page with offset & stderr hint when truncated.
	out, errOut, err := runCmd("admin", "user", "ls", "--limit", "1", "--offset", "1")
	if err != nil || !strings.Contains(out, "u2") || strings.Contains(out, "u1") || !strings.Contains(errOut, "--offset 2") {
		t.Fatalf("admin user ls page 2: out=%q errOut=%q err=%v", out, errOut, err)
	}
	// --all-pages fetches every page across user, job, backup, audit.
	for _, tc := range []struct {
		args []string
		want []string
	}{
		{[]string{"admin", "user", "ls", "--limit", "1", "--all-pages"}, []string{"u1", "u2", "u3"}},
		{[]string{"admin", "job", "ls", "--limit", "1", "--all-pages"}, []string{"k1", "k2", "k3"}},
		{[]string{"admin", "backup", "ls", "--limit", "1", "--all-pages"}, []string{"b1", "b2", "b3"}},
		{[]string{"admin", "audit", "ls", "--limit", "1", "--all-pages"}, []string{"a1", "a2", "a3"}},
	} {
		out, _, err := runCmd(tc.args...)
		if err != nil {
			t.Fatalf("%v failed: %v", tc.args, err)
		}
		for _, w := range tc.want {
			if !strings.Contains(out, w) {
				t.Errorf("%v output missing %q:\n%s", tc.args, w, out)
			}
		}
	}
}
