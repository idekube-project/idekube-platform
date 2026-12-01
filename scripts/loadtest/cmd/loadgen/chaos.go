package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"
)

type gateResult struct {
	Name   string `json:"name"`
	Pass   bool   `json:"pass"`
	Detail string `json:"detail"`
}

type targetScrapeCheck struct {
	Name       string   `json:"name"`
	URL        string   `json:"url"`
	StatusCode int      `json:"status_code"`
	LatencyMS  float64  `json:"latency_ms"`
	Series     int      `json:"series"`
	Leaks      []string `json:"leaks,omitempty"`
	Pass       bool     `json:"pass"`
}

type chaosReport struct {
	GeneratedAt     time.Time            `json:"generated_at"`
	OutDir          string               `json:"out_dir"`
	Gates           []gateResult         `json:"gates"`
	DirectScrapes   []targetScrapeCheck  `json:"direct_scrapes"`
	PromSnapshots   map[string]any       `json:"prom_snapshots"`
	ObsOutageResult map[string]any       `json:"obs_outage_result,omitempty"`
	PodKillResult   map[string]any       `json:"pod_kill_result,omitempty"`
	Artifacts       []string             `json:"artifacts"`
	AllPassed       bool                 `json:"all_passed"`
}

var reSyntheticClientIP = regexp.MustCompile(`10\.99\.[0-9]+\.[0-9]+`)

