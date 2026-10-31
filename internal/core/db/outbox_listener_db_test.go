package db_test

import (
	"context"
	"log/slog"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/idekube-project/idekube-platform/internal/core/db"
	"github.com/idekube-project/idekube-platform/internal/core/db/dbtest"
)

func listenerConfig() db.OutboxListenerConfig {
	return db.OutboxListenerConfig{ReconnectMinBackoff: 10 * time.Millisecond, ReconnectMaxBackoff: 100 * time.Millisecond, PingInterval: 100 * time.Millisecond}
}

const listenerApplication = "idk-outbox-listener"

// withApplicationName tags the listener's connection so the test can find and terminate its backend.
func withApplicationName(t *testing.T, dsn, name string) string {
	t.Helper()
	if !strings.HasPrefix(dsn, "postgres://") && !strings.HasPrefix(dsn, "postgresql://") {
		return dsn + " application_name=" + name
	}
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("application_name", name)
	u.RawQuery = q.Encode()
	return u.String()
}

func nextWakeup(t *testing.T, ch <-chan string) string {
	t.Helper()
	select {
	case id, ok := <-ch:
		if !ok {
			t.Fatal("wake-up channel closed")
		}
		return id
	case <-time.After(waitTimeout):
		t.Fatal("no wake-up")
		return ""
	}
}

// Wake-ups carry the committed event's ID only; rolled-back appends wake nobody; a lost connection is re-established and
// announced with an empty ID; a full subscriber drops wake-ups without blocking the others.
func TestOutboxListenerFansOutWakeups(t *testing.T) {
	dsn := dbtest.NewDatabase(t)
	pool, _ := openPool(t, dsn, dbtest.SessionConfig())
	registry := prometheus.NewRegistry()
	listenDSN := withApplicationName(t, dsn, listenerApplication)
	listener, err := db.NewOutboxListener(listenDSN, dbtest.SessionConfig(), listenerConfig(), registry, slog.New(slog.NewTextHandler(t.Output(), nil)))
	if err != nil {
		t.Fatal(err)
	}
	ids := newULIDs(t)
	wakeups, cancelWakeups, err := listener.Subscribe(16)
	if err != nil {
		t.Fatal(err)
	}
	defer cancelWakeups()
	full, _, err := listener.Subscribe(1)
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- listener.Run(ctx) }()

	if id := nextWakeup(t, wakeups); id != "" {
		t.Fatalf("first wake-up %q, want the empty connect wake-up", id)
	}
	if err := listener.Run(ctx); err == nil {
		t.Fatal("a second Run started")
	}
	committed := appendCommitted(t, pool, ids, db.OutboxDomain, "workspace.created", 1)[0]
	if id := nextWakeup(t, wakeups); id != committed {
		t.Fatalf("wake-up %q, want %s", id, committed)
	}
	rolledBack := beginRaw(t, dsn)
	appendEvent(t, rolledBack, ids.next(), db.OutboxDomain, "workspace.created")
	rolledBack.rollback()
	committed = appendCommitted(t, pool, ids, db.OutboxDomain, "workspace.created", 1)[0]
	if id := nextWakeup(t, wakeups); id != committed {
		t.Fatalf("wake-up %q after a rollback, want %s", id, committed)
	}

	if got := queryString(t, pool, "SELECT count(pg_terminate_backend(pid))::text FROM pg_stat_activity WHERE datname = current_database() AND application_name = $1", listenerApplication); got != "1" {
		t.Fatalf("terminated %s listener backends, want 1", got)
	}
	if id := nextWakeup(t, wakeups); id != "" {
		t.Fatalf("wake-up %q after the connection was killed, want the empty reconnect wake-up", id)
	}
	committed = appendCommitted(t, pool, ids, db.OutboxDomain, "workspace.created", 1)[0]
	if id := nextWakeup(t, wakeups); id != committed {
		t.Fatalf("wake-up %q after reconnecting, want %s", id, committed)
	}
	if dropped := metricValue(t, registry, "idekube_db_outbox_wakeups_dropped_total", nil); dropped < 3 || len(full) != 1 {
		t.Fatalf("dropped %v wake-ups with %d buffered for the full subscriber; want at least 3 dropped", dropped, len(full))
	}

	stop()
	if err := <-done; err != nil {
		t.Fatalf("Run = %v after cancellation", err)
	}
	for range wakeups {
	}
	if _, _, err := listener.Subscribe(1); err == nil {
		t.Fatal("Subscribe succeeded after Run returned")
	}
	if err := listener.Run(context.Background()); err == nil {
		t.Fatal("Run restarted after it returned")
	}
}

func TestNewOutboxListenerValidatesItsInputs(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(t.Output(), nil))
	const dsn = "postgres://nobody@127.0.0.1:1/none"
	for name, config := range map[string]db.OutboxListenerConfig{
		"no backoff":      {ReconnectMaxBackoff: time.Second, PingInterval: time.Second},
		"inverted bounds": {ReconnectMinBackoff: time.Second, ReconnectMaxBackoff: time.Millisecond, PingInterval: time.Second},
		"no ping":         {ReconnectMinBackoff: time.Millisecond, ReconnectMaxBackoff: time.Second},
	} {
		if _, err := db.NewOutboxListener(dsn, dbtest.SessionConfig(), config, prometheus.NewRegistry(), logger); err == nil {
			t.Errorf("%s: accepted %+v", name, config)
		}
	}
	if _, err := db.NewOutboxListener(dsn, dbtest.SessionConfig(), listenerConfig(), prometheus.NewRegistry(), nil); err == nil {
		t.Error("accepted a nil logger")
	}
	if _, err := db.NewOutboxListener("postgres://%zz", dbtest.SessionConfig(), listenerConfig(), prometheus.NewRegistry(), logger); err == nil {
		t.Error("accepted a malformed DSN")
	}
	listener, err := db.NewOutboxListener(dsn, dbtest.SessionConfig(), listenerConfig(), prometheus.NewRegistry(), logger)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := listener.Subscribe(0); err == nil {
		t.Error("Subscribe accepted an unbuffered channel")
	}
}
