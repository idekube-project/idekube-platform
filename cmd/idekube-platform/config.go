package main

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/idekube-project/idekube-platform/internal/config"
)

func newConfigCommand(source *config.Source) *cobra.Command {
	command := &cobra.Command{
		Use:   "config",
		Short: "Validate the platform configuration",
		Args:  cobra.NoArgs,
	}
	command.AddCommand(&cobra.Command{
		Use:   "validate",
		Short: "Validate the configuration offline: file, IDEKUBE_* environment, --set overrides, and ${env:...}/${file:...} references",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if _, err := config.Load(source); err != nil {
				return err
			}
			_, err := fmt.Fprintln(cmd.OutOrStdout(), "configuration is valid")
			return err
		},
	})
	return command
}
