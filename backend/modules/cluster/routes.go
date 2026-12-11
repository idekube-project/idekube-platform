package cluster

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/audit"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/security"
	"github.com/idekube-project/idekube-platform/backend/modules/cluster/store"
	"github.com/idekube-project/idekube-platform/backend/modules/storage"
	"github.com/idekube-project/idekube-platform/backend/modules/team"
	"github.com/idekube-project/idekube-platform/backend/modules/workspace"
)

// A cluster is its nodes': whoever may change those may change it.
var override = team.Override{Read: workspace.Read, Manage: workspace.Manage}

type ClusterCreate struct {
	Name        string    `json:"name" minLength:"1" maxLength:"100"`
	Description string    `json:"description" required:"false"`
	TemplateID  uuid.UUID `json:"template_id"`
	Size        int64     `json:"size" minimum:"2" maximum:"64" doc:"How many nodes, each a workspace of the template."`
	// What each node runs with; unset values fall back to the template.
	CPUm        *int64                          `json:"cpu_m,omitempty" nullable:"true" minimum:"100" maximum:"1048576"`
	MemoryMB    *int64                          `json:"memory_mb,omitempty" nullable:"true" minimum:"128" maximum:"16777216"`
	GPU         *int64                          `json:"gpu,omitempty" nullable:"true" minimum:"0" maximum:"64"`
	Accelerator string                          `json:"accelerator" required:"false"`
	Devices     *[]workspace.AcceleratorRequest `json:"devices,omitempty" nullable:"true" maxItems:"16" doc:"Accelerator devices of each node; replaces gpu and accelerator when set."`
	ShmMB       *int64                          `json:"shm_mb,omitempty" nullable:"true" minimum:"0" maximum:"16777216" doc:"Size of each node's /dev/shm; unset takes the template's, within the memory limit."`
	StorageMB   *int64                          `json:"storage_mb,omitempty" nullable:"true" minimum:"64" maximum:"1073741824" doc:"Size of each node's home volume."`
	VolumeClass string                          `json:"volume_class" required:"false" doc:"Class of each node's home volume; empty takes the default."`
	AutoUpgrade *bool                           `json:"auto_upgrade,omitempty" nullable:"true" doc:"Whether its nodes take the revision their template publishes when it starts; the default."`
	// Stopped whole once no node was used for this long.
	IdleTimeoutS *int64                  `json:"idle_timeout_s,omitempty" nullable:"true" minimum:"0" maximum:"2147483647" doc:"Stopped whole once no node was used for this long; unset takes the platform's default for workspaces, 0 never."`
	Mounts       []storage.Mount         `json:"mounts" required:"false" maxItems:"16" doc:"Shared volumes of the team every node mounts, e.g. at /shared."`
	Extensions   workspace.Asked         `json:"extensions,omitempty" required:"false" doc:"What to ask of plugins that are on for each node, by their keys; nodes added later are asked the same."`
	Start        *bool                   `json:"start,omitempty" nullable:"true" doc:"Start it right away; the default."`
	TeamID       api.Nullable[uuid.UUID] `json:"team_id,omitzero" doc:"Defaults to the caller's personal team."`
	WorkerID     api.Nullable[uuid.UUID] `json:"worker_id,omitzero" doc:"The worker to run it on; unset places it where every node fits."`
}

