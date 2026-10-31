package main

import (
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/idekube-project/idekube-platform/internal/config"
	"github.com/idekube-project/idekube-platform/internal/operator"
)

const operatorAuditHelp = `Before it changes anything, the command appends an audit event (actor type OPERATOR, id <OS user>@<hostname>,
the command and its arguments without --config and --set) to the local audit file in observability.audit.localFile.dir,
and does not run when that fails; on a read-only file system point the directory at a writable volume with
IDEKUBE_OBSERVABILITY_AUDIT_LOCAL_FILE_DIR or --set observability.audit.localFile.dir=<dir>. The same event is also
recorded in the database's audit log. When the command then fails, an event with outcome FAILURE and the error follows
it in both.`

func newOperator(cmd *cobra.Command, source *config.Source) (*operator.Operator, error) {
	platformConfig, err := config.Load(source)
	if err != nil {
		return nil, err
	}
	return operator.New(platformConfig, cmd.OutOrStdout(), cmd.ErrOrStderr())
}

// invocation records the positional arguments and the subcommand's own flags as given.
func invocation(cmd *cobra.Command, args []string) operator.Invocation {
	arguments := append([]string{}, args...)
	cmd.LocalNonPersistentFlags().VisitAll(func(flag *pflag.Flag) {
		if flag.Changed {
			arguments = append(arguments, "--"+flag.Name+"="+flag.Value.String())
		}
	})
	return operator.Invocation{Command: cmd.CommandPath(), Arguments: arguments}
}
