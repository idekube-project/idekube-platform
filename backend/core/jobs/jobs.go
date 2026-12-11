// Package jobs runs background work durably: a queue in PostgreSQL that every
// replica draws from, and schedules that put work on it periodically.
//
// A replica claims a due job by taking a lease on it and renews the lease
// while the job runs. If the replica dies the lease expires and another one
// runs the job again, so a job must be idempotent. The attempt count is the
// fencing token of a claim: a replica that lost its lease cannot record an
// outcome over the claim that replaced it. A failed attempt is retried with
// exponential backoff until the kind's attempts are spent.
//
// Schedules need no leader: advancing a schedule and enqueueing its run happen
// in one transaction on a locked row, and a schedule's run holds a unique key
// while it is unfinished, so it never runs twice at once.
package jobs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	otelcodes "go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"

	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/logging"
	"github.com/idekube-project/idekube-platform/backend/core/safe"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
	"github.com/idekube-project/idekube-platform/backend/core/text"
	"github.com/idekube-project/idekube-platform/backend/core/work"
)

const (
	Topic = "jobs"
	// Published when a running job is cancelled, for its replica to stop it.
	CheckTopic = "jobs.check"
	Poll       = 10 * time.Second
	Lease      = 30 * time.Second

	// Priority lanes for Kind.Priority and Options.Priority; higher runs first.
	PriorityLow      = -10
	PriorityDefault  = 0
	PriorityHigh     = 10
	PriorityCritical = 20

	pruneInterval         = time.Minute
	pruneBatch            = 5000
	defaultAttempts       = 5
	defaultTimeout        = 10 * time.Minute
	firstBackoff          = 10 * time.Second
	maxBackoff            = time.Hour
	maxError              = 4000
	traceparentPayloadKey = "_traceparent"
)

// Status is the explicit lifecycle state of a durable job row.
type Status string

const (
	StatusQueued    Status = "queued"
	StatusRunning   Status = "running"
	StatusSucceeded Status = "succeeded"
	StatusFailed    Status = "failed"
	StatusCancelled Status = "cancelled"
)

// IsTerminal reports whether the job has finished and will no longer run
// unless explicitly retried.
func (s Status) IsTerminal() bool {
	return s == StatusSucceeded || s == StatusFailed || s == StatusCancelled
}

// CanTransition reports whether moving a job from s to next is a valid
// lifecycle transition.
func (s Status) CanTransition(next Status) bool {
	switch s {
	case StatusQueued:
		return next == StatusRunning || next == StatusFailed || next == StatusCancelled
	case StatusRunning:
		return next == StatusQueued || next == StatusSucceeded || next == StatusFailed || next == StatusCancelled
	case StatusFailed, StatusCancelled:
		return next == StatusQueued
	default:
		return false
	}
}

// Kind is one sort of job and how to run it.
type Kind struct {
	Name string
	// Run does the work. A returned error is retried; Permanent(err) is not.
	Run func(ctx context.Context, job *Job) error
	// Every schedules a run periodically; zero runs it only when enqueued.
	Every       time.Duration
	MaxAttempts int
	Timeout     time.Duration
	// Priority orders queued work: higher runs first (see Priority* constants).
	Priority int
	// People holding job:manage may enqueue it by hand with any payload.
	Manual bool
	// RunWhenInactive keeps jobs of this kind (and its schedule, if periodic)
	// running even while the plugin that owns it is turned off, so cleanup and
	// convergence work finishes instead of failing and orphaning external state.
	RunWhenInactive bool
}

func (k Kind) Attempts() int {
	if k.MaxAttempts > 0 {
		return k.MaxAttempts
	}
	return defaultAttempts
}

func (k Kind) Deadline() time.Duration {
	if k.Timeout > 0 {
		return k.Timeout
	}
	return defaultTimeout
}

// Job is a claimed job as its Run sees it.
type Job struct {
	ID      int64
	Kind    string
	Payload json.RawMessage
	Attempt int32
	// W3C traceparent captured at enqueue time, stripped from Payload before Run.
	Traceparent string
	// Set by Run to describe what it did; shown with the job.
	Result any
}

// Decode reads the job's payload.
func Decode[T any](job *Job) (T, error) {
	var value T
	if len(job.Payload) == 0 {
		return value, nil
	}
	err := json.Unmarshal(job.Payload, &value)
	return value, apierr.Permanent(err)
}

