package main

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"

	"github.com/idekube-project/idekube-platform/backend/client"
	"github.com/idekube-project/idekube-platform/backend/core/config"
)

const (
	sshBeginMarker = "# --- BEGIN IDEKUBE ---"
	sshEndMarker   = "# --- END IDEKUBE ---"
)

var (
	validWorkspaceID = regexp.MustCompile(`^[a-z0-9]{1,32}$`)
	validSSHHostName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	validSSHUsername = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]*$`)
	validContextName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)
)

func validateProxyURL(raw string) error {
	if raw == "" {
		return nil
	}
	for _, r := range raw {
		if r < 0x20 || r == 0x7f || unicode.IsSpace(r) {
			return fmt.Errorf("invalid --url %q: contains whitespace or control characters", raw)
		}
		if strings.ContainsRune("$`\"'\\;|&()<>*?{}!#~%", r) {
			return fmt.Errorf("invalid --url %q: contains unsafe characters", raw)
		}
	}
	u, err := url.Parse(raw)
	if err != nil || u.Opaque != "" || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.Hostname() == "" || u.User != nil {
		return fmt.Errorf("invalid --url %q: must be an http(s) URL without credentials", raw)
	}
	return nil
}

// shDoubleQuote quotes s for an OpenSSH ProxyCommand executed by /bin/sh -c,
// escaping POSIX double-quote metacharacters and OpenSSH % token expansion.
func shDoubleQuote(s string) (string, error) {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		if r == 0 || r == '\r' || r == '\n' {
			return "", fmt.Errorf("value contains forbidden control character")
		}
		switch r {
		case '\\', '"', '$', '`':
			b.WriteByte('\\')
			b.WriteRune(r)
		case '%':
			b.WriteString("%%")
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String(), nil
}

func stripSSHPrefix(ref string) string {
	if trimmed, ok := strings.CutPrefix(ref, "idekube."); ok && trimmed != "" {
		return trimmed
	}
	return ref
}

func ensureRunning(ctx context.Context, c *client.Client, ws client.Workspace, autostart bool, stderr io.Writer) (client.Workspace, error) {
	if ws.Phase == "running" {
		return ws, nil
	}
	if (ws.Phase == "stopped" || ws.Phase == "stopping") && autostart {
		if ws.Phase == "stopping" {
			if _, err := c.WaitWorkspace(ctx, ws.ID, "stopped"); err != nil {
				return ws, err
			}
		}
		_, _ = fmt.Fprintf(stderr, "Starting workspace %s...\n", ws.Name)
		if _, err := c.StartWorkspace(ctx, ws.ID); err != nil {
			return ws, err
		}
	} else if ws.Phase != "starting" && ws.Phase != "pending" {
		return ws, fmt.Errorf("workspace %s is %s", ws.Name, ws.Phase)
	}
	_, _ = fmt.Fprintf(stderr, "Waiting for workspace %s to be ready...\n", ws.Name)
	return c.WaitWorkspace(ctx, ws.ID, "running")
}

func cmdSSH(ctx context.Context, env *cliEnv, args []string) error {
	var remoteCmd []string
	for i, a := range args {
		if a == "--" {
			remoteCmd = args[i+1:]
			args = args[:i]
			break
		}
	}
	fs := newFlagSet(env, "idkctl ssh")
	stdio := fs.Bool("stdio", false, "Bridge stdin/stdout to the workspace's SSH tunnel (ProxyCommand mode); takes a workspace or the tunnel's wss:// address")
	user := fs.String("user", "idekube", "SSH username inside the workspace")
	identity := fs.String("identity", "", "Path to SSH private key")
	noAutostart := fs.Bool("no-autostart", false, "Fail instead of starting a stopped workspace")
	timeout := fs.Duration("timeout", 5*time.Minute, "Startup wait timeout")
	if err := fs.Parse(args); err != nil {
		return err
	}
	pos := fs.Args()
	if len(pos) == 0 {
		return errors.New("usage: idkctl ssh [--stdio] [--user idekube] <workspace> [-- command...]\n       idkctl ssh --stdio wss://<id>.<workspace domain>/ssh/")
	}
	if len(remoteCmd) == 0 && len(pos) > 1 {
		remoteCmd = pos[1:]
	}

	if isTunnelAddress(pos[0]) {
		if !*stdio {
			return fmt.Errorf("a tunnel address is for a ProxyCommand: idkctl ssh --stdio %s", pos[0])
		}
		conn, err := client.DialTunnel(ctx, nil, pos[0], http.Header{"User-Agent": {"idkctl/" + config.Version}})
		if err != nil {
			return err
		}
		return bridgeStdio(ctx, conn, env.stdin, env.stdout)
	}

	c, defaultTeam, err := env.apiClient(true)
	if err != nil {
		return err
	}
	wsRef := stripSSHPrefix(pos[0])
	ws, err := c.ResolveWorkspace(ctx, wsRef, defaultTeam)
	if err != nil {
		return err
	}
	wctx, cancel := context.WithTimeout(ctx, *timeout)
	ws, err = ensureRunning(wctx, c, ws, !*noAutostart, env.stderr)
	cancel()
	if err != nil {
		return err
	}

	if *stdio {
		conn, err := c.Sidecar(ws.ID).DialSSH(ctx)
		if err != nil {
			return err
		}
		return bridgeStdio(ctx, conn, env.stdin, env.stdout)
	}

	selfExe, err := os.Executable()
	if err != nil {
		return err
	}
	sshArgs, extraEnv, err := buildSSHInvocation(selfExe, env, c, ws, *user, *identity, remoteCmd)
	if err != nil {
		return err
	}

	sshBin, err := exec.LookPath("ssh")
	if err != nil {
		return errors.New("OpenSSH 'ssh' binary not found in PATH")
	}

	proc := exec.CommandContext(ctx, sshBin, sshArgs...)
	proc.Env = append(os.Environ(), extraEnv...)
	proc.Stdin = env.stdin
	proc.Stdout = env.stdout
	proc.Stderr = env.stderr
	return proc.Run()
}

func isTunnelAddress(target string) bool {
	u, err := url.Parse(target)
	return err == nil && u.Host != "" && slices.Contains([]string{"ws", "wss", "http", "https"}, u.Scheme)
}

func bridgeStdio(ctx context.Context, conn net.Conn, in io.Reader, out io.Writer) error {
	defer func() { _ = conn.Close() }()
	errCh := make(chan error, 2)
	go func() {
		_, err := io.Copy(conn, in)
		errCh <- err
	}()
	go func() {
		_, err := io.Copy(out, conn)
		errCh <- err
	}()
	select {
	case <-ctx.Done():
		return nil
	case err := <-errCh:
		if errors.Is(err, io.EOF) {
			return nil
		}
		return err
	}
}

func proxyCommandPrefix(selfExe string, env *cliEnv, explicitConfig bool) (string, error) {
	qExe, err := shDoubleQuote(selfExe)
	if err != nil {
		return "", fmt.Errorf("executable path: %w", err)
	}
	parts := []string{qExe}
	if explicitConfig && env.configPath != "" {
		cfgPath := env.configPath
		if abs, err := filepath.Abs(cfgPath); err == nil {
			cfgPath = abs
		}
		qCfg, err := shDoubleQuote(cfgPath)
		if err != nil {
			return "", fmt.Errorf("--config path: %w", err)
		}
		parts = append(parts, "--config", qCfg)
	}
	if env.contextFlag != "" {
		if !validContextName.MatchString(env.contextFlag) {
			return "", fmt.Errorf("invalid --context %q", env.contextFlag)
		}
		qCtx, err := shDoubleQuote(env.contextFlag)
		if err != nil {
			return "", fmt.Errorf("--context: %w", err)
		}
		parts = append(parts, "--context", qCtx)
	}
	if env.urlFlag != "" {
		if err := validateProxyURL(env.urlFlag); err != nil {
			return "", err
		}
		qURL, err := shDoubleQuote(env.urlFlag)
		if err != nil {
			return "", fmt.Errorf("--url: %w", err)
		}
		parts = append(parts, "--url", qURL)
	}
	return strings.Join(parts, " "), nil
}

func buildSSHInvocation(selfExe string, env *cliEnv, c *client.Client, ws client.Workspace, user, identity string, remoteCmd []string) (sshArgs []string, extraEnv []string, err error) {
	if !validWorkspaceID.MatchString(ws.ID) {
		return nil, nil, fmt.Errorf("server returned invalid workspace ID %q", ws.ID)
	}
	if !validSSHUsername.MatchString(user) {
		return nil, nil, fmt.Errorf("invalid SSH username %q", user)
	}
	prefix, err := proxyCommandPrefix(selfExe, env, true)
	if err != nil {
		return nil, nil, err
	}
	proxyCmd := fmt.Sprintf("%s ssh --stdio %s", prefix, ws.ID)
	sshArgs = []string{
		"-o", "ProxyCommand=" + proxyCmd,
		"-o", "StrictHostKeyChecking=accept-new",
		"-o", "UserKnownHostsFile=/dev/null",
		"-o", "LogLevel=ERROR",
	}
	if identity != "" {
		sshArgs = append(sshArgs, "-i", identity)
	}
	hostLabel := ws.Name
	if !validSSHHostName.MatchString(hostLabel) {
		hostLabel = ws.ID
	}
	sshArgs = append(sshArgs, "--", fmt.Sprintf("%s@idekube.%s", user, hostLabel))
	sshArgs = append(sshArgs, remoteCmd...)
	// Pass effective credentials via environment rather than ProxyCommand argv
	// so tokens are forwarded to the child without appearing in process listings.
	extraEnv = []string{
		"IDEKUBE_URL=" + c.BaseURL,
		"IDEKUBE_TOKEN=" + c.Token,
	}
	return sshArgs, extraEnv, nil
}

func cmdConfigSSH(ctx context.Context, env *cliEnv, args []string) error {
	fs := newFlagSet(env, "idkctl config-ssh")
	user := fs.String("user", "idekube", "Default SSH user for workspaces")
	sshConfigFile := fs.String("file", "", "SSH config file path (default ~/.ssh/config)")
	remove := fs.Bool("remove", false, "Remove IDEKube managed entries from SSH config")
	dryRun := fs.Bool("dry-run", false, "Print generated SSH config block without writing")
	if err := fs.Parse(args); err != nil {
		return err
	}
	targetFile := *sshConfigFile
	if targetFile == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		targetFile = filepath.Join(home, ".ssh", "config")
	}

	existingBytes, err := os.ReadFile(targetFile)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	cleaned := stripManagedBlock(string(existingBytes))
	if *remove {
		if err := writeSSHConfig(targetFile, cleaned); err != nil {
			return err
		}
		_, err = fmt.Fprintf(env.stdout, "Removed IDEKube SSH configuration from %s\n", targetFile)
		return err
	}

	c, defaultTeam, err := env.apiClient(true)
	if err != nil {
		return err
	}
	page, err := c.ListWorkspaces(ctx, client.WorkspaceListOptions{ListOptions: client.ListOptions{Limit: 200}})
	if err != nil {
		return err
	}
	_ = defaultTeam

	if !validSSHUsername.MatchString(*user) {
		return fmt.Errorf("invalid SSH username %q", *user)
	}

	selfExe, err := os.Executable()
	if err != nil {
		selfExe = "idkctl"
	}
	baseProxy, err := proxyCommandPrefix(selfExe, env, env.configExplicit)
	if err != nil {
		return err
	}

	var block strings.Builder
	block.WriteString(sshBeginMarker + "\n")
	seenNames := map[string]bool{}
	for _, ws := range page.Items {
		if !validWorkspaceID.MatchString(ws.ID) {
			return fmt.Errorf("server returned invalid workspace ID %q", ws.ID)
		}
		if seenNames[ws.Name] || !validSSHHostName.MatchString(ws.Name) {
			continue
		}
		seenNames[ws.Name] = true
		fmt.Fprintf(&block, "Host idekube.%s\n  HostName idekube.%s\n  User %s\n  StrictHostKeyChecking accept-new\n  UserKnownHostsFile /dev/null\n  LogLevel ERROR\n  ProxyCommand %s ssh --stdio %s\n\n",
			ws.Name, ws.Name, *user, baseProxy, ws.ID)
	}
	fmt.Fprintf(&block, "Host idekube.*\n  User %s\n  StrictHostKeyChecking accept-new\n  UserKnownHostsFile /dev/null\n  LogLevel ERROR\n  ProxyCommand %s ssh --stdio \"%%n\"\n", *user, baseProxy)
	block.WriteString(sshEndMarker + "\n")

	if *dryRun {
		_, err = env.stdout.Write([]byte(block.String()))
		return err
	}
	merged := strings.TrimSpace(cleaned)
	if merged != "" {
		merged += "\n\n"
	}
	merged += block.String()
	if err := writeSSHConfig(targetFile, merged); err != nil {
		return err
	}
	_, err = fmt.Fprintf(env.stdout, "Configured %d workspace hosts (plus idekube.* wildcard) in %s\nConnect with: ssh idekube.<workspace-name>\n", len(seenNames), targetFile)
	return err
}

