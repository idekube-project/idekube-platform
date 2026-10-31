package fixture

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	"github.com/idekube-project/idekube-platform/internal/core/db"
	"github.com/idekube-project/idekube-platform/internal/core/observability"
	auditv1 "github.com/idekube-project/idekube-platform/internal/gen/idekube/audit/v1"
)

const outboxRows = "SELECT id, generation, txid::text, category, event_name, payload, created_at FROM outbox ORDER BY generation, txid, id"

// DomainEvent returns a DOMAIN outbox event named name with a fresh ID and the proto encoding of payload.
func DomainEvent(t testing.TB, name string, payload proto.Message) db.OutboxEvent {
	t.Helper()
	data, err := proto.Marshal(payload)
	if err != nil {
		t.Fatalf("fixture: encode the payload of %s: %v", name, err)
	}
	return db.OutboxEvent{ID: NewID(), Category: db.OutboxDomain, Name: name, Payload: data}
}

// AppendOutboxEvents commits events in one transaction of runner.
func AppendOutboxEvents(t testing.TB, runner db.TxRunner, events ...db.OutboxEvent) {
	t.Helper()
	outbox := db.NewOutbox()
	err := runner.InTx(t.Context(), db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
		for _, ev := range events {
			if err := outbox.Append(ctx, tx, ev); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("fixture: append outbox events: %v", err)
	}
}

// OutboxEvents returns the committed outbox rows in position order that pass filter; the zero filter passes every row.
// Unlike an outbox cursor it does not wait for the commit watermark, so it also sees rows that readers skip for now.
func OutboxEvents(t testing.TB, runner db.TxRunner, filter db.OutboxFilter) []db.OutboxEvent {
	t.Helper()
	var events []db.OutboxEvent
	err := runner.InTx(t.Context(), db.TxOptions{ReadOnly: true}, func(ctx context.Context, tx db.Tx) error {
		rows, err := tx.Query(ctx, outboxRows)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var ev db.OutboxEvent
			var txid string
			if err := rows.Scan(&ev.ID, &ev.Generation, &txid, &ev.Category, &ev.Name, &ev.Payload, &ev.CreatedAt); err != nil {
				return err
			}
			if ev.TxID, err = strconv.ParseUint(txid, 10, 64); err != nil {
				return err
			}
			if passes(filter, ev) {
				events = append(events, ev)
			}
		}
		return rows.Err()
	})
	if err != nil {
		t.Fatalf("fixture: read the outbox: %v", err)
	}
	return events
}

func passes(filter db.OutboxFilter, ev db.OutboxEvent) bool {
	if len(filter.Categories) > 0 && !slices.Contains(filter.Categories, ev.Category) {
		return false
	}
	return len(filter.NamePrefixes) == 0 || slices.ContainsFunc(filter.NamePrefixes, func(prefix string) bool {
		return strings.HasPrefix(ev.Name, prefix)
	})
}

// AuditEvents decodes, in order, the audit events among outbox events.
func AuditEvents(t testing.TB, events []db.OutboxEvent) []observability.AuditEvent {
	t.Helper()
	var audits []observability.AuditEvent
	for _, ev := range events {
		if ev.Category != db.OutboxAudit {
			continue
		}
		var message auditv1.AuditEvent
		if err := proto.Unmarshal(ev.Payload, &message); err != nil {
			t.Fatalf("fixture: decode audit event %s: %v", ev.ID, err)
		}
		audit, err := observability.AuditEventFromProto(&message)
		if err != nil {
			t.Fatalf("fixture: %v", err)
		}
		audits = append(audits, audit)
	}
	return audits
}
