// Package storage owns volumes: persistent disks a workspace mounts.
package storage

import (
	"cmp"
	"context"
	"embed"
	"fmt"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/audit"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/reconcile"
	"github.com/idekube-project/idekube-platform/backend/core/security"
	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/modules/storage/store"
	"github.com/idekube-project/idekube-platform/backend/modules/team"
	workers "github.com/idekube-project/idekube-platform/backend/modules/worker"
	"github.com/idekube-project/idekube-platform/backend/worker"
)

//go:embed migrations/*.sql
var migrations embed.FS

const (
	Read   = "storage:read"
	Manage = "storage:manage"
	table  = "volumes"
)

var override = team.Override{Read: Read, Manage: Manage}

type VolumeOut struct {
	ID            string     `json:"id"`
	TeamID        uuid.UUID  `json:"team_id"`
	CreatedBy     *uuid.UUID `json:"created_by"`
	Name          string     `json:"name"`
	SizeMB        int64      `json:"size_mb"`
	Class         string     `json:"class"`
	Phase         string     `json:"phase" enum:"pending,ready,failed,deleting"`
	StatusCode    string     `json:"status_code" doc:"Why the last attempt to converge it failed, an error code; empty while it converges."`
	StatusMessage string     `json:"status_message"`
	WorkspaceID   *string    `json:"workspace_id"`
	MountPath     string     `json:"mount_path"`
	AutoDelete    bool       `json:"auto_delete"`
	WorkerID      uuid.UUID  `json:"worker_id" doc:"Only workspaces of this worker mount it."`
	CreatedAt     time.Time  `json:"created_at"`
	LastUsedAt    time.Time  `json:"last_used_at" doc:"When a running workspace last mounted it, to the few minutes."`
}

func Out(v store.Volume) VolumeOut {
	return VolumeOut{
		ID: v.ID, TeamID: v.TeamID, CreatedBy: v.CreatedBy, Name: v.Name, SizeMB: v.SizeMB, Class: v.Class,
		Phase: v.Phase, StatusCode: v.StatusCode, StatusMessage: v.StatusMessage, WorkspaceID: v.WorkspaceID, MountPath: v.MountPath,
		AutoDelete: v.AutoDelete, WorkerID: v.WorkerID, CreatedAt: v.CreatedAt, LastUsedAt: v.LastUsedAt,
	}
}

type VolumeCreate struct {
	Name     string                  `json:"name" minLength:"1" maxLength:"128"`
	SizeMB   int64                   `json:"size_mb" minimum:"64"`
	Class    string                  `json:"class" required:"false" doc:"A volume class the worker offers; empty takes its default one."`
	TeamID   api.Nullable[uuid.UUID] `json:"team_id,omitzero" doc:"Defaults to the caller's personal team."`
	WorkerID api.Nullable[uuid.UUID] `json:"worker_id,omitzero" doc:"The worker to create it on; unset places it."`
}

type VolumeUpdate struct {
	Name *string `json:"name,omitempty" nullable:"true" minLength:"1" maxLength:"128"`
	// Volumes only grow.
	SizeMB *int64 `json:"size_mb,omitempty" nullable:"true" minimum:"64"`
}

type Volumes struct {
	d          *module.Deps
	teams      *team.Teams
	workers    *workers.Workers
	Reconciler *reconcile.Reconciler
}

func New(d *module.Deps, teams *team.Teams, fleet *workers.Workers) *Volumes {
	v := &Volumes{d: d, teams: teams, workers: fleet}
	v.Reconciler = &reconcile.Reconciler{
		Table: table, Kind: "volume", Handle: v.handle, Finalize: finalize, Held: fleet.Registry.Held,
	}
	fleet.Registry.OnAttach(func() { _ = v.Reconciler.Wake(context.Background()) })
	// A volume may reference a workspace of the same worker; this module is
	// built before the workspace module, so its rows are forgotten first.
	fleet.Resource(workers.Resource{
		Kind: worker.Volume,
		Nudge: func(ctx context.Context, q db.DBTX, on uuid.UUID, ids []string) error {
			if err := reconcile.Nudge(ctx, q, table, on, ids); err != nil {
				return err
			}
			return v.Reconciler.Wake(ctx)
		},
		Diff: diff,
		Forget: func(ctx context.Context, tx *db.Tx, on uuid.UUID) error {
			return store.New(tx).ForgetVolumes(ctx, on)
		},
		Load: func(ctx context.Context, q db.DBTX) (map[uuid.UUID]workers.Load, error) {
			rows, err := store.New(q).WorkerLoads(ctx)
			out := map[uuid.UUID]workers.Load{}
			for _, row := range rows {
				out[row.WorkerID] = workers.Load{Count: row.Volumes}
			}
			return out, err
		},
	})
	return v
}

