// Package ops serves the isolated internal observability and operations HTTP
// plane (probes, /metrics, /internal/v1/telemetry/summary, and opt-in
// /debug/pprof/*) without business middleware, rate limiting, or access logs.
package ops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/pprof"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"golang.org/x/sync/singleflight"

	"github.com/idekube-project/idekube-platform/backend/core/logging"
	"github.com/idekube-project/idekube-platform/backend/core/metrics"
	"github.com/idekube-project/idekube-platform/backend/core/safe"
)

const (
	defaultDepsCacheTTL    = 5 * time.Second
	defaultDepsTimeout     = time.Second
	defaultReadinessLimit  = time.Second
	defaultSummaryCacheTTL = 5 * time.Second
	defaultSummaryTimeout  = 2 * time.Second
)

// DependencyCheck probes one external dependency (e.g. postgres_primary,
// postgres_read, valkey, object_store, workers).
type DependencyCheck struct {
	Name  string
	Check func(ctx context.Context) error
}

// DependencyStatus is the result of probing one dependency.
type DependencyStatus struct {
	Status    string `json:"status"`
	LatencyMs int64  `json:"latency_ms"`
	Error     string `json:"error,omitempty"`
}

// DependenciesResponse is the JSON body served by GET /healthz/dependencies.
type DependenciesResponse struct {
	Status       string                      `json:"status"`
	CheckedAt    time.Time                   `json:"checked_at"`
	AgeMs        int64                       `json:"age_ms"`
	Dependencies map[string]DependencyStatus `json:"dependencies"`
}

// DefaultSummary is returned by GET /internal/v1/telemetry/summary when no
// custom domain summary callback is registered (Lite/Netdata mode).
type DefaultSummary struct {
	Status        string    `json:"status"`
	Started       bool      `json:"started"`
	Ready         bool      `json:"ready"`
	UptimeSeconds int64     `json:"uptime_seconds"`
	Goroutines    int       `json:"go_goroutines"`
	GeneratedAt   time.Time `json:"generated_at"`
}

// Options configures the internal ops HTTP server.
type Options struct {
	Addr            string
	Metrics         http.Handler
	Gatherer        prometheus.Gatherer
	Readiness       func(ctx context.Context) error
	Dependencies    []DependencyCheck
	Summary         func(ctx context.Context) (any, error)
	PprofEnabled    bool
	DepsCacheTTL    time.Duration
	DepsTimeout     time.Duration
	SummaryCacheTTL time.Duration
	SummaryTimeout  time.Duration
}

type depsSnapshot struct {
	resp DependenciesResponse
	ok   bool
	at   time.Time
}

type summarySnapshot struct {
	payload []byte
	at      time.Time
}

// LifecycleState is the explicit operational lifecycle of a replica's ops plane.
type LifecycleState int32

const (
	StateStarting LifecycleState = iota
	StateStarted
	StateReady
	StateDraining
	StateStopped
)

// Server serves the isolated internal operations HTTP plane.
type Server struct {
	addr            string
	mux             *http.ServeMux
	httpSrv         *http.Server
	log             *slog.Logger
	bootedAt        time.Time
	now             func() time.Time
	depsCacheTTL    time.Duration
	depsTimeout     time.Duration
	summaryCacheTTL time.Duration
	summaryTimeout  time.Duration

	lifecycle atomic.Int32

	mu           sync.RWMutex
	metrics      http.Handler
	readiness    func(ctx context.Context) error
	dependencies []DependencyCheck
	summary      func(ctx context.Context) (any, error)
	listenerAddr string
	serveDone    chan struct{}
	serveErr     error

	depsSnap    atomic.Pointer[depsSnapshot]
	depsGroup   singleflight.Group
	sumSnap     atomic.Pointer[summarySnapshot]
	sumGroup    singleflight.Group
	startedOnce sync.Once
}