func stripManagedBlock(content string) string {
	start := strings.Index(content, sshBeginMarker)
	end := strings.Index(content, sshEndMarker)
	if start >= 0 && end > start {
		endLine := end + len(sshEndMarker)
		if endLine < len(content) && content[endLine] == '\n' {
			endLine++
		}
		return content[:start] + content[endLine:]
	}
	return content
}

func writeSSHConfig(path, content string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(content), 0o600)
}

func loadSSHAuthMethods(identityPath string) ([]ssh.AuthMethod, io.Closer, error) {
	var signers []ssh.Signer
	var agentConn net.Conn
	if sock := os.Getenv("SSH_AUTH_SOCK"); sock != "" {
		conn, err := (&net.Dialer{Timeout: 2 * time.Second}).Dial("unix", sock)
		if err == nil {
			agentSigners, err := agent.NewClient(conn).Signers()
			if err == nil && len(agentSigners) > 0 {
				signers = append(signers, agentSigners...)
				agentConn = conn
			} else {
				_ = conn.Close()
			}
		}
	}
	var candidates []string
	if identityPath != "" {
		candidates = []string{identityPath}
	} else if home, err := os.UserHomeDir(); err == nil {
		for _, name := range []string{"id_ed25519", "id_ecdsa", "id_rsa"} {
			candidates = append(candidates, filepath.Join(home, ".ssh", name))
		}
	}
	for _, p := range candidates {
		raw, err := os.ReadFile(p)
		if err != nil {
			if identityPath != "" {
				return nil, agentConn, err
			}
			continue
		}
		signer, err := ssh.ParsePrivateKey(raw)
		if err != nil {
			if identityPath != "" {
				return nil, agentConn, fmt.Errorf("parsing SSH key %s: %w", p, err)
			}
			continue
		}
		signers = append(signers, signer)
	}
	if len(signers) == 0 {
		if agentConn != nil {
			_ = agentConn.Close()
		}
		return nil, nil, errors.New("no usable SSH keys found in SSH_AUTH_SOCK or ~/.ssh/{id_ed25519,id_ecdsa,id_rsa}")
	}
	return []ssh.AuthMethod{ssh.PublicKeys(signers...)}, agentConn, nil
}

