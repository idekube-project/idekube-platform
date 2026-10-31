package main

import (
	"github.com/spf13/cobra"

	"github.com/idekube-project/idekube-platform/internal/bootstrap"
	"github.com/idekube-project/idekube-platform/internal/config"
)

func newServerCommand(source *config.Source) *cobra.Command {
	return newProcessCommand("server", "Run the API server", bootstrap.ComponentServer, processRoles{server: true}, source)
}
