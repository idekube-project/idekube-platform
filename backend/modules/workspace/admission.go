package workspace

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/modules/storage"
	"github.com/idekube-project/idekube-platform/backend/modules/team"
	"github.com/idekube-project/idekube-platform/backend/modules/template"
	workers "github.com/idekube-project/idekube-platform/backend/modules/worker"
	"github.com/idekube-project/idekube-platform/backend/modules/workspace/store"
	"github.com/idekube-project/idekube-platform/backend/worker"
)

// DecodeAccelerators returns a workspace's requested accelerator classes from
// its JSONB column, falling back to the legacy columns for rows written before
// multi-accelerator support.
func DecodeAccelerators(raw json.RawMessage, legacyClass string, legacyGPU int32) []AcceleratorRequest {
	var list []AcceleratorRequest
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &list)
	}
	out := make([]AcceleratorRequest, 0, len(list))
	for _, d := range list {
		if d.Class != "" && d.Count > 0 {
			out = append(out, d)
		}
	}
	if len(out) == 0 && legacyGPU > 0 && legacyClass != "" {
		return []AcceleratorRequest{{Class: legacyClass, Count: int64(legacyGPU)}}
	}
	return out
}

func encodeAccelerators(devices []AcceleratorRequest) json.RawMessage {
	if len(devices) == 0 {
		return json.RawMessage("[]")
	}
	raw, err := json.Marshal(devices)
	if err != nil {
		panic(err)
	}
	return raw
}

func deviceMap(devices []AcceleratorRequest) map[string]int64 {
	out := make(map[string]int64, len(devices))
	for _, d := range devices {
		out[d.Class] += d.Count
	}
	return out
}

// need is what a workspace asks of the worker it runs on.
func need(spec template.Spec, w store.Workspace, volumeClass string) workers.Need {
	devices := DecodeAccelerators(w.Accelerators, w.Accelerator, w.GPU)
	n := workers.Need{
		CPUm: int64(w.CPUm), MemoryMB: int64(w.MemoryMB),
		Accelerator: w.Accelerator, Devices: int64(w.GPU), Accelerators: deviceMap(devices),
		Runtime: spec.Runtime, Networks: spec.Networks, VolumeClass: volumeClass,
	}
	if len(devices) > 1 {
		n.Features = append(n.Features, worker.MultiAccelerator)
	}
	if spec.HasRootTasks() {
		n.Features = append(n.Features, worker.TaskRoot)
	}
	return n
}

// load is what a workspace that runs holds on its worker.
func load(w store.Workspace) workers.Load {
	return workers.Load{
		CPUm: int64(w.CPUm), MemoryMB: int64(w.MemoryMB),
		Devices: deviceMap(DecodeAccelerators(w.Accelerators, w.Accelerator, w.GPU)),
	}
}

// together is what count such workspaces that go at once, all or none, ask
// of their worker: room for all of them, and agents that hold them back
// until all are there.
func together(n workers.Need, count int64) workers.Need {
	n.Count = count
	if count > 1 && !slices.Contains(n.Features, worker.Gang) {
		n.Features = append(n.Features, worker.Gang)
	}
	return n
}

func appendFeatures(dst []worker.Feature, more ...worker.Feature) []worker.Feature {
	for _, f := range more {
		if !slices.Contains(dst, f) {
			dst = append(dst, f)
		}
	}
	return dst
}

// mountFeatures returns the worker features required by a workspace's mounted volumes.
func (s *Workspaces) mountFeatures(ctx context.Context, q db.DBTX, workspaceID string) ([]worker.Feature, error) {
	mounts, err := storage.ResolvedMounts(ctx, q, workspaceID)
	if err != nil {
		return nil, err
	}
	var features []worker.Feature
	for _, m := range mounts {
		if m.ClaimName != "" {
			features = appendFeatures(features, worker.ExternalVolumes)
		}
		if m.SubPath != "" {
			features = appendFeatures(features, worker.MountSubPath)
		}
	}
	return features, nil
}

func (s *Workspaces) fetchWithTeam(ctx context.Context, tx *db.Tx, actor *authz.Principal, id string, write bool, ov team.Override) (Workspace, team.Team, error) {
	ws, locked, err := team.FetchWithTeam(ctx, tx, s.teams, actor, write, ov, "workspace",
		func(lock bool) (Workspace, error) { return read(ctx, tx, id, lock) },
		func(ws Workspace) team.Held {
			return team.Held{Team: ws.Workspace.TeamID, Creator: ws.Workspace.CreatedBy, Deleted: ws.Workspace.DeletedAt != nil}
		})
	if write && apierr.IsNotFound(err) && ws.Workspace.ID != "" && ws.Workspace.DeletedAt == nil && (actor.Can(Read) || actor.Can(Maintain)) {
		return ws, locked, apierr.Forbidden("forbidden", "only its creator, a team admin or %s may change this workspace", ov.Manage)
	}
	return ws, locked, err
}