// ClusterUpdate changes a cluster whole: what is set of a node is set of
// every node.
type ClusterUpdate struct {
	Name         *string                         `json:"name,omitempty" nullable:"true" minLength:"1" maxLength:"100"`
	Description  *string                         `json:"description,omitempty" nullable:"true"`
	Size         *int64                          `json:"size,omitempty" nullable:"true" minimum:"2" maximum:"64" doc:"How many nodes. Those added are made like node-0, those removed are the last ones, with their homes; the others go on as they are, without restarting."`
	CPUm         *int64                          `json:"cpu_m,omitempty" nullable:"true" minimum:"100" maximum:"1048576" doc:"Of each node. Nodes that run restart, together."`
	MemoryMB     *int64                          `json:"memory_mb,omitempty" nullable:"true" minimum:"128" maximum:"16777216" doc:"Of each node. Nodes that run restart, together."`
	GPU          *int64                          `json:"gpu,omitempty" nullable:"true" minimum:"0" maximum:"64" doc:"Of each node. Nodes that run restart, together."`
	Accelerator  *string                         `json:"accelerator,omitempty" nullable:"true" doc:"Of each node. Nodes that run restart, together."`
	Devices      *[]workspace.AcceleratorRequest `json:"devices,omitempty" nullable:"true" maxItems:"16" doc:"Of each node; replaces gpu and accelerator when set. Nodes that run restart, together."`
	ShmMB        *int64                          `json:"shm_mb,omitempty" nullable:"true" minimum:"0" maximum:"16777216" doc:"Of each node. Nodes that run restart, together."`
	IdleTimeoutS *int64                          `json:"idle_timeout_s,omitempty" nullable:"true" minimum:"0" maximum:"2147483647" doc:"Stopped whole once no node was used for this long; 0 never."`
	AutoUpgrade  *bool                           `json:"auto_upgrade,omitempty" nullable:"true" doc:"Whether its nodes take the revision their template publishes when it starts."`
	// A pointer, so that leaving it out keeps the mounts and an empty list
	// unmounts them.
	Mounts *[]storage.Mount `json:"mounts,omitempty" nullable:"true" maxItems:"16" doc:"The shared volumes every node is to mount besides its home; those left out are unmounted. Nodes that run restart, together."`
}

type NodeOut struct {
	WorkspaceID   string `json:"workspace_id"`
	Rank          int32  `json:"rank"`
	Name          string `json:"name"`
	Phase         string `json:"phase"`
	StatusMessage string `json:"status_message"`
}

type ClusterOut struct {
	ID     string    `json:"id"`
	TeamID uuid.UUID `json:"team_id"`
	team.Belonging
	CreatedBy    *uuid.UUID `json:"created_by"`
	Name         string     `json:"name"`
	WorkerID     uuid.UUID  `json:"worker_id"`
	Desired      string     `json:"desired" enum:"running,stopped"`
	Phase        string     `json:"phase" enum:"starting,running,degraded,unreachable,stopping,stopped,failed,unschedulable,deleting" doc:"From its nodes': running once all of them run; degraded when a node stopped while desired running; unschedulable when it was stopped for not getting room for all of them in time."`
	StopReason   string     `json:"stop_reason" doc:"Why the platform last stopped it: unschedulable, idle or node, when one of its nodes was stopped; empty when someone did."`
	Description  string     `json:"description"`
	IdleTimeoutS int32      `json:"idle_timeout_s"`
	// What each node runs with, as node-0 does.
	CPUm        int32                          `json:"cpu_m" doc:"What each node runs with."`
	MemoryMB    int32                          `json:"memory_mb" doc:"What each node runs with."`
	GPU         int32                          `json:"gpu" doc:"What each node runs with."`
	Accelerator string                         `json:"accelerator" doc:"What each node runs with."`
	Devices     []workspace.AcceleratorRequest `json:"devices" doc:"Accelerator devices each node runs with."`
	ShmMB       int32                          `json:"shm_mb" doc:"What each node runs with."`
	AutoUpgrade bool                           `json:"auto_upgrade"`
	CreatedAt   time.Time                      `json:"created_at"`
	StartedAt   *time.Time                     `json:"started_at"`
	Mounts      []storage.Mount                `json:"mounts" doc:"The shared volumes every node mounts besides its home."`
	Nodes       []NodeOut                      `json:"nodes"`
}

// phase is how a cluster fares, from its nodes.
func phase(c store.ClusterCluster, nodes []NodeOut) string {
	return string(DerivePhase(c, nodes))
}

