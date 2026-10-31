package operator

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.opentelemetry.io/otel/trace/noop"

	"github.com/idekube-project/idekube-platform/internal/bootstrap"
	"github.com/idekube-project/idekube-platform/internal/core/db"
)

// maxArchiveTimeout is the longest forced WAL switch interval that keeps the recovery point objective of tier A.
const maxArchiveTimeout = 300 * time.Second

const (
	CheckKeyProvider          = "keyProvider"
	CheckDatabase             = "database"
	CheckSchema               = "schema"
	CheckPreparedTransactions = "preparedTransactions"
	CheckOldestTransaction    = "oldestTransaction"
	CheckWALArchiving         = "walArchiving"
	CheckDatabaseIdentity     = "databaseIdentity"
)

// Preflight runs the read-only pre-upgrade checks and prints their report, as text or as JSON. Only failed checks fail
// the command; warnings never do. It is an early warning, not a guard: rollbacks, hookless upgrades, and rollout
// restarts never run it.
func (o *Operator) Preflight(ctx context.Context, asJSON bool) error {
	report := &PreflightReport{}
	report.add(o.checkKeyProvider(ctx))
	database, check := o.checkDatabase(ctx)
	report.add(check)
	dependent := []string{CheckSchema, CheckPreparedTransactions, CheckOldestTransaction, CheckWALArchiving, CheckDatabaseIdentity}
	if database == nil {
		for _, name := range dependent {
			report.add(Check{Name: name, Status: CheckSkip, Message: "skipped: the database is unreachable"})
		}
	} else {
		defer database.Close()
		report.add(o.checkSchema(ctx, database))
		inspection, err := db.InspectServer(ctx, database)
		if err != nil {
			for _, name := range dependent[1:4] {
				report.add(failed(name, "cannot inspect the PostgreSQL instance", err))
			}
		} else {
			report.add(checkPreparedTransactions(inspection))
			report.add(checkOldestTransaction(inspection))
			report.add(checkWALArchiving(inspection))
		}
		report.add(checkDatabaseIdentity(ctx, database))
	}
	report.conclude()
	if err := report.write(o.stdout, asJSON); err != nil {
		return err
	}
	return report.err()
}

func failed(name, message string, err error) Check {
	return Check{Name: name, Status: CheckFail, Message: message + ": " + err.Error(), err: err}
}

func (o *Operator) checkKeyProvider(ctx context.Context) Check {
	envelope, err := bootstrap.NewEnvelope(ctx, o.config, bootstrap.ServiceName+" admin preflight", o.registry, noop.NewTracerProvider(), o.logger)
	if err != nil {
		return failed(CheckKeyProvider, "the KeyProvider cannot start", err)
	}
	if err := envelope.LoadKeys(ctx); err != nil {
		return failed(CheckKeyProvider, "the KeyProvider is unhealthy: loading the keys failed, so new replicas would not become ready", err)
	}
	return Check{Name: CheckKeyProvider, Status: CheckPass, Message: "the KeyProvider is healthy: a generated data key unwrapped to itself"}
}

func (o *Operator) checkDatabase(ctx context.Context) (*db.DB, Check) {
	database, err := o.openDB(ctx)
	if err != nil {
		return nil, Check{Name: CheckDatabase, Status: CheckFail, Message: err.Error(), err: err}
	}
	return database, Check{Name: CheckDatabase, Status: CheckPass, Message: "the database is reachable"}
}

func (o *Operator) checkSchema(ctx context.Context, database *db.DB) Check {
	status, err := database.SchemaStatus(ctx)
	if err != nil {
		return failed(CheckSchema, "cannot read the schema version", err)
	}
	check := Check{Name: CheckSchema, Details: map[string]any{"current": status.Current, "latest": status.Latest, "dirty": status.Dirty}}
	switch {
	case status.Dirty:
		check.Status, check.err = CheckFail, status.Check()
		check.Message = fmt.Sprintf("schema version %d is dirty after a failed migration; no release can migrate it until it is resolved", status.Current)
	case status.Current > status.Latest:
		check.Status = CheckWarn
		check.Message = fmt.Sprintf("schema version %d is newer than version %d of this binary, which serves it only as the previous release", status.Current, status.Latest)
	case status.Current < status.Latest && !o.config.DB.Migration.Auto:
		check.Status = CheckWarn
		check.Message = fmt.Sprintf("schema version %d is behind version %d of this binary and db.migration.auto is off: "+
			"run idekube-platform migrate up before the new release can become ready", status.Current, status.Latest)
	case status.Current < status.Latest:
		check.Status = CheckPass
		check.Message = fmt.Sprintf("schema version %d; this release migrates it to version %d at startup", status.Current, status.Latest)
	default:
		check.Status = CheckPass
		check.Message = fmt.Sprintf("schema version %d is current", status.Current)
	}
	return check
}

