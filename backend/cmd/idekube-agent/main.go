// Command idekube-agent runs in a worker's cluster: it dials the control
// plane and makes the cluster run what the control plane asks for.
package main

import (
	"cmp"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/caarlos0/env/v11"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"

	"github.com/idekube-project/idekube-platform/backend/core/config"
	"github.com/idekube-project/idekube-platform/backend/core/logging"
	"github.com/idekube-project/idekube-platform/backend/worker/agent"
	"github.com/idekube-project/idekube-platform/backend/worker/gateway"
	"github.com/idekube-project/idekube-platform/backend/worker/kubernetes"
	"github.com/idekube-project/idekube-platform/backend/worker/link"
)

type Config struct {
	ControlPlaneURL string `env:"CONTROL_PLANE_URL,required"`
	// The worker's token, or the file it is read from at every dial, e.g. a
	// mounted Secret, which follows a rotation without a restart.
	Token     string `env:"WORKER_TOKEN"`
	TokenFile string `env:"WORKER_TOKEN_FILE"`
	// PEM bundle of the certificates the control plane's chains to: only
	// those are trusted when it is given.
	CAFile string `env:"CA_FILE"`
	// Allows a control plane URL in plain http, which sends the token in the
	// clear: only for one reached inside the cluster.
	Insecure bool `env:"INSECURE"`
	// Namespace workspaces run in; empty is the agent's own.
	Namespace string `env:"NAMESPACE"`
	Domain    string `env:"DOMAIN"`
	Scheme    string `env:"SCHEME" envDefault:"https"`
	// Proxies in front of the gateway that append to X-Forwarded-For, e.g.
	// 1 behind an ingress controller.
	TrustedHops int `env:"TRUSTED_HOPS"`
	// Run without a gateway, e.g. when developing outside a cluster.
	NoGateway bool `env:"NO_GATEWAY"`
	// Where the sidecars of workspaces reach this agent's Listen address.
	SidecarURL string `env:"SIDECAR_URL"`
	// The namespace and labels (k=v,k=v) of the agent's pods, which network
	// policies of workspaces let through.
	AgentNamespace string `env:"AGENT_NAMESPACE"`
	AgentLabels    string `env:"AGENT_LABELS"`
	Listen         string `env:"LISTEN" envDefault:":8081"`
	// Optional separate listen address for /metrics and /standing (e.g. ":9091").
	// When set, /metrics and /standing are served only there so workspace pods
	// reaching Listen for transfers/blobs cannot scrape them.
	MetricsListen string `env:"METRICS_LISTEN"`
	// Kubernetes API client rate limits.
	KubeQPS   float32 `env:"KUBE_QPS" envDefault:"200"`
	KubeBurst int     `env:"KUBE_BURST" envDefault:"400"`
	// Concurrent workers configuring workspace sidecars (clamped to 1..512).
	SidecarPushers int `env:"SIDECAR_PUSHERS" envDefault:"48"`
	// Skip TLS verification when scraping kubelet :10250 directly (e.g. for
	// clusters whose kubelets serve self-signed certificates).
	KubeletInsecureTLS bool `env:"KUBELET_INSECURE_TLS"`
	// Which agent this is among the worker's; the chart gives the pod's UID,
	// and without it the host's name serves.
	Instance string `env:"INSTANCE"`
	// The ConfigMap, in the agent's namespace, where it keeps what it saw of
	// the control plane across restarts.
	Memory string `env:"MEMORY"`
	// The Lease, in the agent's namespace, the worker's agents elect a
	// leader with.
	Lease string `env:"LEASE"`
	// Where the worker's agents tell their standing, as host:port, the host
	// resolving to each of them, e.g. their headless Service.
	Peers string `env:"PEERS"`
	// How long the agent goes on serving once told to stop; longer than
	// Envoy, in its pod, goes on serving.
	Drain time.Duration `env:"DRAIN" envDefault:"15s"`
	// Whether the agent samples what workspaces use from the kubelets, which
	// the chart lets it read through the API server.
	Usage bool `env:"USAGE"`
	// The agents' own Deployment, when the chart lets them upgrade themselves.
	Deployment string `env:"DEPLOYMENT"`
	// Enables /debug/pprof/* on the ops HTTP listener (default false).
	PprofEnabled bool `env:"PPROF_ENABLED"`
	// OpenTelemetry trace exporter configuration (empty endpoint disables export).
	OTLPEndpoint    string  `env:"OTLP_ENDPOINT"`
	OTLPProtocol    string  `env:"OTLP_PROTOCOL" envDefault:"grpc"`
	OTLPInsecure    bool    `env:"OTLP_INSECURE"`
	OTLPSampleRatio float64 `env:"OTLP_SAMPLE_RATIO" envDefault:"0.05"`
	OTLPServiceName string  `env:"OTLP_SERVICE_NAME" envDefault:"idekube-agent"`
	LogLevel        string  `env:"LOG_LEVEL" envDefault:"INFO"`
	LogJSON         bool    `env:"LOG_JSON"`
}

