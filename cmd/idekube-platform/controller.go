package main

import (
	"github.com/spf13/cobra"

	"github.com/idekube-project/idekube-platform/internal/bootstrap"
	"github.com/idekube-project/idekube-platform/internal/config"
)

func newControllerCommand(source *config.Source) *cobra.Command {
	return newProcessCommand("controller", "Run the controller: global lease, audit dispatch, and outbox maintenance",
		bootstrap.ComponentController, processRoles{controller: true}, source)
}
