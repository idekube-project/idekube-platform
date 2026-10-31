package crypto

import (
	"errors"
	"fmt"

	"github.com/prometheus/client_golang/prometheus"
)

const (
	operationSeal = "seal"
	operationOpen = "open"
)

type metrics struct {
	failures *prometheus.CounterVec
}

// newMetrics registers gauges that read this Envelope's state, so a registry holds the metrics of exactly one Envelope.
func newMetrics(registerer prometheus.Registerer, e *Envelope) (*metrics, error) {
	if registerer == nil {
		return nil, errors.New("crypto: nil metrics registerer")
	}
	failures := prometheus.NewCounterVec(prometheus.CounterOpts{
		Namespace: "idekube",
		Subsystem: "crypto",
		Name:      "operation_failures_total",
		Help:      "Seal and open operations that failed, by operation and reason.",
	}, []string{"operation", "reason"})
	collectors := []prometheus.Collector{
		failures,
		prometheus.NewGaugeFunc(prometheus.GaugeOpts{
			Namespace: "idekube",
			Subsystem: "crypto",
			Name:      "keys_loaded",
			Help:      "1 once the startup key check against the KeyProvider has succeeded.",
		}, func() float64 { return boolGauge(e.Ready() == nil) }),
		prometheus.NewGaugeFunc(prometheus.GaugeOpts{
			Namespace: "idekube",
			Subsystem: "crypto",
			Name:      "key_provider_healthy",
			Help:      "1 when the most recent KeyProvider call reached the provider.",
		}, func() float64 { return boolGauge(e.ProviderHealth().Healthy) }),
		prometheus.NewGaugeFunc(prometheus.GaugeOpts{
			Namespace: "idekube",
			Subsystem: "crypto",
			Name:      "dek_cache_entries",
			Help:      "Unwrapped data keys currently held in the in-memory cache.",
		}, func() float64 { return float64(e.cache.size()) }),
	}
	for _, collector := range collectors {
		if err := registerer.Register(collector); err != nil {
			return nil, fmt.Errorf("crypto: register metrics: %w", err)
		}
	}
	for _, operation := range []string{operationSeal, operationOpen} {
		for _, reason := range failureReasons() {
			failures.WithLabelValues(operation, reason)
		}
	}
	return &metrics{failures: failures}, nil
}

func (m *metrics) failed(operation string, err error) {
	m.failures.WithLabelValues(operation, failureReason(err)).Inc()
}

func boolGauge(value bool) float64 {
	if value {
		return 1
	}
	return 0
}
