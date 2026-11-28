package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/client"
)

func TestCLILoginWhoamiWorkspacesAndConfigSSH(t *testing.T) {
	t.Parallel()
	teamID := uuid.New()
	var sidecarSrv *httptest.Server
	sidecarMux := http.NewServeMux()
	sidecarMux.HandleFunc("GET /.idekube/api/files/content", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Idekube-Token") != "sidecar-tok" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/zip")
		_, _ = w.Write([]byte("PK-zip-archive"))
	})
	sidecarSrv = httptest.NewServer(sidecarMux)
	t.Cleanup(sidecarSrv.Close)

	wsObj := client.Workspace{
		ID: "ws999", Name: "gpu-dev", TeamID: teamID, TeamName: "alice",
		Phase: "running", CPUm: 4000, MemoryMB: 16384, GPU: 1, Accelerator: "a100",
		Worker: client.WorkerRef{Name: "us-east"},
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/users/me", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer idk_validtoken123" {
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]string{"code": "invalid_token", "message": "bad token"})
			return
		}
		_ = json.NewEncoder(w).Encode(client.Me{
			User: client.User{
				ID:             uuid.New(),
				Username:       "alice",
				Roles:          []string{"user"},
				PersonalTeamID: &teamID,
			},
			Permissions: []string{},
			TokenScopes: []string{"workspaces:write"},
		})
	})
	mux.HandleFunc("GET /v1/workspaces", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(client.Page[client.Workspace]{
			Items: []client.Workspace{wsObj},
			Total: 1,
		})
	})
	mux.HandleFunc("GET /v1/workspaces/ws999", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(wsObj)
	})
	mux.HandleFunc("POST /v1/workspaces/ws999/token", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(client.WorkspaceToken{
			URL:       sidecarSrv.URL,
			Token:     "sidecar-tok",
			ExpiresAt: time.Now().Add(5 * time.Minute),
		})
	})

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	dir := t.TempDir()
	cfgFile := filepath.Join(dir, "config.json")
	sshFile := filepath.Join(dir, "ssh_config")

	execCLI := func(args ...string) (string, error) {
		var out, errBuf bytes.Buffer
		full := append([]string{"--config", cfgFile}, args...)
		err := run(t.Context(), full, strings.NewReader(""), &out, &errBuf)
		return out.String(), err
	}

	out, err := execCLI("login", srv.URL, "--token", "idk_validtoken123", "--as", "dev")
	if err != nil || !strings.Contains(out, "alice") {
		t.Fatalf("login failed: out=%q err=%v", out, err)
	}

	out, err = execCLI("-o", "json", "whoami")
	if err != nil || !strings.Contains(out, `"workspaces:write"`) {
		t.Fatalf("whoami json failed: out=%q err=%v", out, err)
	}

	out, err = execCLI("-q", "ws", "ls")
	if err != nil || strings.TrimSpace(out) != "ws999" {
		t.Fatalf("ws ls -q = %q, err=%v", out, err)
	}

	// config-ssh preserves --config when explicitly passed.
	if _, err = execCLI("config-ssh", "--file", sshFile); err != nil {
		t.Fatalf("config-ssh failed: %v", err)
	}
	rawSSH, err := os.ReadFile(sshFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rawSSH), "Host idekube.gpu-dev") ||
		!strings.Contains(string(rawSSH), "Host idekube.*") ||
		!strings.Contains(string(rawSSH), "--config "+`"`+cfgFile+`"`) {
		t.Fatalf("unexpected ssh config:\n%s", rawSSH)
	}

	// Archive directory download checks final .zip path before writing and never clobbers without --overwrite.
	targetBase := filepath.Join(dir, "backup")
	targetZip := targetBase + ".zip"
	if err := os.WriteFile(targetZip, []byte("keep-existing"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err = execCLI("cp", "ws999:/workspace/project", targetBase); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("expected cp without --overwrite to refuse overwriting existing backup.zip, got err=%v", err)
	}
	kept, _ := os.ReadFile(targetZip)
	if string(kept) != "keep-existing" {
		t.Fatalf("existing backup.zip was clobbered: %q", kept)
	}
	if _, err = execCLI("cp", "--overwrite", "ws999:/workspace/project", targetBase); err != nil {
		t.Fatalf("cp --overwrite failed: %v", err)
	}
	replaced, _ := os.ReadFile(targetZip)
	if string(replaced) != "PK-zip-archive" {
		t.Fatalf("unexpected backup.zip contents: %q", replaced)
	}

	// Removing cleans up the SSH block cleanly.
	if _, err := execCLI("config-ssh", "--file", sshFile, "--remove"); err != nil {
		t.Fatalf("config-ssh --remove: %v", err)
	}
	cleaned, _ := os.ReadFile(sshFile)
	if strings.Contains(string(cleaned), "BEGIN IDEKUBE") {
		t.Fatalf("managed block still present:\n%s", cleaned)
	}
}