func describe(ctx context.Context, q db.DBTX, clusters ...store.ClusterCluster) ([]ClusterOut, error) {
	ids := make([]string, len(clusters))
	for i, c := range clusters {
		ids[i] = c.ID
	}
	rows, err := store.New(q).Nodes(ctx, ids)
	if err != nil {
		return nil, err
	}
	nodes := map[string][]NodeOut{}
	// Every node runs with the same as the first.
	first := map[string]store.NodesRow{}
	for _, r := range rows {
		if _, ok := first[r.ClusterID]; !ok {
			first[r.ClusterID] = r
		}
		nodes[r.ClusterID] = append(nodes[r.ClusterID], NodeOut{
			WorkspaceID: r.WorkspaceID, Rank: r.Rank, Name: r.Name, Phase: r.Phase, StatusMessage: r.StatusMessage,
		})
	}
	mounted, err := store.New(q).Mounts(ctx, ids)
	if err != nil {
		return nil, err
	}
	mounts := make(map[string][]storage.Mount, len(ids))
	for _, id := range ids {
		mounts[id] = []storage.Mount{}
	}
	for _, m := range mounted {
		mounts[m.ClusterID] = append(mounts[m.ClusterID], storage.Mount{VolumeID: m.VolumeID, MountPath: m.MountPath, SubPath: m.SubPath, ReadOnly: m.ReadOnly})
	}
	teams := make([]uuid.UUID, len(clusters))
	for i, c := range clusters {
		teams[i] = c.TeamID
	}
	belongs, err := team.Belongings(ctx, q, teams)
	if err != nil {
		return nil, err
	}
	out := make([]ClusterOut, len(clusters))
	for i, c := range clusters {
		of := nodes[c.ID]
		if of == nil {
			of = []NodeOut{}
		}
		n := first[c.ID]
		out[i] = ClusterOut{
			ID: c.ID, TeamID: c.TeamID, CreatedBy: c.CreatedBy, Name: c.Name, Description: c.Description, WorkerID: c.WorkerID,
			Desired: c.Desired, Phase: phase(c, of), StopReason: c.StopReason, IdleTimeoutS: c.IdleTimeoutS, CreatedAt: c.CreatedAt,
			StartedAt: c.StartedAt, Mounts: mounts[c.ID], Nodes: of,
			CPUm: n.CPUm, MemoryMB: n.MemoryMB, GPU: n.GPU, Accelerator: n.Accelerator,
			Devices: workspace.DecodeAccelerators(n.Accelerators, n.Accelerator, n.GPU), ShmMB: n.ShmMB, AutoUpgrade: n.AutoUpgrade,
			Belonging: belongs[c.TeamID],
		}
	}
	return out, nil
}

func reply(ctx context.Context, q db.DBTX, c store.ClusterCluster, err error) (*api.Body[ClusterOut], error) {
	if err != nil {
		return nil, err
	}
	out, err := describe(ctx, q, c)
	if err != nil {
		return nil, err
	}
	return api.Reply(out[0]), nil
}

func (c *Clusters) fetch(ctx context.Context, tx *db.Tx, actor *authz.Principal, id string, write bool, ov team.Override) (store.ClusterCluster, error) {
	cl, err := team.Fetch(ctx, tx, c.teams, actor, write, ov, "cluster",
		func(lock bool) (store.ClusterCluster, error) {
			if lock {
				return store.New(tx).LockCluster(ctx, id)
			}
			return store.New(tx).GetCluster(ctx, id)
		},
		func(cl store.ClusterCluster) team.Held { return team.Held{Team: cl.TeamID, Creator: cl.CreatedBy} })
	if write && apierr.IsNotFound(err) && cl.ID != "" && (actor.Can(workspace.Read) || actor.Can(workspace.Maintain)) {
		return cl, apierr.Forbidden("forbidden", "only its creator, a team admin or %s may change this cluster", ov.Manage)
	}
	return cl, err
}

// get returns a cluster actor may see; to change it, pass write, which
// locks its team, then it.
func (c *Clusters) get(ctx context.Context, tx *db.Tx, actor *authz.Principal, id string, write bool) (store.ClusterCluster, error) {
	return c.fetch(ctx, tx, actor, id, write, workspace.ReadOverride(actor))
}

