// Package reconcile drives database rows to match the outside world, level-triggered.
//
// A row is due when reconcile_at has passed. A replica claims due rows: it
// takes a lease on each (lease_until), counts the claim (claims, the fencing
// token) and clears reconcile_at, acts outside of any transaction, then
// records the outcome. The work loop (core/work) renews the lease while the
// handler runs; if the replica dies the lease expires and another one repeats
// the work, so handlers must be idempotent.
//
// The outcome is recorded only while the row's claims still match. A change
// of the row (a new generation, made due by a trigger) or a nudge
// (reconcile_at = now()) makes the row due again without touching the lease:
// the holder then drops its outcome and lets the row go, for whoever claims
// it next to act on what it is now.
//
// A failure keeps the row's phase and says why in status_code and a message
// that may be shown; the cause goes to the log. The row is tried again with
// an exponential backoff, also when the failure is permanent, so that what
// a fix or a change makes possible is not left waiting.
//
// Rows belong to workers, and only a replica an agent of a row's worker is
// connected to can act on it: each replica claims the rows of the workers it
// holds.
//
// A reconciled table has the columns id, worker_id, generation,
// observed_generation, reconcile_at, lease_until, claims, failures,
// deleted_at, phase, status_code and status_message, and the
// reconcile_requested trigger.
package reconcile

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"slices"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	otelcodes "go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/logging"
	"github.com/idekube-project/idekube-platform/backend/core/safe"
	"github.com/idekube-project/idekube-platform/backend/core/text"
	"github.com/idekube-project/idekube-platform/backend/core/work"
	"github.com/idekube-project/idekube-platform/backend/worker/link"
)

const (
	Topic = "reconcile"
	Lease = 60 * time.Second
	Retry = 10 * time.Second
	Batch = 64

	// How long a handler may run, whatever its lease.
	timeout      = 2 * time.Minute
	firstBackoff = 5 * time.Second
	maxBackoff   = 5 * time.Minute
	// Short jittered retry window for transient worker link busy responses so
	// burst reconciliation does not stall on the 5s general failure backoff.
	busyRetryMin = 250 * time.Millisecond
	busyRetryMax = time.Second
)

// OutcomeAction classifies the explicit disposition of a reconcile Outcome.
type OutcomeAction uint8

const (
	ActionRecord   OutcomeAction = iota // record observed phase and park row
	ActionRequeue                       // record observed phase and re-check after Requeue
	ActionFinalize                      // external resource is gone; finalize row
)

// Outcome is what a handler observed. A zero Requeue parks the row until its
// next change.
type Outcome struct {
	// Empty keeps the phase the row has.
	Phase   string
	Message string
	// Operator evidence goes only to Recorded, never the public status message.
	Diagnostic string
	Requeue    time.Duration
	// The external resource is gone: finalize the row.
	Gone bool
}

// Action returns the unambiguous scheduling disposition of o.
// Gone always wins over Requeue/Phase.
func (o Outcome) Action() OutcomeAction {
	switch {
	case o.Gone:
		return ActionFinalize
	case o.Requeue > 0:
		return ActionRequeue
	default:
		return ActionRecord
	}
}

// RecordOutcome constructs an Outcome that records phase/message and parks the row.
func RecordOutcome(phase, message string) Outcome {
	return Outcome{Phase: phase, Message: message}
}

// RequeueOutcome constructs an Outcome that records phase/message and re-checks after wait.
func RequeueOutcome(phase, message string, wait time.Duration) Outcome {
	return Outcome{Phase: phase, Message: message, Requeue: wait}
}

// FinalizeOutcome constructs an Outcome signaling the external resource is gone.
func FinalizeOutcome() Outcome {
	return Outcome{Gone: true}
}

// rowLeaseState classifies the scheduling state of a reconciled row from
// (claims == claimed.Claims, reconcile_at IS NOT NULL).
type rowLeaseState uint8

const (
	rowLeaseLost   rowLeaseState = iota // another replica took over (claims mismatch)
	rowLeased                           // still exclusively leased by this claim
	rowLeasedDirty                      // still leased, but changed/nudged mid-flight (reconcile_at IS NOT NULL)
)

func classifyRowLease(claims, expectedClaims int32, due bool) rowLeaseState {
	if claims != expectedClaims {
		return rowLeaseLost
	}
	if due {
		return rowLeasedDirty
	}
	return rowLeased
}

// Claimed is a row this replica holds the lease on.
type Claimed struct {
	ID         string
	Generation int32
	Phase      string
	// The claim's fencing token.
	Claims int32

	outcome Outcome
}

