package service

import (
	"fmt"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

const (
	deliveryDelivered = "delivered"
	deliveryFailed    = "failed"
	deliveryDropped   = "dropped"
)

type dispatcherMetrics struct {
	events   *prometheus.CounterVec
	delivery *prometheus.CounterVec
}

func newDispatcherMetrics(registerer prometheus.Registerer, sinks []*sinkConsumer) (*dispatcherMetrics, error) {
	m := &dispatcherMetrics{
		events: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: "idekube", Subsystem: "observability", Name: "audit_events_total",
			Help: "Audit events the dispatcher stored in audit_events, by the first segment of their action and by outcome; duplicates are not counted.",
		}, []string{"action_prefix", "outcome"}),
		delivery: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: "idekube", Subsystem: "observability", Name: "audit_sink_delivery_total",
			Help: "Audit events offered to external sinks, by sink and outcome: delivered, failed (to be retried), or dropped after maxAttempts.",
		}, []string{"sink", "outcome"}),
	}
	lag := &sinkLagCollector{
		desc: prometheus.NewDesc("idekube_observability_audit_sink_lag_seconds",
			"Age of the oldest audit event an external sink has read but not yet acknowledged; 0 when it is caught up. Exported only while this process delivers to the sink.",
			[]string{"sink"}, nil),
		sinks: sinks,
	}
	for _, collector := range []prometheus.Collector{m.events, m.delivery, lag} {
		if err := registerer.Register(collector); err != nil {
			return nil, fmt.Errorf("service: register audit dispatcher metrics: %w", err)
		}
	}
	for _, sink := range sinks {
		for _, outcome := range []string{deliveryDelivered, deliveryFailed, deliveryDropped} {
			m.delivery.WithLabelValues(sink.name, outcome)
		}
	}
	return m, nil
}

func (m *dispatcherMetrics) stored(action, outcome string) {
	prefix, _, _ := strings.Cut(action, ".")
	m.events.WithLabelValues(prefix, strings.ToLower(outcome)).Inc()
}

func (m *dispatcherMetrics) delivered(sink, outcome string, events int) {
	m.delivery.WithLabelValues(sink, outcome).Add(float64(events))
}

type sinkLagCollector struct {
	desc  *prometheus.Desc
	sinks []*sinkConsumer
}

func (c *sinkLagCollector) Describe(ch chan<- *prometheus.Desc) {
	ch <- c.desc
}

func (c *sinkLagCollector) Collect(ch chan<- prometheus.Metric) {
	now := time.Now()
	for _, sink := range c.sinks {
		oldest, running := sink.oldestPending()
		if !running {
			continue
		}
		lag := 0.0
		if !oldest.IsZero() {
			lag = max(now.Sub(oldest).Seconds(), 0)
		}
		metric, err := prometheus.NewConstMetric(c.desc, prometheus.GaugeValue, lag, sink.name)
		if err != nil {
			metric = prometheus.NewInvalidMetric(c.desc, err)
		}
		ch <- metric
	}
}
