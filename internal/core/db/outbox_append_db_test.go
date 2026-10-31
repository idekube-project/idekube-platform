package db_test

import (
	"context"
	"errors"
	"testing"

	"github.com/idekube-project/idekube-platform/internal/core/db"
	"github.com/idekube-project/idekube-platform/internal/core/db/dbtest"
)

// AC-ADM-008, AC-ADM-009: appending an event the outbox already holds fails with ErrOutboxEventExists, so a retry
// after a commit that took effect although it was reported as failed can tell that its event is recorded.
func TestAppendOfAnEventTheOutboxHoldsFails(t *testing.T) {
	pool := dbtest.Open(t, dbtest.SessionConfig())
	ev := db.OutboxEvent{ID: newULIDs(t).next(), Category: db.OutboxAudit, Name: "audit.event.recorded"}
	appendEvent := func() error {
		return pool.InTx(context.Background(), db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
			return db.NewOutbox().Append(ctx, tx, ev)
		})
	}
	if err := appendEvent(); err != nil {
		t.Fatalf("first Append: %v", err)
	}
	if err := appendEvent(); !errors.Is(err, db.ErrOutboxEventExists) {
		t.Fatalf("second Append = %v, want ErrOutboxEventExists", err)
	}
	if got := queryString(t, pool, "SELECT count(*)::text FROM outbox WHERE id = $1", ev.ID); got != "1" {
		t.Fatalf("outbox holds the event %s times", got)
	}
}
