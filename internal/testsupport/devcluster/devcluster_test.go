package devcluster

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func lookup(env map[string]string) func(string) (string, bool) {
	return func(name string) (string, bool) { value, ok := env[name]; return value, ok }
}

func TestConfigFromEnv(t *testing.T) {
	if _, enabled, err := ConfigFromEnv(lookup(map[string]string{KubeconfigEnv: "relative"})); enabled || err != nil {
		t.Errorf("without the gate: enabled %v, error %v; want disabled without checks", enabled, err)
	}
	config, enabled, err := ConfigFromEnv(lookup(map[string]string{GateEnv: "1", KubeconfigEnv: "/dev/kind/kubeconfig"}))
	if !enabled || err != nil {
		t.Fatalf("gate set: enabled %v, error %v", enabled, err)
	}
	if config.Context != DefaultContext || config.Namespace != DefaultNamespace || config.Release != DefaultRelease || config.Timeout <= 0 {
		t.Errorf("defaults = %+v", config)
	}
	config, _, err = ConfigFromEnv(lookup(map[string]string{
		GateEnv: "1", KubeconfigEnv: "/k", ContextEnv: "kind-other", NamespaceEnv: "ns", ReleaseEnv: "rel", TimeoutEnv: "90s",
	}))
	if err != nil || config.Context != "kind-other" || config.Namespace != "ns" || config.Release != "rel" || config.Timeout != 90*time.Second {
		t.Errorf("overrides = %+v (%v)", config, err)
	}
	for name, env := range map[string]map[string]string{
		"no kubeconfig":       {GateEnv: "1"},
		"relative kubeconfig": {GateEnv: "1", KubeconfigEnv: "_output/dev/kind/kubeconfig"},
		"bad timeout":         {GateEnv: "1", KubeconfigEnv: "/k", TimeoutEnv: "soon"},
	} {
		if _, enabled, err := ConfigFromEnv(lookup(env)); !enabled || err == nil {
			t.Errorf("%s: enabled %v, error %v; want an error", name, enabled, err)
		}
	}
}

func TestConnectSkipsWithoutGate(t *testing.T) {
	t.Setenv(GateEnv, "")
	reached := false
	t.Run("e2e", func(t *testing.T) {
		Connect(t)
		reached = true
	})
	if reached {
		t.Error("Connect returned without the gate; want the test skipped")
	}
}

