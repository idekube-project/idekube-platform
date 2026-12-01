// Command idekube is the IDEKube Platform control plane.
//
// A distribution with other plugins is a copy of this file whose build lists
// them instead of, or besides, the plugins package.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/idekube-project/idekube-platform/backend/app"
	"github.com/idekube-project/idekube-platform/backend/core/bus"
	"github.com/idekube-project/idekube-platform/backend/core/config"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/logging"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/ops"
	"github.com/idekube-project/idekube-platform/backend/core/trace"
	"github.com/idekube-project/idekube-platform/backend/migrations"
	"github.com/idekube-project/idekube-platform/backend/modules"
	"github.com/idekube-project/idekube-platform/backend/modules/backup"
	"github.com/idekube-project/idekube-platform/backend/modules/worker"
	"github.com/idekube-project/idekube-platform/backend/plugins"
)

const usage = `usage: idekube <command>

commands:
  serve     Run the API server.
  migrate   Bring the database schema up to date and create the first
            administrator. Safe to run concurrently.
  reseal    Re-encrypt database secrets sealed with a previous secret key
            under the current IDEKUBE_SECRET_KEY.
  openapi   Print the OpenAPI document.
  restore <backup>
            Replace what the database holds with a backup: a file, - for
            standard input, or the name of one in the object store. The
            schema is brought up to date first and must be the one the
            backup was taken of.
`

