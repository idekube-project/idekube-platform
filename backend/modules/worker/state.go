package worker

import (
	"time"

	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/modules/worker/store"
	"github.com/idekube-project/idekube-platform/backend/worker"
)

// WorkerState is the persisted state column of a worker row.
type WorkerState string

const (
	StateActive      WorkerState = "active"
	StateCordoned    WorkerState = "cordoned"
	StateMaintenance WorkerState = "maintenance"
	StateDraining    WorkerState = "draining"
)

// OperationalState classifies the effective operational mode of a worker from
// its persisted state and maintenance_reason.
type OperationalState uint8

const (
	OpActive OperationalState = iota
	OpCordoned
	OpMaintenanceManual
	OpMaintenanceFenced
	OpDraining
)

func ClassifyWorker(state, maintenanceReason string) OperationalState {
	switch WorkerState(state) {
	case StateActive:
		return OpActive
	case StateCordoned:
		return OpCordoned
	case StateDraining:
		return OpDraining
	case StateMaintenance:
		if maintenanceReason != "" {
			return OpMaintenanceFenced
		}
		return OpMaintenanceManual
	default:
		return OpCordoned
	}
}

func (op OperationalState) CanPlace() bool {
	return op == OpActive
}

func (op OperationalState) CheckOffer() error {
	switch op {
	case OpActive, OpCordoned:
		return nil
	case OpDraining:
		return apierr.Conflict("worker_draining", "the worker is draining")
	case OpMaintenanceManual, OpMaintenanceFenced:
		return apierr.Conflict("worker_in_maintenance", "the worker is in maintenance")
	default:
		return apierr.Conflict("worker_cordoned", "the worker takes nothing new")
	}
}

func (op OperationalState) CheckStartDrain() error {
	switch op {
	case OpMaintenanceManual:
		return nil
	case OpDraining:
		return apierr.Conflict("worker_draining", "the worker is already draining")
	case OpMaintenanceFenced:
		return apierr.Conflict("worker_held_for_safety",
			"the worker is held for safety; resolve the issue and resume it before draining")
	default:
		return apierr.Conflict("worker_not_in_maintenance",
			"put the worker in maintenance before draining it")
	}
}

func (op OperationalState) CheckPatchState(to WorkerState) error {
	if op == OpDraining {
		return apierr.Conflict("worker_draining",
			"wait for the worker to finish draining before changing its state")
	}
	if (op == OpMaintenanceManual || op == OpMaintenanceFenced) && to != StateMaintenance {
		return apierr.Conflict("worker_in_maintenance",
			"resume the worker: its agents leave maintenance only when told so")
	}
	return nil
}

func (op OperationalState) CheckResume(anyAgentHeld bool) error {
	if op == OpDraining {
		return apierr.Conflict("worker_draining",
			"wait for the worker to finish draining before resuming it")
	}
	if op != OpMaintenanceManual && op != OpMaintenanceFenced && !anyAgentHeld {
		return apierr.Conflict("worker_not_in_maintenance",
			"the worker is not in maintenance")
	}
	return nil
}

func (op OperationalState) CheckDelete(force bool) error {
	if op == OpDraining && !force {
		return apierr.Conflict("worker_draining",
			"wait for the worker to finish draining before removing it")
	}
	return nil
}

// HoldSource classifies why an agent reports holding its cluster in maintenance.
type HoldSource uint8

const (
	HoldNone HoldSource = iota
	HoldManual
	HoldEpoch
	HoldRestore
	HoldOther
)

// MaintenanceHold is the explicit maintenance state reported by a connected agent.
type MaintenanceHold struct {
	Active    bool
	Source    HoldSource
	Reason    string
	Epoch     int64
	RestoreID string
}

func classifyMaintenanceHold(reason string, epoch int64, restoreID string) MaintenanceHold {
	if reason == "" {
		return MaintenanceHold{}
	}
	h := MaintenanceHold{
		Active:    true,
		Reason:    reason,
		Epoch:     epoch,
		RestoreID: restoreID,
	}
	switch {
	case reason == worker.ManualMaintenance:
		h.Source = HoldManual
	case epoch > 0:
		h.Source = HoldEpoch
	case restoreID != "":
		h.Source = HoldRestore
	default:
		h.Source = HoldOther
	}
	return h
}

// ShouldResume decides whether a session must issue a Resume RPC to its agent,
// either because an administrator resumed the worker after the link connected,
// or because the agent reconnected still holding a pre-resume maintenance fence
// that the database has now moved past.
func ShouldResume(row store.Worker, state store.StateRow, hold MaintenanceHold, since, lastResumed time.Time) bool {
	if row.ResumedAt == nil || !row.ResumedAt.After(lastResumed) {
		return false
	}
	if row.ResumedAt.After(since) {
		return true
	}
	if WorkerState(row.State) == StateMaintenance || !hold.Active {
		return false
	}
	restoreMismatch := hold.RestoreID != "" && hold.RestoreID != state.RestoreID.String()
	if restoreMismatch && (row.ResumedRestoreID == nil || *row.ResumedRestoreID != state.RestoreID) {
		return false
	}
	if hold.Epoch > 0 && state.Epoch <= hold.Epoch {
		return false
	}
	return restoreMismatch || hold.Epoch > 0 || hold.Source == HoldManual
}
