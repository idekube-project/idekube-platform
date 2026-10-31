package observability_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"reflect"
	"slices"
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

// AC-OBS-009 (1): committed events reach the local audit log with the outbox event's id, and so do the events of a
// commit whose outcome is unknown, which are reconciled against audit_events by id; rolled-back ones never do.
func TestAuditTxRunnerMirrorsOnlyCommittedEvents(t *testing.T) {
	rollback := errors.New("business write failed")
	commitFailed := errors.New("commit failed")
	outcomeUnknown := fmt.Errorf("db: commit: %w: %w", db.ErrCommitOutcomeUnknown, io.ErrUnexpectedEOF)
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
		{name: "commit outcome unknown", inner: fakeRunner{commitErr: outcomeUnknown}, wantErr: db.ErrCommitOutcomeUnknown, committed: true},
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
	if err := local.Close(context.Background()); err != nil {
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

// otherRunner opens transactions that are not the ones an AuditTxRunner opened, like a bare pool.
type otherRunner struct{}

func (otherRunner) InTx(ctx context.Context, _ db.TxOptions, fn func(context.Context, db.Tx) error) error {
	return fn(ctx, &fakeTx{})
}

// INV-OBS-001: an event recorded in a transaction other than the one the context's AuditTxRunner opened fails, so it
// never reaches the local audit log as part of the wrong transaction.
func TestRecordInAnotherTransactionFails(t *testing.T) {
	local, dir := openLocalAuditLog(t)
	outbox := &fakeOutbox{}
	auditor := newAuditor(t, outbox)
	var inner error
	err := newAuditTxRunner(t, fakeRunner{}, local).InTx(context.Background(), db.TxOptions{}, func(ctx context.Context, _ db.Tx) error {
		inner = otherRunner{}.InTx(ctx, db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
			return auditor.Record(ctx, tx, auditEvent("workspace.start"))
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if inner == nil || !strings.Contains(inner.Error(), "other than the open one") {
		t.Fatalf("Record in another transaction = %v", inner)
	}
	if len(outbox.appended()) != 0 || len(localAuditEvents(t, dir)) != 0 {
		t.Fatal("an event recorded in another transaction reached the outbox or the local audit log")
	}
}

func TestRecordAfterTheTransactionEndedFails(t *testing.T) {
	local, dir := openLocalAuditLog(t)
	auditor := newAuditor(t, &fakeOutbox{})
	var ended context.Context
	var endedTx db.Tx
	err := newAuditTxRunner(t, fakeRunner{}, local).InTx(context.Background(), db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
		ended, endedTx = ctx, tx
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := auditor.Record(ended, endedTx, auditEvent("workspace.start")); err == nil {
		t.Fatal("Record after the transaction ended succeeded")
	}
	if len(localAuditEvents(t, dir)) != 0 {
		t.Fatal("an event recorded after its transaction ended reached the local audit log")
	}
}

// A transaction opened while the context carries an open one would commit on its own; it fails unless the caller
// opts out through Independent.
func TestAuditTxRunnerRefusesNestedTransactions(t *testing.T) {
	local, _ := openLocalAuditLog(t)
	runner := newAuditTxRunner(t, fakeRunner{}, local)
	called := false
	err := runner.InTx(context.Background(), db.TxOptions{}, func(ctx context.Context, _ db.Tx) error {
		return runner.InTx(ctx, db.TxOptions{}, func(context.Context, db.Tx) error {
			called = true
			return nil
		})
	})
	if !errors.Is(err, observability.ErrNestedTx) || called {
		t.Fatalf("nested InTx = %v (fn called %t), want ErrNestedTx before fn runs", err, called)
	}
}

// A transaction opened after another one ended is independent of it, also under a context derived inside the ended
// one, as when a failed RPC records its FAILURE event after its transaction rolled back.
func TestAuditTxRunnerOpensTransactionsAfterOthersEnded(t *testing.T) {
	local, dir := openLocalAuditLog(t)
	auditor := newAuditor(t, &fakeOutbox{})
	runner := newAuditTxRunner(t, fakeRunner{}, local)
	outer := context.Background()
	var inner context.Context
	err := runner.InTx(outer, db.TxOptions{}, func(ctx context.Context, _ db.Tx) error {
		inner = ctx
		return errors.New("the RPC failed")
	})
	if err == nil {
		t.Fatal("the failing transaction committed")
	}
	for name, ctx := range map[string]context.Context{"outer context": outer, "context of the ended transaction": inner} {
		err := runner.InTx(ctx, db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
			return auditor.Record(ctx, tx, auditEvent("rpc.failed"))
		})
		if err != nil {
			t.Errorf("%s: InTx after the transaction ended: %v", name, err)
		}
	}
	if n := len(localAuditEvents(t, dir)); n != 2 {
		t.Errorf("local audit log holds %d events, want 2", n)
	}
}

// Each transaction of Independent mirrors its events when it commits itself, whatever becomes of the transaction
// open around it.
func TestIndependentTransactionsMirrorOnTheirOwnCommit(t *testing.T) {
	rollback := errors.New("rolled back")
	tests := []struct {
		name               string
		innerErr, outerErr error
		want               []string
	}{
		{name: "inner commits, outer rolls back", outerErr: rollback, want: []string{"batch.item"}},
		{name: "inner rolls back, outer commits", innerErr: rollback, want: []string{"rpc.call"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			local, dir := openLocalAuditLog(t)
			auditor := newAuditor(t, &fakeOutbox{})
			runner := newAuditTxRunner(t, fakeRunner{}, local)
			err := runner.InTx(context.Background(), db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
				err := runner.Independent().InTx(ctx, db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
					if err := auditor.Record(ctx, tx, auditEvent("batch.item")); err != nil {
						return err
					}
					return tt.innerErr
				})
				if !errors.Is(err, tt.innerErr) {
					t.Errorf("independent InTx = %v, want %v", err, tt.innerErr)
				}
				if err := auditor.Record(ctx, tx, auditEvent("rpc.call")); err != nil {
					return err
				}
				return tt.outerErr
			})
			if !errors.Is(err, tt.outerErr) {
				t.Fatalf("outer InTx = %v, want %v", err, tt.outerErr)
			}
			var actions []string
			for _, ev := range localAuditEvents(t, dir) {
				actions = append(actions, ev.Action)
			}
			if !slices.Equal(actions, tt.want) {
				t.Errorf("mirrored %v, want %v", actions, tt.want)
			}
		})
	}
}

// RecordAppended writes the outbox only: the caller already holds the event in the local audit log.
func TestRecordAppendedSkipsTheLocalMirror(t *testing.T) {
	local, dir := openLocalAuditLog(t)
	outbox := &fakeOutbox{}
	auditor := newAuditor(t, outbox)
	ev := auditEvent("platform.migration.applied")
	err := newAuditTxRunner(t, fakeRunner{}, local).InTx(context.Background(), db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
		return auditor.RecordAppended(ctx, tx, ev)
	})
	if err != nil {
		t.Fatal(err)
	}
	if appended := outbox.appended(); len(appended) != 1 || appended[0].ID != ev.ID {
		t.Fatalf("outbox = %v, want %s", appended, ev.ID)
	}
	if events := localAuditEvents(t, dir); len(events) != 0 {
		t.Fatalf("RecordAppended mirrored %d events to the local audit log", len(events))
	}
}
