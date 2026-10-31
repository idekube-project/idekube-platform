package db_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/idekube-project/idekube-platform/internal/core/db"
	"github.com/idekube-project/idekube-platform/internal/core/db/dbtest"
)

func newSampler(t *testing.T, runner db.TxRunner, registerer prometheus.Registerer) *db.Sampler {
	t.Helper()
	s, err := db.NewSampler(runner, registerer)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// AC-OBS-011 (3)(6): gauges follow the outbox, the cursors, and the configured sinks; a write transaction in another
// database of the instance shows up as the watermark blocker, identified without its statement text.
func TestSamplerReportsOutboxState(t *testing.T) {
	dsn := dbtest.NewDatabase(t)
	pool, registry := openPool(t, dsn, dbtest.SessionConfig())
	mustExec(t, pool, "DELETE FROM outbox_cursors WHERE consumer = 'audit.dispatcher'") // seeded by a migration
	sampler := newSampler(t, pool, registry)
	store := newCursorStore(t, pool, &fakeReporter{}, registry)
	ids := newULIDs(t)
	ctx := context.Background()
	gauge := func(name string, labels map[string]string) float64 { return metricValue(t, registry, name, labels) }

	report, err := sampler.Sample(ctx, nil)
	if err != nil || report.Generation != 1 || report.Blocker != nil {
		t.Fatalf("Sample on an empty database = %+v, %v", report, err)
	}
	if gauge("idekube_db_outbox_no_durable_consumer", nil) != 1 || gauge("idekube_db_generation", nil) != 1 {
		t.Fatal("empty database: want no_durable_consumer 1 and generation 1")
	}

	for _, c := range []string{"audit.dispatcher", "audit.sink.siem", "audit.sink.removed"} {
		if err := store.Register(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	appendCommitted(t, pool, ids, db.OutboxAudit, "audit.event.recorded", 3)
	appendCommitted(t, pool, ids, db.OutboxDomain, "workspace.created", 1)
	mustExec(t, pool, "UPDATE outbox SET created_at = now() - interval '1 hour' WHERE category = 'DOMAIN'")
	next(t, pool, store, "audit.dispatcher", db.OutboxFilter{}, 1)

	otherDSN := dbtest.NewEmptyDatabase(t)
	otherConfig, err := pgx.ParseConfig(otherDSN)
	if err != nil {
		t.Fatal(err)
	}
	otherConfig.RuntimeParams["application_name"] = "long-report"
	other, err := pgx.ConnectConfig(ctx, otherConfig)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = other.Close(context.Background()) })
	blocking, err := other.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := blocking.Exec(ctx, "SELECT pg_current_xact_id()"); err != nil {
		t.Fatal(err)
	}
	appendCommitted(t, pool, ids, db.OutboxDomain, "workspace.created", 1)

	report, err = sampler.Sample(ctx, []string{"audit.sink.siem"})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(report.UnregisteredCursors, []string{"audit.sink.removed"}) || gauge("idekube_db_outbox_unregistered_cursors", nil) != 1 {
		t.Errorf("unregistered cursors = %v", report.UnregisteredCursors)
	}
	b := report.Blocker
	if b == nil || b.Database != otherConfig.Database || b.ApplicationName != "long-report" || b.Prepared || b.Started.IsZero() {
		t.Errorf("blocker = %+v, want the session in %s", b, otherConfig.Database)
	}
	for name, want := range map[string]float64{"AUDIT": 3, "DOMAIN": 2} {
		if got := gauge("idekube_db_outbox_rows", map[string]string{"category": name}); got != want {
			t.Errorf("outbox_rows{%s} = %v, want %v", name, got, want)
		}
	}
	for consumer, want := range map[string]float64{"audit.dispatcher": 3, "audit.sink.siem": 4, "audit.sink.removed": 4} {
		if got := gauge("idekube_db_outbox_consumer_lag", map[string]string{"consumer": consumer}); got != want {
			t.Errorf("consumer_lag{%s} = %v, want %v (the row above the watermark does not count)", consumer, got, want)
		}
	}
	if gauge("idekube_db_outbox_oldest_row_age_seconds", nil) < 3600 {
		t.Errorf("oldest row age below the backdated hour")
	}
	if gauge("idekube_db_outbox_watermark_lag_seconds", nil) <= 0 || gauge("idekube_db_outbox_watermark_blocker_age_seconds", nil) <= 0 {
		t.Errorf("watermark lag %v and blocker age %v, want both positive", gauge("idekube_db_outbox_watermark_lag_seconds", nil), gauge("idekube_db_outbox_watermark_blocker_age_seconds", nil))
	}
	if gauge("idekube_db_outbox_no_durable_consumer", nil) != 0 {
		t.Error("no_durable_consumer with registered cursors")
	}

	if err := blocking.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if err := store.Unregister(ctx, "audit.sink.removed"); err != nil {
		t.Fatal(err)
	}
	report, err = sampler.Sample(ctx, []string{"audit.sink.siem"})
	if err != nil || len(report.UnregisteredCursors) != 0 || gauge("idekube_db_outbox_unregistered_cursors", nil) != 0 {
		t.Fatalf("after unregistering = %+v, %v", report, err)
	}
	if report.Blocker != nil && report.Blocker.ApplicationName == "long-report" {
		t.Fatalf("blocker %+v reported after it ended", report.Blocker)
	}
	if _, err := sampler.Sample(ctx, []string{"notifier"}); err == nil {
		t.Error("Sample accepted a non-sink consumer as a configured sink")
	}
}
