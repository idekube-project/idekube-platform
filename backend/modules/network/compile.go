package network

import (
	"net/netip"
	"slices"

	"go4.org/netipx"

	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
)

// The rules of a workspace are read in order, the first to decide about some
// traffic winning, and compiled into the rules of what is allowed, which is
// all NetworkPolicy knows: each allow keeps only what no rule before it
// decided. Traffic is a set of peers times a set of protocols and ports.

// set is a set of peers or of traffic.
type set[T any] interface {
	minus(T) T
	and(T) T
	empty() bool
}

type span struct{ first, last uint32 }

// spans are sorted and disjoint.
type spans []span

func (s spans) minus(o spans) spans {
	out := spans{}
	for _, a := range s {
		for _, b := range o {
			if b.last < a.first || b.first > a.last {
				continue
			}
			if b.first > a.first {
				out = append(out, span{a.first, b.first - 1})
			}
			a.first = b.last + 1
			if b.last >= a.last {
				a.first = a.last + 1
				break
			}
		}
		if a.first <= a.last {
			out = append(out, a)
		}
	}
	return out
}

func (s spans) and(o spans) spans {
	out := spans{}
	for _, a := range s {
		for _, b := range o {
			if lo, hi := max(a.first, b.first), min(a.last, b.last); lo <= hi {
				out = append(out, span{lo, hi})
			}
		}
	}
	slices.SortFunc(out, func(a, b span) int { return int(a.first) - int(b.first) })
	return out
}

var every = spans{{1, 65535}}

// traffic is what may pass, by protocol and port.
type traffic struct {
	tcp, udp spans
	// Every protocol but TCP and UDP, e.g. ICMP.
	other bool
}

var all = traffic{tcp: every, udp: every, other: true}

func (t traffic) minus(o traffic) traffic {
	return traffic{tcp: t.tcp.minus(o.tcp), udp: t.udp.minus(o.udp), other: t.other && !o.other}
}

func (t traffic) and(o traffic) traffic {
	return traffic{tcp: t.tcp.and(o.tcp), udp: t.udp.and(o.udp), other: t.other && o.other}
}

func (t traffic) empty() bool { return len(t.tcp) == 0 && len(t.udp) == 0 && !t.other }

func (t traffic) full() bool {
	return t.other && slices.Equal(t.tcp, every) && slices.Equal(t.udp, every)
}

// ports are the traffic as NetworkPolicy names it; ok is false for traffic
// it cannot name: other protocols, unless all traffic passes.
func (t traffic) ports() (out []*workerv1.PortRange, ok bool) {
	if t.full() {
		return nil, true
	}
	for _, p := range []struct {
		protocol workerv1.Protocol
		spans    spans
	}{{workerv1.Protocol_PROTOCOL_TCP, t.tcp}, {workerv1.Protocol_PROTOCOL_UDP, t.udp}} {
		for _, s := range p.spans {
			out = append(out, &workerv1.PortRange{Protocol: p.protocol, First: s.first, Last: s.last})
		}
	}
	return out, len(out) > 0
}

// ids are some workspaces of a team, or with cofinite every one but them.
type ids struct {
	cofinite bool
	list     []string
}

func filterIDs(a, b []string, keep bool) []string {
	if len(a) == 0 {
		return nil
	}
	if len(b) == 0 {
		if keep {
			return nil
		}
		return slices.Clone(a)
	}
	contains := func(id string) bool { return slices.Contains(b, id) }
	if len(b) > 8 {
		set := make(map[string]struct{}, len(b))
		for _, id := range b {
			set[id] = struct{}{}
		}
		contains = func(id string) bool {
			_, ok := set[id]
			return ok
		}
	}
	out := make([]string, 0, len(a))
	for _, id := range a {
		if contains(id) == keep {
			out = append(out, id)
		}
	}
	return out
}

func without(a, b []string) []string { return filterIDs(a, b, false) }

func intersect(a, b []string) []string { return filterIDs(a, b, true) }

func union(a, b []string) []string {
	return slices.Compact(slices.Sorted(slices.Values(append(slices.Clone(a), b...))))
}