func main() {
	if err := run(); err != nil {
		slog.Error("failed", "error", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := env.ParseAsWithOptions[Config](env.Options{Prefix: "IDEKUBE_"})
	if err != nil {
		return err
	}
	if err := logging.Setup(cfg.LogLevel, cfg.LogJSON); err != nil {
		return err
	}
	if cfg.Token == "" && cfg.TokenFile == "" {
		return errors.New("IDEKUBE_WORKER_TOKEN or IDEKUBE_WORKER_TOKEN_FILE is required")
	}
	if strings.HasPrefix(cfg.ControlPlaneURL, "http://") && !cfg.Insecure {
		return errors.New("IDEKUBE_CONTROL_PLANE_URL is plain http, which would send the token in the clear; " +
			"use https, or set IDEKUBE_INSECURE for a control plane reached inside the cluster")
	}
	client, err := httpClient(cfg.CAFile)
	if err != nil {
		return err
	}
	self, err := kubernetes.ParseAgent(cfg.AgentNamespace, cfg.AgentLabels)
	if err != nil {
		return fmt.Errorf("IDEKUBE_AGENT_LABELS: %w", err)
	}
	self.Memory, self.Lease, self.Deployment = cfg.Memory, cfg.Lease, cfg.Deployment
	cluster, err := kubernetes.ConnectWithOptions(kubernetes.Namespace(cfg.Namespace), cfg.SidecarURL, self, kubernetes.ConnectOptions{
		QPS: cfg.KubeQPS, Burst: cfg.KubeBurst, KubeletInsecureTLS: cfg.KubeletInsecureTLS,
	})
	if err != nil {
		return err
	}
	if cfg.Usage {
		cluster.SampleUsage()
	}
	registry := prometheus.NewRegistry()
	journal := agent.NewJournal(slog.Default().Handler())
	slog.SetDefault(slog.New(journal))
	a := agent.New(agent.Options{
		URL: cfg.ControlPlaneURL, Token: cfg.Token, TokenFile: cfg.TokenFile, Domain: cfg.Domain, Scheme: cfg.Scheme, Instance: cmp.Or(cfg.Instance, hostname()), Peers: cfg.Peers, Drain: cfg.Drain,
		Version: config.Version, HTTP: client, Cluster: cluster, Observe: link.Instrument(registry), Log: logging.For("agent"),
		Journal: journal, PprofEnabled: cfg.PprofEnabled, SidecarPushers: cfg.SidecarPushers, Metrics: registry,
	})
	if !cfg.NoGateway {
		a.Gateway = gateway.New(a.Authorize, cfg.TrustedHops, registry, logging.For("gateway"))
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	shutdownTracing, err := setupTracing(ctx, cfg)
	if err != nil {
		return fmt.Errorf("configuring tracing: %w", err)
	}
	defer func() {
		traceCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := shutdownTracing(traceCtx); err != nil {
			slog.Warn("shutting down tracer provider failed", "error", err)
		}
	}()

	registry.MustRegister(collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
		prometheus.NewGaugeFunc(prometheus.GaugeOpts{
			Name: "idekube_agent_connected", Help: "Whether the link to the control plane is up",
		}, func() float64 {
			if a.Connected() {
				return 1
			}
			return 0
		}),
		prometheus.NewGaugeFunc(prometheus.GaugeOpts{
			Name: "idekube_agent_leading", Help: "Whether the agent leads the worker's agents in its cluster",
		}, func() float64 {
			if a.Leading() {
				return 1
			}
			return 0
		}),
		prometheus.NewGaugeFunc(prometheus.GaugeOpts{
			Name: "idekube_agent_orphan_claims", Help: "Claims of volumes the control plane no longer has, which are kept",
		}, func() float64 { return float64(a.OrphanClaims()) }))
	mainHandler, metricsHandler := a.HTTPHandlers(promhttp.HandlerFor(registry, promhttp.HandlerOpts{EnableOpenMetrics: true}), cfg.MetricsListen != "")
	server := &http.Server{Addr: cfg.Listen, Handler: mainHandler, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		if err := server.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
			slog.Error("serving probes failed", "error", err)
			stop()
		}
	}()
	var metricsServer *http.Server
	if metricsHandler != nil {
		metricsServer = &http.Server{Addr: cfg.MetricsListen, Handler: metricsHandler, ReadHeaderTimeout: 10 * time.Second}
		go func() {
			if err := metricsServer.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
				slog.Error("serving metrics failed", "error", err)
				stop()
			}
		}()
	}
	slog.Info("starting", "version", config.Version, "control_plane", cfg.ControlPlaneURL, "domain", cfg.Domain)
	a.Run(ctx)
	shutdown, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	err = server.Shutdown(shutdown)
	if metricsServer != nil {
		err = errors.Join(err, metricsServer.Shutdown(shutdown))
	}
	return err
}

func httpClient(caFile string) (*http.Client, error) {
	if caFile == "" {
		return http.DefaultClient, nil
	}
	pem, err := os.ReadFile(caFile)
	if err != nil {
		return nil, err
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(pem) {
		return nil, fmt.Errorf("%s holds no certificate", caFile)
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
	return &http.Client{Transport: transport}, nil
}

func hostname() string {
	name, _ := os.Hostname()
	return name
}

func setupTracing(ctx context.Context, cfg Config) (func(context.Context) error, error) {
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(
		propagation.TraceContext{},
		propagation.Baggage{},
	))
	endpoint := strings.TrimSpace(cfg.OTLPEndpoint)
	if endpoint == "" {
		return func(context.Context) error { return nil }, nil
	}
	var (
		exp sdktrace.SpanExporter
		err error
	)
	switch strings.ToLower(strings.TrimSpace(cfg.OTLPProtocol)) {
	case "", "grpc":
		var opts []otlptracegrpc.Option
		if strings.Contains(endpoint, "://") {
			opts = append(opts, otlptracegrpc.WithEndpointURL(endpoint))
		} else {
			opts = append(opts, otlptracegrpc.WithEndpoint(endpoint))
		}
		if cfg.OTLPInsecure {
			opts = append(opts, otlptracegrpc.WithInsecure())
		}
		exp, err = otlptracegrpc.New(ctx, opts...)
	case "http", "http/protobuf":
		var opts []otlptracehttp.Option
		if strings.Contains(endpoint, "://") {
			u, parseErr := url.Parse(endpoint)
			if parseErr != nil {
				return nil, fmt.Errorf("IDEKUBE_OTLP_ENDPOINT: %w", parseErr)
			}
			if u.Path == "" || u.Path == "/" {
				opts = append(opts, otlptracehttp.WithEndpoint(u.Host))
				if u.Scheme == "http" {
					opts = append(opts, otlptracehttp.WithInsecure())
				}
			} else {
				opts = append(opts, otlptracehttp.WithEndpointURL(endpoint))
			}
		} else {
			opts = append(opts, otlptracehttp.WithEndpoint(endpoint))
		}
		if cfg.OTLPInsecure {
			opts = append(opts, otlptracehttp.WithInsecure())
		}
		exp, err = otlptracehttp.New(ctx, opts...)
	default:
		return nil, fmt.Errorf("unsupported IDEKUBE_OTLP_PROTOCOL %q (want grpc or http)", cfg.OTLPProtocol)
	}
	if err != nil {
		return nil, err
	}
	ratio := min(max(cfg.OTLPSampleRatio, 0), 1)
	res := resource.NewSchemaless(
		attribute.String("service.name", cmp.Or(cfg.OTLPServiceName, "idekube-agent")),
		attribute.String("service.version", config.Version),
	)
	tp := sdktrace.NewTracerProvider(
		sdktrace.WithResource(res),
		sdktrace.WithSampler(sdktrace.ParentBased(sdktrace.TraceIDRatioBased(ratio))),
		sdktrace.WithBatcher(exp,
			sdktrace.WithMaxQueueSize(2048),
			sdktrace.WithMaxExportBatchSize(512),
			sdktrace.WithExportTimeout(5*time.Second),
		),
	)
	otel.SetTracerProvider(tp)
	return tp.Shutdown, nil
}
