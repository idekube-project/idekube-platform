package workspace

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/modules/team"
	"github.com/idekube-project/idekube-platform/backend/modules/template"
	workers "github.com/idekube-project/idekube-platform/backend/modules/worker"
	"github.com/idekube-project/idekube-platform/backend/modules/workspace/store"
	"github.com/idekube-project/idekube-platform/backend/worker"
)

// need is what a workspace asks of the worker it runs on.
func need(spec template.Spec, w store.Workspace, volumeClass string) workers.Need {
	return workers.Need{
		CPUm: int64(w.CPUm), MemoryMB: int64(w.MemoryMB), Accelerator: w.Accelerator, Devices: int64(w.GPU), Runtime: spec.Runtime,
		Networks: spec.Networks, VolumeClass: volumeClass,
	}
}

// load is what a workspace that runs holds on its worker.
func load(w store.Workspace) workers.Load {
	return workers.Load{
		CPUm: int64(w.CPUm), MemoryMB: int64(w.MemoryMB), Devices: map[string]int64{w.Accelerator: int64(w.GPU)},
	}
}

// together is what count such workspaces that go at once, all or none, ask
// of their worker: room for all of them, and agents that hold them back
// until all are there.
func together(n workers.Need, count int64) workers.Need {
	n.Count = count
	if count > 1 {
		n.Features = []worker.Feature{worker.Gang}
	}
	return n
}

// get returns a workspace the actor may see; to change or open it, pass
// write, which locks its team, then it, and refuses a workspace under
// deletion.
func (s *Workspaces) get(ctx context.Context, tx *db.Tx, actor *authz.Principal, id string, write bool) (Workspace, error) {
	return team.Fetch(ctx, tx, s.teams, actor, write, override, "workspace",
		func(lock bool) (Workspace, error) { return read(ctx, tx, id, lock) },
		func(ws Workspace) team.Held {
			return team.Held{Team: ws.Workspace.TeamID, Creator: ws.Workspace.CreatedBy, Deleted: ws.Workspace.DeletedAt != nil}
		})
}

// read reads a workspace, locked when it is to be written: the jobs and
// handlers that stop one hold no team's lock.
func read(ctx context.Context, tx *db.Tx, id string, lock bool) (Workspace, error) {
	if lock {
		ws, err := store.New(tx).LockWorkspace(ctx, id)
		return Workspace(ws), err
	}
	return store.New(tx).GetWorkspace(ctx, id)
}

// holdings is what a running workspace counts against its team's quota.
func holdings(w store.Workspace) map[string]int64 {
	held := map[string]int64{"cpu_m": int64(w.CPUm), "memory_mb": int64(w.MemoryMB), "gpu": int64(w.GPU)}
	if w.GPU > 0 {
		held[team.Devices(w.Accelerator)] = int64(w.GPU)
	}
	if w.BandwidthMbps > 0 {
		held["bandwidth_mbps"] = int64(w.BandwidthMbps)
	}
	return held
}

// difference is how much more after holds than before, dimension by dimension.
func difference(before, after map[string]int64) []team.Delta {
	dimensions := slices.Sorted(maps.Keys(after))
	for dimension := range before {
		if _, ok := after[dimension]; !ok {
			dimensions = append(dimensions, dimension)
		}
	}
	delta := make([]team.Delta, 0, len(dimensions))
	for _, dimension := range dimensions {
		delta = append(delta, team.Delta{Dimension: dimension, N: after[dimension] - before[dimension]})
	}
	return delta
}

// equip fits a workspace's devices and shared memory to its template: a
// class the template offers, or any its worker offers when the template
// names none; or none without devices.
func equip(spec template.Spec, w *store.Workspace) error {
	if w.ShmMB > w.MemoryMB {
		return apierr.Invalid("shared memory is part of the memory limit and cannot exceed it")
	}
	if w.GPU == 0 {
		w.Accelerator = ""
		return nil
	}
	w.Accelerator = cmp.Or(w.Accelerator, spec.Resources.Accelerator)
	offered := spec.Resources.Accelerators
	switch {
	case w.Accelerator == "":
		return apierr.Invalid("name the accelerator class of the devices")
	case len(offered) > 0 && !slices.Contains(offered, w.Accelerator):
		return apierr.Invalid("the template offers the accelerator classes %s, not %s",
			strings.Join(offered, ", "), w.Accelerator)
	}
	return nil
}

// admit checks that a team, and the member who made what grows, may hold
// delta more, and pay for it when compute starts.
func (s *Workspaces) admit(ctx context.Context, tx *db.Tx, teamID uuid.UUID, creator *uuid.UUID, compute bool,
	delta ...team.Delta,
) error {
	locked, err := s.teams.Lock(ctx, tx, teamID)
	if err != nil {
		return err
	}
	return s.teams.Admit(ctx, tx, locked, creator, compute, delta...)
}

func usage(ctx context.Context, tx *db.Tx, teamID uuid.UUID, creator *uuid.UUID) (map[string]int64, error) {
	q := store.New(tx)
	row, err := q.WorkspaceUsage(ctx, store.WorkspaceUsageParams{TeamID: teamID, Creator: creator})
	if err != nil {
		return nil, err
	}
	devices, err := q.DeviceUsage(ctx, store.DeviceUsageParams{TeamID: teamID, Creator: creator})
	used := map[string]int64{
		"workspaces": row.Workspaces, "cpu_m": row.CPUm, "memory_mb": row.MemoryMB, "gpu": 0, "bandwidth_mbps": row.BandwidthMbps,
	}
	for _, class := range devices {
		used[team.Devices(class.Accelerator)] = class.Devices
		used["gpu"] += class.Devices
	}
	return used, err
}

// billable is the compute a team is charged for: that of workspaces that run.
func billable(ctx context.Context, tx *db.Tx, teamID uuid.UUID, _ *uuid.UUID) (map[string]int64, error) {
	q := store.New(tx)
	row, err := q.BillableUsage(ctx, teamID)
	if err != nil {
		return nil, err
	}
	devices, err := q.BillableDevices(ctx, teamID)
	charged := map[string]int64{"cpu_m": row.CPUm, "memory_mb": row.MemoryMB}
	for _, class := range devices {
		charged[team.Devices(class.Accelerator)] = class.Devices
	}
	return charged, err
}
