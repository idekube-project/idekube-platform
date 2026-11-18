// Package tasks runs periodic background work on one replica at a time.
//
// Every replica competes for a PostgreSQL session advisory lock. The holder is
// the leader and runs the periodic tasks; the server releases the lock the
// moment the leader's connection dies, so failover needs no timeout tuning.
// Tasks must still be idempotent: leadership can move between two runs.
package tasks

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/idekube-project/idekube-platform/backend/core/logging"
)

const (
	// Arbitrary constant shared by all replicas of one database.
	leaderLock = 0x1DEC0BE
	retry      = 5 * time.Second
)

type Periodic struct {
	Name     string
	Interval time.Duration
	Run      func(context.Context) error
}

type Leader struct {
	connConfig *pgx.ConnConfig
	tasks      []Periodic
	leading    atomic.Bool
	log        *slog.Logger
}

func NewLeader(databaseURL string, tasks []Periodic) (*Leader, error) {
	cfg, err := pgx.ParseConfig(databaseURL)
	if err != nil {
		return nil, err
	}
	return &Leader{connConfig: cfg, tasks: tasks, log: logging.For("tasks")}, nil
}

func (l *Leader) IsLeader() bool {
	return l.leading.Load()
}

// Run competes for leadership until ctx ends and runs the tasks while it leads.
func (l *Leader) Run(ctx context.Context) {
	for ctx.Err() == nil {
		if err := l.lead(ctx); err != nil && ctx.Err() == nil {
			l.log.Warn("not leading", "error", err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(retry):
		}
	}
}

// lead holds the lock on a connection of its own, outside any pool, so that
// losing leadership always closes the session that held it.
func (l *Leader) lead(ctx context.Context) error {
	conn, err := pgx.ConnectConfig(ctx, l.connConfig)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()
	var acquired bool
	if err := conn.QueryRow(ctx, "SELECT pg_try_advisory_lock($1)", leaderLock).Scan(&acquired); err != nil || !acquired {
		return err
	}
	l.log.Info("acquired leadership")
	l.leading.Store(true)
	defer l.leading.Store(false)

	running, stop := context.WithCancel(ctx)
	var wg sync.WaitGroup
	defer func() {
		stop()
		wg.Wait()
	}()
	for _, task := range l.tasks {
		wg.Go(func() { l.loop(running, task) })
	}
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(retry):
			if _, err := conn.Exec(ctx, "SELECT 1"); err != nil {
				l.log.Warn("lost leadership", "error", err)
				return nil
			}
		}
	}
}

func (l *Leader) loop(ctx context.Context, task Periodic) {
	for ctx.Err() == nil {
		if err := task.Run(ctx); err != nil && ctx.Err() == nil {
			l.log.Error("task failed", "task", task.Name, "error", err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(task.Interval):
		}
	}
}
