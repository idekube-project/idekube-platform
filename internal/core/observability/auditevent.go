package observability

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/idekube-project/idekube-platform/internal/core/db"
)

type Outcome string

const (
	OutcomeSuccess Outcome = "SUCCESS"
	OutcomeDenied  Outcome = "DENIED"
	OutcomeFailure Outcome = "FAILURE"
)

const (
	ulidLength   = 26
	ulidAlphabet = "0123456789abcdefghjkmnpqrstvwxyz"
)

type AuditActor struct {
	Type      db.ActorType `json:"type"`
	ID        string       `json:"id"`
	IP        string       `json:"ip,omitempty"`
	UserAgent string       `json:"userAgent,omitempty"`
}

type AuditResource struct {
	Type   string `json:"type"`
	ID     string `json:"id,omitempty"`
	TeamID string `json:"teamId,omitempty"`
	Name   string `json:"name,omitempty"`
}

// AuditEvent is one audit record. Its JSON form is the platform audit schema; encoding redacts Details.
type AuditEvent struct {
	ID        string
	Time      time.Time
	Actor     AuditActor
	Action    string
	Resource  AuditResource
	Outcome   Outcome
	Details   map[string]any
	RequestID string
	TraceID   string
}

type auditEventJSON struct {
	ID        string         `json:"id"`
	Time      time.Time      `json:"time"`
	Actor     AuditActor     `json:"actor"`
	Action    string         `json:"action"`
	Resource  AuditResource  `json:"resource"`
	Outcome   Outcome        `json:"outcome"`
	Details   map[string]any `json:"details,omitempty"`
	RequestID string         `json:"requestId,omitempty"`
	TraceID   string         `json:"traceId,omitempty"`
}

func (e AuditEvent) MarshalJSON() ([]byte, error) {
	details, err := redactDetails(e.Details)
	if err != nil {
		return nil, err
	}
	wire := auditEventJSON(e)
	wire.Time, wire.Details = e.Time.UTC(), details
	return json.Marshal(wire)
}

func (e *AuditEvent) UnmarshalJSON(data []byte) error {
	var wire auditEventJSON
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	*e = AuditEvent(wire)
	return nil
}

// Validate rejects events that could not be deduplicated or attributed downstream.
func (e AuditEvent) Validate() error {
	var problems []error
	if !isULID(e.ID) {
		problems = append(problems, fmt.Errorf("id %q is not a lowercase %d-character ULID", e.ID, ulidLength))
	}
	if e.Time.IsZero() {
		problems = append(problems, errors.New("time is not set"))
	}
	switch e.Actor.Type {
	case db.ActorUser, db.ActorService, db.ActorSystem, db.ActorOperator:
	default:
		problems = append(problems, fmt.Errorf("actor type %q is unknown", e.Actor.Type))
	}
	if e.Actor.ID == "" {
		problems = append(problems, errors.New("actor id is not set"))
	}
	if e.Action == "" {
		problems = append(problems, errors.New("action is not set"))
	}
	if e.Resource.Type == "" {
		problems = append(problems, errors.New("resource type is not set"))
	}
	switch e.Outcome {
	case OutcomeSuccess, OutcomeDenied, OutcomeFailure:
	default:
		problems = append(problems, fmt.Errorf("outcome %q is not %s, %s, or %s", e.Outcome, OutcomeSuccess, OutcomeDenied, OutcomeFailure))
	}
	if err := errors.Join(problems...); err != nil {
		return fmt.Errorf("observability: invalid audit event: %w", err)
	}
	return nil
}

func isULID(id string) bool {
	if len(id) != ulidLength || id[0] > '7' {
		return false
	}
	for _, c := range id {
		if !strings.ContainsRune(ulidAlphabet, c) {
			return false
		}
	}
	return true
}
