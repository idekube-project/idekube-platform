package devcluster

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"testing"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
)

const (
	// APIPort and OpsPort are the named ports of the platform's Services and containers.
	APIPort = "api"
	OpsPort = "ops"
	// APIPathPrefix is where the platform serves its Connect API.
	APIPathPrefix = "/api"

	componentLabel = "app.kubernetes.io/component"
	dsnEnv         = "IDEKUBE_DB_DSN"
	postgresPort   = "5432"
)

// Cluster is a connection to the dev cluster for one test. Forwards to Services are shared by everything the test
// and its subtests do and stop when the test ends.
type Cluster struct {
	config   Config
	kubectl  string
	cacheDir string
	owner    testing.TB
	http     *http.Client
	h2c      *http.Client

	mu       sync.Mutex
	shared   map[string]*portForward
	forwards []*portForward
}

// Pod is a pod selected by a Service.
type Pod struct {
	Name      string
	Component string
	Ready     bool
	Restarts  int
	dsnSecret *secretKeyRef
}

type secretKeyRef struct {
	Name string `json:"name"`
	Key  string `json:"key"`
}

// AgentRelease is an idekube-agent Helm release: one per Shard, in the Shard's namespace.
type AgentRelease struct {
	Name      string
	Namespace string
	Values    map[string]any
}

// Connect skips the test unless the end-to-end gate is set, and fails it when the dev cluster is not reachable through
// the configured kubeconfig and context. When the test fails, the pod logs and cluster state are collected.
func Connect(t testing.TB) *Cluster {
	t.Helper()
	config, enabled, err := ConfigFromEnv(os.LookupEnv)
	if !enabled {
		t.Skipf("devcluster: %s is not 1; run make test-e2e against a make dev-up cluster, or make e2e", GateEnv)
	}
	if err != nil {
		t.Fatal(err)
	}
	c, err := open(t, config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if t.Failed() {
			c.collectOnFailure(t)
		}
	})
	return c
}

// open checks that the kubeconfig exists and that its current context is the configured one.
func open(t testing.TB, config Config) (*Cluster, error) {
	t.Helper()
	if _, err := os.Stat(config.Kubeconfig); err != nil {
		return nil, fmt.Errorf("devcluster: %w; run make dev-up first", err)
	}
	kubectl, err := exec.LookPath(config.Kubectl)
	if err != nil {
		return nil, fmt.Errorf("devcluster: %w", err)
	}
	var protocols http.Protocols
	protocols.SetUnencryptedHTTP2(true)
	c := &Cluster{
		config:   config,
		kubectl:  kubectl,
		cacheDir: t.TempDir(),
		owner:    t,
		http:     &http.Client{Timeout: config.Timeout},
		h2c:      &http.Client{Transport: &http.Transport{Protocols: &protocols}},
		shared:   map[string]*portForward{},
	}
	current, err := c.run(t.Context(), false, "config", "current-context")
	if err != nil {
		return nil, fmt.Errorf("devcluster: read the current context of %s: %w", config.Kubeconfig, err)
	}
	if err := checkContext(config, strings.TrimSpace(string(current))); err != nil {
		return nil, err
	}
	return c, nil
}

func (c *Cluster) Config() Config {
	return c.config
}

// command builds a kubectl call that reads only the dev kubeconfig and, when scoped, targets the configured context
// and namespace. config subcommands must not be scoped, or --context would mask the kubeconfig's own current context.
func (c *Cluster) command(ctx context.Context, scoped bool, args ...string) *exec.Cmd {
	global := []string{"--kubeconfig", c.config.Kubeconfig, "--cache-dir", c.cacheDir}
	if scoped {
		global = append(global, "--context", c.config.Context, "--namespace", c.config.Namespace)
	}
	cmd := exec.CommandContext(ctx, c.kubectl, slices.Concat(global, args)...)
	cmd.Env = append(os.Environ(), "KUBECONFIG="+c.config.Kubeconfig)
	return cmd
}

