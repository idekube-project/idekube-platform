package workspace

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/audit"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/events"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	"github.com/idekube-project/idekube-platform/backend/core/reconcile"
	"github.com/idekube-project/idekube-platform/backend/core/security"
	"github.com/idekube-project/idekube-platform/backend/core/text"
	"github.com/idekube-project/idekube-platform/backend/modules/storage"
	"github.com/idekube-project/idekube-platform/backend/modules/team"
	"github.com/idekube-project/idekube-platform/backend/modules/template"
	workers "github.com/idekube-project/idekube-platform/backend/modules/worker"
	"github.com/idekube-project/idekube-platform/backend/modules/workspace/store"
	"github.com/idekube-project/idekube-platform/backend/worker"
)

func save(ctx context.Context, tx *db.Tx, w store.Workspace) error {
	return store.New(tx).UpdateWorkspace(ctx, store.UpdateWorkspaceParams{
		ID: w.ID, Name: w.Name, Description: w.Description, TemplateID: w.TemplateID,
		TemplateRevision: w.TemplateRevision, Spec: w.Spec, CPUm: w.CPUm, MemoryMB: w.MemoryMB, GPU: w.GPU,
		Accelerator: w.Accelerator, Accelerators: w.Accelerators, ShmMB: w.ShmMB, Desired: w.Desired,
		IdleTimeoutS: w.IdleTimeoutS, StartedAt: w.StartedAt, LastActiveAt: w.LastActiveAt, DeletedAt: w.DeletedAt,
		Phase: w.Phase, StatusMessage: w.StatusMessage, AccessToken: w.AccessToken, SidecarImage: w.SidecarImage,
		SidecarToken: w.SidecarToken, AutoUpgrade: w.AutoUpgrade, RequiredRevision: w.RequiredRevision,
		BandwidthMbps: w.BandwidthMbps, DisconnectedAt: w.DisconnectedAt, SshKeys: w.SshKeys, StopReason: w.StopReason,
	})
}

// converge saves the workspace and bumps generation in a single UPDATE so
// the reconcile_requested trigger makes it due without a second round-trip.
// Lock order is strictly (teams ->) workspaces -> workspace_usage_sessions so
// ConvergeWorkspace always acquires the workspace row lock before closing any
// open usage session.
func (s *Workspaces) converge(ctx context.Context, tx *db.Tx, w *store.Workspace) error {
	from := Phase(w.Phase)
	to := nextConvergePhase(*w)
	w.Phase = string(to)
	w.StatusCode, w.StatusMessage = "", ""
	if to == PhaseStarting {
		w.StartupDiagnostic = ""
	}
	s.protectTokens(w)
	if err := store.New(tx).ConvergeWorkspace(ctx, store.ConvergeWorkspaceParams{
		SealedTokens:      w.SealedTokens,
		StartupDiagnostic: w.StartupDiagnostic,
		ID:                w.ID, Name: w.Name, Description: w.Description, TemplateID: w.TemplateID,
		TemplateRevision: w.TemplateRevision, Spec: w.Spec, CPUm: w.CPUm, MemoryMB: w.MemoryMB, GPU: w.GPU,
		Accelerator: w.Accelerator, Accelerators: w.Accelerators, ShmMB: w.ShmMB, Desired: w.Desired,
		IdleTimeoutS: w.IdleTimeoutS, StartedAt: w.StartedAt, LastActiveAt: w.LastActiveAt, DeletedAt: w.DeletedAt,
		Phase: w.Phase, StatusMessage: w.StatusMessage, AccessToken: w.AccessToken, SidecarImage: w.SidecarImage,
		SidecarToken: w.SidecarToken, AutoUpgrade: w.AutoUpgrade, RequiredRevision: w.RequiredRevision,
		BandwidthMbps: w.BandwidthMbps, DisconnectedAt: w.DisconnectedAt, SshKeys: w.SshKeys, StopReason: w.StopReason,
	}); err != nil {
		return err
	}
	if shouldCloseUsageSession(from, to) {
		if err := closeUsageSession(ctx, tx, w.ID, time.Now(), closeReasonForPhase(to)); err != nil {
			return err
		}
	}
	s.NudgeRevisions(tx)
	if s.d != nil && s.d.Bus != nil {
		tx.OnCommit(s.d.Bus.PublishAfter(reconcile.Topic))
	}
	return nil
}

func (s *Workspaces) create(ctx context.Context, tx *db.Tx, actor *authz.Principal, teamID uuid.UUID, in WorkspaceCreate) (Workspace, error) {
	ws, _, err := s.createWithIdle(ctx, tx, actor, teamID, in)
	return ws, err
}

func (s *Workspaces) createWithIdle(ctx context.Context, tx *db.Tx, actor *authz.Principal, teamID uuid.UUID, in WorkspaceCreate) (Workspace, *IdleOut, error) {
	if err := ValidateName(in.Name); err != nil {
		return Workspace{}, nil, err
	}
	if err := team.MayCreate(ctx, tx, actor, teamID, Manage); err != nil {
		return Workspace{}, nil, err
	}
	locked, err := s.teams.Lock(ctx, tx, teamID)
	if err != nil {
		return Workspace{}, nil, err
	}
	if err := team.MayCreate(ctx, tx, actor, teamID, Manage); err != nil {
		return Workspace{}, nil, err
	}
	var preloadedIdle *IdleOut
	if in.Group == 0 {
		limits, _, err := s.idleChecked(ctx, tx, teamID, in.IdleTimeoutS)
		if err != nil {
			return Workspace{}, nil, err
		}
		preloadedIdle = &limits
	}
	published, err := template.Usable(ctx, tx, actor, in.TemplateID)
	if err != nil {
		return Workspace{}, nil, err
	}
	ws, limits, err := s.made(ctx, tx, actor, &actor.ID, locked, preloadedIdle, in, published)
	return ws, &limits, err
}

