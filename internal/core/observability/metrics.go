package observability

import (
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	dto "github.com/prometheus/client_model/go"
)

const metricNamespace = "idekube"

var metricNamePattern = regexp.MustCompile(`^` + metricNamespace + `_([a-z0-9]+)_([a-z][a-z0-9]*(?:_[a-z0-9]+)*)$`)

func NewMetricsRegistry() *prometheus.Registry {
	registry := prometheus.NewRegistry()
	registry.MustRegister(collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}))
	return registry
}

func NewOpsHandler(gatherer prometheus.Gatherer, health *Health) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /metrics", promhttp.HandlerFor(gatherer, promhttp.HandlerOpts{}))
	mux.Handle("GET /healthz", health.livenessHandler())
	mux.Handle("GET /readyz", health.readinessHandler())
	return mux
}

func isMetricSubsystem(subsystem string) bool {
	switch subsystem {
	case "api", "crypto", "db", "gateway", "iam", "observability", "plugin", "runtime", "scm", "storage", "tenancy", "workspace":
		return true
	}
	return false
}

func isRuntimeMetric(name string) bool {
	return strings.HasPrefix(name, "go_") || strings.HasPrefix(name, "process_")
}

// CheckMetricName enforces idekube_<subsystem>_<name>[_<unit>]: <subsystem> is a module name or api, and only counters end in _total.
func CheckMetricName(name string, metricType dto.MetricType) error {
	match := metricNamePattern.FindStringSubmatch(name)
	if match == nil {
		return fmt.Errorf("metric %q is not %s_<subsystem>_<name>[_<unit>] in snake_case", name, metricNamespace)
	}
	if !isMetricSubsystem(match[1]) {
		return fmt.Errorf("metric %q: %q is not a module name or api", name, match[1])
	}
	counter := metricType == dto.MetricType_COUNTER
	total := strings.HasSuffix(name, "_total")
	switch {
	case counter && !total:
		return fmt.Errorf("counter %q must end in _total", name)
	case !counter && total:
		return fmt.Errorf("%s %q must not end in _total", strings.ToLower(metricType.String()), name)
	}
	return nil
}

// CheckMetricNames skips the go_* and process_* families of the standard collectors.
func CheckMetricNames(gatherer prometheus.Gatherer) error {
	families, err := gatherer.Gather()
	if err != nil {
		return fmt.Errorf("observability: gather metrics: %w", err)
	}
	var problems []error
	for _, family := range families {
		if isRuntimeMetric(family.GetName()) {
			continue
		}
		if err := CheckMetricName(family.GetName(), family.GetType()); err != nil {
			problems = append(problems, err)
		}
	}
	return errors.Join(problems...)
}

// registerCollector reuses an identical collector already on the registry, so several owners in one process share it.
func registerCollector[C prometheus.Collector](registerer prometheus.Registerer, collector C) (C, error) {
	err := registerer.Register(collector)
	if err == nil {
		return collector, nil
	}
	var already prometheus.AlreadyRegisteredError
	if errors.As(err, &already) {
		if existing, ok := already.ExistingCollector.(C); ok {
			return existing, nil
		}
	}
	var zero C
	return zero, fmt.Errorf("observability: register metrics: %w", err)
}
