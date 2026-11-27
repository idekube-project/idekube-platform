// Package network restricts what workspaces may exchange over the network,
// with rules administrators and workspaces set, enforced by the cluster as
// NetworkPolicy.
package network

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/modules/network/store"
	"github.com/idekube-project/idekube-platform/backend/modules/workspace"
)

const Name = "network"

// The peers of ingress rules: every workspace of the worker, or those of the
// workspace's team.
const (
	PeerWorkspaces = "workspaces"
	PeerTeam       = "team"
)

// Rule is one of the platform's or of a worker's, which go before those of
// workspaces.
type Rule struct {
	Direction string `json:"direction" enum:"ingress,egress" doc:"ingress: who reaches the workspace; egress: what it reaches."`
	Action    string `json:"action" enum:"allow,deny"`
	Protocol  string `json:"protocol" enum:"any,tcp,udp" doc:"any with no ports is every protocol, ICMP included."`
	Ports     string `json:"ports" required:"false" maxLength:"11" doc:"A port or a range, e.g. 22 or 8000-8100; empty is every port."`
	Peer      string `json:"peer" maxLength:"64" doc:"ingress: workspaces, every workspace of the worker, or team, those of the workspace's team; egress: an address or a block, e.g. 10.0.0.0/8."`
	Note      string `json:"note" required:"false" maxLength:"200"`
}

// Allow is one of a workspace's own rules: who of its team reaches it.
type Allow struct {
	Protocol string
	Ports    string
	// One workspace of the team; empty is every one.
	Workspace string
}

type Settings struct {
	Isolation bool   `json:"isolation" doc:"Whether workspaces are kept apart: reached by nothing and reaching everything but what the rules say. Off, their traffic is unrestricted and no rule applies."`
	Rules     []Rule `json:"rules" maxItems:"100" doc:"The platform's rules, read in order before those of workers and then of workspaces: the first rule about some traffic decides. Workspaces are reached by nothing else and reach anything else."`
}

func (s Settings) Validate() error { return checked(s.Rules) }

func checked(rules []Rule) error {
	for i, r := range rules {
		if err := r.check(); err != nil {
			return fmt.Errorf("rules[%d]: %w", i, err)
		}
	}
	if _, err := compile(rules, nil, ""); err != nil {
		return err
	}
	return nil
}

func (r Rule) check() error {
	if err := protocolPorts(r.Protocol, r.Ports); err != nil {
		return err
	}
	if r.Action != "allow" && r.Action != "deny" {
		return errors.New("action: allow or deny")
	}
	switch r.Direction {
	case "ingress":
		if r.Peer != PeerWorkspaces && r.Peer != PeerTeam {
			return errors.New("peer: workspaces or team, for ingress")
		}
	case "egress":
		if _, err := addressBlock(r.Peer); err != nil {
			return fmt.Errorf("peer: %w", err)
		}
	default:
		return errors.New("direction: ingress or egress")
	}
	return nil
}

func defaultRules() []Rule {
	return []Rule{
		{Direction: "egress", Action: "deny", Protocol: "any", Peer: "169.254.0.0/16", Note: "Block IPv4 link-local and cloud metadata (IMDS)"},
		{Direction: "egress", Action: "deny", Protocol: "any", Peer: "fd00:ec2::254/128", Note: "Block AWS IPv6 instance metadata (IMDS)"},
		{Direction: "egress", Action: "deny", Protocol: "any", Peer: "10.0.0.0/8", Note: "Block RFC 1918 private network (10/8)"},
		{Direction: "egress", Action: "deny", Protocol: "any", Peer: "172.16.0.0/12", Note: "Block RFC 1918 private network (172.16/12)"},
		{Direction: "egress", Action: "deny", Protocol: "any", Peer: "192.168.0.0/16", Note: "Block RFC 1918 private network (192.168/16)"},
		{Direction: "egress", Action: "deny", Protocol: "any", Peer: "100.64.0.0/10", Note: "Block CGNAT and internal cluster ranges (100.64/10)"},
		{Direction: "egress", Action: "deny", Protocol: "any", Peer: "fc00::/7", Note: "Block IPv6 unique local addresses (ULA)"},
		{Direction: "egress", Action: "deny", Protocol: "any", Peer: "fe80::/10", Note: "Block IPv6 link-local addresses"},
	}
}

var Section = settings.New(Name, "Network", func() Settings { return Settings{Isolation: true, Rules: defaultRules()} })

func protocolPorts(protocol, ports string) error {
	if protocol != "any" && protocol != "tcp" && protocol != "udp" {
		return errors.New("protocol: any, tcp or udp")
	}
	if _, _, err := portRange(ports); err != nil {
		return fmt.Errorf("ports: %w", err)
	}
	return nil
}

