package stdout_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"go.opentelemetry.io/otel/trace/noop"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/idekube-project/idekube-platform/internal/core/plugin"
	auditv1 "github.com/idekube-project/idekube-platform/internal/gen/idekube/audit/v1"
	sinkv1 "github.com/idekube-project/idekube-platform/internal/gen/idekube/plugin/audit/v1"
	"github.com/idekube-project/idekube-platform/internal/gen/idekube/plugin/audit/v1/auditv1plugin"
	corev1 "github.com/idekube-project/idekube-platform/internal/gen/idekube/plugin/core/v1"
	"github.com/idekube-project/idekube-platform/plugins/audit/stdout"
)

// specEvent is the example event of the platform audit event schema.
func specEvent(t *testing.T) *auditv1.AuditEvent {
	t.Helper()
	details, err := structpb.NewStruct(map[string]any{"workspaceClassId": "large", "clusterId": "prod-eu-1"})
	if err != nil {
		t.Fatal(err)
	}
	return &auditv1.AuditEvent{
		Id:        "01j9a0000000000000000000ev",
		Time:      timestamppb.New(time.Date(2026, 10, 10, 8, 0, 0, 123_000_000, time.UTC)),
		Actor:     &auditv1.AuditActor{Type: "USER", Id: "01j9a00000000000000000000a", Ip: "203.0.113.5", UserAgent: "Mozilla/5.0 ..."},
		Action:    "workspace.start",
		Resource:  &auditv1.AuditResource{Type: "workspace", Id: "01j9x00000000000000000000x", TeamId: "01j9b00000000000000000000b", Name: "acme-app-feature-x"},
		Outcome:   auditv1.Outcome_SUCCESS,
		Details:   details,
		RequestId: "req_1",
		TraceId:   "4bf92f3577b34da6a3ce929d0e0e4736",
	}
}

const specLine = `{
  "id": "01j9a0000000000000000000ev",
  "time": "2026-10-10T08:00:00.123Z",
  "actor": { "type": "USER", "id": "01j9a00000000000000000000a", "ip": "203.0.113.5", "userAgent": "Mozilla/5.0 ..." },
  "action": "workspace.start",
  "resource": { "type": "workspace", "id": "01j9x00000000000000000000x", "teamId": "01j9b00000000000000000000b", "name": "acme-app-feature-x" },
  "outcome": "SUCCESS",
  "details": { "workspaceClassId": "large", "clusterId": "prod-eu-1" },
  "requestId": "req_1",
  "traceId": "4bf92f3577b34da6a3ce929d0e0e4736"
}`