type Settings struct {
	Concurrency   int `json:"concurrency" advanced:"true" minimum:"1" maximum:"64" doc:"Jobs one replica runs at the same time."`
	RetentionDays int `json:"retention_days" unit:"days" minimum:"1" doc:"Finished jobs older than this are deleted."`
}

var Section = settings.New("jobs", "Background jobs", func() Settings {
	return Settings{Concurrency: 12, RetentionDays: 14}
})

// Options of a job being enqueued.
type Options struct {
	// While a job with this key is queued, enqueueing another adds none: the
	// queued one runs at the earlier of the two times instead. A job of the
	// key that runs meanwhile is followed by the queued one, so a trigger
	// that comes while it runs is not lost.
	Key   string
	RunAt time.Time
	Actor *authz.Principal
	// Optional priority override for this job; nil uses Kind.Priority.
	Priority *int
}

// Runner draws jobs from the queue and keeps the schedules.
type Runner struct {
	pool     *pgxpool.Pool
	readPool atomic.Pointer[pgxpool.Pool]
	store    *settings.Store
	errors   *apierr.Errors
	worker   string
	kinds    map[string]Kind
	loop     *work.Loop[claim]
	Publish  func(context.Context)
	// Whether jobs of a kind run now; those of a plugin that is off do not.
	Active func(kind string) bool
	// How long running jobs may finish once the replica stops, before they
	// are handed back to the queue.
	Grace time.Duration
	log   *slog.Logger

	schedMu        sync.Mutex
	syncedOff      []string
	offSynced      bool
	lastPrune      time.Time
	syncedPeriodic []string
}

func New(pool *pgxpool.Pool, store *settings.Store, errs *apierr.Errors, worker string) *Runner {
	r := &Runner{
		pool: pool, store: store, errors: errs, worker: worker, kinds: map[string]Kind{},
		Publish: func(context.Context) {}, Active: func(string) bool { return true }, log: logging.For("jobs"),
		Grace: 15 * time.Second,
	}
	r.loop = work.New("jobs", work.Queue[claim](r), func() int { return Section.Of(r.store).Concurrency }, Lease,
		func(c claim) time.Duration { return r.kinds[c.Kind].Deadline() })
	return r
}

// Register adds a kind; called at assembly only.
func (r *Runner) Register(kind Kind) {
	if _, ok := r.kinds[kind.Name]; ok {
		panic("job kind registered twice: " + kind.Name)
	}
	r.kinds[kind.Name] = kind
}

func (r *Runner) Kind(name string) (Kind, bool) {
	kind, ok := r.kinds[name]
	return kind, ok
}

// Kinds lists the registered kinds by name.
func (r *Runner) Kinds() []Kind {
	kinds := make([]Kind, 0, len(r.kinds))
	for _, name := range slices.Sorted(maps.Keys(r.kinds)) {
		kinds = append(kinds, r.kinds[name])
	}
	return kinds
}

func (r *Runner) runnable(name string, kind Kind) bool {
	return kind.RunWhenInactive || r.Active(name)
}

// names lists the kinds that run now.
func (r *Runner) names() []string {
	var names []string
	for name, kind := range r.kinds {
		if r.runnable(name, kind) {
			names = append(names, name)
		}
	}
	return names
}

// prune fails the queued jobs of kinds that do not run now, those of a
// plugin that is off, rather than leaving them to run when it is back on:
// however the plugin was turned off, through the API or the deployment's
// file, and whatever a replica that had not heard of it yet enqueued.
func (r *Runner) prune(ctx context.Context) error {
	var off []string
	for name, kind := range r.kinds {
		if !r.runnable(name, kind) {
			off = append(off, name)
		}
	}
	slices.Sort(off)
	if len(off) == 0 {
		r.schedMu.Lock()
		r.syncedOff = nil
		r.offSynced = true
		r.schedMu.Unlock()
		return nil
	}
	r.schedMu.Lock()
	need := !r.offSynced || !slices.Equal(r.syncedOff, off) || time.Since(r.lastPrune) >= pruneInterval
	r.schedMu.Unlock()
	if !need {
		return nil
	}
	if _, err := r.pool.Exec(ctx, `
		UPDATE jobs SET status = $2, error = 'its plugin was turned off', finished_at = now()
		WHERE status = $3 AND kind = ANY($1)`, off, string(StatusFailed), string(StatusQueued)); err != nil {
		return err
	}
	r.schedMu.Lock()
	r.syncedOff = off
	r.offSynced = true
	r.lastPrune = time.Now()
	r.schedMu.Unlock()
	return nil
}

