package main

import (
	"github.com/spf13/cobra"

	"github.com/idekube-project/idekube-platform/internal/config"
)

func newMigrateCommand(source *config.Source) *cobra.Command {
	command := &cobra.Command{
		Use:   "migrate",
		Short: "Show or apply the database schema migrations embedded in this binary",
		Args:  cobra.NoArgs,
	}
	command.AddCommand(&cobra.Command{
		Use:   "status",
		Short: "Print the schema version, the dirty flag, the latest embedded version, and the pending migrations (read-only)",
		Long: `Print the schema version, the dirty flag, the latest embedded version, and the pending migration files.
The command only reads and writes no audit event.

Exit codes:
  0  the status was printed, whatever it is
  1  the database is unreachable or the schema version cannot be read
  2  invalid configuration`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			op, err := newOperator(cmd, source)
			if err != nil {
				return err
			}
			return op.MigrateStatus(cmd.Context())
		},
	}, &cobra.Command{
		Use:   "up",
		Short: "Apply the pending migrations, each bounded by db.migration.statementTimeout",
		Long: `Apply the pending migrations and print the schema version before and after. Each migration runs in one transaction
bounded by db.migration.statementTimeout. With no pending migration the command changes nothing, records nothing, and
exits 0, so it can be repeated. The audit event announces the observed and the latest version; when the run does not
do exactly that, because it fails, is interrupted, or meets another migrator, a FAILURE event with the error follows,
carrying the versions the run moved the schema through, if it moved it at all.

` + operatorAuditHelp + `

Exit codes:
  0  the schema is current: the pending migrations were applied, or there were none
  1  the audit event could not be written to the local audit file (nothing ran), the database is unreachable,
     the schema is dirty, a migration failed, another migrator ran concurrently, or the audit event could not be
     recorded in the database
  2  invalid configuration`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			op, err := newOperator(cmd, source)
			if err != nil {
				return err
			}
			return op.MigrateUp(cmd.Context(), invocation(cmd, args))
		},
	})
	return command
}
