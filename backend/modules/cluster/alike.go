package cluster

import (
	"context"
	"net/http"
	"slices"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/audit"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/modules/cluster/store"
	"github.com/idekube-project/idekube-platform/backend/modules/network"
	"github.com/idekube-project/idekube-platform/backend/modules/variable"
	"github.com/idekube-project/idekube-platform/backend/modules/workspace"
)

// What a workspace has of its own, its variables and who reaches it, a
// cluster has of every node alike: it is read of the first one and set of
// all of them, and a node added is given the first one's.

// alike gives a node added to a cluster the variables and rules of its first.
func (c *Clusters) alike(ctx context.Context, tx *db.Tx, actor *authz.Principal, first string, to workspace.Workspace) error {
	variables, err := c.variables.Of(ctx, tx, first)
	if err != nil {
		return err
	}
	for _, v := range variables {
		if _, err := c.variables.Set(audit.WithTeam(ctx, to.Workspace.TeamID), tx, actor, to.Workspace.ID, v.Name, v.Value); err != nil {
			return err
		}
	}
	of, err := c.workspaces.Get(ctx, tx, first)
	if err != nil {
		return err
	}
	reached, err := c.network.Of(ctx, tx, of)
	if err != nil || len(reached.Rules) == 0 {
		return err
	}
	rules := make([]network.AllowIn, len(reached.Rules))
	for i, r := range reached.Rules {
		rules[i] = network.AllowIn{Protocol: r.Protocol, Ports: r.Ports, Peer: r.Peer, Note: r.Note}
	}
	return c.network.Set(ctx, tx, actor, to, rules)
}

type ClusterVariablePath struct {
	ClusterPath
	Name string `path:"name" maxLength:"128"`
}

func (c *Clusters) alikeRoutes(a *api.API) {
	op := func(method, path, id string) api.Op { return api.Operation(method, path, id, "clusters") }
	readScope := api.Scoped("clusters:read", workspace.Read, workspace.Maintain, workspace.Manage)
	writeScope := api.Scoped("clusters:write", workspace.Manage)

	api.Register(a, op(http.MethodGet, "/v1/clusters/{cluster_id}/variables", "list_cluster_variables"), writeScope,
		func(ctx context.Context, r *api.Request, in *ClusterPath) (*api.Body[[]variable.VariableOut], error) {
			// Values may be secrets: only those who may change the cluster see them.
			_, nodes, err := c.held(ctx, r.Tx, r.Actor, in.ClusterID, false)
			if err != nil {
				return nil, err
			}
			if _, err := c.workspaces.Find(ctx, r.Tx, r.Actor, nodes[0], true); err != nil {
				return nil, err
			}
			out, err := c.variables.Of(ctx, r.Tx, nodes[0])
			return api.Reply(out), err
		})

	api.Register(a, op(http.MethodPut, "/v1/clusters/{cluster_id}/variables/{name}", "set_cluster_variable"), writeScope,
		func(ctx context.Context, r *api.Request, in *struct {
			ClusterVariablePath
			Body variable.VariableIn
		},
		) (*api.Body[variable.VariableOut], error) {
			cluster, nodes, err := c.held(ctx, r.Tx, r.Actor, in.ClusterID, true)
			if err != nil {
				return nil, err
			}
			var out variable.VariableOut
			varCtx := audit.WithTeam(ctx, cluster.TeamID)
			for _, id := range nodes {
				if out, err = c.variables.Set(varCtx, r.Tx, r.Actor, id, in.Name, in.Body.Value); err != nil {
					return nil, err
				}
			}
			return api.Reply(out), nil
		})

	api.Register(a, op(http.MethodDelete, "/v1/clusters/{cluster_id}/variables/{name}", "delete_cluster_variable"), writeScope,
		func(ctx context.Context, r *api.Request, in *ClusterVariablePath) (*struct{}, error) {
			cluster, nodes, err := c.held(ctx, r.Tx, r.Actor, in.ClusterID, true)
			if err != nil {
				return nil, err
			}
			varCtx := audit.WithTeam(ctx, cluster.TeamID)
			for _, id := range nodes {
				if err := c.variables.Unset(varCtx, r.Tx, r.Actor, id, in.Name); err != nil {
					return nil, err
				}
			}
			return nil, nil
		})

	api.Register(a, op(http.MethodGet, "/v1/clusters/{cluster_id}/network", "get_cluster_network"), readScope,
		func(ctx context.Context, r *api.Request, in *ClusterPath) (*api.Body[network.NetworkOut], error) {
			_, nodes, err := c.held(ctx, r.Tx, r.Actor, in.ClusterID, false)
			if err != nil {
				return nil, err
			}
			return c.reached(ctx, r.Tx, nodes[0])
		})

	put := op(http.MethodPut, "/v1/clusters/{cluster_id}/network", "set_cluster_network")
	put.Description = "Set who of its team reaches every node of a cluster, besides each other and what administrators allow. It applies within a minute, without a restart."
	api.Register(a, put, writeScope,
		func(ctx context.Context, r *api.Request, in *struct {
			ClusterPath
			Body network.NetworkIn
		},
		) (*api.Body[network.NetworkOut], error) {
			_, nodes, err := c.held(ctx, r.Tx, r.Actor, in.ClusterID, true)
			if err != nil {
				return nil, err
			}
			for i, rule := range in.Body.Rules {
				if slices.Contains(nodes, rule.Peer) {
					return nil, apierr.Invalid("rules[%d].peer: the nodes of a cluster always reach each other", i)
				}
			}
			for _, id := range nodes {
				ws, err := c.workspaces.Get(ctx, r.Tx, id)
				if err != nil {
					return nil, err
				}
				if err := c.network.Set(ctx, r.Tx, r.Actor, ws, in.Body.Rules); err != nil {
					return nil, err
				}
			}
			return c.reached(ctx, r.Tx, nodes[0])
		})
}

// held returns the cluster and nodes actor may see, or with write change,
// its team and it locked.
func (c *Clusters) held(ctx context.Context, tx *db.Tx, actor *authz.Principal, id string, write bool) (store.ClusterCluster, []string, error) {
	cluster, err := c.get(ctx, tx, actor, id, write)
	if err != nil {
		return store.ClusterCluster{}, nil, err
	}
	if cluster.DeletedAt != nil {
		return cluster, nil, apierr.NotFound("not_found", "cluster not found")
	}
	nodes, err := c.nodes(ctx, tx, cluster.ID)
	if err == nil && len(nodes) == 0 {
		err = apierr.Conflict("conflict", "cluster has no remaining nodes")
	}
	return cluster, nodes, err
}

func (c *Clusters) reached(ctx context.Context, q db.DBTX, node string) (*api.Body[network.NetworkOut], error) {
	ws, err := c.workspaces.Get(ctx, q, node)
	if err != nil {
		return nil, err
	}
	out, err := c.network.Of(ctx, q, ws)
	return api.Reply(out), err
}
