package agent

import (
	"log/slog"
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