func (s *Workspaces) createFrom(ctx context.Context, tx *db.Tx, actor *authz.Principal, teamID uuid.UUID,
	published template.Published, in WorkspaceCreate,
) (Workspace, error) {
	if err := ValidateName(in.Name); err != nil {
		return Workspace{}, err
	}
	if err := team.MayCreate(ctx, tx, actor, teamID, Manage); err != nil {
		return Workspace{}, err
	}
	locked, err := s.teams.Lock(ctx, tx, teamID)
	if err != nil {
		return Workspace{}, err
	}
	if err := team.MayCreate(ctx, tx, actor, teamID, Manage); err != nil {
		return Workspace{}, err
	}
	ws, _, err := s.made(ctx, tx, actor, &actor.ID, locked, nil, in, published)
	return ws, err
}

// CreateLike creates a stopped workspace as another one is, for a plugin
// that adds one to a group of them, e.g. a node to a cluster: of the same
// template revision, whatever its template publishes now or whether it
// still does, with the same resources, on the same worker, mounting the
// same volumes and a home of its own like the other's, and made by whoever
// made the other: who may open one opens all. in names it and says what to
// ask of plugins.
func (s *Workspaces) CreateLike(ctx context.Context, tx *db.Tx, actor *authz.Principal, like string, in WorkspaceCreate) (Workspace, error) {
	if err := ValidateName(in.Name); err != nil {
		return Workspace{}, err
	}
	initial, err := read(ctx, tx, like, false)
	if db.IsNotFound(err) || err == nil && initial.Workspace.DeletedAt != nil {
		return Workspace{}, apierr.NotFound("not_found", "workspace not found")
	}
	if err != nil {
		return Workspace{}, err
	}
	if err := team.MayCreate(ctx, tx, actor, initial.Workspace.TeamID, Manage); err != nil {
		return Workspace{}, err
	}
	// Lock order: teams -> workspace.
	locked, err := s.teams.Lock(ctx, tx, initial.Workspace.TeamID)
	if err != nil {
		if apierr.IsNotFound(err) {
			return Workspace{}, apierr.NotFound("not_found", "workspace not found")
		}
		return Workspace{}, err
	}
	other, err := s.held(ctx, tx, like)
	if err != nil {
		return Workspace{}, err
	}
	o := other.Workspace
	if err := team.MayCreate(ctx, tx, actor, o.TeamID, Manage); err != nil {
		return Workspace{}, err
	}
	spec, err := template.Decode(o.Spec)
	if err != nil {
		return Workspace{}, err
	}
	published := template.Published{Number: *o.TemplateRevision, Document: o.Spec, Spec: spec}
	if o.TemplateID != nil {
		published.Template = *o.TemplateID
	}
	mounts, err := storage.Mounts(ctx, tx, o.ID)
	if err != nil {
		return Workspace{}, err
	}
	home, hasHome, err := storage.HomeOf(ctx, tx, o.ID)
	if err != nil {
		return Workspace{}, err
	}
	if hasHome {
		in.StorageMB, in.VolumeClass = &home.SizeMB, home.Class
		mounts = slices.DeleteFunc(mounts, func(m storage.Mount) bool { return m.VolumeID == home.ID })
	}
	cpu, memory, gpu, shm, idle := int64(o.CPUm), int64(o.MemoryMB), int64(o.GPU), int64(o.ShmMB), int64(o.IdleTimeoutS)
	bandwidth := int64(o.BandwidthMbps)
	devices := DecodeAccelerators(o.Accelerators, o.Accelerator, o.GPU)
	in.BandwidthMbps = &bandwidth
	stopped := false
	in.TemplateID, in.CPUm, in.MemoryMB, in.GPU, in.ShmMB, in.IdleTimeoutS = published.Template, &cpu, &memory, &gpu, &shm, &idle
	in.Accelerator, in.Devices, in.Volumes, in.Start, in.AutoUpgrade = o.Accelerator, &devices, mounts, &stopped, &o.AutoUpgrade
	in.WorkerID = api.Nullable[uuid.UUID]{Value: o.WorkerID, Valid: true}
	in.SSHKeys = decodeSSHKeys(o.SshKeys)
	creator := o.CreatedBy
	if creator == nil {
		// Its maker's account is gone: the workspace is the actor's.
		creator = &actor.ID
	}
	ws, _, err := s.made(ctx, tx, actor, creator, locked, nil, in, published)
	return ws, err
}