func runChaosVerify(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("chaos-verify", flag.ExitOnError)
	cfg := bindCommonFlags(fs)
	apiserverReplicas := fs.Int("apiserver-replicas", 3, "Expected idekube-apiserver replicas")
	agentReplicas := fs.Int("agent-replicas", 2, "Expected idekube-agent replicas")
	maxScrapeMS := fs.Float64("max-scrape-ms", 50.0, "Max allowed direct /metrics scrape latency in ms")
	maxSeries := fs.Int("max-series", 10000, "Max allowed metric series per target")
	listWindow := fs.String("list-window", "5m", "PromQL lookback window for k8s_zero_periodic_pvc_list (must exclude seed phase)")
	pprofSecs := fs.Int("pprof-seconds", 15, "CPU pprof capture duration in seconds (0 to skip)")
	skipObsOutage := fs.Bool("skip-obs-outage", false, "Skip OTel/Loki mid-burst outage test")
	skipPodKill := fs.Bool("skip-pod-kill", false, "Skip apiserver & leader-agent pod-kill failover test")
	strict := fs.Bool("strict", true, "Return non-zero exit code if any gate fails")
	_ = fs.Parse(args)

	if cfg.cpIP == "" || cfg.workerIP == "" || cfg.obsIP == "" {
		return fmt.Errorf("chaos-verify requires --cp-ip, --worker-ip, and --obs-ip")
	}
	outDir, err := cfg.ensureOutDir("chaos-verify")
	if err != nil {
		return err
	}
	for _, sub := range []string{"metrics", "telemetry-summary", "pprof"} {
		_ = os.MkdirAll(filepath.Join(outDir, sub), 0o755)
	}

	prom := newPromClient(cfg.obsIP)
	api := newAPIClient(cfg, 20*time.Second)
	rawHTTP := &http.Client{
		Timeout: 30 * time.Second,
		Transport: &http.Transport{
			MaxIdleConnsPerHost: 16,
			IdleConnTimeout:     60 * time.Second,
		},
	}

	var (
		gates     []gateResult
		artifacts []string
	)
	addGate := func(name string, pass bool, detail string) {
		gates = append(gates, gateResult{Name: name, Pass: pass, Detail: detail})
		tag := "PASS"
		if !pass {
			tag = "FAIL"
		}
		fmt.Printf("[%s] %s: %s\n", tag, name, detail)
	}

	// =========================================================================
	// Gate 1: Prometheus Scrape Completeness, Leader Singularity & Zero PVC LIST
	// =========================================================================
	fmt.Println("=== Gate 1: Prometheus Scrape Completeness & SLO Queries ===")
	checkPromEq := func(name, expr string, want float64) {
		v, ok, err := prom.scalar(ctx, expr)
		if err != nil {
			addGate(name, false, fmt.Sprintf("query error: %v", err))
			return
		}
		if !ok {
			addGate(name, false, fmt.Sprintf("empty series for %s", expr))
			return
		}
		addGate(name, v == want, fmt.Sprintf("got=%.2f want=%.2f (%s)", v, want, expr))
	}
	checkPromMax := func(name, expr string, ceiling float64, emptyOK bool) {
		v, ok, err := prom.scalar(ctx, expr)
		if err != nil {
			addGate(name, false, fmt.Sprintf("query error: %v", err))
			return
		}
		if !ok {
			addGate(name, emptyOK, fmt.Sprintf("empty series (emptyOK=%v) for %s", emptyOK, expr))
			return
		}
		addGate(name, v <= ceiling, fmt.Sprintf("got=%.4f limit<=%.4f (%s)", v, ceiling, expr))
	}

	checkPromEq("prom_up_apiserver", `count(up{job="idekube-apiserver"} == 1)`, float64(*apiserverReplicas))
	checkPromEq("prom_up_agent", `count(up{job="idekube-agent"} == 1)`, float64(*agentReplicas))
	checkPromEq("prom_up_envoy", `count(up{job="idekube-envoy"} == 1)`, float64(*agentReplicas))
	checkPromEq("cluster_metrics_leader_singleton", `sum(idekube_cluster_metrics_leader)`, 1)
	checkPromMax("prom_scrape_duration_lt_5s", `max(scrape_duration_seconds{job=~"idekube-.*"})`, 5.0, false)
	checkPromMax("prom_scrape_samples_cap", `max(scrape_samples_scraped{job=~"idekube-.*"})`, float64(*maxSeries), false)
	checkPromMax("k8s_zero_periodic_pvc_list",
		fmt.Sprintf(`sum(increase(apiserver_request_total{verb="LIST",resource="persistentvolumeclaims"}[%s]))`, *listWindow),
		0.0, true)
	checkPromMax("metrics_collector_not_stale", `max(idekube_metrics_collector_stale)`, 0.0, true)

	// Capture rich PromQL business/observability snapshots
	promSnapshots := map[string]any{}
	snapQueries := map[string]string{
		"storage_bytes":                 `idekube_storage_bytes`,
		"workspaces_by_activity_tier":   `idekube_workspaces_by_activity_tier`,
		"state_drift_objects":           `idekube_state_drift_objects`,
		"active_series_estimated":       `idekube_observability_active_series_estimated`,
		"cardinality_dropped_total":     `sum by (metric, reason) (idekube_observability_cardinality_dropped_total)`,
		"log_rate_limited_total":        `sum by (level, stream) (idekube_observability_log_rate_limited_total)`,
		"link_queue_depth":              `idekube_link_queue_depth`,
		"worker_ask_in_flight":          `idekube_worker_ask_in_flight`,
		"admission_rate_limited_total":  `sum by (scope, reason) (idekube_admission_rate_limited_total)`,
		"http_unmatched_total":          `sum(idekube_http_requests_total{route="__unmatched__"})`,
		"billing_meter_lag_seconds":     `idekube_billing_meter_lag_seconds`,
		"startup_phase_p95_seconds":     `histogram_quantile(0.95, sum by (le, phase) (rate(idekube_workspace_startup_phase_duration_seconds_bucket[5m])))`,
		"gateway_xds_pushes_total":      `idekube_gateway_xds_pushes_total`,
		"gateway_xds_nacks_total":       `idekube_gateway_xds_nacks_total`,
		"gateway_xds_resources":         `idekube_gateway_xds_resources`,
		"envoy_active_cx":               `envoy_http_downstream_cx_active`,
		"apiserver_scrape_samples":      `scrape_samples_scraped{job="idekube-apiserver"}`,
		"agent_scrape_samples":          `scrape_samples_scraped{job="idekube-agent"}`,
	}
	for k, q := range snapQueries {
		if samples, err := prom.query(ctx, q); err == nil {
			promSnapshots[k] = samples
		}
	}

	// =========================================================================
	// Gate 2: Direct Per-Replica /metrics, Cardinality/PII Regex, Port Isolation & Ops Probes
	// =========================================================================
	fmt.Println("=== Gate 2: Direct Per-Replica /metrics, Cardinality/PII Audit & Ops Probes ===")
	type scrapeDef struct {
		name string
		url  string
	}
	var scrapeDefs []scrapeDef
	for i := 0; i < *apiserverReplicas; i++ {
		scrapeDefs = append(scrapeDefs, scrapeDef{
			name: fmt.Sprintf("apiserver-%d", i),
			url:  fmt.Sprintf("http://%s:%d/metrics", cfg.cpIP, 30900+i),
		})
	}
	for i := 0; i < *agentReplicas; i++ {
		scrapeDefs = append(scrapeDefs, scrapeDef{
			name: fmt.Sprintf("agent-%d", i),
			url:  fmt.Sprintf("http://%s:19091/agent/%d/metrics", cfg.workerIP, i),
		})
	}

	var directScrapes []targetScrapeCheck
	allScrapesOK := true
	totalLeaks := 0
	for _, sd := range scrapeDefs {
		// Warm connection once (matching Prometheus keep-alive scraping)
		req0, _ := http.NewRequestWithContext(ctx, http.MethodGet, sd.url, nil)
		req0.Header.Set("Accept", "application/openmetrics-text; version=1.0.0; charset=utf-8")
		if r0, e0 := rawHTTP.Do(req0); e0 == nil {
			_, _ = io.Copy(io.Discard, r0.Body)
			_ = r0.Body.Close()
		}

		t0 := time.Now()
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, sd.url, nil)
		req.Header.Set("Accept", "application/openmetrics-text; version=1.0.0; charset=utf-8")
		resp, err := rawHTTP.Do(req)
		if err != nil {
			directScrapes = append(directScrapes, targetScrapeCheck{Name: sd.name, URL: sd.url, Pass: false, Leaks: []string{err.Error()}})
			allScrapesOK = false
			continue
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		latMS := round2(float64(time.Since(t0).Microseconds()) / 1000.0)

		dumpPath := filepath.Join(outDir, "metrics", sd.name+".prom")
		_ = os.WriteFile(dumpPath, body, 0o644)
		artifacts = append(artifacts, dumpPath)

		series, leaks := auditOpenMetricsBody(string(body))
		totalLeaks += len(leaks)
		// Agent scrape goes through kwok-sim-responder local proxy; allow small proxy overhead on agent while holding apiserver <= maxScrapeMS
		latLimit := *maxScrapeMS
		if strings.HasPrefix(sd.name, "agent-") {
			latLimit = *maxScrapeMS * 2
		}
		ok := resp.StatusCode == http.StatusOK && latMS <= latLimit && series <= *maxSeries && len(leaks) == 0
		if !ok {
			allScrapesOK = false
		}
		directScrapes = append(directScrapes, targetScrapeCheck{
			Name:       sd.name,
			URL:        sd.url,
			StatusCode: resp.StatusCode,
			LatencyMS:  latMS,
			Series:     series,
			Leaks:      leaks,
			Pass:       ok,
		})
	}
	addGate("direct_metrics_latency_series_pii", allScrapesOK,
		fmt.Sprintf("checked=%d targets, total_leaks=%d (max_ms=%.0f, max_series=%d)", len(directScrapes), totalLeaks, *maxScrapeMS, *maxSeries))

	// Check :8080 business port /metrics isolation:
	// 1. Public ingress GET /metrics must never expose Prometheus text (routes to frontend SPA)
	// 2. Direct apiserver-0:8080/metrics via K8s pod proxy MUST return HTTP 404
	codeIng, rawIng, errIng := api.doJSON(ctx, http.MethodGet, "/metrics", nil, reqOpts{xff: "10.99.0.99"}, nil)
	ingSafe := errIng == nil && !strings.Contains(string(rawIng), "# HELP") && !strings.Contains(string(rawIng), "idekube_")
	direct8080Code := 0
	direct8080OK := false
	if cpCfg, err := clientcmd.BuildConfigFromFlags("", cfg.cpKubeconfig); err == nil {
		if cpK8s, err := kubernetes.NewForConfig(cpCfg); err == nil {
			res := cpK8s.CoreV1().RESTClient().Get().
				Namespace(cfg.platformNS).
				Resource("pods").
				Name("idekube-apiserver-0:8080").
				SubResource("proxy").
				Suffix("metrics").
				Do(ctx)
			res.StatusCode(&direct8080Code)
			direct8080OK = direct8080Code == http.StatusNotFound
		}
	}
	addGate("business_port_8080_metrics_isolated", ingSafe && direct8080OK,
		fmt.Sprintf("ingress /metrics HTTP %d (no_prom=%v); direct apiserver-0:8080/metrics HTTP %d (want 404)",
			codeIng, ingSafe, direct8080Code))

	// Check apiserver /healthz/* and /internal/v1/telemetry/summary on all replicas
	opsPaths := []string{"/healthz/liveness", "/healthz/readiness", "/healthz/startup", "/healthz/dependencies", "/internal/v1/telemetry/summary"}
	opsOK := true
	var opsFails []string
	for i := 0; i < *apiserverReplicas; i++ {
		for _, p := range opsPaths {
			u := fmt.Sprintf("http://%s:%d%s", cfg.cpIP, 30900+i, p)
			resp, err := rawHTTP.Get(u)
			if err != nil {
				opsOK = false
				opsFails = append(opsFails, fmt.Sprintf("apiserver-%d%s: %v", i, p, err))
				continue
			}
			body, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				opsOK = false
				opsFails = append(opsFails, fmt.Sprintf("apiserver-%d%s: HTTP %d", i, p, resp.StatusCode))
			} else if p == "/internal/v1/telemetry/summary" {
				sp := filepath.Join(outDir, "telemetry-summary", fmt.Sprintf("apiserver-%d.json", i))
				_ = os.WriteFile(sp, body, 0o644)
				artifacts = append(artifacts, sp)
			}
		}
	}
	for i := 0; i < *agentReplicas; i++ {
		for _, p := range []string{"/healthz/liveness", "/healthz/readiness", "/healthz/startup", "/healthz/dependencies", "/standing"} {
			u := fmt.Sprintf("http://%s:19091/agent/%d%s", cfg.workerIP, i, p)
			resp, err := rawHTTP.Get(u)
			if err != nil {
				opsOK = false
				opsFails = append(opsFails, fmt.Sprintf("agent-%d%s: %v", i, p, err))
				continue
			}
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				opsOK = false
				opsFails = append(opsFails, fmt.Sprintf("agent-%d%s: HTTP %d", i, p, resp.StatusCode))
			}
		}
	}
	addGate("ops_healthz_and_telemetry_summary", opsOK,
		fmt.Sprintf("apiserver=%d agent=%d fails=%v", *apiserverReplicas, *agentReplicas, opsFails))

	// Connect PG if provided (used for Gate 3 audit durability & Gate 5 pg_stat_statements)
	var pool *pgxpool.Pool
	if cfg.pgURL != "" {
		pool, _ = pgxpool.New(ctx, cfg.pgURL)
		if pool != nil {
			defer pool.Close()
		}
	}
	state, _ := loadSeedState(cfg.stateFile)

	// =========================================================================
	// Gate 3: OTel & Loki Outage Mid-Burst (Zero Backfire + 100% PG Durability)
	// =========================================================================
	var obsOutageRes map[string]any
	if !*skipObsOutage && cfg.obsOutageHook != "" && state != nil && pool != nil {
		fmt.Println("=== Gate 3: OTel/Loki Outage Mid-Burst Resilience ===")
		obsOutageRes = runObsOutageGate(ctx, cfg, api, rawHTTP, pool, state, *apiserverReplicas, addGate)
	} else {
		fmt.Println("=== Gate 3: OTel/Loki Outage Skipped (set --obs-outage-hook and --pg-url to enable) ===")
	}

	// =========================================================================
	// Gate 4: Apiserver & Leader-Agent Pod-Kill Chaos Failover
	// =========================================================================
	var podKillRes map[string]any
	if !*skipPodKill && state != nil {
		fmt.Println("=== Gate 4: Apiserver & Leader-Agent Pod-Kill Failover ===")
		podKillRes = runPodKillGate(ctx, cfg, api, prom, pool, state, *apiserverReplicas, *agentReplicas, addGate)
	} else {
		fmt.Println("=== Gate 4: Pod-Kill Failover Skipped ===")
	}

	// =========================================================================
	// Gate 5: Artifacts Capture (pprof, pg_stat_statements, Tempo, Loki, report.md)
	// =========================================================================
	fmt.Println("=== Gate 5: Capturing pprof, pg_stat_statements, Tempo & Loki Artifacts ===")
	if *pprofSecs > 0 {
		pprofHTTP := &http.Client{Timeout: time.Duration(*pprofSecs+30) * time.Second}
		pprofTargets := []struct {
			file string
			url  string
		}{
			{"apiserver-0-cpu.pb.gz", fmt.Sprintf("http://%s:30900/debug/pprof/profile?seconds=%d", cfg.cpIP, *pprofSecs)},
			{"apiserver-0-heap.pb.gz", fmt.Sprintf("http://%s:30900/debug/pprof/heap", cfg.cpIP)},
			{"agent-0-cpu.pb.gz", fmt.Sprintf("http://%s:19091/agent/0/debug/pprof/profile?seconds=%d", cfg.workerIP, *pprofSecs)},
			{"agent-0-heap.pb.gz", fmt.Sprintf("http://%s:19091/agent/0/debug/pprof/heap", cfg.workerIP)},
		}
		var pwg sync.WaitGroup
		var pmu sync.Mutex
		pprofOK := 0
		for _, pt := range pprofTargets {
			pwg.Add(1)
			go func(file, url string) {
				defer pwg.Done()
				resp, err := pprofHTTP.Get(url)
				if err != nil {
					return
				}
				data, _ := io.ReadAll(resp.Body)
				_ = resp.Body.Close()
				if resp.StatusCode == http.StatusOK && len(data) > 0 {
					p := filepath.Join(outDir, "pprof", file)
					if os.WriteFile(p, data, 0o644) == nil {
						pmu.Lock()
						artifacts = append(artifacts, p)
						pprofOK++
						pmu.Unlock()
					}
				}
			}(pt.file, pt.url)
		}
		pwg.Wait()
		addGate("pprof_capture", pprofOK == len(pprofTargets), fmt.Sprintf("captured %d/%d CPU+heap profiles", pprofOK, len(pprofTargets)))
	}

	if pool != nil {
		pgStatsPath := filepath.Join(outDir, "pg-stats.json")
		pgStats := capturePGStats(ctx, pool)
		if saveJSON(pgStatsPath, pgStats) == nil {
			artifacts = append(artifacts, pgStatsPath)
		}
	}

	// Tempo trace search sample
	tempoPath := filepath.Join(outDir, "tempo-traces.json")
	if resp, err := rawHTTP.Get(fmt.Sprintf("http://%s:3200/api/search?limit=20", cfg.obsIP)); err == nil {
		data, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			_ = os.WriteFile(tempoPath, data, 0o644)
			artifacts = append(artifacts, tempoPath)
			var ts struct {
				Traces []any `json:"traces"`
			}
			_ = json.Unmarshal(data, &ts)
			addGate("tempo_traces_present", len(ts.Traces) > 0, fmt.Sprintf("found %d traces in Tempo", len(ts.Traces)))
		}
	}

	// Loki labels sample (verify bounded low-cardinality labels)
	lokiPath := filepath.Join(outDir, "loki-labels.json")
	if resp, err := rawHTTP.Get(fmt.Sprintf("http://%s:3100/loki/api/v1/labels", cfg.obsIP)); err == nil {
		data, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			_ = os.WriteFile(lokiPath, data, 0o644)
			artifacts = append(artifacts, lokiPath)
		}
	}

	allPassed := true
	for _, g := range gates {
		if !g.Pass {
			allPassed = false
			break
		}
	}

	rep := chaosReport{
		GeneratedAt:     time.Now().UTC(),
		OutDir:          outDir,
		Gates:           gates,
		DirectScrapes:   directScrapes,
		PromSnapshots:   promSnapshots,
		ObsOutageResult: obsOutageRes,
		PodKillResult:   podKillRes,
		Artifacts:       artifacts,
		AllPassed:       allPassed,
	}
	summaryPath := filepath.Join(outDir, "summary.json")
	if err := saveJSON(summaryPath, rep); err != nil {
		return err
	}
	reportPath := filepath.Join(outDir, "report.md")
	if err := os.WriteFile(reportPath, []byte(renderMarkdownReport(rep)), 0o644); err != nil {
		return err
	}
	fmt.Printf("\n[chaos-verify] Report written to %s and %s (all_passed=%v)\n", summaryPath, reportPath, allPassed)

	if *strict && !allPassed {
		return fmt.Errorf("chaos-verify failed one or more gates (see %s)", reportPath)
	}
	return nil
}