type Reconciler struct {
	Table string
	// Names the rows in metrics, e.g. "workspace".
	Kind string
	// Handle acts on the row; it reads what it needs by id itself.
	Handle func(ctx context.Context, row Claimed) (Outcome, error)
	// Finalize runs in the recording transaction once the resource is gone.
	Finalize func(ctx context.Context, tx *db.Tx, id string) error
	// Held lists the workers this replica reaches for rows of Kind; only
	// their rows are claimed.
	Held func(kind string) []uuid.UUID
	// Changed runs in the recording transaction when an outcome moves the
	// row to another phase, after it is recorded.
	Changed func(ctx context.Context, tx *db.Tx, id, from, to string) error
	// Recorded runs in the recording transaction after every outcome that
	// is recorded, with the phase it left the row in: what was observed is
	// of the spec the row asks for now.
	Recorded func(ctx context.Context, tx *db.Tx, id, phase, diagnostic string) error
	// Concurrency overrides the default Batch slot count when non-nil and
	// returning a positive value; read dynamically as slots are filled.
	Concurrency func() int

	pool       *pgxpool.Pool
	readPool   atomic.Pointer[pgxpool.Pool]
	errors     *apierr.Errors
	loop       *work.Loop[*Claimed]
	log        *slog.Logger
	busyJitter func() time.Duration
}

// Bind gives the reconciler its database and what errors mean; called once
// at assembly.
func (r *Reconciler) Bind(pool *pgxpool.Pool, errs *apierr.Errors) {
	r.pool, r.errors = pool, errs
	r.readPool.Store(pool)
	r.log = logging.For("reconcile." + r.Table)
	r.loop = work.New("reconcile."+r.Table, work.Queue[*Claimed](r), r.slots, Lease,
		func(*Claimed) time.Duration { return timeout })
}

// SetConcurrency configures a dynamic batch concurrency function. Passing nil
// restores the default Batch concurrency.
func (r *Reconciler) SetConcurrency(fn func() int) {
	r.Concurrency = fn
}

func (r *Reconciler) slots() int {
	if r.Concurrency != nil {
		if n := r.Concurrency(); n > 0 {
			return n
		}
	}
	return Batch
}

// SetReadPool configures the pool read-only queries such as Count read from.
// Passing nil falls back to the primary pool.
func (r *Reconciler) SetReadPool(pool *pgxpool.Pool) {
	if pool == nil {
		pool = r.pool
	}
	r.readPool.Store(pool)
}

func (r *Reconciler) queryPool() *pgxpool.Pool {
	if rp := r.readPool.Load(); rp != nil {
		return rp
	}
	return r.pool
}

