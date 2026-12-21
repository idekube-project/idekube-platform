package workspace

import (
	"context"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/events"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	"github.com/idekube-project/idekube-platform/backend/core/reconcile"
	"github.com/idekube-project/idekube-platform/backend/core/text"
	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/modules/storage"
	"github.com/idekube-project/idekube-platform/backend/modules/template"
	workers "github.com/idekube-project/idekube-platform/backend/modules/worker"
	"github.com/idekube-project/idekube-platform/backend/modules/workspace/store"
	"github.com/idekube-project/idekube-platform/backend/worker"
)

// markUnreachable stops taking a workspace to run, and charging for it, once
// its worker has been silent for a while. The worker's agent reports the
// workspace's objects when it is back, which makes it be looked at again.
func (s *Workspaces) markUnreachable(ctx context.Context, _ *jobs.Job) error {
	if err := db.In(ctx, s.d.Pool, func(tx *db.Tx) error {
		marked, err := store.New(tx).MarkUnreachable(ctx, unreachableAfter.Seconds())
		if err != nil {
			return err
		}
		if len(marked) > 0 {
			ids := make([]string, len(marked))
			for i, w := range marked {
				ids[i] = w.ID
			}
			if err := closeUsageSessions(ctx, tx, ids, time.Now(), CloseUnreachable); err != nil {
				return err
			}
		}
		for _, w := range marked {
			var started int64
			if w.StartedAt != nil {
				started = w.StartedAt.UnixMicro()
			}
			if err := s.d.Events.Publish(ctx, tx, events.Event{
				ID: fmt.Sprintf("workspace.unreachable:%s:%d", w.ID, started), Type: "workspace.unreachable", Target: w.ID,
				Detail: map[string]any{"name": w.Name, "worker": w.Worker},
			}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return err
	}
	s.refreshStartQueueDepth(ctx)
	s.recordGCSuccess("workspace.mark_unreachable")
	return nil
}

// workerSpec is what the cluster must run for a workspace.
func (s *Workspaces) workerSpec(ctx context.Context, ws Workspace) (*workerv1.WorkspaceSpec, error) {
	ctx = WithMemo(ctx)
	w := ws.Workspace
	mounts, err := storage.ResolvedMounts(ctx, s.d.Pool, w.ID)
	if err != nil {
		return nil, err
	}
	spec, err := template.Decode(w.Spec)
	if err != nil {
		return nil, err
	}
	tokens, err := s.tokens(w)
	if err != nil {
		return nil, err
	}
	// Only what never changes: anything else would restart the workspace when edited.
	env := maps.Clone(spec.Env)
	env["IDEKUBE_WORKSPACE_ID"], env["IDEKUBE_USER"] = w.ID, ws.CreatorName
	out := &workerv1.WorkspaceSpec{
		Id: w.ID, Running: w.Desired == "running", Image: spec.Image, Port: uint32(spec.Port),
		Command: spec.Command, Args: spec.Args, Env: env, SidecarImage: workers.SidecarImage(w.SidecarImage, ws.Worker.AgentVersion),
		CpuM: uint32(w.CPUm), MemoryMb: uint32(w.MemoryMB), ShmMb: uint32(w.ShmMB), BandwidthMbps: uint32(w.BandwidthMbps),
		Runtime: spec.Runtime, Networks: spec.Networks, HealthPath: spec.Health, Host: host(w.ID, ws.Worker),
		Labels: map[string]string{worker.TeamLabel: w.TeamID.String()}, AccessToken: tokens.Access,
		SidecarToken: tokens.Sidecar, RootTasks: spec.HasRootTasks(),
	}
	devices := DecodeAccelerators(w.Accelerators, w.Accelerator, w.GPU)
	switch len(devices) {
	case 1:
		out.Accelerator = &workerv1.Accelerator{Class: devices[0].Class, Count: uint32(devices[0].Count)}
	default:
		for _, d := range devices {
			out.Accelerators = append(out.Accelerators, &workerv1.Accelerator{Class: d.Class, Count: uint32(d.Count)})
		}
	}
	for _, endpoint := range spec.Endpoints {
		if endpoint.Public {
			out.PublicPaths = append(out.PublicPaths, endpoint.Path)
		}
	}
	for _, m := range mounts {
		out.Mounts = append(out.Mounts, &workerv1.Mount{
			VolumeId:  m.VolumeID,
			Path:      m.MountPath,
			ReadOnly:  m.ReadOnly,
			ClaimName: m.ClaimName,
			SubPath:   m.SubPath,
		})
	}
	if out.Running && s.workers.Registry.HasFeature(w.WorkerID, worker.Workspace, worker.SidecarMTLS) {
		sidecarTLS, err := s.workers.MintSidecarTLS(ctx, w.WorkerID, w.ID)
		if err != nil {
			return nil, err
		}
		out.SidecarTls = sidecarTLS
	}
	return out, s.contributed(ctx, s.d.Pool, ws, out)
}

// diff compares what a worker's cluster holds with its workspaces. One
// being deleted is looked at again until it is gone.
func (s *Workspaces) diff(ctx context.Context, q db.DBTX, on uuid.UUID, seen map[string]*workerv1.ObjectStatus,
	_ []worker.Feature,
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
			return false
		case row.Running:
			outcome, err := reconcileRunningOutcome(status.GetPhase(), "", nil, time.Time{})
			return status != nil && status.Generation == uint64(row.Generation) && err == nil && outcome.Phase == row.Phase
		}
		return status == nil && Phase(row.Phase) == PhaseStopped
	}), nil
}