func auditOpenMetricsBody(body string) (series int, leaks []string) {
	for _, line := range strings.Split(body, "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		series++
		samplePart := line
		if idx := strings.Index(line, " # "); idx >= 0 {
			samplePart = line[:idx]
		}
		if len(leaks) >= 20 {
			continue
		}
		switch {
		case reUUID.MatchString(samplePart):
			leaks = append(leaks, "uuid: "+truncate(samplePart, 140))
		case reSeededID.MatchString(samplePart):
			leaks = append(leaks, "seeded_id: "+truncate(samplePart, 140))
		case reDelegatedSub.MatchString(samplePart):
			leaks = append(leaks, "delegated_subject: "+truncate(samplePart, 140))
		case reEmailLeak.MatchString(samplePart):
			leaks = append(leaks, "email: "+truncate(samplePart, 140))
		case reScannerLeak.MatchString(samplePart):
			leaks = append(leaks, "scanner_path: "+truncate(samplePart, 140))
		case reSyntheticClientIP.MatchString(samplePart):
			leaks = append(leaks, "client_ip: "+truncate(samplePart, 140))
		}
	}
	return series, leaks
}

func runObsOutageGate(
	ctx context.Context,
	cfg *commonConfig,
	api *apiClient,
	rawHTTP *http.Client,
	pool *pgxpool.Pool,
	state *seedState,
	apiserverReplicas int,
	addGate func(string, bool, string),
) map[string]any {
	runHook := func(action string) error {
		cmd := exec.CommandContext(ctx, "bash", "-lc", fmt.Sprintf("%s %s", cfg.obsOutageHook, action))
		out, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("hook %s failed: %v (%s)", action, err, truncate(string(out), 200))
		}
		return nil
	}

	var auditBefore int64
	_ = pool.QueryRow(ctx, "SELECT count(*) FROM audit_logs").Scan(&auditBefore)

	if err := runHook("stop"); err != nil {
		addGate("obs_outage_resilience", false, err.Error())
		return map[string]any{"error": err.Error()}
	}
	defer func() { _ = runHook("start") }()
	time.Sleep(3 * time.Second)

	// Fire mutations + API reads + 404 flood while OTel Collector & Loki are stopped
	var (
		mutOK, mut5xx, readOK, read5xx atomic.Int64
		lat                            latencyRecorder
		wg                             sync.WaitGroup
	)
	mutCount := min(30, len(state.CourseWorkspaces))
	for i := 0; i < mutCount; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			w := state.CourseWorkspaces[len(state.CourseWorkspaces)-1-idx]
			t0 := time.Now()
			// Stop/start toggle or token mint writes an audit_log row synchronously in the request tx
			code, _, err := api.doJSON(ctx, http.MethodPost, "/v1/workspaces/"+w.ID+"/stop", nil,
				reqOpts{token: w.Token, xff: syntheticIP(9000 + idx)}, nil)
			lat.add(time.Since(t0))
			if err != nil || code >= 500 {
				mut5xx.Add(1)
			} else if code >= 200 && code < 300 {
				mutOK.Add(1)
			}
		}(i)
	}
	for i := 0; i < 150; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			acc := state.DAUAccounts[idx%len(state.DAUAccounts)]
			t0 := time.Now()
			code, _, err := api.doJSON(ctx, http.MethodGet, "/v1/workspaces?limit=20", nil,
				reqOpts{token: acc.Token, xff: syntheticIP(9500 + idx)}, nil)
			lat.add(time.Since(t0))
			if err != nil || code >= 500 {
				read5xx.Add(1)
			} else if code == http.StatusOK {
				readOK.Add(1)
			}
		}(i)
	}
	for i := 0; i < 150; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, _, _ = api.doJSON(ctx, http.MethodGet, fmt.Sprintf("/wp-login.php?outage=%d", idx), nil,
				reqOpts{xff: syntheticIP(9800 + idx)}, nil)
		}(i)
	}
	wg.Wait()

	// Verify /metrics stays 200 on all apiserver replicas during collector outage
	metricsUp := 0
	for i := 0; i < apiserverReplicas; i++ {
		if r, e := rawHTTP.Get(fmt.Sprintf("http://%s:%d/metrics", cfg.cpIP, 30900+i)); e == nil {
			_, _ = io.Copy(io.Discard, r.Body)
			_ = r.Body.Close()
			if r.StatusCode == http.StatusOK {
				metricsUp++
			}
		}
	}

	var auditAfter int64
	_ = pool.QueryRow(ctx, "SELECT count(*) FROM audit_logs").Scan(&auditAfter)
	auditDelta := auditAfter - auditBefore

	ls := lat.summary()
	pass := mut5xx.Load() == 0 && read5xx.Load() == 0 &&
		metricsUp == apiserverReplicas &&
		ls.P95MS <= 1000.0 &&
		auditDelta >= mutOK.Load()
	addGate("obs_outage_zero_backfire_and_pg_durability", pass,
		fmt.Sprintf("mutOK=%d mut5xx=%d readOK=%d read5xx=%d p95=%.1fms metricsUp=%d/%d auditDelta=%d",
			mutOK.Load(), mut5xx.Load(), readOK.Load(), read5xx.Load(), ls.P95MS, metricsUp, apiserverReplicas, auditDelta))

	return map[string]any{
		"mut_ok":      mutOK.Load(),
		"mut_5xx":     mut5xx.Load(),
		"read_ok":     readOK.Load(),
		"read_5xx":    read5xx.Load(),
		"latency":     ls,
		"metrics_up":  metricsUp,
		"audit_delta": auditDelta,
		"pass":        pass,
	}
}