// New constructs an isolated internal ops HTTP server.
func New(opts Options) *Server {
	depsCacheTTL := opts.DepsCacheTTL
	if depsCacheTTL <= 0 {
		depsCacheTTL = defaultDepsCacheTTL
	}
	depsTimeout := opts.DepsTimeout
	if depsTimeout <= 0 {
		depsTimeout = defaultDepsTimeout
	}
	summaryCacheTTL := opts.SummaryCacheTTL
	if summaryCacheTTL <= 0 {
		summaryCacheTTL = defaultSummaryCacheTTL
	}
	summaryTimeout := opts.SummaryTimeout
	if summaryTimeout <= 0 {
		summaryTimeout = defaultSummaryTimeout
	}

	metricsHandler := opts.Metrics
	if metricsHandler == nil && opts.Gatherer != nil {
		metricsHandler = metrics.OpenMetricsHandler(opts.Gatherer)
	}

	s := &Server{
		addr:            opts.Addr,
		mux:             http.NewServeMux(),
		log:             logging.For("ops"),
		bootedAt:        time.Now().UTC(),
		now:             func() time.Time { return time.Now().UTC() },
		depsCacheTTL:    depsCacheTTL,
		depsTimeout:     depsTimeout,
		summaryCacheTTL: summaryCacheTTL,
		summaryTimeout:  summaryTimeout,
		metrics:         metricsHandler,
		readiness:       opts.Readiness,
		dependencies:    append([]DependencyCheck(nil), opts.Dependencies...),
		summary:         opts.Summary,
	}

	s.mux.HandleFunc("GET /metrics", s.handleMetrics)
	s.mux.HandleFunc("GET /healthz/liveness", s.handleLiveness)
	s.mux.HandleFunc("GET /healthz/startup", s.handleStartup)
	s.mux.HandleFunc("GET /healthz/readiness", s.handleReadiness)
	s.mux.HandleFunc("GET /healthz/dependencies", s.handleDependencies)
	s.mux.HandleFunc("GET /internal/v1/telemetry/summary", s.handleSummary)

	if opts.PprofEnabled {
		s.mux.HandleFunc("GET /debug/pprof/", pprof.Index)
		s.mux.HandleFunc("GET /debug/pprof/cmdline", pprof.Cmdline)
		s.mux.HandleFunc("GET /debug/pprof/profile", pprof.Profile)
		s.mux.HandleFunc("GET /debug/pprof/symbol", pprof.Symbol)
		s.mux.HandleFunc("GET /debug/pprof/trace", pprof.Trace)
	}

	s.httpSrv = &http.Server{
		Addr:              opts.Addr,
		Handler:           s.mux,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		// Allow 30s CPU profile captures when pprof is enabled; all probe and
		// summary handlers enforce their own 1s-2s context deadlines.
		WriteTimeout:   60 * time.Second,
		IdleTimeout:    60 * time.Second,
		MaxHeaderBytes: 16 << 10,
	}
	return s
}

// Handler returns the ops ServeMux directly (useful for httptest).
func (s *Server) Handler() http.Handler { return s.mux }

// State returns the current explicit lifecycle state of the server.
func (s *Server) State() LifecycleState { return LifecycleState(s.lifecycle.Load()) }

// MarkStarted transitions StateStarting -> StateStarted, flipping /healthz/startup from 503 to 200.
func (s *Server) MarkStarted() {
	s.lifecycle.CompareAndSwap(int32(StateStarting), int32(StateStarted))
}

// Started reports whether the server has passed initial startup.
func (s *Server) Started() bool { return s.State() >= StateStarted }

// SetReady transitions between StateStarted/StateDraining and StateReady.
// Calling SetReady(true) before MarkStarted() is ignored so a server cannot be
// ready before startup completes; calling SetReady(false) moves StateReady -> StateDraining.
func (s *Server) SetReady(ready bool) {
	for {
		cur := s.State()
		var next LifecycleState
		if ready {
			if cur != StateStarted && cur != StateDraining {
				return
			}
			next = StateReady
		} else {
			if cur != StateReady {
				return
			}
			next = StateDraining
		}
		if s.lifecycle.CompareAndSwap(int32(cur), int32(next)) {
			return
		}
	}
}

// Ready reports whether the server is in StateReady.
func (s *Server) Ready() bool { return s.State() == StateReady }

// SetMetrics replaces the /metrics handler (e.g. during app assembly).
func (s *Server) SetMetrics(h http.Handler) {
	s.mu.Lock()
	s.metrics = h
	s.mu.Unlock()
}

