// Package devcluster connects end-to-end tests to the kind cluster of make dev-up. Tests skip unless IDEKUBE_E2E is 1;
// make test-e2e sets it together with the dev kubeconfig. Every kubectl call names that kubeconfig and the cluster's
// context explicitly, so the user's kubeconfig and contexts are never read, and the harness refuses a kubeconfig whose
// current context is not the expected one.
package devcluster

import (
	"errors"
	"fmt"
	"path/filepath"
	"time"
)

const (
	GateEnv       = "IDEKUBE_E2E"
	KubeconfigEnv = "IDEKUBE_E2E_KUBECONFIG"
	// ContextEnv overrides the expected context; setting it is the explicit opt-in to run against another cluster.
	ContextEnv   = "IDEKUBE_E2E_CONTEXT"
	NamespaceEnv = "IDEKUBE_E2E_NAMESPACE"
	ReleaseEnv   = "IDEKUBE_E2E_RELEASE"
	KubectlEnv   = "IDEKUBE_E2E_KUBECTL"
	// ArtifactsEnv is where pod logs and cluster state go when a test fails; unset uses a new temporary directory.
	ArtifactsEnv = "IDEKUBE_E2E_ARTIFACTS_DIR"
	// TimeoutEnv bounds each kubectl call and the wait for a port-forward, as a Go duration.
	TimeoutEnv = "IDEKUBE_E2E_TIMEOUT"

	DefaultContext   = "kind-idekube-dev"
	DefaultNamespace = "idekube-system"
	DefaultRelease   = "idekube"
	defaultKubectl   = "kubectl"
	defaultTimeout   = time.Minute
)

type Config struct {
	Kubeconfig   string
	Context      string
	Namespace    string
	Release      string
	Kubectl      string
	ArtifactsDir string
	Timeout      time.Duration
}

// ConfigFromEnv reads the harness configuration; enabled is false when the gate is not set, and then nothing else is
// read or checked.
func ConfigFromEnv(lookup func(string) (string, bool)) (config Config, enabled bool, err error) {
	get := func(name, fallback string) string {
		if value, ok := lookup(name); ok && value != "" {
			return value
		}
		return fallback
	}
	if get(GateEnv, "") != "1" {
		return Config{}, false, nil
	}
	config = Config{
		Kubeconfig:   get(KubeconfigEnv, ""),
		Context:      get(ContextEnv, DefaultContext),
		Namespace:    get(NamespaceEnv, DefaultNamespace),
		Release:      get(ReleaseEnv, DefaultRelease),
		Kubectl:      get(KubectlEnv, defaultKubectl),
		ArtifactsDir: get(ArtifactsEnv, ""),
		Timeout:      defaultTimeout,
	}
	if raw := get(TimeoutEnv, ""); raw != "" {
		if config.Timeout, err = time.ParseDuration(raw); err != nil || config.Timeout <= 0 {
			return Config{}, true, fmt.Errorf("devcluster: %s=%q is not a positive duration", TimeoutEnv, raw)
		}
	}
	if config.Kubeconfig == "" {
		return Config{}, true, fmt.Errorf("devcluster: %s is not set; make test-e2e sets it to the kubeconfig of make dev-up", KubeconfigEnv)
	}
	if !filepath.IsAbs(config.Kubeconfig) {
		return Config{}, true, fmt.Errorf("devcluster: %s=%q must be an absolute path", KubeconfigEnv, config.Kubeconfig)
	}
	return config, true, nil
}

// checkContext refuses a kubeconfig whose current context is not the one the harness was configured for, so a
// kubeconfig of another cluster is never used by accident.
func checkContext(config Config, current string) error {
	if current == config.Context {
		return nil
	}
	hint := "run make dev-up, or set " + ContextEnv + " to run against that context on purpose"
	if current == "" {
		return errors.New("devcluster: kubeconfig " + config.Kubeconfig + " has no current context; " + hint)
	}
	return fmt.Errorf("devcluster: refusing kubeconfig %s: its current context is %q, want %q; %s", config.Kubeconfig, current, config.Context, hint)
}
