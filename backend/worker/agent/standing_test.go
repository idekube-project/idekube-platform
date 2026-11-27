package agent

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func standingAgent(peerLinked bool) *Agent {
	a := New(Options{Cluster: &pruned{}, Instance: "me", Log: slog.Default()})
	a.askPeers = func() bool { return peerLinked }
	return a
}

// An agent without a link stands back while another agent has one: it
// neither leads nor serves, so that a rollout waits for a new agent that
// links and a stranded one gives way.
func TestAnAgentWithoutALinkGivesWayToOneWithIt(t *testing.T) {
	a := standingAgent(true)
	if a.eligible() || a.Ready() == nil {
		t.Fatal("an agent that never linked stands while another has a link")
	}
	a.standing.link(true)
	if !a.eligible() {
		t.Fatal("a linked agent may not lead")
	}
	a.standing.link(false)
	if !a.eligible() {
		t.Fatal("an agent that just lost its link gave way at once")
	}
	a.standing.mu.Lock()
	a.standing.lost = time.Now().Add(-linkGrace)
	a.standing.asked = time.Time{}
	a.standing.mu.Unlock()
	if a.eligible() || a.Ready() == nil {
		t.Fatal("an agent without a link for long stands while another has one")
	}
}

// When no agent has a link, e.g. while the control plane is down, one leads
// and all serve what they can.
func TestWithoutAnyLinkAnAgentStillLeads(t *testing.T) {
	a := standingAgent(false)
	if !a.eligible() || a.stranded() {
		t.Fatal("no agent may lead while none has a link")
	}
}

// An agent that leaves neither leads nor serves, and tells its peers it has
// no link to count on.
func TestAnAgentThatLeavesStandsDown(t *testing.T) {
	a := standingAgent(false)
	a.standing.link(true)
	a.Leave()
	if a.eligible() || a.Ready() == nil || a.Standing().Linked {
		t.Fatal("a leaving agent still stands")
	}
}

func TestHTTPHandlersIsolateMetricsAndStandingWhenSeparate(t *testing.T) {
	a := standingAgent(false)
	metrics := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("metrics")) })

	mainH, metricsH := a.HTTPHandlers(metrics, true)
	if metricsH == nil {
		t.Fatal("metricsHandler is nil when separateMetrics is true")
	}
	for _, tc := range []struct {
		handler http.Handler
		path    string
		want    int
	}{
		{mainH, "/healthz", http.StatusOK},
		{mainH, "/metrics", http.StatusNotFound},
		{mainH, "/standing", http.StatusNotFound},
		{metricsH, "/metrics", http.StatusOK},
		{metricsH, "/standing", http.StatusOK},
		{metricsH, "/healthz", http.StatusNotFound},
	} {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, tc.path, nil)
		rec := httptest.NewRecorder()
		tc.handler.ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Errorf("%s got status %d, want %d", tc.path, rec.Code, tc.want)
		}
	}

	mainOnly, nilMetrics := a.HTTPHandlers(metrics, false)
	if nilMetrics != nil {
		t.Fatal("metricsHandler non-nil when separateMetrics is false")
	}
	for _, path := range []string{"/healthz", "/metrics", "/standing"} {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		mainOnly.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Errorf("single-listener %s got %d, want 200", path, rec.Code)
		}
	}
}