// SetReadiness replaces the readiness probe callback.
func (s *Server) SetReadiness(fn func(ctx context.Context) error) {
	s.mu.Lock()
	s.readiness = fn
	s.mu.Unlock()
}

// SetDependencies replaces the dependency checks probed by /healthz/dependencies.
func (s *Server) SetDependencies(checks ...DependencyCheck) {
	s.mu.Lock()
	s.dependencies = append([]DependencyCheck(nil), checks...)
	s.mu.Unlock()
	s.depsSnap.Store(nil)
}

// SetSummary replaces the /internal/v1/telemetry/summary callback.
func (s *Server) SetSummary(fn func(ctx context.Context) (any, error)) {
	s.mu.Lock()
	s.summary = fn
	s.mu.Unlock()
	s.sumSnap.Store(nil)
}

// Addr returns the bound listener address after Start (or configured Addr before Start).
func (s *Server) Addr() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.listenerAddr != "" {
		return s.listenerAddr
	}
	return s.addr
}

// Start binds the TCP listener synchronously and begins serving in a background
// goroutine. Call Shutdown to stop gracefully.
func (s *Server) Start(ctx context.Context) error {
	var bindErr error
	s.startedOnce.Do(func() {
		var lc net.ListenConfig
		ln, err := lc.Listen(ctx, "tcp", s.addr)
		if err != nil {
			bindErr = err
			return
		}
		done := make(chan struct{})
		s.mu.Lock()
		s.listenerAddr = ln.Addr().String()
		s.serveDone = done
		s.mu.Unlock()
		go func() {
			defer close(done)
			if err := s.httpSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
				s.mu.Lock()
				s.serveErr = err
				s.mu.Unlock()
				s.log.Error("ops server stopped unexpectedly", "addr", ln.Addr().String(), "error", err)
			}
		}()
		s.log.Info("ops server listening", "address", ln.Addr().String())
	})
	return bindErr
}

// Shutdown marks the server draining and gracefully stops the HTTP listener.
func (s *Server) Shutdown(ctx context.Context) error {
	for {
		cur := s.State()
		if cur == StateStopped {
			break
		}
		if cur == StateDraining || s.lifecycle.CompareAndSwap(int32(cur), int32(StateDraining)) {
			break
		}
	}
	err := s.httpSrv.Shutdown(ctx)
	s.mu.RLock()
	done := s.serveDone
	s.mu.RUnlock()
	if done != nil {
		<-done
	}
	s.lifecycle.Store(int32(StateStopped))
	if err != nil {
		return err
	}
	s.mu.RLock()
	serveErr := s.serveErr
	s.mu.RUnlock()
	return serveErr
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	s.mu.RLock()
	h := s.metrics
	s.mu.RUnlock()
	if h == nil {
		http.NotFound(w, r)
		return
	}
	h.ServeHTTP(w, r)
}

