package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

type burst1AReport struct {
	StartedAt        time.Time      `json:"started_at"`
	DurationS        float64        `json:"duration_s"`
	TargetStarts     int            `json:"target_starts"`
	Attempted        int64          `json:"attempted"`
	Admitted         int64          `json:"admitted"`
	CreatedNew       int64          `json:"created_new"`
	StartedExisting  int64          `json:"started_existing"`
	Ready            int64          `json:"ready"`
	Envoy200         int64          `json:"envoy_200"`
	AdmitErrors      int64          `json:"admit_errors"`
	ReadyErrors      int64          `json:"ready_errors"`
	EnvoyErrors      int64          `json:"envoy_errors"`
	SustainedStartsS float64        `json:"sustained_starts_per_sec"`
	ErrorRatePct     float64        `json:"error_rate_pct"`
	APIAdmit         latencySummary `json:"api_admit_latency"`
	E2EReady         latencySummary `json:"e2e_ready_latency"`
	EnvoyReady       latencySummary `json:"envoy_ready_latency"`
	EnvoyHTTP        latencySummary `json:"envoy_http_latency"`
	SampleErrors     []string       `json:"sample_errors,omitempty"`
	Pass             bool           `json:"pass"`
}

func runBurst1A(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("burst-1a", flag.ExitOnError)
	cfg := bindCommonFlags(fs)
	total := fs.Int("total", 2000, "Total workspace starts to fire")
	duration := fs.Duration("duration", 5*time.Minute, "Target burst duration")
	spikeStart := fs.Duration("spike-start", 60*time.Second, "Offset into burst where 12/s spike begins")
	spikeDur := fs.Duration("spike-duration", 60*time.Second, "Duration of peak spike")
	spikeRate := fs.Float64("spike-rate", 12.0, "Starts/sec during spike window")
	createRatio := fs.Float64("create-ratio", 0.20, "Fraction of starts that create+start a brand-new workspace")
	concurrency := fs.Int("concurrency", 128, "Maximum concurrent in-flight start+poll workflows")
	pollTimeout := fs.Duration("poll-timeout", 180*time.Second, "Max wait for workspace to reach phase=running")
	verifyEnvoy := fs.Bool("verify-envoy", true, "Verify Envoy gateway HTTP 200 for every started workspace")
	strict := fs.Bool("strict", true, "Return non-zero exit code if SLOs are breached")
	_ = fs.Parse(args)

	state, err := loadSeedState(cfg.stateFile)
	if err != nil {
		return err
	}
	outDir, err := cfg.ensureOutDir("burst-1a")
	if err != nil {
		return err
	}

	api := newAPIClient(cfg, 30*time.Second)

	// Compute deterministic launch timestamps over `duration` with a spike window
	schedule := buildBurstSchedule(*total, *duration, *spikeStart, *spikeDur, *spikeRate)
	fmt.Printf("[burst-1a] Firing %d starts over %s (spike %.1f/s at +%s for %s, %.0f%% create+start, concurrency=%d)...\n",
		*total, *duration, *spikeRate, *spikeStart, *spikeDur, *createRatio*100, *concurrency)

	var (
		attempted, admitted, createdNew, startedExisting atomic.Int64
		readyCnt, envoy200Cnt                            atomic.Int64
		admitErrs, readyErrs, envoyErrs                  atomic.Int64
		admitLat, e2eLat, envoyReadyLat, envoyHTTPLat    latencyRecorder
		errMu                                            sync.Mutex
		sampleErrors                                     []string
	)
	recordErr := func(msg string) {
		errMu.Lock()
		if len(sampleErrors) < 25 {
			sampleErrors = append(sampleErrors, msg)
		}
		errMu.Unlock()
	}

	// Ensure we only pick distinct course workspaces for the existing-start slice
	existingIdx := atomic.Int64{}
	sem := make(chan struct{}, *concurrency)
	var wg sync.WaitGroup
	tStart := time.Now()

	// Progress reporter every 15s
	progDone := make(chan struct{})
	go func() {
		tk := time.NewTicker(15 * time.Second)
		defer tk.Stop()
		for {
			select {
			case <-progDone:
				return
			case <-ctx.Done():
				return
			case <-tk.C:
				el := time.Since(tStart).Seconds()
				fmt.Printf("[burst-1a +%3.0fs] attempted=%d admitted=%d ready=%d envoy200=%d errs(admit=%d,ready=%d,envoy=%d) rate=%.2f/s\n",
					el, attempted.Load(), admitted.Load(), readyCnt.Load(), envoy200Cnt.Load(),
					admitErrs.Load(), readyErrs.Load(), envoyErrs.Load(), float64(readyCnt.Load())/maxFloat(el, 1))
			}
		}
	}()

	createEvery := 0
	if *createRatio > 0 {
		createEvery = int(1.0 / *createRatio)
		if createEvery < 1 {
			createEvery = 1
		}
	}

	for i, offset := range schedule {
		if ctx.Err() != nil {
			break
		}
		if wait := time.Until(tStart.Add(offset)); wait > 0 {
			select {
			case <-time.After(wait):
			case <-ctx.Done():
				break
			}
		}
		sem <- struct{}{}
		wg.Add(1)
		isCreate := createEvery > 0 && (i%createEvery == 0)
		go func(idx int, doCreate bool) {
			defer wg.Done()
			defer func() { <-sem }()

			attempted.Add(1)
			xff := syntheticIP(idx)
			var wsID, tok string
			reqStart := time.Now()

			if doCreate {
				acc := state.DAUAccounts[idx%len(state.DAUAccounts)]
				tok = acc.Token
				var created struct {
					ID string `json:"id"`
				}
				startTrue := true
				code, raw, err := api.doJSON(ctx, http.MethodPost, "/v1/workspaces", map[string]any{
					"name":         fmt.Sprintf("burst1a-%05d-%s", idx, randSuffix(2)),
					"template_id":  state.DefaultTemplate,
					"team_id":      acc.CourseID,
					"worker_id":    state.WorkerID,
					"volume_class": "standard",
					"start":        startTrue,
				}, reqOpts{token: tok, xff: xff}, &created)
				admitLat.add(time.Since(reqStart))
				if err != nil || (code != http.StatusCreated && code != http.StatusOK) || created.ID == "" {
					admitErrs.Add(1)
					recordErr(fmt.Sprintf("create #%d: HTTP %d err=%v body=%s", idx, code, err, truncate(string(raw), 140)))
					return
				}
				wsID = created.ID
				createdNew.Add(1)
			} else {
				eIdx := int(existingIdx.Add(1) - 1)
				if eIdx >= len(state.CourseWorkspaces) {
					eIdx = eIdx % len(state.CourseWorkspaces)
				}
				ws := state.CourseWorkspaces[eIdx]
				wsID = ws.ID
				tok = ws.Token
				code, raw, err := api.doJSON(ctx, http.MethodPost, "/v1/workspaces/"+wsID+"/start", nil,
					reqOpts{token: tok, xff: xff}, nil)
				admitLat.add(time.Since(reqStart))
				if err != nil || (code != http.StatusOK && code != http.StatusAccepted && code != http.StatusNoContent) {
					admitErrs.Add(1)
					recordErr(fmt.Sprintf("start %s: HTTP %d err=%v body=%s", wsID, code, err, truncate(string(raw), 140)))
					return
				}
				startedExisting.Add(1)
			}
			admitted.Add(1)

			// Poll until phase == "running"
			if err := pollWorkspaceRunning(ctx, api, wsID, tok, xff, *pollTimeout); err != nil {
				readyErrs.Add(1)
				recordErr(fmt.Sprintf("ready %s: %v", wsID, err))
				return
			}
			e2eLat.add(time.Since(reqStart))
			readyCnt.Add(1)

			if !*verifyEnvoy {
				return
			}
			wsTok, err := api.workspaceToken(ctx, tok, wsID, xff)
			if err != nil {
				envoyErrs.Add(1)
				recordErr(fmt.Sprintf("ws-token %s: %v", wsID, err))
				return
			}
			// Retry Envoy briefly to absorb xDS CDS/RDS push propagation (< 15s)
			envoyDeadline := time.Now().Add(20 * time.Second)
			var lastCode int
			var lastErr error
			for time.Now().Before(envoyDeadline) {
				gwStart := time.Now()
				code, _, err := api.hitWorkspaceGateway(ctx, wsID, wsTok, "/?bytes=1024", xff)
				if err == nil && code == http.StatusOK {
					envoyHTTPLat.add(time.Since(gwStart))
					envoyReadyLat.add(time.Since(reqStart))
					envoy200Cnt.Add(1)
					return
				}
				lastCode, lastErr = code, err
				time.Sleep(500 * time.Millisecond)
			}
			envoyErrs.Add(1)
			recordErr(fmt.Sprintf("envoy %s: HTTP %d err=%v", wsID, lastCode, lastErr))
		}(i, isCreate)
	}
	wg.Wait()
	close(progDone)

	elapsed := time.Since(tStart)
	totalErrs := admitErrs.Load() + readyErrs.Load() + envoyErrs.Load()
	errPct := 0.0
	if attempted.Load() > 0 {
		errPct = float64(totalErrs) * 100.0 / float64(attempted.Load())
	}
	sustained := float64(readyCnt.Load()) / maxFloat(elapsed.Seconds(), 0.001)

	pass := errPct <= 1.0 && readyCnt.Load() >= int64(float64(*total)*0.99)
	if *total >= 500 && *duration >= 4*time.Minute && sustained < 6.0 {
		pass = false
	}

	rep := burst1AReport{
		StartedAt:        tStart.UTC(),
		DurationS:        round2(elapsed.Seconds()),
		TargetStarts:     *total,
		Attempted:        attempted.Load(),
		Admitted:         admitted.Load(),
		CreatedNew:       createdNew.Load(),
		StartedExisting:  startedExisting.Load(),
		Ready:            readyCnt.Load(),
		Envoy200:         envoy200Cnt.Load(),
		AdmitErrors:      admitErrs.Load(),
		ReadyErrors:      readyErrs.Load(),
		EnvoyErrors:      envoyErrs.Load(),
		SustainedStartsS: round2(sustained),
		ErrorRatePct:     round2(errPct),
		APIAdmit:         admitLat.summary(),
		E2EReady:         e2eLat.summary(),
		EnvoyReady:       envoyReadyLat.summary(),
		EnvoyHTTP:        envoyHTTPLat.summary(),
		SampleErrors:     sampleErrors,
		Pass:             pass,
	}
	if err := saveJSON(filepath.Join(outDir, "burst-1a-summary.json"), rep); err != nil {
		return err
	}
	raw, _ := json.MarshalIndent(rep, "", "  ")
	fmt.Println(string(raw))

	if *strict && !pass {
		return fmt.Errorf("burst-1a failed SLO: ready=%d/%d rate=%.2f/s err=%.2f%%",
			rep.Ready, rep.TargetStarts, rep.SustainedStartsS, rep.ErrorRatePct)
	}
	return nil
}