func (v *Volumes) requested(tx *db.Tx) {
	tx.OnCommit(v.d.Bus.PublishAfter(reconcile.Topic))
}

// Get returns a volume the actor may see; to change it, pass write, which
// locks its team and refuses a volume under deletion.
func (v *Volumes) Get(ctx context.Context, tx *db.Tx, actor *authz.Principal, id string, write bool) (store.Volume, error) {
	return team.Fetch(ctx, tx, v.teams, actor, write, override, "volume",
		func() (Volume, error) { return store.New(tx).GetVolume(ctx, id) },
		func(volume Volume) team.Held {
			return team.Held{Team: volume.TeamID, Creator: volume.CreatedBy, Deleted: volume.DeletedAt != nil}
		})
}

// NewVolume is a volume to create; see Insert.
type NewVolume struct {
	Team    uuid.UUID
	Creator *uuid.UUID
	Name    string
	SizeMB  int64
	// Empty takes the default class.
	Class       string
	WorkspaceID *string
	MountPath   string
	AutoDelete  bool
	// The worker the volume goes to; nil places it.
	Worker uuid.UUID
	// Worker was chosen by the user, not by the workspace it belongs to.
	Chosen bool
}

// Insert creates a volume and schedules it. The caller holds the team lock
// and has checked the quota.
func (v *Volumes) Insert(ctx context.Context, tx *db.Tx, in NewVolume) (store.Volume, error) {
	needs := workers.Need{VolumeClass: in.Class, Volume: true}
	place, cfg := in.Worker, worker.Config{}
	var err error
	switch {
	case place == uuid.Nil:
		place, cfg, err = v.workers.Place(ctx, tx, needs)
	case in.Chosen:
		cfg, err = v.workers.Pick(ctx, tx, place, needs)
	default:
		cfg, err = v.workers.Offers(ctx, tx, place, needs)
	}
	if err != nil {
		return store.Volume{}, err
	}
	volume, err := store.New(tx).CreateVolume(ctx, store.CreateVolumeParams{
		ID: security.ShortID(), TeamID: in.Team, CreatedBy: in.Creator, Name: in.Name, SizeMB: in.SizeMB,
		Class: cmp.Or(in.Class, cfg.DefaultVolumeClass()), WorkspaceID: in.WorkspaceID, MountPath: in.MountPath,
		AutoDelete: in.AutoDelete, WorkerID: place,
	})
	if err == nil {
		v.requested(tx)
	}
	return volume, err
}

func (v *Volumes) create(ctx context.Context, tx *db.Tx, actor *authz.Principal, teamID uuid.UUID, in VolumeCreate) (store.Volume, error) {
	if err := team.MayCreate(ctx, tx, actor, teamID, Manage); err != nil {
		return store.Volume{}, err
	}
	locked, err := v.teams.Lock(ctx, tx, teamID)
	if err != nil {
		return store.Volume{}, err
	}
	if err := v.teams.Admit(ctx, tx, locked, false, team.Delta{Dimension: "storage_mb", N: in.SizeMB}); err != nil {
		return store.Volume{}, err
	}
	volume, err := v.Insert(ctx, tx, NewVolume{
		Team: teamID, Creator: &actor.ID, Name: in.Name, SizeMB: in.SizeMB, Class: in.Class,
		Worker: in.WorkerID.Value, Chosen: in.WorkerID.Valid,
	})
	if err != nil {
		return volume, err
	}
	return volume, v.d.Audit.Record(ctx, tx, actor, "volume.create", volume.ID,
		audit.Detail{"name": volume.Name, "size_mb": volume.SizeMB})
}

func update(volume store.Volume) store.UpdateVolumeParams {
	return store.UpdateVolumeParams{
		ID: volume.ID, Name: volume.Name, SizeMB: volume.SizeMB, WorkspaceID: volume.WorkspaceID,
		MountPath: volume.MountPath, AutoDelete: volume.AutoDelete,
	}
}

// save writes a volume's attributes back; resized or remounted volumes need Request.
func save(ctx context.Context, tx *db.Tx, volume store.Volume) (store.Volume, error) {
	return store.New(tx).UpdateVolume(ctx, update(volume))
}

// Volume is a volume as the store holds it.
type Volume = store.Volume