func dialWorkspaceSSHClient(ctx context.Context, c *client.Client, wsID, sshUser, identityPath string) (*ssh.Client, io.Closer, error) {
	methods, agentCloser, err := loadSSHAuthMethods(identityPath)
	if err != nil {
		return nil, nil, err
	}
	tunnel, err := c.Sidecar(wsID).DialSSH(ctx)
	if err != nil {
		if agentCloser != nil {
			_ = agentCloser.Close()
		}
		return nil, nil, err
	}
	cfg := &ssh.ClientConfig{
		User:            cmp.Or(sshUser, "idekube"),
		Auth:            methods,
		HostKeyCallback: ssh.InsecureIgnoreHostKey(), // Authenticated over TLS + signed X-Idekube-Token to the worker gateway.
		Timeout:         15 * time.Second,
	}
	sshConn, chans, reqs, err := ssh.NewClientConn(tunnel, wsID, cfg)
	if err != nil {
		_ = tunnel.Close()
		if agentCloser != nil {
			_ = agentCloser.Close()
		}
		return nil, nil, fmt.Errorf("SSH handshake with workspace %s failed (ensure your public key is added via 'idkctl ssh-key add'): %w", wsID, err)
	}
	return ssh.NewClient(sshConn, chans, reqs), agentCloser, nil
}

