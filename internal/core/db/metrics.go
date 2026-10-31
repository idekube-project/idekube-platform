package db

import (
	"errors"
	"fmt"

	"github.com/prometheus/client_golang/prometheus"
)

const (
	metricsNamespace = "idekube"
	metricsSubsystem = "db"
)

type metrics struct {
	sessionTimeouts *prometheus.CounterVec
}

func newMetrics(registerer prometheus.Registerer) (*metrics, error) {
	if registerer == nil {
		return nil, errors.New("db: nil metrics registerer")
	}
	sessionTimeouts, err := registerCollector(registerer, prometheus.NewCounterVec(prometheus.CounterOpts{
		Namespace: metricsNamespace,
		Subsystem: metricsSubsystem,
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

// registerCollector reuses an identical collector already on the registry, so several stores in one process share it.
func registerCollector[C prometheus.Collector](registerer prometheus.Registerer, c C) (C, error) {
	var zero C
	if registerer == nil {
		return zero, errors.New("db: nil metrics registerer")
	}
	err := registerer.Register(c)
	if err == nil {
		return c, nil
	}
	var already prometheus.AlreadyRegisteredError
	if errors.As(err, &already) {
		if existing, ok := already.ExistingCollector.(C); ok {
			return existing, nil
		}
	}
	return zero, fmt.Errorf("db: register metrics: %w", err)
}

func gaugeOpts(name, help string) prometheus.GaugeOpts {
	return prometheus.GaugeOpts{Namespace: metricsNamespace, Subsystem: metricsSubsystem, Name: name, Help: help}
}

func counterOpts(name, help string) prometheus.CounterOpts {
	return prometheus.CounterOpts{Namespace: metricsNamespace, Subsystem: metricsSubsystem, Name: name, Help: help}
}

// clearableGauge is a gauge without labels that can stop being exported: after clear it is absent until the next set.
// The global lease holder's gauges use it, so a replica that stops leading exports none of its last values.
type clearableGauge struct {
	vec *prometheus.GaugeVec
}

func newClearableGauge(registerer prometheus.Registerer, name, help string) (clearableGauge, error) {
	vec, err := registerCollector(registerer, prometheus.NewGaugeVec(gaugeOpts(name, help), nil))
	return clearableGauge{vec: vec}, err
}

func (g clearableGauge) set(v float64) {
	g.vec.WithLabelValues().Set(v)
}

func (g clearableGauge) clear() {
	g.vec.Reset()
}

func newNoDurableConsumerGauge(registerer prometheus.Registerer) (clearableGauge, error) {
	return newClearableGauge(registerer, "outbox_no_durable_consumer", "1 when outbox_cursors has no row, so cleanup deletes nothing.")
}

type leaseMetrics struct {
	holder         *prometheus.GaugeVec
	renew          *prometheus.HistogramVec
	renewLockWaits *prometheus.CounterVec
}

func newLeaseMetrics(registerer prometheus.Registerer) (*leaseMetrics, error) {
	holder, err := registerCollector(registerer, prometheus.NewGaugeVec(gaugeOpts("lease_holder",
		"1 while this process holds the lease, by lease name."), []string{"lease"}))
	if err != nil {
		return nil, err
	}
	renew, err := registerCollector(registerer, prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Namespace: metricsNamespace,
		Subsystem: metricsSubsystem,
		Name:      "lease_renew_duration_seconds",
		Help:      "Duration of lease renewal transactions, by lease name; shard leases share the label value shard.",
		Buckets:   prometheus.DefBuckets,
	}, []string{"lease"}))
	if err != nil {
		return nil, err
	}
	lockWaits, err := registerCollector(registerer, prometheus.NewCounterVec(counterOpts("lease_renew_lock_waits_total",
		"Lease renewals that failed because the writeback lock timeout fired, by lease name."), []string{"lease"}))
	if err != nil {
		return nil, err
	}
	return &leaseMetrics{holder: holder, renew: renew, renewLockWaits: lockWaits}, nil
}