// maintain returns a cluster actor may start, stop or delete, locked with its team.
func (c *Clusters) maintain(ctx context.Context, tx *db.Tx, actor *authz.Principal, id string) (store.ClusterCluster, error) {
	return c.fetch(ctx, tx, actor, id, true, workspace.MaintainOverride(actor))
}

// create makes a cluster of stopped nodes, placed where all of them fit,
// then starts it unless asked not to.
func (c *Clusters) create(ctx context.Context, tx *db.Tx, actor *authz.Principal, teamID uuid.UUID, in ClusterCreate) (store.ClusterCluster, error) {
	if err := workspace.ValidateName(in.Name); err != nil {
		return store.ClusterCluster{}, err
	}
	if most := Section.Of(c.d.Settings).MaxSize; in.Size > int64(most) {
		return store.ClusterCluster{}, apierr.Invalid("size: a cluster has at most %d nodes", most)
	}
	if err := team.MayCreate(ctx, tx, actor, teamID, override.Manage); err != nil {
		return store.ClusterCluster{}, err
	}
	if _, err := c.teams.Lock(ctx, tx, teamID); err != nil {
		return store.ClusterCluster{}, err
	}
	if err := team.MayCreate(ctx, tx, actor, teamID, override.Manage); err != nil {
		return store.ClusterCluster{}, err
	}
	if in.Extensions == nil {
		in.Extensions = workspace.Asked{}
	}
	asked, err := json.Marshal(in.Extensions)
	if err != nil {
		return store.ClusterCluster{}, err
	}
	id := security.ShortID()
	key, public, err := c.keyPair(id)
	if err != nil {
		return store.ClusterCluster{}, err
	}
	never, stopped := int64(0), false
	node := workspace.WorkspaceCreate{
		Description: in.Description, TemplateID: in.TemplateID, CPUm: in.CPUm, MemoryMB: in.MemoryMB, GPU: in.GPU,
		Accelerator: in.Accelerator, Devices: in.Devices, ShmMB: in.ShmMB, StorageMB: in.StorageMB, VolumeClass: in.VolumeClass,
		IdleTimeoutS: &never, Start: &stopped, AutoUpgrade: in.AutoUpgrade, WorkerID: in.WorkerID, Group: in.Size,
		Volumes: in.Mounts, Extensions: in.Extensions, TeamID: api.Nullable[uuid.UUID]{Value: teamID, Valid: true},
	}
	var cluster store.ClusterCluster
	q := store.New(tx)
	for rank := range int32(in.Size) {
		node.Name = fmt.Sprintf("%s-node-%d", in.Name, rank)
		node.Group = in.Size - int64(rank)
		ws, err := c.workspaces.Create(ctx, tx, actor, teamID, node)
		if err != nil {
			return cluster, err
		}
		if rank == 0 {
			// The others go where the first one went.
			node.WorkerID = api.Nullable[uuid.UUID]{Value: ws.Workspace.WorkerID, Valid: true}
			idle, err := c.workspaces.IdleTimeout(ctx, tx, teamID, in.IdleTimeoutS)
			if err != nil {
				return cluster, err
			}
			made := store.CreateClusterParams{
				ID: id, TeamID: teamID, CreatedBy: &actor.ID, Name: in.Name, Size: int32(in.Size),
				WorkerID: ws.Workspace.WorkerID, Desired: "stopped", IdleTimeoutS: idle, SshKey: key, SshPublic: public,
				Extensions: asked, Description: in.Description,
			}
			cluster, err = q.CreateCluster(ctx, made)
			if err != nil {
				return cluster, err
			}
		}
		if err := q.AddMember(ctx, store.AddMemberParams{ClusterID: id, WorkspaceID: ws.Workspace.ID, Rank: rank}); err != nil {
			return cluster, err
		}
	}
	if err := c.d.Audit.Record(audit.WithTeam(ctx, teamID), tx, actor, "cluster.create", id, audit.Detail{"name": in.Name, "size": in.Size}); err != nil {
		return cluster, err
	}
	if in.Start != nil && !*in.Start {
		return cluster, nil
	}
	return c.start(ctx, tx, actor, cluster)
}

