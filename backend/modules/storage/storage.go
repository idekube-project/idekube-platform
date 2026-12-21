// Package storage owns volumes: persistent disks workspaces mount, one at a
// time, or several at once, read-only if wanted, when shared.
package storage

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"golang.org/x/sync/singleflight"
	"google.golang.org/protobuf/proto"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/audit"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/events"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/reconcile"
	"github.com/idekube-project/idekube-platform/backend/core/security"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
	"github.com/idekube-project/idekube-platform/backend/core/text"
	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/modules/storage/store"
	"github.com/idekube-project/idekube-platform/backend/modules/team"
	workers "github.com/idekube-project/idekube-platform/backend/modules/worker"
	"github.com/idekube-project/idekube-platform/backend/worker"
)

//go:embed migrations/*.sql
var migrations embed.FS

const (
	Read     = "storage:read"
	Maintain = "storage:maintain"
	Manage   = "storage:manage"
	table    = "volumes"
)

var override = team.Override{Read: Read, Manage: Manage}

func readOverride(actor *authz.Principal) team.Override {
	if actor.Can(Maintain) {
		return team.Override{Read: Maintain, Manage: Manage}
	}
	return override
}

func maintainOverride(actor *authz.Principal) team.Override {
	if actor.Can(Maintain) {
		return team.Override{Read: Read, Manage: Maintain}
	}
	return override
}

type VolumeOut struct {
	Resizable bool      `json:"resizable" doc:"Whether the volume lifecycle allows a size increase. Access, quota and storage class restrictions apply separately."`
	Mountable bool      `json:"mountable" doc:"Whether the volume lifecycle allows a new mount. Access, exclusivity and placement are checked separately."`
	ID        string    `json:"id"`
	TeamID    uuid.UUID `json:"team_id"`
	team.Belonging
	CreatedBy     *uuid.UUID `json:"created_by"`
	Name          string     `json:"name"`
	SizeMB        int64      `json:"size_mb"`
	CapacityMB    *int64     `json:"capacity_mb" doc:"What its claim holds, as its worker last said; less than size_mb while it grows."`
	Class         string     `json:"class"`
	Shared        bool       `json:"shared" doc:"Whether several workspaces may mount it at once."`
	External      bool       `json:"external" doc:"Whether this volume adopts a pre-existing cluster PVC that IDEKube never mutates or deletes."`
	ExternalClaim string     `json:"external_claim,omitempty" doc:"Underlying cluster PVC name; shown only to callers with storage:read, storage:maintain or storage:manage."`
	Phase         string     `json:"phase" enum:"unbound,pending,ready,failed,lost,deleting,archiving,archived,restoring" doc:"unbound: on no worker yet, until a workspace mounts it. lost: it held data, and its claim is gone from its worker's cluster; it is recreated empty only when asked. archived: its contents are in the object store and it holds no storage on its worker until restored."`
	// What its archive holds, compressed, once made.
	Archive       *string    `json:"archive" enum:"out,archived,in" doc:"out: being archived; archived; in: being restored; null for a plain volume."`
	ArchivedMB    *int64     `json:"archived_mb" doc:"What its archive holds, compressed; null unless archived."`
	ArchivedAt    *time.Time `json:"archived_at"`
	StatusCode    string     `json:"status_code" doc:"Why the last attempt to converge it failed, an error code; empty while it converges."`
	StatusMessage string     `json:"status_message"`
	Mounts        []MountOut `json:"mounts" doc:"The workspaces that mount it, in the order they did."`
	AutoDelete    bool       `json:"auto_delete"`
	WorkerID      *uuid.UUID `json:"worker_id" doc:"Only workspaces of this worker mount it; null until the first one does."`
	CreatedAt     time.Time  `json:"created_at"`
	LastUsedAt    time.Time  `json:"last_used_at" doc:"When a running workspace last mounted it, to the few minutes."`
	Managed       *Manager   `json:"managed" doc:"What it changes only with, e.g. the cluster whose node it is the home of; null when it is changed on its own."`
	Shares        []ShareOut `json:"shares" doc:"The teams it is shared with, whose members may mount it."`
}

// ShareOut is a team a volume is shared with.
type ShareOut struct {
	TeamID   uuid.UUID `json:"team_id"`
	TeamName string    `json:"team_name"`
	Access   string    `json:"access" enum:"ro,rw,clone" doc:"ro: mounted read-only; rw: mounted read-write; clone: each mount creates a private copy."`
}

// Manager is what a resource is changed through instead of alone, e.g. the
// cluster whose node a workspace is.
type Manager struct {
	Kind string `json:"kind" doc:"What it is, e.g. cluster."`
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Managers name, of the workspaces among ids, those that change only with
// what manages them.
type Managers func(ctx context.Context, q db.DBTX, ids []string) (map[string]Manager, error)

// Manage has the volumes made with a workspace, its home, change only with
// what manages that workspace; called at assembly only.
func (v *Volumes) Manage(managers Managers) { v.managers = managers }

// managed are what manage, of the volumes among ids, those made with a
// workspace that is managed.
func (v *Volumes) managed(ctx context.Context, q db.DBTX, ids []string) (map[string]Manager, error) {
	if v.managers == nil || len(ids) == 0 {
		return nil, nil
	}
	homes, err := store.New(q).HomesOf(ctx, ids)
	if err != nil {
		return nil, err
	}
	workspaces := make([]string, len(homes))
	for i, h := range homes {
		workspaces[i] = h.WorkspaceID
	}
	managers, err := v.managers(ctx, q, workspaces)
	out := map[string]Manager{}
	for _, h := range homes {
		if m, ok := managers[h.WorkspaceID]; ok {
			out[h.VolumeID] = m
		}
	}
	return out, err
}

type MountOut struct {
	WorkspaceID   string `json:"workspace_id"`
	WorkspaceName string `json:"workspace_name"`
	MountPath     string `json:"mount_path"`
	SubPath       string `json:"sub_path,omitempty"`
	ReadOnly      bool   `json:"read_only"`
}

// out describes volumes with where they are mounted.
func (v *Volumes) out(ctx context.Context, q db.DBTX, actor *authz.Principal, volumes ...store.Volume) ([]VolumeOut, error) {
	ids := make([]string, len(volumes))
	for i, v := range volumes {
		ids[i] = v.ID
	}
	rows, err := store.New(q).MountsOf(ctx, ids)
	if err != nil {
		return nil, err
	}
	mounts := make(map[string][]MountOut, len(ids))
	for _, id := range ids {
		mounts[id] = []MountOut{}
	}
	for _, m := range rows {
		mounts[m.VolumeID] = append(mounts[m.VolumeID], MountOut{
			WorkspaceID: m.WorkspaceID, WorkspaceName: m.WorkspaceName, MountPath: m.MountPath, SubPath: m.SubPath, ReadOnly: m.ReadOnly,
		})
	}
	managed, err := v.managed(ctx, q, ids)
	if err != nil {
		return nil, err
	}
	teams := make([]uuid.UUID, len(volumes))
	for i, vol := range volumes {
		teams[i] = vol.TeamID
	}
	belongs, err := team.Belongings(ctx, q, teams)
	if err != nil {
		return nil, err
	}
	shared, err := store.New(q).SharesOf(ctx, ids)
	if err != nil {
		return nil, err
	}
	shares := map[string][]ShareOut{}
	for _, row := range shared {
		shares[row.VolumeID] = append(shares[row.VolumeID], ShareOut{TeamID: row.TeamID, TeamName: row.TeamName, Access: row.Access})
	}
	showExternal := actor != nil && (actor.Can(Read) || actor.Can(Maintain) || actor.Can(Manage))
	out := make([]VolumeOut, len(volumes))
	for i, vol := range volumes {
		kind, state := Classify(vol)
		out[i] = VolumeOut{
			Mountable: CanMount(state), Resizable: CanResize(kind, state),
			ID: vol.ID, TeamID: vol.TeamID, CreatedBy: vol.CreatedBy, Name: vol.Name, SizeMB: vol.SizeMB, CapacityMB: vol.CapacityMb,
			Class: vol.Class, Shared: vol.Shared, External: vol.ExternalClaim != "",
			Phase: vol.Phase, StatusCode: vol.StatusCode, StatusMessage: vol.StatusMessage, Mounts: mounts[vol.ID],
			Archive: vol.Archive, ArchivedMB: vol.ArchivedMb, ArchivedAt: vol.ArchivedAt,
			AutoDelete: vol.AutoDelete, WorkerID: vol.WorkerID, CreatedAt: vol.CreatedAt, LastUsedAt: vol.LastUsedAt,
			Belonging: belongs[vol.TeamID], Shares: append([]ShareOut{}, shares[vol.ID]...),
		}
		if showExternal && vol.ExternalClaim != "" {
			out[i].ExternalClaim = vol.ExternalClaim
		}
		if m, ok := managed[vol.ID]; ok {
			out[i].Managed = &m
		}
	}
	return out, nil
}

func (v *Volumes) reply(ctx context.Context, q db.DBTX, actor *authz.Principal, volume store.Volume, err error) (*api.Body[VolumeOut], error) {
	if err != nil {
		return nil, err
	}
	out, err := v.out(ctx, q, actor, volume)
	if err != nil {
		return nil, err
	}
	return api.Reply(out[0]), nil
}

type VolumeCreate struct {
	Name          string                  `json:"name" minLength:"1" maxLength:"128"`
	SizeMB        *int64                  `json:"size_mb,omitempty" required:"false" minimum:"64" maximum:"1073741824" doc:"Required for managed volumes; optional when adopting an external PVC (observed from cluster capacity)."`
	Class         string                  `json:"class" required:"false" doc:"A volume class the worker offers; empty takes its default one."`
	TeamID        api.Nullable[uuid.UUID] `json:"team_id,omitzero" doc:"Defaults to the caller's personal team."`
	WorkerID      api.Nullable[uuid.UUID] `json:"worker_id,omitzero" doc:"The worker to create it on; required when external_claim is set, otherwise unset leaves it on none until a workspace mounts it."`
	ExternalClaim string                  `json:"external_claim,omitempty" required:"false" maxLength:"253" doc:"Pre-existing Kubernetes PVC name on worker_id to adopt without mutating or deleting it; requires storage:manage."`
	Shared        *bool                   `json:"shared,omitempty" nullable:"true" doc:"Optional override when adopting an external PVC (ReadWriteMany); defaults to the chosen volume class's shared flag."`
}

type VolumeClone struct {
	Name   string                  `json:"name" minLength:"1" maxLength:"128"`
	SizeMB *int64                  `json:"size_mb,omitempty" required:"false" minimum:"64" maximum:"1073741824" doc:"At least the size of the volume cloned; unset takes that."`
	TeamID api.Nullable[uuid.UUID] `json:"team_id,omitzero" doc:"The team the clone belongs to; unset takes the caller's personal team."`
}

type VolumeUpdate struct {
	Name *string `json:"name,omitempty" nullable:"true" minLength:"1" maxLength:"128"`
	// Volumes only grow.
	SizeMB *int64 `json:"size_mb,omitempty" nullable:"true" minimum:"64" maximum:"1073741824"`
}

type Volumes struct {
	d          *module.Deps
	teams      *team.Teams
	workers    *workers.Workers
	managers   Managers
	Reconciler *reconcile.Reconciler
	api        atomic.Pointer[api.API]

	loadMu    sync.Mutex
	loadGroup singleflight.Group
	loadMap   map[uuid.UUID]workers.Load
	loadAt    time.Time

	gcMu          sync.Mutex
	gcCursor      string
	gcLastSuccess *prometheus.GaugeVec
}

func (v *Volumes) registerMetrics() {
	if v.d == nil || v.d.Metrics == nil {
		return
	}
	gc := prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "idekube_gc_last_success_timestamp_seconds",
		Help: "Unix timestamp of the last successful run of a background maintenance job.",
	}, []string{"job"})
	if err := v.d.Metrics.Register(gc); err != nil {
		if already, ok := errors.AsType[prometheus.AlreadyRegisteredError](err); ok {
			if existing, ok := already.ExistingCollector.(*prometheus.GaugeVec); ok {
				gc = existing
			}
		}
	}
	v.gcLastSuccess = gc
}

