// Package obstest holds test assertions for the metrics a platform process exposes.
package obstest

import (
	"bufio"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil/promlint"
	dto "github.com/prometheus/client_model/go"

	"github.com/idekube-project/idekube-platform/internal/core/observability"
)

// AssertMetricsExposed fails t unless GET /metrics on handler declares every metric family in names.
func AssertMetricsExposed(t testing.TB, handler http.Handler, names ...string) {
	t.Helper()
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET /metrics = %d: %s", recorder.Code, recorder.Body.String())
	}
	exposed := map[string]bool{}
	scanner := bufio.NewScanner(recorder.Body)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) >= 3 && fields[0] == "#" && fields[1] == "TYPE" {
			exposed[fields[2]] = true
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatalf("read /metrics: %v", err)
	}
	var missing []string
	for _, name := range names {
		if !exposed[name] {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		t.Errorf("/metrics does not expose %v", missing)
	}
}

// AssertMetricNaming fails t when a platform metric gathered from gatherer breaks the platform naming rule or a
// Prometheus convention that promlint checks (help text, base units, suffixes).
func AssertMetricNaming(t testing.TB, gatherer prometheus.Gatherer) {
	t.Helper()
	if err := observability.CheckMetricNames(gatherer); err != nil {
		t.Error(err)
	}
	families, err := gatherer.Gather()
	if err != nil {
		t.Fatalf("gather metrics: %v", err)
	}
	var platform []*dto.MetricFamily
	for _, family := range families {
		if strings.HasPrefix(family.GetName(), "idekube_") {
			platform = append(platform, family)
		}
	}
	problems, err := promlint.NewWithMetricFamilies(platform).Lint()
	if err != nil {
		t.Fatalf("lint metrics: %v", err)
	}
	for _, problem := range problems {
		t.Errorf("metric %s: %s", problem.Metric, problem.Text)
	}
}