// pendingRequeue backs off fallback polling for pending pods (15s -> 30s -> 60s)
// because informer Frame_Changed notifications wake the reconciler immediately
// on pod state transitions.
func pendingRequeue(startedAt *time.Time, now time.Time) time.Duration {
	if startedAt == nil {
		return 15 * time.Second
	}
	elapsed := now.Sub(*startedAt)
	switch {
	case elapsed < 30*time.Second:
		return 15 * time.Second
	case elapsed < 90*time.Second:
		return 30 * time.Second
	default:
		return 60 * time.Second
	}
}

func (s *Workspaces) handle(ctx context.Context, claimed reconcile.Claimed) (reconcile.Outcome, error) {
	ctx, span := workspaceTracer.Start(ctx, "workspace.reconcile")
	defer span.End()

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
		if seen.Phase == workerv1.Phase_PHASE_ABSENT {
			s.workers.ForgetSidecarTLS(ws.Workspace.WorkerID, ws.Workspace.ID)
			return reconcile.FinalizeOutcome(), nil
		}
		return reconcile.RequeueOutcome(string(PhaseDeleting), seen.Message, 5*time.Second), nil
	}
	if Desired(ws.Workspace.Desired) == DesiredRunning {
		cloning, err := storage.Cloning(ctx, s.d.Pool, ws.Workspace.ID)
		if err != nil {
			return reconcile.Outcome{}, err
		}
		if len(cloning) > 0 {
			for _, c := range cloning {
				if c.Phase == "failed" {
					return reconcile.RequeueOutcome(string(PhaseFailed), fmt.Sprintf("cloning volume %s failed: %s", c.Name, c.StatusMessage), 15*time.Second), nil
				}
			}
			return reconcile.RequeueOutcome(string(PhaseStarting), fmt.Sprintf("waiting for volume %s to finish cloning", cloning[0].Name), 5*time.Second), nil
		}
	}
	spec, err := s.workerSpec(ctx, ws)
	if err != nil {
		return reconcile.Outcome{}, err
	}
	if spec.Running {
		if devices := DecodeAccelerators(ws.Workspace.Accelerators, ws.Workspace.Accelerator, ws.Workspace.GPU); len(devices) > 0 {
			cfg, err := s.workers.Config(ctx, s.d.Pool, ws.Workspace.WorkerID)
			if err != nil {
				return reconcile.Outcome{}, err
			}
			classNames := make([]string, len(devices))
			for i, d := range devices {
				classNames[i] = d.Class
			}
			if cfg.NeedsSliceFeature(classNames) {
				driver, err = s.workers.Registry.GetRequiring(ws.Workspace.WorkerID, worker.Workspace, worker.AcceleratorSlices)
				if err != nil {
					return reconcile.Outcome{}, err
				}
			}
		}
	}
	if spec.Running && ws.Workspace.ObservedGeneration < claimed.Generation && ws.Workspace.StartingAt != nil {
		s.ObserveStartupPhase(ctx, ws.Worker.Name, PhaseQueueWait, time.Since(*ws.Workspace.StartingAt))
	}
	applyStart := time.Now()
	seen, err := driver.Apply(ctx, &workerv1.Apply{
		Spec: &workerv1.Apply_Workspace{Workspace: spec}, Generation: uint64(claimed.Generation),
	})
	if err != nil {
		return reconcile.Outcome{}, err
	}
	if spec.Running {
		s.ObserveStartupPhase(ctx, ws.Worker.Name, PhaseK8sApply, time.Since(applyStart))
	}
	if spec.Running {
		outcome, err := reconcileRunningOutcome(seen.Phase, seen.Message, ws.Workspace.StartingAt, time.Now())
		if seen.Phase != workerv1.Phase_PHASE_READY {
			outcome.Diagnostic = strings.ReplaceAll(text.Clip(seen.StartupDiagnostic, 500), "\x00", "")
		}
		return outcome, err
	}
	if seen.Phase == workerv1.Phase_PHASE_STOPPED {
		s.workers.ForgetSidecarTLS(ws.Workspace.WorkerID, ws.Workspace.ID)
	}
	return reconcileStoppedOutcome(seen.Phase, seen.Message), nil
}

