package workspace

import (
	"testing"
	"time"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/modules/workspace/store"
)

func TestWorkspaceStateTransitions(t *testing.T) {
	now := time.Now()
	var w store.Workspace
	applyCreateState(&w, true, now, "tok-a", "tok-b")
	if Desired(w.Desired) != DesiredRunning || Phase(w.Phase) != PhaseStarting || w.StartedAt == nil {
		t.Fatalf("unexpected create-running state: %+v", w)
	}

	applyDeleteState(&w, now)
	if w.DeletedAt == nil || Desired(w.Desired) != DesiredStopped {
		t.Fatalf("delete must clear desired to stopped: desired=%q deleted_at=%v", w.Desired, w.DeletedAt)
	}
	if got := nextConvergePhase(w); got != PhaseDeleting {
		t.Fatalf("nextConvergePhase(deleted) = %q, want %q", got, PhaseDeleting)
	}

	if !shouldCloseUsageSession(PhaseRunning, PhaseDeleting) {
		t.Fatal("running -> deleting must close usage session")
	}
	if shouldCloseUsageSession(PhaseStarting, PhaseStopping) {
		t.Fatal("starting -> stopping must not close usage session")
	}

	out := reconcileStoppedOutcome(workerv1.Phase_PHASE_FAILED, "pod stuck")
	if out.Phase != string(PhaseFailed) || out.Message != "pod stuck" || out.Requeue <= 0 {
		t.Fatalf("reconcileStoppedOutcome(FAILED) = %+v", out)
	}
	out = reconcileStoppedOutcome(workerv1.Phase_PHASE_STOPPED, "")
	if out.Phase != string(PhaseStopped) || out.Requeue != 0 {
		t.Fatalf("reconcileStoppedOutcome(STOPPED) = %+v", out)
	}
}