type burst1BReport struct {
	StartedAt              time.Time      `json:"started_at"`
	DurationS              float64        `json:"duration_s"`
	TargetStarts           int            `json:"target_starts"`
	Admitted               int64          `json:"admitted"`
	Ready                  int64          `json:"ready"`
	StartErrors            int64          `json:"start_errors"`
	ReadRequests           int64          `json:"read_requests"`
	ReadErrors             int64          `json:"read_errors"`
	APIAdmit               latencySummary `json:"api_admit_latency"`
	E2EReady               latencySummary `json:"e2e_ready_latency"`
	ReadLatency            latencySummary `json:"read_latency"`
	AuditRowsForClient     int64          `json:"audit_rows_for_lms_client"`
	AuditDistinctSubjects  int64          `json:"audit_distinct_subjects"`
	WSWithEndUserSubject   int64          `json:"workspaces_with_end_user_subject"`
	AnalysisDistinctSubj   int64          `json:"analysis_distinct_subjects"`
	AuditSubjectQueryOK    bool           `json:"audit_subject_query_ok"`
	TeamAuditQueryOK       bool           `json:"team_audit_query_ok"`
	PromSubjectLeaks       []string       `json:"prometheus_subject_leaks,omitempty"`
	PromUUIDLeaks          []string       `json:"prometheus_uuid_leaks,omitempty"`
	SampleErrors           []string       `json:"sample_errors,omitempty"`
	Pass                   bool           `json:"pass"`
}

