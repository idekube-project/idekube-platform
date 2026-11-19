// Package network is the plugin that restricts what workspaces may exchange
// over the network, with rules administrators and workspaces set, enforced by
// the cluster as NetworkPolicy.
package network

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/plugin"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/modules"
	"github.com/idekube-project/idekube-platform/backend/modules/workspace"
	"github.com/idekube-project/idekube-platform/backend/plugins/network/store"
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
	Rules []Rule `json:"rules" maxItems:"100" doc:"The platform's rules, read in order before those of workers and then of workspaces: the first rule about some traffic decides. Workspaces are reached by nothing else and reach anything else."`
}

func (s Settings) Validate() error {
	for i, r := range s.Rules {
		if err := r.check(); err != nil {
			return fmt.Errorf("rules[%d]: %w", i, err)
		}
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

var Section = settings.New(Name, "Network", func() Settings { return Settings{Rules: []Rule{}} })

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

type Network struct {
	d          *module.Deps
	workspaces *workspace.Workspaces
}

func New(d *module.Deps, p *modules.Platform) *module.Module {
	n := &Network{d: d, workspaces: p.Workspaces}
	owned, err := fs.Sub(migrations, "migrations")
	if err != nil {
		panic(err)
	}
	p.Workspaces.Contribute(workspace.Contribution{Plugin: Name, Key: Name, Spec: n.spec})
	// Every running workspace takes the administrators' rules at once.
	d.Settings.OnUpdate(Section.Name(), func(ctx context.Context, tx *db.Tx, _, _ any) error {
		return p.Workspaces.ReapplyRunning(ctx, tx)
	})
	return &module.Module{
		Name:    Name,
		Actions: []string{"network.update", "network.worker"},
		Plugin: &plugin.Info{
			Title:       "Network",
			Description: "Keeps workspaces from reaching each other, and what else the rules of administrators and workspaces say, where the cluster enforces NetworkPolicy.",
		},
		Migrations: owned,
		Routes:     n.routes,
		Settings:   []settings.Entry{Section},
	}
}

// spec restricts the network of a workspace by the rules that apply to it:
// the platform's, its worker's, then its own.
func (n *Network) spec(ctx context.Context, q db.DBTX, ws workspace.Workspace, spec *workerv1.WorkspaceSpec) error {
	ofWorker, err := workerRules(ctx, q, ws.Workspace.WorkerID)
	if err != nil {
		return err
	}
	own, err := store.New(q).ListRules(ctx, ws.Workspace.ID)
	if err != nil {
		return err
	}
	allows := make([]Allow, len(own))
	for i, r := range own {
		allows[i] = Allow{Protocol: r.Protocol, Ports: r.Ports, Workspace: deref(r.PeerWorkspaceID)}
	}
	spec.Network = compile(slices.Concat(Section.Of(n.d.Settings).Rules, ofWorker), allows, ws.Workspace.TeamID.String())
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