func (c *Clusters) nodes(ctx context.Context, q db.DBTX, id string) ([]string, error) {
	rows, err := store.New(q).Nodes(ctx, []string{id})
	ids := make([]string, len(rows))
	for i, r := range rows {
		ids[i] = r.WorkspaceID
	}
	return ids, err
}

// start starts every node of a stopped cluster, once its worker has room
// for all of them; the caller holds the team's lock, then the cluster's.
func (c *Clusters) start(ctx context.Context, tx *db.Tx, actor *authz.Principal, cluster store.ClusterCluster) (store.ClusterCluster, error) {
	if cluster.DeletedAt != nil {
		return cluster, apierr.NotFound("not_found", "cluster not found")
	}
	if Desired(cluster.Desired) == DesiredRunning {
		return cluster, nil
	}
	nodes, err := c.nodes(ctx, tx, cluster.ID)
	if err != nil {
		return cluster, err
	}
	if len(nodes) == 0 {
		return cluster, apierr.Conflict("conflict", "cluster has no remaining nodes")
	}
	if err := c.workspaces.Fits(ctx, tx, nodes[0], int64(len(nodes))); err != nil {
		return cluster, err
	}
	for _, id := range nodes {
		if _, err := c.workspaces.Start(ctx, tx, actor, id); err != nil {
			return cluster, err
		}
	}
	now := time.Now()
	cluster.Desired, cluster.StopReason, cluster.StartedAt = "running", "", &now
	if err := c.save(ctx, tx, cluster); err != nil {
		return cluster, err
	}
	return cluster, c.d.Audit.Record(audit.WithTeam(ctx, cluster.TeamID), tx, actor, "cluster.start", cluster.ID, audit.Detail{"name": cluster.Name})
}

// stop stops every node of a cluster, for reason when the platform does.
func (c *Clusters) stop(ctx context.Context, tx *db.Tx, actor *authz.Principal, cluster store.ClusterCluster, reason string) (store.ClusterCluster, error) {
	if cluster.DeletedAt != nil || Desired(cluster.Desired) == DesiredStopped {
		return cluster, nil
	}
	nodes, err := c.nodes(ctx, tx, cluster.ID)
	if err != nil {
		return cluster, err
	}
	for _, id := range nodes {
		// Its own reason is the cluster's: a node tells nobody on its own.
		if _, err := c.workspaces.Stop(ctx, tx, actor, id, Name); err != nil {
			return cluster, err
		}
	}
	cluster.Desired, cluster.StopReason = "stopped", reason
	if err := c.save(ctx, tx, cluster); err != nil {
		return cluster, err
	}
	return cluster, c.d.Audit.Record(audit.WithTeam(ctx, cluster.TeamID), tx, actor, "cluster.stop", cluster.ID, audit.Detail{"name": cluster.Name, "reason": reason})
}

func (c *Clusters) save(ctx context.Context, tx *db.Tx, cluster store.ClusterCluster) error {
	return store.New(tx).SetDesired(ctx, store.SetDesiredParams{
		ID: cluster.ID, Desired: cluster.Desired, StopReason: cluster.StopReason, StartedAt: cluster.StartedAt,
	})
}