func runBurst1B(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("burst-1b", flag.ExitOnError)
	cfg := bindCommonFlags(fs)
	total := fs.Int("total", 1000, "Total LMS single-service-account workspace starts")
	rate := fs.Float64("rate", 10.0, "Target starts/sec against single LMS team row")
	createRatio := fs.Float64("create-ratio", 0.20, "Fraction of LMS starts using create+start (verifying workspaces.end_user_subject)")
	readRPS := fs.Float64("read-rps", 30.0, "Concurrent per-subject read-only GET /v1/workspaces rate")
	concurrency := fs.Int("concurrency", 64, "Max concurrent in-flight LMS starts")
	pollTimeout := fs.Duration("poll-timeout", 180*time.Second, "Max wait for workspace running")
	apiserverReplicas := fs.Int("apiserver-replicas", 3, "Number of apiserver replicas on NodePorts 30900+")
	strict := fs.Bool("strict", true, "Return non-zero exit code if SLOs or privacy gates fail")
	_ = fs.Parse(args)

	if cfg.pgURL == "" || cfg.adminPass == "" || cfg.cpIP == "" {
		return fmt.Errorf("burst-1b requires --pg-url, --admin-password, and --cp-ip")
	}
	state, err := loadSeedState(cfg.stateFile)
	if err != nil {
		return err
	}
	if *total > len(state.LMSWorkspaces) {
		*total = len(state.LMSWorkspaces)
	}
	outDir, err := cfg.ensureOutDir("burst-1b")
	if err != nil {
		return err
	}

	api := newAPIClient(cfg, 30*time.Second)
	adminTok, err := api.login(ctx, cfg.adminUser, cfg.adminPass, "10.99.0.1")
	if err != nil {
		return fmt.Errorf("admin login: %w", err)
	}

	fmt.Printf("[burst-1b] Firing %d starts at %.1f/s via single LMS delegated token (%s) on team %s + %.0f req/s per-subject reads...\n",
		*total, *rate, state.LMSClientID, state.LMSTeamID, *readRPS)

	var (
		admitted, readyCnt, startErrs atomic.Int64
		readReqs, readErrs            atomic.Int64
		admitLat, e2eLat, readLat     latencyRecorder
		errMu                         sync.Mutex
		sampleErrors                  []string
	)
	recordErr := func(msg string) {
		errMu.Lock()
		if len(sampleErrors) < 25 {
			sampleErrors = append(sampleErrors, msg)
		}
		errMu.Unlock()
	}

	// Background per-subject read loop exercising read-replica routing & partitioned stickiness
	readCtx, stopReads := context.WithCancel(ctx)
	var readWG sync.WaitGroup
	if *readRPS > 0 {
		readWorkers := 8
		interval := time.Duration(float64(time.Second) * float64(readWorkers) / *readRPS)
		for w := 0; w < readWorkers; w++ {
			readWG.Add(1)
			go func(wid int) {
				defer readWG.Done()
				tk := time.NewTicker(interval)
				defer tk.Stop()
				n := wid
				for {
					select {
					case <-readCtx.Done():
						return
					case <-tk.C:
						subj := fmt.Sprintf("lms-student-%04d", n%*total)
						n += readWorkers
						t0 := time.Now()
						code, _, err := api.doJSON(readCtx, http.MethodGet,
							"/v1/workspaces?team_id="+state.LMSTeamID+"&limit=20", nil,
							reqOpts{token: state.LMSToken, xff: "10.99.250.10", subject: subj, group: "cs101-spring"}, nil)
						readReqs.Add(1)
						if err != nil || code != http.StatusOK {
							if readCtx.Err() == nil {
								readErrs.Add(1)
							}
						} else {
							readLat.add(time.Since(t0))
						}
					}
				}
			}(w)
		}
	}

	tStart := time.Now()
	sem := make(chan struct{}, *concurrency)
	var wg sync.WaitGroup
	interval := time.Duration(float64(time.Second) / maxFloat(*rate, 0.1))

	createEvery := 0
	if *createRatio > 0 {
		createEvery = int(1.0 / *createRatio)
		if createEvery < 1 {
			createEvery = 1
		}
	}

	for i := 0; i < *total; i++ {
		if ctx.Err() != nil {
			break
		}
		target := tStart.Add(time.Duration(i) * interval)
		if wait := time.Until(target); wait > 0 {
			select {
			case <-time.After(wait):
			case <-ctx.Done():
				break
			}
		}
		sem <- struct{}{}
		wg.Add(1)
		doCreate := createEvery > 0 && (i%createEvery == 0)
		go func(idx int, createNew bool) {
			defer wg.Done()
			defer func() { <-sem }()
			subj := fmt.Sprintf("lms-student-%04d", idx)
			group := fmt.Sprintf("cs101-sec-%02d", idx%10)
			opts := reqOpts{
				token:   state.LMSToken,
				xff:     "10.99.250.10",
				subject: subj,
				group:   group,
			}
			reqStart := time.Now()
			var wsID string
			if createNew {
				var created struct {
					ID string `json:"id"`
				}
				startTrue := true
				code, raw, err := api.doJSON(ctx, http.MethodPost, "/v1/workspaces", map[string]any{
					"name":         fmt.Sprintf("lms-burst-%04d-%s", idx, randSuffix(2)),
					"template_id":  state.DefaultTemplate,
					"team_id":      state.LMSTeamID,
					"worker_id":    state.WorkerID,
					"volume_class": "standard",
					"start":        startTrue,
				}, opts, &created)
				admitLat.add(time.Since(reqStart))
				if err != nil || (code != http.StatusCreated && code != http.StatusOK) || created.ID == "" {
					startErrs.Add(1)
					recordErr(fmt.Sprintf("lms create #%d (%s): HTTP %d err=%v body=%s", idx, subj, code, err, truncate(string(raw), 140)))
					return
				}
				wsID = created.ID
			} else {
				ws := state.LMSWorkspaces[idx]
				wsID = ws.ID
				code, raw, err := api.doJSON(ctx, http.MethodPost, "/v1/workspaces/"+wsID+"/start", nil, opts, nil)
				admitLat.add(time.Since(reqStart))
				if err != nil || (code != http.StatusOK && code != http.StatusAccepted && code != http.StatusNoContent) {
					startErrs.Add(1)
					recordErr(fmt.Sprintf("lms start %s (%s): HTTP %d err=%v body=%s", wsID, subj, code, err, truncate(string(raw), 140)))
					return
				}
			}
			admitted.Add(1)
			if err := pollWorkspaceRunning(ctx, api, wsID, state.LMSToken, "10.99.250.10", *pollTimeout); err != nil {
				startErrs.Add(1)
				recordErr(fmt.Sprintf("lms ready %s: %v", wsID, err))
				return
			}
			e2eLat.add(time.Since(reqStart))
			readyCnt.Add(1)
		}(i, doCreate)
	}
	wg.Wait()
	stopReads()
	readWG.Wait()
	elapsed := time.Since(tStart)

	// Give analysis stream consumer 3s to flush buffered events
	time.Sleep(3 * time.Second)

	// Verify PostgreSQL audit_logs, workspaces.end_user_subject, and analysis_events
	pool, err := pgxpool.New(ctx, cfg.pgURL)
	if err != nil {
		return fmt.Errorf("connecting postgres: %w", err)
	}
	defer pool.Close()

	var auditRows, auditDistinct, wsSubjectCnt, analysisDistinct int64
	_ = pool.QueryRow(ctx, `
		SELECT count(*), count(DISTINCT end_user_subject)
		FROM audit_logs
		WHERE actor_client_id = $1 AND end_user_subject LIKE 'lms-student-%'`, state.LMSClientID).
		Scan(&auditRows, &auditDistinct)
	_ = pool.QueryRow(ctx, `
		SELECT count(*) FROM workspaces
		WHERE team_id = $1::uuid AND coalesce(end_user_subject, '') LIKE 'lms-student-%'`, state.LMSTeamID).
		Scan(&wsSubjectCnt)
	_ = pool.QueryRow(ctx, `
		SELECT count(DISTINCT subject) FROM analysis_events
		WHERE subject LIKE 'lms-student-%'`).
		Scan(&analysisDistinct)

	// Verify indexed audit query API endpoints from Wave 1 (ws-api #43)
	var auditResp struct {
		Items []any `json:"items"`
	}
	c1, _, e1 := api.doJSON(ctx, http.MethodGet,
		fmt.Sprintf("/v1/audit?team_id=%s&subject=lms-student-0000&limit=10", state.LMSTeamID),
		nil, reqOpts{token: adminTok, xff: "10.99.0.1"}, &auditResp)
	auditQueryOK := e1 == nil && c1 == http.StatusOK && len(auditResp.Items) > 0

	var teamAuditResp struct {
		Items []any `json:"items"`
	}
	c2, _, e2 := api.doJSON(ctx, http.MethodGet,
		fmt.Sprintf("/v1/teams/%s/audit?limit=10", state.LMSTeamID),
		nil, reqOpts{token: state.LMSToken, xff: "10.99.250.10"}, &teamAuditResp)
	teamAuditOK := e2 == nil && c2 == http.StatusOK && len(teamAuditResp.Items) > 0

	// Scrape all apiserver ops ports and assert ZERO delegated subject or UUID leak in Prometheus
	subjLeaks, uuidLeaks := scanApiserverMetricsForLeaks(ctx, cfg.cpIP, *apiserverReplicas)

	pass := startErrs.Load() <= int64(*total/50) &&
		auditDistinct >= int64(float64(admitted.Load())*0.95) &&
		auditQueryOK && teamAuditOK &&
		len(subjLeaks) == 0 && len(uuidLeaks) == 0

	rep := burst1BReport{
		StartedAt:             tStart.UTC(),
		DurationS:             round2(elapsed.Seconds()),
		TargetStarts:          *total,
		Admitted:              admitted.Load(),
		Ready:                 readyCnt.Load(),
		StartErrors:           startErrs.Load(),
		ReadRequests:          readReqs.Load(),
		ReadErrors:            readErrs.Load(),
		APIAdmit:              admitLat.summary(),
		E2EReady:              e2eLat.summary(),
		ReadLatency:           readLat.summary(),
		AuditRowsForClient:    auditRows,
		AuditDistinctSubjects: auditDistinct,
		WSWithEndUserSubject:  wsSubjectCnt,
		AnalysisDistinctSubj:  analysisDistinct,
		AuditSubjectQueryOK:   auditQueryOK,
		TeamAuditQueryOK:      teamAuditOK,
		PromSubjectLeaks:      subjLeaks,
		PromUUIDLeaks:         uuidLeaks,
		SampleErrors:          sampleErrors,
		Pass:                  pass,
	}
	if err := saveJSON(filepath.Join(outDir, "burst-1b-summary.json"), rep); err != nil {
		return err
	}
	raw, _ := json.MarshalIndent(rep, "", "  ")
	fmt.Println(string(raw))

	if *strict && !pass {
		return fmt.Errorf("burst-1b failed gate: admitted=%d ready=%d errs=%d auditDistinct=%d subjLeaks=%d uuidLeaks=%d",
			rep.Admitted, rep.Ready, rep.StartErrors, rep.AuditDistinctSubjects, len(rep.PromSubjectLeaks), len(rep.PromUUIDLeaks))
	}
	return nil
}

