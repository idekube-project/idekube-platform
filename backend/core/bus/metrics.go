package bus

import (
	"errors"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

var (
	publishTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "idekube_bus_publish_total",
		Help: "Valkey bus pub/sub publish outcomes",
	}, []string{"result"})

	publishPending = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "idekube_bus_publish_pending",
		Help: "Distinct topics currently queued for asynchronous Valkey bus publishing",
	})

	receiveTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "idekube_bus_receive_total",
		Help: "Valkey bus subscriber handler invocations by outcome",
	}, []string{"result"})

	reconnectsTotal = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "idekube_bus_reconnects_total",
		Help: "Valkey bus pub/sub subscription disconnects triggering reconnects",
	})

	streamOpsTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "idekube_bus_stream_ops_total",
		Help: "Valkey stream operations by operation and bounded result",
	}, []string{"op", "result"})

	commandDuration = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "idekube_bus_command_duration_seconds",
		Help:    "Duration of Valkey bus operations in seconds",
		Buckets: []float64{0.0005, 0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5},
	}, []string{"op"})
)

// Metrics holds all low-cardinality Prometheus collectors for the Valkey bus.
var Metrics = []prometheus.Collector{
	publishTotal,
	publishPending,
	receiveTotal,
	reconnectsTotal,
	streamOpsTotal,
	commandDuration,
}

// RegisterMetrics registers all bus Prometheus collectors on reg, ignoring
// duplicate registration errors.
func RegisterMetrics(reg prometheus.Registerer) error {
	if reg == nil {
		return nil
	}
	for _, c := range Metrics {
		if err := reg.Register(c); err != nil {
			if _, ok := errors.AsType[prometheus.AlreadyRegisteredError](err); !ok {
				return err
			}
		}
	}
	return nil
}

func observeStreamOp(op string, started time.Time, err error) {
	result := "ok"
	switch {
	case err == nil:
	case errors.Is(err, ErrStreamFull):
		result = "full"
	case errors.Is(err, ErrUnavailable):
		result = "unavailable"
	default:
		result = "error"
	}
	streamOpsTotal.WithLabelValues(op, result).Inc()
	if !started.IsZero() {
		commandDuration.WithLabelValues("stream_" + op).Observe(time.Since(started).Seconds())
	}
}
