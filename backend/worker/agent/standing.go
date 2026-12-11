package agent

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/pprof"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
)

const (
	// How long an agent that lost its link still counts as having one: the
	// control plane restarting drops every link for a few seconds.
	linkGrace = 20 * time.Second
	// How long what the other agents said of their links is believed.
	peersFor = 2 * time.Second
	askPeers = time.Second
	// TTL cache and per-check timeout for /healthz/dependencies so operator
	// diagnostics never turn into an API-server probe storm.
	depsCacheTTL = 5 * time.Second
	depsTimeout  = time.Second
)

// DependenciesReport is served by GET /healthz/dependencies on the ops plane.
type DependenciesReport struct {
	Status       string             `json:"status"`
	CheckedAt    time.Time          `json:"checked_at"`
	AgeMs        int64              `json:"age_ms"`
	Dependencies DependenciesDetail `json:"dependencies"`
}

type DependenciesDetail struct {
	Link       LinkDependency       `json:"link"`
	Kubernetes KubernetesDependency `json:"kubernetes"`
	Gateway    GatewayDependency    `json:"gateway"`
}

type LinkDependency struct {
	Status    string `json:"status"`
	Connected bool   `json:"connected"`
	Leading   bool   `json:"leading"`
	Leaving   bool   `json:"leaving"`
}

type KubernetesDependency struct {
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
}

type GatewayDependency struct {
	Status  string `json:"status"`
	Serving bool   `json:"serving"`
}

type depsCache struct {
	mu      sync.Mutex
	group   singleflight.Group
	checked time.Time
	report  DependenciesReport
}

// Standing is what an agent tells the worker's other agents of itself.
type Standing struct {
	Instance string `json:"instance"`
	// It has a link to the control plane and is not leaving.
	Linked bool `json:"linked"`
}

// standingState is the explicit link & shutdown standing of an agent replica.
type standingState uint8

const (
	standingBooting      standingState = iota // started, has never completed a link handshake
	standingConnected                         // currently holds an active control-plane link
	standingDisconnected                      // had a link previously; lost is set
	standingLeaving                           // shutting down; never leads or serves peers
)

// standing tracks the agent's link, whether it leaves, and what its peers
// said of theirs: an agent without a link neither leads nor serves the
// gateway while another one has a link.
type standing struct {
	mu    sync.Mutex
	state standingState
	// When the link was lost; strictly non-zero only in standingDisconnected.
	lost time.Time
	// What the peers said, and when it was asked.
	peerLinked bool
	asked      time.Time
}

// linked tells whether the agent has, or had within linkGrace, a link.
func (s *standing) linked() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch s.state {
	case standingConnected:
		return true
	case standingDisconnected:
		return !s.lost.IsZero() && time.Since(s.lost) < linkGrace
	default:
		return false
	}
}

// connected tells whether the agent currently holds an active link.
func (s *standing) connected() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state == standingConnected
}

// hasLinked tells whether the agent has completed at least one successful
// control-plane handshake since it started.
func (s *standing) hasLinked() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state == standingConnected || s.state == standingDisconnected
}

func (s *standing) link(up bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state == standingLeaving {
		return
	}
	if up {
		s.state = standingConnected
		s.lost = time.Time{}
	} else if s.state == standingConnected {
		s.state = standingDisconnected
		s.lost = time.Now()
	}
}

func (s *standing) left() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state == standingLeaving
}

func (s *standing) beginLeave() {
	s.mu.Lock()
	s.state = standingLeaving
	s.lost = time.Time{}
	s.mu.Unlock()
}

// Leave has the agent leave: it no longer leads nor serves the gateway,
// and its link is sent no more commands, while it goes on answering for
// what Envoy still serves until its Run ends.
func (a *Agent) Leave() {
	a.standing.beginLeave()
	a.Log.Info("leaving")
	a.signalSidecars()
	a.tell()
}

// Standing is what the agent tells its peers.
func (a *Agent) Standing() Standing {
	return Standing{Instance: a.Instance, Linked: a.standing.connected()}
}

// StandingHandler serves Standing to the worker's other agents.
func (a *Agent) StandingHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(a.Standing())
	})
}