// Enqueue adds a job in the caller's transaction, so that it exists exactly
// when the change that asks for it does. It returns the job's id, or the id
// of the unfinished job already holding opts.Key.
func (r *Runner) Enqueue(ctx context.Context, tx *db.Tx, kind string, payload any, opts Options) (int64, error) {
	k, ok := r.kinds[kind]
	if !ok {
		return 0, fmt.Errorf("unknown job kind %q", kind)
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return 0, err
	}
	if payload == nil {
		raw = []byte("{}")
	}
	if tp := injectTraceparent(ctx); tp != "" {
		raw = embedPayloadTraceparent(raw, tp)
	}
	var key *string
	if opts.Key != "" {
		key = &opts.Key
	}
	runAt := opts.RunAt
	if runAt.IsZero() {
		runAt = time.Now()
	}
	var creator *uuid.UUID
	creatorName := "system"
	if opts.Actor != nil {
		creator, creatorName = &opts.Actor.ID, opts.Actor.Username
	}
	priority := k.Priority
	if opts.Priority != nil {
		priority = *opts.Priority
	}
	clampedPriority := int16(min(max(priority, math.MinInt16), math.MaxInt16))
	var id int64
	err = tx.QueryRow(ctx, `
		INSERT INTO jobs (kind, payload, key, max_attempts, priority, run_at, created_by, created_by_name)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (key) WHERE status = 'queued'
		DO UPDATE SET run_at = least(jobs.run_at, excluded.run_at),
		              priority = greatest(jobs.priority, excluded.priority)
		RETURNING id`, kind, raw, key, k.Attempts(), clampedPriority, runAt, creator, creatorName).Scan(&id)
	if err != nil {
		return 0, err
	}
	tx.OnCommit(r.Publish)
	return id, nil
}

// Wake makes Run look for due jobs now instead of at the next poll.
func (r *Runner) Wake(ctx context.Context) error { return r.loop.Wake(ctx) }

// Schedule enqueues a run of every schedule that is due and moves it on.
func (r *Runner) Schedule(ctx context.Context) error {
	if err := r.prune(ctx); err != nil {
		return err
	}
	periodic := map[string]Kind{}
	for name, kind := range r.kinds {
		if kind.Every > 0 && r.runnable(name, kind) {
			periodic[name] = kind
		}
	}
	if len(periodic) == 0 {
		r.schedMu.Lock()
		r.syncedPeriodic = nil
		r.schedMu.Unlock()
		return nil
	}
	names := slices.Sorted(maps.Keys(periodic))
	r.schedMu.Lock()
	needSync := !slices.Equal(r.syncedPeriodic, names)
	r.schedMu.Unlock()
	if needSync {
		if _, err := r.pool.Exec(ctx, `
			INSERT INTO job_schedules (kind) SELECT unnest($1::text[]) ON CONFLICT DO NOTHING`, names); err != nil {
			return err
		}
		r.schedMu.Lock()
		r.syncedPeriodic = names
		r.schedMu.Unlock()
	}
	var anyDue bool
	if err := r.pool.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM job_schedules
			WHERE kind = ANY($1) AND enabled AND next_run_at <= now()
		)`, names).Scan(&anyDue); err != nil {
		return err
	}
	if !anyDue {
		return nil
	}
	return db.In(ctx, r.pool, func(tx *db.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT kind, interval_s FROM job_schedules
			WHERE kind = ANY($1) AND enabled AND next_run_at <= now()
			FOR UPDATE SKIP LOCKED`, names)
		if err != nil {
			return err
		}
		type due struct {
			kind     string
			interval *int32
		}
		dues, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (due, error) {
			var d due
			return d, row.Scan(&d.kind, &d.interval)
		})
		if err != nil {
			return err
		}
		for _, d := range dues {
			every := periodic[d.kind].Every
			if d.interval != nil {
				every = time.Duration(*d.interval) * time.Second
			}
			id, err := r.Enqueue(ctx, tx, d.kind, nil, Options{Key: ScheduleKey(d.kind)})
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `
				UPDATE job_schedules SET next_run_at = now() + make_interval(secs => $2), last_job_id = $3
				WHERE kind = $1`, d.kind, every.Seconds(), id); err != nil {
				return err
			}
		}
		return nil
	})
}

// ScheduleKey is the key the runs of a schedule hold.
func ScheduleKey(kind string) string { return "schedule:" + kind }

