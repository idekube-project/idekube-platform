package network

import (
	"encoding/json"
	"flag"
	"fmt"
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
			compiled, err := compile(c.Admin, c.Own, "t1")
			if err != nil {
				t.Fatal(err)
			}
			got, err := protojson.MarshalOptions{Multiline: true, Indent: "  "}.Marshal(compiled)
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
	iterations := 3000
	if testing.Short() {
		iterations = 200
	}
	team := map[string]string{"w1": "t1", "w2": "t1", "w3": "t1", "x1": "t2"}
	r := rand.New(rand.NewPCG(1, 2))
	for range iterations {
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
		policy, err := compile(admin, own, "t1")
		if err != nil {
			t.Fatal(err)
		}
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
	iterations := 3000
	if testing.Short() {
		iterations = 200
	}
	blocks := []string{"10.0.0.0/8", "10.1.0.0/16", "169.254.169.254", "0.0.0.0/0", "192.168.0.0/16", "2001:db8::/32", "::/0"}
	addresses := []string{"10.0.0.1", "10.1.2.3", "169.254.169.254", "8.8.8.8", "192.168.1.1", "2001:db8::1", "2606:4700::1"}
	r := rand.New(rand.NewPCG(3, 4))
	for range iterations {
		var admin []Rule
		for range r.IntN(5) {
			admin = append(admin, randomRule(r, "egress", blocks))
		}
		policy, err := compile(admin, nil, "t1")
		if err != nil {
			t.Fatal(err)
		}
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
	policy, err := compile([]Rule{
		{Direction: "egress", Action: "deny", Protocol: "any", Peer: "10.0.0.0/8"},
		{Direction: "egress", Action: "allow", Protocol: "tcp", Ports: "443", Peer: "10.0.0.0/7"},
	}, nil, "t1")
	if err != nil {
		t.Fatal(err)
	}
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

type bitSet [128]uint64

func (m bitSet) minus(o bitSet) bitSet {
	for i := range m {
		m[i] &^= o[i]
	}
	return m
}

func (m bitSet) and(o bitSet) bitSet {
	for i := range m {
		m[i] &= o[i]
	}
	return m
}

func (m bitSet) empty() bool {
	for _, w := range m {
		if w != 0 {
			return false
		}
	}
	return true
}

func TestAllowedComplexityGuard(t *testing.T) {
	const bits = 13
	decisions := make([]decision[bitSet], bits)
	for i := range bits {
		var mask bitSet
		for x := range 1 << bits {
			if x&(1<<i) != 0 {
				mask[x>>6] |= 1 << (x & 63)
			}
		}
		decisions[i] = decision[bitSet]{
			allow: true,
			cell: cell[bitSet]{
				peers:   mask,
				traffic: traffic{tcp: spans{{uint32(1 + i), uint32(1000 + i)}}},
			},
		}
	}
	if _, err := allowed(decisions); err == nil {
		t.Fatal("expected allowed() to reject exponential cell splitting")
	}
}

func TestCompileComplexityGuardAndValidation(t *testing.T) {
	nested := func(n int) []Rule {
		rules := make([]Rule, n)
		for i := range n {
			rules[i] = Rule{
				Direction: "egress",
				Action:    "allow",
				Protocol:  "tcp",
				Ports:     fmt.Sprintf("%d-%d", 1000+i, 2000+i),
				Peer:      netip.PrefixFrom(netip.MustParseAddr("2001:db8::"), 128-i).String(),
			}
		}
		return rules
	}

	// 20 nested rules produce 210 cells, well within the cap.
	valid := nested(20)
	if err := (Settings{Isolation: true, Rules: valid}).Validate(); err != nil {
		t.Fatalf("unexpected validation error for 20 rules: %v", err)
	}

	// 65 nested IPv6 prefixes with overlapping ports produce 65*66/2 = 2145 > 2048 cells.
	tooMany := nested(65)
	if _, err := compile(tooMany, nil, "t1"); err == nil {
		t.Fatal("expected compile() to reject rule set exceeding maxCompiledCells")
	}
	if err := (Settings{Isolation: true, Rules: tooMany}).Validate(); err == nil {
		t.Fatal("expected Settings.Validate() to reject rule set exceeding maxCompiledCells")
	}
}

func TestIDsLargeSets(t *testing.T) {
	var a, b []string
	for i := range 20 {
		a = append(a, fmt.Sprintf("w-%02d", i))
	}
	for i := 5; i < 18; i++ {
		b = append(b, fmt.Sprintf("w-%02d", i))
	}

	gotWithout := without(a, b)
	wantWithout := []string{"w-00", "w-01", "w-02", "w-03", "w-04", "w-18", "w-19"}
	if !slices.Equal(gotWithout, wantWithout) {
		t.Fatalf("without = %v, want %v", gotWithout, wantWithout)
	}

	finA := ids{list: a}
	finB := ids{list: b}
	cofB := ids{cofinite: true, list: b}

	if got := finA.and(finB); got.cofinite || len(got.list) != 13 {
		t.Fatalf("finA.and(finB) = %+v, want 13 items", got)
	}
	if got := finA.minus(cofB); got.cofinite || len(got.list) != 13 {
		t.Fatalf("finA.minus(cofB) = %+v, want 13 items", got)
	}
	if got := finA.minus(finB); got.cofinite || !slices.Equal(got.list, wantWithout) {
		t.Fatalf("finA.minus(finB) = %+v, want %v", got, wantWithout)
	}
	if got := cofB.and(finA); got.cofinite || !slices.Equal(got.list, wantWithout) {
		t.Fatalf("cofB.and(finA) = %+v, want %v", got, wantWithout)
	}
}

func TestDefaultRulesBlockPrivateAndIMDSAndAllowPrependOverride(t *testing.T) {
	defaults := defaultRules()
	if err := (Settings{Isolation: true, Rules: defaults}).Validate(); err != nil {
		t.Fatalf("default rules invalid: %v", err)
	}
	policy, err := compile(defaults, nil, "t1")
	if err != nil {
		t.Fatalf("compile default rules: %v", err)
	}
	allows := func(pol *workerv1.NetworkPolicy, address, proto string, port uint32) bool {
		addr := netip.MustParseAddr(address)
		return enforced(pol.Egress, packet{peer: address, protocol: proto, port: port}, func(np *workerv1.NetworkPeer) bool {
			b := np.GetAddresses()
			return netip.MustParsePrefix(b.Cidr).Contains(addr) &&
				!slices.ContainsFunc(b.Except, func(e string) bool { return netip.MustParsePrefix(e).Contains(addr) })
		})
	}
	for _, blocked := range []string{
		"169.254.169.254", "169.254.0.1", "10.0.0.1", "10.96.0.1",
		"172.16.0.1", "172.31.255.254", "192.168.1.1", "100.64.0.1",
		"fc00::1", "fd00:ec2::254", "fe80::1",
	} {
		if allows(policy, blocked, "tcp", 443) || allows(policy, blocked, "tcp", 80) || allows(policy, blocked, "udp", 53) {
			t.Errorf("default policy must block egress to %s", blocked)
		}
	}
	for _, public := range []string{"8.8.8.8", "1.1.1.1", "2606:4700::1"} {
		if !allows(policy, public, "tcp", 443) {
			t.Errorf("default policy must allow public egress to %s", public)
		}
	}

	// Prepending an allow rule lets admins poke an explicit hole for an internal service.
	withOverride := append([]Rule{{
		Direction: "egress", Action: "allow", Protocol: "tcp", Ports: "443", Peer: "10.10.0.5/32", Note: "Internal registry",
	}}, defaults...)
	overridePolicy, err := compile(withOverride, nil, "t1")
	if err != nil {
		t.Fatalf("compile override rules: %v", err)
	}
	if !allows(overridePolicy, "10.10.0.5", "tcp", 443) {
		t.Error("prepended allow rule did not permit 10.10.0.5:443")
	}
	if allows(overridePolicy, "10.10.0.5", "tcp", 22) || allows(overridePolicy, "10.10.0.6", "tcp", 443) {
		t.Error("prepended allow rule leaked outside its target host/port")
	}
}
