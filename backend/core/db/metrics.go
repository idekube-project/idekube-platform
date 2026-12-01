package db

import (
	"errors"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
)

// PoolStatsSnapshot captures the pgxpool statistics exported to Prometheus.
type PoolStatsSnapshot struct {
	AcquiredConns        int32
	IdleConns            int32
	TotalConns           int32
	MaxConns             int32
	AcquireCount         int64
	EmptyAcquireCount    int64
	CanceledAcquireCount int64
	AcquireDuration      time.Duration
}

// StatFunc reads a point-in-time snapshot of pool statistics.
type StatFunc func() PoolStatsSnapshot

func normalizePoolName(name string) string {
	switch name {
	case "primary", "read":
		return name
	default:
		return "other"
	}
}

type poolCollector struct {
	statFn          StatFunc
	acquired        *prometheus.Desc
	idle            *prometheus.Desc
	total           *prometheus.Desc
	maxConns        *prometheus.Desc
	acquireTotal    *prometheus.Desc
	emptyAcquire    *prometheus.Desc
	canceledAcquire *prometheus.Desc
	waitSeconds     *prometheus.Desc
}

// NewPoolCollector wraps pool in a Prometheus collector exporting
// idekube_db_pool_* metrics labeled by pool ("primary" or "read").
func NewPoolCollector(poolName string, pool *pgxpool.Pool) prometheus.Collector {
	return NewPoolCollectorFunc(poolName, func() PoolStatsSnapshot {
		if pool == nil {
			return PoolStatsSnapshot{}
		}
		s := pool.Stat()
		return PoolStatsSnapshot{
			AcquiredConns:        s.AcquiredConns(),
			IdleConns:            s.IdleConns(),
			TotalConns:           s.TotalConns(),
			MaxConns:             s.MaxConns(),
			AcquireCount:         s.AcquireCount(),
			EmptyAcquireCount:    s.EmptyAcquireCount(),
			CanceledAcquireCount: s.CanceledAcquireCount(),
			AcquireDuration:      s.AcquireDuration(),
		}
	})
}

// NewPoolCollectorFunc constructs a PoolCollector backed by a custom statFn
// (useful in unit tests without a live PostgreSQL server).
func NewPoolCollectorFunc(poolName string, statFn StatFunc) prometheus.Collector {
	labels := prometheus.Labels{"pool": normalizePoolName(poolName)}
	return &poolCollector{
		statFn: statFn,
		acquired: prometheus.NewDesc(
			"idekube_db_pool_acquired",
			"Currently acquired PostgreSQL pool connections",
			nil, labels,
		),
		idle: prometheus.NewDesc(
			"idekube_db_pool_idle",
			"Currently idle PostgreSQL pool connections",
			nil, labels,
		),
		total: prometheus.NewDesc(
			"idekube_db_pool_total",
			"Total PostgreSQL connections currently open in the pool",
			nil, labels,
		),
		maxConns: prometheus.NewDesc(
			"idekube_db_pool_max",
			"Configured maximum PostgreSQL connections in the pool",
			nil, labels,
		),
		acquireTotal: prometheus.NewDesc(
			"idekube_db_pool_acquire_total",
			"Cumulative PostgreSQL pool connection acquisitions",
			nil, labels,
		),
		emptyAcquire: prometheus.NewDesc(
			"idekube_db_pool_empty_acquire_total",
			"Cumulative PostgreSQL pool acquisitions that waited because no idle connection was available",
			nil, labels,
		),
		canceledAcquire: prometheus.NewDesc(
			"idekube_db_pool_canceled_acquire_total",
			"Cumulative PostgreSQL pool acquisitions canceled by context timeout or cancellation",
			nil, labels,
		),
		waitSeconds: prometheus.NewDesc(
			"idekube_db_pool_wait_seconds_total",
			"Cumulative seconds spent acquiring connections from the PostgreSQL pool",
			nil, labels,
		),
	}
}

func (c *poolCollector) Describe(ch chan<- *prometheus.Desc) {
	ch <- c.acquired
	ch <- c.idle
	ch <- c.total
	ch <- c.maxConns
	ch <- c.acquireTotal
	ch <- c.emptyAcquire
	ch <- c.canceledAcquire
	ch <- c.waitSeconds
}

func (c *poolCollector) Collect(ch chan<- prometheus.Metric) {
	if c.statFn == nil {
		return
	}
	s := c.statFn()
	ch <- prometheus.MustNewConstMetric(c.acquired, prometheus.GaugeValue, float64(s.AcquiredConns))
	ch <- prometheus.MustNewConstMetric(c.idle, prometheus.GaugeValue, float64(s.IdleConns))
	ch <- prometheus.MustNewConstMetric(c.total, prometheus.GaugeValue, float64(s.TotalConns))
	ch <- prometheus.MustNewConstMetric(c.maxConns, prometheus.GaugeValue, float64(s.MaxConns))
	ch <- prometheus.MustNewConstMetric(c.acquireTotal, prometheus.CounterValue, float64(s.AcquireCount))
	ch <- prometheus.MustNewConstMetric(c.emptyAcquire, prometheus.CounterValue, float64(s.EmptyAcquireCount))
	ch <- prometheus.MustNewConstMetric(c.canceledAcquire, prometheus.CounterValue, float64(s.CanceledAcquireCount))
	ch <- prometheus.MustNewConstMetric(c.waitSeconds, prometheus.CounterValue, s.AcquireDuration.Seconds())
}

// RegisterPoolMetrics registers a pgxpool stats collector for poolName
// ("primary" or "read") into reg. Nil reg/pool and duplicate registrations are
// safe no-ops.
func RegisterPoolMetrics(reg prometheus.Registerer, poolName string, pool *pgxpool.Pool) error {
	if reg == nil || pool == nil {
		return nil
	}
	err := reg.Register(NewPoolCollector(poolName, pool))
	if _, ok := errors.AsType[prometheus.AlreadyRegisteredError](err); ok {
		return nil
	}
	return err
}
