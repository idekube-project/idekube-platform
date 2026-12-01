// Package metrics exports Prometheus and OpenMetrics 1.0 metrics (with Exemplars).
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
	dto "github.com/prometheus/client_model/go"
	oteltrace "go.opentelemetry.io/otel/trace"
	"golang.org/x/sync/singleflight"

	"github.com/idekube-project/idekube-platform/backend/core/logging"
	"github.com/idekube-project/idekube-platform/backend/core/safe"
	"github.com/idekube-project/idekube-platform/backend/core/work"
)

const (
	countFreshTTL = 15 * time.Second
	countTimeout  = 10 * time.Second
)

var (
	objectsDesc = prometheus.NewDesc(
		"idekube_objects",
		"Rows by kind and phase; jobs by status",
		[]string{"kind", "phase"},
		nil,
	)

	httpDurationBuckets = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30}

	// LogRateLimited counts log records suppressed by the per-(level, msg) storm limiter.
	LogRateLimited = logging.RateLimited

	// ActiveSeriesEstimated tracks the number of Prometheus metric series emitted
	// on the most recent /metrics gather.
	ActiveSeriesEstimated = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "idekube_observability_active_series_estimated",
		Help: "Estimated active Prometheus time series emitted by this replica",
	})

	// CardinalityDropped counts metric observations folded or dropped due to
	// cardinality caps (e.g. Top-K team/workspace overflow into __other__).
	CardinalityDropped = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "idekube_observability_cardinality_dropped_total",
		Help: "Metric observations folded or dropped by runtime cardinality caps",
	}, []string{"metric", "reason"})

	// TraceExportErrors counts failed OTLP trace span batch exports.
	TraceExportErrors = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "idekube_observability_trace_export_errors_total",
		Help: "Failed OTLP trace span batch export attempts",
	})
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

type countingGatherer struct {
	inner prometheus.Gatherer
}

func (g countingGatherer) Gather() ([]*dto.MetricFamily, error) {
	mfs, err := g.inner.Gather()
	if err == nil {
		total := 0
		for _, mf := range mfs {
			total += len(mf.GetMetric())
		}
		ActiveSeriesEstimated.Set(float64(total))
	}
	return mfs, err
}

// OpenMetricsHandler returns a promhttp handler serving OpenMetrics 1.0 (when
// negotiated via Accept, enabling Exemplars) while keeping ActiveSeriesEstimated
// updated on every gather.
func OpenMetricsHandler(g prometheus.Gatherer) http.Handler {
	return promhttp.HandlerFor(countingGatherer{inner: g}, promhttp.HandlerOpts{
		EnableOpenMetrics: true,
	})
}

// ObserveWithExemplar records val on obs, attaching a trace_id exemplar when
// ctx holds a valid, sampled OpenTelemetry span context and obs implements
// prometheus.ExemplarObserver.
func ObserveWithExemplar(ctx context.Context, obs prometheus.Observer, val float64) {
	if obs == nil {
		return
	}
	if ctx != nil {
		if sc := oteltrace.SpanContextFromContext(ctx); sc.IsValid() && sc.IsSampled() {
			if eo, ok := obs.(prometheus.ExemplarObserver); ok {
				eo.ObserveWithExemplar(val, prometheus.Labels{"trace_id": sc.TraceID().String()})
				return
			}
		}
	}
	obs.Observe(val)
}

type Metrics struct {
	registry          *prometheus.Registry
	requests          *prometheus.CounterVec
	duration          *prometheus.HistogramVec
	collectorStale    *prometheus.GaugeVec
	collectorDuration *prometheus.HistogramVec
	objects           *objectCollector
	group             singleflight.Group
	now               func() time.Time
}

func New() *Metrics {
	m := &Metrics{
		registry: prometheus.NewRegistry(),
		requests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "idekube_http_requests_total", Help: "HTTP requests",
		}, []string{"method", "route", "status"}),
		duration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "idekube_http_request_duration_seconds",
			Help:    "HTTP request duration",
			Buckets: httpDurationBuckets,
		}, []string{"method", "route"}),
		collectorStale: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "idekube_metrics_collector_stale",
			Help: "Whether a background or cached metrics collector is currently serving stale data (1=stale, 0=fresh)",
		}, []string{"collector"}),
		collectorDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "idekube_observability_collector_duration_seconds",
			Help:    "Duration of metrics collector refresh runs in seconds",
			Buckets: []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10},
		}, []string{"collector"}),
		objects: &objectCollector{},
		now:     time.Now,
	}
	m.registry.MustRegister(
		m.requests, m.duration, m.collectorStale, m.collectorDuration, m.objects,
		LogRateLimited, ActiveSeriesEstimated, CardinalityDropped, TraceExportErrors,
		safe.Panics,
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
	)
	m.registry.MustRegister(work.Metrics...)
	return m
}