func (v *Volumes) recordGCSuccess(job string) {
	if v != nil && v.gcLastSuccess != nil {
		v.gcLastSuccess.WithLabelValues(job).Set(float64(time.Now().Unix()))
	}
}

func validateVolumeName(name string) error {
	for _, r := range name {
		if unicode.IsControl(r) {
			return apierr.Invalid("name: must not contain control characters")
		}
	}
	return nil
}

const volumeLoadCacheTTL = 5 * time.Second

func (v *Volumes) readPool() *pgxpool.Pool {
	if a := v.api.Load(); a != nil {
		return a.ReadPool()
	}
	if v.d != nil {
		return v.d.Pool
	}
	return nil
}

func (v *Volumes) loads(ctx context.Context, q db.DBTX) (map[uuid.UUID]workers.Load, error) {
	fetch := func(src db.DBTX) (map[uuid.UUID]workers.Load, error) {
		rows, err := store.New(src).WorkerLoads(ctx)
		if err != nil {
			return nil, err
		}
		out := make(map[uuid.UUID]workers.Load, len(rows))
		for _, row := range rows {
			out[*row.WorkerID] = workers.Load{Count: row.Volumes, StorageMB: row.StorageMb}
		}
		return out, nil
	}
	if tx, ok := q.(*db.Tx); ok && tx.Active() {
		return fetch(tx)
	}
	v.loadMu.Lock()
	if !v.loadAt.IsZero() && time.Since(v.loadAt) < volumeLoadCacheTTL {
		out := maps.Clone(v.loadMap)
		v.loadMu.Unlock()
		return out, nil
	}
	v.loadMu.Unlock()

	src := q
	if pool := v.readPool(); pool != nil {
		src = pool
	}
	res, err, _ := v.loadGroup.Do("loads", func() (any, error) {
		v.loadMu.Lock()
		if !v.loadAt.IsZero() && time.Since(v.loadAt) < volumeLoadCacheTTL {
			out := maps.Clone(v.loadMap)
			v.loadMu.Unlock()
			return out, nil
		}
		v.loadMu.Unlock()

		out, err := fetch(src)
		if err != nil {
			return nil, err
		}
		v.loadMu.Lock()
		v.loadMap = out
		v.loadAt = time.Now()
		v.loadMu.Unlock()
		return maps.Clone(out), nil
	})
	if err != nil {
		return nil, err
	}
	return maps.Clone(res.(map[uuid.UUID]workers.Load)), nil
}

func (v *Volumes) loadOne(ctx context.Context, q db.DBTX, on uuid.UUID) (workers.Load, error) {
	row, err := store.New(q).WorkerLoad(ctx, &on)
	if err != nil {
		return workers.Load{}, err
	}
	return workers.Load{Count: row.Volumes, StorageMB: row.StorageMb}, nil
}

// LockVolumes locks the given volume rows in canonical ID order inside tx so
// callers that later remount them never acquire volume locks after worker
// capacity locks.
func (v *Volumes) LockVolumes(ctx context.Context, tx *db.Tx, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	_, err := store.New(tx).LockVolumes(ctx, store.LockVolumesParams{Ids: ids})
	return err
}

func New(d *module.Deps, teams *team.Teams, fleet *workers.Workers) *Volumes {
	v := &Volumes{d: d, teams: teams, workers: fleet}
	v.registerMetrics()
	v.Reconciler = &reconcile.Reconciler{
		Table: table, Kind: "volume", Handle: v.handle, Finalize: v.finalize, Held: fleet.Registry.Held, Changed: v.changed,
	}
	fleet.Registry.OnAttach(func() { _ = v.Reconciler.Wake(context.Background()) })
	fleet.OnDelete(func(id uuid.UUID) {
		v.loadMu.Lock()
		delete(v.loadMap, id)
		v.loadMu.Unlock()
	})
	workers.Serve(fleet, v.target)
	workers.Serve(fleet, v.listExternalVolumes)
	fleet.TellFor(worker.ExternalVolumeWatch, v.externalVolumesNotice)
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
		Version: func(ctx context.Context, q db.DBTX, on uuid.UUID, features []worker.Feature) (string, error) {
			return store.New(q).VersionOn(ctx, store.VersionOnParams{
				WorkerID:        on,
				IncludeExternal: slices.Contains(features, worker.ExternalVolumeWatch),
			})
		},
		Rows: func(ctx context.Context, q db.DBTX, on uuid.UUID) ([]workers.Held, error) {
			rows, err := store.New(q).RowsOn(ctx, on)
			out := make([]workers.Held, len(rows))
			for i, r := range rows {
				out[i] = workers.Held{Kind: worker.Volume, ID: r.ID, Name: r.Name, Deleting: r.Deleting}
			}
			return out, err
		},
		Detach: func(ctx context.Context, tx *db.Tx, on uuid.UUID) error {
			return store.New(tx).DetachArchives(ctx, on)
		},
		Forget:  v.forget,
		Load:    v.loads,
		LoadOne: v.loadOne,
		Drain:   v.drain,
	})
	return v
}

func (v *Volumes) requested(tx *db.Tx) {
	tx.OnCommit(v.d.Bus.PublishAfter(reconcile.Topic))
}

func (v *Volumes) nudgeExternal(tx *db.Tx) {
	if v.workers != nil {
		v.workers.NudgeTell(tx)
	}
}

// Get returns a volume the actor may see; to change it, pass write, which
// locks its team, then it, and refuses a volume under deletion. A volume
// created in a team is private to its creator and team admins unless shared.
func (v *Volumes) Get(ctx context.Context, tx *db.Tx, actor *authz.Principal, id string, write bool) (store.Volume, error) {
	if write {
		return v.fetchWrite(ctx, tx, actor, id, readOverride(actor))
	}
	volume, err := store.New(tx).GetVolume(ctx, id)
	if db.IsNotFound(err) {
		return store.Volume{}, apierr.NotFound("not_found", "volume not found")
	}
	if err != nil {
		return volume, err
	}
	if actor.Can(Read) || actor.Can(Maintain) || actor.Can(Manage) {
		return volume, nil
	}
	level, err := team.LevelOf(ctx, tx, actor, volume.TeamID)
	if err != nil {
		return volume, err
	}
	if level >= team.Admin || (level != team.None && (volume.CreatedBy == nil || *volume.CreatedBy == actor.ID)) {
		return volume, nil
	}
	shared, err := store.New(tx).SharedToMember(ctx, store.SharedToMemberParams{VolumeID: id, UserID: actor.ID})
	if err != nil {
		return volume, err
	}
	if shared {
		return volume, nil
	}
	return store.Volume{}, apierr.NotFound("not_found", "volume not found")
}

// maintain returns a volume actor may operate on (archive, restore or delete),
// locked with its team and refusing a volume under deletion.
func (v *Volumes) maintain(ctx context.Context, tx *db.Tx, actor *authz.Principal, id string) (store.Volume, error) {
	return v.fetchWrite(ctx, tx, actor, id, maintainOverride(actor))
}

