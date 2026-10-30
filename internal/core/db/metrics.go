package db

import (
	"errors"
	"fmt"

	"github.com/prometheus/client_golang/prometheus"
)

type metrics struct {
	sessionTimeouts *prometheus.CounterVec
}

func newMetrics(registerer prometheus.Registerer) (*metrics, error) {
	if registerer == nil {
		return nil, errors.New("db: nil metrics registerer")
	}
	sessionTimeouts, err := registerCounterVec(registerer, prometheus.NewCounterVec(prometheus.CounterOpts{
		Namespace: "idekube",
		Subsystem: "db",
		Name:      "session_timeouts_total",
		Help:      "Transactions that failed because a database session timeout fired, by timeout kind.",
	}, []string{"kind"}))
	if err != nil {
		return nil, err
	}
	for _, kind := range sessionTimeoutKinds() {
		sessionTimeouts.WithLabelValues(string(kind))
	}
	return &metrics{sessionTimeouts: sessionTimeouts}, nil
}

// registerCounterVec reuses an identical collector already on the registry, so several pools in one process share it.
func registerCounterVec(registerer prometheus.Registerer, c *prometheus.CounterVec) (*prometheus.CounterVec, error) {
	err := registerer.Register(c)
	if err == nil {
		return c, nil
	}
	var already prometheus.AlreadyRegisteredError
	if errors.As(err, &already) {
		if existing, ok := already.ExistingCollector.(*prometheus.CounterVec); ok {
			return existing, nil
		}
	}
	return nil, fmt.Errorf("db: register metrics: %w", err)
}