type forwardSpec struct {
	localAddr  string
	remoteAddr string
}

func parseForwardSpec(bindAddr, raw string) (forwardSpec, error) {
	parts := strings.Split(raw, ":")
	switch len(parts) {
	case 2:
		if _, err := strconv.Atoi(parts[0]); err != nil {
			return forwardSpec{}, fmt.Errorf("invalid local port in %q", raw)
		}
		if _, err := strconv.Atoi(parts[1]); err != nil {
			return forwardSpec{}, fmt.Errorf("invalid remote port in %q", raw)
		}
		return forwardSpec{
			localAddr:  net.JoinHostPort(bindAddr, parts[0]),
			remoteAddr: net.JoinHostPort("127.0.0.1", parts[1]),
		}, nil
	case 3:
		return forwardSpec{
			localAddr:  net.JoinHostPort(bindAddr, parts[0]),
			remoteAddr: net.JoinHostPort(parts[1], parts[2]),
		}, nil
	default:
		return forwardSpec{}, fmt.Errorf("invalid port-forward spec %q (expected localPort:remotePort or localPort:remoteHost:remotePort)", raw)
	}
}

func cmdPortForward(ctx context.Context, env *cliEnv, args []string) error {
	fs := newFlagSet(env, "idkctl port-forward")
	bind := fs.String("address", "127.0.0.1", "Local listen address")
	user := fs.String("user", "idekube", "SSH username")
	identity := fs.String("identity", "", "SSH private key path")
	noAutostart := fs.Bool("no-autostart", false, "Fail if workspace is stopped")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() < 2 {
		return errors.New("usage: idkctl port-forward <workspace> <local_port>:<remote_port> [more_ports]")
	}
	c, defaultTeam, err := env.apiClient(true)
	if err != nil {
		return err
	}
	ws, err := c.ResolveWorkspace(ctx, stripSSHPrefix(fs.Arg(0)), defaultTeam)
	if err != nil {
		return err
	}
	ws, err = ensureRunning(ctx, c, ws, !*noAutostart, env.stderr)
	if err != nil {
		return err
	}

	var specs []forwardSpec
	for _, raw := range fs.Args()[1:] {
		spec, err := parseForwardSpec(*bind, raw)
		if err != nil {
			return err
		}
		specs = append(specs, spec)
	}

	sshClient, agentCloser, err := dialWorkspaceSSHClient(ctx, c, ws.ID, *user, *identity)
	if err != nil {
		return err
	}
	defer func() {
		_ = sshClient.Close()
		if agentCloser != nil {
			_ = agentCloser.Close()
		}
	}()

	var listeners []net.Listener
	for _, spec := range specs {
		ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", spec.localAddr)
		if err != nil {
			for _, open := range listeners {
				_ = open.Close()
			}
			return err
		}
		listeners = append(listeners, ln)
		_, _ = fmt.Fprintf(env.stdout, "Forwarding %s -> %s (%s)\n", ln.Addr(), spec.remoteAddr, ws.Name)
	}

	return servePortForwards(ctx, env, ws.Name, listeners, specs, sshClient.Dial, sshClient.Close)
}

