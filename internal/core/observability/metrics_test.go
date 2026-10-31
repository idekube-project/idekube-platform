package observability_test

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"

	"github.com/idekube-project/idekube-platform/internal/core/observability"
	"github.com/idekube-project/idekube-platform/internal/core/observability/obstest"
)

func newHealth(t *testing.T) *observability.Health {
	t.Helper()
	health, err := observability.NewHealth(time.Second)
	if err != nil {
		t.Fatal(err)
	}
	return health
}

func externalAuditConfig(t *testing.T) observability.LocalAuditLogConfig {
	t.Helper()
	return observability.LocalAuditLogConfig{
		Dir:                    t.TempDir() + "/audit",
		Component:              "server",
		Instance:               "server-0",
		QueueSize:              16,
		AppendTimeout:          time.Minute,
		MaxFileSize:            1 << 20,
		MaxFileAge:             time.Hour,
		Retention:              24 * time.Hour,
		MaxTotalSize:           4 << 20,
		UnhealthyAfterFailures: 3,
		DiskUsageAlertRatio:    0.8,
	}
}

// AC-OBS-002: the ops handler exposes the runtime collectors and the observability library's own metrics, and every
// platform metric follows the naming rule.
func TestOpsHandlerExposesObservabilityMetrics(t *testing.T) {
	registry := observability.NewMetricsRegistry()
	auditLog, err := observability.NewLocalAuditLog(externalAuditConfig(t), registry, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := auditLog.Close(context.Background()); err != nil {
			t.Error(err)
		}
	})

	handler := observability.NewOpsHandler(registry, newHealth(t))
	obstest.AssertMetricsExposed(t, handler,
		"go_goroutines",
		"idekube_observability_audit_local_write_failures_total",
		"idekube_observability_audit_local_write_duration_seconds",
		"idekube_observability_audit_local_disk_usage_ratio",
		"idekube_observability_audit_local_rotated_by_cap_total",
	)
	obstest.AssertMetricNaming(t, registry)
}

func TestCheckMetricName(t *testing.T) {
	tests := []struct {
		name    string
		kind    dto.MetricType
		wantErr bool
	}{
		{"idekube_api_requests_total", dto.MetricType_COUNTER, false},
		{"idekube_workspace_start_duration_seconds", dto.MetricType_HISTOGRAM, false},
		{"idekube_observability_notification_backlog", dto.MetricType_GAUGE, false},
		{"idekube_runtime_agent_connected", dto.MetricType_GAUGE, false},
		{"idekube_db_outbox_consumer_lag", dto.MetricType_GAUGE, false},
		{"idekube_api_requests", dto.MetricType_COUNTER, true},
		{"idekube_runtime_agents_total", dto.MetricType_GAUGE, true},
		{"idekube_billing_cost_total", dto.MetricType_COUNTER, true},
		{"api_requests_total", dto.MetricType_COUNTER, true},
		{"idekube_api_", dto.MetricType_GAUGE, true},
		{"idekube_api_requestCount_total", dto.MetricType_COUNTER, true},
		{"idekube_api__requests_total", dto.MetricType_COUNTER, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := observability.CheckMetricName(tc.name, tc.kind)
			if (err != nil) != tc.wantErr {
				t.Errorf("CheckMetricName(%q, %s) = %v, want error %v", tc.name, tc.kind, err, tc.wantErr)
			}
		})
	}
}

func TestCheckMetricNamesReportsEveryOffender(t *testing.T) {
	registry := observability.NewMetricsRegistry()
	registry.MustRegister(
		prometheus.NewCounter(prometheus.CounterOpts{Name: "idekube_api_requests", Help: "h"}),
		prometheus.NewGauge(prometheus.GaugeOpts{Name: "idekube_runtime_up_total", Help: "h"}),
		prometheus.NewGauge(prometheus.GaugeOpts{Name: "idekube_runtime_agent_connected", Help: "h"}),
	)
	err := observability.CheckMetricNames(registry)
	if err == nil {
		t.Fatal("CheckMetricNames accepted misnamed metrics")
	}
	for _, offender := range []string{"idekube_api_requests", "idekube_runtime_up_total"} {
		if !strings.Contains(err.Error(), offender) {
			t.Errorf("error does not name %s: %v", offender, err)
		}
	}
	if strings.Contains(err.Error(), "agent_connected") || strings.Contains(err.Error(), "go_") {
		t.Errorf("error names a valid or runtime metric: %v", err)
	}
}
