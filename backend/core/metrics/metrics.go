// Package metrics exports Prometheus metrics on /metrics.
package metrics

import (
	"context"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/idekube-project/idekube-platform/backend/core/safe"
	"github.com/idekube-project/idekube-platform/backend/core/work"
)

// Count is how many rows of a kind are in a phase.
type Count struct {
	Kind  string
	Phase string
	N     int64
}

type Metrics struct {
	registry *prometheus.Registry
	requests *prometheus.CounterVec
	duration *prometheus.HistogramVec
	objects  *prometheus.GaugeVec
}

func New() *Metrics {
	m := &Metrics{
		registry: prometheus.NewRegistry(),
		requests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "idekube_http_requests_total", Help: "HTTP requests",
		}, []string{"method", "route", "status"}),
		duration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name: "idekube_http_request_duration_seconds", Help: "HTTP request duration",
		}, []string{"method", "route"}),
		objects: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "idekube_objects", Help: "Rows by kind and phase; jobs by status",
		}, []string{"kind", "phase"}),
	}
	m.registry.MustRegister(m.requests, m.duration, m.objects, safe.Panics,
		collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}))
	m.registry.MustRegister(work.Metrics...)
	return m
}

// Registerer is where the rest of the process registers its metrics.
func (m *Metrics) Registerer() prometheus.Registerer { return m.registry }

// Observe records a finished request. route is the template, never the
// path, so that label values stay bounded.
func (m *Metrics) Observe(method, route string, status int, took time.Duration) {
	m.requests.WithLabelValues(method, route, strconv.Itoa(status)).Inc()
	m.duration.WithLabelValues(method, route).Observe(took.Seconds())
}

// Handler serves the metrics, refreshing the gauges that are read on demand.
func (m *Metrics) Handler(count func(context.Context) ([]Count, error)) http.Handler {
	serve := promhttp.HandlerFor(m.registry, promhttp.HandlerOpts{})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		counts, err := count(r.Context())
		if err != nil {
			slog.Error("counting objects failed", "error", err)
			http.Error(w, "counting objects failed", http.StatusServiceUnavailable)
			return
		}
		m.objects.Reset()
		for _, c := range counts {
			m.objects.WithLabelValues(c.Kind, c.Phase).Set(float64(c.N))
		}
		serve.ServeHTTP(w, r)
	})
}
