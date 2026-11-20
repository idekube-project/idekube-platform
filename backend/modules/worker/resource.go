package worker

import (
	"context"
	"slices"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/db"
	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
)

// Resource is a kind of resource workers hold objects for, as the module
// that owns its rows answers for them.
type Resource struct {
	Kind string
	// Nudge makes the rows of worker among ids due again, e.g. because their
	// objects changed in the cluster.
	Nudge func(ctx context.Context, q db.DBTX, worker uuid.UUID, ids []string) error
	// Diff compares what worker's cluster holds, by id, with the rows of
	// worker: stale are the rows whose objects are missing, of another
	// generation or faring otherwise than the row says; orphans the ids no
	// row stands for.
	Diff func(ctx context.Context, q db.DBTX, worker uuid.UUID, seen map[string]*workerv1.ObjectStatus) (stale, orphans []string, err error)
	// Forget removes the rows of a worker removed with what it holds.
	Forget func(ctx context.Context, tx *db.Tx, worker uuid.UUID) error
	// Load is what the rows of each worker hold.
	Load func(ctx context.Context, q db.DBTX) (map[uuid.UUID]Load, error)
}

// Load is what a worker holds of a kind of resource.
type Load struct {
	// Rows, and those of them meant to run.
	Count, Running int64
	// What those meant to run use.
	CPUm    int64
	Devices map[string]int64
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
