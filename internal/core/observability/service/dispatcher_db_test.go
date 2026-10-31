package service_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/idekube-project/idekube-platform/internal/core/db"
	"github.com/idekube-project/idekube-platform/internal/core/db/dbtest"
	"github.com/idekube-project/idekube-platform/internal/core/observability"
	"github.com/idekube-project/idekube-platform/internal/core/observability/obstest"
	"github.com/idekube-project/idekube-platform/internal/core/observability/service"
)

// Events recorded before the dispatcher ever ran are stored: the migration starts its cursor before every row.
func TestDispatcherStoresEventsRecordedBeforeItsFirstRun(t *testing.T) {
	e := newEnv(t)
	var generation int64
	var txid, id string
	e.query("SELECT last_generation, last_txid::text, last_id FROM outbox_cursors WHERE consumer = $1", []any{service.DispatcherConsumer}, &generation, &txid, &id)
	if generation != 0 || txid != "0" || id != "" {
		t.Fatalf("seeded cursor = (%d, %s, %q), want the zero position", generation, txid, id)
	}
	full := auditEvent(time.Now())
	bare := auditEvent(time.Now())
	bare.Actor = observability.AuditActor{Type: db.ActorSystem, ID: "system"}
	bare.Resource = observability.AuditResource{Type: "platform"}
	bare.Details, bare.RequestID, bare.TraceID = nil, "", ""
	ids := append(e.record(full, bare), e.recordNow(4)...)

	d, registry := e.dispatcher(e.cursors, noWakeups{}, testConfig())
	stop := run(t, d)
	waitFor(t, "every recorded event in audit_events", func() bool { return reflect.DeepEqual(e.storedIDs(), sorted(ids)) })
	stop()

	var actorIP, userAgent, teamID, name, requestID, traceID *string
	var details []byte
	var at time.Time
	e.query(`SELECT time, actor_ip, actor_user_agent, team_id, resource_name, details, request_id, trace_id
	           FROM audit_events WHERE id = $1`, []any{full.ID}, &at, &actorIP, &userAgent, &teamID, &name, &details, &requestID, &traceID)
	var gotDetails map[string]any
	if err := json.Unmarshal(details, &gotDetails); err != nil {
		t.Fatal(err)
	}
	if !at.Equal(full.Time.Truncate(time.Microsecond)) || *actorIP != full.Actor.IP || *userAgent != full.Actor.UserAgent ||
		*teamID != full.Resource.TeamID || *name != full.Resource.Name || *requestID != full.RequestID || *traceID != full.TraceID ||
		!reflect.DeepEqual(gotDetails, map[string]any{"workspaceClassId": "large", "token": observability.RedactedValue}) {
		t.Errorf("stored %s %v %v %v %v %v %v %s", at, *actorIP, *userAgent, *teamID, *name, *requestID, *traceID, details)
	}
	var nulls int
	e.query(`SELECT num_nulls(actor_ip, actor_user_agent, resource_id, team_id, resource_name, details, request_id, trace_id)
	           FROM audit_events WHERE id = $1`, []any{bare.ID}, &nulls)
	if nulls != 8 {
		t.Errorf("event without optional fields stored %d NULLs, want 8", nulls)
	}
	if got := eventsTotal(t, registry, "workspace", "success"); got != float64(len(ids)) {
		t.Errorf("audit_events_total{workspace,success} = %v, want %d", got, len(ids))
	}
	obstest.AssertMetricNaming(t, registry)
}

// killingCursor simulates a process killed mid-round: the first Advance of the dispatcher cancels its run and fails,
// after the round has inserted into audit_events in the same transaction.
type killingCursor struct {
	db.OutboxCursor
	kill   context.CancelFunc
	killed atomic.Bool
}

func (c *killingCursor) Advance(ctx context.Context, tx db.Tx, consumer string, pos db.OutboxPosition) error {
	if consumer == service.DispatcherConsumer && c.killed.CompareAndSwap(false, true) {
		c.kill()
		return errors.New("killed mid-round")
	}
	return c.OutboxCursor.Advance(ctx, tx, consumer, pos)
}

