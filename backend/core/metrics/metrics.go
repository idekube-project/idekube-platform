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
	leader   prometheus.Gauge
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
		leader: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "idekube_leader", Help: "1 on the replica that runs the periodic tasks",
		}),
		objects: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "idekube_objects", Help: "Rows by kind and phase",
		}, []string{"kind", "phase"}),
	}
	m.registry.MustRegister(m.requests, m.duration, m.leader, m.objects,
		collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}))
	return m
}

// Observe records a finished request. route is the template, never the
// path, so that label values stay bounded.
func (m *Metrics) Observe(method, route string, status int, took time.Duration) {
	m.requests.WithLabelValues(method, route, strconv.Itoa(status)).Inc()
	m.duration.WithLabelValues(method, route).Observe(took.Seconds())
}

// Handler serves the metrics, refreshing the gauges that are read on demand.
func (m *Metrics) Handler(leading func() bool, count func(context.Context) ([]Count, error)) http.Handler {
	serve := promhttp.HandlerFor(m.registry, promhttp.HandlerOpts{})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m.leader.Set(0)
		if leading() {
			m.leader.Set(1)
		}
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
