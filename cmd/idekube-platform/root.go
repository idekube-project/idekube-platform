package main

import (
	"github.com/spf13/cobra"

	"github.com/idekube-project/idekube-platform/internal/config"
	"github.com/idekube-project/idekube-platform/internal/version"
)

func newRootCommand() *cobra.Command {
	root := &cobra.Command{
		Use:          "idekube-platform",
		Short:        "IDEKube Platform control plane",
		Long:         "IDEKube Platform control plane.\n\n" + exitCodesHelp,
		SilenceUsage: true,
	}
	source := config.NewSource()
	source.RegisterFlags(root)
	root.AddCommand(version.NewCommand(), newConfigCommand(source), newServerCommand(source), newControllerCommand(source), newAllInOneCommand(source),
		newMigrateCommand(source), newAdminCommand(source))
	return root
}
