// Command idekube-sidecar runs next to every workspace: it follows what the
// workspace's agent serves and writes it where the workspace reads it.
package main

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/caarlos0/env/v11"

	"github.com/idekube-project/idekube-platform/backend/core/config"
	"github.com/idekube-project/idekube-platform/backend/core/logging"
	"github.com/idekube-project/idekube-platform/backend/worker"
	"github.com/idekube-project/idekube-platform/backend/worker/sidecar"
)

type Config struct {
	AgentURL    string `env:"AGENT_URL,required"`
	WorkspaceID string `env:"WORKSPACE_ID,required"`
	AccessToken string `env:"ACCESS_TOKEN,required"`
	// What the agent configures the sidecar with.
	SidecarToken string `env:"SIDECAR_TOKEN"`
	// Legacy comma-separated mount paths (fallback for older pods).
	Mounts []string `env:"MOUNTS" envSeparator:","`
	// JSON mount mapping (virtual workspace path -> isolated sidecar disk path).
	MountsJSON string `env:"MOUNTS_JSON"`
	Dir        string `env:"DIR" envDefault:"/run/idekube"`
	TasksDir   string `env:"TASKS_DIR" envDefault:"/run/idekube-tasks"`
	// How long /healthz waits for the first configuration before opening.
	Patience time.Duration `env:"PATIENCE" envDefault:"60s"`
	// Empty listens on worker.SidecarPort, where the gateway looks.
	Listen string `env:"LISTEN"`
	// Empty listens on worker.SidecarAgentPort when TLSDir is set.
	AgentListen string `env:"AGENT_LISTEN"`
	// Directory holding ca.crt, tls.crt and tls.key for the agent mTLS listener.
	TLSDir   string `env:"TLS_DIR"`
	LogLevel string `env:"LOG_LEVEL" envDefault:"INFO"`
	LogJSON  bool   `env:"LOG_JSON"`
}

func main() {
	// What a clone of a volume runs, in a job of its own.
	if len(os.Args) == 4 && os.Args[1] == "copy" {
		if err := sidecar.Copy(os.Args[2], os.Args[3]); err != nil {
			slog.Error("copying failed", "error", err)
			os.Exit(1)
		}
		return
	}
	// What moves a volume to or from the object store, in a job of its own.
	if len(os.Args) == 4 && os.Args[1] == "transfer" {
		if err := transfer(os.Args[2], os.Args[3]); err != nil {
			slog.Error("transferring failed", "error", err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "probe" {
		slog.Error("failed", "error", probe())
		os.Exit(1)
	}
	if len(os.Args) == 2 && os.Args[1] == "openapi" {
		if err := openapi(); err != nil {
			slog.Error("failed", "error", err)
			os.Exit(1)
		}
		return
	}
	cfg, err := env.ParseAsWithOptions[Config](env.Options{Prefix: "IDEKUBE_"})
	if err == nil {
		err = logging.Setup(cfg.LogLevel, cfg.LogJSON)
	}
	if err != nil {
		slog.Error("failed", "error", err)
		os.Exit(1)
	}
	volumeMounts, err := sidecar.ParseMounts(cfg.MountsJSON, cfg.Mounts)
	if err != nil {
		slog.Error("failed", "error", err)
		os.Exit(1)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	slog.Info("starting", "version", config.Version, "workspace", cfg.WorkspaceID)
	s := sidecar.New(sidecar.Options{
		AgentURL: cfg.AgentURL, Workspace: cfg.WorkspaceID, Token: cfg.AccessToken, AgentToken: cfg.SidecarToken,
		Mounts: cfg.Mounts, VolumeMounts: volumeMounts, Patience: cfg.Patience,
		Dir: cfg.Dir, TasksDir: cfg.TasksDir, Listen: cmp.Or(cfg.Listen, fmt.Sprintf(":%d", worker.SidecarPort)),
		AgentListen: cmp.Or(cfg.AgentListen, fmt.Sprintf(":%d", worker.SidecarAgentPort)), TLSDir: cfg.TLSDir,
		Version: config.Version, Log: logging.For("sidecar"),
	})
	if err := s.Run(ctx); err != nil {
		slog.Error("failed", "error", err)
		os.Exit(1)
	}
}

// probe accepts connections on ProbePort and does nothing else until it
// fails: the agent tries against it whether the cluster enforces network
// policies.
func probe() error {
	listener, err := new(net.ListenConfig).Listen(context.Background(), "tcp", fmt.Sprintf(":%d", worker.ProbePort))
	if err != nil {
		return err
	}
	for {
		conn, err := listener.Accept()
		if err != nil {
			return fmt.Errorf("accepting: %w", err)
		}
		_ = conn.Close()
	}
}

// openapi prints the description of what the sidecar serves to the platform's UI.
func openapi() error {
	mux := http.NewServeMux()
	api := sidecar.API(mux, config.Version)
	(&sidecar.Files{}).Routes(api, mux)
	raw, err := json.Marshal(api.OpenAPI())
	if err != nil {
		return err
	}
	var document any
	if err := json.Unmarshal(raw, &document); err != nil {
		return err
	}
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	return encoder.Encode(document)
}

// transfer moves the volume at dir out to the object store or in from it,
// asking the agent where each object goes with its job's token.
func transfer(direction, dir string) error {
	agentURL, volume := os.Getenv("IDEKUBE_AGENT"), os.Getenv("IDEKUBE_VOLUME")
	id, token := os.Getenv("IDEKUBE_TRANSFER"), os.Getenv("IDEKUBE_TRANSFER_TOKEN")
	client := &http.Client{Timeout: 10 * time.Minute}
	where := func(ctx context.Context, object string) (string, error) {
		r, err := http.NewRequestWithContext(ctx, http.MethodGet,
			fmt.Sprintf("%s/v1/transfers/%s/%s?transfer=%s", agentURL, url.PathEscape(volume), object, url.QueryEscape(id)), nil)
		if err != nil {
			return "", err
		}
		r.Header.Set("Authorization", "Bearer "+token)
		response, err := (&http.Client{Timeout: time.Minute}).Do(r)
		if err != nil {
			return "", err
		}
		defer func() { _ = response.Body.Close() }()
		said, err := io.ReadAll(io.LimitReader(response.Body, 8<<10))
		if err != nil {
			return "", err
		}
		if response.StatusCode != http.StatusOK {
			return "", fmt.Errorf("asking where %s goes: %s %s", object, response.Status, strings.TrimSpace(string(said)))
		}
		return string(said), nil
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	slog.Info("transferring", "direction", direction, "volume", volume)
	switch direction {
	case "out":
		return sidecar.TransferOut(ctx, dir, where, client)
	case "in":
		var maxBytes int64
		if raw := os.Getenv("IDEKUBE_VOLUME_MAX_BYTES"); raw != "" {
			if n, err := strconv.ParseInt(raw, 10, 64); err == nil && n > 0 {
				maxBytes = n
			}
		}
		return sidecar.TransferInWithLimits(ctx, dir, where, client, maxBytes, 0)
	}
	return fmt.Errorf("no transfer %s", direction)
}