// Mounter is a workspace a volume is mounted to.
type Mounter struct {
	Workspace string
	Team      uuid.UUID
	Worker    uuid.UUID
}

// Mount attaches a volume of the workspace's team, on its worker, at path.
// The workspace converges to it once it is requested again.
func Mount(ctx context.Context, tx *db.Tx, volume Volume, to Mounter, path string) (Volume, error) {
	if volume.TeamID != to.Team {
		return volume, apierr.NotFound("not_found", "volume not found")
	}
	if volume.WorkspaceID != nil && *volume.WorkspaceID != to.Workspace {
		return volume, apierr.Conflict("volume_attached", "the volume is attached to another workspace")
	}
	if volume.WorkerID != to.Worker {
		return volume, apierr.New(http.StatusUnprocessableEntity, "volume_elsewhere",
			"the volume is on another worker than the workspace")
	}
	taken, err := store.New(tx).MountPathTaken(ctx, store.MountPathTakenParams{
		WorkspaceID: &to.Workspace, MountPath: path, ID: volume.ID,
	})
	if err != nil {
		return volume, err
	}
	if taken {
		return volume, apierr.Conflict("mount_path_taken", "'%s' is already used by another volume", path)
	}
	volume.WorkspaceID, volume.MountPath = &to.Workspace, path
	return save(ctx, tx, volume)
}

// Unmount detaches a volume from the workspace it is mounted to.
func Unmount(ctx context.Context, tx *db.Tx, volume Volume, workspace string) error {
	if volume.WorkspaceID == nil || *volume.WorkspaceID != workspace {
		return apierr.NotFound("not_found", "the volume is not attached to this workspace")
	}
	volume.WorkspaceID, volume.MountPath, volume.AutoDelete = nil, "", false
	_, err := save(ctx, tx, volume)
	return err
}

// Mounts lists the volumes a workspace mounts, by path.
func Mounts(ctx context.Context, q db.DBTX, workspace string) ([]Volume, error) {
	return store.New(q).ListMounts(ctx, &workspace)
}