// update changes a cluster and each of its nodes alike; a node is named
// after its cluster. Nodes that run restart to run with something else, or
// to mount other volumes; it then grows or shrinks.
func (c *Clusters) update(ctx context.Context, tx *db.Tx, actor *authz.Principal, cluster store.ClusterCluster, in ClusterUpdate) (store.ClusterCluster, error) {
	if cluster.DeletedAt != nil {
		return cluster, apierr.NotFound("not_found", "cluster not found")
	}
	if in.Name != nil {
		if err := workspace.ValidateName(*in.Name); err != nil {
			return cluster, err
		}
		cluster.Name = *in.Name
	}
	if in.Description != nil {
		cluster.Description = *in.Description
	}
	if in.IdleTimeoutS != nil {
		idle, err := c.workspaces.IdleTimeout(ctx, tx, cluster.TeamID, in.IdleTimeoutS)
		if err != nil {
			return cluster, err
		}
		cluster.IdleTimeoutS = idle
	}
	nodes, err := c.nodes(ctx, tx, cluster.ID)
	if err != nil {
		return cluster, err
	}
	if len(nodes) == 0 {
		return cluster, apierr.Conflict("conflict", "cluster has no remaining nodes")
	}
	for rank, id := range nodes {
		node := workspace.WorkspaceUpdate{
			Description: in.Description, CPUm: in.CPUm, MemoryMB: in.MemoryMB, GPU: in.GPU, Accelerator: in.Accelerator,
			Devices: in.Devices, ShmMB: in.ShmMB, AutoUpgrade: in.AutoUpgrade,
		}
		if in.Name != nil {
			name := fmt.Sprintf("%s-node-%d", cluster.Name, rank)
			node.Name = &name
		}
		if _, err := c.workspaces.Update(ctx, tx, actor, id, node); err != nil {
			return cluster, err
		}
	}
	if in.Mounts != nil {
		if err := c.mount(ctx, tx, actor, nodes, *in.Mounts); err != nil {
			return cluster, err
		}
	}
	if err := store.New(tx).SetCluster(ctx, store.SetClusterParams{
		ID: cluster.ID, Name: cluster.Name, Description: cluster.Description, IdleTimeoutS: cluster.IdleTimeoutS,
	}); err != nil {
		return cluster, err
	}
	detail := audit.Detail{"name": cluster.Name}
	if in.Size != nil && int(*in.Size) != len(nodes) {
		detail["size_from"], detail["size_to"] = len(nodes), *in.Size
		if cluster, err = c.resize(ctx, tx, actor, cluster, nodes, int(*in.Size)); err != nil {
			return cluster, err
		}
	}
	return cluster, c.d.Audit.Record(audit.WithTeam(ctx, cluster.TeamID), tx, actor, "cluster.update", cluster.ID, detail)
}

// resize adds nodes made like the first one, or removes the last ones, to
// have size of them; the caller holds the team's lock, then the cluster's.
// The nodes that stay go on as they are: they are told of the others while
// they run, and their pods are not made anew.
func (c *Clusters) resize(ctx context.Context, tx *db.Tx, actor *authz.Principal, cluster store.ClusterCluster, nodes []string, size int) (store.ClusterCluster, error) {
	if len(nodes) == 0 {
		return cluster, apierr.Conflict("conflict", "cluster has no remaining nodes")
	}
	if most := Section.Of(c.d.Settings).MaxSize; size > int(most) {
		return cluster, apierr.Invalid("size: a cluster has at most %d nodes", most)
	}
	q := store.New(tx)
	stay := nodes[:min(size, len(nodes))]
	for rank := len(nodes) - 1; rank >= size; rank-- {
		if err := q.DeleteMember(ctx, store.DeleteMemberParams{ClusterID: cluster.ID, Rank: int32(rank)}); err != nil {
			return cluster, err
		}
		if err := c.workspaces.Delete(ctx, tx, actor, nodes[rank]); err != nil {
			return cluster, err
		}
	}
	if size > len(nodes) && cluster.Desired == "running" {
		if err := c.workspaces.Fits(ctx, tx, nodes[0], int64(size-len(nodes))); err != nil {
			return cluster, err
		}
	}
	var asked workspace.Asked
	if err := json.Unmarshal(cluster.Extensions, &asked); err != nil {
		return cluster, err
	}
	for rank := len(nodes); rank < size; rank++ {
		ws, err := c.workspaces.CreateLike(ctx, tx, actor, nodes[0], workspace.WorkspaceCreate{
			Name: fmt.Sprintf("%s-node-%d", cluster.Name, rank), Extensions: asked,
		})
		if err != nil {
			return cluster, err
		}
		if err := q.AddMember(ctx, store.AddMemberParams{ClusterID: cluster.ID, WorkspaceID: ws.Workspace.ID, Rank: int32(rank)}); err != nil {
			return cluster, err
		}
		if err := c.alike(ctx, tx, actor, nodes[0], ws); err != nil {
			return cluster, err
		}
		if cluster.Desired == "running" {
			if _, err := c.workspaces.Start(ctx, tx, actor, ws.Workspace.ID); err != nil {
				return cluster, err
			}
		}
	}
	for _, id := range stay {
		if err := c.workspaces.Reapply(ctx, tx, id); err != nil {
			return cluster, err
		}
	}
	if err := c.workspaces.Reconfigure(ctx, tx, stay); err != nil {
		return cluster, err
	}
	cluster.Size = int32(size)
	return cluster, q.SetSize(ctx, store.SetSizeParams{ID: cluster.ID, Size: cluster.Size})
}