func (c *Cluster) run(ctx context.Context, scoped bool, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, c.config.Timeout)
	defer cancel()
	cmd := c.command(ctx, scoped, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("kubectl %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

// Kubectl runs kubectl in the configured context and namespace and returns its standard output.
func (c *Cluster) Kubectl(t testing.TB, args ...string) []byte {
	t.Helper()
	out, err := c.run(t.Context(), true, args...)
	if err != nil {
		t.Fatalf("devcluster: %v", err)
	}
	return out
}

// PortForward forwards a local port to port (a number or a port name) of target, such as pod/<name> or
// service/<name>, until t ends, and returns the base URL http://127.0.0.1:<local port>.
func (c *Cluster) PortForward(t testing.TB, target, port string) string {
	t.Helper()
	pf, err := c.startPortForward(target, port)
	if err != nil {
		t.Fatal(err)
	}
	c.track(pf)
	t.Cleanup(pf.close)
	return pf.baseURL()
}

// sharedForward is a PortForward that lives as long as the test that called Connect.
func (c *Cluster) sharedForward(t testing.TB, target, port string) string {
	t.Helper()
	key := target + ":" + port
	c.mu.Lock()
	defer c.mu.Unlock()
	if pf := c.shared[key]; pf != nil && pf.alive() {
		return pf.baseURL()
	}
	pf, err := c.startPortForward(target, port)
	if err != nil {
		t.Fatal(err)
	}
	c.shared[key] = pf
	c.forwards = append(c.forwards, pf)
	c.owner.Cleanup(pf.close)
	return pf.baseURL()
}

func (c *Cluster) track(pf *portForward) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.forwards = append(c.forwards, pf)
}

func (c *Cluster) APIService() string {
	return c.config.Release + "-api"
}

// OpsService selects every platform process of the release.
func (c *Cluster) OpsService() string {
	return c.config.Release + "-ops"
}

// APIBaseURL reaches the Connect API Service; the API is served under /api/.
func (c *Cluster) APIBaseURL(t testing.TB) string {
	t.Helper()
	return c.sharedForward(t, "service/"+c.APIService(), APIPort)
}

// OpsBaseURL reaches /metrics, /healthz, and /readyz of one process behind the ops Service.
func (c *Cluster) OpsBaseURL(t testing.TB) string {
	t.Helper()
	return c.sharedForward(t, "service/"+c.OpsService(), OpsPort)
}

// PodOpsBaseURL reaches the ops port of one pod until t ends.
func (c *Cluster) PodOpsBaseURL(t testing.TB, pod Pod) string {
	t.Helper()
	return c.PortForward(t, "pod/"+pod.Name, OpsPort)
}

// HTTPClient is an HTTP/1.1 client whose requests time out with the harness timeout.
func (c *Cluster) HTTPClient() *http.Client {
	return c.http
}

// ConnectClient calls the platform API through its Service; wrap it in a generated service client. It speaks HTTP/2
// without TLS, so the Connect, gRPC, and gRPC-Web protocols all work.
func (c *Cluster) ConnectClient(t testing.TB, options ...connecthttp.Option) *connect.Client {
	t.Helper()
	return connect.NewClient(connecthttp.NewTransport(c.h2c, c.APIBaseURL(t)+APIPathPrefix, options...))
}

// OpsPods are the pods of every platform process.
func (c *Cluster) OpsPods(t testing.TB) []Pod {
	t.Helper()
	return c.ServicePods(t, c.OpsService())
}

// ServicePods lists the pods that service selects, leaving out pods that are shutting down.
func (c *Cluster) ServicePods(t testing.TB, service string) []Pod {
	t.Helper()
	var svc struct {
		Spec struct {
			Selector map[string]string `json:"selector"`
		} `json:"spec"`
	}
	if err := json.Unmarshal(c.Kubectl(t, "get", "service", service, "--output", "json"), &svc); err != nil {
		t.Fatalf("devcluster: decode service %s: %v", service, err)
	}
	if len(svc.Spec.Selector) == 0 {
		t.Fatalf("devcluster: service %s has no selector", service)
	}
	var selector []string
	for key, value := range svc.Spec.Selector {
		selector = append(selector, key+"="+value)
	}
	slices.Sort(selector)
	pods, err := parsePods(c.Kubectl(t, "get", "pods", "--selector", strings.Join(selector, ","), "--output", "json"))
	if err != nil {
		t.Fatalf("devcluster: %v", err)
	}
	return pods
}

func parsePods(data []byte) ([]Pod, error) {
	var list struct {
		Items []struct {
			Metadata struct {
				Name              string            `json:"name"`
				Labels            map[string]string `json:"labels"`
				DeletionTimestamp *string           `json:"deletionTimestamp"`
			} `json:"metadata"`
			Spec struct {
				Containers []struct {
					Env []struct {
						Name      string `json:"name"`
						ValueFrom *struct {
							SecretKeyRef *secretKeyRef `json:"secretKeyRef"`
						} `json:"valueFrom"`
					} `json:"env"`
				} `json:"containers"`
			} `json:"spec"`
			Status struct {
				ContainerStatuses []struct {
					Ready        bool `json:"ready"`
					RestartCount int  `json:"restartCount"`
				} `json:"containerStatuses"`
			} `json:"status"`
		} `json:"items"`
	}
	if err := json.Unmarshal(data, &list); err != nil {
		return nil, fmt.Errorf("decode pods: %w", err)
	}
	var pods []Pod
	for _, item := range list.Items {
		if item.Metadata.DeletionTimestamp != nil {
			continue
		}
		pod := Pod{Name: item.Metadata.Name, Component: item.Metadata.Labels[componentLabel], Ready: len(item.Status.ContainerStatuses) > 0}
		for _, status := range item.Status.ContainerStatuses {
			pod.Ready = pod.Ready && status.Ready
			pod.Restarts += status.RestartCount
		}
		for _, container := range item.Spec.Containers {
			for _, env := range container.Env {
				if env.Name == dsnEnv && env.ValueFrom != nil && env.ValueFrom.SecretKeyRef != nil {
					pod.dsnSecret = env.ValueFrom.SecretKeyRef
				}
			}
		}
		pods = append(pods, pod)
	}
	return pods, nil
}

// DatabaseDSN returns the DSN of the platform's database with its host replaced by a port-forward that lives as long
// as the test that called Connect. It reads the DSN from the Secret the platform pods take it from, so it carries a
// password: never log it.
func (c *Cluster) DatabaseDSN(t testing.TB) string {
	t.Helper()
	pods := c.OpsPods(t)
	i := slices.IndexFunc(pods, func(p Pod) bool { return p.dsnSecret != nil })
	if i < 0 {
		t.Fatalf("devcluster: no platform pod takes %s from a Secret", dsnEnv)
	}
	ref := pods[i].dsnSecret
	var secret struct {
		Data map[string]string `json:"data"`
	}
	if err := json.Unmarshal(c.Kubectl(t, "get", "secret", ref.Name, "--output", "json"), &secret); err != nil {
		t.Fatalf("devcluster: decode secret %s: %v", ref.Name, err)
	}
	raw, err := base64.StdEncoding.DecodeString(secret.Data[ref.Key])
	if err != nil || len(raw) == 0 {
		t.Fatalf("devcluster: secret %s has no usable key %s", ref.Name, ref.Key)
	}
	dsn, service, port, err := inClusterDSN(string(raw), c.config.Namespace)
	if err != nil {
		t.Fatalf("devcluster: the DSN in secret %s: %v", ref.Name, err)
	}
	local, err := url.Parse(c.sharedForward(t, "service/"+service, port))
	if err != nil {
		t.Fatal(err)
	}
	dsn.Host = local.Host
	return dsn.String()
}

// inClusterDSN parses a URL DSN whose host is a Service in namespace and returns it with that Service and port.
// Errors never include the DSN, which carries a password.
func inClusterDSN(raw, namespace string) (*url.URL, string, string, error) {
	dsn, err := url.Parse(raw)
	if err != nil || (dsn.Scheme != "postgres" && dsn.Scheme != "postgresql") {
		return nil, "", "", errors.New("not a postgres:// URL")
	}
	host, port := dsn.Hostname(), dsn.Port()
	if port == "" {
		port = postgresPort
	}
	service, rest, _ := strings.Cut(host, ".")
	switch rest {
	case "", namespace, namespace + ".svc", namespace + ".svc.cluster.local":
	default:
		return nil, "", "", fmt.Errorf("host %q is not a Service in namespace %s", host, namespace)
	}
	if net.ParseIP(host) != nil {
		return nil, "", "", fmt.Errorf("host %q is an address, not a Service", host)
	}
	return dsn, service, port, nil
}

// InstallAgent is where end-to-end tests get a running idekube-agent. Once the agent has a runtime it loads the agent
// image into the kind cluster, installs the idekube-agent chart as release with Helm under the dev kubeconfig and
// context, waits for the rollout, and uninstalls the release when t ends. Until then it installs nothing and skips t.
func (c *Cluster) InstallAgent(t testing.TB, release AgentRelease) {
	t.Helper()
	t.Skipf("devcluster: idekube-agent has no runtime yet; release %s in namespace %s is not installed", release.Name, release.Namespace)
}