// AC-OBS-001: a dispatcher killed mid-round and restarted stores every event exactly once, and replays of the same
// event, from a rewound cursor or from another audit path, collapse by id.
func TestDispatcherResumesAfterAKillWithoutLossOrDuplicates(t *testing.T) {
	e := newEnv(t)
	events := []observability.AuditEvent{auditEvent(time.Now()), auditEvent(time.Now())}
	ids := append(e.record(events...), e.recordNow(5)...)
	// The copy another audit path (gateway shipping) already stored.
	if err := e.exec(`INSERT INTO audit_events (id, time, actor_type, actor_id, action, resource_type, outcome)
	                  VALUES ($1, $2, 'USER', 'u', 'workspace.start', 'workspace', 'SUCCESS')`, events[0].ID, events[0].Time); err != nil {
		t.Fatal(err)
	}
	// Otherwise the killed round may read an empty batch while transactions elsewhere on the server hold the watermark.
	dbtest.WaitOutboxVisible(t, e.pool)

	ctx, kill := context.WithCancel(context.Background())
	killing := &killingCursor{OutboxCursor: e.cursors, kill: kill}
	first, _ := e.dispatcher(killing, noWakeups{}, testConfig())
	if err := first.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if !killing.killed.Load() {
		t.Fatal("the dispatcher was not killed")
	}
	if got := e.storedIDs(); !reflect.DeepEqual(got, []string{events[0].ID}) || e.cursorID(service.DispatcherConsumer) != "" {
		t.Fatalf("after the kill: stored %v, cursor at %q; want only the pre-existing copy and an unmoved cursor", got, e.cursorID(service.DispatcherConsumer))
	}

	second, registry := e.dispatcher(e.cursors, noWakeups{}, testConfig())
	stop := run(t, second)
	waitFor(t, "every event stored after the restart", func() bool { return reflect.DeepEqual(e.storedIDs(), sorted(ids)) })
	waitFor(t, "the dispatcher cursor at the last outbox row", func() bool { return e.cursorID(service.DispatcherConsumer) == e.lastOutboxID() })
	stop()
	if got := eventsTotal(t, registry, "workspace", "success"); got != float64(len(ids)-1) {
		t.Errorf("audit_events_total = %v, want %d: the duplicate is not counted", got, len(ids)-1)
	}

	if err := e.exec("UPDATE outbox_cursors SET last_generation = 0, last_txid = '0', last_id = '' WHERE consumer = $1", service.DispatcherConsumer); err != nil {
		t.Fatal(err)
	}
	third, _ := e.dispatcher(e.cursors, noWakeups{}, testConfig())
	run(t, third)
	waitFor(t, "the replay to finish", func() bool { return e.cursorID(service.DispatcherConsumer) == e.lastOutboxID() })
	var rows, distinct int
	e.query("SELECT count(*), count(DISTINCT id) FROM audit_events", nil, &rows, &distinct)
	if rows != len(ids) || distinct != len(ids) {
		t.Fatalf("after the replay: %d rows, %d distinct ids; want %d of each", rows, distinct, len(ids))
	}
}

// The dispatcher wakes on outbox notifications, not only on its polling interval. The commit watermark is shared by every
// database of the instance, so a transaction of a concurrent test can hide a committed event from the pass its
// notification starts; each further event notifies again, and the interval is an hour.
func TestDispatcherWakesOnOutboxNotifications(t *testing.T) {
	e := newEnv(t)
	listener, err := db.NewOutboxListener(e.dsn, dbtest.SessionConfig(), db.OutboxListenerConfig{
		ReconnectMinBackoff: 10 * time.Millisecond, ReconnectMaxBackoff: time.Second, PingInterval: time.Second,
	}, prometheus.NewRegistry(), discardLogger())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	listening := make(chan error, 1)
	go func() { listening <- listener.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-listening; err != nil {
			t.Errorf("listener Run = %v", err)
		}
	})
	config := testConfig()
	config.Interval = time.Hour
	d, _ := e.dispatcher(e.cursors, listener, config)
	run(t, d)
	time.Sleep(200 * time.Millisecond)
	ids := e.recordNow(2)
	notified := time.Now()
	waitFor(t, "the events announced by NOTIFY", func() bool {
		stored := e.storedIDs()
		if slices.Contains(stored, ids[0]) && slices.Contains(stored, ids[1]) {
			return true
		}
		if time.Since(notified) > 100*time.Millisecond {
			e.recordNow(1)
			notified = time.Now()
		}
		return false
	})
}

func eventsTotal(t *testing.T, registry *prometheus.Registry, prefix, outcome string) float64 {
	t.Helper()
	return metricValue(t, registry, "idekube_observability_audit_events_total", map[string]string{"action_prefix": prefix, "outcome": outcome})
}
