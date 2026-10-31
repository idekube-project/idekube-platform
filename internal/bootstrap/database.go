package bootstrap

import (
	"context"
	"fmt"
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

// migrate applies pending migrations; the process that applied any records platform.migration.applied in the outbox
// and, after the commit, in its local audit log.
func (p *Process) migrate(ctx context.Context) error {
	c := p.Config.DB
	migrator, err := db.NewMigrator(c.DSN, SessionConfig(c.Session), MigrationConfig(c.Migration))
	if err != nil {
		return err
	}
	from, to, err := migrator.Up(ctx)
	if err != nil {
		return fmt.Errorf("bootstrap: migrate the database schema: %w", err)
	}
	if from == to {
		p.Logger.InfoContext(ctx, "the database schema is current", "version", to)
		return nil
	}
	p.Logger.InfoContext(ctx, "migrated the database schema", "from_version", from, "to_version", to)
	ev := MigrationAppliedEvent(observability.AuditActor{Type: db.ActorSystem, ID: systemActorID}, from, to, p.Component, p.Instance)
	err = p.TxRunner.InTx(ctx, db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
		return p.Auditor.Record(ctx, tx, ev)
	})
	if err != nil {
		return fmt.Errorf("bootstrap: record %s from version %d to %d: %w", MigrationAppliedAction, from, to, err)
	}
	return nil
}