func servePortForwards(
	ctx context.Context,
	env *cliEnv,
	wsName string,
	listeners []net.Listener,
	specs []forwardSpec,
	dialRemote func(network, addr string) (net.Conn, error),
	closeTransport func() error,
) error {
	var (
		wg       sync.WaitGroup
		activeMu sync.Mutex
		active   = map[net.Conn]struct{}{}
	)
	for i, ln := range listeners {
		spec := specs[i]
		wg.Go(func() {
			for {
				localConn, err := ln.Accept()
				if err != nil {
					return
				}
				activeMu.Lock()
				if ctx.Err() != nil {
					activeMu.Unlock()
					_ = localConn.Close()
					return
				}
				active[localConn] = struct{}{}
				activeMu.Unlock()

				wg.Go(func() {
					defer func() {
						activeMu.Lock()
						delete(active, localConn)
						activeMu.Unlock()
						_ = localConn.Close()
					}()
					remoteConn, err := dialRemote("tcp", spec.remoteAddr)
					if err != nil {
						if ctx.Err() == nil {
							_, _ = fmt.Fprintf(env.stderr, "forward %s (%s) failed: %v\n", spec.remoteAddr, wsName, err)
						}
						return
					}
					defer func() { _ = remoteConn.Close() }()
					done := make(chan struct{}, 2)
					go func() { _, _ = io.Copy(remoteConn, localConn); done <- struct{}{} }()
					go func() { _, _ = io.Copy(localConn, remoteConn); done <- struct{}{} }()
					<-done
					_ = localConn.Close()
					_ = remoteConn.Close()
					<-done
				})
			}
		})
	}
	<-ctx.Done()
	for _, ln := range listeners {
		_ = ln.Close()
	}
	if closeTransport != nil {
		_ = closeTransport()
	}
	activeMu.Lock()
	for conn := range active {
		_ = conn.Close()
	}
	activeMu.Unlock()
	wg.Wait()
	return nil
}

