// Command idekube-sidecar runs next to every workspace: it follows what the
// workspace's agent serves and writes it where the workspace reads it.
package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/caarlos0/env/v11"

	"github.com/idekube-project/idekube-platform/backend/core/config"
	"github.com/idekube-project/idekube-platform/backend/core/logging"
	"github.com/idekube-project/idekube-platform/backend/worker/sidecar"
)

type Config struct {
	AgentURL    string `env:"AGENT_URL,required"`
	WorkspaceID string `env:"WORKSPACE_ID,required"`
	AccessToken string `env:"ACCESS_TOKEN,required"`
	Dir         string `env:"DIR" envDefault:"/run/idekube"`
	Listen      string `env:"LISTEN" envDefault:":7070"`
	LogLevel    string `env:"LOG_LEVEL" envDefault:"INFO"`
	LogJSON     bool   `env:"LOG_JSON"`
}

func main() {
	cfg, err := env.ParseAsWithOptions[Config](env.Options{Prefix: "IDEKUBE_"})
	if err == nil {
		err = logging.Setup(cfg.LogLevel, cfg.LogJSON, nil)
	}
	if err != nil {
		slog.Error("failed", "error", err)
		os.Exit(1)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	slog.Info("starting", "version", config.Version, "workspace", cfg.WorkspaceID)
	s := sidecar.New(sidecar.Options{
		AgentURL: cfg.AgentURL, Workspace: cfg.WorkspaceID, Token: cfg.AccessToken,
		Dir: cfg.Dir, Listen: cfg.Listen, Log: logging.For("sidecar"),
	})
	if err := s.Run(ctx); err != nil {
		slog.Error("failed", "error", err)
		os.Exit(1)
	}
}
