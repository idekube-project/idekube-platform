package config

import (
	"slices"
	"strings"
	"testing"
)

func TestLoadOpsAndOTLPDefaults(t *testing.T) {
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.OpsHost != "" {
		t.Errorf("OpsHost = %q, want empty", cfg.OpsHost)
	}
	if cfg.OpsPort != "9090" {
		t.Errorf("OpsPort = %q, want 9090", cfg.OpsPort)
	}
	if cfg.OpsAddr() != ":9090" {
		t.Errorf("OpsAddr() = %q, want :9090", cfg.OpsAddr())
	}
	if cfg.PprofEnabled {
		t.Error("PprofEnabled = true, want false")
	}
	if cfg.OTLPEndpoint != "" {
		t.Errorf("OTLPEndpoint = %q, want empty", cfg.OTLPEndpoint)
	}
	if cfg.OTLPProtocol != "grpc" {
		t.Errorf("OTLPProtocol = %q, want grpc", cfg.OTLPProtocol)
	}
	if cfg.OTLPInsecure {
		t.Error("OTLPInsecure = true, want false")
	}
	if cfg.OTLPSampleRatio != 0.05 {
		t.Errorf("OTLPSampleRatio = %v, want 0.05", cfg.OTLPSampleRatio)
	}
	if cfg.OTLPServiceName != "idekube-apiserver" {
		t.Errorf("OTLPServiceName = %q, want idekube-apiserver", cfg.OTLPServiceName)
	}
}

func TestLoadOpsDisabledAndCustomEnv(t *testing.T) {
	t.Setenv("IDEKUBE_OPS_PORT", "")
	t.Setenv("IDEKUBE_PPROF_ENABLED", "true")
	t.Setenv("IDEKUBE_OTLP_ENDPOINT", "otel-collector:4317")
	t.Setenv("IDEKUBE_OTLP_PROTOCOL", "http")
	t.Setenv("IDEKUBE_OTLP_INSECURE", "true")
	t.Setenv("IDEKUBE_OTLP_SAMPLE_RATIO", "0.25")
	t.Setenv("IDEKUBE_OTLP_SERVICE_NAME", "idekube-test")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.OpsPort != "" || cfg.OpsAddr() != "" {
		t.Errorf("OpsPort=%q OpsAddr=%q, want disabled", cfg.OpsPort, cfg.OpsAddr())
	}
	if !cfg.PprofEnabled {
		t.Error("PprofEnabled = false, want true")
	}
	if cfg.OTLPEndpoint != "otel-collector:4317" || cfg.OTLPProtocol != "http" || !cfg.OTLPInsecure || cfg.OTLPSampleRatio != 0.25 || cfg.OTLPServiceName != "idekube-test" {
		t.Errorf("unexpected OTLP config: %+v", cfg)
	}
}

func TestOpsAddrFormatting(t *testing.T) {
	t.Parallel()
	cases := []struct {
		host, port, want string
	}{
		{"", "", ""},
		{"127.0.0.1", "", ""},
		{"", "9090", ":9090"},
		{"127.0.0.1", "9090", "127.0.0.1:9090"},
		{"::1", "9090", "[::1]:9090"},
	}
	for _, tc := range cases {
		cfg := Config{OpsHost: tc.host, OpsPort: tc.port}
		if got := cfg.OpsAddr(); got != tc.want {
			t.Errorf("OpsAddr(%q, %q) = %q, want %q", tc.host, tc.port, got, tc.want)
		}
	}
}

func TestRotationKeys(t *testing.T) {
	previous := []string{strings.Repeat("a", 32), strings.Repeat("b", 32)}
	t.Setenv("IDEKUBE_SECRET_KEY", strings.Repeat("c", 32))
	t.Setenv("IDEKUBE_PREVIOUS_SECRET_KEYS", ", "+previous[0]+",, "+previous[1]+" , ,")
	cfg, err := Load()
	if err != nil || !slices.Equal(cfg.PreviousSecretKeys, previous) {
		t.Fatalf("rotation list was not normalized: %v", err)
	}
	oldVersion := Version
	t.Cleanup(func() { Version = oldVersion })
	Version = "release"
	if err := cfg.ValidateSecretKey(); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []string{DefaultSecretKey, "short", ""} {
		cfg.PreviousSecretKeys = []string{previous[0], invalid}
		if err := cfg.ValidateSecretKey(); err == nil {
			t.Fatal("weak rotation key accepted")
		}
	}
}
