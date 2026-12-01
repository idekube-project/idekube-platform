// idekube-loadgen is the end-to-end stress-test and 5-pillar observability
// verification harness for IDEKube Platform on the PVE + KWOK testbed.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"
)

type commonConfig struct {
	apiHost          string
	wsDomain         string
	cpIP             string
	workerIP         string
	dataIP           string
	obsIP            string
	pgURL            string
	adminUser        string
	adminPass        string
	workerID         string
	workerName       string
	workerNamespace  string
	platformNS       string
	workspacesNS     string
	cpKubeconfig     string
	workerKubeconfig string
	stateFile        string
	outDir           string
	obsOutageHook    string
}

func bindCommonFlags(fs *flag.FlagSet) *commonConfig {
	c := &commonConfig{}
	fs.StringVar(&c.apiHost, "api-host", envOr("LOADTEST_API_HOST", "idekube.loadtest.local"), "Control-plane Ingress Host header")
	fs.StringVar(&c.wsDomain, "ws-domain", envOr("LOADTEST_WS_DOMAIN", "ws.loadtest.local"), "Worker workspace wildcard domain")
	fs.StringVar(&c.cpIP, "cp-ip", envOr("LOADTEST_CP_IP", ""), "IP of ik-cp")
	fs.StringVar(&c.workerIP, "worker-ip", envOr("LOADTEST_WORKER_IP", ""), "IP of ik-worker-kwok")
	fs.StringVar(&c.dataIP, "data-ip", envOr("LOADTEST_DATA_IP", ""), "IP of ik-data")
	fs.StringVar(&c.obsIP, "obs-ip", envOr("LOADTEST_OBS_IP", ""), "IP of ik-obs")
	fs.StringVar(&c.pgURL, "pg-url", envOr("LOADTEST_PG_URL", ""), "PostgreSQL connection URL")
	fs.StringVar(&c.adminUser, "admin-user", envOr("LOADTEST_ADMIN_USER", "admin"), "Platform admin username")
	fs.StringVar(&c.adminPass, "admin-password", envOr("LOADTEST_ADMIN_PASSWORD", ""), "Platform admin password")
	fs.StringVar(&c.workerID, "worker-id", envOr("LOADTEST_WORKER_ID", ""), "Enrolled KWOK worker UUID")
	fs.StringVar(&c.workerName, "worker-name", envOr("LOADTEST_WORKER_NAME", "kwok-scale"), "Enrolled KWOK worker name")
	fs.StringVar(&c.platformNS, "platform-ns", envOr("PLATFORM_NS", "idekube"), "Control-plane Kubernetes namespace")
	fs.StringVar(&c.workerNamespace, "worker-ns", envOr("WORKER_NS", "idekube-worker"), "Worker agent Kubernetes namespace")
	fs.StringVar(&c.workspacesNS, "workspaces-ns", envOr("WORKSPACES_NS", "idekube-workspaces"), "Workspaces Kubernetes namespace")
	fs.StringVar(&c.cpKubeconfig, "cp-kubeconfig", envOr("LOADTEST_CP_KUBECONFIG", "/opt/idekube-loadgen/kubeconfigs/cp.yaml"), "Path to ik-cp kubeconfig")
	fs.StringVar(&c.workerKubeconfig, "worker-kubeconfig", envOr("LOADTEST_WORKER_KUBECONFIG", "/opt/idekube-loadgen/kubeconfigs/worker.yaml"), "Path to ik-worker-kwok kubeconfig")
	fs.StringVar(&c.stateFile, "state-file", envOr("LOADTEST_STATE_FILE", "/opt/idekube-loadgen/state.json"), "Path to seed state manifest JSON")
	fs.StringVar(&c.outDir, "out-dir", envOr("LOADTEST_OUT_DIR", ""), "Directory for run artifacts (default: /opt/idekube-loadgen/runs/<timestamp>)")
	fs.StringVar(&c.obsOutageHook, "obs-outage-hook", envOr("LOADTEST_OBS_OUTAGE_HOOK", ""), "Optional shell command taking 'stop' or 'start' to toggle OTel/Loki outage during chaos-verify")
	return c
}