// mount has every node mount the volumes given besides its home.
func (c *Clusters) mount(ctx context.Context, tx *db.Tx, actor *authz.Principal, nodes []string, want []storage.Mount) error {
	for _, id := range nodes {
		mounts := slices.Clone(want)
		home, ok, err := storage.HomeOf(ctx, tx, id)
		if err != nil {
			return err
		}
		if ok {
			current, err := storage.Mounts(ctx, tx, id)
			if err != nil {
				return err
			}
			i := slices.IndexFunc(current, func(m storage.Mount) bool { return m.VolumeID == home.ID })
			if i >= 0 {
				mounts = append(mounts, current[i])
			}
		}
		if _, err := c.workspaces.SetMounts(ctx, tx, actor, id, mounts); err != nil {
			return err
		}
	}
	return nil
}

func (c *Clusters) delete(ctx context.Context, tx *db.Tx, actor *authz.Principal, cluster store.ClusterCluster) error {
	nodes, err := c.nodes(ctx, tx, cluster.ID)
	if err != nil {
		return err
	}
	q := store.New(tx)
	alreadyDeleting := cluster.DeletedAt != nil
	if len(nodes) == 0 {
		if err := q.DeleteCluster(ctx, cluster.ID); err != nil {
			return err
		}
	} else {
		if !alreadyDeleting {
			now := time.Now()
			if err := q.MarkClusterDeleting(ctx, store.MarkClusterDeletingParams{ID: cluster.ID, DeletedAt: &now}); err != nil {
				return err
			}
		}
		for _, id := range nodes {
			if err := c.workspaces.Delete(ctx, tx, actor, id); err != nil {
				return err
			}
		}
	}
	if alreadyDeleting {
		return nil
	}
	return c.d.Audit.Record(audit.WithTeam(ctx, cluster.TeamID), tx, actor, "cluster.delete", cluster.ID, audit.Detail{"name": cluster.Name})
}

type ClusterPath struct {
	ClusterID string `path:"cluster_id"`
}

