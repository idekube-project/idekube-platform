package service_test

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/idekube-project/idekube-platform/internal/core/db"
	"github.com/idekube-project/idekube-platform/internal/core/observability"
)

func partitionName(t time.Time) string {
	return "audit_events_" + t.UTC().Format("200601")
}

func monthStart(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
}

func (e *env) partitionOf(id string) string {
	e.t.Helper()
	var partition string
	e.query("SELECT tableoid::regclass::text FROM audit_events WHERE id = $1", []any{id}, &partition)
	return partition
}

func (e *env) partitionExists(name string) bool {
	e.t.Helper()
	var exists bool
	e.query("SELECT to_regclass($1) IS NOT NULL", []any{name}, &exists)
	return exists
}

// AC-INV-OBS-001: UPDATE, DELETE, and TRUNCATE of audit_events fail for the table owner, on the partitioned table and on
// each partition.
func TestAuditEventsAreAppendOnly(t *testing.T) {
	e := newEnv(t)
	ids := e.recordNow(2)
	d, _ := e.dispatcher(e.cursors, noWakeups{}, testConfig())
	stop := run(t, d)
	waitFor(t, "the events in audit_events", func() bool { return reflect.DeepEqual(e.storedIDs(), sorted(ids)) })
	stop()
	partition := e.partitionOf(ids[0])
	for _, table := range []string{"audit_events", partition} {
		for _, statement := range []string{
			"UPDATE " + table + " SET action = 'tampered'",
			"DELETE FROM " + table,
			"TRUNCATE " + table,
		} {
			err := e.exec(statement)
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
				t.Errorf("%s = %v, want insufficient_privilege", statement, err)
			}
		}
	}
	if got := e.storedIDs(); !reflect.DeepEqual(got, sorted(ids)) {
		t.Fatalf("audit_events changed to %v", got)
	}
}

// Partitions are UTC months, created for the events about to be stored whatever their time, and ahead of time for next month.
func TestAuditEventPartitions(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	var created int
	err := e.pool.InTx(ctx, db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
		if _, err := tx.Exec(ctx, "SET LOCAL TIME ZONE 'America/New_York'"); err != nil {
			return err
		}
		return tx.QueryRow(ctx, "SELECT idk_audit_events_ensure_partitions($1::timestamptz[])",
			[]time.Time{time.Date(2031, 6, 1, 2, 0, 0, 0, time.UTC), time.Date(2031, 6, 30, 23, 0, 0, 0, time.UTC)}).Scan(&created)
	})
	if err != nil || created != 1 || !e.partitionExists("audit_events_203106") || e.partitionExists("audit_events_203105") {
		t.Fatalf("ensure partitions in New York time = %d, %v; want only the UTC month 2031-06", created, err)
	}

	lastMicrosecond := time.Date(2031, 7, 1, 0, 0, 0, 0, time.UTC).Add(-time.Microsecond)
	edges := []observability.AuditEvent{
		auditEvent(lastMicrosecond),
		auditEvent(time.Date(2031, 7, 1, 0, 0, 0, 0, time.UTC)),
		auditEvent(time.Date(2019, 2, 14, 12, 0, 0, 0, time.UTC)),
	}
	ids := e.record(edges...)
	next := partitionName(monthStart(time.Now()).AddDate(0, 1, 0))
	if err := e.exec("DROP TABLE " + next); err != nil {
		t.Fatal(err)
	}
	d, _ := e.dispatcher(e.cursors, noWakeups{}, testConfig())
	run(t, d)
	waitFor(t, "the events of months without partitions", func() bool { return reflect.DeepEqual(e.storedIDs(), sorted(ids)) })
	waitFor(t, "next month's partition", func() bool { return e.partitionExists(next) })
	for i, want := range []string{"audit_events_203106", "audit_events_203107", "audit_events_201902"} {
		if got := e.partitionOf(ids[i]); got != want {
			t.Errorf("event at %s stored in %s, want %s", edges[i].Time, got, want)
		}
	}
	err = e.pool.InTx(ctx, db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
		return tx.QueryRow(ctx, "SELECT idk_audit_events_ensure_partitions($1::timestamptz[])", []time.Time{time.Now(), lastMicrosecond}).Scan(&created)
	})
	if err != nil || created != 0 {
		t.Fatalf("ensuring existing partitions = %d, %v; want 0", created, err)
	}
	if err := e.exec("TRUNCATE " + next); err == nil {
		t.Fatalf("TRUNCATE %s succeeded on a partition the dispatcher created", next)
	}
}
