package operator

import (
	"context"
	"errors"
	"fmt"

	"github.com/idekube-project/idekube-platform/internal/bootstrap"
	"github.com/idekube-project/idekube-platform/internal/core/db"
	"github.com/idekube-project/idekube-platform/internal/core/observability"
)

// MigrateStatus prints the schema version, the dirty flag, the latest embedded version, and the pending migrations.
// It only reads.
func (o *Operator) MigrateStatus(ctx context.Context) error {
	migrator, err := o.migrator()
	if err != nil {
		return err
	}
	status, err := migrator.Status(ctx)
	if err != nil {
		return err
	}
	pending := migrator.Pending(status)
	if err := o.printf("current version: %d\ndirty:           %t\nlatest version:  %d\npending:         %d\n",
		status.Current, status.Dirty, status.Latest, len(pending)); err != nil {
		return err
	}
	for _, migration := range pending {
		if err := o.printf("  %s\n", migration.File); err != nil {
			return err
		}
	}
	switch {
	case status.Dirty:
		return o.printf("migration %d failed and left the schema dirty; nothing of it was applied, and migrate up refuses to run until it is resolved\n", status.Current)
	case status.Current > status.Latest:
		return o.printf("the schema is newer than this binary; it serves it only as the previous release of the schema's version\n")
	}
	return nil
}

// MigrateUp applies the pending migrations. When there are any, it first records platform.migration.applied with the
// observed and the target version in the local audit file and does not migrate when that fails; after the migration
// it records the same event in audit_events. With nothing pending it changes and records nothing.
func (o *Operator) MigrateUp(ctx context.Context, invocation Invocation) error {
	migrator, err := o.migrator()
	if err != nil {
		return err
	}
	status, err := migrator.Status(ctx)
	if err != nil {
		return err
	}
	if status.Dirty {
		return status.Check()
	}
	if status.Current >= status.Latest {
		return o.printf("the database schema is at version %d; no pending migrations\n", status.Current)
	}
	ev := bootstrap.MigrationAppliedEvent(o.actor, status.Current, status.Latest, Component, o.instance)
	ev = o.event(ev.Action, ev.Resource, invocation, ev.Details)
	if err := o.auditLocally(ctx, ev); err != nil {
		return err
	}
	from, to, err := migrator.Up(ctx)
	if err != nil {
		return fmt.Errorf("operator: migrate the database schema from version %d: %w", from, err)
	}
	if err := o.recordInDatabase(ctx, ev); err != nil {
		return fmt.Errorf("operator: migrated the database schema from version %d to %d, but recording audit event %s in the database failed: %w",
			from, to, ev.ID, err)
	}
	return o.printf("migrated the database schema from version %d to %d\naudit event: %s (%s)\n", from, to, ev.ID, ev.Action)
}

func (o *Operator) recordInDatabase(ctx context.Context, ev observability.AuditEvent) (err error) {
	database, err := o.openDB(ctx)
	if err != nil {
		return err
	}
	defer database.Close()
	audited, err := o.openAudited(database)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, audited.Close()) }()
	return audited.runner.InTx(ctx, db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
		return audited.auditor.Record(ctx, tx, ev)
	})
}
