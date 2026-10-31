package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/idekube-project/idekube-platform/internal/config"
	"github.com/idekube-project/idekube-platform/internal/core/observability"
)

const waitLimit = 30 * time.Second

// syncBuffer collects what a process writes to stdout or stderr while the test reads it.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// records parses every log line; a line that is not a JSON object fails the test.
func (b *syncBuffer) records(t *testing.T) []map[string]any {
	t.Helper()
	var records []map[string]any
	scanner := bufio.NewScanner(strings.NewReader(b.String()))
	scanner.Buffer(nil, 1<<20)
	for scanner.Scan() {
		var record map[string]any
		if err := json.Unmarshal(scanner.Bytes(), &record); err != nil {
			t.Fatalf("log line is not JSON: %q", scanner.Text())
		}
		records = append(records, record)
	}
	return records
}

func (b *syncBuffer) hasMessage(t *testing.T, message string) bool {
	t.Helper()
	for _, record := range b.records(t) {
		if record["msg"] == message {
			return true
		}
	}
	return false
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(waitLimit)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out after %s waiting until %s", waitLimit, what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func writeKeyFile(t *testing.T) string {
	t.Helper()
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "keys")
	writeFile(t, path, "1:"+base64.StdEncoding.EncodeToString(key)+"\n")
	return path
}

// processConfig is a complete configuration on ephemeral ports with intervals short enough for tests.
func processConfig(dsn, keyFile, auditDir, level string) string {
	return fmt.Sprintf(`server:
  listen: 127.0.0.1:0
  shutdownTimeout: 5s
auth:
  trustedProxies: [127.0.0.0/8, "::1/128"]
controller:
  globalLease: {ttl: 3s, renewInterval: 100ms}
db:
  dsn: %q
  listener: {reconnectMinBackoff: 100ms, reconnectMaxBackoff: 1s, pingInterval: 1s}
  outbox: {cleanupInterval: 200ms, sampleInterval: 200ms}
  idempotency: {purgeInterval: 200ms}
observability:
  logging: {level: %s}
  metrics: {listen: 127.0.0.1:0}
  health: {checkTimeout: 2s}
  audit:
    localFile: {dir: %q}
    dispatcher: {interval: 100ms}
    sinks:
      - {name: stdout, type: stdout}
plugins:
  - name: file
    extensionPoint: crypto.keyprovider.v1
    mode: builtin
    required: true
    config: {keyFile: %q}
`, dsn, level, auditDir, keyFile)
}

type processSpec struct {
	component string
	instance  string
	roles     processRoles
	dsn       string
	keyFile   string
	// sets are --set overrides on top of processConfig.
	sets []string
}

type testProcess struct {
	t          *testing.T
	assembly   *assembly
	configFile string
	auditDir   string
	logs       *syncBuffer
	stdout     *syncBuffer
	cancel     context.CancelFunc
	done       chan error
	once       sync.Once
	runErr     error
}

// startProcess assembles the process exactly as its command does and runs it until stop or the end of the test.
func startProcess(t *testing.T, spec processSpec) *testProcess {
	t.Helper()
	dir := t.TempDir()
	p := &testProcess{
		t:          t,
		configFile: filepath.Join(dir, "idekube-platform.yaml"),
		auditDir:   filepath.Join(dir, "audit"),
		logs:       &syncBuffer{},
		stdout:     &syncBuffer{},
		done:       make(chan error, 1),
	}
	writeFile(t, p.configFile, processConfig(spec.dsn, spec.keyFile, p.auditDir, "info"))
	source := &config.Source{File: p.configFile, Sets: spec.sets, LookupEnv: func(string) (string, bool) { return "", false }, ReadFile: os.ReadFile}
	platformConfig, err := config.Load(source)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	p.cancel = cancel
	a, err := assemble(ctx, platformConfig, source, assemblyOptions{
		component: spec.component, instance: spec.instance, roles: spec.roles, stdout: p.stdout, stderr: p.logs,
	})
	if err != nil {
		cancel()
		t.Fatalf("assemble %s: %v\nlogs:\n%s", spec.component, err, p.logs.String())
	}
	p.assembly = a
	go func() { p.done <- a.run(ctx) }()
	t.Cleanup(p.stop)
	return p
}

// stop sends the equivalent of SIGTERM and waits for the graceful shutdown.
func (p *testProcess) stop() {
	p.once.Do(func() {
		p.cancel()
		select {
		case p.runErr = <-p.done:
		case <-time.After(waitLimit):
			p.t.Fatalf("process did not stop within %s\nlogs:\n%s", waitLimit, p.logs.String())
		}
		if p.runErr != nil {
			p.t.Errorf("process stopped with %v", p.runErr)
		}
	})
}

func (p *testProcess) opsURL(path string) string {
	return "http://" + p.assembly.process.OpsAddr().String() + path
}

func (p *testProcess) apiURL(path string) string {
	return "http://" + p.assembly.server.Addr().String() + path
}

func get(t *testing.T, target string) (int, string) {
	t.Helper()
	response, err := http.Get(target)
	if err != nil {
		t.Fatalf("GET %s: %v", target, err)
	}
	defer func() { _ = response.Body.Close() }()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("read %s: %v", target, err)
	}
	return response.StatusCode, string(body)
}

func (p *testProcess) waitReady() {
	p.t.Helper()
	waitFor(p.t, "/readyz answers 200", func() bool {
		code, _ := get(p.t, p.opsURL("/readyz"))
		return code == http.StatusOK
	})
}

// localAuditEvents reads every event in the process's local audit files.
func (p *testProcess) localAuditEvents(t *testing.T) []observability.AuditEvent {
	t.Helper()
	return readLocalAuditEvents(t, p.auditDir)
}

// readLocalAuditEvents reads every event in the local audit files of dir.
func readLocalAuditEvents(t *testing.T, dir string) []observability.AuditEvent {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "*.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var events []observability.AuditEvent
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range bytes.Split(bytes.TrimSpace(data), []byte("\n")) {
			if len(line) == 0 {
				continue
			}
			var ev observability.AuditEvent
			if err := json.Unmarshal(line, &ev); err != nil {
				t.Fatalf("local audit line %q: %v", line, err)
			}
			events = append(events, ev)
		}
	}
	return events
}

func queryRow(t *testing.T, dsn, sql string, args []any, dest ...any) {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer func() { _ = conn.Close(ctx) }()
	if err := conn.QueryRow(ctx, sql, args...).Scan(dest...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func execSQL(t *testing.T, dsn, sql string, args ...any) {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer func() { _ = conn.Close(ctx) }()
	if _, err := conn.Exec(ctx, sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func databaseName(t *testing.T, dsn string) string {
	t.Helper()
	parsed, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimPrefix(parsed.Path, "/")
}

func countAuditEvents(t *testing.T, dsn, action string) int {
	t.Helper()
	var n int
	queryRow(t, dsn, "SELECT count(*) FROM audit_events WHERE action = $1", []any{action}, &n)
	return n
}
