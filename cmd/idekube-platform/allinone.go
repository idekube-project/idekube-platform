package main

import (
	"github.com/spf13/cobra"

	"github.com/idekube-project/idekube-platform/internal/bootstrap"
	"github.com/idekube-project/idekube-platform/internal/config"
)

func newAllInOneCommand(source *config.Source) *cobra.Command {
	return newProcessCommand("all-in-one", "Run the API server and the controller in one process, for development and small installations",
		bootstrap.ComponentAllInOne, processRoles{server: true, controller: true}, source)
}
