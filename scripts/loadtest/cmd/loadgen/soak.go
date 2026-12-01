package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"
)

type soakReport struct {
	StartedAt                 time.Time        `json:"started_at"`
	RampDurationS             float64          `json:"ramp_duration_s"`
	SoakDurationS             float64          `json:"soak_duration_s"`
	TargetRunning             int              `json:"target_running"`
	DBRunningAtStart          int64            `json:"db_running_at_soak_start"`
	K8sReadyPodsAtStart       int              `json:"k8s_ready_pods_at_soak_start"`
	DBRunningAtEnd            int64            `json:"db_running_at_soak_end"`
	DBReadyVolumesAtEnd       int64            `json:"db_ready_volumes_at_soak_end"`
	K8sPVCListDelta           float64          `json:"k8s_pvc_list_delta"`
	APIRequests               int64            `json:"api_requests"`
	APIErrors                 int64            `json:"api_errors"`
	APILatency                latencySummary   `json:"api_latency"`
	EnvoyRequests             int64            `json:"envoy_requests"`
	EnvoyErrors               int64            `json:"envoy_errors"`
	EnvoyBytesReceived        int64            `json:"envoy_bytes_received"`
	EnvoyLatency              latencySummary   `json:"envoy_latency"`
	ScannerRequests           int64            `json:"scanner_requests"`
	Scanner404Count           int64            `json:"scanner_404_count"`
	ChurnCycles               int64            `json:"churn_cycles"`
	ChurnErrors               int64            `json:"churn_errors"`
	UnmatchedMetricDelta      float64          `json:"unmatched_metric_delta"`
	MaxApiserverSeries        float64          `json:"max_apiserver_series"`
	PGWorkspacesUpdPerSec     float64          `json:"pg_workspaces_updates_per_sec"`
	PGTableUpdatesDelta       map[string]int64 `json:"pg_table_updates_delta"`
	OrphanOpenUsageSessions   int64            `json:"orphan_open_usage_sessions"`
	TrafficMetersNonZeroRows  int64            `json:"traffic_meters_non_zero_rows"`
	Pass                      bool             `json:"pass"`
}