// Leave lets go of the volumes of a workspace that is gone: those made with
// it are deleted, the others detached.
func (v *Volumes) Leave(ctx context.Context, tx *db.Tx, workspace string) error {
	attached, err := store.New(tx).ListAttached(ctx, &workspace)
	if err != nil {
		return err
	}
	for _, volume := range attached {
		if volume.AutoDelete {
			err = v.MarkDeleted(ctx, tx, volume.ID)
		} else {
			volume.WorkspaceID, volume.MountPath = nil, ""
			_, err = save(ctx, tx, volume)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (v *Volumes) update(ctx context.Context, tx *db.Tx, actor *authz.Principal, volume store.Volume, in VolumeUpdate) (store.Volume, error) {
	resized := false
	if in.Name != nil && *in.Name != "" {
		volume.Name = *in.Name
	}
	if in.SizeMB != nil && *in.SizeMB != volume.SizeMB {
		if *in.SizeMB < volume.SizeMB {
			return volume, apierr.BadRequest("volume_shrink", "a volume cannot shrink")
		}
		cfg, err := v.workers.Config(ctx, tx, volume.WorkerID)
		if err != nil {
			return volume, err
		}
		if class, ok := cfg.VolumeClass(volume.Class); !ok || !class.Expandable {
			return volume, apierr.Conflict("volume_fixed_size", "volumes of class '%s' cannot grow", volume.Class)
		}
		locked, err := v.teams.Lock(ctx, tx, volume.TeamID)
		if err != nil {
			return volume, err
		}
		extra := team.Delta{Dimension: "storage_mb", N: *in.SizeMB - volume.SizeMB}
		if err := v.teams.Admit(ctx, tx, locked, false, extra); err != nil {
			return volume, err
		}
		volume.SizeMB, resized = *in.SizeMB, true
	}
	volume, err := save(ctx, tx, volume)
	if err != nil {
		return volume, err
	}
	if resized {
		if err := v.Request(ctx, tx, volume.ID); err != nil {
			return volume, err
		}
	}
	return volume, v.d.Audit.Record(ctx, tx, actor, "volume.update", volume.ID,
		audit.Detail{"name": volume.Name, "size_mb": volume.SizeMB})
}

// Request has the reconciler bring the volume's claim in line again.
func (v *Volumes) Request(ctx context.Context, tx *db.Tx, id string) error {
	return reconcile.Request(ctx, tx, table, id, v.d.Bus.PublishAfter(reconcile.Topic))
}

// MarkDeleted schedules a volume for deletion, detaching it.
func (v *Volumes) MarkDeleted(ctx context.Context, tx *db.Tx, id string) error {
	if err := store.New(tx).MarkVolumeDeleted(ctx, id); err != nil {
		return err
	}
	return v.Request(ctx, tx, id)
}

func (v *Volumes) delete(ctx context.Context, tx *db.Tx, actor *authz.Principal, volume store.Volume) error {
	if volume.WorkspaceID != nil {
		return apierr.Conflict("volume_attached", "detach the volume from its workspace first")
	}
	if err := v.MarkDeleted(ctx, tx, volume.ID); err != nil {
		return err
	}
	return v.d.Audit.Record(ctx, tx, actor, "volume.delete", volume.ID, audit.Detail{"name": volume.Name})
}

func usage(ctx context.Context, tx *db.Tx, teamID uuid.UUID) (map[string]int64, error) {
	total, err := store.New(tx).StorageUsage(ctx, teamID)
	return map[string]int64{"storage_mb": total}, err
}

func (v *Volumes) release(ctx context.Context, tx *db.Tx, teamID uuid.UUID) error {
	ids, err := store.New(tx).ListOwnedVolumes(ctx, teamID)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := v.MarkDeleted(ctx, tx, id); err != nil {
			return err
		}
	}
	return nil
}

func (v *Volumes) handle(ctx context.Context, claimed reconcile.Claimed) (reconcile.Outcome, error) {
	volume, err := store.New(v.d.Pool).GetVolume(ctx, claimed.ID)
	if err != nil {
		return reconcile.Outcome{}, err
	}
	driver, err := v.workers.Registry.Get(volume.WorkerID, worker.Volume)
	if err != nil {
		return reconcile.Outcome{}, err
	}
	if volume.DeletedAt != nil {
		seen, err := driver.Delete(ctx, worker.Ref(worker.Volume, volume.ID))
		if err != nil {
			return reconcile.Outcome{}, err
		}
		return reconcile.Outcome{Phase: "deleting", Message: seen.Message, Requeue: reconcile.Retry,
			Gone: seen.Phase == workerv1.Phase_PHASE_ABSENT}, nil
	}
	seen, err := driver.Apply(ctx, &workerv1.Apply{Spec: &workerv1.Apply_Volume{Volume: &workerv1.VolumeSpec{
		Id: volume.ID, SizeMb: uint64(volume.SizeMB), Class: volume.Class,
	}}, Generation: uint64(claimed.Generation)})
	if err != nil {
		return reconcile.Outcome{}, err
	}
	outcome, ok := applied[seen.Phase]
	if !ok {
		return reconcile.Outcome{}, fmt.Errorf("unexpected observation %s", seen.Phase)
	}
	outcome.Message = seen.Message
	return outcome, nil
}

// A volume may legitimately stay pending until its first consumer is scheduled.
var applied = map[workerv1.Phase]reconcile.Outcome{
	workerv1.Phase_PHASE_READY:   {Phase: "ready"},
	workerv1.Phase_PHASE_PENDING: {Phase: "pending", Requeue: 3 * reconcile.Retry},
	workerv1.Phase_PHASE_FAILED:  {Phase: "failed", Requeue: 3 * reconcile.Retry},
}

// diff compares what a worker's cluster holds with its volumes. One being
// deleted is looked at anyway until it is gone.
func diff(ctx context.Context, q db.DBTX, on uuid.UUID, seen map[string]*workerv1.ObjectStatus) (stale, orphans []string, err error) {
	rows, err := store.New(q).HeldBy(ctx, on)
	if err != nil {
		return nil, nil, err
	}
	known := make(map[string]bool, len(rows))
	for _, row := range rows {
		known[row.ID] = true
		status, held := seen[row.ID]
		outcome, ok := applied[status.GetPhase()]
		current := row.Deleted || held && status.Generation == uint64(row.Generation) && ok && outcome.Phase == row.Phase
		if !current {
			stale = append(stale, row.ID)
		}
	}
	for id := range seen {
		if !known[id] {
			orphans = append(orphans, id)
		}
	}
	return stale, orphans, nil
}

// MarkUsed records that the given workspaces, which run, use their volumes.
func MarkUsed(ctx context.Context, tx *db.Tx, workspaces []string) error {
	return store.New(tx).MarkUsed(ctx, workspaces)
}

func finalize(ctx context.Context, tx *db.Tx, id string) error {
	return store.New(tx).DeleteVolume(ctx, id)
}

type VolumePath struct {
	VolumeID string `path:"volume_id"`
}

func (v *Volumes) routes(a *api.API) {
	op := func(method, path, id string) api.Op { return api.Operation(method, path, id, "volumes") }

	api.Register(a, op(http.MethodGet, "/v1/volumes", "list_volumes"), api.Authenticated,
		func(ctx context.Context, r *api.Request, in *struct {
			api.Paging
			Q           string    `query:"q"`
			All         bool      `query:"all" doc:"Every team's volumes instead of the caller's teams'; needs storage:read."`
			TeamID      uuid.UUID `query:"team_id"`
			WorkspaceID string    `query:"workspace_id"`
		},
		) (*api.Body[api.Page[VolumeOut]], error) {
			filter := store.ListVolumesParams{WorkspaceID: in.WorkspaceID, Q: in.Q, Lim: in.Limit, Off: in.Offset}
			if !in.All || !r.Actor.Can(Read) && !r.Actor.Can(Manage) {
				filter.Member = &r.Actor.ID
			}
			if in.TeamID != uuid.Nil {
				filter.TeamID = &in.TeamID
			}
			q := store.New(r.Tx)
			rows, err := q.ListVolumes(ctx, filter)
			if err != nil {
				return nil, err
			}
			total, err := q.CountVolumes(ctx, store.CountVolumesParams{
				Member: filter.Member, TeamID: filter.TeamID, WorkspaceID: filter.WorkspaceID, Q: filter.Q,
			})
			if err != nil {
				return nil, err
			}
			page := api.Page[VolumeOut]{Items: make([]VolumeOut, len(rows)), Total: total}
			for i, row := range rows {
				page.Items[i] = Out(row)
			}
			return api.Reply(page), nil
		})

	api.Register(a, api.Created(op(http.MethodPost, "/v1/volumes", "create_volume")), api.Authenticated,
		func(ctx context.Context, r *api.Request, in *struct{ Body VolumeCreate }) (*api.Body[VolumeOut], error) {
			teamID := in.Body.TeamID.Value
			if !in.Body.TeamID.Valid {
				var err error
				if teamID, err = team.Personal(ctx, r.Tx, r.Actor.ID); err != nil {
					return nil, err
				}
			}
			volume, err := v.create(ctx, r.Tx, r.Actor, teamID, in.Body)
			return api.Reply(Out(volume)), err
		})

	api.Register(a, op(http.MethodGet, "/v1/volumes/{volume_id}", "get_volume"), api.Authenticated,
		func(ctx context.Context, r *api.Request, in *VolumePath) (*api.Body[VolumeOut], error) {
			volume, err := v.Get(ctx, r.Tx, r.Actor, in.VolumeID, false)
			return api.Reply(Out(volume)), err
		})

	api.Register(a, op(http.MethodPatch, "/v1/volumes/{volume_id}", "update_volume"), api.Authenticated,
		func(ctx context.Context, r *api.Request, in *struct {
			VolumePath
			Body VolumeUpdate
		},
		) (*api.Body[VolumeOut], error) {
			volume, err := v.Get(ctx, r.Tx, r.Actor, in.VolumeID, true)
			if err != nil {
				return nil, err
			}
			volume, err = v.update(ctx, r.Tx, r.Actor, volume, in.Body)
			return api.Reply(Out(volume)), err
		})

	api.Register(a, op(http.MethodDelete, "/v1/volumes/{volume_id}", "delete_volume"), api.Authenticated,
		func(ctx context.Context, r *api.Request, in *VolumePath) (*struct{}, error) {
			volume, err := v.Get(ctx, r.Tx, r.Actor, in.VolumeID, true)
			if err != nil {
				return nil, err
			}
			return nil, v.delete(ctx, r.Tx, r.Actor, volume)
		})
}

func (v *Volumes) Module() *module.Module {
	return &module.Module{
		Name:       "storage",
		Migrations: module.Migrations(migrations),
		Actions:    []string{"volume.create", "volume.update", "volume.delete"},
		Routes:     v.routes,
		Permissions: []authz.Permission{
			{Name: Read, Description: "See the volumes of every team."},
			{Name: Manage, Description: "Create, change and delete the volumes of every team."},
		},
		Grants: map[string][]string{
			"admin": {Read, Manage}, "operator": {Read, Manage}, "monitor": {Read}, "auditor": {Read},
		},
		Reconcilers: []*reconcile.Reconciler{v.Reconciler},
		Usage:       usage,
		Release:     v.release,
	}
}
