package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/idekube-project/idekube-platform/internal/apiserver"
	"github.com/idekube-project/idekube-platform/internal/config"
	"github.com/idekube-project/idekube-platform/internal/core/db"
	"github.com/idekube-project/idekube-platform/internal/core/observability"
)

const (
	MigrationAppliedAction = "platform.migration.applied"
	migrationResourceType  = "platform"
	systemActorID          = "system"
)

func SessionConfig(c config.DBSessionConfig) db.SessionConfig {
	return db.SessionConfig{
		IdleInTransactionSessionTimeout: c.IdleInTransactionSessionTimeout,
		StatementTimeout:                c.StatementTimeout,
		LockTimeout:                     c.LockTimeout,
		WritebackLockTimeout:            c.WritebackLockTimeout,
	}
}

func MigrationConfig(c config.DBMigrationConfig) db.MigrationConfig {
	return db.MigrationConfig{StatementTimeout: c.StatementTimeout}
}

// ListenDSN is the direct connection for LISTEN/NOTIFY: db.listenDsn, or db.dsn when it is empty.
func ListenDSN(c config.DBConfig) string {
	if c.ListenDSN != "" {
		return c.ListenDSN
	}
	return c.DSN
}

// LocalAuditLogConfig is the local audit log of a server, controller, or all-in-one process, or of an operator
// subcommand writing its one event.
func LocalAuditLogConfig(c config.AuditLocalFileConfig, component, instance string) observability.LocalAuditLogConfig {
	return observability.LocalAuditLogConfig{
		Dir:                    c.Dir,
		Component:              component,
		Instance:               instance,
		QueueSize:              c.QueueSize,
		AppendTimeout:          c.AppendTimeout,
		FsyncWindow:            c.FsyncWindow,
		MaxFileSize:            int64(c.MaxFileSize),
		MaxFileAge:             c.MaxFileAge,
		Retention:              c.Retention,
		MaxTotalSize:           int64(c.MaxTotalSize),
		UnhealthyAfterFailures: c.UnhealthyAfterFailures,
		DiskUsageAlertRatio:    c.DiskUsageAlertRatio,
	}
}

// MigrationAppliedEvent records that a process or operator moved the schema from one version to another.
func MigrationAppliedEvent(actor observability.AuditActor, from, to uint, component, instance string) observability.AuditEvent {
	return observability.AuditEvent{
		ID:       observability.NewAuditEventID(),
		Time:     time.Now(),
		Actor:    actor,
		Action:   MigrationAppliedAction,
		Resource: observability.AuditResource{Type: migrationResourceType},
		Outcome:  observability.OutcomeSuccess,
		Details: map[string]any{
			"fromVersion": int64(from),
			"toVersion":   int64(to),
			"component":   component,
			"instance":    instance,
		},
	}
}

// openDatabase opens the pool and fails startup when the database is unreachable, then migrates the schema or, with
// automatic migration off, makes readiness depend on it.
func (p *Process) openDatabase(ctx context.Context) error {
	c := p.Config.DB
	var err error
	if p.DB, err = db.Open(ctx, c.DSN, SessionConfig(c.Session), p.Registry); err != nil {
		return err
	}
	p.onClose(func(context.Context) error { p.DB.Close(); return nil })
	if err := p.DB.Ping(ctx); err != nil {
		return fmt.Errorf("bootstrap: the database is unreachable at startup (check db.dsn): %w", err)
	}
	if err := p.Health.RegisterReadinessCheck("db", p.DB.Ping); err != nil {
		return err
	}
	if p.Auditor, err = observability.NewAuditor(db.NewOutbox()); err != nil {
		return err
	}
	if p.TxRunner, err = observability.NewAuditTxRunner(p.DB, p.LocalAudit, p.Logger); err != nil {
		return err
	}
	if p.JoiningTxRunner, err = apiserver.NewJoiningTxRunner(p.TxRunner); err != nil {
		return err
	}
	if p.ScopeAudit, err = observability.NewScopeAuditHook(p.Auditor); err != nil {
		return err
	}
	if !c.Migration.Auto {
		return p.Health.RegisterReadinessCheck("db-schema", p.DB.CheckSchema)
	}
	return p.migrate(ctx)
}

func (p *Process) migrate(ctx context.Context) error {
	c := p.Config.DB
	migrator, err := db.NewMigrator(c.DSN, SessionConfig(c.Session), MigrationConfig(c.Migration))
	if err != nil {
		return err
	}
	audit := migrationAudit{
		local:     p.LocalAudit,
		runner:    p.DB,
		auditor:   p.Auditor,
		retry:     AuditRetryConfig(p.Config),
		logger:    p.Logger,
		component: p.Component,
		instance:  p.Instance,
	}
	return audit.migrate(ctx, migrator)
}

type upMigrator interface {
	Up(ctx context.Context) (from, to uint, err error)
}

type migrationAudit struct {
	local     *observability.LocalAuditLog
	runner    db.TxRunner
	auditor   *observability.OutboxAuditor
	retry     AuditRetry
	logger    *slog.Logger
	component string
	instance  string
}

// migrate applies the pending migrations. Whenever the run moved the schema version, also when it then failed or was
// interrupted, it records platform.migration.applied with the versions Up returned, FAILURE and the error for a run
// that did not finish: first in the local audit log, then in the outbox with retries, neither stopped by ctx. The
// event is never recorded twice: a restarted process finds the schema at the version the run reached.
func (a migrationAudit) migrate(ctx context.Context, migrator upMigrator) error {
	from, to, err := migrator.Up(ctx)
	if err != nil {
		err = fmt.Errorf("bootstrap: migrate the database schema: %w", err)
	}
	if to <= from {
		if err == nil {
			a.logger.InfoContext(ctx, "the database schema is current", "version", to)
		}
		return err
	}
	ev := MigrationAppliedEvent(observability.AuditActor{Type: db.ActorSystem, ID: systemActorID}, from, to, a.component, a.instance)
	if err != nil {
		ev = FailureEvent(ev, err)
		a.logger.ErrorContext(ctx, "the schema migration stopped after moving the schema version", "from_version", from, "to_version", to,
			observability.FieldError, err)
	} else {
		a.logger.InfoContext(ctx, "migrated the database schema", "from_version", from, "to_version", to)
	}
	recordCtx := context.WithoutCancel(ctx)
	if appendErr := a.local.Append(recordCtx, ev); appendErr != nil {
		a.logger.ErrorContext(ctx, "appending the migration audit event to the local audit log failed", "audit_event_id", ev.ID,
			observability.FieldError, appendErr)
	}
	if recordErr := RecordAppended(recordCtx, a.runner, a.auditor, a.retry, a.logger, ev); recordErr != nil {
		return errors.Join(err, fmt.Errorf("bootstrap: record %s from version %d to %d: %w", MigrationAppliedAction, from, to, recordErr))
	}
	return err
}