func runPodKillGate(
	ctx context.Context,
	cfg *commonConfig,
	api *apiClient,
	prom *promClient,
	pool *pgxpool.Pool,
	state *seedState,
	apiserverReplicas, agentReplicas int,
	addGate func(string, bool, string),
) map[string]any {
	cpCfg, err1 := clientcmd.BuildConfigFromFlags("", cfg.cpKubeconfig)
	wkCfg, err2 := clientcmd.BuildConfigFromFlags("", cfg.workerKubeconfig)
	if err1 != nil || err2 != nil {
		addGate("pod_kill_failover", false, fmt.Sprintf("kubeconfig load failed: cp=%v worker=%v", err1, err2))
		return map[string]any{"error": "kubeconfig load failed"}
	}
	cpK8s, _ := kubernetes.NewForConfig(cpCfg)
	wkK8s, _ := kubernetes.NewForConfig(wkCfg)

	// Pick one running workspace to verify continuous Envoy HTTP 200 traffic during pod kills
	var probeWS seededWorkspace
	var probeWSTok string
	if pool != nil {
		var rid string
		if pool.QueryRow(ctx, "SELECT id FROM workspaces WHERE phase = 'running' AND deleted_at IS NULL AND id LIKE 'lt%' LIMIT 1").Scan(&rid) == nil {
			for _, w := range state.CourseWorkspaces {
				if w.ID == rid {
					probeWS = w
					probeWSTok, _ = api.workspaceToken(ctx, w.Token, w.ID, "10.99.0.50")
					break
				}
			}
		}
	}

	// Background probe loop during both kills
	probeCtx, stopProbe := context.WithCancel(ctx)
	var apiOK, apiFail, envoyOK, envoyFail atomic.Int64
	var pwg sync.WaitGroup
	pwg.Add(1)
	go func() {
		defer pwg.Done()
		tk := time.NewTicker(100 * time.Millisecond)
		defer tk.Stop()
		i := 0
		for {
			select {
			case <-probeCtx.Done():
				return
			case <-tk.C:
				acc := state.DAUAccounts[i%len(state.DAUAccounts)]
				i++
				code, _, err := api.doJSON(probeCtx, http.MethodGet, "/v1/users/me", nil,
					reqOpts{token: acc.Token, xff: syntheticIP(i)}, nil)
				if probeCtx.Err() == nil {
					if err == nil && code == http.StatusOK {
						apiOK.Add(1)
					} else {
						apiFail.Add(1)
					}
				}
				if probeWSTok != "" {
					ec, _, ee := api.hitWorkspaceGateway(probeCtx, probeWS.ID, probeWSTok, "/?bytes=256", syntheticIP(i))
					if probeCtx.Err() == nil {
						if ee == nil && ec == http.StatusOK {
							envoyOK.Add(1)
						} else {
							envoyFail.Add(1)
						}
					}
				}
			}
		}
	}()

	// 1. Kill idekube-apiserver-2
	t0 := time.Now()
	victimAPI := fmt.Sprintf("idekube-apiserver-%d", apiserverReplicas-1)
	apiDelErr := cpK8s.CoreV1().Pods(cfg.platformNS).Delete(ctx, victimAPI, metav1.DeleteOptions{})
	apiRecovered := apiDelErr == nil && waitReadyDeploymentOrSTS(ctx, cpK8s, cfg.platformNS, "app.kubernetes.io/component=apiserver", apiserverReplicas, 90*time.Second)
	apiRecoveryS := round2(time.Since(t0).Seconds())

	// 2. Identify & kill leader agent pod (correlating Lease holderIdentity UUID -> Pod name via :19091 /standing)
	t1 := time.Now()
	leaderPod := findLeaderAgentPod(ctx, wkK8s, cfg.workerNamespace, cfg.workerIP)
	var agentDelErr error
	if leaderPod != "" {
		agentDelErr = wkK8s.CoreV1().Pods(cfg.workerNamespace).Delete(ctx, leaderPod, metav1.DeleteOptions{})
	} else {
		agentDelErr = fmt.Errorf("leader agent pod not found")
	}
	agentRecovered := agentDelErr == nil && waitReadyDeploymentOrSTS(ctx, wkK8s, cfg.workerNamespace, "app.kubernetes.io/component=agent", agentReplicas, 90*time.Second)
	agentRecoveryS := round2(time.Since(t1).Seconds())

	stopProbe()
	pwg.Wait()

	// Give Prometheus 20s to scrape recovered pods and verify cluster_metrics_leader == 1
	time.Sleep(20 * time.Second)
	leaderSum, _, _ := prom.scalar(ctx, `sum(idekube_cluster_metrics_leader)`)

	envoyErrPct := 0.0
	if envoyOK.Load()+envoyFail.Load() > 0 {
		envoyErrPct = float64(envoyFail.Load()) * 100.0 / float64(envoyOK.Load()+envoyFail.Load())
	}
	apiErrPct := 0.0
	if apiOK.Load()+apiFail.Load() > 0 {
		apiErrPct = float64(apiFail.Load()) * 100.0 / float64(apiOK.Load()+apiFail.Load())
	}

	pass := apiRecovered && agentRecovered && leaderSum == 1 && apiErrPct <= 5.0 && envoyErrPct <= 5.0
	addGate("pod_kill_apiserver_and_leader_agent_failover", pass,
		fmt.Sprintf("api=%s(%.1fs,recovered=%v) agent=%s(%.1fs,recovered=%v) leaderSum=%.0f apiErr=%.2f%% envoyErr=%.2f%%",
			victimAPI, apiRecoveryS, apiRecovered, leaderPod, agentRecoveryS, agentRecovered, leaderSum, apiErrPct, envoyErrPct))

	return map[string]any{
		"victim_apiserver":    victimAPI,
		"apiserver_recovery":  apiRecoveryS,
		"apiserver_recovered": apiRecovered,
		"victim_agent":        leaderPod,
		"agent_recovery":      agentRecoveryS,
		"agent_recovered":     agentRecovered,
		"leader_sum_after":    leaderSum,
		"api_ok":              apiOK.Load(),
		"api_fail":            apiFail.Load(),
		"envoy_ok":            envoyOK.Load(),
		"envoy_fail":          envoyFail.Load(),
		"pass":                pass,
	}
}