// Registerer is where the rest of the process registers its metrics.
func (m *Metrics) Registerer() prometheus.Registerer { return m.registry }

// Gatherer returns the underlying Prometheus gatherer for /metrics handlers.
func (m *Metrics) Gatherer() prometheus.Gatherer { return m.registry }

// CollectorStale returns the shared collector staleness gauge vector.
func (m *Metrics) CollectorStale() *prometheus.GaugeVec { return m.collectorStale }

// CollectorDuration returns the shared collector refresh duration histogram vector.
func (m *Metrics) CollectorDuration() *prometheus.HistogramVec { return m.collectorDuration }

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

// Observe records a finished request without a trace context.
func (m *Metrics) Observe(method, route string, status int, took time.Duration) {
	m.ObserveContext(context.Background(), method, route, status, took)
}

// ObserveContext records a finished request, attaching a trace_id exemplar to
// the latency histogram when ctx holds a sampled trace span.
func (m *Metrics) ObserveContext(ctx context.Context, method, route string, status int, took time.Duration) {
	method = NormalizeMethod(method)
	m.requests.WithLabelValues(method, route, strconv.Itoa(status)).Inc()
	ObserveWithExemplar(ctx, m.duration.WithLabelValues(method, route), took.Seconds())
}

// RecordCollector records a collector refresh's staleness and duration.
func (m *Metrics) RecordCollector(collector string, stale bool, took time.Duration) {
	val := 0.0
	if stale {
		val = 1.0
	}
	m.collectorStale.WithLabelValues(collector).Set(val)
	if took >= 0 {
		m.collectorDuration.WithLabelValues(collector).Observe(took.Seconds())
	}
}

// SetObjects updates the cached object counts from a background/leader loop
// without executing queries on the /metrics scrape path.
func (m *Metrics) SetObjects(counts []Count, stale bool) {
	m.objects.snapshot.Store(&countSnapshot{counts: slices.Clone(counts), at: m.now()})
	val := 0.0
	if stale {
		val = 1.0
	}
	m.collectorStale.WithLabelValues("objects").Set(val)
}

// ClearObjects clears the cached object counts (e.g. when a replica steps down
// from cluster-metrics leadership so followers do not duplicate cluster gauges).
func (m *Metrics) ClearObjects() {
	m.objects.snapshot.Store(nil)
}

func (m *Metrics) refresh(ctx context.Context, count func(context.Context) ([]Count, error)) error {
	if count == nil {
		return nil
	}
	if snap := m.objects.snapshot.Load(); snap != nil && m.now().Sub(snap.at) < countFreshTTL {
		return nil
	}
	ch := m.group.DoChan("objects", func() (any, error) {
		if snap := m.objects.snapshot.Load(); snap != nil && m.now().Sub(snap.at) < countFreshTTL {
			return snap, nil
		}
		start := m.now()
		refreshCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), countTimeout)
		defer cancel()
		counts, err := count(refreshCtx)
		took := max(m.now().Sub(start), 0)
		if err != nil {
			m.RecordCollector("objects", true, took)
			return nil, err
		}
		snap := &countSnapshot{counts: slices.Clone(counts), at: m.now()}
		m.objects.snapshot.Store(snap)
		m.RecordCollector("objects", false, took)
		return snap, nil
	})
	select {
	case res := <-ch:
		return res.Err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Handler serves OpenMetrics 1.0 / Prometheus metrics. If count fails or is
// stale, it never returns HTTP 503: it logs a warning, marks
// idekube_metrics_collector_stale{collector="objects"}=1, and continues serving
// process, HTTP, pool, and cached metrics with HTTP 200.
func (m *Metrics) Handler(count func(context.Context) ([]Count, error)) http.Handler {
	serve := OpenMetricsHandler(m.registry)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := m.refresh(r.Context(), count); err != nil {
			var age time.Duration
			if snap := m.objects.snapshot.Load(); snap != nil {
				age = m.now().Sub(snap.at)
			}
			slog.WarnContext(r.Context(), "counting objects failed, serving stale metrics", "error", err, "age", age)
		}
		serve.ServeHTTP(w, r)
	})
}