func buildBurstSchedule(total int, duration, spikeStart, spikeDur time.Duration, spikeRate float64) []time.Duration {
	if total <= 0 {
		return nil
	}
	out := make([]time.Duration, 0, total)
	if duration <= 0 {
		for i := 0; i < total; i++ {
			out = append(out, 0)
		}
		return out
	}
	if spikeStart < 0 || spikeStart >= duration || spikeDur <= 0 || spikeRate <= 0 {
		step := duration / time.Duration(total)
		for i := 0; i < total; i++ {
			out = append(out, time.Duration(i)*step)
		}
		return out
	}
	if spikeStart+spikeDur > duration {
		spikeDur = duration - spikeStart
	}
	spikeCount := int(spikeRate * spikeDur.Seconds())
	if spikeCount > total {
		spikeCount = total
	}
	baseCount := total - spikeCount
	baseDur := duration - spikeDur
	preCount := 0
	if baseDur > 0 {
		preCount = int(float64(baseCount) * (spikeStart.Seconds() / baseDur.Seconds()))
	}
	postCount := baseCount - preCount

	if preCount > 0 {
		step := spikeStart / time.Duration(preCount)
		for i := 0; i < preCount; i++ {
			out = append(out, time.Duration(i)*step)
		}
	}
	if spikeCount > 0 {
		step := spikeDur / time.Duration(spikeCount)
		for i := 0; i < spikeCount; i++ {
			out = append(out, spikeStart+time.Duration(i)*step)
		}
	}
	postStart := spikeStart + spikeDur
	postDur := duration - postStart
	if postCount > 0 {
		step := postDur / time.Duration(postCount)
		for i := 0; i < postCount; i++ {
			out = append(out, postStart+time.Duration(i)*step)
		}
	}
	return out
}

