package db

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/prometheus/client_golang/prometheus"
)

const outboxChannel = "outbox"

type OutboxListenerConfig struct {
	// Reconnection waits ReconnectMinBackoff after the first failure and doubles up to ReconnectMaxBackoff.
	ReconnectMinBackoff, ReconnectMaxBackoff time.Duration
	// PingInterval bounds how long a silent connection goes unchecked, and how long the check waits for an answer.
	PingInterval time.Duration
}

func (c OutboxListenerConfig) validate() error {
	if c.ReconnectMinBackoff <= 0 || c.ReconnectMaxBackoff < c.ReconnectMinBackoff {
		return fmt.Errorf("db: outbox listener backoff %s..%s must be positive and ordered", c.ReconnectMinBackoff, c.ReconnectMaxBackoff)
	}
	if c.PingInterval <= 0 {
		return fmt.Errorf("db: outbox listener pingInterval %s must be positive", c.PingInterval)
	}
	return nil
}

// OutboxListener holds the LISTEN connection on the direct listen DSN, never a pooled connection, and fans wake-ups out
// to subscribers. Run is the connection's only user; the subscriber set is guarded by mu.
type OutboxListener struct {
	connConfig *pgx.ConnConfig
	config     OutboxListenerConfig
	logger     *slog.Logger
	dropped    prometheus.Counter

	mu          sync.Mutex
	running     bool
	stopped     bool
	subscribers map[*outboxSubscriber]struct{}
}

type outboxSubscriber struct {
	ch chan string
}

func NewOutboxListener(listenDSN string, session SessionConfig, config OutboxListenerConfig, registerer prometheus.Registerer, logger *slog.Logger) (*OutboxListener, error) {
	if err := session.validate(); err != nil {
		return nil, err
	}
	if err := config.validate(); err != nil {
		return nil, err
	}
	if logger == nil {
		return nil, errors.New("db: outbox listener needs a logger")
	}
	connConfig, err := pgx.ParseConfig(listenDSN)
	if err != nil {
		return nil, fmt.Errorf("db: parse listen DSN: %w", err)
	}
	for name, value := range session.runtimeParams() {
		connConfig.RuntimeParams[name] = value
	}
	dropped, err := registerCollector(registerer, prometheus.NewCounter(counterOpts("outbox_wakeups_dropped_total",
		"Outbox wake-ups not delivered because a subscriber's buffer was full; subscribers rescan, so none is lost.")))
	if err != nil {
		return nil, err
	}
	return &OutboxListener{
		connConfig:  connConfig,
		config:      config,
		logger:      logger,
		dropped:     dropped,
		subscribers: map[*outboxSubscriber]struct{}{},
	}, nil
}

// Subscribe returns a channel of outbox IDs. An empty ID follows every (re)connection: notifications sent while
// disconnected are lost, so the subscriber rescans. A full buffer drops the wake-up. The channel closes on cancel or when
// Run returns.
func (l *OutboxListener) Subscribe(buffer int) (<-chan string, func(), error) {
	if buffer < 1 {
		return nil, nil, fmt.Errorf("db: outbox subscription buffer %d must be at least 1", buffer)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.stopped {
		return nil, nil, errors.New("db: outbox listener has stopped")
	}
	sub := &outboxSubscriber{ch: make(chan string, buffer)}
	l.subscribers[sub] = struct{}{}
	cancel := func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		if _, ok := l.subscribers[sub]; ok {
			delete(l.subscribers, sub)
			close(sub.ch)
		}
	}
	return sub.ch, cancel, nil
}

// Run listens until ctx is canceled, reconnecting with bounded backoff, and returns nil on cancellation. It may run once.
func (l *OutboxListener) Run(ctx context.Context) error {
	l.mu.Lock()
	if l.running || l.stopped {
		l.mu.Unlock()
		return errors.New("db: outbox listener is already running or has stopped")
	}
	l.running = true
	l.mu.Unlock()
	defer l.stop()

	backoff := l.config.ReconnectMinBackoff
	for {
		connected, err := l.listen(ctx)
		if ctx.Err() != nil {
			return nil
		}
		if connected {
			backoff = l.config.ReconnectMinBackoff
		}
		l.logger.WarnContext(ctx, "outbox listener connection lost; reconnecting", "error", err, "backoff", backoff)
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil
		case <-timer.C:
		}
		backoff = min(2*backoff, l.config.ReconnectMaxBackoff)
	}
}

// listen serves one connection until it fails or ctx is canceled; connected reports whether LISTEN took effect.
func (l *OutboxListener) listen(ctx context.Context) (connected bool, err error) {
	conn, err := pgx.ConnectConfig(ctx, l.connConfig)
	if err != nil {
		return false, fmt.Errorf("db: outbox listener connect: %w", err)
	}
	defer func() {
		if closeErr := conn.Close(context.WithoutCancel(ctx)); closeErr != nil {
			l.logger.WarnContext(ctx, "closing the outbox listener connection failed", "error", closeErr)
		}
	}()
	if _, err := conn.Exec(ctx, "LISTEN "+outboxChannel); err != nil {
		return false, fmt.Errorf("db: outbox listener: %w", err)
	}
	l.broadcast("")
	for {
		waitCtx, cancel := context.WithTimeout(ctx, l.config.PingInterval)
		notification, err := conn.WaitForNotification(waitCtx)
		cancel()
		switch {
		case err == nil:
			l.broadcast(notification.Payload)
		case ctx.Err() != nil:
			return true, nil
		case errors.Is(err, context.DeadlineExceeded):
			if err := l.ping(ctx, conn); err != nil {
				return true, fmt.Errorf("db: outbox listener ping: %w", err)
			}
		default:
			return true, fmt.Errorf("db: outbox listener: %w", err)
		}
	}
}

// ping waits at most PingInterval: on a half-open connection, such as after a failover, it would otherwise wait for
// the TCP stack to give up.
func (l *OutboxListener) ping(ctx context.Context, conn *pgx.Conn) error {
	ctx, cancel := context.WithTimeout(ctx, l.config.PingInterval)
	defer cancel()
	return conn.Ping(ctx)
}

func (l *OutboxListener) broadcast(id string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for sub := range l.subscribers {
		select {
		case sub.ch <- id:
		default:
			l.dropped.Inc()
		}
	}
}

func (l *OutboxListener) stop() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.stopped = true
	for sub := range l.subscribers {
		delete(l.subscribers, sub)
		close(sub.ch)
	}
}
