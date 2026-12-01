package workspace

import (
	"cmp"
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/trace"

	"github.com/idekube-project/idekube-platform/backend/modules/workspace/store"
)

const (
	PhaseAPIAdmit       = "api_admit"
	PhaseDBCommit       = "db_commit"
	PhaseQueueWait      = "queue_wait"
	PhaseK8sApply       = "k8s_apply"
	PhasePodSchedule    = "pod_schedule"
	PhaseContainerReady = "container_ready"
	PhaseXDSAcked       = "xds_acked"

	// Cluster-scoped queue depth expires on replicas that no longer win the
	// 1m maintenance job lease so multi-replica scrapes never report stale peaks.
	startQueueDepthTTL = 2 * time.Minute
)

var (
	workspaceTracer = otel.Tracer("idekube")

	startupPhaseBuckets = []float64{
		0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5,
		1, 2.5, 5, 10, 20, 30, 60, 120, 300,
	}

	startQueueDepthDesc = prometheus.NewDesc(
		"idekube_workspace_start_queue_depth",
		"Number of workspaces waiting to start on each worker.",
		[]string{"worker"},
		nil,
	)
)

type startQueueSnapshot struct {
	byWorker map[string]float64
	at       time.Time
}

// startQueueDepthCollector serves cluster-scoped queue depths from an
// immutable snapshot and omits all series once older than ttl.
type startQueueDepthCollector struct {
	ttl   time.Duration
	now   func() time.Time
	state atomic.Pointer[startQueueSnapshot]
}

func newStartQueueDepthCollector(now func() time.Time) *startQueueDepthCollector {
	return &startQueueDepthCollector{ttl: startQueueDepthTTL, now: now}
}

func (c *startQueueDepthCollector) Describe(ch chan<- *prometheus.Desc) {
	ch <- startQueueDepthDesc
}

func (c *startQueueDepthCollector) Collect(ch chan<- prometheus.Metric) {
	snap := c.state.Load()
	if snap == nil || c.now().Sub(snap.at) > c.ttl {
		return
	}
	for workerName, queued := range snap.byWorker {
		ch <- prometheus.MustNewConstMetric(startQueueDepthDesc, prometheus.GaugeValue, queued, workerName)
	}
}

func (c *startQueueDepthCollector) Replace(byWorker map[string]float64) {
	c.state.Store(&startQueueSnapshot{byWorker: byWorker, at: c.now()})
}

type workspaceMetrics struct {
	startupPhase      *prometheus.HistogramVec
	startQueueDepth   *startQueueDepthCollector
	gcLastSuccess     *prometheus.GaugeVec
	idleReaperActions *prometheus.CounterVec
}

func (s *Workspaces) now() time.Time {
	if s != nil && s.clock != nil {
		return s.clock()
	}
	return time.Now()
}

func registerOrReuse[T prometheus.Collector](reg prometheus.Registerer, c T) T {
	if reg == nil {
		return c
	}
	if err := reg.Register(c); err != nil {
		if already, ok := errors.AsType[prometheus.AlreadyRegisteredError](err); ok {
			if existing, ok := already.ExistingCollector.(T); ok {
				return existing
			}
		}
	}
	return c
}

func (s *Workspaces) registerMetrics() {
	if s.d == nil || s.d.Metrics == nil {
		return
	}
	reg := s.d.Metrics
	s.metrics = &workspaceMetrics{
		startupPhase: registerOrReuse(reg, prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "idekube_workspace_startup_phase_duration_seconds",
			Help:    "Duration in seconds of each workspace startup phase.",
			Buckets: startupPhaseBuckets,
		}, []string{"worker", "phase"})),
		startQueueDepth: registerOrReuse(reg, newStartQueueDepthCollector(s.now)),
		gcLastSuccess: registerOrReuse(reg, prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "idekube_gc_last_success_timestamp_seconds",
			Help: "Unix timestamp of the last successful run of a background maintenance job.",
		}, []string{"job"})),
		idleReaperActions: registerOrReuse(reg, prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "idekube_idle_reaper_actions_total",
			Help: "Workspace lifecycle actions taken by idle and start-timeout reapers.",
		}, []string{"action", "reason", "result"})),
	}
}

// ObserveStartupPhase records the latency of one workspace startup phase,
// attaching the active OpenTelemetry trace_id as a Prometheus exemplar when
// the span is sampled.
func (s *Workspaces) ObserveStartupPhase(ctx context.Context, workerName, phase string, d time.Duration) {
	if s == nil || s.metrics == nil || s.metrics.startupPhase == nil {
		return
	}
	if d < 0 {
		d = 0
	}
	obs := s.metrics.startupPhase.WithLabelValues(cmp.Or(workerName, "unknown"), phase)
	if eo, ok := obs.(prometheus.ExemplarObserver); ok {
		if sc := trace.SpanFromContext(ctx).SpanContext(); sc.IsSampled() && sc.HasTraceID() {
			eo.ObserveWithExemplar(d.Seconds(), prometheus.Labels{"trace_id": sc.TraceID().String()})
			return
		}
	}
	obs.Observe(d.Seconds())
}

func (s *Workspaces) recordGCSuccess(job string) {
	if s != nil && s.metrics != nil && s.metrics.gcLastSuccess != nil {
		s.metrics.gcLastSuccess.WithLabelValues(job).Set(float64(s.now().Unix()))
	}
}

func (s *Workspaces) recordIdleReaperAction(action, reason, result string) {
	if s != nil && s.metrics != nil && s.metrics.idleReaperActions != nil {
		s.metrics.idleReaperActions.WithLabelValues(action, cmp.Or(reason, "unknown"), result).Inc()
	}
}

func (s *Workspaces) refreshStartQueueDepth(ctx context.Context) {
	if s == nil || s.metrics == nil || s.metrics.startQueueDepth == nil {
		return
	}
	pool := s.readPool()
	if pool == nil {
		return
	}
	rows, err := store.New(pool).StartQueueDepthByWorker(ctx)
	if err != nil {
		return
	}
	snapshot := make(map[string]float64, len(rows))
	for _, row := range rows {
		snapshot[row.WorkerName] = float64(row.Queued)
	}
	s.metrics.startQueueDepth.Replace(snapshot)
}

type memoKey struct{}

type memoStore struct {
	mu     sync.Mutex
	values map[any]any
}

// WithMemo attaches a per-call memoization store to ctx so contributors invoked
// during one reconcile call share primary database reads without cross-request caching.
func WithMemo(ctx context.Context) context.Context {
	if _, ok := ctx.Value(memoKey{}).(*memoStore); ok {
		return ctx
	}
	return context.WithValue(ctx, memoKey{}, &memoStore{values: map[any]any{}})
}

// MemoLoad returns the cached value for key within ctx's memo scope, loading it
// via fn once per scope. Outside WithMemo it calls fn directly.
func MemoLoad[T any](ctx context.Context, key any, fn func() (T, error)) (T, error) {
	m, ok := ctx.Value(memoKey{}).(*memoStore)
	if !ok || m == nil {
		return fn()
	}
	m.mu.Lock()
	if v, exists := m.values[key]; exists {
		m.mu.Unlock()
		return v.(T), nil
	}
	m.mu.Unlock()

	v, err := fn()
	if err != nil {
		return v, err
	}
	m.mu.Lock()
	m.values[key] = v
	m.mu.Unlock()
	return v, nil
}
