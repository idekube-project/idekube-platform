// Package workspace owns workspaces: what runs, for whom, with which resources,
// and who may reach it.
package workspace

import (
	"cmp"
	"context"
	"embed"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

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
	"github.com/idekube-project/idekube-platform/backend/modules/storage"
	"github.com/idekube-project/idekube-platform/backend/modules/team"
	"github.com/idekube-project/idekube-platform/backend/modules/template"
	workers "github.com/idekube-project/idekube-platform/backend/modules/worker"
	"github.com/idekube-project/idekube-platform/backend/modules/workspace/store"
	"github.com/idekube-project/idekube-platform/backend/worker"
)

//go:embed migrations/*.sql
var migrations embed.FS

const (
	Read   = "workspace:read"
	Manage = "workspace:manage"
	table  = "workspaces"
)

var override = team.Override{Read: Read, Manage: Manage}

type Settings struct {
	IdleTimeoutS int32 `json:"idle_timeout_s" unit:"seconds" doc:"Default idle timeout of new workspaces; 0 never stops them."`
}

var Section = settings.New("workspaces", "Workspaces", func() Settings {
	return Settings{IdleTimeoutS: 3600}
})

// unreachableAfter is how long a worker may stay silent before what should
// run on it is no longer taken to be running.
const unreachableAfter = 5 * time.Minute

// host is where a workspace is served: under the domain of its worker, or
// nowhere when the worker serves none.
func host(id string, on store.Worker) string {
	if on.Domain == "" {
		return ""
	}
	return id + "." + on.Domain
}

// URL is where a workspace is served; nil when its worker serves no domain.
func URL(id string, on store.Worker) *string {
	if name := host(id, on); name != "" {
		served := fmt.Sprintf("%s://%s/", on.Scheme, name)
		return &served
	}
	return nil
}

type Workspaces struct {
	d          *module.Deps
	teams      *team.Teams
	volumes    *storage.Volumes
	workers    *workers.Workers
	Reconciler *reconcile.Reconciler
	// What plugins add to workspaces.
	contributions []Contribution
	mu            sync.Mutex
	// The revisions of each worker's running workspaces as last read.
	read map[uuid.UUID]revisionsRead
}

func New(d *module.Deps, teams *team.Teams, volumes *storage.Volumes, fleet *workers.Workers) *Workspaces {
	w := &Workspaces{d: d, teams: teams, volumes: volumes, workers: fleet, read: map[uuid.UUID]revisionsRead{}}
	w.Reconciler = &reconcile.Reconciler{
		Table: table, Kind: "workspace", Handle: w.handle, Finalize: w.finalize, Held: fleet.Registry.Held,
		Changed: w.changed,
	}
	fleet.Registry.OnAttach(func() { _ = w.Reconciler.Wake(context.Background()) })
	fleet.Resource(workers.Resource{
		Kind: worker.Workspace,
		Nudge: func(ctx context.Context, q db.DBTX, on uuid.UUID, ids []string) error {
			if err := reconcile.Nudge(ctx, q, table, on, ids); err != nil {
				return err
			}
			return w.Reconciler.Wake(ctx)
		},
		Diff: w.diff,
		Forget: func(ctx context.Context, tx *db.Tx, on uuid.UUID) error {
			return store.New(tx).ForgetWorkspaces(ctx, on)
		},
		Load: w.loads,
	})
	workers.Serve(fleet, w.sidecar)
	workers.Serve(fleet, w.blob)
	fleet.Tell(w.revisions)
	d.Plugins.OnToggle(w.toggled)
	return w
}