func pollWorkspaceRunning(ctx context.Context, api *apiClient, wsID, token, xff string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	delay := 1 * time.Second
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var ws struct {
			Phase         string `json:"phase"`
			StatusCode    string `json:"status_code"`
			StatusMessage string `json:"status_message"`
		}
		code, _, err := api.doJSON(ctx, http.MethodGet, "/v1/workspaces/"+wsID, nil,
			reqOpts{token: token, xff: xff}, &ws)
		if err == nil && code == http.StatusOK {
			switch ws.Phase {
			case "running":
				return nil
			case "failed":
				return fmt.Errorf("phase=failed (%s: %s)", ws.StatusCode, ws.StatusMessage)
			}
		}
		select {
		case <-time.After(delay):
		case <-ctx.Done():
			return ctx.Err()
		}
		if delay < 2*time.Second {
			delay += 250 * time.Millisecond
		}
	}
	return fmt.Errorf("timed out after %s waiting for phase=running", timeout)
}

var (
	reUUID         = regexp.MustCompile(`[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}`)
	reSeededID     = regexp.MustCompile(`\b(ltc|ltl|ltvc|ltvl|ltvh)[0-9]{6}\b`)
	reDelegatedSub = regexp.MustCompile(`lms-student-[0-9]+`)
	reEmailLeak    = regexp.MustCompile(`@loadtest\.local`)
	reScannerLeak  = regexp.MustCompile(`(wp-login|phpMyAdmin|\.env\.|bogus/)`)
)

