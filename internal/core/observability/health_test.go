package observability_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/idekube-project/idekube-platform/internal/core/observability"
)

type probeResponse struct {
	code int
	body struct {
		Status string `json:"status"`
		Checks []struct {
			Name          string `json:"name"`
			Status        string `json:"status"`
			Reason        string `json:"reason"`
			Informational bool   `json:"informational"`
		} `json:"checks"`
	}
	raw string
}

func probe(t *testing.T, handler http.Handler, path string) probeResponse {
	t.Helper()
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
	response := probeResponse{code: recorder.Code, raw: recorder.Body.String()}
	if got := recorder.Header().Get("Content-Type"); got != "application/json" {
		t.Fatalf("GET %s Content-Type = %q", path, got)
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response.body); err != nil {
		t.Fatalf("GET %s body is not JSON: %q: %v", path, response.raw, err)
	}
	return response
}

func mustRegister(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// AC-OBS-007: a failing dependency check makes /readyz 503 while /healthz stays 200.
func TestReadyzFailsWhenADependencyCheckFails(t *testing.T) {
	health := newHealth(t)
	dbDown := errors.New("dial tcp 10.0.0.5:5432: connect: connection refused (password=hunter2)")
	mustRegister(t, health.RegisterReadinessCheck("db", func(context.Context) error { return dbDown }))
	mustRegister(t, health.RegisterReadinessCheck("plugins", func(context.Context) error { return nil }))
	mustRegister(t, health.RegisterInformationalCheck("global-lease", func(context.Context) error { return errors.New("not the holder") }))
	handler := observability.NewOpsHandler(observability.NewMetricsRegistry(), health)

	ready := probe(t, handler, "/readyz")
	if ready.code != http.StatusServiceUnavailable || ready.body.Status != "fail" {
		t.Fatalf("/readyz = %d %s", ready.code, ready.raw)
	}
	if strings.Contains(ready.raw, "hunter2") {
		t.Errorf("/readyz leaks a secret: %s", ready.raw)
	}
	byName := map[string]int{}
	for i, check := range ready.body.Checks {
		byName[check.Name] = i
	}
	db := ready.body.Checks[byName["db"]]
	if db.Status != "fail" || !strings.Contains(db.Reason, "connection refused") {
		t.Errorf("db check = %+v", db)
	}
	if ready.body.Checks[byName["plugins"]].Status != "ok" {
		t.Errorf("plugins check = %+v", ready.body.Checks[byName["plugins"]])
	}
	if lease := ready.body.Checks[byName["global-lease"]]; !lease.Informational || lease.Status != "fail" {
		t.Errorf("global-lease check = %+v", lease)
	}

	if live := probe(t, handler, "/healthz"); live.code != http.StatusOK || live.body.Status != "ok" {
		t.Errorf("/healthz = %d %s", live.code, live.raw)
	}
}

func TestReadyzIgnoresFailingInformationalChecks(t *testing.T) {
	health := newHealth(t)
	mustRegister(t, health.RegisterReadinessCheck("db", func(context.Context) error { return nil }))
	mustRegister(t, health.RegisterInformationalCheck("shard-leases", func(context.Context) error { return errors.New("holding 0 of 2") }))
	ready := probe(t, observability.NewOpsHandler(observability.NewMetricsRegistry(), health), "/readyz")
	if ready.code != http.StatusOK || ready.body.Status != "ok" || len(ready.body.Checks) != 2 {
		t.Errorf("/readyz = %d %s", ready.code, ready.raw)
	}
}

func TestReadyzTimesOutSlowChecks(t *testing.T) {
	health, err := observability.NewHealth(20 * time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	mustRegister(t, health.RegisterReadinessCheck("stuck", func(context.Context) error {
		<-release
		return nil
	}))
	ready := probe(t, observability.NewOpsHandler(observability.NewMetricsRegistry(), health), "/readyz")
	if ready.code != http.StatusServiceUnavailable || !strings.Contains(ready.body.Checks[0].Reason, "no result within") {
		t.Errorf("/readyz = %d %s", ready.code, ready.raw)
	}
}

func TestHealthzFailsOnLivenessCheck(t *testing.T) {
	health := newHealth(t)
	mustRegister(t, health.RegisterLivenessCheck("event-loop", func(context.Context) error { return errors.New("stalled") }))
	handler := observability.NewOpsHandler(observability.NewMetricsRegistry(), health)
	if live := probe(t, handler, "/healthz"); live.code != http.StatusServiceUnavailable || live.body.Checks[0].Name != "event-loop" {
		t.Errorf("/healthz = %d %s", live.code, live.raw)
	}
	if ready := probe(t, handler, "/readyz"); ready.code != http.StatusOK || len(ready.body.Checks) != 0 {
		t.Errorf("/readyz = %d %s", ready.code, ready.raw)
	}
}

func TestHealthRejectsInvalidRegistrations(t *testing.T) {
	health := newHealth(t)
	mustRegister(t, health.RegisterReadinessCheck("db", func(context.Context) error { return nil }))
	for name, err := range map[string]error{
		"duplicate name": health.RegisterInformationalCheck("db", func(context.Context) error { return nil }),
		"empty name":     health.RegisterReadinessCheck("", func(context.Context) error { return nil }),
		"nil check":      health.RegisterLivenessCheck("x", nil),
	} {
		if err == nil {
			t.Errorf("%s: registration succeeded", name)
		}
	}
	if _, err := observability.NewHealth(0); err == nil {
		t.Error("NewHealth accepted a zero timeout")
	}
}
