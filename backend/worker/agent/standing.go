package agent

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"sync"
	"time"
)

const (
	// How long an agent that lost its link still counts as having one: the
	// control plane restarting drops every link for a few seconds.
	linkGrace = 20 * time.Second
	// How long what the other agents said of their links is believed.
	peersFor = 2 * time.Second
	askPeers = time.Second
)

// Standing is what an agent tells the worker's other agents of itself.
type Standing struct {
	Instance string `json:"instance"`
	// It has a link to the control plane and is not leaving.
	Linked bool `json:"linked"`
}

// standing tracks the agent's link, whether it leaves, and what its peers
// said of theirs: an agent without a link neither leads nor serves the
// gateway while another one has a link.
type standing struct {
	mu sync.Mutex
	// When the link was lost; zero while it is up. An agent that never had
	// one lost it when it started.
	lost       time.Time
	up         bool
	everLinked bool
	leaving    bool
	// What the peers said, and when it was asked.
	peerLinked bool
	asked      time.Time
}

// linked tells whether the agent has, or had within linkGrace, a link.
func (s *standing) linked() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.up || time.Since(s.lost) < linkGrace
}

// hasLinked tells whether the agent has completed at least one successful
// control-plane handshake since it started.
func (s *standing) hasLinked() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.everLinked
}

func (s *standing) link(up bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if up {
		s.everLinked = true
	} else if s.up {
		s.lost = time.Now()
	}
	s.up = up
}

func (s *standing) left() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.leaving
}

// Leave has the agent leave: it no longer leads nor serves the gateway,
// and its link is sent no more commands, while it goes on answering for
// what Envoy still serves until its Run ends.
func (a *Agent) Leave() {
	a.standing.mu.Lock()
	a.standing.leaving = true
	a.standing.mu.Unlock()
	a.Log.Info("leaving")
	a.tell()
}

// Standing is what the agent tells its peers.
func (a *Agent) Standing() Standing {
	a.standing.mu.Lock()
	defer a.standing.mu.Unlock()
	return Standing{Instance: a.Instance, Linked: a.standing.up && !a.standing.leaving}
}

// StandingHandler serves Standing to the worker's other agents.
func (a *Agent) StandingHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(a.Standing())
	})
}

// HTTPHandlers builds the agent's HTTP handlers. When separateMetrics is true,
// /metrics and /standing are isolated onto the returned metricsHandler so
// workspace pods reaching the main listener for transfers/blobs cannot scrape them.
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
		mMux.Handle("GET /standing", a.StandingHandler())
		if metrics != nil {
			mMux.Handle("GET /metrics", metrics)
		}
		return mux, mMux
	}
	mux.Handle("GET /standing", a.StandingHandler())
	if metrics != nil {
		mux.Handle("GET /metrics", metrics)
	}
	return mux, nil
}

// stranded tells whether the agent has had no link for linkGrace while
// another agent of the worker has one, which may serve and lead instead.
func (a *Agent) stranded() bool {
	if a.standing.linked() {
		return false
	}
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