type limitedBuffer struct {
	mu        sync.Mutex
	buf       bytes.Buffer
	max       int
	truncated bool
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	total := len(p)
	remaining := l.max - l.buf.Len()
	if remaining <= 0 {
		l.truncated = true
		return total, nil
	}
	if len(p) > remaining {
		p = p[:remaining]
		l.truncated = true
	}
	_, _ = l.buf.Write(p)
	return total, nil
}

func (l *limitedBuffer) snapshot() (string, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String(), l.truncated
}

func execOverSSH(ctx context.Context, c *client.Client, wsID, sshUser, identityPath, command string, maxBytes int) (stdout, stderr string, exitCode int, truncated bool, err error) {
	if maxBytes <= 0 {
		maxBytes = 128 << 10
	}
	sshClient, agentCloser, err := dialWorkspaceSSHClient(ctx, c, wsID, sshUser, identityPath)
	if err != nil {
		return "", "", -1, false, err
	}
	defer func() {
		_ = sshClient.Close()
		if agentCloser != nil {
			_ = agentCloser.Close()
		}
	}()
	return runSSHSession(ctx, sshClient, command, maxBytes)
}

func runSSHSession(ctx context.Context, sshClient *ssh.Client, command string, maxBytes int) (stdout, stderr string, exitCode int, truncated bool, err error) {
	session, err := sshClient.NewSession()
	if err != nil {
		return "", "", -1, false, err
	}
	defer func() { _ = session.Close() }()

	outBuf := &limitedBuffer{max: maxBytes}
	errBuf := &limitedBuffer{max: maxBytes}
	session.Stdout = outBuf
	session.Stderr = errBuf

	var runErr error
	done := make(chan struct{})
	go func() {
		runErr = session.Run(command)
		close(done)
	}()

	select {
	case <-ctx.Done():
		_ = session.Signal(ssh.SIGTERM)
		_ = session.Close()
		// Wait for session.Run (and its stdout/stderr copy goroutines) to exit
		// before reading the output buffers; force-close the transport if stuck.
		select {
		case <-done:
		case <-time.After(250 * time.Millisecond):
			_ = sshClient.Close()
			<-done
		}
		outStr, outTrunc := outBuf.snapshot()
		errStr, errTrunc := errBuf.snapshot()
		return outStr, errStr, -1, outTrunc || errTrunc, ctx.Err()
	case <-done:
	}

	outStr, outTrunc := outBuf.snapshot()
	errStr, errTrunc := errBuf.snapshot()
	code := 0
	if runErr != nil {
		if exitErr, ok := errors.AsType[*ssh.ExitError](runErr); ok {
			code = exitErr.ExitStatus()
		} else {
			return outStr, errStr, -1, outTrunc || errTrunc, runErr
		}
	}
	return outStr, errStr, code, outTrunc || errTrunc, nil
}
