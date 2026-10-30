package main

import (
	"github.com/spf13/cobra"

	"github.com/idekube-project/idekube-platform/internal/version"
)

func newRootCommand() *cobra.Command {
	root := &cobra.Command{
		Use:          "idekube",
		Short:        "IDEKube Platform command-line client",
		SilenceUsage: true,
	}
	root.AddCommand(version.NewCommand())
	return root
}
