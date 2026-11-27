// Package events hands what happens in the platform to the modules that want
// to act on it, plugins above all.
//
// An event is published in the transaction of the change it reports: one job
// per handler is enqueued with it, so a handler hears of a change exactly when
// it commits, and again if it fails or its replica dies. A handler is
// therefore idempotent, keyed on the event's ID. The ID names the occurrence:
// published again within Remembered, e.g. by a workspace that keeps failing
// after the same start, it reaches no handler.
//
// What people and the system do is published as it is audited, the event's
// type being the audit action, e.g. workspace.stop. What the reconcilers
// observe is published by the module that owns the rows, e.g.
// workspace.running. Every type is declared by the module that publishes
// it, so that a handler of a type nobody publishes fails assembly rather
// than wait forever.
package events

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
)

type Event struct {
	ID     string         `json:"id"`
	Type   string         `json:"type"`
	At     time.Time      `json:"at"`
	Actor  *uuid.UUID     `json:"actor,omitempty"`
	Target string         `json:"target"`
	Detail map[string]any `json:"detail"`
}

// Handler acts on the events of one type.
type Handler struct {
	On       string
	Priority int
	Run      func(ctx context.Context, e Event) error
}

type Dispatcher struct {
	jobs *jobs.Runner
	// Event type -> the job kinds of its handlers.
	handlers map[string][]string
	// Event type -> the module that publishes it; and which of them are
	// audit actions.
	declared map[string]string
	actions  map[string]bool
}

func New(runner *jobs.Runner) *Dispatcher {
	return &Dispatcher{jobs: runner, handlers: map[string][]string{}, declared: map[string]string{}, actions: map[string]bool{}}
}

// Declare adds the types a module publishes: the actions it audits, and
// the other events, e.g. phases it observes. Called at assembly only.
func (d *Dispatcher) Declare(module string, actions, others []string) error {
	for _, t := range slices.Concat(actions, others) {
		if by, ok := d.declared[t]; ok {
			return fmt.Errorf("event %s is published by both %s and %s", t, by, module)
		}
		d.declared[t] = module
	}
	for _, action := range actions {
		d.actions[action] = true
	}
	return nil
}

// Audited says whether action is a declared audit action.
func (d *Dispatcher) Audited(action string) bool { return d.actions[action] }

// Actions lists every declared audit action, sorted.
func (d *Dispatcher) Actions() []string { return slices.Sorted(maps.Keys(d.actions)) }

// Check finds handlers of types that no module publishes; called once every
// module is assembled.
func (d *Dispatcher) Check() error {
	for t, kinds := range d.handlers {
		if _, ok := d.declared[t]; !ok {
			return fmt.Errorf("%v handle event %s, which no module publishes", kinds, t)
		}
	}
	return nil
}

// Subscribe makes a module's handler the job kind <module>.on.<type>, which
// the caller registers; called at assembly only.
func (d *Dispatcher) Subscribe(module string, h Handler) jobs.Kind {
	kind := jobs.Kind{Name: module + ".on." + h.On, Priority: h.Priority, Run: func(ctx context.Context, job *jobs.Job) error {
		e, err := jobs.Decode[Event](job)
		if err != nil {
			return err
		}
		return h.Run(ctx, e)
	}}
	d.handlers[h.On] = append(d.handlers[h.On], kind.Name)
	return kind
}

// Remembered is how long an event's ID keeps it from being handled again.
const Remembered = 7 * 24 * time.Hour

// Publish hands an event to the handlers of its type that run now, unless
// it was published before.
func (d *Dispatcher) Publish(ctx context.Context, tx *db.Tx, e Event) error {
	if _, ok := d.declared[e.Type]; !ok {
		return fmt.Errorf("event %s is published but no module declares it", e.Type)
	}
	var active []string
	for _, kind := range d.handlers[e.Type] {
		if d.jobs.Active(kind) {
			active = append(active, kind)
		}
	}
	if len(active) == 0 {
		return nil
	}
	var fresh bool
	err := tx.QueryRow(ctx, `INSERT INTO events (id, type) VALUES ($1, $2) ON CONFLICT DO NOTHING RETURNING true`,
		e.ID, e.Type).Scan(&fresh)
	if db.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if e.At.IsZero() {
		e.At = time.Now()
	}
	for _, kind := range active {
		if _, err := d.jobs.Enqueue(ctx, tx, kind, e, jobs.Options{}); err != nil {
			return err
		}
	}
	return nil
}

// PruneBatchSize is the maximum number of rows removed per prune batch.
const PruneBatchSize = 5000

// PruneBatch deletes at most PruneBatchSize events older than Remembered.
func (d *Dispatcher) PruneBatch(ctx context.Context, q db.DBTX) (int64, error) {
	tag, err := q.Exec(ctx, `
		DELETE FROM events WHERE id IN (
			SELECT id FROM events
			WHERE published_at < now() - make_interval(secs => $1)
			LIMIT $2
		)`, Remembered.Seconds(), PruneBatchSize)
	return tag.RowsAffected(), err
}

// Prune forgets the events published longer ago than Remembered in bounded batches.
func (d *Dispatcher) Prune(ctx context.Context, tx *db.Tx) error {
	for {
		deleted, err := d.PruneBatch(ctx, tx)
		if err != nil || deleted < PruneBatchSize {
			return err
		}
	}
}
