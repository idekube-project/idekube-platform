package worker

import (
	"context"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/worker"
)

// Resource is a kind of resource workers hold objects for, as the module
// that owns its rows answers for them.
type Resource struct {
	Kind string
	// Nudge makes the rows of worker among ids due again, e.g. because their
	// objects changed in the cluster.
	Nudge func(ctx context.Context, q db.DBTX, worker uuid.UUID, ids []string) error
	// NudgeAt schedules the rows of worker among ids due at a specific time,
	// e.g. to stagger CA rollovers. Optional; callers fall back to Nudge.
	NudgeAt func(ctx context.Context, q db.DBTX, worker uuid.UUID, ids []string, at time.Time) error
	// Diff compares what worker's cluster holds, by id, with the rows of
	// worker; features are the capabilities the reporting agent advertised.
	Diff func(ctx context.Context, q db.DBTX, worker uuid.UUID, seen map[string]*workerv1.ObjectStatus, features []worker.Feature) (Compared, error)
	// Version is a hash of what of the rows of a worker a snapshot is
	// compared with, which changes whenever that does.
	Version func(ctx context.Context, q db.DBTX, worker uuid.UUID, features []worker.Feature) (string, error)
	// Rows lists the rows of a worker.
	Rows func(ctx context.Context, q db.DBTX, worker uuid.UUID) ([]Held, error)
	// Detach preserves resources that outlive their worker before any
	// dependent resources are forgotten.
	Detach func(ctx context.Context, tx *db.Tx, worker uuid.UUID) error
	// Forget removes a row of a worker without its cluster removing what it
	// holds, as audited by actor, e.g. one being deleted on a worker that is
	// gone. It is not found when it is of another worker.
	Forget func(ctx context.Context, tx *db.Tx, actor *authz.Principal, worker uuid.UUID, id string) error
	// Load is what the rows of each worker hold.
	Load func(ctx context.Context, q db.DBTX) (map[uuid.UUID]Load, error)
	// LoadOne is what the rows of one worker hold; optional, falls back to Load.
	LoadOne func(ctx context.Context, q db.DBTX, worker uuid.UUID) (Load, error)
	// Drain moves this kind's resources off a worker (stopping workspaces or
	// archiving volumes), reporting how many still need work. Idempotent.
	Drain func(ctx context.Context, tx *db.Tx, worker uuid.UUID) (DrainResult, error)
}

// DrainResult is the progress of draining one kind of resource from a worker.
type DrainResult struct {
	// Resources still running, stopping, archiving or waiting to settle.
	Remaining int64
	// Set when draining this kind cannot finish (e.g. object storage unset).
	Blocked string
}

// Held is a row of a worker, as an administrator sees it.
type Held struct {
	Kind     string `json:"kind" enum:"workspace,volume"`
	ID       string `json:"id"`
	Name     string `json:"name"`
	Deleting bool   `json:"deleting" doc:"Deleted, and waiting for the worker's cluster to remove what it holds."`
}

// Compared is what a snapshot of a worker's cluster says of the rows of a kind.
type Compared struct {
	// Rows whose objects are missing, of an earlier generation, or faring
	// otherwise than the row says.
	Stale []string
	// Ids no row stands for.
	Orphans []string
	// Rows whose objects are of a later generation than the row: the
	// database went back, e.g. was restored.
	Ahead []string
	// Rows whose objects held data and are missing: they are stale too.
	Lost []string
}

// Compare is the comparison every kind makes: a row is current when its
// objects are held, of its generation and faring as current says.
func Compare(seen map[string]*workerv1.ObjectStatus, rows []Row, current func(Row, *workerv1.ObjectStatus) bool) Compared {
	var out Compared
	known := make(map[string]bool, len(rows))
	for _, row := range rows {
		known[row.ID] = true
		status := seen[row.ID]
		if status != nil && !status.GetExternal() && status.Generation > uint64(row.Generation) {
			out.Ahead = append(out.Ahead, row.ID)
		}
		if !current(row, status) {
			out.Stale = append(out.Stale, row.ID)
			if row.Kept && status == nil && !row.Deleted {
				out.Lost = append(out.Lost, row.ID)
			}
		}
	}
	for id, status := range seen {
		if !known[id] && !status.GetExternal() {
			out.Orphans = append(out.Orphans, id)
		}
	}
	return out
}

// Row is a reconciled row as a snapshot is compared with it.
type Row struct {
	ID         string
	Generation int64
	Phase      string
	Deleted    bool
	// Whether it should run, for kinds that may be stopped.
	Running bool
	// Whether its objects held data once, which is gone with them.
	Kept bool
}

type podLimits struct {
	cpu, memory int64
}

// Load is what a worker holds of a kind of resource.
type Load struct {
	// Rows, and those of them meant to run.
	Count, Running int64
	// What those meant to run use.
	CPUm, MemoryMB int64
	// Overcommit is applied and rounded per pod, using the current worker config.
	pods map[podLimits]int64
	// Total volume storage placed on the worker, in MiB.
	StorageMB int64
	Devices   map[string]int64
}

// AddPods records a group of running pods with equal limits.
func (l *Load) AddPods(cpu, memory, count int64) {
	if count == 0 {
		return
	}
	if l.pods == nil {
		l.pods = make(map[podLimits]int64)
	}
	limits := podLimits{cpu: cpu, memory: memory}
	l.pods[limits] += count
	l.Running += count
	l.CPUm += cpu * count
	l.MemoryMB += memory * count
}

// Resource adds a kind of resource; called at assembly only. Workers are
// forgotten in the order kinds were added: a kind whose rows reference
// another's comes first.
func (w *Workers) Resource(r Resource) {
	w.resources = append(w.resources, r)
}

func (w *Workers) resource(kind string) (Resource, bool) {
	i := slices.IndexFunc(w.resources, func(r Resource) bool { return r.Kind == kind })
	if i < 0 {
		return Resource{}, false
	}
	return w.resources[i], true
}

// byKind groups the ids of objects by their kind.
func byKind(objects []*workerv1.Object) map[string][]string {
	out := map[string][]string{}
	for _, o := range objects {
		out[o.Kind] = append(out[o.Kind], o.Id)
	}
	return out
}

// loads is what every worker holds, by kind.
func (w *Workers) loads(ctx context.Context, q db.DBTX) (map[string]map[uuid.UUID]Load, error) {
	out := map[string]map[uuid.UUID]Load{}
	for _, r := range w.resources {
		load, err := r.Load(ctx, q)
		if err != nil {
			return nil, err
		}
		out[r.Kind] = load
	}
	return out, nil
}

// loadOf is what one worker holds of one kind.
func (w *Workers) loadOf(ctx context.Context, q db.DBTX, kind string, id uuid.UUID) (Load, error) {
	r, ok := w.resource(kind)
	if !ok {
		return Load{}, nil
	}
	if r.LoadOne != nil {
		return r.LoadOne(ctx, q, id)
	}
	all, err := r.Load(ctx, q)
	if err != nil {
		return Load{}, err
	}
	return all[id], nil
}

// loadsOf is what one worker holds, by kind.
func (w *Workers) loadsOf(ctx context.Context, q db.DBTX, id uuid.UUID) (map[string]Load, error) {
	out := make(map[string]Load, len(w.resources))
	for _, r := range w.resources {
		var load Load
		var err error
		if r.LoadOne != nil {
			load, err = r.LoadOne(ctx, q, id)
		} else {
			var all map[uuid.UUID]Load
			all, err = r.Load(ctx, q)
			load = all[id]
		}
		if err != nil {
			return nil, err
		}
		out[r.Kind] = load
	}
	return out, nil
}