// clusterWatched reports whether the cluster's informers have completed their
// initial cache sync.
func (a *Agent) clusterWatched() bool {
	if a.Cluster == nil {
		return false
	}
	if w, ok := a.Cluster.(interface{ Watched() bool }); ok {
		return w.Watched()
	}
	_, err := a.Cluster.Routes()
	return err == nil
}

// Dependencies probes link, Kubernetes API, and gateway health with a 5s TTL
// cache and singleflight coalescing so repeated scrapes never turn into an
// API-server probe storm.
func (a *Agent) Dependencies(ctx context.Context) DependenciesReport {
	a.deps.mu.Lock()
	if !a.deps.checked.IsZero() && time.Since(a.deps.checked) < depsCacheTTL {
		report := a.deps.report
		report.AgeMs = time.Since(a.deps.checked).Milliseconds()
		a.deps.mu.Unlock()
		return report
	}
	a.deps.mu.Unlock()

	ch := a.deps.group.DoChan("deps", func() (any, error) {
		a.deps.mu.Lock()
		if !a.deps.checked.IsZero() && time.Since(a.deps.checked) < depsCacheTTL {
			report := a.deps.report
			report.AgeMs = time.Since(a.deps.checked).Milliseconds()
			a.deps.mu.Unlock()
			return report, nil
		}
		a.deps.mu.Unlock()

		probeCtx, cancel := context.WithTimeout(context.Background(), depsTimeout)
		defer cancel()

		linkConnected := a.Connected()
		linkDep := LinkDependency{
			Status:    "ok",
			Connected: linkConnected,
			Leading:   a.Leading(),
			Leaving:   a.standing.left(),
		}
		if !linkConnected || linkDep.Leaving {
			linkDep.Status = "down"
		}

		kubeDep := KubernetesDependency{Status: "ok"}
		if h, ok := a.Cluster.(interface{ Healthy(context.Context) error }); ok {
			if err := h.Healthy(probeCtx); err != nil {
				kubeDep.Status = "down"
				kubeDep.Error = err.Error()
			}
		} else if !a.clusterWatched() {
			kubeDep.Status = "down"
			kubeDep.Error = "cluster informers not synced"
		}

		gwDep := GatewayDependency{Status: "disabled"}
		if a.Gateway != nil {
			gwDep.Serving = a.Gateway.Serving()
			if gwDep.Serving {
				gwDep.Status = "ok"
			} else {
				gwDep.Status = "down"
			}
		}

		overall := "ok"
		if linkDep.Status != "ok" || kubeDep.Status != "ok" || gwDep.Status == "down" {
			overall = "degraded"
		}

		now := time.Now().UTC()
		report := DependenciesReport{
			Status:    overall,
			CheckedAt: now,
			AgeMs:     0,
			Dependencies: DependenciesDetail{
				Link:       linkDep,
				Kubernetes: kubeDep,
				Gateway:    gwDep,
			},
		}
		a.deps.mu.Lock()
		a.deps.checked = now
		a.deps.report = report
		a.deps.mu.Unlock()
		return report, nil
	})
	select {
	case res := <-ch:
		return res.Val.(DependenciesReport)
	case <-ctx.Done():
		return DependenciesReport{
			Status:    "degraded",
			CheckedAt: time.Now().UTC(),
		}
	}
}