func findLeaderAgentPod(ctx context.Context, k8s *kubernetes.Clientset, ns, workerIP string) string {
	var holderID string
	if leases, err := k8s.CoordinationV1().Leases(ns).List(ctx, metav1.ListOptions{}); err == nil {
		for _, l := range leases.Items {
			if l.Spec.HolderIdentity != nil && *l.Spec.HolderIdentity != "" {
				holderID = *l.Spec.HolderIdentity
				break
			}
		}
	}
	// Agent Lease holderIdentity is its instance UUID; match it against /agents.json + /agent/{slot}/standing
	if holderID != "" && workerIP != "" {
		hc := &http.Client{Timeout: 5 * time.Second}
		if resp, err := hc.Get(fmt.Sprintf("http://%s:19091/agents.json", workerIP)); err == nil {
			var slots []struct {
				Slot int    `json:"slot"`
				Name string `json:"name"`
			}
			_ = json.NewDecoder(resp.Body).Decode(&slots)
			_ = resp.Body.Close()
			for _, sl := range slots {
				if sl.Name == holderID {
					return sl.Name
				}
				if sr, err := hc.Get(fmt.Sprintf("http://%s:19091/agent/%d/standing", workerIP, sl.Slot)); err == nil {
					var st struct {
						Instance string `json:"instance"`
					}
					_ = json.NewDecoder(sr.Body).Decode(&st)
					_ = sr.Body.Close()
					if st.Instance == holderID {
						return sl.Name
					}
				}
			}
		}
	}
	pods, err := k8s.CoreV1().Pods(ns).List(ctx, metav1.ListOptions{LabelSelector: "app.kubernetes.io/component=agent"})
	if err == nil && len(pods.Items) > 0 {
		return pods.Items[0].Name
	}
	return ""
}

