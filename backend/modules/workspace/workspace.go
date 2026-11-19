// Package workspace owns workspaces: what runs, for whom, with which resources,
// and who may reach it.
package workspace

import (
	"github.com/prometheus/client_golang/prometheus"

	"cmp"
	"context"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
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
	storagestore "github.com/idekube-project/idekube-platform/backend/modules/storage/store"
	"github.com/idekube-project/idekube-platform/backend/modules/team"
	"github.com/idekube-project/idekube-platform/backend/modules/template"
	workers "github.com/idekube-project/idekube-platform/backend/modules/worker"
	"github.com/idekube-project/idekube-platform/backend/modules/workspace/store"
	"github.com/idekube-project/idekube-platform/backend/worker"
)

const (
	Read      = "workspace:read"
	Manage    = "workspace:manage"
	table     = "workspaces"
	ticketTTL = 60 * time.Second
	// What the platform's pages call a workspace's sidecar with.
	tokenTTL = 15 * time.Minute
)

var override = team.Override{Read: Read, Manage: Manage}

type Settings struct {
	IdleTimeoutS  int32 `json:"idle_timeout_s" doc:"Default idle timeout of new workspaces; 0 never stops them."`
	ActivityBytes int64 `json:"activity_bytes" minimum:"0" doc:"Bytes a workspace must exchange through its gateway within half a minute to count as in use. Keep-alives of a browser tab nobody looks at stay below it."`
}

var Section = settings.New("workspaces", "Workspaces", func() Settings {
	return Settings{IdleTimeoutS: 3600, ActivityBytes: 8192}
})

// unreachableAfter is how long a worker may stay silent before what should
// run on it is no longer taken to be running.
const unreachableAfter = 5 * time.Minute

func SessionAudience(id string) string { return "ws:" + id }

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
	// What the gateways were told.
	authorizations *prometheus.CounterVec
}

func New(d *module.Deps, teams *team.Teams, volumes *storage.Volumes, fleet *workers.Workers) *Workspaces {
	w := &Workspaces{d: d, teams: teams, volumes: volumes, workers: fleet,
		authorizations: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "idekube_workspace_authorizations_total",
			Help: "Requests to workspaces the control plane decided about, for the gateways",
		}, []string{"result"}),
	}
	d.Metrics.MustRegister(w.authorizations)
	w.Reconciler = &reconcile.Reconciler{
		Table: table, Kind: "workspace", Handle: w.handle, Finalize: w.finalize, Held: fleet.Registry.Held,
		Changed: w.changed,
	}
	fleet.Registry.OnAttach(func() { _ = w.Reconciler.Wake(context.Background()) })
	fleet.OnChanged(func(ctx context.Context, worker uuid.UUID, changed *workerv1.Changed) error {
		if err := reconcile.Nudge(ctx, d.Pool, table, worker, changed.Workspaces); err != nil {
			return err
		}
		return w.Reconciler.Wake(ctx)
	})
	fleet.OnForget(func(ctx context.Context, tx *db.Tx, worker uuid.UUID) error {
		return store.New(tx).ForgetWorkspaces(ctx, worker)
	})
	fleet.Authorize, fleet.Active, fleet.Sidecar, fleet.Blob = w.authorize, w.observed, w.sidecar, w.blob
	d.Plugins.OnToggle(w.toggled)
	return w
}

// need is what a workspace asks of the worker it runs on.
func need(spec template.Spec, w store.Workspace, volumeClass string) workers.Need {
	return workers.Need{
		CPUm: int64(w.CPUm), Accelerator: w.Accelerator, Devices: int64(w.GPU), Runtime: spec.Runtime,
		Networks: spec.Networks, VolumeClass: volumeClass,
	}
}

// Workspace is a row with the names of its creator and team.
type Workspace = store.GetWorkspaceRow

