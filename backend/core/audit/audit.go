// Package audit records who changed what, in the same transaction as the
// change, and publishes each record as an event of its action.
package audit

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"strconv"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/events"
	"github.com/idekube-project/idekube-platform/backend/core/text"
)

// Detail is free-form context of a record, e.g. the fields that changed.
type Detail = map[string]any

// Action is what a record says was done, one of those the modules declare;
// the API describes it as the enum AuditAction.
type Action string

func (Action) Schema(huma.Registry) *huma.Schema {
	return &huma.Schema{Ref: "#/components/schemas/AuditAction"}
}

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
	if !r.events.Audited(action) {
		return fmt.Errorf("audit action %s is not declared by the module that records it", action)
	}
	if detail == nil {
		detail = Detail{}
	}
	if actor != nil && actor.TokenPrefix != "" {
		if _, exists := detail["token"]; !exists {
			copied := make(Detail, len(detail)+1)
			maps.Copy(copied, detail)
			copied["token"] = actor.TokenPrefix
			detail = copied
		}
	}
	raw, err := json.Marshal(detail)
	if err != nil {
		return err
	}
	var actorID, impersonatorID *uuid.UUID
	actorName, impersonatorName := "system", ""
	if actor != nil {
		actorID, actorName = &actor.ID, actor.Username
		if by := actor.Impersonator; by != nil {
			impersonatorID, impersonatorName = &by.ID, by.Username
		}
	}
	var id int64
	var at time.Time
	err = tx.QueryRow(ctx, `
		INSERT INTO audit_logs (actor_id, actor_name, impersonator_id, impersonator_name, action, target, ip, detail)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING id, at`,
		actorID, actorName, impersonatorID, impersonatorName, action, text.Clip(target, 128), api.ClientIP(ctx), raw).Scan(&id, &at)
	if err != nil {
		return err
	}
	return r.events.Publish(ctx, tx, events.Event{
		ID: "audit:" + strconv.FormatInt(id, 10), Type: action, At: at,
		Actor: actorID, Target: target, Detail: detail,
	})
}
