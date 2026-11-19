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
// workspace.running.
package events

import (
	"context"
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
	On  string
	Run func(ctx context.Context, e Event) error
}

type Dispatcher struct {
	jobs *jobs.Runner
	// Event type -> the job kinds of its handlers.
	handlers map[string][]string
}

func New(runner *jobs.Runner) *Dispatcher {
	return &Dispatcher{jobs: runner, handlers: map[string][]string{}}
}

// Subscribe makes a module's handler the job kind <module>.on.<type>, which
// the caller registers; called at assembly only.
func (d *Dispatcher) Subscribe(module string, h Handler) jobs.Kind {
	kind := jobs.Kind{Name: module + ".on." + h.On, Run: func(ctx context.Context, job *jobs.Job) error {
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

// Prune forgets the events published longer ago than Remembered.
func (d *Dispatcher) Prune(ctx context.Context, tx *db.Tx) error {
	_, err := tx.Exec(ctx, "DELETE FROM events WHERE published_at < now() - make_interval(secs => $1)",
		Remembered.Seconds())
	return err
}