func waitReadyDeploymentOrSTS(ctx context.Context, k8s *kubernetes.Clientset, ns, selector string, want int, timeout time.Duration) bool {
	// Wait briefly so termination actually begins before polling for all-Ready
	time.Sleep(4 * time.Second)
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		pods, err := k8s.CoreV1().Pods(ns).List(ctx, metav1.ListOptions{LabelSelector: selector})
		if err == nil {
			ready := 0
			terminating := 0
			for i := range pods.Items {
				if pods.Items[i].DeletionTimestamp != nil {
					terminating++
					continue
				}
				for _, c := range pods.Items[i].Status.Conditions {
					if c.Type == "Ready" && c.Status == "True" {
						ready++
						break
					}
				}
			}
			if ready == want && terminating == 0 {
				return true
			}
		}
		select {
		case <-time.After(2 * time.Second):
		case <-ctx.Done():
			return false
		}
	}
	return false
}

func capturePGStats(ctx context.Context, pool *pgxpool.Pool) map[string]any {
	out := map[string]any{}

	type stmtRow struct {
		Calls       int64   `json:"calls"`
		TotalMS     float64 `json:"total_exec_time_ms"`
		MeanMS      float64 `json:"mean_exec_time_ms"`
		Rows        int64   `json:"rows"`
		Query       string  `json:"query"`
	}
	var topStmts []stmtRow
	rows, err := pool.Query(ctx, `
		SELECT calls, round(total_exec_time::numeric, 2)::float8, round(mean_exec_time::numeric, 2)::float8, rows, left(query, 240)
		FROM pg_stat_statements
		ORDER BY total_exec_time DESC
		LIMIT 30`)
	if err == nil {
		for rows.Next() {
			var r stmtRow
			if rows.Scan(&r.Calls, &r.TotalMS, &r.MeanMS, &r.Rows, &r.Query) == nil {
				topStmts = append(topStmts, r)
			}
		}
		rows.Close()
	}
	out["top_pg_stat_statements"] = topStmts

	type tblRow struct {
		Table  string `json:"table"`
		Ins    int64  `json:"n_tup_ins"`
		Upd    int64  `json:"n_tup_upd"`
		Del    int64  `json:"n_tup_del"`
		Live   int64  `json:"n_live_tup"`
		Dead   int64  `json:"n_dead_tup"`
	}
	var tbls []tblRow
	rows2, err := pool.Query(ctx, `
		SELECT relname, n_tup_ins, n_tup_upd, n_tup_del, n_live_tup, n_dead_tup
		FROM pg_stat_user_tables
		ORDER BY n_tup_upd DESC LIMIT 20`)
	if err == nil {
		for rows2.Next() {
			var r tblRow
			if rows2.Scan(&r.Table, &r.Ins, &r.Upd, &r.Del, &r.Live, &r.Dead) == nil {
				tbls = append(tbls, r)
			}
		}
		rows2.Close()
	}
	out["table_stats"] = tbls

	var orphanSessions, openSessions, totalTraffic int64
	_ = pool.QueryRow(ctx, `
		SELECT count(*) FROM workspace_usage_sessions s
		JOIN workspaces w ON w.id = s.workspace_id
		WHERE s.stopped_at IS NULL AND (w.phase IN ('stopped','failed') OR w.deleted_at IS NOT NULL)`).Scan(&orphanSessions)
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM workspace_usage_sessions WHERE stopped_at IS NULL`).Scan(&openSessions)
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM workspace_traffic_meters WHERE rx_bytes_total > 0 OR tx_bytes_total > 0`).Scan(&totalTraffic)
	out["billing_invariants"] = map[string]int64{
		"orphan_open_usage_sessions":   orphanSessions,
		"open_usage_sessions":          openSessions,
		"non_zero_traffic_meter_rows":  totalTraffic,
	}
	return out
}