func (v *Volumes) fetchWrite(ctx context.Context, tx *db.Tx, actor *authz.Principal, id string, ov team.Override) (store.Volume, error) {
	volume, err := v.fetch(ctx, tx, actor, id, true, ov)
	if err != nil {
		if apierr.IsNotFound(err) && volume.ID != "" && volume.DeletedAt == nil && (actor.Can(Read) || actor.Can(Maintain)) {
			return volume, apierr.Forbidden("forbidden", "only its creator, a team admin or %s may change this volume", ov.Manage)
		}
		// Hide existence of another member's unshared private volume.
		if apiErr, ok := errors.AsType[*apierr.Error](err); ok && apiErr.Status == http.StatusForbidden && !actor.Can(Read) && !actor.Can(Maintain) {
			shared, serr := store.New(tx).SharedToMember(ctx, store.SharedToMemberParams{VolumeID: id, UserID: actor.ID})
			if serr != nil {
				return volume, serr
			}
			if !shared {
				return store.Volume{}, apierr.NotFound("not_found", "volume not found")
			}
		}
		return volume, err
	}
	return volume, nil
}

func (v *Volumes) fetch(ctx context.Context, tx *db.Tx, actor *authz.Principal, id string, write bool, ov team.Override) (store.Volume, error) {
	return team.Fetch(ctx, tx, v.teams, actor, write, ov, "volume",
		func(lock bool) (Volume, error) {
			if lock {
				return store.New(tx).LockVolume(ctx, id)
			}
			return store.New(tx).GetVolume(ctx, id)
		},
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
	Class string
	// The workspace that mounts it from the start, at MountPath; it is
	// deleted with that workspace if AutoDelete, as long as no other
	// workspace mounts it then.
	MountedBy  string
	MountPath  string
	AutoDelete bool
	// The worker the volume goes to; nil leaves it on none until a
	// workspace mounts it.
	Worker uuid.UUID
	// Worker was chosen by the user, not by the workspace it belongs to.
	Chosen bool
	// The volume of the same worker it is filled from, as a clone.
	CloneOf string
	// True when CloneOf refers to an adopted external volume, requiring
	// worker.ExternalVolumes in addition to worker.VolumeClones.
	CloneOfExternal bool
	// Pre-existing cluster PVC name adopted by an admin without creating,
	// mutating or deleting it.
	ExternalClaim string
	// Optional shared (RWX) override when adopting an external PVC.
	SharedOverride *bool
}

// Insert creates a volume and schedules it. The caller holds the team lock
// and has checked the quota.
func (v *Volumes) Insert(ctx context.Context, tx *db.Tx, in NewVolume) (store.Volume, error) {
	if in.ExternalClaim != "" {
		if in.CloneOf != "" {
			return store.Volume{}, apierr.Invalid("external_claim cannot be combined with clone_of")
		}
		if in.Worker == uuid.Nil {
			return store.Volume{}, apierr.Invalid("external_claim requires worker_id")
		}
		if err := worker.ValidateClaimName(in.ExternalClaim); err != nil {
			return store.Volume{}, apierr.Invalid("external_claim: %v", err)
		}
	}
	needs := workers.Need{VolumeClass: in.Class, Volume: true}
	if in.ExternalClaim == "" {
		needs.StorageMB = in.SizeMB
	}
	var cloneOf *string
	if in.CloneOf != "" {
		needs.Features = append(needs.Features, worker.VolumeClones)
		cloneOf = &in.CloneOf
		if in.CloneOfExternal {
			needs.Features = append(needs.Features, worker.ExternalVolumes)
		}
	}
	if in.ExternalClaim != "" {
		needs.Features = append(needs.Features, worker.ExternalVolumes)
	}
	var (
		cfg   worker.Config
		place *uuid.UUID
		err   error
	)
	switch {
	case in.Worker == uuid.Nil:
		cfg, err = v.workers.Offered(ctx, tx)
	case in.Chosen:
		cfg, err = v.workers.Pick(ctx, tx, in.Worker, needs)
		place = &in.Worker
	default:
		cfg, err = v.workers.Offers(ctx, tx, in.Worker, needs)
		place = &in.Worker
	}
	if err != nil {
		return store.Volume{}, err
	}
	name := in.Class
	if name == "" && len(cfg.VolumeClasses) > 0 {
		name = cfg.DefaultVolumeClass()
	}
	class, ok := cfg.VolumeClass(name)
	if !ok {
		return store.Volume{}, apierr.New(http.StatusUnprocessableEntity, "worker_unoffered",
			"volume class %q is offered by no worker", name)
	}
	shared := class.Shared
	if in.ExternalClaim != "" && in.SharedOverride != nil {
		shared = *in.SharedOverride
	}
	if in.MountedBy != "" {
		if err := worker.ValidateMountPath(in.MountPath); err != nil {
			return store.Volume{}, apierr.Invalid("mount_path: %v", err)
		}
	}
	q := store.New(tx)
	volume, err := q.CreateVolume(ctx, store.CreateVolumeParams{
		ID: security.ShortID(), TeamID: in.Team, CreatedBy: in.Creator, Name: in.Name, SizeMB: in.SizeMB,
		Class: name, Shared: shared, AutoDelete: in.AutoDelete, WorkerID: place, CloneOf: cloneOf,
		ExternalClaim: in.ExternalClaim,
	})
	if err != nil {
		return volume, err
	}
	if in.MountedBy != "" {
		err = q.CreateMount(ctx, store.CreateMountParams{
			VolumeID: volume.ID, Shared: volume.Shared, WorkspaceID: in.MountedBy, MountPath: in.MountPath,
		})
	}
	if err == nil && place != nil {
		v.requested(tx)
		if in.ExternalClaim != "" {
			v.nudgeExternal(tx)
		}
	}
	return volume, err
}

func (v *Volumes) create(ctx context.Context, tx *db.Tx, actor *authz.Principal, teamID uuid.UUID, in VolumeCreate) (store.Volume, error) {
	if err := validateVolumeName(in.Name); err != nil {
		return store.Volume{}, err
	}
	external := in.ExternalClaim != ""
	if external {
		if !actor.Can(Manage) {
			return store.Volume{}, apierr.Forbidden("forbidden", "adopting an external volume requires %s", Manage)
		}
		if err := worker.ValidateClaimName(in.ExternalClaim); err != nil {
			return store.Volume{}, apierr.Invalid("external_claim: %v", err)
		}
		if !in.WorkerID.Valid || in.WorkerID.Value == uuid.Nil {
			return store.Volume{}, apierr.Invalid("external_claim requires worker_id")
		}
	} else {
		if in.Shared != nil {
			return store.Volume{}, apierr.Invalid("shared can only be set when adopting an external volume")
		}
		if in.SizeMB == nil {
			return store.Volume{}, apierr.Invalid("size_mb is required")
		}
	}
	var sizeMB int64
	if in.SizeMB != nil {
		sizeMB = *in.SizeMB
	}
	if err := team.MayCreate(ctx, tx, actor, teamID, Manage); err != nil {
		return store.Volume{}, err
	}
	locked, err := v.teams.Lock(ctx, tx, teamID)
	if err != nil {
		return store.Volume{}, err
	}
	if err := team.MayCreate(ctx, tx, actor, teamID, Manage); err != nil {
		return store.Volume{}, err
	}
	if !external {
		if err := v.teams.Admit(ctx, tx, locked, &actor.ID, false, team.Delta{Dimension: "storage_mb", N: sizeMB}); err != nil {
			return store.Volume{}, err
		}
	}
	volume, err := v.Insert(ctx, tx, NewVolume{
		Team: teamID, Creator: &actor.ID, Name: in.Name, SizeMB: sizeMB, Class: in.Class,
		Worker: in.WorkerID.Value, Chosen: in.WorkerID.Valid,
		ExternalClaim: in.ExternalClaim, SharedOverride: in.Shared,
	})
	if err != nil {
		return volume, err
	}
	detail := audit.Detail{"name": volume.Name, "size_mb": volume.SizeMB}
	if external {
		detail["external_claim"] = volume.ExternalClaim
	}
	return volume, v.d.Audit.Record(audit.WithTeam(ctx, volume.TeamID), tx, actor, "volume.create", volume.ID, detail)
}

// save writes a volume's attributes back; resized volumes need Request.
func save(ctx context.Context, tx *db.Tx, volume store.Volume) (store.Volume, error) {
	return store.New(tx).UpdateVolume(ctx, store.UpdateVolumeParams{
		ID: volume.ID, Name: volume.Name, SizeMB: volume.SizeMB, AutoDelete: volume.AutoDelete,
	})
}

// Volume is a volume as the store holds it.
type Volume = store.Volume

// Mounter is a workspace that mounts volumes.
type Mounter struct {
	Workspace string
	Team      uuid.UUID
	Worker    uuid.UUID
	Actor     *authz.Principal
}

type VolumeBatch struct {
	IDs      []string                `json:"ids" minItems:"1" maxItems:"50"`
	Action   string                  `json:"action" enum:"delete,archive,restore"`
	WorkerID api.Nullable[uuid.UUID] `json:"worker_id,omitzero" doc:"Target worker when restoring; unset restores each volume to its current worker."`
}

// Mount is a volume as a workspace mounts it.
type Mount struct {
	VolumeID  string `json:"volume_id" maxLength:"16"`
	MountPath string `json:"mount_path" pattern:"^/[^\\s]*$" maxLength:"256" patternDescription:"an absolute path without spaces"`
	SubPath   string `json:"sub_path,omitempty" required:"false" maxLength:"512" doc:"Optional relative directory inside the volume to mount."`
	ReadOnly  bool   `json:"read_only,omitempty" required:"false" doc:"Mounted read-only, e.g. a dataset several workspaces share."`
}

// Home is the volume a workspace was made with and only it mounts.
type Home struct {
	ID     string
	SizeMB int64
	Class  string
}

// HomeOf returns a workspace's home, if it has one.
func HomeOf(ctx context.Context, q db.DBTX, workspace string) (Home, bool, error) {
	v, err := store.New(q).HomeOf(ctx, workspace)
	if db.IsNotFound(err) {
		return Home{}, false, nil
	}
	return Home{ID: v.ID, SizeMB: v.SizeMB, Class: v.Class}, err == nil, err
}

// ResolvedMount carries the underlying cluster claim name for worker reconciliation
// without exposing ClaimName on public Mount request/response DTOs.
type ResolvedMount struct {
	Mount
	ClaimName string
}

// Mounts lists what a workspace mounts, by path.
func Mounts(ctx context.Context, q db.DBTX, workspace string) ([]Mount, error) {
	rows, err := store.New(q).ListMounts(ctx, workspace)
	mounts := make([]Mount, len(rows))
	for i, r := range rows {
		mounts[i] = Mount{VolumeID: r.VolumeID, MountPath: r.MountPath, SubPath: r.SubPath, ReadOnly: r.ReadOnly}
	}
	return mounts, err
}

// ResolvedMounts lists what a workspace mounts, by path, including any adopted
// external PVC claim name for worker reconciliation.
func ResolvedMounts(ctx context.Context, q db.DBTX, workspace string) ([]ResolvedMount, error) {
	rows, err := store.New(q).ListMounts(ctx, workspace)
	mounts := make([]ResolvedMount, len(rows))
	for i, r := range rows {
		mounts[i] = ResolvedMount{
			Mount:     Mount{VolumeID: r.VolumeID, MountPath: r.MountPath, SubPath: r.SubPath, ReadOnly: r.ReadOnly},
			ClaimName: r.ExternalClaim,
		}
	}
	return mounts, err
}

// Remount makes a workspace mount exactly the volumes given, of its team and
// on its worker, or on none yet: the workspace's is theirs then. Volumes shared
// with access "clone" automatically create a private auto-deleted copy for the
// workspace. It returns what it mounts anew or differently and what it no
// longer mounts. A volume that is not shared is mounted by one workspace at
// most, and a path holds one volume; the database holds both. The caller holds
// the team's lock and has checked that the actor may use the volumes it adds;
// the workspace converges once it is requested again.
func (v *Volumes) Remount(ctx context.Context, tx *db.Tx, to Mounter, want []Mount) (mounted, unmounted []Mount, err error) {
	ids := make([]string, 0, len(want))
	paths := map[string]bool{}
	counts := make(map[string]int, len(want))
	for _, m := range want {
		if err := worker.ValidateMountPath(m.MountPath); err != nil {
			return nil, nil, apierr.Invalid("mount_path: %v", err)
		}
		if err := worker.ValidateSubPath(m.SubPath); err != nil {
			return nil, nil, apierr.Invalid("sub_path: %v", err)
		}
		if paths[m.MountPath] {
			return nil, nil, apierr.Conflict("mount_path_taken", "'%s' is used by two volumes", m.MountPath)
		}
		paths[m.MountPath] = true
		if counts[m.VolumeID] == 0 {
			ids = append(ids, m.VolumeID)
		}
		counts[m.VolumeID]++
	}
	q := store.New(tx)
	locked, err := q.LockVolumes(ctx, store.LockVolumesParams{Ids: ids, WorkspaceID: to.Workspace})
	if err != nil {
		return nil, nil, err
	}
	volumes := map[string]store.Volume{}
	for _, volume := range locked {
		volumes[volume.ID] = volume
	}
	for _, id := range ids {
		if counts[id] > 1 {
			if volume, ok := volumes[id]; ok && volume.DeletedAt == nil && !volume.Shared {
				return nil, nil, apierr.Invalid("non-shared volume %s cannot be mounted more than once", id)
			}
		}
	}
	current, err := Mounts(ctx, tx, to.Workspace)
	if err != nil {
		return nil, nil, err
	}
	// What changes goes first, so that a path may pass from one volume to another.
	var fullyUnmounted []string
	for _, m := range current {
		if !slices.Contains(want, m) {
			if err := q.DeleteMountByPath(ctx, store.DeleteMountByPathParams{WorkspaceID: to.Workspace, MountPath: m.MountPath}); err != nil {
				return nil, nil, err
			}
			stillMounted := slices.ContainsFunc(want, func(o Mount) bool { return o.VolumeID == m.VolumeID })
			replaced := slices.ContainsFunc(want, func(o Mount) bool {
				return o.VolumeID == m.VolumeID && !slices.Contains(current, o)
			})
			if !stillMounted || !replaced {
				unmounted = append(unmounted, m)
			}
			if !stillMounted && !slices.Contains(fullyUnmounted, m.VolumeID) {
				fullyUnmounted = append(fullyUnmounted, m.VolumeID)
				if err := q.Release(ctx, store.ReleaseParams{VolumeID: m.VolumeID, WorkspaceID: to.Workspace}); err != nil {
					return nil, nil, err
				}
			}
		}
	}
	for _, m := range want {
		if slices.Contains(current, m) {
			continue
		}
		volume, ok := volumes[m.VolumeID]
		if !ok || volume.DeletedAt != nil {
			return nil, nil, apierr.NotFound("not_found", "volume %s not found", m.VolumeID)
		}
		// Keep an existing mount whose mount_path changed without widening access
		// or altering its sub_path (e.g. a sub_path or read-only mount added by a team admin).
		keptPrivilege := slices.ContainsFunc(current, func(prev Mount) bool {
			return prev.VolumeID == m.VolumeID && prev.SubPath == m.SubPath && (m.ReadOnly || !prev.ReadOnly)
		})
		access := accessOwner
		if !keptPrivilege {
			access, err = v.mountAccess(ctx, tx, to.Actor, volume, to.Team)
			if err != nil {
				return nil, nil, err
			}
		}
		if access == accessClone {
			if m.SubPath != "" {
				return nil, nil, apierr.Invalid("sub_path cannot be used when mounting a clone-shared volume")
			}
			cloned, err := v.cloneForMount(ctx, tx, to, volume)
			if err != nil {
				return nil, nil, err
			}
			if err := q.CreateMount(ctx, store.CreateMountParams{
				VolumeID: cloned.ID, Shared: cloned.Shared, WorkspaceID: to.Workspace, MountPath: m.MountPath, ReadOnly: m.ReadOnly,
			}); err != nil {
				return nil, nil, err
			}
			mounted = append(mounted, Mount{VolumeID: cloned.ID, MountPath: m.MountPath, ReadOnly: m.ReadOnly})
			continue
		}
		kind, state := Classify(volume)
		switch {
		case access == accessRO && !m.ReadOnly:
			return nil, nil, apierr.New(http.StatusUnprocessableEntity, "volume_shared_read_only",
				"volume %s is shared read-only with this team", m.VolumeID)
		case !CanMount(state):
			if IsArchivedOrTransferring(state) {
				return nil, nil, apierr.Conflict("volume_archived", "volume %s is archived or transferring; restore it first", volume.Name)
			}
			return nil, nil, apierr.Conflict("volume_lost", "volume %s is lost; recreate it before mounting", volume.Name)
		case CanBind(kind, state):
			if err := v.bind(ctx, tx, volume, to.Worker); err != nil {
				return nil, nil, err
			}
			workerID := to.Worker
			volume.WorkerID = &workerID
			volume.Phase = "pending"
			volumes[m.VolumeID] = volume
		case volume.WorkerID == nil:
			return nil, nil, apierr.Conflict("volume_archived", "volume %s is not on any worker; restore it first", volume.Name)
		case *volume.WorkerID != to.Worker:
			return nil, nil, apierr.New(http.StatusUnprocessableEntity, "volume_elsewhere",
				"volume %s is on another worker than the workspace", m.VolumeID)
		}
		if !volume.Shared {
			releasing, err := q.ReleasingFrom(ctx, store.ReleasingFromParams{VolumeID: m.VolumeID, WorkspaceID: to.Workspace})
			if err != nil {
				return nil, nil, err
			}
			if releasing {
				return nil, nil, apierr.Conflict("volume_releasing",
					"volume %s is still in use by the workspace it was taken from; try again once that one restarted", m.VolumeID)
			}
			if err := checkCopying(ctx, q, []string{volume.ID}); err != nil {
				return nil, nil, err
			}
		}
		if err := q.Unrelease(ctx, store.UnreleaseParams{VolumeID: m.VolumeID, WorkspaceID: to.Workspace}); err != nil {
			return nil, nil, err
		}
		if err := q.CreateMount(ctx, store.CreateMountParams{
			VolumeID: m.VolumeID, Shared: volume.Shared, WorkspaceID: to.Workspace, MountPath: m.MountPath, SubPath: m.SubPath, ReadOnly: m.ReadOnly,
		}); err != nil {
			return nil, nil, err
		}
		mounted = append(mounted, m)
	}
	for _, id := range fullyUnmounted {
		// A volume made with a workspace outlives it once it is taken away from it.
		if volume := volumes[id]; volume.AutoDelete {
			volume.AutoDelete = false
			if _, err := save(ctx, tx, volume); err != nil {
				return nil, nil, err
			}
		}
	}
	return mounted, unmounted, nil
}

// cloneForMount creates a private auto-deleted copy of source for a workspace
// mounting a clone-shared volume, charged to the workspace's team quota.
func (v *Volumes) cloneForMount(ctx context.Context, tx *db.Tx, to Mounter, source store.Volume) (store.Volume, error) {
	switch {
	case source.Archive != nil:
		return store.Volume{}, apierr.Conflict("volume_archived", "cannot clone an archived volume; restore it first")
	case source.WorkerID == nil || source.BoundAt == nil:
		return store.Volume{}, apierr.Conflict("volume_empty", "the volume holds nothing yet to clone")
	case *source.WorkerID != to.Worker:
		return store.Volume{}, apierr.New(http.StatusUnprocessableEntity, "volume_elsewhere",
			"volume %s is on another worker than the workspace", source.ID)
	}
	if !source.Shared {
		used, err := store.New(tx).InUse(ctx, source.ID)
		if err != nil {
			return store.Volume{}, err
		}
		if used {
			return store.Volume{}, apierr.Conflict("volume_clone_busy",
				"volume %s is in use by a running workspace and cannot be cloned while mounted; stop that workspace first", source.Name)
		}
	}
	baseSize := source.SizeMB
	if source.CapacityMb != nil && *source.CapacityMb > baseSize {
		baseSize = *source.CapacityMb
	}
	if baseSize < 64 {
		return store.Volume{}, apierr.Conflict("volume_empty", "the volume holds nothing yet to clone")
	}
	var creator *uuid.UUID
	if to.Actor != nil {
		creator = &to.Actor.ID
	}
	lockedTeam, err := v.teams.Lock(ctx, tx, to.Team)
	if err != nil {
		return store.Volume{}, err
	}
	if err := v.teams.Admit(ctx, tx, lockedTeam, creator, false, team.Delta{Dimension: "storage_mb", N: baseSize}); err != nil {
		return store.Volume{}, err
	}
	made, err := v.Insert(ctx, tx, NewVolume{
		Team: to.Team, Creator: creator, Name: text.Clip(source.Name+" copy", 128), SizeMB: baseSize,
		Class: source.Class, AutoDelete: true, Worker: *source.WorkerID, CloneOf: source.ID,
		CloneOfExternal: source.ExternalClaim != "",
	})
	if err != nil {
		return made, err
	}
	return made, v.d.Audit.Record(audit.WithTeam(ctx, made.TeamID), tx, to.Actor, "volume.clone", made.ID,
		audit.Detail{"name": made.Name, "from": source.ID, "team": to.Team.String(), "workspace": to.Workspace})
}

// bind puts a volume that is on no worker yet on the one given, which must
// offer its class. The caller holds the volume's row lock.
func (v *Volumes) bind(ctx context.Context, tx *db.Tx, volume store.Volume, on uuid.UUID) error {
	needs := workers.Need{VolumeClass: volume.Class, Volume: true}
	if volume.ExternalClaim == "" {
		needs.StorageMB = volume.SizeMB
	}
	if _, err := v.workers.Offers(ctx, tx, on, needs); err != nil {
		return err
	}
	if _, err := store.New(tx).BindVolume(ctx, store.BindVolumeParams{ID: volume.ID, WorkerID: &on}); err != nil {
		return err
	}
	return v.Request(ctx, tx, volume.ID)
}

// Settled lets other workspaces mount the volumes a workspace let go of,
// once it was seen running or stopped without them: its pod that mounted
// them is gone.
func (v *Volumes) Settled(ctx context.Context, tx *db.Tx, workspace string) error {
	return store.New(tx).Settle(ctx, workspace)
}

// AcknowledgeUnshare lets the next observation release a removed mount.
// The caller locks the workspace and requests its new generation in this transaction.
func AcknowledgeUnshare(ctx context.Context, tx *db.Tx, volume, workspace string) error {
	return store.New(tx).AcknowledgeUnshare(ctx, store.AcknowledgeUnshareParams{VolumeID: volume, WorkspaceID: workspace})
}

// Leave lets go of the volumes of a workspace that is gone: those made with
// it are deleted unless another workspace mounts them, the others unmounted.
// The volumes are locked as Remount locks them, so that none is deleted
// that another workspace mounted meanwhile.
func (v *Volumes) Leave(ctx context.Context, tx *db.Tx, workspace string) error {
	q := store.New(tx)
	attached, err := q.LockVolumes(ctx, store.LockVolumesParams{Ids: []string{}, WorkspaceID: workspace})
	if err != nil {
		return err
	}
	for _, volume := range attached {
		if err := q.DeleteVolumeWorkspaceMounts(ctx, store.DeleteVolumeWorkspaceMountsParams{VolumeID: volume.ID, WorkspaceID: workspace}); err != nil {
			return err
		}
		mounted, err := q.VolumeMounted(ctx, volume.ID)
		if err != nil {
			return err
		}
		switch {
		case volume.AutoDelete && !mounted:
			err = v.MarkDeleted(ctx, tx, volume.ID)
		case volume.AutoDelete:
			volume.AutoDelete = false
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
		if err := validateVolumeName(*in.Name); err != nil {
			return volume, err
		}
		volume.Name = *in.Name
	}
	if in.SizeMB != nil && *in.SizeMB != volume.SizeMB {
		kind, state := Classify(volume)
		if kind == KindExternal {
			return volume, apierr.Conflict("volume_external", "an adopted external volume cannot be resized; manage its PVC directly in Kubernetes")
		}
		if !CanResize(kind, state) {
			if IsArchivedOrTransferring(state) {
				return volume, apierr.Conflict("volume_archived", "an archived or transferring volume cannot be resized")
			}
			return volume, apierr.Conflict("volume_not_ready", "volume cannot be resized in its current state")
		}
		if *in.SizeMB < volume.SizeMB {
			return volume, apierr.BadRequest("volume_shrink", "a volume cannot shrink")
		}
		managed, err := v.managed(ctx, tx, []string{volume.ID})
		if err != nil {
			return volume, err
		}
		if m, ok := managed[volume.ID]; ok {
			return volume, apierr.Conflict("volume_managed", "the volume is the home of a part of %s %q, and grows only with it", m.Kind, m.Name)
		}
		// One on no worker has no claim yet, which will be made at its size.
		if volume.WorkerID != nil {
			cfg, err := v.workers.Config(ctx, tx, *volume.WorkerID)
			if err != nil {
				return volume, err
			}
			class, ok := cfg.VolumeClass(volume.Class)
			if !ok || !class.Expandable {
				return volume, apierr.Conflict("volume_fixed_size", "volumes of class '%s' cannot grow", volume.Class)
			}
			grows, err := v.workers.Grows(ctx, tx, *volume.WorkerID, class.StorageClass)
			if err != nil {
				return volume, err
			}
			if !grows {
				return volume, apierr.Conflict("volume_fixed_size", "volumes of class '%s' cannot grow", volume.Class)
			}
		}
		locked, err := v.teams.Lock(ctx, tx, volume.TeamID)
		if err != nil {
			return volume, err
		}
		extra := team.Delta{Dimension: "storage_mb", N: *in.SizeMB - volume.SizeMB}
		if err := v.teams.Admit(ctx, tx, locked, volume.CreatedBy, false, extra); err != nil {
			return volume, err
		}
		if volume.WorkerID != nil && (volume.Archive == nil || *volume.Archive != archiveArchived) {
			if _, err := v.workers.Offers(ctx, tx, *volume.WorkerID, workers.Need{
				VolumeClass: volume.Class,
				Volume:      true,
				StorageMB:   *in.SizeMB,
				Held:        workers.Load{StorageMB: volume.SizeMB},
			}); err != nil {
				return volume, err
			}
		}
		volume.SizeMB, resized = *in.SizeMB, true
	}
	volume, err := save(ctx, tx, volume)
	if err != nil {
		return volume, err
	}
	if resized && volume.WorkerID != nil {
		if err := v.Request(ctx, tx, volume.ID); err != nil {
			return volume, err
		}
	}
	return volume, v.d.Audit.Record(audit.WithTeam(ctx, volume.TeamID), tx, actor, "volume.update", volume.ID,
		audit.Detail{"name": volume.Name, "size_mb": volume.SizeMB})
}

// Request has the reconciler bring the volume's claim in line again.
func (v *Volumes) Request(ctx context.Context, tx *db.Tx, id string) error {
	return reconcile.Request(ctx, tx, table, id, v.d.Bus.PublishAfter(reconcile.Topic))
}

// MarkDeleted schedules a volume for deletion; one on no worker is gone at once.
// Any archive transfer associated with the volume is queued for object-store cleanup.
func (v *Volumes) MarkDeleted(ctx context.Context, tx *db.Tx, id string) error {
	q := store.New(tx)
	unbound, err := q.DeleteUnbound(ctx, id)
	if err != nil {
		return err
	}
	if len(unbound) > 0 {
		if unbound[0].ExternalClaim != "" {
			v.nudgeExternal(tx)
		}
		if unbound[0].TransferID != nil {
			return v.drop(ctx, tx, id, *unbound[0].TransferID)
		}
		return nil
	}
	marked, err := q.MarkVolumeDeleted(ctx, id)
	if err != nil {
		return err
	}
	if len(marked) > 0 && marked[0] != nil {
		if err := v.drop(ctx, tx, id, *marked[0]); err != nil {
			return err
		}
	}
	return v.Request(ctx, tx, id)
}

func (v *Volumes) delete(ctx context.Context, tx *db.Tx, actor *authz.Principal, volume store.Volume) error {
	mounted, err := store.New(tx).VolumeMounted(ctx, volume.ID)
	if err != nil {
		return err
	}
	if mounted {
		return apierr.Conflict("volume_attached", "detach the volume from the workspaces that mount it first")
	}
	if err := v.MarkDeleted(ctx, tx, volume.ID); err != nil {
		return err
	}
	return v.d.Audit.Record(audit.WithTeam(ctx, volume.TeamID), tx, actor, "volume.delete", volume.ID, audit.Detail{"name": volume.Name})
}

func usage(ctx context.Context, tx *db.Tx, teamID uuid.UUID, creator *uuid.UUID) (map[string]int64, error) {
	total, err := store.New(tx).StorageUsage(ctx, store.StorageUsageParams{TeamID: teamID, Creator: creator})
	return map[string]int64{"storage_mb": total.StorageMb, "archive_mb": total.ArchiveMb}, err
}

// Breakdown distinguishes requested storage by whether volumes are currently
// mounted on a workspace, unmounted (retained), or archived.
type Breakdown struct {
	NominalMB   int64 `json:"nominal_mb"`
	MountedMB   int64 `json:"mounted_mb"`
	UnmountedMB int64 `json:"unmounted_mb"`
	ArchivedMB  int64 `json:"archived_mb"`
}

// WorkerClassBreakdown summarizes mounted vs unmounted requested PVC capacity
// per worker and storage class.
type WorkerClassBreakdown struct {
	WorkerID         uuid.UUID `json:"worker_id"`
	Class            string    `json:"class"`
	TotalVolumes     int64     `json:"total_volumes"`
	MountedVolumes   int64     `json:"mounted_volumes"`
	UnmountedVolumes int64     `json:"unmounted_volumes"`
	NominalMB        int64     `json:"nominal_mb"`
	MountedMB        int64     `json:"mounted_mb"`
	UnmountedMB      int64     `json:"unmounted_mb"`
}

// StorageBreakdown reports a team's nominal, mounted, unmounted, and archived storage.
func StorageBreakdown(ctx context.Context, q db.DBTX, teamID uuid.UUID) (Breakdown, error) {
	row, err := store.New(q).StorageBreakdown(ctx, teamID)
	return Breakdown{
		NominalMB:   row.NominalMb,
		MountedMB:   row.MountedMb,
		UnmountedMB: row.UnmountedMb,
		ArchivedMB:  row.ArchivedMb,
	}, err
}

// WorkerStorageBreakdown reports mounted vs unmounted volume counts and nominal
// requested sizes grouped by worker and storage class.
func WorkerStorageBreakdown(ctx context.Context, q db.DBTX) ([]WorkerClassBreakdown, error) {
	rows, err := store.New(q).WorkerStorageBreakdown(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]WorkerClassBreakdown, 0, len(rows))
	for _, r := range rows {
		if r.WorkerID == nil {
			continue
		}
		out = append(out, WorkerClassBreakdown{
			WorkerID:         *r.WorkerID,
			Class:            r.Class,
			TotalVolumes:     r.TotalVolumes,
			MountedVolumes:   r.MountedVolumes,
			UnmountedVolumes: r.UnmountedVolumes,
			NominalMB:        r.NominalMb,
			MountedMB:        r.MountedMb,
			UnmountedMB:      r.UnmountedMb,
		})
	}
	return out, nil
}

// billable is what a team is charged for: a volume on no worker yet holds
// no storage.
func billable(ctx context.Context, tx *db.Tx, teamID uuid.UUID, _ *uuid.UUID) (map[string]int64, error) {
	total, err := store.New(tx).BillableStorage(ctx, teamID)
	return map[string]int64{"storage_mb": total.StorageMb, "archive_mb": total.ArchiveMb}, err
}

func (v *Volumes) release(ctx context.Context, tx *db.Tx, teamID uuid.UUID) error {
	q := store.New(tx)
	owned, err := q.ListOwnedVolumes(ctx, teamID)
	if err != nil {
		return err
	}
	for _, volume := range owned {
		mounted, err := q.OtherMountTeams(ctx, store.OtherMountTeamsParams{VolumeID: volume.ID, TeamID: teamID})
		if err != nil {
			return err
		}
		for _, other := range mounted {
			if err := v.unmountFrom(ctx, tx, volume, other, false); err != nil {
				return err
			}
		}
		if err := v.MarkDeleted(ctx, tx, volume.ID); err != nil {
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
	if volume.WorkerID == nil || volume.Claims != claimed.Claims || volume.Generation != claimed.Generation {
		// A new claim or a worker removal superseded this reconciliation.
		return reconcile.Outcome{Phase: volume.Phase}, nil
	}
	driver, err := v.workers.Registry.Get(*volume.WorkerID, worker.Volume)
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
	kind, state := Classify(volume)
	if state == StateArchivingRelease || state == StateArchived {
		if kind == KindExternal {
			return reconcile.Outcome{Phase: "failed", Message: "an adopted external volume cannot be archived"}, nil
		}
		// Archived, it holds no claim.
		seen, err := driver.Delete(ctx, worker.Ref(worker.Volume, volume.ID))
		if err != nil {
			return reconcile.Outcome{}, err
		}
		if seen.Phase != workerv1.Phase_PHASE_ABSENT {
			return reconcile.Outcome{Phase: archiving, Message: "releasing active storage", Requeue: reconcile.Retry}, nil
		}
		return reconcile.Outcome{Phase: archived}, nil
	}
	cloneSrc := cloneOf(volume)
	var cloneOfClaim string
	if cloneSrc != "" {
		src, err := store.New(v.d.Pool).GetVolume(ctx, cloneSrc)
		if err != nil && !db.IsNotFound(err) {
			return reconcile.Outcome{}, err
		}
		if err == nil {
			cloneOfClaim = src.ExternalClaim
		}
	}
	transfer := transferOf(volume)
	seen, err := driver.Apply(ctx, &workerv1.Apply{Spec: &workerv1.Apply_Volume{Volume: &workerv1.VolumeSpec{
		Id: volume.ID, SizeMb: uint64(volume.SizeMB), Class: volume.Class, Shared: volume.Shared,
		// A volume restored is claimed anew, holding nothing until its archive is in.
		Existing: volume.BoundAt != nil && transfer.GetDirection() != workerv1.TransferDirection_TRANSFER_DIRECTION_IN,
		CloneOf:  cloneSrc, CloneOfClaim: cloneOfClaim, Transfer: transfer,
		ExternalClaim: volume.ExternalClaim,
	}}, Generation: uint64(claimed.Generation)})
	if err != nil {
		return reconcile.Outcome{}, err
	}
	if transfer != nil {
		moving := archiving
		if transfer.Direction == workerv1.TransferDirection_TRANSFER_DIRECTION_IN {
			moving = restoring
		}
		switch seen.Phase {
		case workerv1.Phase_PHASE_READY:
			return v.transferred(ctx, volume)
		case workerv1.Phase_PHASE_PENDING:
			return reconcile.Outcome{Phase: moving, Message: seen.Message, Requeue: reconcile.Retry}, nil
		default:
			// Park failed transfer rows instead of recreating failing K8s Jobs forever.
			return reconcile.Outcome{Phase: "failed", Message: seen.Message}, nil
		}
	}
	if seen.CapacityMb > 0 {
		if err := store.New(v.d.Pool).SetCapacity(ctx, store.SetCapacityParams{ID: volume.ID, CapacityMb: new(int64(seen.CapacityMb))}); err != nil {
			return reconcile.Outcome{}, err
		}
	}
	if volume.ExternalClaim == "" && seen.Phase == workerv1.Phase_PHASE_FAILED && seen.CapacityMb > 0 && int64(seen.CapacityMb) < volume.SizeMB {
		return v.ungrow(ctx, volume, int64(seen.CapacityMb), seen.Message)
	}
	if seen.Phase == workerv1.Phase_PHASE_ABSENT {
		// Parked until someone says what to do; a claim that comes back, e.g.
		// restored by hand, is seen in a snapshot.
		return reconcile.Outcome{Phase: lost, Message: seen.Message}, nil
	}
	outcome, ok := applied[seen.Phase]
	if !ok {
		return reconcile.Outcome{}, fmt.Errorf("unexpected observation %s", seen.Phase)
	}
	outcome.Message = seen.Message
	return outcome, nil
}

// ungrow takes a volume whose storage refused to grow it back to what its
// claim holds, which frees the quota the growth took and what it is charged
// for; the claim, which did not change, is then of this size again.
func (v *Volumes) ungrow(ctx context.Context, volume store.Volume, held int64, why string) (reconcile.Outcome, error) {
	err := db.In(ctx, v.d.Pool, func(tx *db.Tx) error {
		back, err := store.New(tx).Ungrow(ctx, store.UngrowParams{ID: volume.ID, Asked: volume.SizeMB, CapacityMb: held})
		if db.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		return v.d.Audit.Record(audit.WithTeam(ctx, volume.TeamID), tx, nil, "volume.update", volume.ID,
			audit.Detail{"name": back.Name, "size_mb": back.SizeMB, "refused": why})
	})
	message := text.Clip("it could not grow: "+why, 500)
	// An older writer could have grown a claim before the initial copy ran.
	if volume.ClonePending {
		return reconcile.Outcome{Phase: "pending", Message: message, Requeue: reconcile.Retry}, err
	}
	return reconcile.Outcome{Phase: "ready", Message: message}, err
}

// A volume that held data and whose claim is gone from its worker's cluster.
const lost = "lost"

// changed records that a volume may hold data once it was ready, and
// publishes that one was lost.
func (v *Volumes) changed(ctx context.Context, tx *db.Tx, id, _, to string) error {
	q := store.New(tx)
	switch to {
	case "ready":
		return q.MarkBound(ctx, id)
	case archived:
		volume, err := q.GetVolume(ctx, id)
		if err != nil {
			return err
		}
		return v.archivedEvent(ctx, tx, volume)
	case lost:
		volume, err := q.GetVolume(ctx, id)
		if err != nil {
			return err
		}
		detail := map[string]any{"name": volume.Name, "team": volume.TeamID}
		if volume.CreatedBy != nil {
			detail["creator"] = *volume.CreatedBy
		}
		return v.d.Events.Publish(ctx, tx, events.Event{
			ID: fmt.Sprintf("volume.lost:%s:%d:%d", id, volume.Generation, volume.Claims), Type: "volume.lost", Target: id, Detail: detail,
		})
	}
	return nil
}

// LockMounts serializes a workspace's admission with archive and clone requests.
// Read the mounts again after locking since a share may have changed while waiting.
func LockMounts(ctx context.Context, tx *db.Tx, workspace string) error {
	q := store.New(tx)
	locked, err := q.LockVolumes(ctx, store.LockVolumesParams{Ids: []string{}, WorkspaceID: workspace})
	if err != nil {
		return err
	}
	var exclusive []string
	for _, volume := range locked {
		if !volume.Shared {
			exclusive = append(exclusive, volume.ID)
		}
	}
	return checkCopying(ctx, q, exclusive)
}

func checkCopying(ctx context.Context, q *store.Queries, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	busy, err := q.BusyCloneSources(ctx, ids)
	if err == nil && busy {
		return apierr.Conflict("volume_clone_busy", "wait for the copy of the volume to finish")
	}
	return err
}

// Lost names the volumes a workspace mounts whose data is gone: it does not
// start until each is recreated or no longer mounted.
func Lost(ctx context.Context, q db.DBTX, workspace string) ([]string, error) {
	rows, err := store.New(q).LostMounts(ctx, workspace)
	names := make([]string, len(rows))
	for i, r := range rows {
		names[i] = r.Name
	}
	return names, err
}

// CloningMount is a volume a workspace mounts that is still being filled by a
// clone job; the workspace waits until it is ready so no pod races with the job.
type CloningMount struct {
	ID            string
	Name          string
	Phase         string
	StatusMessage string
}

// Cloning lists the mounted volumes of workspace that are still cloning.
func Cloning(ctx context.Context, q db.DBTX, workspace string) ([]CloningMount, error) {
	rows, err := store.New(q).CloningMounts(ctx, workspace)
	out := make([]CloningMount, len(rows))
	for i, r := range rows {
		out[i] = CloningMount{ID: r.ID, Name: r.Name, Phase: r.Phase, StatusMessage: r.StatusMessage}
	}
	return out, err
}

// archivedFilter resolves the archived list filter: "all" when filtering by
// workspace_id (so mounted archived volumes stay visible), otherwise "exclude".
func archivedFilter(archived, workspaceID string) string {
	if archived != "" {
		return archived
	}
	if workspaceID != "" {
		return "all"
	}
	return "exclude"
}

// MountedBy lists the workspaces that mount a volume.
func MountedBy(ctx context.Context, q db.DBTX, volume string) ([]string, error) {
	return store.New(q).MountedBy(ctx, volume)
}

// forget removes a volume of a worker without the worker removing its claim,
// and with it what it mounts.
func (v *Volumes) forget(ctx context.Context, tx *db.Tx, actor *authz.Principal, on uuid.UUID, id string) error {
	volume, err := store.New(tx).LockVolume(ctx, id)
	if db.IsNotFound(err) || err == nil && (volume.WorkerID == nil || *volume.WorkerID != on) {
		return apierr.NotFound("not_found", "volume not found on this worker")
	}
	if err != nil {
		return err
	}
	if volume.DeletedAt == nil && volume.Archive != nil && *volume.Archive != archiveOut {
		return store.New(tx).DetachArchives(ctx, on)
	}
	if _, err := store.New(tx).DeleteVolume(ctx, id); err != nil {
		return err
	}
	if volume.ExternalClaim != "" {
		v.nudgeExternal(tx)
	}
	if volume.TransferID != nil {
		if err := v.drop(ctx, tx, volume.ID, *volume.TransferID); err != nil {
			return err
		}
	}
	return v.d.Audit.Record(audit.WithTeam(ctx, volume.TeamID), tx, actor, "volume.forget", id, audit.Detail{"name": volume.Name, "worker": on})
}

// recreate claims a lost volume again, holding nothing.
func (v *Volumes) recreate(ctx context.Context, tx *db.Tx, actor *authz.Principal, volume store.Volume) (store.Volume, error) {
	kind, state := Classify(volume)
	if kind == KindExternal {
		return volume, apierr.Conflict("volume_external", "an adopted external volume cannot be recreated")
	}
	if !CanRecreate(kind, state) {
		return volume, apierr.Conflict("volume_not_lost", "only a lost volume is recreated")
	}
	recreated, err := store.New(tx).Recreate(ctx, volume.ID)
	if db.IsNotFound(err) {
		return volume, apierr.Conflict("volume_not_lost", "only a lost volume is recreated")
	}
	if err != nil {
		return volume, err
	}
	if err := v.Request(ctx, tx, volume.ID); err != nil {
		return volume, err
	}
	return recreated, v.d.Audit.Record(audit.WithTeam(ctx, volume.TeamID), tx, actor, "volume.recreate", volume.ID, audit.Detail{"name": volume.Name})
}

// A volume may legitimately stay pending until its first consumer is scheduled.
// Failed rows (e.g. failed clone jobs) are parked so failing K8s Jobs are not
// recreated indefinitely.
var applied = map[workerv1.Phase]reconcile.Outcome{
	workerv1.Phase_PHASE_READY:   {Phase: "ready"},
	workerv1.Phase_PHASE_PENDING: {Phase: "pending", Requeue: 3 * reconcile.Retry},
	workerv1.Phase_PHASE_FAILED:  {Phase: "failed"},
}

const externalVolumesPage = 1000

func (v *Volumes) externalVolumesNotice(ctx context.Context, q db.DBTX, on uuid.UUID) (proto.Message, error) {
	version, err := store.New(q).ExternalVolumesVersionOn(ctx, on)
	if err != nil {
		return nil, err
	}
	return &workerv1.ExternalVolumesNotice{Version: version}, nil
}

func (v *Volumes) listExternalVolumes(ctx context.Context, on uuid.UUID, req *workerv1.ListExternalVolumes) (*workerv1.ExternalVolumesPage, error) {
	q := store.New(v.d.Pool)
	version, err := q.ExternalVolumesVersionOn(ctx, on)
	if err != nil {
		return nil, err
	}
	rows, err := q.ListExternalVolumesPage(ctx, store.ListExternalVolumesPageParams{
		WorkerID: on,
		Cursor:   req.GetCursor(),
		Lim:      externalVolumesPage + 1,
	})
	if err != nil {
		return nil, err
	}
	var nextCursor string
	if len(rows) > externalVolumesPage {
		rows = rows[:externalVolumesPage]
		nextCursor = rows[len(rows)-1].ID
	}
	volumes := make([]*workerv1.ExternalVolume, len(rows))
	for i, r := range rows {
		volumes[i] = &workerv1.ExternalVolume{
			Id:     r.ID,
			Claim:  r.ExternalClaim,
			Shared: r.Shared,
		}
	}
	return &workerv1.ExternalVolumesPage{
		Volumes:    volumes,
		NextCursor: nextCursor,
		Version:    version,
	}, nil
}

// diff compares what a worker's cluster holds with its volumes. One being
// deleted is looked at again until it is gone. Adopted external volumes are
// included only when the reporting agent advertises volume.external_watch.v1;
// they keep Kept=false so missing external PVCs never trip the cluster-wiped
// maintenance guard, and compare by phase and capacity rather than generation.
func diff(ctx context.Context, q db.DBTX, on uuid.UUID, seen map[string]*workerv1.ObjectStatus, features []worker.Feature) (workers.Compared, error) {
	watchExternal := slices.Contains(features, worker.ExternalVolumeWatch)
	held, err := store.New(q).HeldBy(ctx, store.HeldByParams{
		WorkerID:        on,
		IncludeExternal: watchExternal,
	})
	if err != nil {
		return workers.Compared{}, err
	}
	type extMeta struct {
		wasBound   bool
		capacityMB *int64
	}
	external := map[string]extMeta{}
	rows := make([]workers.Row, len(held))
	for i, r := range held {
		kept := r.Kept
		if r.External {
			kept = false
			external[r.ID] = extMeta{wasBound: r.Kept, capacityMB: r.CapacityMb}
		}
		rows[i] = workers.Row{ID: r.ID, Generation: int64(r.Generation), Phase: r.Phase, Deleted: r.Deleted, Kept: kept}
	}
	return workers.Compare(seen, rows, func(row workers.Row, status *workerv1.ObjectStatus) bool {
		if row.Deleted {
			return false
		}
		if ext, ok := external[row.ID]; ok {
			if status == nil {
				if ext.wasBound {
					return row.Phase == lost
				}
				return row.Phase == "failed"
			}
			outcome, ok := applied[status.GetPhase()]
			if !ok || outcome.Phase != row.Phase {
				return false
			}
			if status.GetCapacityMb() > 0 && (ext.capacityMB == nil || uint64(*ext.capacityMB) != status.GetCapacityMb()) {
				return false
			}
			return true
		}
		if status == nil && (row.Phase == lost || row.Phase == archived) {
			return true
		}
		outcome, ok := applied[status.GetPhase()]
		return status != nil && status.Generation == uint64(row.Generation) && ok && outcome.Phase == row.Phase
	}), nil
}

// MarkUsed records that the given workspaces, which run, use their volumes.
func MarkUsed(ctx context.Context, tx *db.Tx, workspaces []string) error {
	return store.New(tx).MarkUsed(ctx, workspaces)
}

func (v *Volumes) finalize(ctx context.Context, tx *db.Tx, id string) error {
	claims, err := store.New(tx).DeleteVolume(ctx, id)
	if err != nil {
		return err
	}
	if len(claims) > 0 && claims[0] != "" {
		v.nudgeExternal(tx)
	}
	return nil
}

// Public tells the UI whether volumes may be archived.
type Public struct {
	Archives bool `json:"archives" doc:"Whether an object store is set, to archive volumes to."`
}

type VolumePath struct {
	VolumeID string `path:"volume_id"`
}

func (v *Volumes) routes(a *api.API) {
	v.api.Store(a)
	op := func(method, path, id string) api.Op { return api.Operation(method, path, id, "volumes") }
	readScope := api.Scoped("volumes:read", Read, Maintain, Manage)
	writeScope := api.Scoped("volumes:write", Manage)
	maintainScope := api.Scoped("volumes:write", Maintain, Manage)
	v.shareRoutes(a)
	v.cloneRoutes(a)
	v.archiveRoutes(a)

	api.Register(a, op(http.MethodGet, "/v1/volumes", "list_volumes"), readScope,
		func(ctx context.Context, r *api.Request, in *struct {
			api.Paging
			Q           string    `query:"q"`
			All         bool      `query:"all" doc:"Every team's volumes instead of the caller's teams'; needs storage:read, storage:maintain or storage:manage."`
			TeamID      uuid.UUID `query:"team_id"`
			WorkspaceID string    `query:"workspace_id"`
			SharedWith  uuid.UUID `query:"shared_with" doc:"The volumes shared with this team, of whichever team."`
			Archived    string    `query:"archived" enum:"exclude,only,all," doc:"Whether to include archived volumes: exclude (default, except when workspace_id is set), only, or all."`
		},
		) (*api.Body[api.Page[VolumeOut]], error) {
			overseer := r.Actor.Can(Read) || r.Actor.Can(Maintain) || r.Actor.Can(Manage)
			archived := archivedFilter(in.Archived, in.WorkspaceID)
			filter := store.ListVolumesParams{
				Overseer: overseer, WorkspaceID: in.WorkspaceID, Archived: archived, Q: in.Q, Lim: in.Limit, Off: in.Offset,
			}
			if in.SharedWith != uuid.Nil {
				filter.SharedWith = &in.SharedWith
			}
			if !in.All || !overseer {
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
				Member: filter.Member, Overseer: filter.Overseer, TeamID: filter.TeamID, WorkspaceID: filter.WorkspaceID,
				Archived: filter.Archived, Q: filter.Q, SharedWith: filter.SharedWith,
			})
			if err != nil {
				return nil, err
			}
			items, err := v.out(ctx, r.Tx, r.Actor, rows...)
			return api.Reply(api.Page[VolumeOut]{Items: items, Total: total}), err
		})

	api.Register(a, api.Created(op(http.MethodPost, "/v1/volumes", "create_volume")), writeScope,
		func(ctx context.Context, r *api.Request, in *struct{ Body VolumeCreate }) (*api.Body[VolumeOut], error) {
			teamID := in.Body.TeamID.Value
			if !in.Body.TeamID.Valid {
				var err error
				if teamID, err = team.Personal(ctx, r.Tx, r.Actor.ID); err != nil {
					return nil, err
				}
			}
			volume, err := v.create(ctx, r.Tx, r.Actor, teamID, in.Body)
			return v.reply(ctx, r.Tx, r.Actor, volume, err)
		})

	api.Register(a, op(http.MethodGet, "/v1/volumes/{volume_id}", "get_volume"), readScope,
		func(ctx context.Context, r *api.Request, in *VolumePath) (*api.Body[VolumeOut], error) {
			volume, err := v.Get(ctx, r.Tx, r.Actor, in.VolumeID, false)
			return v.reply(ctx, r.Tx, r.Actor, volume, err)
		})

	api.Register(a, op(http.MethodPatch, "/v1/volumes/{volume_id}", "update_volume"), writeScope,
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
			return v.reply(ctx, r.Tx, r.Actor, volume, err)
		})

	api.Register(a, op(http.MethodPost, "/v1/volumes/{volume_id}/recreate", "recreate_volume"), writeScope,
		func(ctx context.Context, r *api.Request, in *VolumePath) (*api.Body[VolumeOut], error) {
			volume, err := v.Get(ctx, r.Tx, r.Actor, in.VolumeID, true)
			if err != nil {
				return nil, err
			}
			volume, err = v.recreate(ctx, r.Tx, r.Actor, volume)
			return v.reply(ctx, r.Tx, r.Actor, volume, err)
		})

	batch := op(http.MethodPost, "/v1/volumes/batch", "batch_volumes")
	batch.Description = "Delete, archive or restore volumes, each as alone: what one cannot do leaves the others done."
	api.Register(a, batch, maintainScope,
		func(ctx context.Context, r *api.Request, in *struct{ Body VolumeBatch }) (*api.Body[api.BatchResult], error) {
			action := map[string]func(*db.Tx, store.Volume) error{
				"delete": func(tx *db.Tx, volume store.Volume) error { return v.delete(ctx, tx, r.Actor, volume) },
				"archive": func(tx *db.Tx, volume store.Volume) error {
					_, err := v.archiveAs(ctx, tx, r.Actor, volume)
					return err
				},
				"restore": func(tx *db.Tx, volume store.Volume) error {
					_, err := v.restore(ctx, tx, r.Actor, volume, in.Body.WorkerID)
					return err
				},
			}[in.Body.Action]
			q := store.New(r.Tx)
			capacity := in.Body.Action == "restore"
			if capacity {
				// Savepoints retain locks. Take all teams first, then admit in worker order.
				teams, err := q.BatchTeams(ctx, in.Body.IDs)
				if err != nil {
					return nil, err
				}
				if _, err := team.LockAll(ctx, r.Tx, teams...); err != nil {
					return nil, err
				}
			}
			ids, err := q.BatchOrder(ctx, store.BatchOrderParams{Ids: in.Body.IDs, Capacity: capacity})
			if err != nil {
				return nil, err
			}
			ids = append(ids, slices.DeleteFunc(slices.Clone(in.Body.IDs), func(id string) bool { return slices.Contains(ids, id) })...)
			result, err := api.Batch(ctx, r.Tx, ids, func(id string) string { return id },
				func(tx *db.Tx, id string) error {
					volume, err := v.maintain(ctx, tx, r.Actor, id)
					if err != nil {
						return err
					}
					return action(tx, volume)
				})
			return api.Reply(result), err
		})

	api.Register(a, op(http.MethodDelete, "/v1/volumes/{volume_id}", "delete_volume"), maintainScope,
		func(ctx context.Context, r *api.Request, in *VolumePath) (*struct{}, error) {
			volume, err := v.maintain(ctx, r.Tx, r.Actor, in.VolumeID)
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
		Actions:    []string{"volume.create", "volume.update", "volume.recreate", "volume.delete", "volume.forget", "volume.share", "volume.unshare", "volume.clone", "volume.archive", "volume.restore", "volume.archive_cancel"},
		Events:     []string{"volume.lost", "volume.unshared", "volume.archived"},
		Settings:   []settings.Entry{ArchiveSection},
		Public: module.Tells(func(context.Context, db.DBTX) (Public, error) {
			return Public{Archives: v.d.Objects.Configured()}, nil
		}),
		Jobs: []jobs.Kind{
			{Name: idleArchive, Every: time.Hour, Run: v.archiveIdle},
			{Name: dropArchive, Run: v.dropped},
			{Name: gcArchive, Every: 6 * time.Hour, Priority: jobs.PriorityLow, Run: v.gcArchives},
		},
		Notices: v.notices(),
		Routes:  v.routes,
		Permissions: []authz.Permission{
			{Name: Read, Description: "See the volumes of every team."},
			{Name: Maintain, Description: "Archive, restore and delete the volumes of every team without cloning, sharing or resizing them."},
			{Name: Manage, Description: "Create, change and delete the volumes of every team."},
		},
		Grants: map[string][]string{
			"admin": {Read, Maintain, Manage}, "operator": {Read, Maintain}, "monitor": {Read}, "auditor": {Read},
		},
		Constraints: map[string]*apierr.Error{
			"uq_volume_mounts_once": apierr.Conflict("volume_attached",
				"the volume is mounted by another workspace, and only shared volumes are mounted by several"),
			"pk_volume_mounts": apierr.Conflict("mount_path_taken",
				"another volume of the workspace is mounted at that path"),
			"uq_volumes_worker_external_claim": apierr.Conflict("volume_external_claim_taken",
				"that external claim is already adopted on this worker"),
		},
		Reconcilers: []*reconcile.Reconciler{v.Reconciler},
		Usage:       usage,
		Billable:    billable,
		Release:     v.release,
	}
}
