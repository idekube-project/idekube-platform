package apiserver

import (
	"errors"
	"fmt"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/prometheus/client_golang/prometheus"
)

const (
	metricsNamespace = "idekube"
	metricsSubsystem = "api"
	codeOK           = "ok"
)

type metrics struct {
	requests     *prometheus.CounterVec
	duration     *prometheus.HistogramVec
	ignoredHosts prometheus.Counter
}

func newMetrics(registerer prometheus.Registerer) (*metrics, error) {
	if registerer == nil {
		return nil, errors.New("apiserver: nil metrics registerer")
	}
	requests, err := registerCollector(registerer, prometheus.NewCounterVec(prometheus.CounterOpts{
		Namespace: metricsNamespace,
		Subsystem: metricsSubsystem,
		Name:      "requests_total",
		Help:      "API requests by procedure and Connect status code.",
	}, []string{"procedure", "code"}))
	if err != nil {
		return nil, err
	}
	duration, err := registerCollector(registerer, prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Namespace: metricsNamespace,
		Subsystem: metricsSubsystem,
		Name:      "request_duration_seconds",
		Help:      "API request latency by procedure, including authentication, authorization, the transaction, and audit.",
		Buckets:   prometheus.DefBuckets,
	}, []string{"procedure"}))
	if err != nil {
		return nil, err
	}
	ignoredHosts, err := registerCollector(registerer, prometheus.NewCounter(prometheus.CounterOpts{
		Namespace: metricsNamespace,
		Subsystem: metricsSubsystem,
		Name:      "forwarded_host_ignored_total",
		Help:      "Requests whose forwarded host header was ignored because the connection did not come from a trusted proxy.",
	}))
	if err != nil {
		return nil, err
	}
	return &metrics{requests: requests, duration: duration, ignoredHosts: ignoredHosts}, nil
}

func (m *metrics) observe(procedure string, err error, elapsed time.Duration) {
	code := codeOK
	if err != nil {
		code = connect.CodeOf(err).String()
	}
	m.requests.WithLabelValues(procedure, code).Inc()
	m.duration.WithLabelValues(procedure).Observe(elapsed.Seconds())
}

// registerCollector reuses an identical collector already on the registry, so the servers of one process share it.
func registerCollector[C prometheus.Collector](registerer prometheus.Registerer, c C) (C, error) {
	err := registerer.Register(c)
	if err == nil {
		return c, nil
	}
	var already prometheus.AlreadyRegisteredError
	if errors.As(err, &already) {
		if existing, ok := already.ExistingCollector.(C); ok {
			return existing, nil
		}
	}
	var zero C
	return zero, fmt.Errorf("apiserver: register metrics: %w", err)
}
