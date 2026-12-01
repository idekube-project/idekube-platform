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
	"go.opentelemetry.io/otel/trace"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/events"
	"github.com/idekube-project/idekube-platform/backend/core/logging"
	"github.com/idekube-project/idekube-platform/backend/core/text"
)

type teamIDKey struct{}

// WithTeam binds teamID to ctx so audit records written during the request carry
// structured team_id attribution without changing Record's signature.
func WithTeam(ctx context.Context, teamID uuid.UUID) context.Context {
	if teamID == uuid.Nil {
		return ctx
	}
	return context.WithValue(ctx, teamIDKey{}, teamID)
}

// TeamOf returns the team ID bound to ctx via WithTeam, if any.
func TeamOf(ctx context.Context) (uuid.UUID, bool) {
	id, ok := ctx.Value(teamIDKey{}).(uuid.UUID)
	return id, ok && id != uuid.Nil
}

func detailUUID(detail Detail, keys ...string) *uuid.UUID {
	for _, k := range keys {
		raw, ok := detail[k]
		if !ok || raw == nil {
			continue
		}
		switch v := raw.(type) {
		case uuid.UUID:
			if v != uuid.Nil {
				cp := v
				return &cp
			}
		case *uuid.UUID:
			if v != nil && *v != uuid.Nil {
				cp := *v
				return &cp
			}
		case string:
			if parsed, err := uuid.Parse(v); err == nil && parsed != uuid.Nil {
				return &parsed
			}
		}
	}
	return nil
}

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
	var actorID, impersonatorID *uuid.UUID
	actorName, impersonatorName := "system", ""
	actorClientID, endUserSubject := "", ""
	if actor != nil {
		actorID, actorName = &actor.ID, actor.Username
		if by := actor.Impersonator; by != nil {
			impersonatorID, impersonatorName = &by.ID, by.Username
		}
		if actor.DelegatedSubject {
			actorClientID = text.Clip(actor.ClientID, 64)
			endUserSubject = text.Clip(actor.Subject, 128)
		}
	}
	needToken := actor != nil && actor.TokenPrefix != ""
	if _, exists := detail["token"]; exists {
		needToken = false
	}
	needSubject := endUserSubject != ""
	if _, exists := detail["subject"]; exists {
		needSubject = false
	}
	if needToken || needSubject {
		copied := make(Detail, len(detail)+2)
		maps.Copy(copied, detail)
		if needToken {
			copied["token"] = actor.TokenPrefix
		}
		if needSubject {
			copied["subject"] = endUserSubject
		}
		detail = copied
	}
	raw, err := json.Marshal(detail)
	if err != nil {
		return err
	}
	requestID := text.Clip(logging.Request(ctx), 64)
	traceID := ""
	if sc := trace.SpanFromContext(ctx).SpanContext(); sc.IsValid() {
		traceID = sc.TraceID().String()
	}
	var teamID *uuid.UUID
	if id, ok := TeamOf(ctx); ok {
		teamID = &id
	} else {
		teamID = detailUUID(detail, "team_id", "team")
	}
	var id int64
	var at time.Time
	err = tx.QueryRow(ctx, `
		INSERT INTO audit_logs (
			actor_id, actor_name, impersonator_id, impersonator_name,
			action, target, ip, detail,
			request_id, trace_id, team_id, actor_client_id, end_user_subject
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13) RETURNING id, at`,
		actorID, actorName, impersonatorID, impersonatorName,
		action, text.Clip(target, 128), api.ClientIP(ctx), raw,
		requestID, traceID, teamID, actorClientID, endUserSubject).Scan(&id, &at)
	if err != nil {
		return err
	}
	return r.events.Publish(ctx, tx, events.Event{
		ID: "audit:" + strconv.FormatInt(id, 10), Type: action, At: at,
		Actor: actorID, Target: target, Detail: detail,
	})
}