func (s *Workspaces) fetch(ctx context.Context, tx *db.Tx, actor *authz.Principal, id string, write bool, ov team.Override) (Workspace, error) {
	ws, _, err := s.fetchWithTeam(ctx, tx, actor, id, write, ov)
	return ws, err
}

// get returns a workspace the actor may see; to change or open it, pass
// write, which locks its team, then it, and refuses a workspace under
// deletion.
func (s *Workspaces) get(ctx context.Context, tx *db.Tx, actor *authz.Principal, id string, write bool) (Workspace, error) {
	return s.fetch(ctx, tx, actor, id, write, ReadOverride(actor))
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
	devices := DecodeAccelerators(w.Accelerators, w.Accelerator, w.GPU)
	var total int64
	held := map[string]int64{"cpu_m": int64(w.CPUm), "memory_mb": int64(w.MemoryMB)}
	for _, d := range devices {
		held[team.Devices(d.Class)] = d.Count
		total += d.Count
	}
	held["gpu"] = total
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

// equip fits a workspace's devices and shared memory to its template: classes
// the template offers, or any its worker offers when the template names none;
// or none without devices. Legacy gpu and accelerator columns stay synced.
func equip(spec template.Spec, w *store.Workspace, devices []AcceleratorRequest) error {
	if w.CPUm < 100 || w.MemoryMB < 128 {
		return apierr.Invalid("a workspace needs at least 100 mCPU and 128 MiB")
	}
	if w.ShmMB > w.MemoryMB {
		return apierr.Invalid("shared memory is part of the memory limit and cannot exceed it")
	}
	offered := spec.Resources.Accelerators
	seen := make(map[string]bool, len(devices))
	normalized := make([]AcceleratorRequest, 0, len(devices))
	var total int64
	for _, d := range devices {
		if d.Count <= 0 {
			return apierr.Invalid("accelerator count must be at least 1")
		}
		class := strings.TrimSpace(d.Class)
		if class == "" {
			return apierr.Invalid("name the accelerator class of the devices")
		}
		if seen[class] {
			return apierr.Invalid("duplicate accelerator class %q", class)
		}
		if len(offered) > 0 && !slices.Contains(offered, class) {
			return apierr.Invalid("the template offers the accelerator classes %s, not %s",
				strings.Join(offered, ", "), class)
		}
		seen[class] = true
		total += d.Count
		normalized = append(normalized, AcceleratorRequest{Class: class, Count: d.Count})
	}
	if total > 64 {
		return apierr.Invalid("total accelerators cannot exceed 64")
	}
	slices.SortFunc(normalized, func(a, b AcceleratorRequest) int { return strings.Compare(a.Class, b.Class) })
	w.Accelerators = encodeAccelerators(normalized)
	if len(normalized) == 0 {
		w.GPU, w.Accelerator = 0, ""
	} else {
		w.GPU, w.Accelerator = int32(total), normalized[0].Class
	}
	return nil
}

// admit checks that a team, and the member who made what grows, may hold
// delta more, and pay for it when compute starts. When locked is non-nil it
// reuses the caller's locked team row instead of issuing a second FOR UPDATE.
func (s *Workspaces) admitLocked(ctx context.Context, tx *db.Tx, locked *team.Team, teamID uuid.UUID, creator *uuid.UUID, compute bool,
	delta ...team.Delta,
) error {
	if locked != nil {
		return s.teams.Admit(ctx, tx, *locked, creator, compute, delta...)
	}
	row, err := s.teams.Lock(ctx, tx, teamID)
	if err != nil {
		return err
	}
	return s.teams.Admit(ctx, tx, row, creator, compute, delta...)
}

func usage(ctx context.Context, tx *db.Tx, teamID uuid.UUID, creator *uuid.UUID) (map[string]int64, error) {
	q := store.New(tx)
	row, err := q.WorkspaceUsage(ctx, store.WorkspaceUsageParams{TeamID: teamID, Creator: creator})
	if err != nil {
		return nil, err
	}
	used := map[string]int64{
		"workspaces": row.Workspaces, "cpu_m": row.CPUm, "memory_mb": row.MemoryMB, "gpu": 0, "bandwidth_mbps": row.BandwidthMbps,
	}
	if row.GPU == 0 {
		return used, nil
	}
	devices, err := q.DeviceUsage(ctx, store.DeviceUsageParams{TeamID: teamID, Creator: creator})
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
	charged := map[string]int64{"cpu_m": row.CPUm, "memory_mb": row.MemoryMB}
	if row.GPU == 0 {
		return charged, nil
	}
	devices, err := q.BillableDevices(ctx, teamID)
	for _, class := range devices {
		charged[team.Devices(class.Accelerator)] = class.Devices
	}
	return charged, err
}
