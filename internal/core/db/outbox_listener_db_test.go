package db_test

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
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

// stallingProxy forwards TCP connections to target; stall makes every connection open at that moment stop forwarding
// without closing, as a half-open connection after a failover does. Connections opened later forward normally.
type stallingProxy struct {
	listener net.Listener
	target   string

	mu      sync.Mutex
	stalls  []chan struct{}
	closers []io.Closer
}

func newStallingProxy(t *testing.T, target string) *stallingProxy {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &stallingProxy{listener: listener, target: target}
	go p.serve()
	t.Cleanup(p.close)
	return p
}

func (p *stallingProxy) serve() {
	for {
		client, err := p.listener.Accept()
		if err != nil {
			return
		}
		server, err := net.Dial("tcp", p.target)
		if err != nil {
			_ = client.Close()
			continue
		}
		stalled := make(chan struct{})
		p.mu.Lock()
		p.stalls = append(p.stalls, stalled)
		p.closers = append(p.closers, client, server)
		p.mu.Unlock()
		go forward(server, client, stalled)
		go forward(client, server, stalled)
	}
}

// forward copies until either side closes; once stalled it reads but never writes again.
func forward(dst io.Writer, src io.Reader, stalled <-chan struct{}) {
	buf := make([]byte, 32*1024)
	for {
		n, err := src.Read(buf)
		select {
		case <-stalled:
			if err != nil {
				return
			}
			continue
		default:
		}
		if n > 0 {
			if _, werr := dst.Write(buf[:n]); werr != nil {
				return
			}
		}
		if err != nil {
			return
		}
	}
}

func (p *stallingProxy) stall() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, stalled := range p.stalls {
		close(stalled)
	}
	p.stalls = nil
}

func (p *stallingProxy) close() {
	_ = p.listener.Close()
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, c := range p.closers {
		_ = c.Close()
	}
}

// throughProxy points dsn at the proxy's address.
func throughProxy(t *testing.T, dsn string, proxy *stallingProxy) string {
	t.Helper()
	host, port, err := net.SplitHostPort(proxy.listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(dsn, "postgres://") && !strings.HasPrefix(dsn, "postgresql://") {
		return dsn + " host=" + host + " port=" + port
	}
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	u.Host = net.JoinHostPort(host, port)
	return u.String()
}

// A half-open connection, which neither answers nor closes, is detected within a ping interval and replaced.
func TestOutboxListenerReplacesAHalfOpenConnection(t *testing.T) {
	dsn := dbtest.NewDatabase(t)
	config, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	proxy := newStallingProxy(t, net.JoinHostPort(config.Host, strconv.Itoa(int(config.Port))))
	listener, err := db.NewOutboxListener(throughProxy(t, dsn, proxy), dbtest.SessionConfig(), listenerConfig(), prometheus.NewRegistry(),
		slog.New(slog.NewTextHandler(t.Output(), nil)))
	if err != nil {
		t.Fatal(err)
	}
	wakeups, cancelWakeups, err := listener.Subscribe(16)
	if err != nil {
		t.Fatal(err)
	}
	defer cancelWakeups()
	ctx, stop := context.WithCancel(context.Background())
	t.Cleanup(stop)
	done := make(chan error, 1)
	go func() { done <- listener.Run(ctx) }()
	if id := nextWakeup(t, wakeups); id != "" {
		t.Fatalf("first wake-up %q, want the empty connect wake-up", id)
	}
	proxy.stall()
	if id := nextWakeup(t, wakeups); id != "" {
		t.Fatalf("wake-up %q after the connection went half-open, want the empty reconnect wake-up", id)
	}
	pool, _ := openPool(t, dsn, dbtest.SessionConfig())
	committed := appendCommitted(t, pool, newULIDs(t), db.OutboxDomain, "workspace.created", 1)[0]
	if id := nextWakeup(t, wakeups); id != committed {
		t.Fatalf("wake-up %q after reconnecting, want %s", id, committed)
	}
	stop()
	if err := <-done; err != nil {
		t.Fatalf("Run = %v after cancellation", err)
	}
}
