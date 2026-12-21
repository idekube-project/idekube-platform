package cluster

import (
	"github.com/idekube-project/idekube-platform/backend/modules/cluster/store"
	"github.com/idekube-project/idekube-platform/backend/modules/workspace"
)

// Desired is the requested operational state of a cluster.
type Desired string

const (
	DesiredRunning Desired = "running"
	DesiredStopped Desired = "stopped"
)

// Phase is the derived lifecycle phase of a cluster from its desired state,
// deletion timestamp, and member node phases.
type Phase string

const (
	PhaseStarting      Phase = "starting"
	PhaseRunning       Phase = "running"
	PhaseDegraded      Phase = "degraded"
	PhaseUnreachable   Phase = "unreachable"
	PhaseStopping      Phase = "stopping"
	PhaseStopped       Phase = "stopped"
	PhaseFailed        Phase = "failed"
	PhaseUnschedulable Phase = "unschedulable"
	PhaseDeleting      Phase = "deleting"
)

// DerivePhase computes a cluster's lifecycle phase from its row and active member nodes.
func DerivePhase(c store.ClusterCluster, nodes []NodeOut) Phase {
	if c.DeletedAt != nil {
		return PhaseDeleting
	}
	if len(nodes) == 0 {
		switch {
		case Desired(c.Desired) == DesiredRunning:
			return PhaseDegraded
		case c.StopReason == reasonUnschedulable:
			return PhaseUnschedulable
		default:
			return PhaseStopped
		}
	}
	var failed, running, stopped, stopping, unreachable, deleting int
	for _, node := range nodes {
		switch workspace.Phase(node.Phase) {
		case workspace.PhaseFailed:
			failed++
		case workspace.PhaseRunning:
			running++
		case workspace.PhaseStopped:
			stopped++
		case workspace.PhaseStopping:
			stopping++
		case workspace.PhaseUnreachable:
			unreachable++
		case workspace.PhaseDeleting:
			deleting++
		}
	}
	if failed > 0 {
		return PhaseFailed
	}
	if Desired(c.Desired) == DesiredRunning {
		switch {
		case stopped > 0 || stopping > 0 || deleting > 0:
			return PhaseDegraded
		case unreachable > 0:
			return PhaseUnreachable
		case running == len(nodes):
			return PhaseRunning
		default:
			return PhaseStarting
		}
	}
	if stopped < len(nodes) {
		return PhaseStopping
	}
	if c.StopReason == reasonUnschedulable {
		return PhaseUnschedulable
	}
	return PhaseStopped
}
