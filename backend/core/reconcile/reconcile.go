// Package reconcile drives database rows to match the outside world, level-triggered.
//
// A row is due when reconcile_at has passed. A replica claims due rows by
// pushing reconcile_at into the future (a lease), acts outside of any
// transaction, then records the outcome. If the replica dies the lease expires
// and another one repeats the work, so handlers must be idempotent.
//
// The lease is also the fencing token: the outcome is recorded only while
// reconcile_at still holds it. Anything that touches reconcile_at meanwhile, a
// change of the row, a nudge or another replica's claim after the lease ran
// out, has already made the row due again, so the outcome is dropped.
//
// Rows belong to workers, and only a replica an agent of a row's worker is
// connected to can act on it: each replica claims the rows of the workers it
// holds.
//
// A reconciled table has the columns id, worker_id, generation,
// observed_generation, reconcile_at, deleted_at, phase and status_message.
package reconcile

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/logging"
	"github.com/idekube-project/idekube-platform/backend/core/safe"
	"github.com/idekube-project/idekube-platform/backend/core/text"
)

const (
	Topic = "reconcile"
	Lease = 60 * time.Second
	Retry = 10 * time.Second
	Poll  = 2 * time.Second
	Batch = 32
)

// Outcome is what a handler observed. A zero Requeue parks the row until its
// next change.
type Outcome struct {
	// Empty keeps the phase the row has.
	Phase   string
	Message string
	Requeue time.Duration
	// The external resource is gone: finalize the row.
	Gone bool
}

// Claimed is a row this replica holds the lease on.
type Claimed struct {
	ID         string
	Generation int32
	Phase      string
	Lease      time.Time
}

type Reconciler struct {
	Table string
	// Names the rows in metrics, e.g. "workspace".
	Kind string
	// Handle acts on the row; it reads what it needs by id itself.
	Handle func(ctx context.Context, row Claimed) (Outcome, error)
	// Finalize runs in the recording transaction once the resource is gone.
	Finalize func(ctx context.Context, tx *db.Tx, id string) error
	// Held lists the workers this replica reaches; only their rows are claimed.
	Held func() []uuid.UUID
	// Changed runs in the recording transaction when an outcome moves the
	// row to another phase, after it is recorded.
	Changed func(ctx context.Context, tx *db.Tx, id, from, to string) error

	pool *pgxpool.Pool
	wake chan struct{}
	log  *slog.Logger
}

// Bind gives the reconciler its database; called once at assembly.
func (r *Reconciler) Bind(pool *pgxpool.Pool) {
	r.pool = pool
	r.wake = make(chan struct{}, 1)
	r.log = logging.For("reconcile." + r.Table)
}

// Request marks a row as changed so that it is reconciled as soon as possible.
func Request(ctx context.Context, tx *db.Tx, table, id string, publish func(context.Context)) error {
	_, err := tx.Exec(ctx, fmt.Sprintf(
		"UPDATE %s SET generation = generation + 1, reconcile_at = now() WHERE id = $1",
		pgx.Identifier{table}.Sanitize()), id)
	tx.OnCommit(publish)
	return err
}

// Nudge makes rows of a worker due now, e.g. because their objects changed
// in the cluster. Other workers' rows are left alone.
func Nudge(ctx context.Context, q db.DBTX, table string, worker uuid.UUID, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	_, err := q.Exec(ctx, fmt.Sprintf(
		"UPDATE %s SET reconcile_at = now() WHERE id = ANY($1) AND worker_id = $2",
		pgx.Identifier{table}.Sanitize()), ids, worker)
	return err
}

// Wake makes Run look for due rows now instead of at the next poll.
func (r *Reconciler) Wake(context.Context) error {
	select {
	case r.wake <- struct{}{}:
	default:
	}
	return nil
}