// portRange reads a port, a range of them, or every port when empty.
func portRange(ports string) (first, last uint32, err error) {
	if ports == "" {
		return 1, 65535, nil
	}
	low, high, ranged := strings.Cut(ports, "-")
	if !ranged {
		high = low
	}
	a, errA := strconv.ParseUint(low, 10, 16)
	b, errB := strconv.ParseUint(high, 10, 16)
	if errA != nil || errB != nil || a < 1 || a > b {
		return 0, 0, fmt.Errorf("%q is not a port from 1 to 65535 or a range of them, e.g. 8000-8100", ports)
	}
	return uint32(a), uint32(b), nil
}

// addressBlock reads an address block, or one address as a block of its own.
func addressBlock(peer string) (netip.Prefix, error) {
	if addr, err := netip.ParseAddr(peer); err == nil {
		return netip.PrefixFrom(addr, addr.BitLen()), nil
	}
	prefix, err := netip.ParsePrefix(peer)
	if err != nil {
		return prefix, fmt.Errorf("%q is not an address or an address block, e.g. 10.0.0.0/8", peer)
	}
	if prefix != prefix.Masked() {
		return prefix, fmt.Errorf("%s has bits set past its length; %s is the block", peer, prefix.Masked())
	}
	return prefix, nil
}

//go:embed migrations/*.sql
var migrations embed.FS

// Peers names the workspaces a workspace exchanges anything with, whatever
// the rules say: those it is a part of something with, e.g. the nodes of its
// cluster.
type Peers func(ctx context.Context, q db.DBTX, w workspace.Seen) ([]string, error)

type Network struct {
	d          *module.Deps
	workspaces *workspace.Workspaces
	peers      []Peers
}

func New(d *module.Deps, workspaces *workspace.Workspaces) *Network {
	n := &Network{d: d, workspaces: workspaces}
	workspaces.Contribute(workspace.Contribution{Plugin: Name, Spec: n.spec})
	// Every running workspace takes the administrators' rules at once.
	d.Settings.OnUpdate(Section.Name(), func(ctx context.Context, tx *db.Tx, _, _ any) error {
		return workspaces.ReapplyRunning(ctx, tx)
	})
	return n
}

// Peers adds workspaces that reach each other past the rules; called at
// assembly only. What peers reads reapplies the workspaces it changes for.
func (n *Network) Peers(peers Peers) { n.peers = append(n.peers, peers) }

func (n *Network) Module() *module.Module {
	return &module.Module{
		Name:       Name,
		Actions:    []string{"network.update", "network.worker"},
		Migrations: module.Migrations(migrations),
		Routes:     n.routes,
		Settings:   []settings.Entry{Section},
	}
}

// spec restricts the network of a workspace by the rules that apply to it:
// the platform's, its worker's, then its own; its peers are let through all
// of them. Without isolation it is left unrestricted. The platform's rules
// are read as committed: a change to them asks every running workspace to
// apply again, which must not apply what this replica had before.
func (n *Network) spec(ctx context.Context, q db.DBTX, ws workspace.Seen, spec *workerv1.WorkspaceSpec) error {
	cfg, err := Section.Read(ctx, n.d.Settings, q)
	if err != nil {
		return err
	}
	if !cfg.Isolation {
		return nil
	}
	ofWorker, err := workerRules(ctx, q, ws.Worker)
	if err != nil {
		return err
	}
	own, err := store.New(q).ListRules(ctx, ws.ID)
	if err != nil {
		return err
	}
	allows := make([]Allow, len(own))
	for i, r := range own {
		allows[i] = Allow{Protocol: r.Protocol, Ports: r.Ports, Workspace: deref(r.PeerWorkspaceID)}
	}
	policy, err := compile(slices.Concat(cfg.Rules, ofWorker), allows, ws.Team.String())
	if err != nil {
		return err
	}
	spec.Network = policy
	for _, peers := range n.peers {
		ids, err := peers(ctx, q, ws)
		if err != nil {
			return err
		}
		if len(ids) == 0 {
			continue
		}
		rule := &workerv1.NetworkRule{Peers: []*workerv1.NetworkPeer{{
			Peer: &workerv1.NetworkPeer_Workspaces{Workspaces: &workerv1.WorkspacesPeer{Ids: ids}},
		}}}
		spec.Network.Ingress = append(spec.Network.Ingress, rule)
		spec.Network.Egress = append(spec.Network.Egress, rule)
	}
	return nil
}

// workerRules are the rules of a worker, read after the platform's.
func workerRules(ctx context.Context, q db.DBTX, worker uuid.UUID) ([]Rule, error) {
	raw, err := store.New(q).WorkerRules(ctx, worker)
	if err != nil {
		return nil, err
	}
	rules := []Rule{}
	return rules, json.Unmarshal(raw, &rules)
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
