package observability_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/idekube-project/idekube-platform/internal/apiannotations"
	"github.com/idekube-project/idekube-platform/internal/core/db"
	"github.com/idekube-project/idekube-platform/internal/core/observability"
	auditv1 "github.com/idekube-project/idekube-platform/internal/gen/idekube/audit/v1"
	sinkv1 "github.com/idekube-project/idekube-platform/internal/gen/idekube/plugin/audit/v1"
)

func TestRecordAppendsOneRedactedAuditOutboxEvent(t *testing.T) {
	local, _ := openLocalAuditLog(t)
	outbox := &fakeOutbox{}
	auditor := newAuditor(t, outbox)
	ev := auditEvent("workspace.start")
	err := newAuditTxRunner(t, fakeRunner{}, local).InTx(context.Background(), db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
		return auditor.Record(ctx, tx, ev)
	})
	if err != nil {
		t.Fatal(err)
	}
	appended := outbox.appended()
	if len(appended) != 1 {
		t.Fatalf("appended %d outbox events, want 1", len(appended))
	}
	row := appended[0]
	if row.ID != ev.ID || row.Category != db.OutboxAudit || row.Name != observability.AuditEventRecorded {
		t.Fatalf("outbox event = %s %s %s, want %s AUDIT %s", row.ID, row.Category, row.Name, ev.ID, observability.AuditEventRecorded)
	}
	var message auditv1.AuditEvent
	if err := proto.Unmarshal(row.Payload, &message); err != nil {
		t.Fatal(err)
	}
	decoded, err := observability.AuditEventFromProto(&message)
	if err != nil {
		t.Fatal(err)
	}
	want := ev
	want.Details = map[string]any{"workspaceClassId": "large", "password": observability.RedactedValue, "note": "Authorization: " + observability.RedactedValue}
	if !decoded.Time.Equal(want.Time) {
		t.Errorf("time = %s, want %s", decoded.Time, want.Time)
	}
	decoded.Time = want.Time
	if !reflect.DeepEqual(decoded, want) {
		t.Errorf("payload = %+v\nwant      %+v", decoded, want)
	}
}

// INV-OBS-001: an event that cannot reach the outbox fails the caller, and nothing reaches the local audit log.
func TestRecordFailuresFailTheCaller(t *testing.T) {
	outboxDown := errors.New("outbox insert failed")
	invalid := auditEvent("workspace.start")
	invalid.ID = "not-a-ulid"
	tests := []struct {
		name   string
		outbox *fakeOutbox
		ev     observability.AuditEvent
		want   error
	}{
		{name: "outbox failure", outbox: &fakeOutbox{err: outboxDown}, ev: auditEvent("workspace.start"), want: outboxDown},
		{name: "invalid event", outbox: &fakeOutbox{}, ev: invalid},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			local, dir := openLocalAuditLog(t)
			auditor := newAuditor(t, tt.outbox)
			err := newAuditTxRunner(t, fakeRunner{}, local).InTx(context.Background(), db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
				return auditor.Record(ctx, tx, tt.ev)
			})
			if err == nil || (tt.want != nil && !errors.Is(err, tt.want)) {
				t.Fatalf("InTx = %v, want %v", err, tt.want)
			}
			if n := len(tt.outbox.appended()); n != 0 {
				t.Errorf("%d outbox events appended", n)
			}
			if events := localAuditEvents(t, dir); len(events) != 0 {
				t.Errorf("local audit log has %d events", len(events))
			}
		})
	}
}

func TestRecordOutsideAuditTxRunnerFails(t *testing.T) {
	outbox := &fakeOutbox{}
	err := newAuditor(t, outbox).Record(context.Background(), fakeTx{}, auditEvent("workspace.start"))
	if err == nil || !strings.Contains(err.Error(), "AuditTxRunner") {
		t.Fatalf("Record = %v, want an error naming AuditTxRunner", err)
	}
	if len(outbox.appended()) != 0 {
		t.Fatal("an event recorded without AuditTxRunner reached the outbox")
	}
}

// AC-OBS-009 (1): committed events reach the local audit log with the outbox event's id; rolled-back ones never do.
func TestAuditTxRunnerMirrorsOnlyCommittedEvents(t *testing.T) {
	rollback := errors.New("business write failed")
	commitFailed := errors.New("commit failed")
	tests := []struct {
		name      string
		inner     fakeRunner
		fnErr     error
		wantErr   error
		committed bool
	}{
		{name: "commit", committed: true},
		{name: "rollback", fnErr: rollback, wantErr: rollback},
		{name: "commit failure", inner: fakeRunner{commitErr: commitFailed}, wantErr: commitFailed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			local, dir := openLocalAuditLog(t)
			outbox := &fakeOutbox{}
			auditor := newAuditor(t, outbox)
			first, second := auditEvent("workspace.create"), auditEvent("workspace.start")
			err := newAuditTxRunner(t, tt.inner, local).InTx(context.Background(), db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
				for _, ev := range []observability.AuditEvent{first, second} {
					if err := auditor.Record(ctx, tx, ev); err != nil {
						return err
					}
				}
				if len(localAuditEvents(t, dir)) != 0 {
					t.Error("an event reached the local audit log before the transaction ended")
				}
				return tt.fnErr
			})
			if !errors.Is(err, tt.wantErr) || (tt.wantErr == nil) != (err == nil) {
				t.Fatalf("InTx = %v, want %v", err, tt.wantErr)
			}
			mirrored := localAuditEvents(t, dir)
			if !tt.committed {
				if len(mirrored) != 0 {
					t.Fatalf("local audit log has %d events of a transaction that did not commit", len(mirrored))
				}
				return
			}
			for _, row := range outbox.appended() {
				ev, ok := mirrored[row.ID]
				if !ok {
					t.Fatalf("committed event %s is not in the local audit log", row.ID)
				}
				if ev.Details["password"] != observability.RedactedValue {
					t.Errorf("local copy of %s has details %v", row.ID, ev.Details)
				}
			}
			if len(mirrored) != 2 {
				t.Fatalf("local audit log has %d events, want 2", len(mirrored))
			}
		})
	}
}