func scanApiserverMetricsForLeaks(ctx context.Context, cpIP string, replicas int) (subjLeaks []string, uuidLeaks []string) {
	hc := &http.Client{Timeout: 10 * time.Second}
	for i := 0; i < replicas; i++ {
		u := fmt.Sprintf("http://%s:%d/metrics", cpIP, 30900+i)
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		req.Header.Set("Accept", "application/openmetrics-text; version=1.0.0; charset=utf-8")
		resp, err := hc.Do(req)
		if err != nil {
			continue
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		for _, line := range strings.Split(string(body), "\n") {
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			// Strip OpenMetrics exemplar suffix (` # {trace_id=...} ...`) before scanning metric labels
			samplePart := line
			if idx := strings.Index(line, " # "); idx >= 0 {
				samplePart = line[:idx]
			}
			if reDelegatedSub.MatchString(samplePart) && len(subjLeaks) < 10 {
				subjLeaks = append(subjLeaks, fmt.Sprintf("apiserver-%d: %s", i, truncate(samplePart, 160)))
			}
			if reUUID.MatchString(samplePart) && len(uuidLeaks) < 10 {
				uuidLeaks = append(uuidLeaks, fmt.Sprintf("apiserver-%d: %s", i, truncate(samplePart, 160)))
			}
		}
	}
	return subjLeaks, uuidLeaks
}

func maxFloat(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}

func round2(v float64) float64 {
	return float64(int64(v*100+0.5)) / 100
}