func (a *Agent) registerOpsEndpoints(mux *http.ServeMux, metrics http.Handler) {
	mux.Handle("GET /standing", a.StandingHandler())
	if metrics != nil {
		mux.Handle("GET /metrics", metrics)
	}
	mux.HandleFunc("GET /healthz/liveness", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	})
	mux.HandleFunc("GET /healthz/startup", func(w http.ResponseWriter, _ *http.Request) {
		if !a.clusterWatched() {
			http.Error(w, "cluster state is still syncing", http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte("ok"))
	})
	mux.HandleFunc("GET /healthz/readiness", func(w http.ResponseWriter, _ *http.Request) {
		if err := a.Ready(); err != nil {
			http.Error(w, err.Error(), http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte("ok"))
	})
	mux.HandleFunc("GET /healthz/dependencies", func(w http.ResponseWriter, r *http.Request) {
		report := a.Dependencies(r.Context())
		w.Header().Set("Content-Type", "application/json")
		if report.Status != "ok" {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
		_ = json.NewEncoder(w).Encode(report)
	})
	if a.PprofEnabled {
		mux.HandleFunc("GET /debug/pprof/", pprof.Index)
		mux.HandleFunc("GET /debug/pprof/cmdline", pprof.Cmdline)
		mux.HandleFunc("GET /debug/pprof/profile", pprof.Profile)
		mux.HandleFunc("GET /debug/pprof/symbol", pprof.Symbol)
		mux.HandleFunc("GET /debug/pprof/trace", pprof.Trace)
	}
}

// HTTPHandlers builds the agent's HTTP handlers. When separateMetrics is true,
// /metrics, /standing, ops /healthz/* probes, and opt-in /debug/pprof/* are
// isolated onto the returned metricsHandler so workspace pods reaching the main
// listener for transfers/blobs cannot access them.
func (a *Agent) HTTPHandlers(metrics http.Handler, separateMetrics bool) (mainHandler, metricsHandler http.Handler) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, _ *http.Request) {
		if err := a.Ready(); err != nil {
			http.Error(w, err.Error(), http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte("ok"))
	})
	mux.Handle("/v1/sidecar/", a.Sidecars())
	mux.Handle("/v1/transfers/", a.Sidecars())

	if separateMetrics {
		mMux := http.NewServeMux()
		a.registerOpsEndpoints(mMux, metrics)
		return mux, mMux
	}
	a.registerOpsEndpoints(mux, metrics)
	return mux, nil
}

// hasLinkedPeer tells whether another agent of the worker currently holds a
// control-plane link, cached briefly so rapid readiness scrapes do not storm peers.
func (a *Agent) hasLinkedPeer() bool {
	a.standing.mu.Lock()
	if time.Since(a.standing.asked) < peersFor {
		defer a.standing.mu.Unlock()
		return a.standing.peerLinked
	}
	a.standing.mu.Unlock()
	linked := a.peersLinked()
	a.standing.mu.Lock()
	defer a.standing.mu.Unlock()
	a.standing.peerLinked, a.standing.asked = linked, time.Now()
	return linked
}

// stranded tells whether the agent has had no link for linkGrace while
// another agent of the worker has one, which may serve and lead instead.
func (a *Agent) stranded() bool {
	if a.standing.linked() {
		return false
	}
	return a.hasLinkedPeer()
}

// eligible tells whether the agent may lead: not while it leaves, nor while
// it is stranded. When no agent has a link, e.g. while the control plane is
// down, one leads all the same: sidecars and gangs need no link.
func (a *Agent) eligible() bool {
	return !a.standing.left() && !a.stranded()
}

// peersLinked asks the worker's other agents whether one has a link.
func (a *Agent) peersLinked() bool {
	if a.askPeers != nil {
		return a.askPeers()
	}
	if a.Peers == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), askPeers)
	defer cancel()
	host, port, err := net.SplitHostPort(a.Peers)
	if err != nil {
		a.Log.Error("the agents' address is not host:port", "peers", a.Peers)
		return false
	}
	addresses, err := net.DefaultResolver.LookupHost(ctx, host)
	if err != nil {
		return false
	}
	found := make(chan bool, len(addresses))
	for _, address := range addresses {
		go func() {
			peer, err := a.askPeer(ctx, net.JoinHostPort(address, port))
			found <- err == nil && peer.Linked && peer.Instance != a.Instance
		}()
	}
	for range addresses {
		if <-found {
			return true
		}
	}
	return false
}

func (a *Agent) askPeer(ctx context.Context, address string) (Standing, error) {
	var peer Standing
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+address+"/standing", nil)
	if err != nil {
		return peer, err
	}
	response, err := a.sidecarHTTP.Do(request)
	if err != nil {
		return peer, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return peer, errors.New(response.Status)
	}
	return peer, json.NewDecoder(response.Body).Decode(&peer)
}
