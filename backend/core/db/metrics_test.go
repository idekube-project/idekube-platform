package db

import (
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
)

func TestPoolCollectorRegistersPrimaryAndReadTogether(t *testing.T) {
	t.Parallel()
	reg := prometheus.NewRegistry()

	primary := NewPoolCollectorFunc("primary", func() PoolStatsSnapshot {
		return PoolStatsSnapshot{
			AcquiredConns:        12,
			IdleConns:            8,
			TotalConns:           20,
			MaxConns:             40,
			AcquireCount:         500,
			EmptyAcquireCount:    17,
			CanceledAcquireCount: 2,
			AcquireDuration:      1500 * time.Millisecond,
		}
	})
	read := NewPoolCollectorFunc("read", func() PoolStatsSnapshot {
		return PoolStatsSnapshot{
			AcquiredConns:        3,
			IdleConns:            7,
			TotalConns:           10,
			MaxConns:             40,
			AcquireCount:         900,
			EmptyAcquireCount:    1,
			CanceledAcquireCount: 0,
			AcquireDuration:      250 * time.Millisecond,
		}
	})

	if err := reg.Register(primary); err != nil {
		t.Fatalf("register primary pool collector: %v", err)
	}
	if err := reg.Register(read); err != nil {
		t.Fatalf("register read pool collector: %v", err)
	}

	want := `
# HELP idekube_db_pool_acquired Currently acquired PostgreSQL pool connections
# TYPE idekube_db_pool_acquired gauge
idekube_db_pool_acquired{pool="primary"} 12
idekube_db_pool_acquired{pool="read"} 3
# HELP idekube_db_pool_empty_acquire_total Cumulative PostgreSQL pool acquisitions that waited because no idle connection was available
# TYPE idekube_db_pool_empty_acquire_total counter
idekube_db_pool_empty_acquire_total{pool="primary"} 17
idekube_db_pool_empty_acquire_total{pool="read"} 1
# HELP idekube_db_pool_idle Currently idle PostgreSQL pool connections
# TYPE idekube_db_pool_idle gauge
idekube_db_pool_idle{pool="primary"} 8
idekube_db_pool_idle{pool="read"} 7
# HELP idekube_db_pool_max Configured maximum PostgreSQL connections in the pool
# TYPE idekube_db_pool_max gauge
idekube_db_pool_max{pool="primary"} 40
idekube_db_pool_max{pool="read"} 40
# HELP idekube_db_pool_total Total PostgreSQL connections currently open in the pool
# TYPE idekube_db_pool_total gauge
idekube_db_pool_total{pool="primary"} 20
idekube_db_pool_total{pool="read"} 10
# HELP idekube_db_pool_wait_seconds_total Cumulative seconds spent acquiring connections from the PostgreSQL pool
# TYPE idekube_db_pool_wait_seconds_total counter
idekube_db_pool_wait_seconds_total{pool="primary"} 1.5
idekube_db_pool_wait_seconds_total{pool="read"} 0.25
`
	if err := testutil.GatherAndCompare(reg, strings.NewReader(want),
		"idekube_db_pool_acquired",
		"idekube_db_pool_idle",
		"idekube_db_pool_total",
		"idekube_db_pool_max",
		"idekube_db_pool_empty_acquire_total",
		"idekube_db_pool_wait_seconds_total",
	); err != nil {
		t.Fatalf("unexpected pool metrics:\n%v", err)
	}
}

func TestRegisterPoolMetricsNilSafe(t *testing.T) {
	t.Parallel()
	if err := RegisterPoolMetrics(nil, "primary", nil); err != nil {
		t.Fatalf("RegisterPoolMetrics(nil, nil) = %v", err)
	}
	if got := normalizePoolName("unexpected-label"); got != "other" {
		t.Fatalf("normalizePoolName = %q, want other", got)
	}
}