// Request marks a row as changed: its next generation, which a trigger makes
// due at once, leaving any lease on the row alone.
func Request(ctx context.Context, tx *db.Tx, table, id string, publish func(context.Context)) error {
	_, err := tx.Exec(ctx, fmt.Sprintf("UPDATE %s SET generation = generation + 1 WHERE id = $1",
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
func (r *Reconciler) Wake(ctx context.Context) error { return r.loop.Wake(ctx) }

func claimQuery(table string) string {
	sanitized := pgx.Identifier{table}.Sanitize()
	return fmt.Sprintf(`
		UPDATE %[1]s SET lease_until = now() + make_interval(secs => $2), claims = claims + 1, reconcile_at = NULL
		WHERE id IN (
			SELECT id FROM %[1]s
			WHERE worker_id = ANY($3)
			  AND (lease_until IS NOT NULL OR reconcile_at IS NOT NULL)
			  AND (lease_until IS NULL AND reconcile_at <= now() OR lease_until < now())
			ORDER BY coalesce(lease_until, reconcile_at) LIMIT $1 FOR UPDATE SKIP LOCKED
		)
		RETURNING id, generation, phase, claims`, sanitized)
}

// Claim takes the lease on up to n due rows of the workers this replica
// holds, or rows whose lease ran out.
func (r *Reconciler) Claim(ctx context.Context, n int) ([]*Claimed, error) {
	held := r.Held(r.Kind)
	if len(held) == 0 {
		return nil, nil
	}
	rows, err := r.pool.Query(ctx, claimQuery(r.Table), n, Lease.Seconds(), held)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (*Claimed, error) {
		c := &Claimed{}
		return c, row.Scan(&c.ID, &c.Generation, &c.Phase, &c.Claims)
	})
}

func tokens(rows []*Claimed) (ids []string, claims []int32) {
	sorted := slices.Clone(rows)
	slices.SortFunc(sorted, func(a, b *Claimed) int {
		if c := cmp.Compare(a.ID, b.ID); c != 0 {
			return c
		}
		return cmp.Compare(a.Claims, b.Claims)
	})
	ids, claims = make([]string, len(sorted)), make([]int32, len(sorted))
	for i, c := range sorted {
		ids[i], claims[i] = c.ID, c.Claims
	}
	return ids, claims
}

func renewQuery(table string) string {
	sanitized := pgx.Identifier{table}.Sanitize()
	return fmt.Sprintf(`
		UPDATE %[1]s SET lease_until = now() + make_interval(secs => $3)
		FROM unnest($1::text[], $2::int[]) AS held(id, claims)
		WHERE %[1]s.id = held.id AND %[1]s.claims = held.claims AND %[1]s.lease_until IS NOT NULL
		RETURNING %[1]s.id`, sanitized)
}

func releaseQuery(table string) string {
	sanitized := pgx.Identifier{table}.Sanitize()
	return fmt.Sprintf(`
		UPDATE %[1]s SET lease_until = NULL, reconcile_at = coalesce(%[1]s.reconcile_at, now())
		FROM unnest($1::text[], $2::int[]) AS held(id, claims)
		WHERE %[1]s.id = held.id AND %[1]s.claims = held.claims AND %[1]s.lease_until IS NOT NULL`, sanitized)
}

// Renew extends the leases of rows being handled. Requiring lease_until IS NOT
// NULL prevents a concurrent renewal from re-stamping a row whose lease was
// just cleared by Record or Release while claims stayed unchanged.
func (r *Reconciler) Renew(ctx context.Context, held []*Claimed) ([]*Claimed, error) {
	if len(held) == 0 {
		return nil, nil
	}
	ids, claims := tokens(held)
	rows, err := r.pool.Query(ctx, renewQuery(r.Table), ids, claims, Lease.Seconds())
	if err != nil {
		return nil, err
	}
	still := make(map[string]struct{}, len(held))
	var id string
	if _, err := pgx.ForEachRow(rows, []any{&id}, func() error {
		still[id] = struct{}{}
		return nil
	}); err != nil {
		return nil, err
	}
	kept := make([]*Claimed, 0, len(still))
	for _, c := range held {
		if _, ok := still[c.ID]; ok {
			kept = append(kept, c)
		}
	}
	return kept, nil
}

// Release lets rows a stopping replica cut short go, due at once.
func (r *Reconciler) Release(ctx context.Context, rows []*Claimed) error {
	if len(rows) == 0 {
		return nil
	}
	ids, claims := tokens(rows)
	_, err := r.pool.Exec(ctx, releaseQuery(r.Table), ids, claims)
	return err
}

func (r *Reconciler) Key(c *Claimed) string { return c.ID }

// Do runs the handler inside an OpenTelemetry span so worker link calls inherit
// the reconcile trace context.
func (r *Reconciler) Do(ctx context.Context, c *Claimed) (err error) {
	name := "reconcile"
	if r.Kind != "" {
		name += "." + r.Kind
	}
	ctx, span := otel.Tracer("idekube").Start(ctx, name,
		trace.WithAttributes(
			attribute.String("reconcile.table", r.Table),
			attribute.String("reconcile.kind", r.Kind),
			attribute.String("reconcile.id", c.ID),
			attribute.Int("reconcile.generation", int(c.Generation)),
			attribute.String("reconcile.phase", c.Phase),
		),
	)
	defer func() {
		if err != nil {
			span.RecordError(err)
			span.SetStatus(otelcodes.Error, err.Error())
		} else if c.outcome.Phase != "" {
			span.SetAttributes(attribute.String("reconcile.outcome_phase", c.outcome.Phase))
		}
		span.End()
	}()
	c.outcome, err = r.Handle(ctx, *c)
	return err
}

// Backoff is how long a row that failed failures times in a row waits.
func Backoff(failures int32) time.Duration {
	return min(firstBackoff<<min(max(failures-1, 0), 16), maxBackoff)
}

func defaultBusyRetry() time.Duration {
	span := int64(busyRetryMax - busyRetryMin + 1)
	return busyRetryMin + time.Duration(rand.Int64N(span))
}

func (r *Reconciler) retryDelay(failures int32, retryAfter int, err error) time.Duration {
	if errors.Is(err, link.ErrBusy) {
		if r.busyJitter != nil {
			return r.busyJitter()
		}
		return defaultBusyRetry()
	}
	return max(Backoff(failures+1), time.Duration(retryAfter)*time.Second)
}

// Record keeps what the handler observed, or why it failed, while the row
// is still this claim's and nothing made it due meanwhile.
func (r *Reconciler) Record(ctx context.Context, claimed *Claimed, failed error) error {
	table := pgx.Identifier{r.Table}.Sanitize()
	return db.In(ctx, r.pool, func(tx *db.Tx) error {
		var claims, failures int32
		var due bool
		var phase string
		err := tx.QueryRow(ctx, fmt.Sprintf(
			"SELECT claims, reconcile_at IS NOT NULL, phase, failures FROM %s WHERE id = $1 FOR NO KEY UPDATE", table),
			claimed.ID).Scan(&claims, &due, &phase, &failures)
		if db.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		switch classifyRowLease(claims, claimed.Claims, due) {
		case rowLeaseLost:
			// Another replica took the row over.
			return nil
		case rowLeasedDirty:
			// Changed or nudged meanwhile: what was observed may be stale.
			// Release the lease and wake the loop immediately so the row does not wait for Poll.
			if _, err := tx.Exec(ctx, fmt.Sprintf("UPDATE %s SET lease_until = NULL WHERE id = $1", table), claimed.ID); err != nil {
				return err
			}
			if r.loop != nil {
				tx.OnCommit(func(ctx context.Context) { _ = r.loop.Wake(ctx) })
			}
			return nil
		case rowLeased:
		}
		if failed != nil {
			return r.failed(ctx, tx, claimed, failures, failed)
		}
		outcome := claimed.outcome
		switch outcome.Action() {
		case ActionFinalize:
			return r.Finalize(ctx, tx, claimed.ID)
		case ActionRecord, ActionRequeue:
			var requeue *float64
			if outcome.Action() == ActionRequeue {
				seconds := outcome.Requeue.Seconds()
				requeue = &seconds
			}
			to := cmp.Or(outcome.Phase, phase)
			_, err = tx.Exec(ctx, fmt.Sprintf(`
				UPDATE %s SET phase = $2, status_code = '', status_message = $3, observed_generation = $4, failures = 0,
					lease_until = NULL, reconcile_at = now() + make_interval(secs => $5)
				WHERE id = $1`, table),
				claimed.ID, to, text.Clip(outcome.Message, 500), claimed.Generation, requeue)
			if err != nil {
				return err
			}
			if r.Recorded != nil {
				if err := r.Recorded(ctx, tx, claimed.ID, to, outcome.Diagnostic); err != nil {
					return err
				}
			}
			if to == phase || r.Changed == nil {
				return nil
			}
			return r.Changed(ctx, tx, claimed.ID, phase, to)
		default:
			return nil
		}
	})
}

// failed keeps the phase, says why in what may be shown, and tries again
// after a backoff. A permanent failure parks the row instead, as trying
// again cannot help: it is looked at when it changes, or when a snapshot of
// its worker's cluster finds it otherwise than it says, as that worker's
// agents connect and every few minutes.
func (r *Reconciler) failed(ctx context.Context, tx *db.Tx, claimed *Claimed, failures int32, err error) error {
	f := r.errors.Classify(err)
	var wait *float64
	if !f.Permanent {
		seconds := r.retryDelay(failures, f.RetryAfter, err).Seconds()
		wait = &seconds
	}
	if f.Fault {
		r.log.Error("reconcile failed", "id", claimed.ID, "failures", failures+1, "error", err)
	} else {
		r.log.Warn("reconcile failed", "id", claimed.ID, "failures", failures+1, "error", err)
	}
	_, err = tx.Exec(ctx, fmt.Sprintf(`
		UPDATE %s SET status_code = $2, status_message = $3, failures = failures + 1,
			lease_until = NULL, reconcile_at = now() + make_interval(secs => $4)
		WHERE id = $1`, pgx.Identifier{r.Table}.Sanitize()),
		claimed.ID, f.Code, text.Clip(f.Message, 500), wait)
	return err
}

// Process handles one claimed row and records the outcome, as the loop does.
func (r *Reconciler) Process(ctx context.Context, row *Claimed) error {
	return r.Record(ctx, row, safe.Do("reconcile", func() error { return r.Do(ctx, row) }))
}

// RunOnce claims due rows and handles them concurrently; it returns how many it claimed.
func (r *Reconciler) RunOnce(ctx context.Context) (int, error) {
	return r.loop.RunOnce(ctx)
}

// Run reconciles until ctx ends: whenever woken, and every poll otherwise;
// rows in flight then get a grace period and are let go.
func (r *Reconciler) Run(ctx context.Context) {
	r.loop.Run(ctx)
}

// Count reports how many rows are in each phase.
func (r *Reconciler) Count(ctx context.Context) (map[string]int64, error) {
	rows, err := r.queryPool().Query(ctx, fmt.Sprintf("SELECT phase, count(*) FROM %s GROUP BY phase",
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
