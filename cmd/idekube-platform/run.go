package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/spf13/cobra"

	"github.com/idekube-project/idekube-platform/internal/bootstrap"
	"github.com/idekube-project/idekube-platform/internal/config"
	"github.com/idekube-project/idekube-platform/internal/controller"
	"github.com/idekube-project/idekube-platform/internal/server"
)

type processRoles struct {
	server, controller bool
}

// assembly is one process: the shared bootstrap and the roles its command runs.
type assembly struct {
	process    *bootstrap.Process
	server     *server.Server
	controller *controller.Controller
}

type assemblyOptions struct {
	component string
	instance  string
	roles     processRoles
	stdout    io.Writer
	stderr    io.Writer
}

func assemble(ctx context.Context, platformConfig *config.PlatformConfig, source *config.Source, options assemblyOptions) (*assembly, error) {
	process, err := bootstrap.New(ctx, bootstrap.Options{
		Config:     platformConfig,
		Source:     source,
		Component:  options.component,
		Instance:   options.instance,
		AuditSinks: options.roles.controller,
		Stdout:     options.stdout,
		Stderr:     options.stderr,
	})
	if err != nil {
		return nil, err
	}
	a := &assembly{process: process}
	if options.roles.controller {
		if a.controller, err = controller.New(process); err != nil {
			return nil, errors.Join(err, process.Close(ctx))
		}
	}
	if options.roles.server {
		if a.server, err = server.New(ctx, process); err != nil {
			return nil, errors.Join(err, process.Close(ctx))
		}
	}
	return a, nil
}

func (a *assembly) run(ctx context.Context) error {
	var roles []bootstrap.Role
	if a.server != nil {
		roles = append(roles, a.server)
	}
	if a.controller != nil {
		roles = append(roles, a.controller)
	}
	return a.process.Run(ctx, roles...)
}

func newProcessCommand(use, short, component string, roles processRoles, source *config.Source) *cobra.Command {
	return &cobra.Command{
		Use:   use,
		Short: short,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			platformConfig, err := config.Load(source)
			if err != nil {
				return err
			}
			instance, err := os.Hostname()
			if err != nil {
				return fmt.Errorf("read the hostname, which names this instance: %w", err)
			}
			a, err := assemble(cmd.Context(), platformConfig, source, assemblyOptions{
				component: component,
				instance:  instance,
				roles:     roles,
				stdout:    cmd.OutOrStdout(),
				stderr:    cmd.ErrOrStderr(),
			})
			if err != nil {
				return err
			}
			return a.run(cmd.Context())
		},
	}
}