func checkPreparedTransactions(inspection db.ServerInspection) Check {
	check := Check{Name: CheckPreparedTransactions, Details: map[string]any{"count": len(inspection.PreparedTransactions)}}
	limit := "not readable"
	if setting := inspection.MaxPreparedTransactions; setting.Visible {
		check.Details["maxPreparedTransactions"] = setting.Value
		limit = fmt.Sprint(setting.Value)
	}
	if len(inspection.PreparedTransactions) == 0 {
		check.Status = CheckPass
		check.Message = "no prepared transactions are left (max_prepared_transactions = " + limit + ")"
		return check
	}
	oldest := inspection.PreparedTransactions[0]
	check.Details["oldestDatabase"], check.Details["oldestPrepared"] = oldest.Database, oldest.Prepared.UTC()
	check.Status = CheckWarn
	check.Message = fmt.Sprintf("%d prepared transactions are left on the instance, the oldest in database %q since %s; "+
		"until they are committed or rolled back they hold back the outbox commit watermark",
		len(inspection.PreparedTransactions), oldest.Database, oldest.Prepared.UTC().Format(time.RFC3339))
	return check
}

func checkOldestTransaction(inspection db.ServerInspection) Check {
	check := Check{Name: CheckOldestTransaction, Status: CheckPass}
	oldest := inspection.OldestTransaction
	if oldest == nil {
		check.Message = "no visible transaction holds a transaction id (sessions of other roles are visible only with pg_read_all_stats)"
		return check
	}
	check.Details = map[string]any{
		"database":        oldest.Database,
		"applicationName": oldest.ApplicationName,
		"started":         oldest.Started.UTC(),
		"prepared":        oldest.Prepared,
	}
	kind := "session"
	if oldest.Prepared {
		kind = "prepared transaction"
	}
	check.Message = fmt.Sprintf("the oldest transaction holding a transaction id is a %s in database %q (application %q) started at %s",
		kind, oldest.Database, oldest.ApplicationName, oldest.Started.UTC().Format(time.RFC3339))
	return check
}

func checkWALArchiving(inspection db.ServerInspection) Check {
	var problems []string
	mode, level := inspection.ArchiveMode, inspection.WALLevel
	switch {
	case !mode.Visible:
		problems = append(problems, "archive_mode is not readable")
	case mode.Value == "off":
		problems = append(problems, "archive_mode is off, so WAL is not archived and the database cannot be restored to a point in time")
	}
	switch {
	case !level.Visible:
		problems = append(problems, "wal_level is not readable")
	case level.Value == "minimal":
		problems = append(problems, "wal_level is minimal; WAL archiving needs replica or logical")
	}
	if mode.Visible && mode.Value != "off" && !archiveDestination(inspection) {
		problems = append(problems, "neither archive_command nor archive_library is set")
	}
	timeout := inspection.ArchiveTimeout
	switch {
	case !timeout.Visible:
		problems = append(problems, "archive_timeout is not readable")
	case timeout.Value == 0:
		problems = append(problems, fmt.Sprintf("archive_timeout is 0, so a quiet database may not archive WAL for a long time; set it to at most %s", seconds(maxArchiveTimeout)))
	case timeout.Value > maxArchiveTimeout:
		problems = append(problems, fmt.Sprintf("archive_timeout is %s, above the %s that bounds the data a restore loses", seconds(timeout.Value), seconds(maxArchiveTimeout)))
	}
	check := Check{Name: CheckWALArchiving, Details: map[string]any{
		"archiveMode":    mode.Value,
		"walLevel":       level.Value,
		"archiveTimeout": seconds(timeout.Value),
	}}
	if len(problems) == 0 {
		check.Status = CheckPass
		check.Message = fmt.Sprintf("WAL archiving is on (archive_mode = %s, wal_level = %s, archive_timeout = %s)", mode.Value, level.Value, seconds(timeout.Value))
		return check
	}
	check.Status = CheckWarn
	check.Message = strings.Join(problems, "; ")
	return check
}

func seconds(d time.Duration) string {
	return fmt.Sprintf("%gs", d.Seconds())
}

func archiveDestination(inspection db.ServerInspection) bool {
	command, library := inspection.ArchiveCommand, inspection.ArchiveLibrary
	return (command.Visible && command.Value != "" && command.Value != "(disabled)") || (library.Visible && library.Value != "")
}

func checkDatabaseIdentity(ctx context.Context, database *db.DB) Check {
	if err := db.CheckIdentityDetection(ctx, database); err != nil {
		return Check{Name: CheckDatabaseIdentity, Status: CheckWarn,
			Message: "database identity detection unavailable: the platform role cannot run pg_control_system() and pg_control_checkpoint() " +
				"or read pg_database.oid, so a restored or switched-over database is recognized only by evidence and explicit declarations: " + err.Error()}
	}
	return Check{Name: CheckDatabaseIdentity, Status: CheckPass, Message: "the platform role can read the database identity"}
}

// PreflightError lists the failed checks; it wraps their errors, so a KeyProvider that cannot start is a
// *bootstrap.PluginError.
type PreflightError struct {
	Failed []string
	Err    error
}

func (e *PreflightError) Error() string {
	return fmt.Sprintf("operator: preflight failed: %s", strings.Join(e.Failed, ", "))
}

func (e *PreflightError) Unwrap() error {
	return e.Err
}

func (r *PreflightReport) err() error {
	var names []string
	var errs []error
	for _, check := range r.Checks {
		if check.Status == CheckFail {
			names = append(names, check.Name)
			errs = append(errs, check.err)
		}
	}
	if len(names) == 0 {
		return nil
	}
	return &PreflightError{Failed: names, Err: errors.Join(errs...)}
}