// claim is a job this replica holds; what its Run sets on the job, e.g. a
// result, is recorded with it.
type claim struct {
	*Job
	maxAttempts int32
}

// Claim leases up to n jobs that are due, or whose lease expired. A keyed
// job waits while another of its key runs.
func (r *Runner) Claim(ctx context.Context, n int) ([]claim, error) {
	names := r.names()
	if len(names) == 0 {
		return nil, nil
	}
	rows, err := r.pool.Query(ctx, `
		UPDATE jobs SET status = 'running', attempts = attempts + 1, worker = $3, error = '',
			lease_until = now() + make_interval(secs => $4), started_at = now()
		WHERE id IN (
			SELECT j.id FROM jobs j
			WHERE j.kind = ANY($1) AND (
				(j.status = 'queued' AND j.run_at <= now()
					AND (j.key IS NULL OR NOT EXISTS (SELECT 1 FROM jobs r WHERE r.key = j.key AND r.status = 'running')))
				OR (j.status = 'running' AND j.lease_until < now())
			)
			ORDER BY j.priority DESC, j.run_at ASC LIMIT $2 FOR UPDATE SKIP LOCKED
		)
		RETURNING id, kind, payload, attempts, max_attempts`, names, n, r.worker, Lease.Seconds())
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (claim, error) {
		c := claim{Job: &Job{}}
		if err := row.Scan(&c.ID, &c.Kind, &c.Payload, &c.Attempt, &c.maxAttempts); err != nil {
			return c, err
		}
		c.Payload, c.Traceparent = extractPayloadTraceparent(c.Payload)
		return c, nil
	})
}

// Renew extends the leases of running jobs; a cancelled job is no longer held.
func (r *Runner) Renew(ctx context.Context, held []claim) ([]claim, error) {
	if len(held) == 0 {
		return nil, nil
	}
	ids, attempts := make([]int64, len(held)), make([]int32, len(held))
	for i, c := range held {
		ids[i], attempts[i] = c.ID, c.Attempt
	}
	rows, err := r.pool.Query(ctx, `
		UPDATE jobs SET lease_until = now() + make_interval(secs => $3)
		FROM unnest($1::bigint[], $2::int[]) AS held(id, attempts)
		WHERE jobs.id = held.id AND jobs.attempts = held.attempts AND jobs.status = 'running'
		RETURNING jobs.id`, ids, attempts, Lease.Seconds())
	if err != nil {
		return nil, err
	}
	still := make(map[int64]struct{}, len(held))
	var id int64
	if _, err := pgx.ForEachRow(rows, []any{&id}, func() error {
		still[id] = struct{}{}
		return nil
	}); err != nil {
		return nil, err
	}
	kept := make([]claim, 0, len(still))
	for _, c := range held {
		if _, ok := still[c.ID]; ok {
			kept = append(kept, c)
		}
	}
	return kept, nil
}

// superseded is what a job that would be queued again ends with when a job
// of its key is queued already, which does the same work: a key holds one
// queued job at most.
const superseded = "a job of its key, queued meanwhile, runs instead"