// fakeKubectl writes a kubectl that records each call and answers config current-context with currentContext and
// port-forward like kubectl does, then returns the config for it and the path of the call log.
func fakeKubectl(t *testing.T, currentContext string) (Config, string) {
	t.Helper()
	dir := t.TempDir()
	calls := filepath.Join(dir, "calls")
	script := `#!/bin/sh
printf 'KUBECONFIG=%s ARGS=%s\n' "$KUBECONFIG" "$*" >>"` + calls + `"
case "$*" in
  *"config current-context"*) echo "` + currentContext + `" ;;
  *port-forward*) echo "Forwarding from 127.0.0.1:43210 -> 9090"; exec sleep 60 ;;
  *) echo "unexpected call" >&2; exit 1 ;;
esac
`
	kubectl := filepath.Join(dir, "kubectl")
	if err := os.WriteFile(kubectl, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	kubeconfig := filepath.Join(dir, "kubeconfig")
	if err := os.WriteFile(kubeconfig, []byte("apiVersion: v1\nkind: Config\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return Config{
		Kubeconfig: kubeconfig, Context: DefaultContext, Namespace: DefaultNamespace, Release: DefaultRelease,
		Kubectl: kubectl, Timeout: 10 * time.Second,
	}, calls
}

// Every kubectl call names only the dev kubeconfig, and scoped calls name the configured context and namespace.
func TestKubectlUsesOnlyTheDevKubeconfig(t *testing.T) {
	t.Setenv("KUBECONFIG", filepath.Join(t.TempDir(), "users-kubeconfig"))
	config, calls := fakeKubectl(t, DefaultContext)
	c, err := open(t, config)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if got := c.PortForward(t, "service/idekube-ops", OpsPort); got != "http://127.0.0.1:43210" {
		t.Errorf("PortForward = %s", got)
	}
	data, err := os.ReadFile(calls)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 2 {
		t.Fatalf("kubectl calls = %q, want current-context and port-forward", lines)
	}
	for _, line := range lines {
		if !strings.HasPrefix(line, "KUBECONFIG="+config.Kubeconfig+" ARGS=--kubeconfig "+config.Kubeconfig+" --cache-dir ") {
			t.Errorf("kubectl call %q does not name only the dev kubeconfig", line)
		}
	}
	if strings.Contains(lines[0], "--context") {
		t.Errorf("current-context call %q names a context, which would mask the kubeconfig's own", lines[0])
	}
	if !strings.Contains(lines[1], "--context "+DefaultContext+" --namespace "+DefaultNamespace+" port-forward --address 127.0.0.1 service/idekube-ops :ops") {
		t.Errorf("port-forward call = %q", lines[1])
	}
}

func TestOpenRefusesAnotherContext(t *testing.T) {
	config, _ := fakeKubectl(t, "main-k8s")
	if _, err := open(t, config); err == nil || !strings.Contains(err.Error(), ContextEnv) {
		t.Errorf("open with current context main-k8s: %v, want a refusal naming %s", err, ContextEnv)
	}
	config.Context = "main-k8s"
	if _, err := open(t, config); err != nil {
		t.Errorf("open with %s=main-k8s set explicitly: %v", ContextEnv, err)
	}
	config, _ = fakeKubectl(t, "")
	if _, err := open(t, config); err == nil {
		t.Error("open with no current context succeeded")
	}
}

func TestParsePods(t *testing.T) {
	pods, err := parsePods([]byte(`{"items": [
	  {"metadata": {"name": "idekube-server-1", "labels": {"app.kubernetes.io/component": "server"}},
	   "spec": {"containers": [{"env": [{"name": "IDEKUBE_DB_DSN", "valueFrom": {"secretKeyRef": {"name": "idekube-db", "key": "dsn"}}}]}]},
	   "status": {"containerStatuses": [{"ready": true, "restartCount": 2}]}},
	  {"metadata": {"name": "idekube-server-0", "deletionTimestamp": "2026-10-31T00:00:00Z"}},
	  {"metadata": {"name": "idekube-controller-1", "labels": {"app.kubernetes.io/component": "controller"}},
	   "spec": {"containers": [{"env": [{"name": "OTHER", "value": "x"}]}]},
	   "status": {"containerStatuses": [{"ready": false}]}},
	  {"metadata": {"name": "pending"}}
	]}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(pods) != 3 {
		t.Fatalf("pods = %+v, want the three that are not shutting down", pods)
	}
	server, controller, pending := pods[0], pods[1], pods[2]
	if server.Name != "idekube-server-1" || server.Component != "server" || !server.Ready || server.Restarts != 2 ||
		server.dsnSecret == nil || *server.dsnSecret != (secretKeyRef{Name: "idekube-db", Key: "dsn"}) {
		t.Errorf("server pod = %+v", server)
	}
	if controller.Ready || controller.dsnSecret != nil || pending.Ready {
		t.Errorf("controller pod = %+v, pending pod = %+v; want both not ready", controller, pending)
	}
}

func TestInClusterDSN(t *testing.T) {
	for _, tc := range []struct {
		dsn, service, port string
	}{
		{"postgres://u:p@postgres.idekube-system.svc:5432/idekube?sslmode=disable", "postgres", "5432"},
		{"postgresql://u:p@db/idekube", "db", "5432"},
		{"postgres://u:p@db.idekube-system.svc.cluster.local:6432/x", "db", "6432"},
	} {
		dsn, service, port, err := inClusterDSN(tc.dsn, DefaultNamespace)
		if err != nil || service != tc.service || port != tc.port || dsn.User.String() != "u:p" {
			t.Errorf("inClusterDSN(%s) = %s %s (%v)", tc.dsn, service, port, err)
		}
	}
	for _, raw := range []string{
		"postgres://u:secret@db.other-namespace.svc:5432/x",
		"postgres://u:secret@10.0.0.7:5432/x",
		"host=db password=secret",
	} {
		if _, _, _, err := inClusterDSN(raw, DefaultNamespace); err == nil || strings.Contains(err.Error(), "secret") {
			t.Errorf("inClusterDSN(%s): error %v, want a refusal that does not leak the password", raw, err)
		}
	}
}

func TestForwardingPattern(t *testing.T) {
	for line, want := range map[string]string{
		"Forwarding from 127.0.0.1:38017 -> 9090": "38017",
		"Forwarding from [::1]:38017 -> 9090":     "",
		"Handling connection for 38017":           "",
	} {
		got := ""
		if match := forwardingPattern.FindStringSubmatch(line); match != nil {
			got = match[1]
		}
		if got != want {
			t.Errorf("%q: local port %q, want %q", line, got, want)
		}
	}
	output := &tail{limit: 2}
	output.scan(strings.NewReader("a\nb\nc\n"), nil)
	if output.String() != "b\nc" {
		t.Errorf("tail = %q, want the last two lines", output.String())
	}
}
