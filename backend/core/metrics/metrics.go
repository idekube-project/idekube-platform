// Package metrics exports Prometheus metrics on /metrics.
package metrics

import (
	"context"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"golang.org/x/sync/singleflight"

	"github.com/idekube-project/idekube-platform/backend/core/safe"
	"github.com/idekube-project/idekube-platform/backend/core/work"
)

const (
	countFreshTTL = 15 * time.Second
	countStaleTTL = 2 * time.Minute
	countTimeout  = 10 * time.Second
)

var objectsDesc = prometheus.NewDesc(
	"idekube_objects",
	"Rows by kind and phase; jobs by status",
	[]string{"kind", "phase"},
	nil,
)

// Count is how many rows of a kind are in a phase.
type Count struct {
	Kind  string
	Phase string
	N     int64
}

type countSnapshot struct {
	counts []Count
	at     time.Time
}

// objectCollector emits idekube_objects from an immutable cached snapshot so
// concurrent scrapes never race with a refresh.
type objectCollector struct {
	snapshot atomic.Pointer[countSnapshot]
}

func (c *objectCollector) Describe(ch chan<- *prometheus.Desc) {
	ch <- objectsDesc
}

func (c *objectCollector) Collect(ch chan<- prometheus.Metric) {
	snap := c.snapshot.Load()
	if snap == nil {
		return
	}
	for _, item := range snap.counts {
		ch <- prometheus.MustNewConstMetric(objectsDesc, prometheus.GaugeValue, float64(item.N), item.Kind, item.Phase)
	}
}

type Metrics struct {
	registry *prometheus.Registry
	requests *prometheus.CounterVec
	duration *prometheus.HistogramVec
	objects  *objectCollector
	group    singleflight.Group
	now      func() time.Time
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
		objects: &objectCollector{},
		now:     time.Now,
	}
	m.registry.MustRegister(m.requests, m.duration, m.objects, safe.Panics,
		collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}))
	m.registry.MustRegister(work.Metrics...)
	return m
}

// Registerer is where the rest of the process registers its metrics.
func (m *Metrics) Registerer() prometheus.Registerer { return m.registry }

// NormalizeMethod maps method to a bounded allowlist so arbitrary HTTP method
// tokens cannot cause unbounded Prometheus label cardinality.
func NormalizeMethod(method string) string {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut,
		http.MethodPatch, http.MethodDelete, http.MethodOptions:
		return method
	default:
		return "OTHER"
	}
}

// Observe records a finished request. method is normalized to a fixed allowlist
// and route is the template, never the path, so that label values stay bounded.
func (m *Metrics) Observe(method, route string, status int, took time.Duration) {
	method = NormalizeMethod(method)
	m.requests.WithLabelValues(method, route, strconv.Itoa(status)).Inc()
	m.duration.WithLabelValues(method, route).Observe(took.Seconds())
}

func (m *Metrics) refresh(ctx context.Context, count func(context.Context) ([]Count, error)) error {
	if snap := m.objects.snapshot.Load(); snap != nil && m.now().Sub(snap.at) < countFreshTTL {
		return nil
	}
	ch := m.group.DoChan("objects", func() (any, error) {
		if snap := m.objects.snapshot.Load(); snap != nil && m.now().Sub(snap.at) < countFreshTTL {
			return snap, nil
		}
		refreshCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), countTimeout)
		defer cancel()
		counts, err := count(refreshCtx)
		if err != nil {
			return nil, err
		}
		snap := &countSnapshot{counts: slices.Clone(counts), at: m.now()}
		m.objects.snapshot.Store(snap)
		return snap, nil
	})
	select {
	case res := <-ch:
		return res.Err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Handler serves the metrics, refreshing the cached object counts when stale.
func (m *Metrics) Handler(count func(context.Context) ([]Count, error)) http.Handler {
	serve := promhttp.HandlerFor(m.registry, promhttp.HandlerOpts{})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := m.refresh(r.Context(), count); err != nil {
			if snap := m.objects.snapshot.Load(); snap != nil && m.now().Sub(snap.at) <= countStaleTTL {
				slog.Warn("counting objects failed, serving stale metrics", "error", err, "age", m.now().Sub(snap.at))
			} else {
				slog.Error("counting objects failed", "error", err)
				http.Error(w, "counting objects failed", http.StatusServiceUnavailable)
				return
			}
		}
		serve.ServeHTTP(w, r)
	})
}