// Requeue moves a failed or cancelled job back to queued, clearing prior run
// state (attempts, worker, error, result, started_at, finished_at). It returns
// false when the job was not in a retryable state.
func (r *Runner) Requeue(ctx context.Context, tx *db.Tx, id int64) (bool, error) {
	tag, err := tx.Exec(ctx, `
		UPDATE jobs
		SET status = 'queued', attempts = 0, run_at = now(), worker = '', error = '',
		    result = NULL, started_at = NULL, finished_at = NULL
		WHERE id = $1 AND status IN ('failed', 'cancelled')`, id)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

// Cancel transitions a queued or running job to cancelled. A running job is
// interrupted as soon as its replica's lease check notices. It returns false
// when the job had already finished.
func (r *Runner) Cancel(ctx context.Context, tx *db.Tx, id int64, actor string) (bool, error) {
	tag, err := tx.Exec(ctx, `
		UPDATE jobs
		SET status = 'cancelled', lease_until = NULL, finished_at = now(), error = 'cancelled by ' || $2
		WHERE id = $1 AND status IN ('queued', 'running')`, id, actor)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

// Release hands jobs a stopping replica cut short back to the queue, the
// attempt unspent; one whose key has a job queued meanwhile is cancelled
// for it.
func (r *Runner) Release(ctx context.Context, items []claim) error {
	for _, c := range items {
		_, err := r.pool.Exec(ctx, `
			UPDATE jobs SET status = $3, attempts = attempts - 1, lease_until = NULL, run_at = now(), worker = ''
			WHERE id = $1 AND attempts = $2 AND status = $4`,
			c.ID, c.Attempt, string(StatusQueued), string(StatusRunning))
		if db.IsUniqueViolation(err) {
			_, err = r.pool.Exec(ctx, `
				UPDATE jobs SET status = $3, lease_until = NULL, finished_at = now(), error = $4
				WHERE id = $1 AND attempts = $2 AND status = $5`,
				c.ID, c.Attempt, string(StatusCancelled), superseded, string(StatusRunning))
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (r *Runner) Key(c claim) string { return strconv.FormatInt(c.ID, 10) }

func backoff(attempt int32) time.Duration {
	delay := firstBackoff << min(attempt-1, 20)
	return min(delay, maxBackoff)
}

// Do runs a claimed job's kind inside an OpenTelemetry span linked to its
// enqueue trace context when present.
func (r *Runner) Do(ctx context.Context, c claim) (err error) {
	opts := []trace.SpanStartOption{
		trace.WithSpanKind(trace.SpanKindConsumer),
		trace.WithAttributes(
			attribute.String("job.kind", c.Kind),
			attribute.Int64("job.id", c.ID),
			attribute.Int("job.attempt", int(c.Attempt)),
		),
	}
	if c.Traceparent != "" {
		parentCtx := extractTraceparent(ctx, c.Traceparent)
		if sc := trace.SpanContextFromContext(parentCtx); sc.IsValid() {
			ctx = parentCtx
			opts = append(opts, trace.WithLinks(trace.Link{SpanContext: sc}))
		}
	}
	ctx, span := otel.Tracer("idekube").Start(ctx, "job."+c.Kind, opts...)
	defer func() {
		if err != nil {
			span.RecordError(err)
			span.SetStatus(otelcodes.Error, err.Error())
		}
		span.End()
	}()
	if c.Attempt > c.maxAttempts {
		// Every attempt died with its replica.
		return apierr.Permanent(errors.New("abandoned: the job never finished within its attempts"))
	}
	return r.kinds[c.Kind].Run(ctx, c.Job)
}

func injectTraceparent(ctx context.Context) string {
	if !trace.SpanContextFromContext(ctx).IsValid() {
		return ""
	}
	carrier := propagation.MapCarrier{}
	otel.GetTextMapPropagator().Inject(ctx, carrier)
	if tp := carrier.Get("traceparent"); tp != "" {
		return tp
	}
	propagation.TraceContext{}.Inject(ctx, carrier)
	return carrier.Get("traceparent")
}

func extractTraceparent(ctx context.Context, tp string) context.Context {
	carrier := propagation.MapCarrier{"traceparent": tp}
	extracted := otel.GetTextMapPropagator().Extract(ctx, carrier)
	if trace.SpanContextFromContext(extracted).IsValid() {
		return extracted
	}
	return propagation.TraceContext{}.Extract(ctx, carrier)
}

func embedPayloadTraceparent(raw []byte, tp string) []byte {
	trimmed := bytes.TrimSpace(raw)
	if tp == "" || len(trimmed) == 0 || trimmed[0] != '{' {
		return raw
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &obj); err != nil {
		return raw
	}
	if _, exists := obj[traceparentPayloadKey]; exists {
		return raw
	}
	encoded, err := json.Marshal(tp)
	if err != nil {
		return raw
	}
	obj[traceparentPayloadKey] = encoded
	out, err := json.Marshal(obj)
	if err != nil {
		return raw
	}
	return out
}

func extractPayloadTraceparent(raw json.RawMessage) (json.RawMessage, string) {
	if !bytes.Contains(raw, []byte(traceparentPayloadKey)) {
		return raw, ""
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return raw, ""
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &obj); err != nil {
		return raw, ""
	}
	val, exists := obj[traceparentPayloadKey]
	if !exists {
		return raw, ""
	}
	var tp string
	if err := json.Unmarshal(val, &tp); err != nil {
		return raw, ""
	}
	delete(obj, traceparentPayloadKey)
	clean, err := json.Marshal(obj)
	if err != nil {
		return raw, tp
	}
	return clean, tp
}

// Record keeps a job's outcome: done, failed for good, or queued for another
// attempt after a backoff. The attempt count fences it: a replica that lost
// its lease records nothing.
func (r *Runner) Record(ctx context.Context, c claim, err error) error {
	var result []byte
	if c.Result != nil {
		result, _ = json.Marshal(c.Result)
	}
	status, runAt, message := StatusSucceeded, time.Now(), ""
	if err != nil {
		message = text.Clip(err.Error(), maxError)
		status = StatusFailed
		if !r.errors.Classify(err).Permanent && c.Attempt < c.maxAttempts {
			status, runAt = StatusQueued, time.Now().Add(backoff(c.Attempt))
		}
		r.log.Warn("job failed", "id", c.ID, "kind", c.Kind, "attempt", c.Attempt, "status", status, "error", err)
	}
	var finished *time.Time
	if status.IsTerminal() {
		now := runAt
		finished = &now
	}
	record := func(to Status, finished *time.Time, message string) error {
		_, err := r.pool.Exec(ctx, `
			UPDATE jobs SET status = $3, run_at = $4, error = $5, result = $6, finished_at = $7, lease_until = NULL
			WHERE id = $1 AND attempts = $2 AND status = $8`,
			c.ID, c.Attempt, string(to), runAt, message, result, finished, string(StatusRunning))
		return err
	}
	dbErr := record(status, finished, message)
	if status == StatusQueued && db.IsUniqueViolation(dbErr) {
		now := time.Now()
		dbErr = record(StatusFailed, &now, text.Clip(message+"; "+superseded, maxError))
	}
	return dbErr
}

// Process runs one claimed job and records its outcome, as the loop does.
func (r *Runner) Process(ctx context.Context, c claim) error {
	return r.Record(ctx, c, safe.Do("job", func() error { return r.Do(ctx, c) }))
}

// Check renews the leases of running jobs now, so that a cancelled job stops
// at once rather than at its next renewal.
func (r *Runner) Check(ctx context.Context) error { return r.loop.Check(ctx) }

// RunOnce claims what this replica has room for and runs it; it returns how
// many jobs it claimed.
func (r *Runner) RunOnce(ctx context.Context) (int, error) {
	return r.loop.RunOnce(ctx)
}

// Run keeps the schedules and runs jobs until ctx ends; jobs in flight then
// get a grace period and are handed back.
func (r *Runner) Run(ctx context.Context) {
	if len(r.kinds) == 0 {
		return
	}
	var wg sync.WaitGroup
	wg.Go(func() {
		for ctx.Err() == nil {
			if err := r.Schedule(ctx); err != nil && ctx.Err() == nil {
				r.log.Error("scheduling failed", "error", err)
			}
			select {
			case <-ctx.Done():
			case <-time.After(Poll):
			}
		}
	})
	r.loop.Grace = r.Grace
	r.loop.Run(ctx)
	wg.Wait()
}

// SetReadPool configures the pool read-only queries such as Count read from.
// Passing nil falls back to the primary pool.
func (r *Runner) SetReadPool(pool *pgxpool.Pool) {
	if pool == nil {
		pool = r.pool
	}
	r.readPool.Store(pool)
}

func (r *Runner) queryPool() *pgxpool.Pool {
	if rp := r.readPool.Load(); rp != nil {
		return rp
	}
	return r.pool
}

// Count reports how many jobs are in each status.
func (r *Runner) Count(ctx context.Context) (map[string]int64, error) {
	rows, err := r.queryPool().Query(ctx, "SELECT status, count(*) FROM jobs GROUP BY status")
	if err != nil {
		return nil, err
	}
	counts := map[string]int64{}
	var status string
	var n int64
	_, err = pgx.ForEachRow(rows, []any{&status, &n}, func() error {
		counts[status] = n
		return nil
	})
	return counts, err
}

const pruneSQL = `
	DELETE FROM jobs WHERE id IN (
		SELECT id FROM jobs
		WHERE finished_at IS NOT NULL
		  AND finished_at < now() - make_interval(days => $1)
		ORDER BY id
		LIMIT $2
	)`

// Prune deletes finished jobs past retention in bounded batches; it is itself a scheduled job.
func (r *Runner) Prune(ctx context.Context, job *Job) error {
	days := Section.Of(r.store).RetentionDays
	var total int64
	for {
		tag, err := r.pool.Exec(ctx, pruneSQL, days, pruneBatch)
		total += tag.RowsAffected()
		job.Result = map[string]int64{"deleted": total}
		if err != nil || tag.RowsAffected() < pruneBatch {
			return err
		}
	}
}
