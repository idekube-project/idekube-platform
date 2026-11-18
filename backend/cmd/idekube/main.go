// Command idekube is the IDEKube Platform control plane.
//
// A build with extra compiled-in modules is a copy of this file that adds
// them to the list in build.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/idekube-project/idekube-platform/backend/app"
	"github.com/idekube-project/idekube-platform/backend/core/config"
	"github.com/idekube-project/idekube-platform/backend/core/logging"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/migrations"
	"github.com/idekube-project/idekube-platform/backend/modules"
	"github.com/idekube-project/idekube-platform/backend/modules/user"
	"github.com/idekube-project/idekube-platform/backend/worker"
	"github.com/idekube-project/idekube-platform/backend/worker/kubernetes"
)

const usage = `usage: idekube <command>

commands:
  serve     Run the API server.
  migrate   Bring the database schema up to date and create the first
            administrator. Safe to run concurrently.
  openapi   Print the OpenAPI document.
`

func main() {
	if len(os.Args) != 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	cfg, err := config.Load()
	if err == nil {
		err = logging.Setup(cfg.LogLevel, cfg.LogJSON)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	switch os.Args[1] {
	case "serve":
		err = serve(ctx, cfg)
	case "migrate":
		err = migrate(ctx, cfg)
	case "openapi":
		err = openapi(cfg)
	default:
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	if err != nil {
		slog.Error("failed", "command", os.Args[1], "error", err)
		os.Exit(1)
	}
}

func serve(ctx context.Context, cfg config.Config) error {
	pool, b, err := app.Connect(ctx, cfg)
	if err != nil {
		return err
	}
	drivers := worker.NewRegistry()
	drivers.Register("default", kubernetes.New())
	a, err := app.Assemble(cfg, pool, b, func(d *module.Deps) []*module.Module { return modules.Builtin(d, drivers) })
	if err != nil {
		return err
	}
	defer a.Close()
	return a.Serve(ctx)
}

func migrate(ctx context.Context, cfg config.Config) error {
	pool, b, err := app.Connect(ctx, cfg)
	if err != nil {
		return err
	}
	a, err := app.Assemble(cfg, pool, b, func(d *module.Deps) []*module.Module {
		return modules.Builtin(d, worker.NewRegistry())
	})
	if err != nil {
		return err
	}
	defer a.Close()
	if err := migrations.Up(ctx, pool); err != nil {
		return err
	}
	generated, err := user.New(a.Deps).Bootstrap(ctx, pool, cfg.BootstrapAdminUsername, cfg.BootstrapAdminPassword)
	if generated != "" {
		slog.Warn("created the first administrator", "username", cfg.BootstrapAdminUsername, "password", generated)
	}
	return err
}

func openapi(cfg config.Config) error {
	a, err := app.Assemble(cfg, nil, nil, func(d *module.Deps) []*module.Module {
		return modules.Builtin(d, worker.NewRegistry())
	})
	if err != nil {
		return err
	}
	raw, err := json.Marshal(a.API.OpenAPI())
	if err != nil {
		return err
	}
	// Through a map, so that keys come out sorted and the file diffs well.
	var document any
	if err := json.Unmarshal(raw, &document); err != nil {
		return err
	}
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	return encoder.Encode(document)
}