// get returns a workspace the actor may see; to change or open it, pass
// write, which locks its team and refuses a workspace under deletion.
func (s *Workspaces) get(ctx context.Context, tx *db.Tx, actor *authz.Principal, id string, write bool) (Workspace, error) {
	q := store.New(tx)
	ws, err := q.GetWorkspace(ctx, id)
	notFound := apierr.NotFound("not_found", "workspace not found")
	if db.IsNotFound(err) {
		return ws, notFound
	}
	if err != nil {
		return ws, err
	}
	err = team.Authorize(ctx, tx, actor, ws.Workspace.TeamID, ws.Workspace.CreatedBy, write, override)
	if apierr.IsNotFound(err) {
		return ws, notFound
	}
	if err != nil || !write {
		return ws, err
	}
	if _, err := s.teams.Lock(ctx, tx, ws.Workspace.TeamID); err != nil {
		return ws, err
	}
	if ws, err = q.GetWorkspace(ctx, id); err != nil {
		return ws, err
	}
	if ws.Workspace.DeletedAt != nil {
		return ws, notFound
	}
	return ws, nil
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
	if _, err := s.teams.Lock(ctx, tx, teamID); err != nil {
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
	if err := s.admitted(ctx, tx, actor, &w, spec, asked); err != nil {
		return Workspace{}, err
	}
	if start {
		now := time.Now()
		w.Desired, w.StartedAt, w.AccessToken = "running", &now, security.Token(32)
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
	// A workspace runs where the volumes it mounts are.
	attached := make([]storagestore.Volume, 0, len(in.Volumes))
	for _, attachment := range in.Volumes {
		volume, err := s.volumes.Get(ctx, tx, actor, attachment.VolumeID, true)
		if err != nil {
			return Workspace{}, err
		}
		if len(attached) > 0 && volume.WorkerID != attached[0].WorkerID {
			return Workspace{}, apierr.New(http.StatusUnprocessableEntity, "volumes_apart",
				"the volumes are on different workers; a workspace can only mount volumes of its own worker")
		}
		attached = append(attached, volume)
	}
	needs := need(spec, w, in.VolumeClass)
	var on worker.Config
	switch {
	case len(attached) > 0 && in.WorkerID.Valid && in.WorkerID.Value != attached[0].WorkerID:
		return Workspace{}, apierr.New(http.StatusUnprocessableEntity, "volumes_apart",
			"the volumes are on another worker; a workspace can only mount volumes of its own worker")
	case len(attached) > 0:
		w.WorkerID = attached[0].WorkerID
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
		WorkerID: w.WorkerID, AccessToken: w.AccessToken, SidecarImage: w.SidecarImage,
	}); err != nil {
		return Workspace{}, err
	}
	if storageMB > 0 {
		if _, err := s.volumes.Insert(ctx, tx, storage.NewVolume{
			Team: teamID, Creator: &actor.ID, Name: text.Clip(in.Name+" home", 128), SizeMB: storageMB,
			Class: in.VolumeClass, WorkspaceID: &w.ID, MountPath: spec.Home, AutoDelete: true, Worker: w.WorkerID,
		}); err != nil {
			return Workspace{}, err
		}
	}
	for i, volume := range attached {
		if _, err := mount(ctx, tx, w, volume, in.Volumes[i].MountPath); err != nil {
			return Workspace{}, err
		}
	}
	created, err := store.New(tx).GetWorkspace(ctx, w.ID)
	if err != nil {
		return Workspace{}, err
	}
	if err := s.created(ctx, tx, created.Workspace, asked); err != nil {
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
	w.AccessToken, w.SidecarImage = security.Token(32), workers.SidecarImage(on.Sidecar.Image)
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

// mount attaches a volume of the workspace's team at path.
func mount(ctx context.Context, tx *db.Tx, w store.Workspace, volume storagestore.Volume, path string) (storagestore.Volume, error) {
	if volume.TeamID != w.TeamID {
		return volume, apierr.NotFound("not_found", "volume not found")
	}
	if volume.WorkspaceID != nil && *volume.WorkspaceID != w.ID {
		return volume, apierr.Conflict("volume_attached", "the volume is attached to another workspace")
	}
	if volume.WorkerID != w.WorkerID {
		return volume, apierr.New(http.StatusUnprocessableEntity, "volume_elsewhere",
			"the volume is on another worker than the workspace")
	}
	taken, err := storagestore.New(tx).MountPathTaken(ctx, storagestore.MountPathTakenParams{
		WorkspaceID: &w.ID, MountPath: path, ID: volume.ID,
	})
	if err != nil {
		return volume, err
	}
	if taken {
		return volume, apierr.Conflict("mount_path_taken", "'%s' is already used by another volume", path)
	}
	volume.WorkspaceID, volume.MountPath = &w.ID, path
	return storage.Save(ctx, tx, volume)
}

func (s *Workspaces) attach(ctx context.Context, tx *db.Tx, actor *authz.Principal, ws Workspace,
	volume storagestore.Volume, path string,
) (storagestore.Volume, error) {
	w := &ws.Workspace
	volume, err := mount(ctx, tx, *w, volume, path)
	if err != nil {
		return volume, err
	}
	if err := s.converge(ctx, tx, w); err != nil {
		return volume, err
	}
	return volume, s.d.Audit.Record(ctx, tx, actor, "workspace.attach", w.ID, audit.Detail{"volume": volume.ID, "path": path})
}

func (s *Workspaces) detach(ctx context.Context, tx *db.Tx, actor *authz.Principal, ws Workspace, volume storagestore.Volume) error {
	w := &ws.Workspace
	if volume.WorkspaceID == nil || *volume.WorkspaceID != w.ID {
		return apierr.NotFound("not_found", "the volume is not attached to this workspace")
	}
	volume.WorkspaceID, volume.MountPath, volume.AutoDelete = nil, "", false
	if _, err := storage.Save(ctx, tx, volume); err != nil {
		return err
	}
	if err := s.converge(ctx, tx, w); err != nil {
		return err
	}
	return s.d.Audit.Record(ctx, tx, actor, "workspace.detach", w.ID, audit.Detail{"volume": volume.ID})
}

// openURL signs the actor into a workspace: the URL carries a short-lived
// ticket which the ingress auth endpoint trades for a session cookie.
func (s *Workspaces) openURL(actor *authz.Principal, ws Workspace, path string) (string, error) {
	w := ws.Workspace
	base := URL(w.ID, ws.Worker)
	if base == nil {
		return "", apierr.BadRequest("workspace_domain_unset", "the workspace's worker serves no domain")
	}
	if !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") {
		path = "/"
	}
	target, err := url.Parse(path)
	if err != nil {
		target = &url.URL{Path: "/"}
	}
	var query []string
	if target.RawQuery != "" {
		for pair := range strings.SplitSeq(target.RawQuery, "&") {
			key, value, _ := strings.Cut(pair, "=")
			key, _ = url.QueryUnescape(key)
			value, _ = url.QueryUnescape(value)
			query = append(query, url.QueryEscape(key)+"="+url.QueryEscape(value))
		}
	}
	ticket := s.d.Signer.Encode(SessionAudience(w.ID), actor.ID.String(), ticketTTL)
	query = append(query, worker.TicketParam+"="+url.QueryEscape(ticket))
	served, _ := url.Parse(*base)
	return served.Scheme + "://" + served.Host + target.EscapedPath() + "?" + strings.Join(query, "&"), nil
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
	mounts, err := storagestore.New(s.d.Pool).ListMounts(ctx, &w.ID)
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
	}
	if w.GPU > 0 {
		out.Accelerator = &workerv1.Accelerator{Class: w.Accelerator, Count: uint32(w.GPU)}
	}
	for _, endpoint := range spec.Endpoints {
		if endpoint.Public {
			out.PublicPaths = append(out.PublicPaths, endpoint.Path)
		}
	}
	for _, volume := range mounts {
		out.Mounts = append(out.Mounts, &workerv1.Mount{VolumeId: volume.ID, Path: volume.MountPath})
	}
	return out, s.contributed(ctx, s.d.Pool, ws, out)
}

var running = map[workerv1.Phase]reconcile.Outcome{
	workerv1.Phase_PHASE_READY:   {Phase: "running", Requeue: 60 * time.Second},
	workerv1.Phase_PHASE_PENDING: {Phase: "starting", Requeue: 2 * time.Second},
	workerv1.Phase_PHASE_FAILED:  {Phase: "failed", Requeue: 15 * time.Second},
}

func (s *Workspaces) handle(ctx context.Context, claimed reconcile.Claimed) (reconcile.Outcome, error) {
	ws, err := store.New(s.d.Pool).GetWorkspace(ctx, claimed.ID)
	if err != nil {
		return reconcile.Outcome{}, err
	}
	driver, err := s.workers.Registry.Get(ws.Workspace.WorkerID)
	if err != nil {
		return reconcile.Outcome{}, err
	}
	if ws.Workspace.DeletedAt != nil {
		seen, err := driver.DeleteWorkspace(ctx, ws.Workspace.ID)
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
	seen, err := driver.ApplyWorkspace(ctx, spec)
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
	attached, err := storagestore.New(tx).ListAttached(ctx, &id)
	if err != nil {
		return err
	}
	for _, volume := range attached {
		if volume.AutoDelete {
			err = s.volumes.MarkDeleted(ctx, tx, volume.ID)
		} else {
			volume.WorkspaceID, volume.MountPath = nil, ""
			_, err = storage.Save(ctx, tx, volume)
		}
		if err != nil {
			return err
		}
	}
	return store.New(tx).DeleteWorkspace(ctx, id)
}

func (s *Workspaces) Module() *module.Module {
	return &module.Module{
		Name:     "workspace",
		Actions:  []string{"workspace.create", "workspace.update", "workspace.start", "workspace.stop", "workspace.delete", "workspace.attach", "workspace.detach", "workspace.variable_set", "workspace.variable_delete", "user.variable_set", "user.variable_delete"},
		Events:   []string{"workspace.running", "workspace.failed"},
		Routes:   s.routes,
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
			{Name: "workspace.sweep_idle", Every: time.Minute, Run: s.SweepIdle},
			{Name: "workspace.mark_volumes_used", Every: 5 * time.Minute, Run: s.markVolumesUsed},
			{Name: "workspace.mark_unreachable", Every: time.Minute, Run: s.markUnreachable},
		},
		Usage:    usage,
		Billable: billable,
		Release:  s.release,
		Suspend:  s.suspend,
	}
}
