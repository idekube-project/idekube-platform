package observability

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/idekube-project/idekube-platform/internal/core/db"
)

func sampleEvent(id string) AuditEvent {
	return AuditEvent{
		ID:        id,
		Time:      time.Date(2026, 10, 10, 8, 0, 0, 123000000, time.FixedZone("CST", 8*3600)),
		Actor:     AuditActor{Type: db.ActorUser, ID: "01j9a000000000000000000000", IP: "203.0.113.5", UserAgent: "Mozilla/5.0"},
		Action:    "workspace.start",
		Resource:  AuditResource{Type: "workspace", ID: "01j9x000000000000000000000", TeamID: "01j9b000000000000000000000", Name: "acme-app-feature-x"},
		Outcome:   OutcomeSuccess,
		Details:   map[string]any{"workspaceClassId": "large", "clusterId": "prod-eu-1"},
		RequestID: "req_1",
		TraceID:   "4bf92f3577b34da6a3ce929d0e0e4736",
	}
}

func TestAuditEventJSONMatchesSchema(t *testing.T) {
	raw, err := json.Marshal(sampleEvent("01j9e000000000000000000001"))
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"id":        "01j9e000000000000000000001",
		"time":      "2026-10-10T00:00:00.123Z",
		"actor":     map[string]any{"type": "USER", "id": "01j9a000000000000000000000", "ip": "203.0.113.5", "userAgent": "Mozilla/5.0"},
		"action":    "workspace.start",
		"resource":  map[string]any{"type": "workspace", "id": "01j9x000000000000000000000", "teamId": "01j9b000000000000000000000", "name": "acme-app-feature-x"},
		"outcome":   "SUCCESS",
		"details":   map[string]any{"workspaceClassId": "large", "clusterId": "prod-eu-1"},
		"requestId": "req_1",
		"traceId":   "4bf92f3577b34da6a3ce929d0e0e4736",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("JSON = %s\nwant %v", raw, want)
	}

	var decoded AuditEvent
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	original := sampleEvent("01j9e000000000000000000001")
	if !decoded.Time.Equal(original.Time) {
		t.Errorf("time round trip = %v, want %v", decoded.Time, original.Time)
	}
	decoded.Time = original.Time
	if !reflect.DeepEqual(decoded, original) {
		t.Errorf("round trip = %+v, want %+v", decoded, original)
	}
}

func TestAuditEventJSONOmitsEmptyOptionalFields(t *testing.T) {
	ev := AuditEvent{
		ID: "01j9e000000000000000000001", Time: time.Unix(0, 0), Action: "platform.migration.applied", Outcome: OutcomeSuccess,
		Actor: AuditActor{Type: db.ActorOperator, ID: "alice@host"}, Resource: AuditResource{Type: "database"},
	}
	raw, err := json.Marshal(ev)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"details", "requestId", "traceId", "ip", "userAgent", "teamId", "name"} {
		if strings.Contains(string(raw), `"`+key+`"`) {
			t.Errorf("empty %s is encoded: %s", key, raw)
		}
	}
}

// INV-OBS-007: details pass through the log redaction rules before they are encoded.
func TestAuditEventJSONRedactsDetails(t *testing.T) {
	ev := sampleEvent("01j9e000000000000000000001")
	ev.Details = map[string]any{
		"password":   "hunter2",
		"request":    map[string]any{"headers": map[string]any{"Authorization": "Bearer opaque-credential"}},
		"query":      "user=bob&access_token=pat-123456",
		"forwarded":  []any{"eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiJ4In0.c2ln"},
		"permission": "workspace.start",
	}
	raw, err := json.Marshal(ev)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"hunter2", "opaque-credential", "pat-123456", "eyJhbGciOiJIUzI1NiJ9"} {
		if strings.Contains(string(raw), secret) {
			t.Errorf("secret %q in %s", secret, raw)
		}
	}
	if !strings.Contains(string(raw), `"permission":"workspace.start"`) {
		t.Errorf("ordinary detail lost: %s", raw)
	}
	if ev.Details["password"] != "hunter2" {
		t.Error("encoding mutated the caller's details")
	}
}

func TestAuditEventValidate(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*AuditEvent)
	}{
		{"uppercase id", func(e *AuditEvent) { e.ID = "01J9E000000000000000000001" }},
		{"short id", func(e *AuditEvent) { e.ID = "01j9e" }},
		{"id with excluded letter", func(e *AuditEvent) { e.ID = "01j9e00000000000000000000u" }},
		{"id beyond the ulid range", func(e *AuditEvent) { e.ID = "81j9e000000000000000000001" }},
		{"zero time", func(e *AuditEvent) { e.Time = time.Time{} }},
		{"unknown actor type", func(e *AuditEvent) { e.Actor.Type = "ROBOT" }},
		{"missing actor id", func(e *AuditEvent) { e.Actor.ID = "" }},
		{"missing action", func(e *AuditEvent) { e.Action = "" }},
		{"missing resource type", func(e *AuditEvent) { e.Resource.Type = "" }},
		{"unknown outcome", func(e *AuditEvent) { e.Outcome = "OK" }},
	}
	if err := sampleEvent("01j9e000000000000000000001").Validate(); err != nil {
		t.Fatalf("valid event rejected: %v", err)
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ev := sampleEvent("01j9e000000000000000000001")
			tc.mutate(&ev)
			if err := ev.Validate(); err == nil {
				t.Error("Validate accepted the event")
			}
		})
	}
}
