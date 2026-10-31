package operator

import (
	"context"
	"errors"
	"fmt"

	"github.com/idekube-project/idekube-platform/internal/bootstrap"
	"github.com/idekube-project/idekube-platform/internal/core/db"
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

// MigrateUp applies the pending migrations. With nothing pending it changes and records nothing.
func (o *Operator) MigrateUp(ctx context.Context, invocation Invocation) error {
	migrator, err := o.migrator()
	if err != nil {
		return err
	}
	return o.migrateUp(ctx, invocation, migrator)
}

type schemaMigrator interface {
	Status(ctx context.Context) (db.SchemaStatus, error)
	Up(ctx context.Context) (from, to uint, err error)
}

// migrateUp first records platform.migration.applied from the observed to the latest version in the local audit file
// and does not migrate when that fails. When the run moved the schema exactly so, the same event is recorded in
// audit_events. Otherwise, because the run failed, was interrupted, or met another migrator, a FAILURE event follows
// in both: it carries the versions Up returned when the run moved the schema, and the announced ones when it moved
// nothing.
func (o *Operator) migrateUp(ctx context.Context, invocation Invocation, migrator schemaMigrator) error {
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
	switch {
	case err != nil:
		err = fmt.Errorf("operator: migrate the database schema from version %d: %w", from, err)
	case from != status.Current || to != status.Latest:
		err = fmt.Errorf("operator: another migrator ran concurrently: this command found the schema at version %d and left it at %d, "+
			"instead of migrating it from version %d to %d", from, to, status.Current, status.Latest)
	}
	database, poolErr := o.openPool(context.WithoutCancel(ctx))
	if poolErr != nil {
		return errors.Join(err, poolErr)
	}
	defer database.Close()
	if err != nil {
		failure := bootstrap.FailureEvent(ev, err)
		if to > from {
			failure.Details["fromVersion"], failure.Details["toVersion"] = int64(from), int64(to)
		}
		return errors.Join(err, o.recordFailure(ctx, database, ev, failure))
	}
	if err := o.recordInDatabase(ctx, database, ev); err != nil {
		return fmt.Errorf("operator: migrated the database schema from version %d to %d, but %w", from, to, err)
	}
	return o.printf("migrated the database schema from version %d to %d\naudit event: %s (%s)\n", from, to, ev.ID, ev.Action)
}
