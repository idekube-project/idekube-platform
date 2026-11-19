// Package audit records who changed what, in the same transaction as the
// change, and publishes each record as an event of its action.
package audit

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/events"
)

// Detail is free-form context of a record, e.g. the fields that changed.
type Detail = map[string]any

// Recorder adds records and hands them on to its dispatcher.
type Recorder struct {
	events *events.Dispatcher
}

func New(events *events.Dispatcher) *Recorder {
	return &Recorder{events: events}
}

// Record adds an audit record to the caller's transaction: it commits with
// the change or not at all. It is also published as an event of type action.
// A nil actor is the system itself.
func (r *Recorder) Record(ctx context.Context, tx *db.Tx, actor *authz.Principal, action, target string, detail Detail) error {
	if detail == nil {
		detail = Detail{}
	}
	raw, err := json.Marshal(detail)
	if err != nil {
		return err
	}
	var actorID *uuid.UUID
	actorName := "system"
	if actor != nil {
		actorID, actorName = &actor.ID, actor.Username
	}
	var id int64
	var at time.Time
	err = tx.QueryRow(ctx, `
		INSERT INTO audit_logs (actor_id, actor_name, action, target, ip, detail)
		VALUES ($1, $2, $3, $4, $5, $6) RETURNING id, at`,
		actorID, actorName, action, truncate(target, 128), api.ClientIP(ctx), raw).Scan(&id, &at)
	if err != nil {
		return err
	}
	return r.events.Publish(ctx, tx, events.Event{
		ID: "audit:" + strconv.FormatInt(id, 10), Type: action, At: at,
		Actor: actorID, Target: target, Detail: detail,
	})
}

func truncate(s string, n int) string {
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return string(runes[:n])
}