// made creates, as actor, a workspace of creator's of the revision given in
// a team the caller locked.
func (s *Workspaces) made(ctx context.Context, tx *db.Tx, actor *authz.Principal, creator *uuid.UUID, locked team.Team,
	preloadedIdle *IdleOut, in WorkspaceCreate, published template.Published,
) (Workspace, IdleOut, error) {
	ctx, span := workspaceTracer.Start(ctx, "workspace.create")
	defer span.End()
	admitStart := time.Now()

	teamID, personal := locked.ID, locked.PersonalUserID
	creatorsOwn := personal != nil && *personal == *creator
	start := in.Start == nil || *in.Start
	_, sshKeys, err := normalizeSSHKeys(in.SSHKeys)
	if err != nil {
		return Workspace{}, IdleOut{}, err
	}
	var endUserSubject, groupSlug string
	if actor != nil {
		endUserSubject = actor.Subject
		groupSlug = actor.Group
	}
	spec := published.Spec
	defaults := spec.Resources
	w := store.Workspace{
		ID: security.ShortID(), TeamID: teamID, CreatedBy: creator, Name: in.Name, Description: in.Description,
		TemplateID: templateOf(published), TemplateRevision: &published.Number, Spec: published.Document,
		CPUm: int32(cmpOr(in.CPUm, defaults.CPUm)), MemoryMB: int32(cmpOr(in.MemoryMB, defaults.MemoryMB)),
		GPU: int32(defaults.GPU), Accelerator: in.Accelerator, Desired: "stopped", Phase: "stopping",
		SshKeys: sshKeys, EndUserSubject: endUserSubject, GroupSlug: groupSlug,
	}
	var idle IdleOut
	if preloadedIdle != nil {
		idle = *preloadedIdle
	} else {
		idle, err = s.idle(ctx, tx, teamID)
		if err != nil {
			return Workspace{}, IdleOut{}, err
		}
	}
	w.IdleTimeoutS = idle.DefaultS
	w.ShmMB = int32(min(defaults.ShmMB, int64(w.MemoryMB)))
	if in.ShmMB != nil {
		w.ShmMB = int32(*in.ShmMB)
	}
	if in.GPU != nil {
		w.GPU = int32(*in.GPU)
	}
	var devices []AcceleratorRequest
	if in.Devices != nil {
		devices = *in.Devices
	} else if w.GPU > 0 {
		devices = []AcceleratorRequest{{Class: cmp.Or(w.Accelerator, defaults.Accelerator), Count: int64(w.GPU)}}
	}
	if err := equip(spec, &w, devices); err != nil {
		return Workspace{}, IdleOut{}, err
	}
	if in.IdleTimeoutS != nil {
		w.IdleTimeoutS = int32(*in.IdleTimeoutS)
	}
	if w.BandwidthMbps, err = s.bandwidth(in.BandwidthMbps); err != nil {
		return Workspace{}, IdleOut{}, err
	}
	asked, err := in.asked()
	if err != nil {
		return Workspace{}, IdleOut{}, err
	}
	admission := &Admission{
		Seen: Seen{ID: w.ID, Team: w.TeamID, Creator: w.CreatedBy, Template: w.TemplateID, Spec: w.Spec,
			CreatorsOwn: creatorsOwn},
		Actor: actor, CPUm: w.CPUm, MemoryMB: w.MemoryMB,
	}
	if err := s.admitted(ctx, tx, admission, asked); err != nil {
		return Workspace{}, IdleOut{}, err
	}
	if admission.CPUm < 100 || admission.MemoryMB < 128 {
		return Workspace{}, IdleOut{}, apierr.Invalid("a workspace needs at least 100 mCPU and 128 MiB")
	}
	w.CPUm, w.MemoryMB = admission.CPUm, admission.MemoryMB
	applyCreateState(&w, start, time.Now(), security.Token(32), security.Token(32))
	storageMB := int64(0)
	if spec.Home != "" {
		storageMB = cmpOr(in.StorageMB, defaults.StorageMB)
	}
	quota := []team.Delta{{Dimension: "workspaces", N: 1}, {Dimension: "storage_mb", N: storageMB}}
	if start {
		quota = append(quota, difference(nil, holdings(w))...)
	}
	if err := s.admitLocked(ctx, tx, &locked, teamID, creator, start, quota...); err != nil {
		return Workspace{}, IdleOut{}, err
	}
	// A workspace runs where the volumes it mounts are; those on no worker
	// yet go where it does, which must offer their classes.
	var bound *uuid.UUID
	var pending []string
	var pendingStorageMB int64
	var hasExternal bool
	var hasSubPath bool
	if len(in.Volumes) > 0 {
		ids := make([]string, 0, len(in.Volumes))
		for _, m := range in.Volumes {
			if m.VolumeID != "" && !slices.Contains(ids, m.VolumeID) {
				ids = append(ids, m.VolumeID)
			}
		}
		// Lock mounted volumes before worker capacity checks so Remount never
		// acquires volume locks after worker capacity advisory locks.
		if err := s.volumes.LockVolumes(ctx, tx, ids); err != nil {
			return Workspace{}, IdleOut{}, err
		}
	}
	seenPendingVol := map[string]bool{}
	for _, m := range in.Volumes {
		if err := worker.ValidateSubPath(m.SubPath); err != nil {
			return Workspace{}, IdleOut{}, apierr.Invalid("sub_path: %v", err)
		}
		if m.SubPath != "" {
			hasSubPath = true
		}
		volume, err := s.volumes.CheckMount(ctx, tx, actor, m.VolumeID, teamID)
		if err != nil {
			return Workspace{}, IdleOut{}, err
		}
		if volume.ExternalClaim != "" {
			hasExternal = true
		}
		switch {
		case volume.WorkerID == nil:
			if !slices.Contains(pending, volume.Class) {
				pending = append(pending, volume.Class)
			}
			if volume.ExternalClaim == "" && !seenPendingVol[volume.ID] {
				seenPendingVol[volume.ID] = true
				pendingStorageMB += volume.SizeMB
			}
		case bound != nil && *bound != *volume.WorkerID:
			return Workspace{}, IdleOut{}, apierr.New(http.StatusUnprocessableEntity, "volumes_apart",
				"the volumes are on different workers; a workspace can only mount volumes of its own worker")
		default:
			bound = volume.WorkerID
		}
	}
	needs := together(need(spec, w, in.VolumeClass), in.Group)
	if hasExternal {
		needs.Features = appendFeatures(needs.Features, worker.ExternalVolumes)
	}
	if hasSubPath {
		needs.Features = appendFeatures(needs.Features, worker.MountSubPath)
	}
	if start && needs.Count == 0 {
		needs.Count = 1
	}
	needs.VolumeClasses = pending
	needs.StorageMB = storageMB*max(in.Group, 1) + pendingStorageMB
	var on worker.Config
	switch {
	case bound != nil && in.WorkerID.Valid && in.WorkerID.Value != *bound:
		return Workspace{}, IdleOut{}, apierr.New(http.StatusUnprocessableEntity, "volumes_apart",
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
		return Workspace{}, IdleOut{}, err
	}
	if start {
		w.SidecarImage = on.Sidecar.Image
	}
	s.protectTokens(&w)
	if err := store.New(tx).CreateWorkspace(ctx, store.CreateWorkspaceParams{
		ID: w.ID, TeamID: w.TeamID, CreatedBy: w.CreatedBy, Name: w.Name, Description: w.Description, TemplateID: w.TemplateID,
		TemplateRevision: w.TemplateRevision, Spec: w.Spec, CPUm: w.CPUm, MemoryMB: w.MemoryMB, GPU: w.GPU,
		Accelerator: w.Accelerator, Accelerators: w.Accelerators, ShmMB: w.ShmMB, Desired: w.Desired, Phase: w.Phase,
		IdleTimeoutS: w.IdleTimeoutS, StartedAt: w.StartedAt, WorkerID: w.WorkerID, SealedTokens: w.SealedTokens,
		SidecarImage: w.SidecarImage, AutoUpgrade: in.AutoUpgrade == nil || *in.AutoUpgrade,
		BandwidthMbps: w.BandwidthMbps, SshKeys: w.SshKeys, EndUserSubject: w.EndUserSubject, GroupSlug: w.GroupSlug,
	}); err != nil {
		return Workspace{}, IdleOut{}, err
	}
	if storageMB > 0 {
		if _, err := s.volumes.Insert(ctx, tx, storage.NewVolume{
			Team: teamID, Creator: creator, Name: text.Clip(in.Name+" home", 128), SizeMB: storageMB,
			Class: in.VolumeClass, MountedBy: w.ID, MountPath: spec.Home, AutoDelete: true, Worker: w.WorkerID,
		}); err != nil {
			return Workspace{}, IdleOut{}, err
		}
	}
	if len(in.Volumes) > 0 {
		home, err := storage.Mounts(ctx, tx, w.ID)
		if err != nil {
			return Workspace{}, IdleOut{}, err
		}
		if _, _, err := s.volumes.Remount(ctx, tx, mounter(w, actor), append(home, in.Volumes...)); err != nil {
			return Workspace{}, IdleOut{}, err
		}
	}
	created, err := store.New(tx).GetWorkspace(ctx, w.ID)
	if err != nil {
		return Workspace{}, IdleOut{}, err
	}
	if err := s.created(ctx, tx, seen(created), asked); err != nil {
		return Workspace{}, IdleOut{}, err
	}
	// CreateWorkspace already wrote the initial phase and reconcile_at = now().
	s.NudgeRevisions(tx)
	if s.d != nil && s.d.Bus != nil {
		tx.OnCommit(s.d.Bus.PublishAfter(reconcile.Topic))
	}
	if start {
		s.ObserveStartupPhase(ctx, created.Worker.Name, PhaseAPIAdmit, time.Since(admitStart))
		workerName := created.Worker.Name
		tx.OnCommit(func(context.Context) {
			s.ObserveStartupPhase(ctx, workerName, PhaseDBCommit, time.Since(admitStart))
		})
	}
	detail := audit.Detail{"name": w.Name, "template": in.TemplateID.String()}
	if len(asked) > 0 {
		detail["extensions"] = extensionKeys(asked)
	}
	return created, idle, s.d.Audit.Record(audit.WithTeam(ctx, w.TeamID), tx, actor, "workspace.create", w.ID, detail)
}

// templateOf is the template a revision is of, nil once it is gone.
func templateOf(p template.Published) *uuid.UUID {
	if p.Template == uuid.Nil {
		return nil
	}
	return &p.Template
}

func cmpOr(value *int64, fallback int64) int64 {
	if value != nil && *value != 0 {
		return *value
	}
	return fallback
}

func (s *Workspaces) update(ctx context.Context, tx *db.Tx, actor *authz.Principal, ws Workspace, locked *team.Team, in WorkspaceUpdate) (Workspace, error) {
	w := &ws.Workspace
	before, shm, held := holdings(*w), w.ShmMB, load(*w)
	beforeSSHKeys := decodeSSHKeys(w.SshKeys)
	afterSSHKeys := beforeSSHKeys
	if in.SSHKeys != nil {
		normalized, encoded, err := normalizeSSHKeys(*in.SSHKeys)
		if err != nil {
			return ws, err
		}
		afterSSHKeys, w.SshKeys = normalized, encoded
	}
	// Compare decoded slices rather than raw JSON bytes: PostgreSQL jsonb adds
	// spaces after commas whereas Go json.Marshal omits them.
	sshKeysChanged := !slices.Equal(beforeSSHKeys, afterSSHKeys)
	// Before the revision it takes is looked at, which it decides.
	if in.AutoUpgrade != nil {
		w.AutoUpgrade = *in.AutoUpgrade
	}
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
		if err := ValidateName(*in.Name); err != nil {
			return ws, err
		}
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
	if in.BandwidthMbps != nil {
		bandwidth, err := s.bandwidth(in.BandwidthMbps)
		if err != nil {
			return ws, err
		}
		w.BandwidthMbps = bandwidth
	}
	spec, err := template.Decode(w.Spec)
	if err != nil {
		return ws, err
	}
	var devices []AcceleratorRequest
	switch {
	case in.Devices != nil:
		devices = *in.Devices
	case in.GPU != nil || in.Accelerator != nil:
		if w.GPU > 0 {
			devices = []AcceleratorRequest{{Class: cmp.Or(w.Accelerator, spec.Resources.Accelerator), Count: int64(w.GPU)}}
		}
	default:
		devices = DecodeAccelerators(w.Accelerators, w.Accelerator, w.GPU)
	}
	if err := equip(spec, w, devices); err != nil {
		return ws, err
	}
	var mounted, unmounted []storage.Mount
	if in.Mounts != nil {
		mounted, unmounted, err = s.applyMounts(ctx, tx, actor, *w, *in.Mounts)
		if err != nil {
			return ws, err
		}
	}
	needs := need(spec, *w, "")
	extraFeatures, err := s.mountFeatures(ctx, tx, w.ID)
	if err != nil {
		return ws, err
	}
	needs.Features = appendFeatures(needs.Features, extraFeatures...)
	if w.Desired == "running" {
		needs.Count, needs.Held = 1, held
	}
	if _, err := s.workers.Offers(ctx, tx, w.WorkerID, needs); err != nil {
		return ws, err
	}
	after := holdings(*w)
	if w.Desired == "running" {
		delta := difference(before, after)
		grows := slices.ContainsFunc(delta, func(d team.Delta) bool { return d.N > 0 })
		if err := s.admitLocked(ctx, tx, locked, w.TeamID, w.CreatedBy, grows, delta...); err != nil {
			return ws, err
		}
	}
	mountsChanged := len(mounted)+len(unmounted) > 0
	if !maps.Equal(before, after) || w.ShmMB != shm || in.TemplateID != nil || mountsChanged {
		err = s.converge(ctx, tx, w)
	} else {
		err = save(ctx, tx, *w)
	}
	if err == nil && sshKeysChanged {
		err = s.Reconfigure(ctx, tx, []string{w.ID})
	}
	if err != nil {
		return ws, err
	}
	if err := s.d.Audit.Record(audit.WithTeam(ctx, w.TeamID), tx, actor, "workspace.update", w.ID,
		audit.Detail{"name": w.Name, "fields": in.fields()}); err != nil {
		return ws, err
	}
	return ws, s.auditMounts(ctx, tx, actor, w.TeamID, w.ID, mounted, unmounted)
}

func checkVolumesRunnable(ctx context.Context, tx *db.Tx, workspaceID string) error {
	if err := storage.LockMounts(ctx, tx, workspaceID); err != nil {
		return err
	}
	gone, err := storage.Lost(ctx, tx, workspaceID)
	if err != nil {
		return err
	}
	if len(gone) > 0 {
		return apierr.Conflict("volume_lost",
			"the workspace mounts volumes whose data is gone: %s; recreate them empty or unmount them", strings.Join(gone, ", "))
	}
	away, err := storage.Archived(ctx, tx, workspaceID)
	if err != nil {
		return err
	}
	if len(away) > 0 {
		return apierr.Conflict("volume_archived",
			"the workspace mounts archived volumes: %s; restore them or unmount them", strings.Join(away, ", "))
	}
	return nil
}

func (s *Workspaces) start(ctx context.Context, tx *db.Tx, actor *authz.Principal, ws Workspace, locked *team.Team) (Workspace, error) {
	ctx, span := workspaceTracer.Start(ctx, "workspace.start")
	defer span.End()
	admitStart := time.Now()

	w := &ws.Workspace
	if Desired(w.Desired) == DesiredRunning {
		return ws, nil
	}
	if err := refresh(ctx, tx, w); err != nil {
		return ws, err
	}
	if err := checkVolumesRunnable(ctx, tx, w.ID); err != nil {
		return ws, err
	}
	spec, err := template.Decode(w.Spec)
	if err != nil {
		return ws, err
	}
	if err := equip(spec, w, DecodeAccelerators(w.Accelerators, w.Accelerator, w.GPU)); err != nil {
		return ws, err
	}
	needs := need(spec, *w, "")
	extraFeatures, err := s.mountFeatures(ctx, tx, w.ID)
	if err != nil {
		return ws, err
	}
	needs.Features = appendFeatures(needs.Features, extraFeatures...)
	needs.Count = 1
	on, err := s.workers.Offers(ctx, tx, w.WorkerID, needs)
	if err != nil {
		return ws, err
	}
	if err := s.admitLocked(ctx, tx, locked, w.TeamID, w.CreatedBy, true, difference(nil, holdings(*w))...); err != nil {
		return ws, err
	}
	applyStartState(w, time.Now(), security.Token(32), security.Token(32), on.Sidecar.Image)
	if err := s.converge(ctx, tx, w); err != nil {
		return ws, err
	}
	s.ObserveStartupPhase(ctx, ws.Worker.Name, PhaseAPIAdmit, time.Since(admitStart))
	workerName := ws.Worker.Name
	tx.OnCommit(func(context.Context) {
		s.ObserveStartupPhase(ctx, workerName, PhaseDBCommit, time.Since(admitStart))
	})
	return ws, s.d.Audit.Record(audit.WithTeam(ctx, w.TeamID), tx, actor, "workspace.start", w.ID, audit.Detail{"name": w.Name})
}

// restart recreates a running workspace's pod, refreshing its sidecar image
// to the worker's current one and taking any eligible template revision.
func (s *Workspaces) restart(ctx context.Context, tx *db.Tx, actor *authz.Principal, ws Workspace, locked *team.Team) (Workspace, error) {
	w := &ws.Workspace
	if Desired(w.Desired) != DesiredRunning {
		return ws, apierr.Conflict("conflict", "only a running workspace can be restarted")
	}
	if err := checkVolumesRunnable(ctx, tx, w.ID); err != nil {
		return ws, err
	}
	before, held := holdings(*w), load(*w)
	if err := refresh(ctx, tx, w); err != nil {
		return ws, err
	}
	spec, err := template.Decode(w.Spec)
	if err != nil {
		return ws, err
	}
	if err := equip(spec, w, DecodeAccelerators(w.Accelerators, w.Accelerator, w.GPU)); err != nil {
		return ws, err
	}
	needs := need(spec, *w, "")
	extraFeatures, err := s.mountFeatures(ctx, tx, w.ID)
	if err != nil {
		return ws, err
	}
	needs.Features = appendFeatures(needs.Features, extraFeatures...)
	needs.Count, needs.Held = 1, held
	on, err := s.workers.Offers(ctx, tx, w.WorkerID, needs)
	if err != nil {
		return ws, err
	}
	after := holdings(*w)
	deltas := make([]team.Delta, 0, len(after))
	for _, dim := range slices.Sorted(maps.Keys(after)) {
		deltas = append(deltas, team.Delta{Dimension: dim, N: after[dim] - before[dim], Held: before[dim]})
	}
	if err := s.admitLocked(ctx, tx, locked, w.TeamID, w.CreatedBy, true, deltas...); err != nil {
		return ws, err
	}
	applyRestartState(w, time.Now(), security.Token(32), security.Token(32), on.Sidecar.Image)
	if err := s.converge(ctx, tx, w); err != nil {
		return ws, err
	}
	return ws, s.d.Audit.Record(audit.WithTeam(ctx, w.TeamID), tx, actor, "workspace.restart", w.ID,
		audit.Detail{"name": w.Name, "sidecar_image": w.SidecarImage})
}

// refresh takes what the workspace's template publishes now, if it still
// publishes anything, unless its people turned that off: a workspace picks
// it up when it starts, or is changed while stopped. A revision required of
// it is taken whatever they chose, the latest rather when it may.
func refresh(ctx context.Context, tx *db.Tx, w *store.Workspace) error {
	if w.TemplateID == nil || !w.AutoUpgrade && w.RequiredRevision == nil {
		return nil
	}
	var taken template.Published
	var ok bool
	var err error
	if w.AutoUpgrade {
		taken, ok, err = template.Latest(ctx, tx, *w.TemplateID)
	}
	if err == nil && !ok && w.RequiredRevision != nil {
		taken, ok, err = template.PublishedAt(ctx, tx, *w.TemplateID, *w.RequiredRevision)
	}
	if err != nil || !ok {
		return err
	}
	w.Spec, w.TemplateRevision = taken.Document, &taken.Number
	if w.RequiredRevision != nil && taken.Number >= *w.RequiredRevision {
		w.RequiredRevision = nil
	}
	return nil
}

const (
	sweepBatchSize  = 100
	maxSweepBatches = 100
)

func (s *Workspaces) stop(ctx context.Context, tx *db.Tx, actor *authz.Principal, ws Workspace, reason string) (Workspace, error) {
	w := &ws.Workspace
	if w.DeletedAt != nil || Desired(w.Desired) == DesiredStopped {
		return ws, nil
	}
	// What its worker last said of it, which tells why it did not run.
	message := w.StatusMessage
	applyStopState(w, reason)
	if err := s.converge(ctx, tx, w); err != nil {
		return ws, err
	}
	return ws, s.d.Audit.Record(audit.WithTeam(ctx, w.TeamID), tx, actor, "workspace.stop", w.ID,
		audit.Detail{"name": w.Name, "reason": reason, "message": message})
}

// giveUpStarting stops the workspaces that did not run within the start
// timeout, in bounded transactions, so that they no longer hold their team's
// quota.
func (s *Workspaces) giveUpStarting(ctx context.Context, _ *jobs.Job) error {
	timeout := time.Duration(Section.Of(s.d.Settings).StartTimeoutS) * time.Second
	if timeout == 0 {
		s.refreshStartQueueDepth(ctx)
		s.recordGCSuccess("workspace.give_up_starting")
		return nil
	}
	cutoff := time.Now().Add(-timeout)
	for range maxSweepBatches {
		n := 0
		err := db.In(ctx, s.d.Pool, func(tx *db.Tx) error {
			q := store.New(tx)
			ids, err := q.StartingTooLong(ctx, store.StartingTooLongParams{Since: cutoff, Lim: sweepBatchSize})
			if err != nil || len(ids) == 0 {
				return err
			}
			rows, err := q.GetWorkspacesByIDs(ctx, ids)
			if err != nil {
				return err
			}
			for _, row := range rows {
				if _, err := s.stop(ctx, tx, nil, Workspace(row), ReasonUnschedulable); err != nil {
					s.recordIdleReaperAction("stop", ReasonUnschedulable, "error")
					return err
				}
				s.recordIdleReaperAction("stop", ReasonUnschedulable, "ok")
				n++
			}
			return nil
		})
		if err != nil {
			return err
		}
		if n < sweepBatchSize {
			break
		}
	}
	s.refreshStartQueueDepth(ctx)
	s.recordGCSuccess("workspace.give_up_starting")
	return nil
}

func (s *Workspaces) delete(ctx context.Context, tx *db.Tx, actor *authz.Principal, ws Workspace) error {
	w := &ws.Workspace
	applyDeleteState(w, time.Now())
	if err := s.converge(ctx, tx, w); err != nil {
		return err
	}
	return s.d.Audit.Record(audit.WithTeam(ctx, w.TeamID), tx, actor, "workspace.delete", w.ID, audit.Detail{"name": w.Name})
}

// forget removes a workspace of a worker without the worker removing what it
// holds, as its deletion would; the volumes only it mounted stay, to be
// forgotten on their own.
func (s *Workspaces) forget(ctx context.Context, tx *db.Tx, actor *authz.Principal, on uuid.UUID, id string) error {
	ws, err := store.New(tx).GetWorkspace(ctx, id)
	if db.IsNotFound(err) || err == nil && ws.Workspace.WorkerID != on {
		return apierr.NotFound("not_found", "workspace not found on this worker")
	}
	if err != nil {
		return err
	}
	if err := s.finalize(ctx, tx, id); err != nil {
		return err
	}
	s.workers.ForgetSidecarTLS(on, id)
	return s.d.Audit.Record(audit.WithTeam(ctx, ws.Workspace.TeamID), tx, actor, "workspace.forget", id,
		audit.Detail{"name": ws.Workspace.Name, "worker": on})
}

// require has every workspace made from a template take the revision it
// publishes now when it next starts, whatever its people chose; with
// restart, the running ones restart on it at once and pick up their worker's
// current sidecar image. Only the template's people may.
func (s *Workspaces) require(ctx context.Context, tx *db.Tx, actor *authz.Principal, id uuid.UUID, restart bool) (Required, error) {
	published, err := template.Enforced(ctx, tx, actor, id)
	if err != nil {
		return Required{}, err
	}
	q := store.New(tx)
	rows, err := q.RequireRevision(ctx, store.RequireRevisionParams{TemplateID: &id, Revision: &published.Number})
	if err != nil {
		return Required{}, err
	}
	done := Required{Revision: published.Number, Required: len(rows)}
	var toRestart []string
	for _, row := range rows {
		if err := s.d.Audit.Record(audit.WithTeam(ctx, row.TeamID), tx, actor, "workspace.require_revision", row.ID,
			audit.Detail{"name": row.Name, "revision": fmt.Sprint(published.Number)}); err != nil {
			return done, err
		}
		if restart && row.Desired == "running" {
			toRestart = append(toRestart, row.ID)
		}
	}
	sidecarImages := map[uuid.UUID]string{}
	for chunk := range slices.Chunk(toRestart, sweepBatchSize) {
		batch, err := q.GetWorkspacesByIDs(ctx, chunk)
		if err != nil {
			return done, err
		}
		for _, ws := range batch {
			w := &ws.Workspace
			if err := refresh(ctx, tx, w); err != nil {
				return done, err
			}
			if err := equip(published.Spec, w, DecodeAccelerators(w.Accelerators, w.Accelerator, w.GPU)); err != nil {
				return done, err
			}
			image, ok := sidecarImages[ws.Worker.ID]
			if !ok {
				cfg, err := s.workers.Effective(ws.Worker.Overrides)
				if err != nil {
					return done, err
				}
				image = workers.SidecarImage(cfg.Sidecar.Image, ws.Worker.AgentVersion)
				sidecarImages[ws.Worker.ID] = image
			}
			applyRestartState(w, time.Now(), security.Token(32), security.Token(32), image)
			if err := s.converge(ctx, tx, w); err != nil {
				return done, err
			}
			done.Restarted++
		}
	}
	return done, nil
}

// volumeLost stops the workspaces that mount a volume that was lost: they
// cannot run as they were, and would not start again.
func (s *Workspaces) volumeLost(ctx context.Context, e events.Event) error {
	return db.In(ctx, s.d.Pool, func(tx *db.Tx) error {
		ids, err := storage.MountedBy(ctx, tx, e.Target)
		if err != nil {
			return err
		}
		for _, id := range ids {
			ws, err := read(ctx, tx, id, true)
			if db.IsNotFound(err) {
				continue
			}
			if err != nil {
				return err
			}
			if ws.Workspace.DeletedAt != nil {
				continue
			}
			if _, err := s.stop(ctx, tx, nil, ws, ReasonVolumeLost); err != nil {
				return err
			}
		}
		return nil
	})
}

// suspend stops what a team runs, e.g. when it ran out of credit.
func (s *Workspaces) suspend(ctx context.Context, tx *db.Tx, teamID uuid.UUID) error {
	q := store.New(tx)
	ids, err := q.ListRunningWorkspaces(ctx, teamID)
	if err != nil {
		return err
	}
	for chunk := range slices.Chunk(ids, sweepBatchSize) {
		rows, err := q.GetWorkspacesByIDs(ctx, chunk)
		if err != nil {
			return err
		}
		for _, row := range rows {
			if _, err := s.stop(ctx, tx, nil, Workspace(row), ReasonCredit); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Workspaces) release(ctx context.Context, tx *db.Tx, teamID uuid.UUID) error {
	q := store.New(tx)
	ids, err := q.ListOwnedWorkspaces(ctx, teamID)
	if err != nil {
		return err
	}
	for chunk := range slices.Chunk(ids, sweepBatchSize) {
		rows, err := q.GetWorkspacesByIDs(ctx, chunk)
		if err != nil {
			return err
		}
		for _, row := range rows {
			if err := s.delete(ctx, tx, nil, Workspace(row)); err != nil {
				return err
			}
		}
	}
	return nil
}

// ActivityBatch is the gateway traffic and connection state observed since the
// last sweep.
type ActivityBatch struct {
	// Total is workspaces with total gateway traffic (workspace + sidecar) above
	// threshold, applied only to teams without strict idle.
	Total map[string]time.Time
	// Workspace is workspaces with direct workspace traffic (excluding sidecar)
	// above threshold, applied to every team.
	Workspace map[string]time.Time
	// Connected is workspaces observed with active user connections or direct
	// workspace traffic, clearing any disconnect timer.
	Connected []string
	// Disconnected is workspaces observed with zero active user connections across
	// all reporting agents; stamps disconnected_at on strict-idle teams.
	Disconnected map[string]time.Time
}

func splitTimestamps(at map[string]time.Time) ([]string, []int64) {
	ids := slices.Sorted(maps.Keys(at))
	seen := make([]int64, len(ids))
	for i, id := range ids {
		seen[i] = at[id].Unix()
	}
	return ids, seen
}

// Active records when workspaces were last seen in use.
func (s *Workspaces) Active(ctx context.Context, tx *db.Tx, at map[string]time.Time) error {
	if len(at) == 0 {
		return nil
	}
	ids, seen := splitTimestamps(at)
	return store.New(tx).RecordActivities(ctx, store.RecordActivitiesParams{Ids: ids, Seen: seen})
}

// RecordActivity applies a sweep's gateway traffic and connection observations.
func (s *Workspaces) RecordActivity(ctx context.Context, tx *db.Tx, batch ActivityBatch) error {
	q := store.New(tx)
	if len(batch.Total) > 0 {
		ids, seen := splitTimestamps(batch.Total)
		if err := q.RecordTotalActivities(ctx, store.RecordTotalActivitiesParams{Ids: ids, Seen: seen}); err != nil {
			return err
		}
	}
	if len(batch.Workspace) > 0 {
		ids, seen := splitTimestamps(batch.Workspace)
		if err := q.RecordActivities(ctx, store.RecordActivitiesParams{Ids: ids, Seen: seen}); err != nil {
			return err
		}
	}
	if len(batch.Connected) > 0 {
		ids := slices.Clone(batch.Connected)
		slices.Sort(ids)
		if err := q.ClearDisconnected(ctx, ids); err != nil {
			return err
		}
	}
	if len(batch.Disconnected) > 0 {
		ids, seen := splitTimestamps(batch.Disconnected)
		if err := q.MarkDisconnected(ctx, store.MarkDisconnectedParams{Ids: ids, Seen: seen}); err != nil {
			return err
		}
	}
	return nil
}

// StopIdle stops up to one bounded batch of workspaces left idle, disconnected
// under a team's strict idle policy, or running past their team's maximum
// runtime, and says how many.
func (s *Workspaces) StopIdle(ctx context.Context, tx *db.Tx) (int, error) {
	q := store.New(tx)
	cfg := Section.Of(s.d.Settings)
	stopped := 0
	stopAll := func(ids []string, reason string) error {
		if len(ids) == 0 {
			return nil
		}
		rows, err := q.GetWorkspacesByIDs(ctx, ids)
		if err != nil {
			return err
		}
		for _, row := range rows {
			if row.Workspace.Desired == "stopped" {
				continue
			}
			if _, err := s.stop(ctx, tx, nil, Workspace(row), reason); err != nil {
				s.recordIdleReaperAction("stop", reason, "error")
				return err
			}
			s.recordIdleReaperAction("stop", reason, "ok")
			stopped++
		}
		return nil
	}
	idle, err := q.LockIdle(ctx, store.LockIdleParams{
		PlatformMaxS: cfg.IdleTimeoutMaxS, CeilingS: cfg.TeamIdleTimeoutMaxS, Lim: sweepBatchSize,
	})
	if err != nil {
		return stopped, err
	}
	if err := stopAll(idle, ReasonIdle); err != nil {
		return stopped, err
	}
	disconnected, err := q.LockDisconnected(ctx, sweepBatchSize)
	if err != nil {
		return stopped, err
	}
	if err := stopAll(disconnected, ReasonDisconnected); err != nil {
		return stopped, err
	}
	capped, err := q.LockMaxRuntime(ctx, sweepBatchSize)
	if err != nil {
		return stopped, err
	}
	if err := stopAll(capped, ReasonMaxRuntime); err != nil {
		return stopped, err
	}
	return stopped, nil
}

// StopIdleBatched drains due idle, disconnected, and max-runtime stops across
// bounded per-chunk transactions so a large idle wave never holds one giant tx.
func (s *Workspaces) StopIdleBatched(ctx context.Context) (int, error) {
	total := 0
	for range maxSweepBatches {
		n := 0
		err := db.In(ctx, s.d.Pool, func(tx *db.Tx) error {
			var err error
			n, err = s.StopIdle(ctx, tx)
			return err
		})
		total += n
		if err != nil {
			return total, err
		}
		if n == 0 {
			s.recordGCSuccess("workspace.stop_idle")
			return total, nil
		}
	}
	s.recordGCSuccess("workspace.stop_idle")
	return total, nil
}

// OnWorker keeps those of ids that are workspaces of worker.
func (s *Workspaces) OnWorker(ctx context.Context, q db.DBTX, worker uuid.UUID, ids []string) ([]string, error) {
	return store.New(q).OnWorker(ctx, store.OnWorkerParams{Ids: ids, WorkerID: worker})
}

// drain stops a bounded batch of running workspaces on a worker and reports how
// many are still running or stopping.
func (s *Workspaces) drain(ctx context.Context, tx *db.Tx, workerID uuid.UUID) (workers.DrainResult, error) {
	q := store.New(tx)
	ids, err := q.DrainableOnWorker(ctx, store.DrainableOnWorkerParams{WorkerID: workerID, Lim: sweepBatchSize})
	if err != nil {
		return workers.DrainResult{}, err
	}
	stoppedIDs := make([]string, 0, len(ids))
	for _, id := range ids {
		stopped, err := q.StopDrainingWorkspace(ctx, store.StopDrainingWorkspaceParams{
			ID: id, StopReason: ReasonWorkerDrain,
		})
		if db.IsNotFound(err) {
			continue
		}
		if err != nil {
			return workers.DrainResult{}, err
		}
		stoppedIDs = append(stoppedIDs, stopped.ID)
		if err := s.d.Audit.Record(audit.WithTeam(ctx, stopped.TeamID), tx, nil, "workspace.stop", stopped.ID,
			audit.Detail{"name": stopped.Name, "reason": ReasonWorkerDrain, "message": stopped.StatusMessage}); err != nil {
			return workers.DrainResult{}, err
		}
	}
	if len(stoppedIDs) > 0 {
		if err := closeUsageSessions(ctx, tx, stoppedIDs, time.Now(), CloseWorkerDrain); err != nil {
			return workers.DrainResult{}, err
		}
		s.NudgeRevisions(tx)
		if s.d != nil && s.d.Bus != nil {
			tx.OnCommit(s.d.Bus.PublishAfter(reconcile.Topic))
		}
	}
	remaining, err := q.ActiveOnWorker(ctx, workerID)
	if err != nil {
		return workers.DrainResult{}, err
	}
	failed, err := q.FailedOnWorker(ctx, workerID)
	if err != nil {
		return workers.DrainResult{}, err
	}
	if remaining > 0 && failed > 0 && failed == remaining {
		return workers.DrainResult{
			Remaining: remaining,
			Blocked:   fmt.Sprintf("%d workspace(s) failed to stop; inspect workspace status", failed),
		}, nil
	}
	return workers.DrainResult{Remaining: remaining}, nil
}

// MayOpen tells whether someone may still open a workspace: whoever may
// change it.
func (s *Workspaces) MayOpen(ctx context.Context, tx *db.Tx, actor *authz.Principal, ws Workspace) error {
	err := team.Authorize(ctx, tx, actor, ws.Workspace.TeamID, ws.Workspace.CreatedBy, true, ReadOverride(actor))
	if apierr.IsNotFound(err) && (actor.Can(Read) || actor.Can(Maintain)) {
		return apierr.Forbidden("forbidden", "missing permission '%s'", Manage)
	}
	return err
}

// bandwidth is what a workspace may send and receive each way: what it
// asks, or the platform's. Where the platform limits workspaces, none asks
// for no limit or more than the platform cap.
func (s *Workspaces) bandwidth(asked *int64) (int32, error) {
	return resolveBandwidth(Section.Of(s.d.Settings).BandwidthMbps, asked)
}

func resolveBandwidth(platform int32, asked *int64) (int32, error) {
	switch {
	case asked == nil:
		return platform, nil
	case *asked == 0 && platform > 0:
		return 0, apierr.Invalid("bandwidth_mbps: workspaces are limited here, to %d Mbit/s unless they ask for less", platform)
	case platform > 0 && *asked > int64(platform):
		return 0, apierr.Invalid("bandwidth_mbps: cannot exceed the platform limit of %d Mbit/s", platform)
	}
	return int32(*asked), nil
}