func (c *Clusters) routes(a *api.API) {
	op := func(method, path, id string) api.Op { return api.Operation(method, path, id, "clusters") }
	readScope := api.Scoped("clusters:read", workspace.Read, workspace.Maintain, workspace.Manage)
	writeScope := api.Scoped("clusters:write", workspace.Manage)
	maintainScope := api.Scoped("clusters:write", workspace.Maintain, workspace.Manage)

	api.Register(a, op(http.MethodGet, "/v1/clusters", "list_clusters"), readScope,
		func(ctx context.Context, r *api.Request, in *struct {
			api.Paging
			Q      string    `query:"q"`
			All    bool      `query:"all" doc:"Every team's clusters instead of the caller's teams'; needs workspace:read, workspace:maintain or workspace:manage."`
			TeamID uuid.UUID `query:"team_id"`
		},
		) (*api.Body[api.Page[ClusterOut]], error) {
			filter := store.ListClustersParams{Q: in.Q, Lim: in.Limit, Off: in.Offset}
			if !in.All || !r.Actor.Can(workspace.Read) && !r.Actor.Can(workspace.Maintain) && !r.Actor.Can(workspace.Manage) {
				filter.Member = &r.Actor.ID
			}
			if in.TeamID != uuid.Nil {
				filter.TeamID = &in.TeamID
			}
			q := store.New(r.Tx)
			rows, err := q.ListClusters(ctx, filter)
			if err != nil {
				return nil, err
			}
			total := int64(len(rows))
			if in.Offset > 0 || int32(len(rows)) >= in.Limit {
				total, err = q.CountClusters(ctx, store.CountClustersParams{
					Member: filter.Member, TeamID: filter.TeamID, Q: filter.Q,
				})
				if err != nil {
					return nil, err
				}
			}
			items, err := describe(ctx, r.Tx, rows...)
			return api.Reply(api.Page[ClusterOut]{Items: items, Total: total}), err
		})

	api.Register(a, api.Created(op(http.MethodPost, "/v1/clusters", "create_cluster")), writeScope,
		func(ctx context.Context, r *api.Request, in *struct{ Body ClusterCreate }) (*api.Body[ClusterOut], error) {
			teamID := in.Body.TeamID.Value
			if !in.Body.TeamID.Valid {
				var err error
				if teamID, err = team.Personal(ctx, r.Tx, r.Actor.ID); err != nil {
					return nil, err
				}
			}
			cluster, err := c.create(ctx, r.Tx, r.Actor, teamID, in.Body)
			return reply(ctx, r.Tx, cluster, err)
		})

	api.Register(a, op(http.MethodGet, "/v1/clusters/{cluster_id}", "get_cluster"), readScope,
		func(ctx context.Context, r *api.Request, in *ClusterPath) (*api.Body[ClusterOut], error) {
			cluster, err := c.get(ctx, r.Tx, r.Actor, in.ClusterID, false)
			return reply(ctx, r.Tx, cluster, err)
		})

	api.Register(a, op(http.MethodPost, "/v1/clusters/{cluster_id}/start", "start_cluster"), maintainScope,
		func(ctx context.Context, r *api.Request, in *ClusterPath) (*api.Body[ClusterOut], error) {
			cluster, err := c.maintain(ctx, r.Tx, r.Actor, in.ClusterID)
			if err != nil {
				return nil, err
			}
			cluster, err = c.start(ctx, r.Tx, r.Actor, cluster)
			return reply(ctx, r.Tx, cluster, err)
		})

	api.Register(a, op(http.MethodPost, "/v1/clusters/{cluster_id}/stop", "stop_cluster"), maintainScope,
		func(ctx context.Context, r *api.Request, in *ClusterPath) (*api.Body[ClusterOut], error) {
			cluster, err := c.maintain(ctx, r.Tx, r.Actor, in.ClusterID)
			if err != nil {
				return nil, err
			}
			if cluster.DeletedAt != nil {
				return nil, apierr.NotFound("not_found", "cluster not found")
			}
			cluster, err = c.stop(ctx, r.Tx, r.Actor, cluster, "")
			return reply(ctx, r.Tx, cluster, err)
		})

	api.Register(a, op(http.MethodPatch, "/v1/clusters/{cluster_id}", "update_cluster"), writeScope,
		func(ctx context.Context, r *api.Request, in *struct {
			ClusterPath
			Body ClusterUpdate
		},
		) (*api.Body[ClusterOut], error) {
			cluster, err := c.get(ctx, r.Tx, r.Actor, in.ClusterID, true)
			if err != nil {
				return nil, err
			}
			cluster, err = c.update(ctx, r.Tx, r.Actor, cluster, in.Body)
			return reply(ctx, r.Tx, cluster, err)
		})

	api.Register(a, op(http.MethodDelete, "/v1/clusters/{cluster_id}", "delete_cluster"), maintainScope,
		func(ctx context.Context, r *api.Request, in *ClusterPath) (*struct{}, error) {
			cluster, err := c.maintain(ctx, r.Tx, r.Actor, in.ClusterID)
			if err != nil {
				return nil, err
			}
			return nil, c.delete(ctx, r.Tx, r.Actor, cluster)
		})
}
