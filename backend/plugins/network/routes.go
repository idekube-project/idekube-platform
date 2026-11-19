package network

import (
	"context"
	"fmt"
	"net/http"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/modules/audit"
	"github.com/idekube-project/idekube-platform/backend/modules/workspace"
	"github.com/idekube-project/idekube-platform/backend/plugins/network/store"
)

// AllowIn lets workspaces of the team reach a workspace.
type AllowIn struct {
	Protocol string `json:"protocol" enum:"any,tcp,udp"`
	Ports    string `json:"ports" maxLength:"11" doc:"A port or a range, e.g. 8000-8100; empty is every port."`
	Peer     string `json:"peer" maxLength:"16" doc:"team, every workspace of the team, or the ID of one of them."`
	Note     string `json:"note" maxLength:"200"`
}

type AllowOut struct {
	Protocol string `json:"protocol" enum:"any,tcp,udp"`
	Ports    string `json:"ports"`
	Peer     string `json:"peer"`
	// The name of the workspace peer is the ID of.
	PeerName string `json:"peer_name" doc:"The name of the workspace peer is the ID of."`
	Note     string `json:"note"`
}

type NetworkIn struct {
	Rules []AllowIn `json:"rules" maxItems:"32"`
}

type NetworkOut struct {
	// The administrators' rules, read before the workspace's.
	Admin []Rule     `json:"admin" doc:"The administrators' rules, read before the workspace's."`
	Rules []AllowOut `json:"rules"`
}

func (n *Network) out(ctx context.Context, q db.DBTX, id string) (*api.Body[NetworkOut], error) {
	own, err := store.New(q).ListRules(ctx, id)
	if err != nil {
		return nil, err
	}
	out := NetworkOut{Admin: Section.Get().Rules, Rules: make([]AllowOut, len(own))}
	for i, r := range own {
		peer := PeerTeam
		if r.PeerWorkspaceID != nil {
			peer = *r.PeerWorkspaceID
		}
		out.Rules[i] = AllowOut{Protocol: r.Protocol, Ports: r.Ports, Peer: peer, PeerName: deref(r.PeerName), Note: r.Note}
	}
	return api.Reply(out), nil
}

func (n *Network) routes(a *api.API) {
	op := func(method, path, id string) api.Op { return api.Operation(method, path, id, "network") }

	api.Register(a, op(http.MethodGet, "/v1/workspaces/{workspace_id}/network", "get_workspace_network"), api.Authenticated,
		func(ctx context.Context, r *api.Request, in *workspace.WorkspacePath) (*api.Body[NetworkOut], error) {
			ws, err := n.workspaces.Find(ctx, r.Tx, r.Actor, in.WorkspaceID, false)
			if err != nil {
				return nil, err
			}
			return n.out(ctx, r.Tx, ws.Workspace.ID)
		})

	put := op(http.MethodPut, "/v1/workspaces/{workspace_id}/network", "set_workspace_network")
	put.Description = "Set who of its team reaches a workspace, besides what administrators allow. It applies within a minute, without a restart."
	api.Register(a, put, api.Authenticated,
		func(ctx context.Context, r *api.Request, in *struct {
			workspace.WorkspacePath
			Body NetworkIn
		},
		) (*api.Body[NetworkOut], error) {
			ws, err := n.workspaces.Find(ctx, r.Tx, r.Actor, in.WorkspaceID, true)
			if err != nil {
				return nil, err
			}
			q := store.New(r.Tx)
			if err := q.ClearRules(ctx, ws.Workspace.ID); err != nil {
				return nil, err
			}
			for i, rule := range in.Body.Rules {
				field := fmt.Sprintf("rules[%d]", i)
				if err := protocolPorts(rule.Protocol, rule.Ports); err != nil {
					return nil, apierr.Invalid("%s: %v", field, err)
				}
				peer, err := n.peer(ctx, r.Tx, ws, field, rule.Peer)
				if err != nil {
					return nil, err
				}
				if err := q.AddRule(ctx, store.AddRuleParams{
					WorkspaceID: ws.Workspace.ID, Position: int32(i), Protocol: rule.Protocol, Ports: rule.Ports,
					PeerWorkspaceID: peer, Note: rule.Note,
				}); err != nil {
					return nil, err
				}
			}
			if err := n.workspaces.Reapply(ctx, r.Tx, ws.Workspace.ID); err != nil {
				return nil, err
			}
			if err := audit.Record(ctx, r.Tx, r.Actor, "network.update", ws.Workspace.ID, audit.Detail{"rules": len(in.Body.Rules)}); err != nil {
				return nil, err
			}
			return n.out(ctx, r.Tx, ws.Workspace.ID)
		})
}

// peer is the workspace the rule at field of ws names, nil for its whole team.
func (n *Network) peer(ctx context.Context, tx *db.Tx, ws workspace.Workspace, field, given string) (*string, error) {
	if given == PeerTeam {
		return nil, nil
	}
	other, err := n.workspaces.Get(ctx, tx, given)
	switch {
	case db.IsNotFound(err) || err == nil && (other.Workspace.TeamID != ws.Workspace.TeamID || other.Workspace.DeletedAt != nil):
		return nil, apierr.Invalid("%s.peer: %q is neither team nor a workspace of the team", field, given)
	case err != nil:
		return nil, err
	case other.Workspace.ID == ws.Workspace.ID:
		return nil, apierr.Invalid("%s.peer: a workspace always reaches itself", field)
	}
	return &other.Workspace.ID, nil
}
