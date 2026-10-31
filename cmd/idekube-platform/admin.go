package main

import (
	"github.com/spf13/cobra"

	"github.com/idekube-project/idekube-platform/internal/config"
)

func newAdminCommand(source *config.Source) *cobra.Command {
	command := &cobra.Command{
		Use:   "admin",
		Short: "Operator commands that need the database, the KEK, or the platform configuration",
		Args:  cobra.NoArgs,
	}
	command.AddCommand(newPreflightCommand(source), newOutboxCommand(source))
	return command
}

func newPreflightCommand(source *config.Source) *cobra.Command {
	var asJSON bool
	command := &cobra.Command{
		Use:   "preflight",
		Short: "Check the database, the schema, and the KeyProvider before an upgrade (read-only)",
		Long: `Check before an upgrade, without changing anything and without writing an audit event: that the database is
reachable, the schema version against this binary, that the KeyProvider from plugins[] loads the keys, leftover
prepared transactions and max_prepared_transactions, the oldest transaction holding a transaction id (database,
application, start time; never its statement), WAL archiving (archive_mode, wal_level, archive_command or
archive_library, archive_timeout of at most 300s), and whether the platform role can read the database identity.

The check is optional, for example as a Helm pre-upgrade hook. It is not a rolling-update guarantee: helm rollback,
helm upgrade --no-hooks, kubectl rollout restart, and Compose or all-in-one deployments never run it. During a
KeyProvider outage, rollouts are held back by maxUnavailable: 0 and by new replicas staying unready, not by this check.

Every check reports PASS, WARN, FAIL, or SKIP (a check that needs the unreachable database). Warnings never change the
exit code.

Exit codes:
  0  no check failed
  1  a check failed: the database is unreachable, the schema is dirty, or the KeyProvider cannot load the keys
  2  invalid configuration
  3  the KeyProvider cannot start: an invalid plugins[] entry, or a plugin failure such as an unreadable key file`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			op, err := newOperator(cmd, source)
			if err != nil {
				return err
			}
			return op.Preflight(cmd.Context(), asJSON)
		},
	}
	command.Flags().BoolVar(&asJSON, "json", false, "print the report as JSON")
	return command
}

func newOutboxCommand(source *config.Source) *cobra.Command {
	command := &cobra.Command{
		Use:   "outbox",
		Short: "Manage durable outbox consumers",
		Args:  cobra.NoArgs,
	}
	var reason string
	unregister := &cobra.Command{
		Use:   "unregister-consumer <name> --reason <text>",
		Short: "Unregister the outbox cursor of an audit sink removed from the configuration, so outbox cleanup resumes",
		Long: `Unregister the durable outbox cursor of an audit sink (audit.sink.<name>) that observability.audit.sinks no longer
enables. Its cursor holds back outbox cleanup until it is unregistered. The sink permanently misses every audit event
after the cursor's position, which the command prints and the audit event records with the reason. Only existing
audit sink cursors are accepted.

` + operatorAuditHelp + ` The database copy commits in the transaction that unregisters the cursor.

Exit codes:
  0  the cursor was unregistered
  1  the audit event could not be written to the local audit file (nothing ran), the name is not a registered audit
     sink cursor or names an enabled sink, the reason is empty, the database is unreachable or its schema is behind,
     or the cursor moved while being unregistered
  2  invalid configuration`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			op, err := newOperator(cmd, source)
			if err != nil {
				return err
			}
			return op.UnregisterConsumer(cmd.Context(), invocation(cmd, args), args[0], reason)
		},
	}
	unregister.Flags().StringVar(&reason, "reason", "", "why the consumer is unregistered (required, not empty)")
	command.AddCommand(unregister)
	return command
}