// Claim takes the lease on up to Batch due rows of the workers this replica holds.
func (r *Reconciler) Claim(ctx context.Context) ([]Claimed, error) {
	held := r.Held()
	if len(held) == 0 {
		return nil, nil
	}
	table := pgx.Identifier{r.Table}.Sanitize()
	rows, err := r.pool.Query(ctx, fmt.Sprintf(`
		UPDATE %[1]s SET reconcile_at = now() + make_interval(secs => $2)
		WHERE id IN (
			SELECT id FROM %[1]s WHERE reconcile_at <= now() AND worker_id = ANY($3)
			ORDER BY reconcile_at LIMIT $1 FOR UPDATE SKIP LOCKED
		)
		RETURNING id, generation, phase, reconcile_at`, table), Batch, Lease.Seconds(), held)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Claimed, error) {
		var c Claimed
		err := row.Scan(&c.ID, &c.Generation, &c.Phase, &c.Lease)
		return c, err
	})
}

// Process handles one claimed row and records the outcome.
func (r *Reconciler) Process(ctx context.Context, row Claimed) error {
	var outcome Outcome
	err := safe.Do("reconcile", func() (err error) {
		outcome, err = r.Handle(ctx, row)
		return err
	})
	if err != nil {
		r.log.Error("reconcile failed", "id", row.ID, "error", err)
		message := text.Clip(err.Error(), 500)
		// What failed observed nothing: the phase stays whatever the row has
		// by now, e.g. what was recorded meanwhile without touching the lease.
		outcome = Outcome{Message: message, Requeue: Retry}
	}
	return r.record(ctx, row, outcome)
}

func (r *Reconciler) record(ctx context.Context, claimed Claimed, outcome Outcome) error {
	table := pgx.Identifier{r.Table}.Sanitize()
	return db.In(ctx, r.pool, func(tx *db.Tx) error {
		var held bool
		var phase string
		err := tx.QueryRow(ctx, fmt.Sprintf(
			"SELECT reconcile_at IS NOT DISTINCT FROM $2, phase FROM %s WHERE id = $1 FOR UPDATE", table),
			claimed.ID, claimed.Lease).Scan(&held, &phase)
		switch {
		case db.IsNotFound(err):
			return nil
		case err != nil:
			return err
		case !held:
			return nil
		}
		if outcome.Gone {
			return r.Finalize(ctx, tx, claimed.ID)
		}
		var requeue *float64
		if outcome.Requeue > 0 {
			seconds := outcome.Requeue.Seconds()
			requeue = &seconds
		}
		to := cmp.Or(outcome.Phase, phase)
		_, err = tx.Exec(ctx, fmt.Sprintf(`
			UPDATE %s SET phase = $2, status_message = $3, observed_generation = $4,
				reconcile_at = now() + make_interval(secs => $5)
			WHERE id = $1`, table),
			claimed.ID, to, outcome.Message, claimed.Generation, requeue)
		if err != nil || to == phase || r.Changed == nil {
			return err
		}
		return r.Changed(ctx, tx, claimed.ID, phase, to)
	})
}

// RunOnce claims due rows and handles them concurrently; it returns how many it claimed.
func (r *Reconciler) RunOnce(ctx context.Context) (int, error) {
	claimed, err := r.Claim(ctx)
	if err != nil {
		return 0, err
	}
	var wg sync.WaitGroup
	for _, row := range claimed {
		wg.Go(func() {
			if err := r.Process(ctx, row); err != nil {
				r.log.Error("recording the outcome failed", "id", row.ID, "error", err)
			}
		})
	}
	wg.Wait()
	return len(claimed), nil
}

// Count reports how many rows are in each phase.
func (r *Reconciler) Count(ctx context.Context) (map[string]int64, error) {
	rows, err := r.pool.Query(ctx, fmt.Sprintf("SELECT phase, count(*) FROM %s GROUP BY phase",
		pgx.Identifier{r.Table}.Sanitize()))
	if err != nil {
		return nil, err
	}
	counts := map[string]int64{}
	var phase string
	var n int64
	_, err = pgx.ForEachRow(rows, []any{&phase, &n}, func() error {
		counts[phase] = n
		return nil
	})
	return counts, err
}

// Run reconciles until ctx ends: whenever woken, and every Poll otherwise.
func (r *Reconciler) Run(ctx context.Context) {
	for ctx.Err() == nil {
		for {
			n, err := r.RunOnce(ctx)
			if err != nil && ctx.Err() == nil {
				r.log.Error("reconcile loop failed", "error", err)
			}
			if n < Batch {
				break
			}
		}
		select {
		case <-ctx.Done():
		case <-r.wake:
		case <-time.After(Poll):
		}
	}
}
