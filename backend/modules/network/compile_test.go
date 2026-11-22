package network

import (
	"encoding/json"
	"flag"
	"math/rand/v2"
	"net/netip"
	"os"
	"reflect"
	"slices"
	"testing"

	"google.golang.org/protobuf/encoding/protojson"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
)

var update = flag.Bool("update", false, "rewrite testdata/compile.json with what is compiled now")

// The golden file holds the policy compiled from each set of rules; review
// its diff when regenerating it with -update.
type golden []struct {
	Name   string          `json:"name"`
	Admin  []Rule          `json:"admin"`
	Own    []Allow         `json:"own"`
	Policy json.RawMessage `json:"policy"`
}

func TestPoliciesMatchTheGoldenFile(t *testing.T) {
	raw, err := os.ReadFile("testdata/compile.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases golden
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	for i, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			for _, r := range c.Admin {
				if err := r.check(); err != nil {
					t.Fatal(err)
				}
			}
			got, err := protojson.MarshalOptions{Multiline: true, Indent: "  "}.Marshal(compile(c.Admin, c.Own, "t1"))
			if err != nil {
				t.Fatal(err)
			}
			cases[i].Policy = got
			var want, have any
			if err := json.Unmarshal(c.Policy, &want); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(got, &have); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(want, have) {
				t.Errorf("got %s", got)
			}
		})
	}
	if *update {
		raw, err := json.MarshalIndent(cases, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile("testdata/compile.json", append(raw, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// What a packet is, for the tests: a peer, a protocol and a port.
type packet struct {
	peer     string
	protocol string // tcp, udp or icmp
	port     uint32
}

var ports = []uint32{1, 21, 22, 23, 80, 443, 8000, 8050, 8100, 8101, 65535}

func carries(t traffic, p packet) bool {
	switch p.protocol {
	case "tcp":
		return slices.ContainsFunc(t.tcp, func(s span) bool { return s.first <= p.port && p.port <= s.last })
	case "udp":
		return slices.ContainsFunc(t.udp, func(s span) bool { return s.first <= p.port && p.port <= s.last })
	}
	return t.other
}

// enforced tells whether rules as the cluster enforces them let p through.
func enforced(rules []*workerv1.NetworkRule, p packet, peerMatches func(*workerv1.NetworkPeer) bool) bool {
	return slices.ContainsFunc(rules, func(r *workerv1.NetworkRule) bool {
		if len(r.Peers) > 0 && !slices.ContainsFunc(r.Peers, peerMatches) {
			return false
		}
		if len(r.Ports) == 0 {
			return true
		}
		return slices.ContainsFunc(r.Ports, func(pr *workerv1.PortRange) bool {
			return (pr.Protocol == workerv1.Protocol_PROTOCOL_TCP && p.protocol == "tcp" ||
				pr.Protocol == workerv1.Protocol_PROTOCOL_UDP && p.protocol == "udp") &&
				pr.First <= p.port && p.port <= pr.Last
		})
	})
}

func randomPorts(r *rand.Rand) string {
	switch r.IntN(4) {
	case 0:
		return ""
	case 1:
		return "22"
	case 2:
		return "8000-8100"
	}
	return "1-1024"
}

func randomRule(r *rand.Rand, direction string, peers []string) Rule {
	return Rule{
		Direction: direction,
		Action:    []string{"allow", "deny"}[r.IntN(2)],
		Protocol:  []string{"any", "tcp", "udp"}[r.IntN(3)],
		Ports:     randomPorts(r),
		Peer:      peers[r.IntN(len(peers))],
	}
}

// Workspaces w1, w2 and w3 are of the team t1, x1 of another.
func TestIngressIsWhatTheFirstRuleThatDecidesSays(t *testing.T) {
	team := map[string]string{"w1": "t1", "w2": "t1", "w3": "t1", "x1": "t2"}
	r := rand.New(rand.NewPCG(1, 2))
	for range 3000 {
		var admin []Rule
		for range r.IntN(4) {
			admin = append(admin, randomRule(r, "ingress", []string{PeerWorkspaces, PeerTeam}))
		}
		var own []Allow
		for range r.IntN(3) {
			own = append(own, Allow{
				Protocol: []string{"any", "tcp", "udp"}[r.IntN(3)], Ports: randomPorts(r),
				Workspace: []string{"", "w2", "w3"}[r.IntN(3)],
			})
		}
		policy := compile(admin, own, "t1")
		for peer := range team {
			for _, protocol := range []string{"tcp", "udp", "icmp"} {
				for _, port := range ports {
					p := packet{peer, protocol, port}
					if protocol == "icmp" {
						p.port = 0
					}
					want := false
					decided := false
					for _, rule := range admin {
						if from(rule.Peer).contains(peer, team) && carries(carried(rule.Protocol, rule.Ports), p) {
							want, decided = rule.Action == "allow", true
							break
						}
					}
					for _, a := range own {
						if decided {
							break
						}
						if team[peer] == "t1" && (a.Workspace == "" || a.Workspace == peer) && carries(carried(a.Protocol, a.Ports), p) {
							want, decided = true, true
						}
					}
					got := enforced(policy.Ingress, p, func(np *workerv1.NetworkPeer) bool {
						w := np.GetWorkspaces()
						return (w.Team == "" || team[peer] == w.Team) && (w.ExceptTeam == "" || team[peer] != w.ExceptTeam) &&
							(len(w.Ids) == 0 || slices.Contains(w.Ids, peer)) && !slices.Contains(w.ExceptIds, peer)
					})
					// NetworkPolicy names no protocol but TCP and UDP: ICMP only
					// passes where everything does.
					if got != want && (protocol != "icmp" || got) {
						t.Fatalf("%v from %s: got %v, want %v\nadmin %+v\nown %+v\npolicy %v", p, peer, got, want, admin, own, policy)
					}
				}
			}
		}
	}
}

func (w workspaces) contains(peer string, team map[string]string) bool {
	if team[peer] != "t1" {
		return w.others
	}
	return w.team.cofinite != slices.Contains(w.team.list, peer)
}

func TestEgressIsWhatTheFirstRuleThatDecidesSays(t *testing.T) {
	blocks := []string{"10.0.0.0/8", "10.1.0.0/16", "169.254.169.254", "0.0.0.0/0", "192.168.0.0/16", "2001:db8::/32", "::/0"}
	addresses := []string{"10.0.0.1", "10.1.2.3", "169.254.169.254", "8.8.8.8", "192.168.1.1", "2001:db8::1", "2606:4700::1"}
	r := rand.New(rand.NewPCG(3, 4))
	for range 3000 {
		var admin []Rule
		for range r.IntN(5) {
			admin = append(admin, randomRule(r, "egress", blocks))
		}
		policy := compile(admin, nil, "t1")
		for _, address := range addresses {
			addr := netip.MustParseAddr(address)
			for _, protocol := range []string{"tcp", "udp", "icmp"} {
				for _, port := range ports {
					p := packet{address, protocol, port}
					if protocol == "icmp" {
						p.port = 0
					}
					want := true
					for _, rule := range admin {
						prefix, _ := addressBlock(rule.Peer)
						if prefix.Contains(addr) && carries(carried(rule.Protocol, rule.Ports), p) {
							want = rule.Action == "allow"
							break
						}
					}
					got := enforced(policy.Egress, p, func(np *workerv1.NetworkPeer) bool {
						b := np.GetAddresses()
						return netip.MustParsePrefix(b.Cidr).Contains(addr) &&
							!slices.ContainsFunc(b.Except, func(e string) bool { return netip.MustParsePrefix(e).Contains(addr) })
					})
					if got != want && (protocol != "icmp" || got) {
						t.Fatalf("%v: got %v, want %v\nadmin %+v\npolicy %v", p, got, want, admin, policy)
					}
				}
			}
		}
	}
}

func TestExceptionsLieWithinTheirBlock(t *testing.T) {
	policy := compile([]Rule{
		{Direction: "egress", Action: "deny", Protocol: "any", Peer: "10.0.0.0/8"},
		{Direction: "egress", Action: "allow", Protocol: "tcp", Ports: "443", Peer: "10.0.0.0/7"},
	}, nil, "t1")
	for _, rule := range policy.Egress {
		for _, peer := range rule.Peers {
			b := peer.GetAddresses()
			cidr := netip.MustParsePrefix(b.Cidr)
			for _, e := range b.Except {
				if except := netip.MustParsePrefix(e); !cidr.Contains(except.Addr()) || except.Bits() <= cidr.Bits() {
					t.Errorf("%s is not within %s", e, b.Cidr)
				}
			}
		}
	}
}