func renderMarkdownReport(rep chaosReport) string {
	var b bytes.Buffer
	status := "PASS"
	if !rep.AllPassed {
		status = "FAIL"
	}
	fmt.Fprintf(&b, "# IDEKube Scale & 5-Pillar Observability Verification Report\n\n")
	fmt.Fprintf(&b, "- **Generated At**: `%s`\n", rep.GeneratedAt.Format(time.RFC3339))
	fmt.Fprintf(&b, "- **Overall Verdict**: **%s**\n\n", status)

	fmt.Fprintf(&b, "## Gate Results\n\n| Gate | Status | Detail |\n|---|---|---|\n")
	for _, g := range rep.Gates {
		st := "PASS"
		if !g.Pass {
			st = "FAIL"
		}
		fmt.Fprintf(&b, "| `%s` | **%s** | %s |\n", g.Name, st, strings.ReplaceAll(g.Detail, "|", "\\|"))
	}

	fmt.Fprintf(&b, "\n## Direct Per-Replica `/metrics` Audit\n\n| Target | HTTP | Latency (ms) | Series | Leaks | Status |\n|---|---:|---:|---:|---:|---|\n")
	for _, d := range rep.DirectScrapes {
		st := "PASS"
		if !d.Pass {
			st = "FAIL"
		}
		fmt.Fprintf(&b, "| `%s` | %d | %.2f | %d | %d | **%s** |\n", d.Name, d.StatusCode, d.LatencyMS, d.Series, len(d.Leaks), st)
	}

	fmt.Fprintf(&b, "\n## Captured Artifacts\n\n")
	for _, a := range rep.Artifacts {
		fmt.Fprintf(&b, "- `%s`\n", filepath.Base(a))
	}
	return b.String()
}