func (s ids) minus(o ids) ids {
	switch {
	case s.cofinite && o.cofinite:
		return ids{list: without(o.list, s.list)}
	case s.cofinite:
		return ids{cofinite: true, list: union(s.list, o.list)}
	case o.cofinite:
		return ids{list: intersect(s.list, o.list)}
	}
	return ids{list: without(s.list, o.list)}
}

func (s ids) and(o ids) ids {
	switch {
	case s.cofinite && o.cofinite:
		return ids{cofinite: true, list: union(s.list, o.list)}
	case s.cofinite:
		return ids{list: without(o.list, s.list)}
	case o.cofinite:
		return ids{list: without(s.list, o.list)}
	}
	return ids{list: intersect(s.list, o.list)}
}

func (s ids) empty() bool { return !s.cofinite && len(s.list) == 0 }

// workspaces are peers of a workspace among the workspaces of its worker.
type workspaces struct {
	// Those of other teams.
	others bool
	// Those of its team.
	team ids
}

func (w workspaces) minus(o workspaces) workspaces {
	return workspaces{others: w.others && !o.others, team: w.team.minus(o.team)}
}

func (w workspaces) and(o workspaces) workspaces {
	return workspaces{others: w.others && o.others, team: w.team.and(o.team)}
}

func (w workspaces) empty() bool { return !w.others && w.team.empty() }

func (w workspaces) peers(team string) []*workerv1.NetworkPeer {
	peer := func(p *workerv1.WorkspacesPeer) *workerv1.NetworkPeer {
		return &workerv1.NetworkPeer{Peer: &workerv1.NetworkPeer_Workspaces{Workspaces: p}}
	}
	if w.others && w.team.cofinite && len(w.team.list) == 0 {
		return []*workerv1.NetworkPeer{peer(&workerv1.WorkspacesPeer{})}
	}
	var out []*workerv1.NetworkPeer
	if w.others {
		out = append(out, peer(&workerv1.WorkspacesPeer{ExceptTeam: team}))
	}
	switch {
	case w.team.cofinite:
		out = append(out, peer(&workerv1.WorkspacesPeer{Team: team, ExceptIds: w.team.list}))
	case len(w.team.list) > 0:
		out = append(out, peer(&workerv1.WorkspacesPeer{Team: team, Ids: w.team.list}))
	}
	return out
}

// addresses are some of the addresses within some blocks.
type addresses struct {
	within []netip.Prefix
	set    *netipx.IPSet
}

func block(prefixes ...netip.Prefix) addresses {
	var b netipx.IPSetBuilder
	for _, p := range prefixes {
		b.AddPrefix(p)
	}
	s, _ := b.IPSet()
	return addresses{within: prefixes, set: s}
}

var anywhere = []netip.Prefix{netip.MustParsePrefix("0.0.0.0/0"), netip.MustParsePrefix("::/0")}

func (a addresses) minus(o addresses) addresses {
	var b netipx.IPSetBuilder
	b.AddSet(a.set)
	b.RemoveSet(o.set)
	s, _ := b.IPSet()
	return addresses{within: a.within, set: s}
}

func (a addresses) and(o addresses) addresses {
	var b netipx.IPSetBuilder
	b.AddSet(a.set)
	b.Intersect(o.set)
	s, _ := b.IPSet()
	return addresses{within: a.within, set: s}
}

func (a addresses) empty() bool { return len(a.set.Prefixes()) == 0 }

// peers name the addresses as blocks with exceptions; none when they are all.
func (a addresses) peers() []*workerv1.NetworkPeer {
	if a.set.Equal(block(anywhere...).set) {
		return nil
	}
	var out []*workerv1.NetworkPeer
	for _, w := range a.within {
		var b netipx.IPSetBuilder
		b.AddPrefix(w)
		b.RemoveSet(a.set)
		left, _ := b.IPSet()
		if left.ContainsPrefix(w) {
			continue
		}
		except := []string{}
		for _, p := range left.Prefixes() {
			except = append(except, p.String())
		}
		out = append(out, &workerv1.NetworkPeer{Peer: &workerv1.NetworkPeer_Addresses{Addresses: &workerv1.AddressBlock{Cidr: w.String(), Except: except}}})
	}
	return out
}

// cell is traffic with peers.
type cell[P set[P]] struct {
	peers   P
	traffic traffic
}