func main() {
	if len(os.Args) != 2 && (len(os.Args) != 3 || os.Args[1] != "restore") {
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
	case "reseal":
		err = reseal(ctx, cfg)
	case "openapi":
		err = openapi(cfg)
	case "restore":
		err = restore(ctx, cfg, os.Args[2])
	default:
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	if err != nil {
		slog.Error("failed", "command", os.Args[1], "error", err)
		os.Exit(1)
	}
}

// build lists the modules of this build: the built-in ones, then the plugins.
func build(d *module.Deps) []*module.Module {
	platform := modules.Builtin(d, worker.New(d))
	return append(platform.Modules, plugins.All(d, platform)...)
}

func serve(ctx context.Context, cfg config.Config) error {
	tracer, err := trace.Init(ctx, trace.Config{
		Endpoint:       cfg.OTLPEndpoint,
		Protocol:       cfg.OTLPProtocol,
		Insecure:       cfg.OTLPInsecure,
		SampleRatio:    cfg.OTLPSampleRatio,
		ServiceName:    cfg.OTLPServiceName,
		ServiceVersion: config.Version,
		InstanceID:     cfg.Replica,
	})
	if err != nil {
		return fmt.Errorf("init tracing: %w", err)
	}
	defer func() {
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := tracer.Shutdown(shutCtx); err != nil {
			slog.Warn("trace shutdown failed", "error", err)
		}
	}()

	pool, b, err := app.Connect(ctx, cfg)
	if err != nil {
		return err
	}
	var readPool *pgxpool.Pool
	if cfg.DatabaseReadURL != "" {
		readPool, err = db.OpenRead(ctx, cfg.DatabaseReadURL)
		if err != nil {
			b.Close()
			pool.Close()
			return err
		}
	}
	a, err := app.Assemble(cfg, pool, b, build)
	if err != nil {
		if readPool != nil {
			readPool.Close()
		}
		b.Close()
		pool.Close()
		return err
	}
	if readPool != nil {
		a.WithReadPool(readPool)
	}
	defer a.Close()

	if err := db.RegisterPoolMetrics(a.Deps.Metrics, "primary", pool); err != nil {
		return fmt.Errorf("register primary db pool metrics: %w", err)
	}
	if err := db.RegisterPoolMetrics(a.Deps.Metrics, "read", readPool); err != nil {
		return fmt.Errorf("register read db pool metrics: %w", err)
	}
	if err := bus.RegisterMetrics(a.Deps.Metrics); err != nil {
		return fmt.Errorf("register bus metrics: %w", err)
	}

	if opsSrv := buildOpsServer(cfg, a, pool, readPool, b); opsSrv != nil {
		if err := opsSrv.Start(ctx); err != nil {
			return fmt.Errorf("start ops server: %w", err)
		}
		// Immediately mark /healthz/readiness unready when shutdown begins,
		// before a.Serve finishes its drain settle window.
		done := make(chan struct{})
		go func() {
			select {
			case <-ctx.Done():
				opsSrv.SetReady(false)
			case <-done:
			}
		}()
		defer func() {
			close(done)
			shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := opsSrv.Shutdown(shutCtx); err != nil {
				slog.Warn("ops server shutdown failed", "error", err)
			}
		}()
		opsSrv.MarkStarted()
		opsSrv.SetReady(true)
	}

	return a.Serve(ctx)
}

func buildOpsServer(cfg config.Config, a *app.App, pool, readPool *pgxpool.Pool, b *bus.Bus) *ops.Server {
	addr := cfg.OpsAddr()
	if addr == "" {
		return nil
	}
	deps := []ops.DependencyCheck{
		{Name: "postgres_primary", Check: func(ctx context.Context) error { return pool.Ping(ctx) }},
	}
	if readPool != nil {
		deps = append(deps, ops.DependencyCheck{
			Name:  "postgres_read",
			Check: func(ctx context.Context) error { return readPool.Ping(ctx) },
		})
	}
	if b != nil {
		deps = append(deps, ops.DependencyCheck{
			Name:  "valkey",
			Check: func(ctx context.Context) error { return b.Ping(ctx) },
		})
	}
	gatherer, _ := a.Deps.Metrics.(prometheus.Gatherer)
	return ops.New(ops.Options{
		Addr:         addr,
		Gatherer:     gatherer,
		Readiness:    func(ctx context.Context) error { return pool.Ping(ctx) },
		Dependencies: deps,
		PprofEnabled: cfg.PprofEnabled,
	})
}

func migrate(ctx context.Context, cfg config.Config) error {
	pool, b, err := app.Connect(ctx, cfg)
	if err != nil {
		return err
	}
	a, err := app.Assemble(cfg, pool, b, build)
	if err != nil {
		return err
	}
	defer a.Close()
	if err := migrations.Up(ctx, pool, a.Migrations()...); err != nil {
		return err
	}
	return a.Setup(ctx)
}

func restore(ctx context.Context, cfg config.Config, from string) error {
	pool, b, err := app.Connect(ctx, cfg)
	if err != nil {
		return err
	}
	a, err := app.Assemble(cfg, pool, b, build)
	if err != nil {
		return err
	}
	defer a.Close()
	if err := migrations.Up(ctx, pool, a.Migrations()...); err != nil {
		return err
	}
	var in io.ReadCloser
	switch _, statErr := os.Stat(from); {
	case from == "-":
		in = os.Stdin
	case statErr == nil:
		if in, err = os.Open(from); err != nil {
			return err
		}
	default:
		// The object store as the deployment's settings, or the database's, name it.
		if err := a.Deps.Settings.Reload(ctx); err != nil {
			return err
		}
		if in, err = a.Deps.Objects.Open(ctx, from); err != nil {
			return err
		}
	}
	defer func() { _ = in.Close() }()
	m, err := backup.Restore(ctx, pool, in)
	if err != nil {
		return err
	}
	slog.Info("restored", "taken", m.Taken, "tables", len(m.Tables))
	return nil
}

func reseal(ctx context.Context, cfg config.Config) error {
	pool, b, err := app.Connect(ctx, cfg)
	if err != nil {
		return err
	}
	a, err := app.Assemble(cfg, pool, b, build)
	if err != nil {
		b.Close()
		pool.Close()
		return err
	}
	defer a.Close()
	results, err := a.Reseal(ctx)
	if err != nil {
		return err
	}
	total := 0
	for _, r := range results {
		total += r.Count
		fmt.Printf("%s: %d\n", r.Module, r.Count)
	}
	fmt.Printf("total: %d\n", total)
	return nil
}

func openapi(cfg config.Config) error {
	a, err := app.Assemble(cfg, nil, nil, build)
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