// need is what a workspace asks of the worker it runs on.
func need(spec template.Spec, w store.Workspace, volumeClass string) workers.Need {
	return workers.Need{
		CPUm: int64(w.CPUm), MemoryMB: int64(w.MemoryMB), Accelerator: w.Accelerator, Devices: int64(w.GPU), Runtime: spec.Runtime,
		Networks: spec.Networks, VolumeClass: volumeClass,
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

// Workspace is a row with the names of its creator and team.
type Workspace = store.GetWorkspaceRow

// get returns a workspace the actor may see; to change or open it, pass
// write, which locks its team and refuses a workspace under deletion.
func (s *Workspaces) get(ctx context.Context, tx *db.Tx, actor *authz.Principal, id string, write bool) (Workspace, error) {
	return team.Fetch(ctx, tx, s.teams, actor, write, override, "workspace",
		func() (Workspace, error) { return store.New(tx).GetWorkspace(ctx, id) },
		func(ws Workspace) team.Held {
			return team.Held{Team: ws.Workspace.TeamID, Creator: ws.Workspace.CreatedBy, Deleted: ws.Workspace.DeletedAt != nil}
		})
}

// holdings is what a running workspace counts against its team's quota.
func holdings(w store.Workspace) map[string]int64 {
	held := map[string]int64{"cpu_m": int64(w.CPUm), "memory_mb": int64(w.MemoryMB), "gpu": int64(w.GPU)}
	if w.GPU > 0 {
		held[team.Devices(w.Accelerator)] = int64(w.GPU)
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
// class the template offers, or none without devices.
func equip(spec template.Spec, w *store.Workspace) error {
	if w.ShmMB > w.MemoryMB {
		return apierr.Invalid("shared memory is part of the memory limit and cannot exceed it")
	}
	if w.GPU == 0 {
		w.Accelerator = ""
		return nil
	}
	offered := spec.Resources.Accelerators
	if len(offered) == 0 {
		return apierr.Invalid("the template offers no accelerators")
	}
	w.Accelerator = cmp.Or(w.Accelerator, spec.Resources.Accelerator)
	if !slices.Contains(offered, w.Accelerator) {
		return apierr.Invalid("the template offers the accelerator classes %s, not %s",
			strings.Join(offered, ", "), w.Accelerator)
	}
	return nil
}

// admit checks that a team may hold delta more, and pay for it when compute starts.
func (s *Workspaces) admit(ctx context.Context, tx *db.Tx, teamID uuid.UUID, compute bool, delta ...team.Delta) error {
	locked, err := s.teams.Lock(ctx, tx, teamID)
	if err != nil {
		return err
	}
	return s.teams.Admit(ctx, tx, locked, compute, delta...)
}

func save(ctx context.Context, tx *db.Tx, w store.Workspace) error {
	return store.New(tx).UpdateWorkspace(ctx, store.UpdateWorkspaceParams{
		ID: w.ID, Name: w.Name, Description: w.Description, TemplateID: w.TemplateID,
		TemplateRevision: w.TemplateRevision, Spec: w.Spec, CPUm: w.CPUm, MemoryMB: w.MemoryMB, GPU: w.GPU,
		Accelerator: w.Accelerator, ShmMB: w.ShmMB, Desired: w.Desired, IdleTimeoutS: w.IdleTimeoutS,
		StartedAt: w.StartedAt, LastActiveAt: w.LastActiveAt, DeletedAt: w.DeletedAt, Phase: w.Phase,
		StatusMessage: w.StatusMessage, AccessToken: w.AccessToken, SidecarImage: w.SidecarImage,
		SidecarToken: w.SidecarToken,
	})
}

// converge saves the workspace and records that it must be driven to its
// desired state again.
func (s *Workspaces) converge(ctx context.Context, tx *db.Tx, w *store.Workspace) error {
	switch {
	case w.DeletedAt != nil:
		w.Phase = "deleting"
	case w.Desired == "running":
		w.Phase = "starting"
	case w.Phase != "stopped":
		w.Phase = "stopping"
	}
	if err := save(ctx, tx, *w); err != nil {
		return err
	}
	return reconcile.Request(ctx, tx, table, w.ID, s.d.Bus.PublishAfter(reconcile.Topic))
}

func (s *Workspaces) create(ctx context.Context, tx *db.Tx, actor *authz.Principal, teamID uuid.UUID, in WorkspaceCreate) (Workspace, error) {
	if err := team.MayCreate(ctx, tx, actor, teamID, Manage); err != nil {
		return Workspace{}, err
	}
	locked, err := s.teams.Lock(ctx, tx, teamID)
	if err != nil {
		return Workspace{}, err
	}
	start := in.Start == nil || *in.Start
	published, err := template.Usable(ctx, tx, actor, in.TemplateID)
	if err != nil {
		return Workspace{}, err
	}
	spec := published.Spec
	defaults := spec.Resources
	w := store.Workspace{
		ID: security.ShortID(), TeamID: teamID, CreatedBy: &actor.ID, Name: in.Name, Description: in.Description,
		TemplateID: &in.TemplateID, TemplateRevision: &published.Number, Spec: published.Document,
		CPUm: int32(cmpOr(in.CPUm, defaults.CPUm)), MemoryMB: int32(cmpOr(in.MemoryMB, defaults.MemoryMB)),
		GPU: int32(defaults.GPU), Accelerator: in.Accelerator, Desired: "stopped",
		IdleTimeoutS: Section.Of(s.d.Settings).IdleTimeoutS, Phase: "pending",
	}
	w.ShmMB = int32(min(defaults.ShmMB, int64(w.MemoryMB)))
	if in.ShmMB != nil {
		w.ShmMB = int32(*in.ShmMB)
	}
	if in.GPU != nil {
		w.GPU = int32(*in.GPU)
	}
	if err := equip(spec, &w); err != nil {
		return Workspace{}, err
	}
	if in.IdleTimeoutS != nil {
		w.IdleTimeoutS = int32(*in.IdleTimeoutS)
	}
	asked, err := in.asked()
	if err != nil {
		return Workspace{}, err
	}
	admission := &Admission{
		Seen: Seen{ID: w.ID, Team: w.TeamID, Creator: w.CreatedBy, Template: w.TemplateID, Spec: w.Spec,
			CreatorsOwn: locked.PersonalUserID != nil && *locked.PersonalUserID == actor.ID},
		Actor: actor, CPUm: w.CPUm, MemoryMB: w.MemoryMB,
	}
	if err := s.admitted(ctx, tx, admission, asked); err != nil {
		return Workspace{}, err
	}
	w.CPUm, w.MemoryMB = admission.CPUm, admission.MemoryMB
	if start {
		now := time.Now()
		w.Desired, w.StartedAt, w.AccessToken, w.SidecarToken = "running", &now, security.Token(32), security.Token(32)
	}
	storageMB := int64(0)
	if spec.Home != "" {
		storageMB = cmpOr(in.StorageMB, defaults.StorageMB)
	}
	quota := []team.Delta{{Dimension: "workspaces", N: 1}, {Dimension: "storage_mb", N: storageMB}}
	if start {
		quota = append(quota, difference(nil, holdings(w))...)
	}
	if err := s.admit(ctx, tx, teamID, start, quota...); err != nil {
		return Workspace{}, err
	}
	// A workspace runs where the volumes it mounts are; those on no worker
	// yet go where it does, which must offer their classes.
	var bound *uuid.UUID
	var pending []string
	for _, m := range in.Volumes {
		volume, err := s.volumes.Get(ctx, tx, actor, m.VolumeID, true)
		if err != nil {
			return Workspace{}, err
		}
		switch {
		case volume.WorkerID == nil:
			pending = append(pending, volume.Class)
		case bound != nil && *bound != *volume.WorkerID:
			return Workspace{}, apierr.New(http.StatusUnprocessableEntity, "volumes_apart",
				"the volumes are on different workers; a workspace can only mount volumes of its own worker")
		default:
			bound = volume.WorkerID
		}
	}
	needs := together(need(spec, w, in.VolumeClass), in.Group)
	needs.VolumeClasses = pending
	var on worker.Config
	switch {
	case bound != nil && in.WorkerID.Valid && in.WorkerID.Value != *bound:
		return Workspace{}, apierr.New(http.StatusUnprocessableEntity, "volumes_apart",
			"the volumes are on another worker; a workspace can only mount volumes of its own worker")
	case bound != nil:
		w.WorkerID = *bound
		on, err = s.workers.Offers(ctx, tx, w.WorkerID, needs)
	case in.WorkerID.Valid:
		w.WorkerID = in.WorkerID.Value
		on, err = s.workers.Pick(ctx, tx, w.WorkerID, needs)
	default:
		w.WorkerID, on, err = s.workers.Place(ctx, tx, needs)
	}
	if err != nil {
		return Workspace{}, err
	}
	if start {
		w.SidecarImage = workers.SidecarImage(on.Sidecar.Image)
	}
	if err := store.New(tx).CreateWorkspace(ctx, store.CreateWorkspaceParams{
		ID: w.ID, TeamID: w.TeamID, CreatedBy: w.CreatedBy, Name: w.Name, Description: w.Description, TemplateID: w.TemplateID,
		TemplateRevision: w.TemplateRevision, Spec: w.Spec, CPUm: w.CPUm, MemoryMB: w.MemoryMB, GPU: w.GPU,
		Accelerator: w.Accelerator, ShmMB: w.ShmMB, Desired: w.Desired, IdleTimeoutS: w.IdleTimeoutS, StartedAt: w.StartedAt,
		WorkerID: w.WorkerID, AccessToken: w.AccessToken, SidecarImage: w.SidecarImage, SidecarToken: w.SidecarToken,
	}); err != nil {
		return Workspace{}, err
	}
	if storageMB > 0 {
		if _, err := s.volumes.Insert(ctx, tx, storage.NewVolume{
			Team: teamID, Creator: &actor.ID, Name: text.Clip(in.Name+" home", 128), SizeMB: storageMB,
			Class: in.VolumeClass, MountedBy: w.ID, MountPath: spec.Home, AutoDelete: true, Worker: w.WorkerID,
		}); err != nil {
			return Workspace{}, err
		}
	}
	if len(in.Volumes) > 0 {
		home, err := storage.Mounts(ctx, tx, w.ID)
		if err != nil {
			return Workspace{}, err
		}
		if _, _, err := s.volumes.Remount(ctx, tx, mounter(w), append(home, in.Volumes...)); err != nil {
			return Workspace{}, err
		}
	}
	created, err := store.New(tx).GetWorkspace(ctx, w.ID)
	if err != nil {
		return Workspace{}, err
	}
	if err := s.created(ctx, tx, seen(created), asked); err != nil {
		return Workspace{}, err
	}
	if err := s.converge(ctx, tx, &created.Workspace); err != nil {
		return Workspace{}, err
	}
	detail := audit.Detail{"name": w.Name, "template": in.TemplateID.String()}
	if len(asked) > 0 {
		detail["extensions"] = extensionKeys(asked)
	}
	return created, s.d.Audit.Record(ctx, tx, actor, "workspace.create", w.ID, detail)
}

func cmpOr(value *int64, fallback int64) int64 {
	if value != nil && *value != 0 {
		return *value
	}
	return fallback
}

func (s *Workspaces) update(ctx context.Context, tx *db.Tx, actor *authz.Principal, ws Workspace, in WorkspaceUpdate) (Workspace, error) {
	w := &ws.Workspace
	before, shm := holdings(*w), w.ShmMB
	switch {
	case in.TemplateID != nil:
		published, err := template.Usable(ctx, tx, actor, *in.TemplateID)
		if err != nil {
			return ws, err
		}
		w.Spec, w.TemplateID, w.TemplateRevision = published.Document, in.TemplateID, &published.Number
	case w.Desired == "stopped":
		// Checked against what it will run at its next start.
		if err := refresh(ctx, tx, w); err != nil {
			return ws, err
		}
	}
	if in.Name != nil {
		w.Name = *in.Name
	}
	if in.Description != nil {
		w.Description = *in.Description
	}
	if in.CPUm != nil {
		w.CPUm = int32(*in.CPUm)
	}
	if in.MemoryMB != nil {
		w.MemoryMB = int32(*in.MemoryMB)
	}
	if in.GPU != nil {
		w.GPU = int32(*in.GPU)
	}
	if in.Accelerator != nil {
		w.Accelerator = *in.Accelerator
	}
	if in.ShmMB != nil {
		w.ShmMB = int32(*in.ShmMB)
	}
	if in.IdleTimeoutS != nil {
		w.IdleTimeoutS = int32(*in.IdleTimeoutS)
	}
	spec, err := template.Decode(w.Spec)
	if err != nil {
		return ws, err
	}
	if err := equip(spec, w); err != nil {
		return ws, err
	}
	if _, err := s.workers.Offers(ctx, tx, w.WorkerID, need(spec, *w, "")); err != nil {
		return ws, err
	}
	after := holdings(*w)
	if w.Desired == "running" {
		delta := difference(before, after)
		grows := slices.ContainsFunc(delta, func(d team.Delta) bool { return d.N > 0 })
		if err := s.admit(ctx, tx, w.TeamID, grows, delta...); err != nil {
			return ws, err
		}
	}
	if !maps.Equal(before, after) || w.ShmMB != shm || in.TemplateID != nil {
		err = s.converge(ctx, tx, w)
	} else {
		err = save(ctx, tx, *w)
	}
	if err != nil {
		return ws, err
	}
	return ws, s.d.Audit.Record(ctx, tx, actor, "workspace.update", w.ID,
		audit.Detail{"name": w.Name, "fields": in.fields()})
}

func (s *Workspaces) start(ctx context.Context, tx *db.Tx, actor *authz.Principal, ws Workspace) (Workspace, error) {
	w := &ws.Workspace
	if w.Desired == "running" {
		return ws, nil
	}
	if err := refresh(ctx, tx, w); err != nil {
		return ws, err
	}
	spec, err := template.Decode(w.Spec)
	if err != nil {
		return ws, err
	}
	if err := equip(spec, w); err != nil {
		return ws, err
	}
	on, err := s.workers.Offers(ctx, tx, w.WorkerID, need(spec, *w, ""))
	if err != nil {
		return ws, err
	}
	if err := s.admit(ctx, tx, w.TeamID, true, difference(nil, holdings(*w))...); err != nil {
		return ws, err
	}
	now := time.Now()
	w.Desired, w.StartedAt, w.LastActiveAt = "running", &now, now
	w.AccessToken, w.SidecarToken, w.SidecarImage = security.Token(32), security.Token(32), workers.SidecarImage(on.Sidecar.Image)
	if err := s.converge(ctx, tx, w); err != nil {
		return ws, err
	}
	return ws, s.d.Audit.Record(ctx, tx, actor, "workspace.start", w.ID, audit.Detail{"name": w.Name})
}

// refresh takes what the workspace's template publishes now, if it still
// publishes anything: a workspace picks it up when it starts, or is changed
// while stopped.
func refresh(ctx context.Context, tx *db.Tx, w *store.Workspace) error {
	if w.TemplateID == nil {
		return nil
	}
	published, ok, err := template.Latest(ctx, tx, *w.TemplateID)
	if ok {
		w.Spec, w.TemplateRevision = published.Document, &published.Number
	}
	return err
}

func (s *Workspaces) stop(ctx context.Context, tx *db.Tx, actor *authz.Principal, ws Workspace, reason string) (Workspace, error) {
	w := &ws.Workspace
	if w.Desired == "stopped" {
		return ws, nil
	}
	w.Desired = "stopped"
	if err := s.converge(ctx, tx, w); err != nil {
		return ws, err
	}
	return ws, s.d.Audit.Record(ctx, tx, actor, "workspace.stop", w.ID, audit.Detail{"name": w.Name, "reason": reason})
}

func (s *Workspaces) delete(ctx context.Context, tx *db.Tx, actor *authz.Principal, ws Workspace) error {
	w := &ws.Workspace
	now := time.Now()
	w.DeletedAt = &now
	if err := s.converge(ctx, tx, w); err != nil {
		return err
	}
	return s.d.Audit.Record(ctx, tx, actor, "workspace.delete", w.ID, audit.Detail{"name": w.Name})
}

func mounter(w store.Workspace) storage.Mounter {
	return storage.Mounter{Workspace: w.ID, Team: w.TeamID, Worker: w.WorkerID}
}

// remount has a workspace mount exactly the volumes wanted, of which actor,
// unless the platform, may change those it did not mount yet. A running
// workspace restarts to mount them.
func (s *Workspaces) remount(ctx context.Context, tx *db.Tx, actor *authz.Principal, ws Workspace, want []storage.Mount) (Workspace, error) {
	w := &ws.Workspace
	current, err := storage.Mounts(ctx, tx, w.ID)
	if err != nil {
		return ws, err
	}
	for _, m := range want {
		known := slices.ContainsFunc(current, func(c storage.Mount) bool { return c.VolumeID == m.VolumeID })
		if actor != nil && !known {
			if _, err := s.volumes.Get(ctx, tx, actor, m.VolumeID, true); err != nil {
				return ws, err
			}
		}
	}
	mounted, unmounted, err := s.volumes.Remount(ctx, tx, mounter(*w), want)
	if err != nil || len(mounted)+len(unmounted) == 0 {
		return ws, err
	}
	if err := s.converge(ctx, tx, w); err != nil {
		return ws, err
	}
	for _, m := range mounted {
		detail := audit.Detail{"volume": m.VolumeID, "path": m.MountPath, "read_only": m.ReadOnly}
		if err := s.d.Audit.Record(ctx, tx, actor, "workspace.attach", w.ID, detail); err != nil {
			return ws, err
		}
	}
	for _, m := range unmounted {
		if err := s.d.Audit.Record(ctx, tx, actor, "workspace.detach", w.ID, audit.Detail{"volume": m.VolumeID}); err != nil {
			return ws, err
		}
	}
	return ws, nil
}

func usage(ctx context.Context, tx *db.Tx, teamID uuid.UUID) (map[string]int64, error) {
	q := store.New(tx)
	row, err := q.WorkspaceUsage(ctx, teamID)
	if err != nil {
		return nil, err
	}
	devices, err := q.DeviceUsage(ctx, teamID)
	used := map[string]int64{"workspaces": row.Workspaces, "cpu_m": row.CPUm, "memory_mb": row.MemoryMB, "gpu": 0}
	for _, class := range devices {
		used[team.Devices(class.Accelerator)] = class.Devices
		used["gpu"] += class.Devices
	}
	return used, err
}

// billable is the compute a team is charged for: that of workspaces that run.
func billable(ctx context.Context, tx *db.Tx, teamID uuid.UUID) (map[string]int64, error) {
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

// markVolumesUsed records that the volumes of running workspaces are in use.
func (s *Workspaces) markVolumesUsed(ctx context.Context, _ *jobs.Job) error {
	return db.In(ctx, s.d.Pool, func(tx *db.Tx) error {
		running, err := store.New(tx).RunningWorkspaces(ctx)
		if err != nil {
			return err
		}
		return storage.MarkUsed(ctx, tx, running)
	})
}

// markUnreachable stops taking a workspace to run, and charging for it, once
// its worker has been silent for a while. The worker's agent reports the
// workspace's objects when it is back, which makes it be looked at again.
func (s *Workspaces) markUnreachable(ctx context.Context, _ *jobs.Job) error {
	_, err := store.New(s.d.Pool).MarkUnreachable(ctx, unreachableAfter.Seconds())
	return err
}

// suspend stops what a team runs, e.g. when it ran out of credit.
func (s *Workspaces) suspend(ctx context.Context, tx *db.Tx, teamID uuid.UUID) error {
	ids, err := store.New(tx).ListRunningWorkspaces(ctx, teamID)
	if err != nil {
		return err
	}
	for _, id := range ids {
		ws, err := store.New(tx).GetWorkspace(ctx, id)
		if err != nil {
			return err
		}
		if _, err := s.stop(ctx, tx, nil, ws, "credit"); err != nil {
			return err
		}
	}
	return nil
}

func (s *Workspaces) release(ctx context.Context, tx *db.Tx, teamID uuid.UUID) error {
	ids, err := store.New(tx).ListOwnedWorkspaces(ctx, teamID)
	if err != nil {
		return err
	}
	for _, id := range ids {
		ws, err := store.New(tx).GetWorkspace(ctx, id)
		if err != nil {
			return err
		}
		if err := s.delete(ctx, tx, nil, ws); err != nil {
			return err
		}
	}
	return nil
}

// workerSpec is what the cluster must run for a workspace.
func (s *Workspaces) workerSpec(ctx context.Context, ws Workspace) (*workerv1.WorkspaceSpec, error) {
	w := ws.Workspace
	mounts, err := storage.Mounts(ctx, s.d.Pool, w.ID)
	if err != nil {
		return nil, err
	}
	spec, err := template.Decode(w.Spec)
	if err != nil {
		return nil, err
	}
	// Only what never changes: anything else would restart the workspace when edited.
	env := maps.Clone(spec.Env)
	env["IDEKUBE_WORKSPACE_ID"], env["IDEKUBE_USER"] = w.ID, ws.CreatorName
	out := &workerv1.WorkspaceSpec{
		Id: w.ID, Running: w.Desired == "running", Image: spec.Image, Port: uint32(spec.Port),
		Command: spec.Command, Args: spec.Args, Env: env, SidecarImage: workers.SidecarImage(w.SidecarImage),
		CpuM: uint32(w.CPUm), MemoryMb: uint32(w.MemoryMB), ShmMb: uint32(w.ShmMB),
		Runtime: spec.Runtime, Networks: spec.Networks, HealthPath: spec.Health, Host: host(w.ID, ws.Worker),
		Labels: map[string]string{worker.TeamLabel: w.TeamID.String()}, AccessToken: w.AccessToken,
		SidecarToken: w.SidecarToken,
	}
	if w.GPU > 0 {
		out.Accelerator = &workerv1.Accelerator{Class: w.Accelerator, Count: uint32(w.GPU)}
	}
	for _, endpoint := range spec.Endpoints {
		if endpoint.Public {
			out.PublicPaths = append(out.PublicPaths, endpoint.Path)
		}
	}
	for _, m := range mounts {
		out.Mounts = append(out.Mounts, &workerv1.Mount{VolumeId: m.VolumeID, Path: m.MountPath, ReadOnly: m.ReadOnly})
	}
	return out, s.contributed(ctx, s.d.Pool, ws, out)
}

// diff compares what a worker's cluster holds with its workspaces. One
// being deleted is looked at anyway until it is gone.
func (s *Workspaces) diff(ctx context.Context, q db.DBTX, on uuid.UUID, seen map[string]*workerv1.ObjectStatus,
) (workers.Compared, error) {
	held, err := store.New(q).HeldBy(ctx, on)
	if err != nil {
		return workers.Compared{}, err
	}
	rows := make([]workers.Row, len(held))
	for i, r := range held {
		rows[i] = workers.Row{ID: r.ID, Generation: int64(r.Generation), Phase: r.Phase, Deleted: r.Deleted, Running: r.Desired == "running"}
	}
	return workers.Compare(seen, rows, func(row workers.Row, status *workerv1.ObjectStatus) bool {
		switch {
		case row.Deleted:
			return true
		case row.Running:
			outcome, ok := running[status.GetPhase()]
			return status != nil && status.Generation == uint64(row.Generation) && ok && outcome.Phase == row.Phase
		}
		return status == nil && row.Phase == "stopped"
	}), nil
}

var running = map[workerv1.Phase]reconcile.Outcome{
	// A running workspace is parked: a change in the cluster nudges it, and
	// a link's snapshot catches up with what a link that was down missed.
	workerv1.Phase_PHASE_READY:   {Phase: "running"},
	workerv1.Phase_PHASE_PENDING: {Phase: "starting", Requeue: 2 * time.Second},
	workerv1.Phase_PHASE_FAILED:  {Phase: "failed", Requeue: 15 * time.Second},
}

func (s *Workspaces) handle(ctx context.Context, claimed reconcile.Claimed) (reconcile.Outcome, error) {
	ws, err := store.New(s.d.Pool).GetWorkspace(ctx, claimed.ID)
	if err != nil {
		return reconcile.Outcome{}, err
	}
	driver, err := s.workers.Registry.Get(ws.Workspace.WorkerID, worker.Workspace)
	if err != nil {
		return reconcile.Outcome{}, err
	}
	if ws.Workspace.DeletedAt != nil {
		seen, err := driver.Delete(ctx, worker.Ref(worker.Workspace, ws.Workspace.ID))
		if err != nil {
			return reconcile.Outcome{}, err
		}
		return reconcile.Outcome{Phase: "deleting", Message: seen.Message, Requeue: 2 * time.Second,
			Gone: seen.Phase == workerv1.Phase_PHASE_ABSENT}, nil
	}
	spec, err := s.workerSpec(ctx, ws)
	if err != nil {
		return reconcile.Outcome{}, err
	}
	seen, err := driver.Apply(ctx, &workerv1.Apply{
		Spec: &workerv1.Apply_Workspace{Workspace: spec}, Generation: uint64(claimed.Generation),
	})
	if err != nil {
		return reconcile.Outcome{}, err
	}
	if spec.Running {
		outcome, ok := running[seen.Phase]
		if !ok {
			return reconcile.Outcome{}, fmt.Errorf("unexpected observation %s", seen.Phase)
		}
		outcome.Message = seen.Message
		return outcome, nil
	}
	if seen.Phase == workerv1.Phase_PHASE_STOPPED {
		return reconcile.Outcome{Phase: "stopped"}, nil
	}
	return reconcile.Outcome{Phase: "stopping", Message: seen.Message, Requeue: 2 * time.Second}, nil
}

// changed publishes that a workspace runs, or failed to. Each happens once
// per start, whatever the phase does in between: a crash loop goes from
// failed to starting and back.
func (s *Workspaces) changed(ctx context.Context, tx *db.Tx, id, _, to string) error {
	if to != "running" && to != "failed" {
		return nil
	}
	ws, err := store.New(tx).GetWorkspace(ctx, id)
	if err != nil {
		return err
	}
	w := ws.Workspace
	var started int64
	if w.StartedAt != nil {
		started = w.StartedAt.UnixMicro()
	}
	detail := map[string]any{"name": w.Name, "team": w.TeamID, "message": w.StatusMessage}
	if w.CreatedBy != nil {
		detail["creator"] = *w.CreatedBy
	}
	return s.d.Events.Publish(ctx, tx, events.Event{
		ID: fmt.Sprintf("workspace.%s:%s:%d", to, w.ID, started), Type: "workspace." + to, Target: w.ID, Detail: detail,
	})
}

func (s *Workspaces) finalize(ctx context.Context, tx *db.Tx, id string) error {
	if err := s.volumes.Leave(ctx, tx, id); err != nil {
		return err
	}
	return store.New(tx).DeleteWorkspace(ctx, id)
}

func (s *Workspaces) Module() *module.Module {
	return &module.Module{
		Name:       "workspace",
		Migrations: module.Migrations(migrations),
		Actions:    []string{"workspace.create", "workspace.update", "workspace.start", "workspace.stop", "workspace.delete", "workspace.attach", "workspace.detach"},
		Events:     []string{"workspace.running", "workspace.failed"},
		Routes:     s.routes,
		Public: module.Tells(func(context.Context, db.DBTX) (Public, error) {
			return Public{IdleTimeoutS: Section.Of(s.d.Settings).IdleTimeoutS}, nil
		}),
		Settings: []settings.Entry{Section},
		Permissions: []authz.Permission{
			{Name: Read, Description: "See the workspaces of every team."},
			{Name: Manage, Description: "Create, change, open and delete the workspaces of every team."},
		},
		Grants: map[string][]string{
			"admin": {Read, Manage}, "operator": {Read, Manage}, "monitor": {Read}, "auditor": {Read},
		},
		Reconcilers: []*reconcile.Reconciler{s.Reconciler},
		Jobs: []jobs.Kind{
			{Name: "workspace.mark_volumes_used", Every: 5 * time.Minute, Run: s.markVolumesUsed},
			{Name: "workspace.mark_unreachable", Every: time.Minute, Run: s.markUnreachable},
		},
		Usage:    usage,
		Billable: billable,
		Release:  s.release,
		Suspend:  s.suspend,
	}
}

// Active records when workspaces were last seen in use.
func (s *Workspaces) Active(ctx context.Context, tx *db.Tx, at map[string]time.Time) error {
	q := store.New(tx)
	for id, seen := range at {
		if err := q.RecordActivity(ctx, store.RecordActivityParams{Seen: seen.Unix(), ID: id}); err != nil {
			return err
		}
	}
	return nil
}

// StopIdle stops the workspaces left idle for longer than their timeout,
// and says how many.
func (s *Workspaces) StopIdle(ctx context.Context, tx *db.Tx) (int, error) {
	q := store.New(tx)
	idle, err := q.LockIdle(ctx)
	if err != nil {
		return 0, err
	}
	for _, id := range idle {
		ws, err := q.GetWorkspace(ctx, id)
		if err != nil {
			return 0, err
		}
		if _, err := s.stop(ctx, tx, nil, ws, "idle"); err != nil {
			return 0, err
		}
	}
	return len(idle), nil
}

// OnWorker keeps those of ids that are workspaces of worker.
func (s *Workspaces) OnWorker(ctx context.Context, q db.DBTX, worker uuid.UUID, ids []string) ([]string, error) {
	return store.New(q).OnWorker(ctx, store.OnWorkerParams{Ids: ids, WorkerID: worker})
}

// MayOpen tells whether someone may still open a workspace: whoever may
// change it.
func (s *Workspaces) MayOpen(ctx context.Context, tx *db.Tx, actor *authz.Principal, ws Workspace) error {
	return team.Authorize(ctx, tx, actor, ws.Workspace.TeamID, ws.Workspace.CreatedBy, true, override)
}

// Public is the defaults the workspace form offers.
type Public struct {
	IdleTimeoutS int32 `json:"idle_timeout_s" unit:"seconds"`
}

// loads is what the workspaces of each worker hold, for placement.
func (s *Workspaces) loads(ctx context.Context, q db.DBTX) (map[uuid.UUID]workers.Load, error) {
	q2 := store.New(q)
	rows, err := q2.WorkerLoads(ctx)
	if err != nil {
		return nil, err
	}
	out := map[uuid.UUID]workers.Load{}
	for _, row := range rows {
		out[row.WorkerID] = workers.Load{
			Count: row.Workspaces, Running: row.Running, CPUm: row.CPUm, MemoryMB: row.MemoryMB, Devices: map[string]int64{},
		}
	}
	devices, err := q2.WorkerDevices(ctx)
	for _, row := range devices {
		load := out[row.WorkerID]
		load.Devices[row.Accelerator] = row.Devices
		out[row.WorkerID] = load
	}
	return out, err
}
