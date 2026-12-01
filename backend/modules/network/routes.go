package network

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/audit"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/modules/network/store"
	workers "github.com/idekube-project/idekube-platform/backend/modules/worker"
	"github.com/idekube-project/idekube-platform/backend/modules/workspace"
)

// AllowIn lets workspaces of the team reach a workspace.
type AllowIn struct {
	Protocol string `json:"protocol" enum:"any,tcp,udp"`
	Ports    string `json:"ports" required:"false" maxLength:"11" doc:"A port or a range, e.g. 8000-8100; empty is every port."`
	Peer     string `json:"peer" maxLength:"16" doc:"team, every workspace of the team, or the ID of one of them."`
	Note     string `json:"note" required:"false" maxLength:"200"`
}

type AllowOut struct {
	Protocol string `json:"protocol" enum:"any,tcp,udp"`
	Ports    string `json:"ports"`
	Peer     string `json:"peer"`
	PeerName string `json:"peer_name" doc:"The name of the workspace peer is the ID of."`
	Note     string `json:"note"`
}

type NetworkIn struct {
	Rules []AllowIn `json:"rules" maxItems:"32"`
}

type NetworkOut struct {
	Isolation bool `json:"isolation" doc:"Whether workspaces are kept apart; if not, none of the rules applies."`
	// The rules read before the workspace's: the platform's, then its worker's.
	Platform []Rule     `json:"platform" doc:"The platform's rules, read first."`
	Worker   []Rule     `json:"worker" doc:"The rules of the workspace's worker, read next."`
	Rules    []AllowOut `json:"rules"`
	// Whether the workspace's worker enforces any of it.
	NetworkPolicies *workers.NetworkCheck `json:"network_policies,omitempty" doc:"Whether the workspace's worker enforces any of it, as it last checked."`
}

func (n *Network) out(ctx context.Context, q db.DBTX, ws workspace.Workspace) (*api.Body[NetworkOut], error) {
	out, err := n.Of(ctx, q, ws)
	if err != nil {
		return nil, err
	}
	return api.Reply(out), nil
}

// Of is how a workspace is reached. Of and Set serve the routes and the
// modules that change the workspaces they manage, which have authorized
// actor.
func (n *Network) Of(ctx context.Context, q db.DBTX, ws workspace.Workspace) (NetworkOut, error) {
	id := ws.Workspace.ID
	own, err := store.New(q).ListRules(ctx, id)
	if err != nil {
		return NetworkOut{}, err
	}
	ofWorker, err := workerRules(ctx, q, ws.Workspace.WorkerID)
	if err != nil {
		return NetworkOut{}, err
	}
	inventory, err := workers.InventoryOf(ws.Worker.Inventory)
	if err != nil {
		return NetworkOut{}, err
	}
	cfg := Section.Of(n.d.Settings)
	out := NetworkOut{Isolation: cfg.Isolation, Platform: cfg.Rules, Worker: ofWorker, Rules: make([]AllowOut, len(own)), NetworkPolicies: inventory.NetworkPolicies}
	for i, r := range own {
		peer := PeerTeam
		if r.PeerWorkspaceID != nil {
			peer = *r.PeerWorkspaceID
		}
		out.Rules[i] = AllowOut{Protocol: r.Protocol, Ports: r.Ports, Peer: peer, PeerName: deref(r.PeerName), Note: r.Note}
	}
	return out, nil
}

// Set has a workspace reached as rules say, besides what administrators
// allow; it applies without a restart.
func (n *Network) Set(ctx context.Context, tx *db.Tx, actor *authz.Principal, ws workspace.Workspace, rules []AllowIn) error {
	q := store.New(tx)
	if err := q.ClearRules(ctx, ws.Workspace.ID); err != nil {
		return err
	}
	allows := make([]Allow, len(rules))
	for i, rule := range rules {
		field := fmt.Sprintf("rules[%d]", i)
		if err := protocolPorts(rule.Protocol, rule.Ports); err != nil {
			return apierr.Invalid("%s: %v", field, err)
		}
		peer, err := n.peer(ctx, tx, ws, field, rule.Peer)
		if err != nil {
			return err
		}
		allows[i] = Allow{Protocol: rule.Protocol, Ports: rule.Ports, Workspace: deref(peer)}
		if err := q.AddRule(ctx, store.AddRuleParams{
			WorkspaceID: ws.Workspace.ID, Position: int32(i), Protocol: rule.Protocol, Ports: rule.Ports,
			PeerWorkspaceID: peer, Note: rule.Note,
		}); err != nil {
			return err
		}
	}
	if cfg := Section.Of(n.d.Settings); cfg.Isolation {
		ofWorker, err := workerRules(ctx, tx, ws.Workspace.WorkerID)
		if err != nil {
			return err
		}
		if _, err := compile(slices.Concat(cfg.Rules, ofWorker), allows, ws.Workspace.TeamID.String()); err != nil {
			return err
		}
	}
	if err := n.workspaces.Reapply(ctx, tx, ws.Workspace.ID); err != nil {
		return err
	}
	return n.d.Audit.Record(audit.WithTeam(ctx, ws.Workspace.TeamID), tx, actor, "network.update", ws.Workspace.ID, audit.Detail{"rules": len(rules)})
}

