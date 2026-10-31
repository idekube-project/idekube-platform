package service_test

import (
	"maps"
	"reflect"
	"slices"
	"testing"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/idekube-project/idekube-platform/internal/core/observability/service"
)

func (e *env) waitRegistered(consumers ...string) {
	e.t.Helper()
	waitFor(e.t, "the sink cursors", func() bool {
		var n int
		e.query("SELECT count(*) FROM outbox_cursors WHERE consumer = ANY($1)", []any{consumers}, &n)
		return n == len(consumers)
	})
}

func deliveredIDs(sink *fakeSink) []string {
	delivered, _, _ := sink.snapshot()
	return slices.Sorted(maps.Keys(delivered))
}

// A sink that keeps failing holds its own cursor and retries with backoff, while audit_events and the other sinks
// keep up; once it recovers it receives everything it missed.
func TestFailingSinkBlocksNeitherTheDispatcherNorOtherSinks(t *testing.T) {
	e := newEnv(t)
	good, bad := newFakeSink(), newFakeSink()
	good.maxBatch = 2
	bad.setFailing(true)
	d, registry := e.dispatcher(e.cursors, noWakeups{}, testConfig(),
		service.AuditSink{Name: "good", Client: good}, service.AuditSink{Name: "bad", Client: bad})
	if got := d.SinkConsumers(); !reflect.DeepEqual(got, []string{"audit.sink.good", "audit.sink.bad"}) {
		t.Fatalf("SinkConsumers = %v", got)
	}
	run(t, d)
	e.waitRegistered("audit.sink.good", "audit.sink.bad")
	registeredAt := e.cursorID("audit.sink.bad")

	ids := e.recordNow(5)
	waitFor(t, "audit_events", func() bool { return reflect.DeepEqual(e.storedIDs(), sorted(ids)) })
	waitFor(t, "the healthy sink", func() bool { return reflect.DeepEqual(deliveredIDs(good), sorted(ids)) })
	waitFor(t, "retries of the failing sink", func() bool { _, attempts, _ := bad.snapshot(); return attempts >= 3 })
	if got := e.cursorID("audit.sink.bad"); got != registeredAt {
		t.Fatalf("the failing sink's cursor moved from %q to %q", registeredAt, got)
	}
	delivered, _, batches := good.snapshot()
	for id, n := range delivered {
		if n != 1 {
			t.Errorf("the healthy sink received %s %d times", id, n)
		}
	}
	for _, n := range batches {
		if n > 2 {
			t.Errorf("the healthy sink received a batch of %d events, above its max_batch 2", n)
		}
	}
	if metricValue(t, registry, "idekube_observability_audit_sink_lag_seconds", map[string]string{"sink": "bad"}) <= 0 {
		t.Error("the failing sink reports no lag")
	}
	if metricValue(t, registry, "idekube_observability_audit_sink_delivery_total", map[string]string{"sink": "bad", "outcome": "failed"}) == 0 {
		t.Error("no failed deliveries counted for the failing sink")
	}

	bad.setFailing(false)
	waitFor(t, "the recovered sink", func() bool { return reflect.DeepEqual(deliveredIDs(bad), sorted(ids)) })
	waitFor(t, "the recovered sink's cursor", func() bool { return e.cursorID("audit.sink.bad") == e.lastOutboxID() })
	if got := metricValue(t, registry, "idekube_observability_audit_sink_delivery_total", map[string]string{"sink": "good", "outcome": "delivered"}); got != float64(len(ids)) {
		t.Errorf("delivered to the healthy sink = %v, want %d", got, len(ids))
	}
}

// With maxAttempts, a batch a sink keeps rejecting is skipped and counted as dropped, so later events still flow.
func TestSinkSkipsABatchAfterMaxAttempts(t *testing.T) {
	e := newEnv(t)
	sink := newFakeSink()
	sink.failIDs = true
	sink.setFailing(true)
	config := testConfig()
	config.MaxAttempts = 2
	d, registry := e.dispatcher(e.cursors, noWakeups{}, config, service.AuditSink{Name: "siem", Client: sink})
	run(t, d)
	e.waitRegistered("audit.sink.siem")
	ids := e.recordTogether(2)
	waitFor(t, "the skipped batch", func() bool { return e.cursorID("audit.sink.siem") == e.lastOutboxID() })
	if _, attempts, _ := sink.snapshot(); attempts != config.MaxAttempts {
		t.Errorf("offered the batch %d times, want %d", attempts, config.MaxAttempts)
	}
	if got := metricValue(t, registry, "idekube_observability_audit_sink_delivery_total", map[string]string{"sink": "siem", "outcome": "dropped"}); got != float64(len(ids)) {
		t.Errorf("dropped = %v, want %d", got, len(ids))
	}
	sink.setFailing(false)
	later := e.recordNow(1)
	waitFor(t, "a later event", func() bool { return reflect.DeepEqual(deliveredIDs(sink), later) })
}

// sinkLag returns the exported idekube_observability_audit_sink_lag_seconds of sink, and false when it is not exported.
func sinkLag(t *testing.T, gatherer prometheus.Gatherer, sink string) (float64, bool) {
	t.Helper()
	families, err := gatherer.Gather()
	if err != nil {
		t.Fatal(err)
	}
	for _, family := range families {
		if family.GetName() != "idekube_observability_audit_sink_lag_seconds" {
			continue
		}
		for _, metric := range family.GetMetric() {
			for _, label := range metric.GetLabel() {
				if label.GetName() == "sink" && label.GetValue() == sink {
					return metric.GetGauge().GetValue(), true
				}
			}
		}
	}
	return 0, false
}

// AC-OBS-002: a replica exports a sink's lag only while it delivers to that sink, so a former global lease holder that
// stopped while retrying a failing sink withdraws the lag instead of reporting a stale age.
func TestSinkLagIsWithdrawnWhenDeliveryStops(t *testing.T) {
	e := newEnv(t)
	sink := newFakeSink()
	sink.setFailing(true)
	d, registry := e.dispatcher(e.cursors, noWakeups{}, testConfig(), service.AuditSink{Name: "siem", Client: sink})
	if _, exported := sinkLag(t, registry, "siem"); exported {
		t.Fatal("a dispatcher that never ran exports the sink lag")
	}
	stop := run(t, d)
	e.waitRegistered("audit.sink.siem")
	e.recordNow(1)
	waitFor(t, "the sink lag", func() bool { lag, _ := sinkLag(t, registry, "siem"); return lag > 0 })
	stop()
	if lag, exported := sinkLag(t, registry, "siem"); exported {
		t.Fatalf("after Run returned the sink lag is still exported as %v", lag)
	}
}
