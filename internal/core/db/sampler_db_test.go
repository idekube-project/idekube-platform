package db_test

import (
	"context"
	"reflect"
	"slices"
	"sort"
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
	ownConfig, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	pool, registry := openPool(t, dsn, dbtest.SessionConfig())
	mustExec(t, pool, "DELETE FROM outbox_cursors WHERE consumer = 'audit.dispatcher'") // seeded by a migration
	sampler := newSampler(t, pool, registry)
	store := newCursorStore(t, pool, &fakeReporter{}, registry)
	ids := newULIDs(t)
	ctx := context.Background()
	gauge := func(name string, labels map[string]string) float64 { return metricValue(t, registry, name, labels) }

	report, err := sampler.Sample(ctx, nil)
	if err != nil || report.Generation != 1 || (report.Blocker != nil && report.Blocker.Database == ownConfig.Database) {
		t.Fatalf("Sample on an empty database = %+v (blocker %+v), %v; want no blocker in this database", report, report.Blocker, err)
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
	dbtest.WaitOutboxVisible(t, pool)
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

	// Sessions of other tests on the server that took their transaction ids first stay the blocker until they end.
	b := dbtest.Eventually(t, "the long-report session to hold the oldest transaction id", func() db.WatermarkBlocker {
		if report, err = sampler.Sample(ctx, []string{"audit.sink.siem"}); err != nil {
			t.Fatal(err)
		}
		if report.Blocker == nil {
			return db.WatermarkBlocker{}
		}
		return *report.Blocker
	}, func(blocker db.WatermarkBlocker) bool {
		return blocker.Database == otherConfig.Database && blocker.ApplicationName == "long-report"
	})
	if b.Prepared || b.Started.IsZero() {
		t.Errorf("blocker = %+v, want a running session with its start time", b)
	}
	if !reflect.DeepEqual(report.UnregisteredCursors, []string{"audit.sink.removed"}) || gauge("idekube_db_outbox_unregistered_cursors", nil) != 1 {
		t.Errorf("unregistered cursors = %v", report.UnregisteredCursors)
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

// exportedFamilies returns which of names the registry currently exports with at least one series.
func exportedFamilies(t *testing.T, registry *prometheus.Registry, names ...string) []string {
	t.Helper()
	families, err := registry.Gather()
	if err != nil {
		t.Fatalf("gather metrics: %v", err)
	}
	var exported []string
	for _, family := range families {
		if slices.Contains(names, family.GetName()) && len(family.GetMetric()) > 0 {
			exported = append(exported, family.GetName())
		}
	}
	sort.Strings(exported)
	return exported
}

// AC-OBS-011: the outbox gauges are exported only by the global lease holder; Reset, which the controller calls when
// the replica stops leading, withdraws every one of them until the next sample or cleanup round.
func TestSamplerAndCleanerResetWithdrawTheirGauges(t *testing.T) {
	pool, registry := dbtest.OpenWithRegistry(t, dbtest.SessionConfig())
	sampler := newSampler(t, pool, registry)
	cleaner := newCleaner(t, pool, db.OutboxCleanupConfig{BatchSize: 10, RetentionFloor: 0}, registry)
	appendCommitted(t, pool, newULIDs(t), db.OutboxAudit, "audit.event.recorded", 1)
	gauges := []string{
		"idekube_db_generation",
		"idekube_db_outbox_consumer_lag",
		"idekube_db_outbox_no_durable_consumer",
		"idekube_db_outbox_oldest_row_age_seconds",
		"idekube_db_outbox_rows",
		"idekube_db_outbox_unregistered_cursors",
		"idekube_db_outbox_watermark_blocker_age_seconds",
		"idekube_db_outbox_watermark_lag_seconds",
	}
	ctx := context.Background()
	sample := func() {
		t.Helper()
		if _, err := cleaner.Cleanup(ctx); err != nil {
			t.Fatal(err)
		}
		if _, err := sampler.Sample(ctx, nil); err != nil {
			t.Fatal(err)
		}
	}
	sample()
	if got := exportedFamilies(t, registry, gauges...); !reflect.DeepEqual(got, gauges) {
		t.Fatalf("exported after a sample: %v, want %v", got, gauges)
	}
	sampler.Reset()
	if got := exportedFamilies(t, registry, gauges...); len(got) != 0 {
		t.Fatalf("exported after the sampler's Reset: %v, want none", got)
	}
	if _, err := cleaner.Cleanup(ctx); err != nil {
		t.Fatal(err)
	}
	if got := exportedFamilies(t, registry, gauges...); !reflect.DeepEqual(got, []string{"idekube_db_outbox_no_durable_consumer"}) {
		t.Fatalf("exported after a cleanup round: %v, want only the cleaner's gauge", got)
	}
	cleaner.Reset()
	if got := exportedFamilies(t, registry, gauges...); len(got) != 0 {
		t.Fatalf("exported after the cleaner's Reset: %v, want none", got)
	}
	sample()
	if got := exportedFamilies(t, registry, gauges...); !reflect.DeepEqual(got, gauges) {
		t.Fatalf("exported after sampling again: %v, want %v", got, gauges)
	}
}
