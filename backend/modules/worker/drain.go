package worker

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/audit"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	"github.com/idekube-project/idekube-platform/backend/modules/worker/store"
	"github.com/idekube-project/idekube-platform/backend/worker"
)

const (
	drainJob         = "worker.drain"
	drainPoll        = 5 * time.Second
	drainMaxAttempts = 5
)

// DrainStatus records the progress or outcome of draining a worker.
type DrainStatus struct {
	Phase               string     `json:"phase,omitempty" enum:",evicting,archiving,done,failed"`
	StartedAt           *time.Time `json:"started_at,omitempty"`
	FinishedAt          *time.Time `json:"finished_at,omitempty"`
	WorkspacesRemaining int64      `json:"workspaces_remaining"`
	VolumesRemaining    int64      `json:"volumes_remaining"`
	Error               string     `json:"error,omitempty"`
}

func drainStatusOf(raw json.RawMessage) (*DrainStatus, error) {
	if len(raw) == 0 || string(raw) == "{}" || string(raw) == "null" {
		return nil, nil
	}
	var s DrainStatus
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil, err
	}
	if s.Phase == "" {
		return nil, nil
	}
	return &s, nil
}

func (w *Workers) startDrain(ctx context.Context, tx *db.Tx, actor *authz.Principal, id uuid.UUID) (WorkerOut, error) {
	q := store.New(tx)
	row, err := q.LockWorker(ctx, id)
	if db.IsNotFound(err) {
		return WorkerOut{}, apierr.NotFound("not_found", "worker not found")
	}
	if err != nil {
		return WorkerOut{}, err
	}
	switch {
	case row.State == "draining":
		return WorkerOut{}, apierr.Conflict("worker_draining", "the worker is already draining")
	case row.State != "maintenance":
		return WorkerOut{}, apierr.Conflict("worker_not_in_maintenance",
			"put the worker in maintenance before draining it")
	case row.MaintenanceReason != "":
		return WorkerOut{}, apierr.Conflict("worker_held_for_safety",
			"the worker is held for safety; resolve the issue and resume it before draining")
	}
	found, err := w.find(ctx, tx, id)
	if err != nil {
		return WorkerOut{}, err
	}
	connected := false
	for _, a := range found.agents {
		if !a.Connected {
			continue
		}
		connected = true
		if a.WorkerAgent.Maintenance != "" && a.WorkerAgent.Maintenance != worker.ManualMaintenance {
			return WorkerOut{}, apierr.Conflict("worker_held_for_safety",
				"an agent holds the cluster for safety; resolve the issue and resume before draining")
		}
	}
	if !found.Online || !connected {
		return WorkerOut{}, apierr.Conflict("worker_offline", "the worker must be online to drain")
	}
	now := time.Now().UTC()
	status := DrainStatus{
		Phase:               "evicting",
		StartedAt:           &now,
		WorkspacesRemaining: found.running,
		VolumesRemaining:    found.volumes,
	}
	raw, err := json.Marshal(status)
	if err != nil {
		return WorkerOut{}, err
	}
	if _, err := q.StartDrain(ctx, store.StartDrainParams{ID: id, DrainStatus: raw}); err != nil {
		if db.IsNotFound(err) {
			return WorkerOut{}, apierr.Conflict("worker_not_in_maintenance",
				"put the worker in maintenance before draining it")
		}
		return WorkerOut{}, err
	}
	if _, err := w.d.Jobs.Enqueue(ctx, tx, drainJob, map[string]uuid.UUID{"worker_id": id},
		jobs.Options{Key: drainJob + ":" + id.String(), Actor: actor}); err != nil {
		return WorkerOut{}, err
	}
	if err := w.d.Audit.Record(ctx, tx, actor, "worker.drain", id.String(), audit.Detail{"name": row.Name}); err != nil {
		return WorkerOut{}, err
	}
	tx.OnCommit(w.d.Bus.PublishAfter(topic))
	updated, err := w.find(ctx, tx, id)
	if err != nil {
		return WorkerOut{}, err
	}
	return w.out(updated)
}

type drainOps struct {
	inTx      func(ctx context.Context, fn func(tx *db.Tx) error) error
	lock      func(ctx context.Context, tx *db.Tx, id uuid.UUID) (state string, raw []byte, found bool, err error)
	setStatus func(ctx context.Context, tx *db.Tx, id uuid.UUID, raw []byte) error
	finish    func(ctx context.Context, tx *db.Tx, id uuid.UUID, raw []byte) error
	enqueue   func(ctx context.Context, tx *db.Tx, id uuid.UUID, runAt time.Time) error
}