func newSink(t *testing.T, w *bytes.Buffer) sinkv1.AuditSinkServer {
	t.Helper()
	sink, err := stdout.New(w)(context.Background(), json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	return sink
}

func decodeLines(t *testing.T, output string) []map[string]any {
	t.Helper()
	var lines []map[string]any
	for _, line := range strings.Split(strings.TrimSuffix(output, "\n"), "\n") {
		var decoded map[string]any
		if err := json.Unmarshal([]byte(line), &decoded); err != nil {
			t.Fatalf("line %q: %v", line, err)
		}
		lines = append(lines, decoded)
	}
	return lines
}

func TestDeliverWritesOneLinePerEventInTheAuditSchema(t *testing.T) {
	var out bytes.Buffer
	sink := newSink(t, &out)
	minimal := &auditv1.AuditEvent{
		Id:       "01j9a0000000000000000000ew",
		Time:     timestamppb.New(time.Date(2026, 10, 10, 8, 0, 1, 0, time.UTC)),
		Actor:    &auditv1.AuditActor{Type: "SYSTEM", Id: "system"},
		Action:   "audit.global_scope.used",
		Resource: &auditv1.AuditResource{Type: "global_scope"},
		Outcome:  auditv1.Outcome_DENIED,
	}
	response, err := sink.Deliver(context.Background(), &sinkv1.DeliverRequest{Events: []*auditv1.AuditEvent{specEvent(t), minimal}})
	if err != nil || len(response.GetFailedIds()) != 0 {
		t.Fatalf("Deliver = %v, %v", response, err)
	}
	if strings.Count(out.String(), "\n") != 2 {
		t.Fatalf("output is not two lines: %q", out.String())
	}
	lines := decodeLines(t, out.String())
	var want map[string]any
	if err := json.Unmarshal([]byte(specLine), &want); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(lines[0], want) {
		t.Errorf("line = %v\nwant   %v", lines[0], want)
	}
	wantMinimal := map[string]any{
		"id": "01j9a0000000000000000000ew", "time": "2026-10-10T08:00:01Z", "actor": map[string]any{"type": "SYSTEM", "id": "system"},
		"action": "audit.global_scope.used", "resource": map[string]any{"type": "global_scope"}, "outcome": "DENIED",
	}
	if !reflect.DeepEqual(lines[1], wantMinimal) {
		t.Errorf("line without optional fields = %v\nwant %v", lines[1], wantMinimal)
	}
}

type failingWriter struct {
	after int
	out   bytes.Buffer
}

type shortWriter struct{}

func (shortWriter) Write(p []byte) (int, error) {
	return len(p) - 1, nil
}

// AC-OBS-001: acknowledging a short write would discard an undelivered event when the dispatcher advances.
func TestDeliverDoesNotAcknowledgeShortWrites(t *testing.T) {
	sink, err := stdout.New(shortWriter{})(context.Background(), json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	events := []*auditv1.AuditEvent{specEvent(t), specEvent(t)}
	events[1].Id = "01j9a0000000000000000000e1"
	response, err := sink.Deliver(context.Background(), &sinkv1.DeliverRequest{Events: events})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{events[0].GetId(), events[1].GetId()}; !reflect.DeepEqual(response.GetFailedIds(), want) {
		t.Fatalf("short writes failed ids = %v, want %v", response.GetFailedIds(), want)
	}
}

func (w *failingWriter) Write(p []byte) (int, error) {
	if w.after == 0 {
		return 0, errors.New("stdout closed")
	}
	w.after--
	return w.out.Write(p)
}

func TestDeliverReportsEventsFromTheFirstFailedWrite(t *testing.T) {
	w := &failingWriter{after: 1}
	sink, err := stdout.New(w)(context.Background(), json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	events := []*auditv1.AuditEvent{specEvent(t), specEvent(t), specEvent(t)}
	events[1].Id, events[2].Id = "01j9a0000000000000000000e1", "01j9a0000000000000000000e2"
	response, err := sink.Deliver(context.Background(), &sinkv1.DeliverRequest{Events: events})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{events[1].GetId(), events[2].GetId()}; !reflect.DeepEqual(response.GetFailedIds(), want) {
		t.Fatalf("failed ids = %v, want %v", response.GetFailedIds(), want)
	}
}

func TestConfigIsValidated(t *testing.T) {
	if _, err := stdout.New(&bytes.Buffer{})(context.Background(), json.RawMessage(`{"format": "text"}`)); err == nil {
		t.Error("New accepted an unknown setting")
	}
	if _, err := stdout.New(nil)(context.Background(), json.RawMessage(`{}`)); err == nil {
		t.Error("New accepted no writer")
	}
	sink := newSink(t, &bytes.Buffer{})
	unknown, err := structpb.NewStruct(map[string]any{"format": "text"})
	if err != nil {
		t.Fatal(err)
	}
	for config, wantProblems := range map[*structpb.Struct]bool{nil: false, {}: false, unknown: true} {
		response, err := sink.ValidateConfig(context.Background(), &sinkv1.ValidateConfigRequest{Config: config})
		if err != nil || (len(response.GetProblems()) > 0) != wantProblems {
			t.Errorf("ValidateConfig(%v) = %v, %v; want problems %v", config, response, err, wantProblems)
		}
	}
}

// The builtin registers on the audit.sink.v1 point and serves calls through the generated call wrapper.
func TestBuiltinServesThroughThePluginPoint(t *testing.T) {
	invokers, err := plugin.NewInvokerFactory(prometheus.NewRegistry(), noop.NewTracerProvider(), slog.New(slog.NewTextHandler(io.Discard, nil)), plugin.DefaultInvokerOptions())
	if err != nil {
		t.Fatal(err)
	}
	point := plugin.NewPoint(auditv1plugin.AuditSinkPointSpec(), auditv1plugin.NewAuditSinkBinding(), invokers)
	var out bytes.Buffer
	if err := point.Register(plugin.Builtin[sinkv1.AuditSinkServer]{Name: stdout.Name, ConfigSchema: stdout.ConfigSchema(), New: stdout.New(&out)}); err != nil {
		t.Fatal(err)
	}
	err = point.Build(context.Background(), []plugin.PluginConfig{
		{Name: "audit-stdout", Type: stdout.Name, ExtensionPoint: "audit.sink.v1", Mode: plugin.PluginModeBuiltin, Enabled: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	client, err := point.Get("audit-stdout")
	if err != nil {
		t.Fatal(err)
	}
	descriptor, err := client.Describe(context.Background(), &emptypb.Empty{})
	if err != nil || descriptor.GetType() != stdout.Name || !json.Valid([]byte(descriptor.GetConfigJsonSchema())) {
		t.Fatalf("Describe = %v, %v", descriptor, err)
	}
	health, err := client.Health(context.Background(), &emptypb.Empty{})
	if err != nil || health.GetStatus().GetState() != corev1.HealthStatus_HEALTHY {
		t.Fatalf("Health = %v, %v", health, err)
	}
	if _, err := client.Deliver(context.Background(), &sinkv1.DeliverRequest{Events: []*auditv1.AuditEvent{specEvent(t)}}); err != nil {
		t.Fatal(err)
	}
	if got := decodeLines(t, out.String()); len(got) != 1 || got[0]["id"] != specEvent(t).GetId() {
		t.Fatalf("output %q", out.String())
	}
}
