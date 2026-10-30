package main

import (
	"github.com/spf13/cobra"

	"github.com/idekube-project/idekube-platform/internal/version"
)

func newRootCommand() *cobra.Command {
	root := &cobra.Command{
		Use:          "idekube-supervisor",
		Short:        "IDEKube Platform workspace Supervisor",
		SilenceUsage: true,
	}
	root.AddCommand(version.NewCommand())
	return root
}