func (w *Workers) pgDrainOps() drainOps {
	return drainOps{
		inTx: func(ctx context.Context, fn func(tx *db.Tx) error) error {
			return db.In(ctx, w.d.Pool, fn)
		},
		lock: func(ctx context.Context, tx *db.Tx, id uuid.UUID) (string, []byte, bool, error) {
			row, err := store.New(tx).LockWorker(ctx, id)
			if db.IsNotFound(err) {
				return "", nil, false, nil
			}
			if err != nil {
				return "", nil, false, err
			}
			return row.State, row.DrainStatus, true, nil
		},
		setStatus: func(ctx context.Context, tx *db.Tx, id uuid.UUID, raw []byte) error {
			return store.New(tx).SetDrainStatus(ctx, store.SetDrainStatusParams{ID: id, DrainStatus: raw})
		},
		finish: func(ctx context.Context, tx *db.Tx, id uuid.UUID, raw []byte) error {
			if err := store.New(tx).FinishDrain(ctx, store.FinishDrainParams{ID: id, DrainStatus: raw}); err != nil {
				return err
			}
			tx.OnCommit(w.d.Bus.PublishAfter(topic))
			return nil
		},
		enqueue: func(ctx context.Context, tx *db.Tx, id uuid.UUID, runAt time.Time) error {
			_, err := w.d.Jobs.Enqueue(ctx, tx, drainJob, map[string]uuid.UUID{"worker_id": id},
				jobs.Options{Key: drainJob + ":" + id.String(), RunAt: runAt})
			return err
		},
	}
}

func (w *Workers) classify(err error) apierr.Failure {
	if w.d != nil && w.d.Errors != nil {
		return w.d.Errors.Classify(err)
	}
	return apierr.NewErrors().Classify(err)
}

func (w *Workers) runDrain(ctx context.Context, job *jobs.Job) error {
	return w.runDrainWith(ctx, job, w.pgDrainOps())
}

func (w *Workers) runDrainWith(ctx context.Context, job *jobs.Job, ops drainOps) error {
	payload, err := jobs.Decode[struct {
		WorkerID uuid.UUID `json:"worker_id"`
	}](job)
	if err != nil || payload.WorkerID == uuid.Nil {
		return apierr.Permanent(fmt.Errorf("no worker named for drain: %w", err))
	}
	id := payload.WorkerID
	var final DrainStatus
	var acted bool
	err = ops.inTx(ctx, func(tx *db.Tx) error {
		state, rawStatus, found, err := ops.lock(ctx, tx, id)
		if err != nil || !found || state != "draining" {
			return err
		}
		acted = true
		status, err := drainStatusOf(rawStatus)
		if err != nil {
			return err
		}
		if status == nil {
			now := time.Now().UTC()
			status = &DrainStatus{StartedAt: &now}
		}
		finish := func(phase, errMsg string) error {
			now := time.Now().UTC()
			status.Phase, status.Error, status.FinishedAt = phase, errMsg, &now
			raw, err := json.Marshal(status)
			if err != nil {
				return err
			}
			if err := ops.finish(ctx, tx, id, raw); err != nil {
				return err
			}
			final = *status
			return nil
		}
		step := func(phase string) error {
			status.Phase, status.Error = phase, ""
			raw, err := json.Marshal(status)
			if err != nil {
				return err
			}
			if err := ops.setStatus(ctx, tx, id, raw); err != nil {
				return err
			}
			final = *status
			return ops.enqueue(ctx, tx, id, time.Now().Add(drainPoll))
		}

		// Step 1: stop all running workspaces and wait until every workspace is stopped.
		if wsRes, ok := w.resource(worker.Workspace); ok && wsRes.Drain != nil {
			res, err := wsRes.Drain(ctx, tx, id)
			if err != nil {
				return err
			}
			status.WorkspacesRemaining = res.Remaining
			if res.Blocked != "" {
				return finish("failed", res.Blocked)
			}
			if res.Remaining > 0 {
				return step("evicting")
			}
		} else {
			status.WorkspacesRemaining = 0
		}

		// Step 2: once workspaces have stopped, archive all ready volumes.
		if volRes, ok := w.resource(worker.Volume); ok && volRes.Drain != nil {
			res, err := volRes.Drain(ctx, tx, id)
			if err != nil {
				return err
			}
			status.VolumesRemaining = res.Remaining
			if res.Blocked != "" {
				return finish("failed", res.Blocked)
			}
			if res.Remaining > 0 {
				return step("archiving")
			}
		} else {
			status.VolumesRemaining = 0
		}

		return finish("done", "")
	})
	if err != nil {
		// Never leave the worker wedged in `draining` when an error is permanent
		// or this was the last retry attempt: return it to `maintenance` in a fresh
		// transaction with the failure recorded.
		f := w.classify(err)
		if f.Permanent || int(job.Attempt) >= drainMaxAttempts {
			_ = failDrain(ctx, ops, id, f.Message)
			return apierr.Permanent(err)
		}
		return err
	}
	if !acted {
		return nil
	}
	job.Result = map[string]any{
		"worker_id":            id.String(),
		"phase":                final.Phase,
		"workspaces_remaining": final.WorkspacesRemaining,
		"volumes_remaining":    final.VolumesRemaining,
		"error":                final.Error,
	}
	return nil
}

func failDrain(ctx context.Context, ops drainOps, id uuid.UUID, msg string) error {
	return ops.inTx(ctx, func(tx *db.Tx) error {
		state, rawStatus, found, err := ops.lock(ctx, tx, id)
		if err != nil || !found || state != "draining" {
			return err
		}
		status, err := drainStatusOf(rawStatus)
		if err != nil || status == nil {
			now := time.Now().UTC()
			status = &DrainStatus{StartedAt: &now}
		}
		now := time.Now().UTC()
		status.Phase, status.Error, status.FinishedAt = "failed", msg, &now
		raw, err := json.Marshal(status)
		if err != nil {
			return err
		}
		return ops.finish(ctx, tx, id, raw)
	})
}
