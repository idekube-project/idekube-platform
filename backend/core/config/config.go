// Package config is the process bootstrap configuration.
//
// Only what is needed before the database is reachable belongs here. Everything
// an operator may change at runtime is a settings section (core/settings).
package config

import (
	"errors"
	"fmt"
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

	Host     string `env:"HOST" envDefault:"0.0.0.0"`
	Port     int    `env:"PORT" envDefault:"8080"`
	LogLevel string `env:"LOG_LEVEL" envDefault:"INFO"`
	LogJSON  bool   `env:"LOG_JSON"`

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
	if cfg.Replica == "" {
		cfg.Replica, _ = os.Hostname()
	}
	return cfg, nil
}

// ValidateSecretKey refuses startup in release builds (Version != "dev") when
// IDEKUBE_SECRET_KEY is still the development default or shorter than 32 bytes.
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
	return nil
}