// A committed transaction stays committed when the local copy fails; the local audit log counts the failure.
func TestAuditTxRunnerKeepsTheCommitWhenTheLocalAppendFails(t *testing.T) {
	local, _ := openLocalAuditLog(t)
	if err := local.Close(); err != nil {
		t.Fatal(err)
	}
	auditor := newAuditor(t, &fakeOutbox{})
	err := newAuditTxRunner(t, fakeRunner{}, local).InTx(context.Background(), db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
		return auditor.Record(ctx, tx, auditEvent("workspace.start"))
	})
	if err != nil {
		t.Fatalf("InTx = %v, want nil after the commit", err)
	}
}

func TestScopeAuditHookRecordsGlobalScopeUse(t *testing.T) {
	local, dir := openLocalAuditLog(t)
	outbox := &fakeOutbox{}
	hook, err := observability.NewScopeAuditHook(newAuditor(t, outbox))
	if err != nil {
		t.Fatal(err)
	}
	actor := db.Actor{Type: db.ActorUser, ID: "01jbx5d5a0000000000000000u"}
	ctx := observability.WithRequestID(context.Background(), "req-7")
	err = newAuditTxRunner(t, fakeRunner{}, local).InTx(ctx, db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
		return hook.OnGlobalScope(ctx, tx, "platform audit query", actor)
	})
	if err != nil {
		t.Fatal(err)
	}
	appended := outbox.appended()
	if len(appended) != 1 {
		t.Fatalf("appended %d events, want 1", len(appended))
	}
	ev := localAuditEvents(t, dir)[appended[0].ID]
	if ev.Action != observability.GlobalScopeUsedAction || ev.Actor.Type != actor.Type || ev.Actor.ID != actor.ID ||
		ev.Details["reason"] != "platform audit query" || ev.RequestID != "req-7" || ev.Outcome != observability.OutcomeSuccess {
		t.Fatalf("recorded %+v", ev)
	}
}

func TestAuditEventFromProtoValidates(t *testing.T) {
	message, err := auditEvent("workspace.start").Proto()
	if err != nil {
		t.Fatal(err)
	}
	breakers := map[string]func(*auditv1.AuditEvent){
		"no time":             func(m *auditv1.AuditEvent) { m.Time = nil },
		"unspecified outcome": func(m *auditv1.AuditEvent) { m.Outcome = auditv1.Outcome_OUTCOME_UNSPECIFIED },
		"no actor":            func(m *auditv1.AuditEvent) { m.Actor = nil },
		"uppercase id":        func(m *auditv1.AuditEvent) { m.Id = strings.ToUpper(m.Id) },
	}
	for name, breakMessage := range breakers {
		broken := proto.CloneOf(message)
		breakMessage(broken)
		if _, err := observability.AuditEventFromProto(broken); err == nil {
			t.Errorf("%s: AuditEventFromProto succeeded", name)
		}
	}
	if _, err := observability.AuditEventFromProto(message); err != nil {
		t.Fatalf("valid event: %v", err)
	}
}

func TestNewAuditEventIDIsALowercaseULID(t *testing.T) {
	ev := auditEvent("workspace.start")
	seen := map[string]bool{}
	for range 1000 {
		ev.ID = observability.NewAuditEventID()
		if err := ev.Validate(); err != nil {
			t.Fatal(err)
		}
		if seen[ev.ID] {
			t.Fatalf("duplicate id %s", ev.ID)
		}
		seen[ev.ID] = true
	}
}

// INV-OBS-007: the audit event payload and the messages that carry it to sinks declare no secret field.
func TestAuditPayloadsDeclareNoSecretFields(t *testing.T) {
	seen := map[protoreflect.FullName]bool{}
	var visit func(protoreflect.MessageDescriptor)
	visit = func(message protoreflect.MessageDescriptor) {
		if seen[message.FullName()] {
			return
		}
		seen[message.FullName()] = true
		fields := message.Fields()
		for i := range fields.Len() {
			field := fields.Get(i)
			if apiannotations.IsSecret(field) {
				t.Errorf("%s is marked secret", field.FullName())
			}
			if field.Message() != nil {
				visit(field.Message())
			}
		}
	}
	visit((&auditv1.AuditEvent{}).ProtoReflect().Descriptor())
	visit((&sinkv1.DeliverRequest{}).ProtoReflect().Descriptor())
	if !seen["idekube.audit.v1.AuditActor"] || !seen["idekube.audit.v1.AuditResource"] {
		t.Fatalf("visited %v", seen)
	}
}