// handleLiveness checks only process liveness: never touches DB, Valkey, K8s,
// or OTel so transient dependency issues cannot trigger CrashLoopBackOff.
func (s *Server) handleLiveness(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleStartup(w http.ResponseWriter, _ *http.Request) {
	if !s.Started() {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "starting"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleReadiness(w http.ResponseWriter, r *http.Request) {
	if !s.Ready() {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "not_ready"})
		return
	}
	s.mu.RLock()
	check := s.readiness
	s.mu.RUnlock()
	if check != nil {
		ctx, cancel := context.WithTimeout(r.Context(), defaultReadinessLimit)
		defer cancel()
		if err := safe.Do("ops.readiness", func() error { return check(ctx) }); err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "not_ready", "error": err.Error()})
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleDependencies(w http.ResponseWriter, r *http.Request) {
	snap := s.dependenciesSnapshot(r.Context())
	resp := snap.resp
	resp.AgeMs = max(s.now().Sub(snap.at).Milliseconds(), 0)
	status := http.StatusOK
	if !snap.ok {
		status = http.StatusServiceUnavailable
	}
	writeJSON(w, status, resp)
}

func (s *Server) dependenciesSnapshot(ctx context.Context) *depsSnapshot {
	now := s.now()
	if snap := s.depsSnap.Load(); snap != nil && now.Sub(snap.at) < s.depsCacheTTL {
		return snap
	}
	ch := s.depsGroup.DoChan("deps", func() (any, error) {
		if snap := s.depsSnap.Load(); snap != nil && s.now().Sub(snap.at) < s.depsCacheTTL {
			return snap, nil
		}
		s.mu.RLock()
		checks := append([]DependencyCheck(nil), s.dependencies...)
		s.mu.RUnlock()

		probeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.depsTimeout)
		defer cancel()

		results := make(map[string]DependencyStatus, len(checks))
		var mu sync.Mutex
		var wg sync.WaitGroup
		allOK := true
		for _, dc := range checks {
			if dc.Name == "" || dc.Check == nil {
				continue
			}
			wg.Go(func() {
				start := s.now()
				err := safe.Do("ops.dep."+dc.Name, func() error { return dc.Check(probeCtx) })
				lat := max(s.now().Sub(start).Milliseconds(), 0)
				st := DependencyStatus{Status: "ok", LatencyMs: lat}
				if err != nil {
					st.Status = "error"
					st.Error = err.Error()
				}
				mu.Lock()
				results[dc.Name] = st
				if err != nil {
					allOK = false
				}
				mu.Unlock()
			})
		}
		wg.Wait()

		checkedAt := s.now()
		overall := "ok"
		if !allOK {
			overall = "degraded"
		}
		snap := &depsSnapshot{
			resp: DependenciesResponse{
				Status:       overall,
				CheckedAt:    checkedAt,
				Dependencies: results,
			},
			ok: allOK,
			at: checkedAt,
		}
		s.depsSnap.Store(snap)
		return snap, nil
	})
	select {
	case res := <-ch:
		return res.Val.(*depsSnapshot)
	case <-ctx.Done():
		if snap := s.depsSnap.Load(); snap != nil {
			return snap
		}
		now = s.now()
		return &depsSnapshot{
			resp: DependenciesResponse{
				Status:       "degraded",
				CheckedAt:    now,
				Dependencies: map[string]DependencyStatus{"probe": {Status: "error", Error: ctx.Err().Error()}},
			},
			ok: false,
			at: now,
		}
	}
}

func (s *Server) handleSummary(w http.ResponseWriter, r *http.Request) {
	s.mu.RLock()
	fn := s.summary
	s.mu.RUnlock()
	if fn == nil {
		now := s.now()
		writeJSON(w, http.StatusOK, DefaultSummary{
			Status:        "ok",
			Started:       s.Started(),
			Ready:         s.Ready(),
			UptimeSeconds: max(int64(now.Sub(s.bootedAt).Seconds()), 0),
			Goroutines:    runtime.NumGoroutine(),
			GeneratedAt:   now,
		})
		return
	}

	now := s.now()
	if snap := s.sumSnap.Load(); snap != nil && now.Sub(snap.at) < s.summaryCacheTTL {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(snap.payload)
		return
	}

	ch := s.sumGroup.DoChan("summary", func() (any, error) {
		if snap := s.sumSnap.Load(); snap != nil && s.now().Sub(snap.at) < s.summaryCacheTTL {
			return snap, nil
		}
		sctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), s.summaryTimeout)
		defer cancel()
		var val any
		err := safe.Do("ops.summary", func() error {
			var innerErr error
			val, innerErr = fn(sctx)
			return innerErr
		})
		if err != nil {
			return nil, err
		}
		raw, err := json.Marshal(val)
		if err != nil {
			return nil, fmt.Errorf("marshal telemetry summary: %w", err)
		}
		snap := &summarySnapshot{payload: append(raw, '\n'), at: s.now()}
		s.sumSnap.Store(snap)
		return snap, nil
	})

	select {
	case res := <-ch:
		if res.Err != nil {
			if stale := s.sumSnap.Load(); stale != nil {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write(stale.payload)
				return
			}
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "error", "error": res.Err.Error()})
			return
		}
		snap := res.Val.(*summarySnapshot)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(snap.payload)
	case <-r.Context().Done():
		if stale := s.sumSnap.Load(); stale != nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(stale.payload)
			return
		}
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "error", "error": r.Context().Err().Error()})
	}
}
