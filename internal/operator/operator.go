// Package operator runs the operator subcommands of idekube-platform: one-shot commands run where the database, the
// KEK, and the platform configuration are reachable, outside the public API and its authorization. A subcommand that
// changes platform state first appends its audit event to the local audit file and does not run when that fails; the
// same event also reaches audit_events through the outbox. When the action then fails, a FAILURE event follows it in
// both.
package operator

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/user"
	"strconv"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/idekube-project/idekube-platform/internal/bootstrap"
	"github.com/idekube-project/idekube-platform/internal/config"
	"github.com/idekube-project/idekube-platform/internal/core/db"
	"github.com/idekube-project/idekube-platform/internal/core/observability"
)

// Component names operator subcommands in logs and local audit file names, apart from the server, controller, and
// all-in-one processes that may share the audit directory.
const Component = "operator"

// Invocation is the command line recorded in an operator audit event. Arguments hold the positional arguments and the
// subcommand's own flags; the global --config and --set flags are left out because --set values may carry secrets.
type Invocation struct {
	Command   string
	Arguments []string
}

// Operator runs one subcommand; its audit actor is <OS user>@<hostname>.
type Operator struct {
	config   *config.PlatformConfig
	logger   *slog.Logger
	actor    observability.AuditActor
	instance string
	registry *prometheus.Registry
	auditor  *observability.OutboxAuditor
	stdout   io.Writer
}

func New(c *config.PlatformConfig, stdout, stderr io.Writer) (*Operator, error) {
	if c == nil || stdout == nil || stderr == nil {
		return nil, errors.New("operator: needs the configuration, stdout, and stderr")
	}
	level, err := bootstrap.SlogLevel(c.Observability.Logging.Level)
	if err != nil {
		return nil, err
	}
	levelVar := new(slog.LevelVar)
	levelVar.Set(level)
	host, err := os.Hostname()
	if err != nil {
		return nil, fmt.Errorf("operator: read the hostname, which identifies the operator in audit events: %w", err)
	}
	auditor, err := observability.NewAuditor(db.NewOutbox())
	if err != nil {
		return nil, err
	}
	return &Operator{
		config:   c,
		logger:   observability.NewLogger(stderr, levelVar, Component),
		actor:    observability.AuditActor{Type: db.ActorOperator, ID: osUser() + "@" + host},
		instance: host,
		registry: prometheus.NewRegistry(),
		auditor:  auditor,
		stdout:   stdout,
	}, nil
}

// osUser falls back to the numeric uid for a user without a name, as in a container without a passwd entry.
func osUser() string {
	if u, err := user.Current(); err == nil && u.Username != "" {
		return u.Username
	}
	return strconv.Itoa(os.Getuid())
}

// AuditError means the operator audit event is not durable in the local audit file, so the subcommand did not run.
type AuditError struct {
	Dir string
	Err error
}

func (e *AuditError) Error() string {
	return fmt.Sprintf("operator: the command did not run because its audit event could not be written to the local audit directory %s "+
		"(point observability.audit.localFile.dir at a writable directory, for example with IDEKUBE_OBSERVABILITY_AUDIT_LOCAL_FILE_DIR "+
		"or --set observability.audit.localFile.dir=<dir>): %v", e.Dir, e.Err)
}

func (e *AuditError) Unwrap() error {
	return e.Err
}

func (o *Operator) event(action string, resource observability.AuditResource, invocation Invocation, details map[string]any) observability.AuditEvent {
	arguments := make([]any, len(invocation.Arguments))
	for i, argument := range invocation.Arguments {
		arguments[i] = argument
	}
	all := map[string]any{"command": invocation.Command, "arguments": arguments}
	for key, value := range details {
		all[key] = value
	}
	return observability.AuditEvent{
		ID:       observability.NewAuditEventID(),
		Time:     time.Now(),
		Actor:    o.actor,
		Action:   action,
		Resource: resource,
		Outcome:  observability.OutcomeSuccess,
		Details:  all,
	}
}

// auditLocally is the fail-closed gate every state-changing subcommand passes before it changes anything.
func (o *Operator) auditLocally(ctx context.Context, ev observability.AuditEvent) error {
	auditConfig := o.localAuditConfig()
	if err := observability.AppendOperatorEvent(ctx, auditConfig, o.logger, ev); err != nil {
		return &AuditError{Dir: auditConfig.Dir, Err: err}
	}
	return nil
}

// recordFailure reports that the action gate announced failed: it appends failure to the local audit file and then
// records gate and failure in audit_events, since gate's database copy commits only with the action. Neither step is
// stopped by ctx, and the database step is retried within bootstrap.AuditRetryConfig.
func (o *Operator) recordFailure(ctx context.Context, runner db.TxRunner, gate, failure observability.AuditEvent) error {
	ctx = context.WithoutCancel(ctx)
	return errors.Join(o.auditLocally(ctx, failure), o.recordInDatabase(ctx, runner, gate, failure))
}

// recordInDatabase records events the local audit file already holds in audit_events through the outbox.
func (o *Operator) recordInDatabase(ctx context.Context, runner db.TxRunner, events ...observability.AuditEvent) error {
	if err := bootstrap.RecordAppended(ctx, runner, o.auditor, bootstrap.AuditRetryConfig(o.config), o.logger, events...); err != nil {
		return fmt.Errorf("operator: record audit event %s in the database: %w", events[0].ID, err)
	}
	return nil
}

func (o *Operator) localAuditConfig() observability.LocalAuditLogConfig {
	return bootstrap.LocalAuditLogConfig(o.config.Observability.Audit.LocalFile, Component, o.instance)
}

// openPool creates the connection pool without connecting, for recording audit events whatever the database's state.
func (o *Operator) openPool(ctx context.Context) (*db.DB, error) {
	c := o.config.DB
	return db.Open(ctx, c.DSN, bootstrap.SessionConfig(c.Session), o.registry)
}

func (o *Operator) openDB(ctx context.Context) (*db.DB, error) {
	database, err := o.openPool(ctx)
	if err != nil {
		return nil, err
	}
	if err := database.Ping(ctx); err != nil {
		database.Close()
		return nil, fmt.Errorf("operator: the database is unreachable (check db.dsn): %w", err)
	}
	return database, nil
}

func (o *Operator) migrator() (*db.Migrator, error) {
	c := o.config.DB
	return db.NewMigrator(c.DSN, bootstrap.SessionConfig(c.Session), bootstrap.MigrationConfig(c.Migration))
}

func (o *Operator) printf(format string, args ...any) error {
	_, err := fmt.Fprintf(o.stdout, format, args...)
	return err
}
