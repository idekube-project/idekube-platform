package workspace

import (
	"fmt"
	"time"

	"github.com/idekube-project/idekube-platform/backend/core/reconcile"
	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/modules/workspace/store"
)

// Desired is the requested operational state of a workspace.
type Desired string

const (
	DesiredRunning Desired = "running"
	DesiredStopped Desired = "stopped"
)

// Phase is the observed lifecycle phase of a workspace.
type Phase string

const (
	// PhasePending is kept only for rolling-upgrade compatibility with pre-existing rows;
	// new transitions never emit it.
	PhasePending     Phase = "pending"
	PhaseStarting    Phase = "starting"
	PhaseRunning     Phase = "running"
	PhaseStopping    Phase = "stopping"
	PhaseStopped     Phase = "stopped"
	PhaseFailed      Phase = "failed"
	PhaseDeleting    Phase = "deleting"
	PhaseUnreachable Phase = "unreachable"
)

// CloseReason records why a workspace_usage_sessions row was closed.
type CloseReason string

const (
	CloseStarting    CloseReason = "starting"
	CloseStopping    CloseReason = "stopping"
	CloseStopped     CloseReason = "stopped"
	CloseFailed      CloseReason = "failed"
	CloseDeleting    CloseReason = "deleting"
	CloseDeleted     CloseReason = "deleted"
	CloseUnreachable CloseReason = "unreachable"
	CloseWorkerDrain CloseReason = "worker_drain"
)

// SessionState is the explicit 3-state billing lifecycle of a workspace_usage_sessions row.
type SessionState string

const (
	SessionOpen            SessionState = "open"
	SessionClosedUnsettled SessionState = "closed_unsettled"
	SessionSettled         SessionState = "settled"
)

func classifySession(stoppedAt *time.Time, checkpointAt time.Time) SessionState {
	if stoppedAt == nil {
		return SessionOpen
	}
	if checkpointAt.Before(*stoppedAt) {
		return SessionClosedUnsettled
	}
	return SessionSettled
}

func closeReasonForPhase(to Phase) CloseReason {
	switch to {
	case PhaseStarting:
		return CloseStarting
	case PhaseStopping:
		return CloseStopping
	case PhaseStopped:
		return CloseStopped
	case PhaseFailed:
		return CloseFailed
	case PhaseDeleting:
		return CloseDeleting
	case PhaseUnreachable:
		return CloseUnreachable
	default:
		return CloseReason(to)
	}
}

func shouldCloseUsageSession(from, to Phase) bool {
	return from == PhaseRunning && to != PhaseRunning
}

func applyCreateState(w *store.Workspace, start bool, now time.Time, accessToken, sidecarToken string) {
	if start {
		w.Desired = string(DesiredRunning)
		w.Phase = string(PhaseStarting)
		w.StartedAt = &now
		w.AccessToken = accessToken
		w.SidecarToken = sidecarToken
		return
	}
	w.Desired = string(DesiredStopped)
	w.Phase = string(PhaseStopping)
}

func applyStartState(w *store.Workspace, now time.Time, accessToken, sidecarToken, sidecarImage string) {
	w.Desired = string(DesiredRunning)
	w.StopReason = ""
	w.StartedAt = &now
	w.LastActiveAt = now
	w.DisconnectedAt = nil
	w.AccessToken = accessToken
	w.SidecarToken = sidecarToken
	w.SidecarImage = sidecarImage
}

func applyRestartState(w *store.Workspace, now time.Time, accessToken, sidecarToken, sidecarImage string) {
	if w.StartedAt == nil {
		w.StartedAt = &now
	}
	w.StopReason = ""
	w.LastActiveAt = now
	w.DisconnectedAt = nil
	w.AccessToken = accessToken
	w.SidecarToken = sidecarToken
	w.SidecarImage = sidecarImage
}

func applyStopState(w *store.Workspace, reason string) {
	w.Desired = string(DesiredStopped)
	w.StopReason = reason
	w.DisconnectedAt = nil
}

func applyDeleteState(w *store.Workspace, now time.Time) {
	w.DeletedAt = &now
	w.Desired = string(DesiredStopped)
	w.DisconnectedAt = nil
}

func nextConvergePhase(w store.Workspace) Phase {
	switch {
	case w.DeletedAt != nil:
		return PhaseDeleting
	case Desired(w.Desired) == DesiredRunning:
		return PhaseStarting
	case Phase(w.Phase) != PhaseStopped:
		return PhaseStopping
	default:
		return PhaseStopped
	}
}

func reconcileRunningOutcome(seen workerv1.Phase, message string, startedAt *time.Time, now time.Time) (reconcile.Outcome, error) {
	switch seen {
	case workerv1.Phase_PHASE_READY:
		return reconcile.RecordOutcome(string(PhaseRunning), message), nil
	case workerv1.Phase_PHASE_PENDING:
		return reconcile.RequeueOutcome(string(PhaseStarting), message, pendingRequeue(startedAt, now)), nil
	case workerv1.Phase_PHASE_FAILED:
		return reconcile.RequeueOutcome(string(PhaseFailed), message, 15*time.Second), nil
	default:
		return reconcile.Outcome{}, fmt.Errorf("unexpected observation %s", seen)
	}
}

func reconcileStoppedOutcome(seen workerv1.Phase, message string) reconcile.Outcome {
	switch seen {
	case workerv1.Phase_PHASE_STOPPED:
		return reconcile.RecordOutcome(string(PhaseStopped), "")
	case workerv1.Phase_PHASE_FAILED:
		return reconcile.RequeueOutcome(string(PhaseFailed), message, 15*time.Second)
	default:
		return reconcile.RequeueOutcome(string(PhaseStopping), message, 5*time.Second)
	}
}