func (n *Network) routes(a *api.API) {
	op := func(method, path, id string) api.Op { return api.Operation(method, path, id, "network") }

	api.Register(a, op(http.MethodGet, "/v1/workspaces/{workspace_id}/network", "get_workspace_network"),
		api.Scoped("workspaces:read", workspace.Read, workspace.Maintain, workspace.Manage),
		func(ctx context.Context, r *api.Request, in *workspace.WorkspacePath) (*api.Body[NetworkOut], error) {
			ws, err := n.workspaces.Find(ctx, r.Tx, r.Actor, in.WorkspaceID, false)
			if err != nil {
				return nil, err
			}
			return n.out(ctx, r.Tx, ws)
		})

	put := op(http.MethodPut, "/v1/workspaces/{workspace_id}/network", "set_workspace_network")
	put.Description = "Set who of its team reaches a workspace, besides what administrators allow. It applies within a minute, without a restart."
	api.Register(a, put, api.Scoped("workspaces:write", workspace.Manage),
		func(ctx context.Context, r *api.Request, in *struct {
			workspace.WorkspacePath
			Body NetworkIn
		},
		) (*api.Body[NetworkOut], error) {
			ws, err := n.workspaces.Act(ctx, r.Tx, r.Actor, in.WorkspaceID)
			if err != nil {
				return nil, err
			}
			if err := n.Set(ctx, r.Tx, r.Actor, ws, in.Body.Rules); err != nil {
				return nil, err
			}
			return n.out(ctx, r.Tx, ws)
		})

	api.Register(a, op(http.MethodGet, "/v1/network/workers", "list_network_workers"), api.Require(workers.Read),
		func(ctx context.Context, r *api.Request, _ *struct{}) (*api.Body[[]WorkerNetworkOut], error) {
			rows, err := store.New(r.Tx).ListWorkers(ctx)
			if err != nil {
				return nil, err
			}
			out := make([]WorkerNetworkOut, len(rows))
			for i, row := range rows {
				inventory, err := workers.InventoryOf(row.Inventory)
				if err != nil {
					return nil, err
				}
				out[i] = WorkerNetworkOut{ID: row.ID, Name: row.Name, Title: row.Title, NetworkPolicies: inventory.NetworkPolicies, Rules: []Rule{}}
				if err := json.Unmarshal(row.Rules, &out[i].Rules); err != nil {
					return nil, err
				}
			}
			return api.Reply(out), nil
		})

	setWorker := op(http.MethodPut, "/v1/network/workers/{worker_id}", "set_network_worker")
	setWorker.Description = "Set the rules of a worker, read after the platform's and before those of the worker's workspaces. Its running workspaces take them within a minute."
	api.Register(a, setWorker, api.Require(workers.Manage),
		func(ctx context.Context, r *api.Request, in *struct {
			WorkerID uuid.UUID `path:"worker_id"`
			Body     struct {
				Rules []Rule `json:"rules" maxItems:"100"`
			}
		},
		) (*api.Body[[]Rule], error) {
			if err := checked(in.Body.Rules); err != nil {
				return nil, apierr.Invalid("%v", err)
			}
			if cfg := Section.Of(n.d.Settings); cfg.Isolation {
				if _, err := compile(slices.Concat(cfg.Rules, in.Body.Rules), nil, ""); err != nil {
					return nil, err
				}
			}
			raw, err := json.Marshal(in.Body.Rules)
			if err != nil {
				return nil, err
			}
			err = store.New(r.Tx).SetWorkerRules(ctx, store.SetWorkerRulesParams{WorkerID: in.WorkerID, Rules: raw})
			if db.IsForeignKeyViolation(err) {
				return nil, apierr.NotFound("not_found", "worker not found")
			}
			if err != nil {
				return nil, err
			}
			if err := n.workspaces.ReapplyWorker(ctx, r.Tx, in.WorkerID); err != nil {
				return nil, err
			}
			if err := n.d.Audit.Record(ctx, r.Tx, r.Actor, "network.worker", in.WorkerID.String(), audit.Detail{"rules": len(in.Body.Rules)}); err != nil {
				return nil, err
			}
			return api.Reply(in.Body.Rules), nil
		})
}

// WorkerNetworkOut is a worker as the network sees it: whether it enforces
// network policies, and its rules.
type WorkerNetworkOut struct {
	ID              uuid.UUID             `json:"id"`
	Name            string                `json:"name"`
	Title           string                `json:"title"`
	NetworkPolicies *workers.NetworkCheck `json:"network_policies,omitempty" doc:"Whether it enforces NetworkPolicy, as it last checked."`
	Rules           []Rule                `json:"rules"`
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