func TestSSHInvocationForwardsTokenViaEnvAndPortForwardStopsWithActiveConn(t *testing.T) {
	t.Parallel()
	env := &cliEnv{
		configPath:     "/tmp/custom-idkctl.json",
		configExplicit: true,
		urlFlag:        "https://idekube.example.org",
		tokenFlag:      "idk_explicit_secret",
		stdout:         &bytes.Buffer{},
		stderr:         &bytes.Buffer{},
	}
	c := client.New("https://idekube.example.org", "idk_explicit_secret")
	ws := client.Workspace{ID: "ws123", Name: "devbox"}
	sshArgs, extraEnv, err := buildSSHInvocation("/usr/local/bin/idkctl", env, c, ws, "idekube", "", nil)
	if err != nil {
		t.Fatalf("buildSSHInvocation: %v", err)
	}
	joinedArgs := strings.Join(sshArgs, " ")
	if strings.Contains(joinedArgs, "idk_explicit_secret") {
		t.Fatalf("ProxyCommand leaked secret token in argv: %s", joinedArgs)
	}
	if !slices.Contains(extraEnv, "IDEKUBE_TOKEN=idk_explicit_secret") ||
		!slices.Contains(extraEnv, "IDEKUBE_URL=https://idekube.example.org") {
		t.Fatalf("expected IDEKUBE_TOKEN and IDEKUBE_URL in child env, got %v", extraEnv)
	}

	// Port-forward tears down established idle TCP connections promptly on ctx cancellation.
	remoteEcho, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = remoteEcho.Close() })
	go func() {
		conn, acceptErr := remoteEcho.Accept()
		if acceptErr != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		buf := make([]byte, 4)
		if _, rerr := conn.Read(buf); rerr == nil {
			_, _ = conn.Write([]byte("pong"))
		}
		// Hold connection open until closed by peer.
		_, _ = conn.Read(buf)
	}()

	localLn, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		done <- servePortForwards(
			ctx,
			env,
			"devbox",
			[]net.Listener{localLn},
			[]forwardSpec{{localAddr: localLn.Addr().String(), remoteAddr: remoteEcho.Addr().String()}},
			func(network, addr string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, network, addr)
			},
			nil,
		)
	}()

	clientConn, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", localLn.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = clientConn.Close() }()
	if _, err := clientConn.Write([]byte("ping")); err != nil {
		t.Fatal(err)
	}
	reply := make([]byte, 4)
	if _, err := clientConn.Read(reply); err != nil || string(reply) != "pong" {
		t.Fatalf("port-forward roundtrip = %q, err=%v", reply, err)
	}

	// Cancel while clientConn and remoteEcho are both still open and idle.
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("servePortForwards returned error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("servePortForwards hung waiting for active connection after context cancellation")
	}
}

func TestSSHStdioTunnelsAnAddressWithoutSigningIn(t *testing.T) {
	t.Parallel()
	tunnel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/ssh/" {
			http.NotFound(w, r)
			return
		}
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		conn := websocket.NetConn(r.Context(), ws, websocket.MessageBinary)
		defer func() { _ = conn.Close() }()
		_, _ = io.Copy(conn, conn)
	}))
	t.Cleanup(tunnel.Close)
	address := "ws" + strings.TrimPrefix(tunnel.URL, "http") + "/ssh/"
	noConfig := filepath.Join(t.TempDir(), "config.json")

	stdin, feed := io.Pipe()
	received, stdout := io.Pipe()
	done := make(chan error, 1)
	go func() {
		done <- run(t.Context(), []string{"--config", noConfig, "ssh", "--stdio", address}, stdin, stdout, io.Discard)
	}()
	hello := []byte("SSH-2.0-OpenSSH_9.9\r\n")
	if _, err := feed.Write(hello); err != nil {
		t.Fatal(err)
	}
	echo := make([]byte, len(hello))
	if _, err := io.ReadFull(received, echo); err != nil || !bytes.Equal(echo, hello) {
		t.Fatalf("tunnel echoed %q, err=%v", echo, err)
	}
	_ = feed.Close()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("idkctl ssh --stdio %s: %v", address, err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("idkctl ssh --stdio did not end with its stdin")
	}

	err := run(t.Context(), []string{"--config", noConfig, "ssh", address}, strings.NewReader(""), io.Discard, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "--stdio") {
		t.Fatalf("idkctl ssh %s without --stdio: %v", address, err)
	}
}