// changed records usage-session open/close transitions and publishes that a
// workspace runs, or failed to. Each event happens once per start, whatever
// the phase does in between: a crash loop goes from failed to starting and back.
func (s *Workspaces) changed(ctx context.Context, tx *db.Tx, id, from, to string) error {
	now := time.Now()
	fromPhase, toPhase := Phase(from), Phase(to)
	if shouldCloseUsageSession(fromPhase, toPhase) {
		if err := closeUsageSession(ctx, tx, id, now, closeReasonForPhase(toPhase)); err != nil {
			return err
		}
	}
	if toPhase == PhaseRunning {
		s.NudgeRevisions(tx)
	}
	if toPhase != PhaseRunning && toPhase != PhaseFailed {
		return nil
	}
	ws, err := store.New(tx).GetWorkspace(ctx, id)
	if err != nil {
		return err
	}
	w := ws.Workspace
	if toPhase == PhaseRunning {
		if err := openUsageSession(ctx, tx, w, now); err != nil {
			return err
		}
		if w.StartingAt != nil {
			s.ObserveStartupPhase(ctx, ws.Worker.Name, PhaseContainerReady, now.Sub(*w.StartingAt))
		}
	}
	var started int64
	if w.StartedAt != nil {
		started = w.StartedAt.UnixMicro()
	}
	detail := map[string]any{"name": w.Name, "team": w.TeamID, "message": w.StatusMessage}
	if w.CreatedBy != nil {
		detail["creator"] = *w.CreatedBy
	}
	if w.EndUserSubject != "" {
		detail["subject"] = w.EndUserSubject
	}
	return s.d.Events.Publish(ctx, tx, events.Event{
		ID: fmt.Sprintf("workspace.%s:%s:%d", to, w.ID, started), Type: "workspace." + to, Target: w.ID, Detail: detail,
	})
}

// recorded lets other workspaces mount what this one let go of once its
// pod that mounted it is gone: it runs or stopped as it is asked now, and
// it is only ever replaced through zero.
func (s *Workspaces) recorded(ctx context.Context, tx *db.Tx, id, phase, diagnostic string) error {
	if Phase(phase) == PhaseRunning || diagnostic != "" && (Phase(phase) == PhaseStarting || Phase(phase) == PhaseFailed) {
		if err := store.New(tx).RecordStartupDiagnostic(ctx, store.RecordStartupDiagnosticParams{ID: id, StartupDiagnostic: diagnostic}); err != nil {
			return err
		}
	}
	if Phase(phase) != PhaseRunning && Phase(phase) != PhaseStopped {
		return nil
	}
	return s.volumes.Settled(ctx, tx, id)
}

func (s *Workspaces) finalize(ctx context.Context, tx *db.Tx, id string) error {
	if err := s.volumes.Leave(ctx, tx, id); err != nil {
		return err
	}
	if err := store.New(tx).DeleteWorkspace(ctx, id); err != nil {
		return err
	}
	// Close after DeleteWorkspace so lock order stays workspaces -> workspace_usage_sessions
	// even for callers like forget that do not pre-lock the workspace row.
	return closeUsageSession(ctx, tx, id, time.Now(), CloseDeleted)
}
