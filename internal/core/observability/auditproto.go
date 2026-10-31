package observability

import (
	"errors"
	"fmt"
	"strings"

	"github.com/oklog/ulid/v2"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/idekube-project/idekube-platform/internal/core/db"
	auditv1 "github.com/idekube-project/idekube-platform/internal/gen/idekube/audit/v1"
)

// NewAuditEventID returns a fresh lowercase ULID for AuditEvent.ID; producers assign it once so every audit layer
// deduplicates the event by it.
func NewAuditEventID() string {
	return strings.ToLower(ulid.Make().String())
}

// Proto validates e and returns its wire form with Details redacted.
func (e AuditEvent) Proto() (*auditv1.AuditEvent, error) {
	if err := e.Validate(); err != nil {
		return nil, err
	}
	details, err := redactDetails(e.Details)
	if err != nil {
		return nil, err
	}
	var detailsStruct *structpb.Struct
	if details != nil {
		if detailsStruct, err = structpb.NewStruct(details); err != nil {
			return nil, fmt.Errorf("observability: encode audit details: %w", err)
		}
	}
	return &auditv1.AuditEvent{
		Id:   e.ID,
		Time: timestamppb.New(e.Time),
		Actor: &auditv1.AuditActor{
			Type:      string(e.Actor.Type),
			Id:        e.Actor.ID,
			Ip:        e.Actor.IP,
			UserAgent: e.Actor.UserAgent,
		},
		Action: e.Action,
		Resource: &auditv1.AuditResource{
			Type:   e.Resource.Type,
			Id:     e.Resource.ID,
			TeamId: e.Resource.TeamID,
			Name:   e.Resource.Name,
		},
		Outcome:   outcomeToProto(e.Outcome),
		Details:   detailsStruct,
		RequestId: e.RequestID,
		TraceId:   e.TraceID,
	}, nil
}

// AuditEventFromProto converts and validates an event from the wire; Details are redacted again so events from any
// producer reach storage and sinks under the same rules.
func AuditEventFromProto(p *auditv1.AuditEvent) (AuditEvent, error) {
	if p == nil {
		return AuditEvent{}, errors.New("observability: nil audit event")
	}
	if err := p.GetTime().CheckValid(); err != nil {
		return AuditEvent{}, fmt.Errorf("observability: audit event %q: time: %w", p.GetId(), err)
	}
	details, err := redactDetails(p.GetDetails().AsMap())
	if err != nil {
		return AuditEvent{}, err
	}
	ev := AuditEvent{
		ID:   p.GetId(),
		Time: p.GetTime().AsTime(),
		Actor: AuditActor{
			Type:      db.ActorType(p.GetActor().GetType()),
			ID:        p.GetActor().GetId(),
			IP:        p.GetActor().GetIp(),
			UserAgent: p.GetActor().GetUserAgent(),
		},
		Action: p.GetAction(),
		Resource: AuditResource{
			Type:   p.GetResource().GetType(),
			ID:     p.GetResource().GetId(),
			TeamID: p.GetResource().GetTeamId(),
			Name:   p.GetResource().GetName(),
		},
		Outcome:   outcomeFromProto(p.GetOutcome()),
		Details:   details,
		RequestID: p.GetRequestId(),
		TraceID:   p.GetTraceId(),
	}
	if err := ev.Validate(); err != nil {
		return AuditEvent{}, err
	}
	return ev, nil
}

func outcomeToProto(o Outcome) auditv1.Outcome {
	switch o {
	case OutcomeSuccess:
		return auditv1.Outcome_SUCCESS
	case OutcomeDenied:
		return auditv1.Outcome_DENIED
	case OutcomeFailure:
		return auditv1.Outcome_FAILURE
	}
	return auditv1.Outcome_OUTCOME_UNSPECIFIED
}

func outcomeFromProto(o auditv1.Outcome) Outcome {
	switch o {
	case auditv1.Outcome_SUCCESS:
		return OutcomeSuccess
	case auditv1.Outcome_DENIED:
		return OutcomeDenied
	case auditv1.Outcome_FAILURE:
		return OutcomeFailure
	}
	return Outcome(o.String())
}