func (c *commonConfig) ensureOutDir(sub string) (string, error) {
	dir := c.outDir
	if dir == "" {
		dir = filepath.Join("/opt/idekube-loadgen/runs", time.Now().UTC().Format("20060102-150405")+"-"+sub)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	return dir, nil
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	var err error
	switch os.Args[1] {
	case "preflight":
		err = runPreflight(ctx, os.Args[2:])
	case "seed":
		err = runSeed(ctx, os.Args[2:])
	case "burst-1a":
		err = runBurst1A(ctx, os.Args[2:])
	case "burst-1b":
		err = runBurst1B(ctx, os.Args[2:])
	case "soak":
		err = runSoak(ctx, os.Args[2:])
	case "chaos-verify":
		err = runChaosVerify(ctx, os.Args[2:])
	case "version":
		fmt.Println("idekube-loadgen v1.0.0")
		return
	default:
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintf(os.Stderr, "Usage: idekube-loadgen <preflight|seed|burst-1a|burst-1b|soak|chaos-verify|version> [flags]\n")
}

type probeTarget struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

type probeResult struct {
	Name       string `json:"name"`
	URL        string `json:"url"`
	StatusCode int    `json:"status_code,omitempty"`
	LatencyMS  int64  `json:"latency_ms"`
	Error      string `json:"error,omitempty"`
}

func runPreflight(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("preflight", flag.ExitOnError)
	cfg := bindCommonFlags(fs)
	timeout := fs.Duration("timeout", 5*time.Second, "Per-target HTTP timeout")
	_ = fs.Parse(args)

	var targets []probeTarget
	if cfg.dataIP != "" {
		targets = append(targets,
			probeTarget{"registry", fmt.Sprintf("http://%s:5000/v2/", cfg.dataIP)},
			probeTarget{"postgres_exporter", fmt.Sprintf("http://%s:9187/metrics", cfg.dataIP)},
			probeTarget{"redis_exporter", fmt.Sprintf("http://%s:9121/metrics", cfg.dataIP)},
			probeTarget{"data_node_exporter", fmt.Sprintf("http://%s:9100/metrics", cfg.dataIP)},
		)
	}
	if cfg.cpIP != "" {
		targets = append(targets,
			probeTarget{"cp_node_exporter", fmt.Sprintf("http://%s:9100/metrics", cfg.cpIP)},
		)
	}
	if cfg.workerIP != "" {
		targets = append(targets,
			probeTarget{"kwok_sim_responder", fmt.Sprintf("http://%s:19090/healthz", cfg.workerIP)},
			probeTarget{"worker_node_exporter", fmt.Sprintf("http://%s:9100/metrics", cfg.workerIP)},
		)
	}
	if cfg.obsIP != "" {
		targets = append(targets,
			probeTarget{"prometheus", fmt.Sprintf("http://%s:9090/-/ready", cfg.obsIP)},
			probeTarget{"grafana", fmt.Sprintf("http://%s:3000/api/health", cfg.obsIP)},
			probeTarget{"tempo", fmt.Sprintf("http://%s:3200/ready", cfg.obsIP)},
			probeTarget{"loki", fmt.Sprintf("http://%s:3100/ready", cfg.obsIP)},
			probeTarget{"otel_collector_metrics", fmt.Sprintf("http://%s:8888/metrics", cfg.obsIP)},
		)
	}

	client := &http.Client{Timeout: *timeout}
	results := make([]probeResult, 0, len(targets))
	failed := 0
	for _, t := range targets {
		start := time.Now()
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, t.URL, nil)
		resp, err := client.Do(req)
		res := probeResult{Name: t.Name, URL: t.URL, LatencyMS: time.Since(start).Milliseconds()}
		if err != nil {
			res.Error = err.Error()
			failed++
		} else {
			res.StatusCode = resp.StatusCode
			_ = resp.Body.Close()
			if resp.StatusCode < 200 || resp.StatusCode >= 300 {
				res.Error = fmt.Sprintf("unexpected status %d", resp.StatusCode)
				failed++
			}
		}
		results = append(results, res)
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(results)
	if failed > 0 {
		return fmt.Errorf("%d preflight target(s) failed", failed)
	}
	return nil
}