func runSoak(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("soak", flag.ExitOnError)
	cfg := bindCommonFlags(fs)
	targetRunning := fs.Int("target-running", 5000, "Target concurrent running workspaces")
	rampRate := fs.Float64("ramp-rate", 18.0, "Starts/sec during ramp-up to target-running")
	rampConc := fs.Int("ramp-concurrency", 128, "Max concurrent starts during ramp-up")
	rampTimeout := fs.Duration("ramp-timeout", 15*time.Minute, "Max wait for target-running convergence")
	duration := fs.Duration("duration", 30*time.Minute, "Steady-state soak duration")
	apiRPS := fs.Float64("api-rps", 60.0, "2000-DAU mixed API read rate (req/s)")
	envoyRPS := fs.Float64("envoy-rps", 250.0, "2000-DAU Envoy workspace HTTP traffic rate (req/s)")
	scannerRPS := fs.Float64("scanner-rps", 50.0, "Bogus 404 path scanner flood rate (req/s)")
	churnBatch := fs.Int("churn-batch", 40, "Workspaces stopped & restarted each churn cycle")
	churnInterval := fs.Duration("churn-interval", 2*time.Minute, "Interval between stop/start churn cycles")
	skipRamp := fs.Bool("skip-ramp", false, "Skip ramping up to target-running (use currently running workspaces)")
	strict := fs.Bool("strict", true, "Return non-zero exit code on SLO breach")
	_ = fs.Parse(args)

	if cfg.pgURL == "" || cfg.cpIP == "" || cfg.workerIP == "" || cfg.obsIP == "" {
		return fmt.Errorf("soak requires --pg-url, --cp-ip, --worker-ip, and --obs-ip")
	}
	state, err := loadSeedState(cfg.stateFile)
	if err != nil {
		return err
	}
	outDir, err := cfg.ensureOutDir("soak")
	if err != nil {
		return err
	}

	pool, err := pgxpool.New(ctx, cfg.pgURL)
	if err != nil {
		return fmt.Errorf("connecting postgres: %w", err)
	}
	defer pool.Close()

	k8sCfg, err := clientcmd.BuildConfigFromFlags("", cfg.workerKubeconfig)
	if err != nil {
		return fmt.Errorf("loading worker kubeconfig: %w", err)
	}
	k8sCfg.QPS = 200
	k8sCfg.Burst = 400
	k8s, err := kubernetes.NewForConfig(k8sCfg)
	if err != nil {
		return err
	}

	api := newAPIClient(cfg, 30*time.Second)
	prom := newPromClient(cfg.obsIP)

	// Build unified workspace lookup (course + LMS)
	allWS := make([]seededWorkspace, 0, len(state.CourseWorkspaces)+len(state.LMSWorkspaces))
	allWS = append(allWS, state.CourseWorkspaces...)
	allWS = append(allWS, state.LMSWorkspaces...)
	wsByID := make(map[string]seededWorkspace, len(allWS))
	for _, w := range allWS {
		wsByID[w.ID] = w
	}

	// Phase 1: Ramp up to targetRunning concurrent running workspaces
	rampStart := time.Now()
	if !*skipRamp {
		var runningNow int64
		_ = pool.QueryRow(ctx, "SELECT count(*) FROM workspaces WHERE desired = 'running' AND deleted_at IS NULL").Scan(&runningNow)
		need := *targetRunning - int(runningNow)
		if need > 0 {
			fmt.Printf("[soak] Ramping from %d to %d running workspaces (starting %d at %.1f/s)...\n",
				runningNow, *targetRunning, need, *rampRate)
			rows, err := pool.Query(ctx, `
				SELECT id FROM workspaces
				WHERE desired = 'stopped' AND deleted_at IS NULL AND id LIKE 'lt%'
				ORDER BY id LIMIT $1`, need)
			if err != nil {
				return fmt.Errorf("querying stopped workspaces: %w", err)
			}
			var toStart []seededWorkspace
			for rows.Next() {
				var id string
				if rows.Scan(&id) == nil {
					if sw, ok := wsByID[id]; ok {
						toStart = append(toStart, sw)
					}
				}
			}
			rows.Close()

			sem := make(chan struct{}, *rampConc)
			var wg sync.WaitGroup
			var started, errs atomic.Int64
			step := time.Duration(float64(time.Second) / maxFloat(*rampRate, 1))
			for i, sw := range toStart {
				if ctx.Err() != nil {
					break
				}
				if wait := time.Until(rampStart.Add(time.Duration(i) * step)); wait > 0 {
					select {
					case <-time.After(wait):
					case <-ctx.Done():
						break
					}
				}
				sem <- struct{}{}
				wg.Add(1)
				go func(idx int, w seededWorkspace) {
					defer wg.Done()
					defer func() { <-sem }()
					opts := reqOpts{token: w.Token, xff: syntheticIP(idx)}
					if w.Course == -1 {
						opts.subject = fmt.Sprintf("lms-student-%04d", idx%2000)
						opts.group = "cs101-spring"
					}
					code, _, err := api.doJSON(ctx, http.MethodPost, "/v1/workspaces/"+w.ID+"/start", nil, opts, nil)
					if err != nil || (code != http.StatusOK && code != http.StatusAccepted && code != http.StatusNoContent) {
						errs.Add(1)
						return
					}
					c := started.Add(1)
					if c%500 == 0 {
						fmt.Printf("  ramp submitted %d/%d starts (errs=%d)...\n", c, len(toStart), errs.Load())
					}
				}(i, sw)
			}
			wg.Wait()
			fmt.Printf("[soak] Ramp submissions complete (%d submitted, %d errs). Waiting for convergence...\n",
				started.Load(), errs.Load())
		}

		// Wait until at least 98% of targetRunning are phase='running' in PostgreSQL
		deadline := time.Now().Add(*rampTimeout)
		minReady := int64(float64(*targetRunning) * 0.98)
		for time.Now().Before(deadline) {
			var rCnt int64
			_ = pool.QueryRow(ctx, "SELECT count(*) FROM workspaces WHERE phase = 'running' AND deleted_at IS NULL").Scan(&rCnt)
			if rCnt >= minReady {
				fmt.Printf("[soak] Converged: %d workspaces running (target=%d)\n", rCnt, *targetRunning)
				break
			}
			fmt.Printf("  converging: %d/%d running...\n", rCnt, *targetRunning)
			select {
			case <-time.After(5 * time.Second):
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}
	rampDur := time.Since(rampStart)

	// Inventory running workspaces & pre-mint gateway tokens for up to 2,000 active DAU workspaces
	type activeWS struct {
		ws  seededWorkspace
		tok atomic.Value // stores string
	}
	var runningIDs []string
	rows, err := pool.Query(ctx, "SELECT id FROM workspaces WHERE phase = 'running' AND deleted_at IS NULL AND id LIKE 'lt%' ORDER BY id")
	if err != nil {
		return err
	}
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			runningIDs = append(runningIDs, id)
		}
	}
	rows.Close()

	dbRunningStart := int64(len(runningIDs))
	k8sReadyStart := countReadyWorkspacePods(ctx, k8s, cfg.workspacesNS)
	fmt.Printf("[soak] Pre-minting gateway tokens for up to 2000 active workspaces (DB running=%d, K8s ready pods=%d)...\n",
		dbRunningStart, k8sReadyStart)

	poolSize := min(2000, len(runningIDs))
	activePool := make([]*activeWS, 0, poolSize)
	var poolMu sync.Mutex
	mintSem := make(chan struct{}, 64)
	var mintWG sync.WaitGroup
	for i := 0; i < poolSize; i++ {
		sw, ok := wsByID[runningIDs[i]]
		if !ok {
			continue
		}
		mintSem <- struct{}{}
		mintWG.Add(1)
		go func(idx int, w seededWorkspace) {
			defer mintWG.Done()
			defer func() { <-mintSem }()
			wt, err := api.workspaceToken(ctx, w.Token, w.ID, syntheticIP(idx))
			if err == nil && wt != "" {
				aw := &activeWS{ws: w}
				aw.tok.Store(wt)
				poolMu.Lock()
				activePool = append(activePool, aw)
				poolMu.Unlock()
			}
		}(i, sw)
	}
	mintWG.Wait()
	fmt.Printf("[soak] Active DAU gateway pool ready: %d workspaces.\n", len(activePool))

	// Snapshot baselines before steady-state soak
	pgBase := snapshotPGUpdates(ctx, pool)
	unmatchedBase, _, _ := prom.scalar(ctx, `sum(idekube_http_requests_total{route="__unmatched__"})`)
	pvcListBase, _, _ := prom.scalar(ctx, `sum(apiserver_request_total{verb="LIST",resource="persistentvolumeclaims"})`)

	soakStart := time.Now()
	soakCtx, cancelSoak := context.WithTimeout(ctx, *duration)
	defer cancelSoak()

	var (
		apiReqs, apiErrs              atomic.Int64
		envoyReqs, envoyErrs          atomic.Int64
		envoyBytes                    atomic.Int64
		scanReqs, scan404s            atomic.Int64
		churnCycles, churnErrs        atomic.Int64
		apiLat, envoyLat              latencyRecorder
		soakWG                        sync.WaitGroup
	)

	// Background workspace gateway token refresher (access.tokenTTL is 15m; rotate smoothly every 10m)
	if len(activePool) > 0 && *duration > 10*time.Minute {
		soakWG.Add(1)
		go func() {
			defer soakWG.Done()
			tk := time.NewTicker(10 * time.Minute)
			defer tk.Stop()
			for {
				select {
				case <-soakCtx.Done():
					return
				case <-tk.C:
					rsem := make(chan struct{}, 32)
					var rwg sync.WaitGroup
					var okCnt atomic.Int64
					for i, aw := range activePool {
						if soakCtx.Err() != nil {
							break
						}
						rsem <- struct{}{}
						rwg.Add(1)
						go func(idx int, item *activeWS) {
							defer rwg.Done()
							defer func() { <-rsem }()
							if wt, err := api.workspaceToken(soakCtx, item.ws.Token, item.ws.ID, syntheticIP(30000+idx)); err == nil && wt != "" {
								item.tok.Store(wt)
								okCnt.Add(1)
							}
						}(i, aw)
					}
					rwg.Wait()
					fmt.Printf("[soak +%3.0fs] rotated %d/%d workspace gateway tokens (15m TTL keep-fresh)\n",
						time.Since(soakStart).Seconds(), okCnt.Load(), len(activePool))
				}
			}
		}()
	}

	// Loop A: 2,000 DAU mixed API reads
	if *apiRPS > 0 && len(state.DAUAccounts) > 0 {
		workers := 16
		step := time.Duration(float64(time.Second) * float64(workers) / *apiRPS)
		for w := 0; w < workers; w++ {
			soakWG.Add(1)
			go func(wid int) {
				defer soakWG.Done()
				tk := time.NewTicker(step)
				defer tk.Stop()
				n := wid
				for {
					select {
					case <-soakCtx.Done():
						return
					case <-tk.C:
						acc := state.DAUAccounts[n%len(state.DAUAccounts)]
						var path string
						switch n % 5 {
						case 0, 1:
							path = "/v1/workspaces?limit=20"
						case 2:
							path = "/v1/users/me"
						case 3:
							path = "/v1/templates?limit=20"
						case 4:
							path = "/v1/volumes?limit=20"
						}
						n += workers
						t0 := time.Now()
						code, _, err := api.doJSON(soakCtx, http.MethodGet, path, nil,
							reqOpts{token: acc.Token, xff: syntheticIP(n)}, nil)
						if soakCtx.Err() != nil {
							return
						}
						apiReqs.Add(1)
						if err != nil || code != http.StatusOK {
							apiErrs.Add(1)
						} else {
							apiLat.add(time.Since(t0))
						}
					}
				}
			}(w)
		}
	}

	// Loop B: 2,000 DAU Envoy workspace HTTP traffic (mix of >8KiB payloads for ActivityBytes + small pings)
	if *envoyRPS > 0 && len(activePool) > 0 {
		workers := 32
		step := time.Duration(float64(time.Second) * float64(workers) / *envoyRPS)
		for w := 0; w < workers; w++ {
			soakWG.Add(1)
			go func(wid int) {
				defer soakWG.Done()
				tk := time.NewTicker(step)
				defer tk.Stop()
				n := wid
				for {
					select {
					case <-soakCtx.Done():
						return
					case <-tk.C:
						aw := activePool[n%len(activePool)]
						path := "/?bytes=256"
						if n%3 == 0 {
							// > 8192 bytes triggers Envoy ActivityBytes / traffic meters
							path = "/?bytes=10240"
						}
						n += workers
						t0 := time.Now()
						curTok, _ := aw.tok.Load().(string)
						code, nBytes, err := api.hitWorkspaceGateway(soakCtx, aw.ws.ID, curTok, path, syntheticIP(n))
						if soakCtx.Err() != nil {
							return
						}
						envoyReqs.Add(1)
						if err != nil || code != http.StatusOK {
							envoyErrs.Add(1)
						} else {
							envoyBytes.Add(int64(nBytes))
							envoyLat.add(time.Since(t0))
						}
					}
				}
			}(w)
		}
	}

	// Loop C: 50 req/s 404 scanner flood testing route="__unmatched__" cardinality protection
	if *scannerRPS > 0 {
		workers := 8
		step := time.Duration(float64(time.Second) * float64(workers) / *scannerRPS)
		for w := 0; w < workers; w++ {
			soakWG.Add(1)
			go func(wid int) {
				defer soakWG.Done()
				tk := time.NewTicker(step)
				defer tk.Stop()
				n := wid
				for {
					select {
					case <-soakCtx.Done():
						return
					case <-tk.C:
						var path string
						switch n % 4 {
						case 0:
							path = fmt.Sprintf("/v1/wp-login.php?r=%d", n)
						case 1:
							path = fmt.Sprintf("/v1/.env.%d", n)
						case 2:
							path = fmt.Sprintf("/v1/workspaces/%s/bogus/%d", detUUID("scan", n), n)
						case 3:
							path = fmt.Sprintf("/v1/phpMyAdmin/index_%d.php", n)
						}
						n += workers
						code, _, err := api.doJSON(soakCtx, http.MethodGet, path, nil,
							reqOpts{xff: syntheticIP(50000 + n)}, nil)
						if soakCtx.Err() != nil {
							return
						}
						scanReqs.Add(1)
						if err == nil && code == http.StatusNotFound {
							scan404s.Add(1)
						}
					}
				}
			}(w)
		}
	}

	// Loop D: Periodic stop/start churn exercising usage_sessions open/close lifecycle
	if *churnBatch > 0 && *churnInterval > 0 && len(runningIDs) > *churnBatch {
		soakWG.Add(1)
		go func() {
			defer soakWG.Done()
			tk := time.NewTicker(*churnInterval)
			defer tk.Stop()
			cursor := poolSize // churn workspaces outside the Envoy DAU token pool if available
			if cursor+*churnBatch > len(runningIDs) {
				cursor = 0
			}
			for {
				select {
				case <-soakCtx.Done():
					return
				case <-tk.C:
					batch := make([]seededWorkspace, 0, *churnBatch)
					for i := 0; i < *churnBatch; i++ {
						id := runningIDs[(cursor+i)%len(runningIDs)]
						if sw, ok := wsByID[id]; ok {
							batch = append(batch, sw)
						}
					}
					cursor = (cursor + *churnBatch) % len(runningIDs)
					for i, w := range batch {
						if soakCtx.Err() != nil {
							return
						}
						code, _, err := api.doJSON(soakCtx, http.MethodPost, "/v1/workspaces/"+w.ID+"/stop", nil,
							reqOpts{token: w.Token, xff: syntheticIP(i)}, nil)
						if err != nil || (code != http.StatusOK && code != http.StatusAccepted && code != http.StatusNoContent) {
							churnErrs.Add(1)
						}
					}
					select {
					case <-time.After(15 * time.Second):
					case <-soakCtx.Done():
						return
					}
					for i, w := range batch {
						if soakCtx.Err() != nil {
							return
						}
						code, _, err := api.doJSON(soakCtx, http.MethodPost, "/v1/workspaces/"+w.ID+"/start", nil,
							reqOpts{token: w.Token, xff: syntheticIP(i)}, nil)
						if err != nil || (code != http.StatusOK && code != http.StatusAccepted && code != http.StatusNoContent) {
							churnErrs.Add(1)
						}
					}
					churnCycles.Add(1)
				}
			}
		}()
	}

	// Periodic 60s progress logger
	progDone := make(chan struct{})
	go func() {
		tk := time.NewTicker(60 * time.Second)
		defer tk.Stop()
		for {
			select {
			case <-progDone:
				return
			case <-soakCtx.Done():
				return
			case <-tk.C:
				var rCnt int64
				_ = pool.QueryRow(ctx, "SELECT count(*) FROM workspaces WHERE phase = 'running' AND deleted_at IS NULL").Scan(&rCnt)
				fmt.Printf("[soak +%3.0fs] running=%d api=%d(err=%d,p95=%.1fms) envoy=%d(err=%d,p95=%.1fms) scan404=%d churn=%d\n",
					time.Since(soakStart).Seconds(), rCnt,
					apiReqs.Load(), apiErrs.Load(), apiLat.summary().P95MS,
					envoyReqs.Load(), envoyErrs.Load(), envoyLat.summary().P95MS,
					scan404s.Load(), churnCycles.Load())
			}
		}
	}()

	soakWG.Wait()
	close(progDone)
	soakDur := time.Since(soakStart)

	// Allow final churn stop/starts and usage session hooks 10s to settle
	time.Sleep(10 * time.Second)

	// End-of-soak checks
	pgEnd := snapshotPGUpdates(ctx, pool)
	pgDelta := map[string]int64{}
	for k, v := range pgEnd {
		pgDelta[k] = v - pgBase[k]
	}
	wsUpdPerSec := float64(pgDelta["workspaces"]) / maxFloat(soakDur.Seconds(), 1)

	var dbRunningEnd, dbReadyVolsEnd, orphanSessions, trafficRows int64
	_ = pool.QueryRow(ctx, "SELECT count(*) FROM workspaces WHERE phase = 'running' AND deleted_at IS NULL").Scan(&dbRunningEnd)
	_ = pool.QueryRow(ctx, "SELECT count(*) FROM volumes WHERE phase = 'ready' AND deleted_at IS NULL").Scan(&dbReadyVolsEnd)
	_ = pool.QueryRow(ctx, `
		SELECT count(*)
		FROM workspace_usage_sessions s
		JOIN workspaces w ON w.id = s.workspace_id
		WHERE s.stopped_at IS NULL AND (w.phase IN ('stopped', 'failed') OR w.deleted_at IS NOT NULL)`).
		Scan(&orphanSessions)
	_ = pool.QueryRow(ctx, `
		SELECT count(*) FROM workspace_traffic_meters
		WHERE rx_bytes_total > 0 OR tx_bytes_total > 0`).
		Scan(&trafficRows)

	pvcListEnd, _, _ := prom.scalar(ctx, `sum(apiserver_request_total{verb="LIST",resource="persistentvolumeclaims"})`)
	pvcListDelta := round2(pvcListEnd - pvcListBase)
	unmatchedEnd, _, _ := prom.scalar(ctx, `sum(idekube_http_requests_total{route="__unmatched__"})`)
	maxSeries, _, _ := prom.scalar(ctx, `max(scrape_samples_scraped{job="idekube-apiserver"})`)

	apiErrPct := 0.0
	if apiReqs.Load() > 0 {
		apiErrPct = float64(apiErrs.Load()) * 100.0 / float64(apiReqs.Load())
	}
	envoyErrPct := 0.0
	if envoyReqs.Load() > 0 {
		envoyErrPct = float64(envoyErrs.Load()) * 100.0 / float64(envoyReqs.Load())
	}

	pass := apiErrPct <= 1.0 &&
		envoyErrPct <= 1.0 &&
		orphanSessions == 0 &&
		pvcListDelta == 0 &&
		(maxSeries == 0 || maxSeries <= 10000)

	rep := soakReport{
		StartedAt:                soakStart.UTC(),
		RampDurationS:            round2(rampDur.Seconds()),
		SoakDurationS:            round2(soakDur.Seconds()),
		TargetRunning:            *targetRunning,
		DBRunningAtStart:         dbRunningStart,
		K8sReadyPodsAtStart:      k8sReadyStart,
		DBRunningAtEnd:           dbRunningEnd,
		DBReadyVolumesAtEnd:      dbReadyVolsEnd,
		K8sPVCListDelta:          pvcListDelta,
		APIRequests:              apiReqs.Load(),
		APIErrors:                apiErrs.Load(),
		APILatency:               apiLat.summary(),
		EnvoyRequests:            envoyReqs.Load(),
		EnvoyErrors:              envoyErrs.Load(),
		EnvoyBytesReceived:       envoyBytes.Load(),
		EnvoyLatency:             envoyLat.summary(),
		ScannerRequests:          scanReqs.Load(),
		Scanner404Count:          scan404s.Load(),
		ChurnCycles:              churnCycles.Load(),
		ChurnErrors:              churnErrs.Load(),
		UnmatchedMetricDelta:     round2(unmatchedEnd - unmatchedBase),
		MaxApiserverSeries:       maxSeries,
		PGWorkspacesUpdPerSec:    round2(wsUpdPerSec),
		PGTableUpdatesDelta:      pgDelta,
		OrphanOpenUsageSessions:  orphanSessions,
		TrafficMetersNonZeroRows: trafficRows,
		Pass:                     pass,
	}
	if err := saveJSON(filepath.Join(outDir, "soak-summary.json"), rep); err != nil {
		return err
	}
	raw, _ := json.MarshalIndent(rep, "", "  ")
	fmt.Println(string(raw))

	if *strict && !pass {
		return fmt.Errorf("soak failed gate: apiErr=%.2f%% envoyErr=%.2f%% orphanSessions=%d maxSeries=%.0f",
			apiErrPct, envoyErrPct, orphanSessions, maxSeries)
	}
	return nil
}

func snapshotPGUpdates(ctx context.Context, pool *pgxpool.Pool) map[string]int64 {
	res := map[string]int64{}
	rows, err := pool.Query(ctx, `
		SELECT relname, n_tup_upd
		FROM pg_stat_user_tables
		WHERE relname IN ('workspaces', 'volumes', 'workspace_usage_sessions', 'workspace_traffic_meters', 'audit_logs', 'api_tokens')`)
	if err != nil {
		return res
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		var upd int64
		if rows.Scan(&name, &upd) == nil {
			res[name] = upd
		}
	}
	return res
}

func countReadyWorkspacePods(ctx context.Context, k8s *kubernetes.Clientset, ns string) int {
	pods, err := k8s.CoreV1().Pods(ns).List(ctx, metav1.ListOptions{
		LabelSelector: "app.kubernetes.io/managed-by=idekube",
	})
	if err != nil {
		return 0
	}
	ready := 0
	for i := range pods.Items {
		for _, c := range pods.Items[i].Status.Conditions {
			if c.Type == "Ready" && c.Status == "True" {
				ready++
				break
			}
		}
	}
	return ready
}