func (c cell[P]) minus(o cell[P]) []cell[P] {
	if c.traffic.and(o.traffic).empty() || c.peers.and(o.peers).empty() {
		return []cell[P]{c}
	}
	out := []cell[P]{
		{peers: c.peers.minus(o.peers), traffic: c.traffic},
		{peers: c.peers.and(o.peers), traffic: c.traffic.minus(o.traffic)},
	}
	return slices.DeleteFunc(out, func(c cell[P]) bool { return c.peers.empty() || c.traffic.empty() })
}

type decision[P set[P]] struct {
	allow bool
	cell[P]
}

// maxCompiledCells caps cell splitting in allowed() against exponential O(2^N)
// blowup from overlapping rules.
const maxCompiledCells = 2048

// allowed is what decisions allow, read in order.
func allowed[P set[P]](decisions []decision[P]) ([]cell[P], error) {
	var out, decided []cell[P]
	for _, d := range decisions {
		if d.allow {
			fresh := []cell[P]{d.cell}
			for _, taken := range decided {
				var left []cell[P]
				for _, c := range fresh {
					left = append(left, c.minus(taken)...)
					if len(out)+len(left) > maxCompiledCells {
						return nil, apierr.Invalid("network rules exceed maximum compiled complexity (%d cells)", maxCompiledCells)
					}
				}
				fresh = left
				if len(fresh) == 0 {
					break
				}
			}
			if len(out)+len(fresh) > maxCompiledCells {
				return nil, apierr.Invalid("network rules exceed maximum compiled complexity (%d cells)", maxCompiledCells)
			}
			out = append(out, fresh...)
		}
		decided = append(decided, d.cell)
	}
	return out, nil
}

// compile is the network of a workspace of team, given the administrators'
// rules and then its own: nothing reaches it that they do not allow, and it
// reaches all they do not deny.
func compile(admin []Rule, own []Allow, team string) (*workerv1.NetworkPolicy, error) {
	var in []decision[workspaces]
	var out []decision[addresses]
	for _, r := range admin {
		allow := r.Action == "allow"
		if r.Direction == "ingress" {
			in = append(in, decision[workspaces]{allow, cell[workspaces]{peers: from(r.Peer), traffic: carried(r.Protocol, r.Ports)}})
			continue
		}
		prefix, _ := addressBlock(r.Peer)
		out = append(out, decision[addresses]{allow, cell[addresses]{peers: block(prefix), traffic: carried(r.Protocol, r.Ports)}})
	}
	for _, a := range own {
		peers := workspaces{team: ids{cofinite: true}}
		if a.Workspace != "" {
			peers = workspaces{team: ids{list: []string{a.Workspace}}}
		}
		in = append(in, decision[workspaces]{true, cell[workspaces]{peers: peers, traffic: carried(a.Protocol, a.Ports)}})
	}
	out = append(out, decision[addresses]{true, cell[addresses]{peers: block(anywhere...), traffic: all}})

	ingress, err := allowed(in)
	if err != nil {
		return nil, err
	}
	egress, err := allowed(out)
	if err != nil {
		return nil, err
	}
	policy := &workerv1.NetworkPolicy{}
	for _, c := range ingress {
		if ports, ok := c.traffic.ports(); ok {
			policy.Ingress = append(policy.Ingress, &workerv1.NetworkRule{Peers: c.peers.peers(team), Ports: ports})
		}
	}
	for _, c := range egress {
		if ports, ok := c.traffic.ports(); ok {
			policy.Egress = append(policy.Egress, &workerv1.NetworkRule{Peers: c.peers.peers(), Ports: ports})
		}
	}
	return policy, nil
}

// from are the workspaces an administrators' ingress rule names: every
// workspace, or those of the team.
func from(peer string) workspaces {
	if peer == PeerWorkspaces {
		return workspaces{others: true, team: ids{cofinite: true}}
	}
	return workspaces{team: ids{cofinite: true}}
}

// carried is the traffic of a protocol on ports, as rules give them.
func carried(protocol, ports string) traffic {
	first, last, _ := portRange(ports)
	on := spans{{first, last}}
	switch protocol {
	case "tcp":
		return traffic{tcp: on}
	case "udp":
		return traffic{udp: on}
	}
	if ports == "" {
		return all
	}
	return traffic{tcp: on, udp: on}
}
