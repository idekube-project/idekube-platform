// Package config is the process bootstrap configuration.
//
// Only what is needed before the database is reachable belongs here. Everything
// an operator may change at runtime is a settings section (core/settings).
package config

import (
	"errors"
	"fmt"
	"net"
	"os"
	"strings"

	"github.com/caarlos0/env/v11"
)

const (
	// DefaultSecretKey is the fallback secret used only in local dev builds.
	DefaultSecretKey = "insecure-development-key-change-me"
	// MinSecretKeyLen is the minimum byte length required for SecretKey in release builds.
	MinSecretKeyLen = 32
)

// Version is set at build time with -ldflags "-X .../core/config.Version=...".
var Version = "dev"

type Config struct {
	DatabaseURL string `env:"DATABASE_URL" envDefault:"postgresql://idekube:idekube@127.0.0.1:5432/idekube"`
	// Optional read-replica URL; when empty, read traffic uses DatabaseURL.
	DatabaseReadURL string `env:"DATABASE_READ_URL"`
	ValkeyURL       string `env:"VALKEY_URL" envDefault:"valkey://127.0.0.1:6379/0"`
	SecretKey       string `env:"SECRET_KEY" envDefault:"insecure-development-key-change-me"`
	// Keys SECRET_KEY replaced, newest first: what they signed or sealed is
	// still read.
	PreviousSecretKeys []string `env:"PREVIOUS_SECRET_KEYS" envSeparator:","`

	Host        string `env:"HOST" envDefault:"0.0.0.0"`
	Port        int    `env:"PORT" envDefault:"8080"`
	TLSPort     int    `env:"TLS_PORT" envDefault:"8443"`
	TLSCertFile string `env:"TLS_CERT_FILE"`
	TLSKeyFile  string `env:"TLS_KEY_FILE"`
	LogLevel    string `env:"LOG_LEVEL" envDefault:"INFO"`
	LogJSON     bool   `env:"LOG_JSON"`

	// Internal ops HTTP listener (probes, /metrics, /internal/v1/telemetry/summary,
	// opt-in /debug/pprof). Defaults to "9090" when IDEKUBE_OPS_PORT is unset;
	// setting IDEKUBE_OPS_PORT="" (or "off"/"disabled") disables the ops listener.
	OpsHost      string `env:"OPS_HOST"`
	OpsPort      string `env:"OPS_PORT"`
	PprofEnabled bool   `env:"PPROF_ENABLED"`

	// OpenTelemetry OTLP trace export; disabled when OTLPEndpoint is empty (Lite mode).
	OTLPEndpoint    string  `env:"OTLP_ENDPOINT"`
	OTLPProtocol    string  `env:"OTLP_PROTOCOL" envDefault:"grpc"`
	OTLPInsecure    bool    `env:"OTLP_INSECURE"`
	OTLPSampleRatio float64 `env:"OTLP_SAMPLE_RATIO" envDefault:"0.05"`
	OTLPServiceName string  `env:"OTLP_SERVICE_NAME" envDefault:"idekube-apiserver"`

	// Optional YAML file of deployment-level settings, below operator overrides.
	SettingsFile           string `env:"SETTINGS_FILE"`
	BootstrapAdminUsername string `env:"BOOTSTRAP_ADMIN_USERNAME" envDefault:"admin"`
	BootstrapAdminPassword string `env:"BOOTSTRAP_ADMIN_PASSWORD"`
	// Token of the worker installed with the control plane, named local.
	BootstrapWorkerToken string `env:"BOOTSTRAP_WORKER_TOKEN"`

	Replica string `env:"REPLICA"`
}

func Load() (Config, error) {
	cfg, err := env.ParseAsWithOptions[Config](env.Options{Prefix: "IDEKUBE_"})
	if err != nil {
		return cfg, err
	}
	keys := cfg.PreviousSecretKeys[:0]
	for _, raw := range cfg.PreviousSecretKeys {
		if key := strings.TrimSpace(raw); key != "" {
			keys = append(keys, key)
		}
	}
	cfg.PreviousSecretKeys = keys
	if cfg.Replica == "" {
		cfg.Replica, _ = os.Hostname()
	}
	if _, set := os.LookupEnv("IDEKUBE_OPS_PORT"); !set {
		cfg.OpsPort = "9090"
	}
	return cfg, nil
}

// ValidateSecretKey refuses startup in release builds (Version != "dev") when
// any signing key is still the development default or shorter than 32 bytes.
func (c Config) ValidateSecretKey() error {
	if Version == "dev" {
		return nil
	}
	key := strings.TrimSpace(c.SecretKey)
	if key == DefaultSecretKey {
		return errors.New("IDEKUBE_SECRET_KEY must not be the development default in release builds")
	}
	if len(key) < MinSecretKeyLen {
		return fmt.Errorf("IDEKUBE_SECRET_KEY must be at least %d bytes in release builds (got %d)", MinSecretKeyLen, len(key))
	}
	for i, raw := range c.PreviousSecretKeys {
		key := strings.TrimSpace(raw)
		if key == DefaultSecretKey || len(key) < MinSecretKeyLen {
			return fmt.Errorf("IDEKUBE_PREVIOUS_SECRET_KEYS entry %d must be a non-default key of at least %d bytes", i+1, MinSecretKeyLen)
		}
	}
	return nil
}

// OpsAddr returns the bind address for the internal ops HTTP server, or "" when disabled.
func (c Config) OpsAddr() string {
	port := strings.TrimSpace(c.OpsPort)
	switch strings.ToLower(port) {
	case "", "off", "disabled", "none":
		return ""
	default:
		return net.JoinHostPort(strings.TrimSpace(c.OpsHost), port)
	}
}
