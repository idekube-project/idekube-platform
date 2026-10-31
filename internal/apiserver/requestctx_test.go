package apiserver_test

import (
	"bufio"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	dto "github.com/prometheus/client_model/go"

	"github.com/idekube-project/idekube-platform/internal/apiserver"
	apitestv1 "github.com/idekube-project/idekube-platform/internal/apitest/gen/idekube/apitest/v1"
	"github.com/idekube-project/idekube-platform/internal/core/observability"
	"github.com/idekube-project/idekube-platform/internal/core/observability/obstest"
)

const getExamplePath = "/api/idekube.apitest.v1.ExampleService/GetExample"

var errLeakyInternal = errors.New("dial tcp 10.0.0.7:5432: connection refused")

func logRecords(t *testing.T, logs string) []map[string]any {
	t.Helper()
	var records []map[string]any
	scanner := bufio.NewScanner(strings.NewReader(logs))
	for scanner.Scan() {
		var record map[string]any
		if err := json.Unmarshal(scanner.Bytes(), &record); err != nil {
			t.Fatalf("log line %q is not JSON: %v", scanner.Text(), err)
		}
		records = append(records, record)
	}
	return records
}

func TestRequestIDReachesResponseLogsAndAudit(t *testing.T) {
	e := newEnv(t)
	e.examples.logLine = "handled"
	e.start()

	t.Run("inbound", func(t *testing.T) {
		ctx, info := connect.NewClientContext(t.Context())
		info.RequestHeader().Set("Authorization", "Bearer "+tokenAlice)
		info.RequestHeader().Set(apiserver.HeaderRequestID, "req-from-client.1")
		if _, err := e.exampleClient().UpdateExample(ctx, &apitestv1.UpdateExampleRequest{ExampleId: "ex-1", DisplayName: "renamed"}); err != nil {
			t.Fatalf("UpdateExample: %v", err)
		}
		if got := info.ResponseHeader().Get(apiserver.HeaderRequestID); got != "req-from-client.1" {
			t.Errorf("response %s = %q, want the inbound ID", apiserver.HeaderRequestID, got)
		}
		audit, _, _ := e.mem.snapshot()
		if len(audit) != 1 || audit[0].RequestID != "req-from-client.1" {
			t.Errorf("audit = %+v, want the inbound request ID", audit)
		}
		var handled bool
		for _, record := range logRecords(t, e.logs.String()) {
			if record["msg"] == "handled" {
				handled = true
				if record[observability.FieldRequestID] != "req-from-client.1" || record[observability.FieldUserID] != users()[tokenAlice].ID {
					t.Errorf("handler log record = %v, want the request and user IDs", record)
				}
			}
		}
		if !handled {
			t.Errorf("no handler log record in:\n%s", e.logs)
		}
	})

	t.Run("generated", func(t *testing.T) {
		for _, inbound := range []string{"", "not a valid id", strings.Repeat("x", 500)} {
			ctx, info := connect.NewClientContext(t.Context())
			info.RequestHeader().Set("Authorization", "Bearer "+tokenAlice)
			if inbound != "" {
				info.RequestHeader().Set(apiserver.HeaderRequestID, inbound)
			}
			if _, err := e.exampleClient().GetExample(ctx, &apitestv1.GetExampleRequest{ExampleId: "ex-1"}); err != nil {
				t.Fatalf("GetExample: %v", err)
			}
			got := info.ResponseHeader().Get(apiserver.HeaderRequestID)
			if len(got) != 26 || got != strings.ToLower(got) || got == inbound {
				t.Errorf("inbound %q: response request ID %q, want a generated lowercase ULID", inbound, got)
			}
		}
	})
}

func TestInternalErrorsAreLoggedUnderTheRequestID(t *testing.T) {
	e := newEnv(t)
	e.examples.getErr = errLeakyInternal
	e.start()
	ctx, info := connect.NewClientContext(t.Context())
	info.RequestHeader().Set("Authorization", "Bearer "+tokenAlice)
	_, err := e.exampleClient().GetExample(ctx, &apitestv1.GetExampleRequest{ExampleId: "ex-1"})
	requireCode(t, err, connect.CodeInternal, apiserver.ReasonInternal)
	if strings.Contains(err.Error(), "10.0.0.7") {
		t.Errorf("client error %q leaks the internal cause", err)
	}
	requestID := info.ResponseHeader().Get(apiserver.HeaderRequestID)
	var logged bool
	for _, record := range logRecords(t, e.logs.String()) {
		if record[observability.FieldRequestID] == requestID && strings.Contains(record[observability.FieldError].(string), "10.0.0.7") {
			logged = true
		}
	}
	if !logged {
		t.Errorf("no log record of the internal cause under request ID %s:\n%s", requestID, e.logs)
	}
}

// ADR-0021: the request host comes from Host unless the peer is a trusted proxy; forwarded hosts from others are ignored and counted.
// A trusted proxy's headers count only in the configured family: proxies pass a client's headers of the other family
// through unchanged, so those are ignored without falling back to them.
func TestRequestHostFromTrustedProxiesOnly(t *testing.T) {
	const (
		xForwarded = apiserver.TrustedProxyHeaderXForwarded
		forwarded  = apiserver.TrustedProxyHeaderForwarded
	)
	trusted := []netip.Prefix{netip.MustParsePrefix("10.1.0.0/16"), netip.MustParsePrefix("fd00::/8")}
	tests := []struct {
		name, peer   string
		family       apiserver.TrustedProxyHeader
		headers      map[string]string
		wantHost     string
		wantIP       string
		wantIgnored  bool
		wantRejected bool
	}{
		{name: "direct", peer: "192.0.2.10:5000", family: xForwarded, wantHost: "console.example.com", wantIP: "192.0.2.10"},
		{name: "untrusted X-Forwarded-Host", peer: "192.0.2.10:5000", family: xForwarded, headers: map[string]string{"X-Forwarded-Host": "evil.example.com", "X-Forwarded-For": "203.0.113.9"}, wantHost: "console.example.com", wantIP: "192.0.2.10", wantIgnored: true},
		{name: "untrusted Forwarded", peer: "192.0.2.10:5000", family: forwarded, headers: map[string]string{"Forwarded": "for=203.0.113.9;host=evil.example.com"}, wantHost: "console.example.com", wantIP: "192.0.2.10", wantIgnored: true},
		{name: "trusted X-Forwarded-Host takes the proxy's element", peer: "10.1.2.3:5000", family: xForwarded, headers: map[string]string{"X-Forwarded-Host": "spoofed.example.com, ingress.example.com", "X-Forwarded-For": "198.51.100.1, 203.0.113.9"}, wantHost: "ingress.example.com", wantIP: "203.0.113.9"},
		{name: "x-forwarded family ignores a client's Forwarded", peer: "10.1.2.3:5000", family: xForwarded, headers: map[string]string{"Forwarded": `for=198.51.100.66;host=evil.example.com`, "X-Forwarded-Host": "ingress.example.com", "X-Forwarded-For": "203.0.113.9"}, wantHost: "ingress.example.com", wantIP: "203.0.113.9"},
		{name: "x-forwarded family does not fall back to Forwarded", peer: "10.1.2.3:5000", family: xForwarded, headers: map[string]string{"Forwarded": `for=198.51.100.66;host=evil.example.com`}, wantHost: "console.example.com", wantIP: "10.1.2.3"},
		{name: "x-forwarded family ignores a malformed Forwarded", peer: "10.1.2.3:5000", family: xForwarded, headers: map[string]string{"Forwarded": `host="unterminated`}, wantHost: "console.example.com", wantIP: "10.1.2.3"},
		{name: "forwarded family takes the proxy's element and ignores X- headers", peer: "10.1.2.3:5000", family: forwarded, headers: map[string]string{"Forwarded": `for=198.51.100.1;host=a.example.com, for="[2001:db8::7]:4711";host="b.example.com"`, "X-Forwarded-Host": "evil.example.com", "X-Forwarded-For": "198.51.100.66"}, wantHost: "b.example.com", wantIP: "2001:db8::7"},
		{name: "forwarded family does not fall back to X- headers", peer: "10.1.2.3:5000", family: forwarded, headers: map[string]string{"X-Forwarded-Host": "evil.example.com", "X-Forwarded-For": "198.51.100.66"}, wantHost: "console.example.com", wantIP: "10.1.2.3"},
		{name: "forwarded family ignores a malformed X-Forwarded-Host", peer: "10.1.2.3:5000", family: forwarded, headers: map[string]string{"X-Forwarded-Host": "bad host"}, wantHost: "console.example.com", wantIP: "10.1.2.3"},
		{name: "trusted IPv6 peer without forwarded headers", peer: "[fd00::1]:5000", family: forwarded, wantHost: "console.example.com", wantIP: "fd00::1"},
		{name: "trusted malformed X-Forwarded-Host", peer: "10.1.2.3:5000", family: xForwarded, headers: map[string]string{"X-Forwarded-Host": "bad host"}, wantRejected: true},
		{name: "trusted malformed Forwarded", peer: "10.1.2.3:5000", family: forwarded, headers: map[string]string{"Forwarded": `host="unterminated`}, wantRejected: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t)
			e.config.TrustedProxies = trusted
			e.config.TrustedProxyHeader = tt.family
			e.start()
			newRequest := func() *http.Request {
				req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, getExamplePath, strings.NewReader(`{"exampleId":"ex-1"}`))
				req.Host = "console.example.com"
				req.RemoteAddr = tt.peer
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("Authorization", "Bearer "+tokenAlice)
				for name, value := range tt.headers {
					req.Header.Set(name, value)
				}
				return req
			}
			recorder := httptest.NewRecorder()
			e.server.Handler().ServeHTTP(recorder, newRequest())
			if tt.wantRejected {
				if recorder.Code != http.StatusBadRequest {
					t.Fatalf("status = %d, want 400", recorder.Code)
				}
				return
			}
			if recorder.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", recorder.Code, recorder.Body)
			}
			e.examples.mu.Lock()
			handlerHost := e.examples.hosts[len(e.examples.hosts)-1]
			e.examples.mu.Unlock()
			if handlerHost != tt.wantHost || e.users.lastHost() != tt.wantHost {
				t.Errorf("host seen by handler %q, by resolver %q, want %q", handlerHost, e.users.lastHost(), tt.wantHost)
			}
			ignored := counterValue(t, e, "idekube_api_forwarded_host_ignored_total", nil)
			if (ignored > 0) != tt.wantIgnored {
				t.Errorf("ignored forwarded host count = %v, want counted: %v", ignored, tt.wantIgnored)
			}
			e.examples.getErr = apiserver.NewError(connect.CodePermissionDenied, apiserver.ReasonPermissionDenied, "denied", nil)
			e.server.Handler().ServeHTTP(httptest.NewRecorder(), newRequest())
			audit, _, _ := e.mem.snapshot()
			if len(audit) != 1 || audit[0].Actor.IP != tt.wantIP {
				t.Errorf("audit = %+v, want actor IP %s", audit, tt.wantIP)
			}
		})
	}
}

func counterValue(t *testing.T, e *env, name string, labels map[string]string) float64 {
	t.Helper()
	families, err := e.registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	var total float64
	for _, family := range families {
		if family.GetName() != name {
			continue
		}
		for _, metric := range family.GetMetric() {
			if matchLabels(metric, labels) {
				total += metric.GetCounter().GetValue() + float64(metric.GetHistogram().GetSampleCount())
			}
		}
	}
	return total
}

func matchLabels(metric *dto.Metric, labels map[string]string) bool {
	for name, value := range labels {
		found := false
		for _, pair := range metric.GetLabel() {
			if pair.GetName() == name && pair.GetValue() == value {
				found = true
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func TestMetrics(t *testing.T) {
	e := newEnv(t).start()
	client := e.exampleClient()
	if _, err := client.GetExample(callContext(t.Context(), tokenAlice), &apitestv1.GetExampleRequest{ExampleId: "ex-1"}); err != nil {
		t.Fatal(err)
	}
	_, err := client.GetExample(callContext(t.Context(), ""), &apitestv1.GetExampleRequest{ExampleId: "ex-1"})
	requireCode(t, err, connect.CodeUnauthenticated, apiserver.ReasonUnauthenticated)

	procedure := "/idekube.apitest.v1.ExampleService/GetExample"
	if got := counterValue(t, e, "idekube_api_requests_total", map[string]string{"procedure": procedure, "code": "ok"}); got != 1 {
		t.Errorf("ok requests = %v, want 1", got)
	}
	if got := counterValue(t, e, "idekube_api_requests_total", map[string]string{"procedure": procedure, "code": connect.CodeUnauthenticated.String()}); got != 1 {
		t.Errorf("unauthenticated requests = %v, want 1", got)
	}
	if got := counterValue(t, e, "idekube_api_request_duration_seconds", map[string]string{"procedure": procedure}); got != 2 {
		t.Errorf("duration samples = %v, want 2", got)
	}
	obstest.AssertMetricNaming(t, e.registry)
	health, err := observability.NewHealth(time.Second)
	if err != nil {
		t.Fatal(err)
	}
	obstest.AssertMetricsExposed(t, observability.NewOpsHandler(e.registry, health),
		"idekube_api_requests_total", "idekube_api_request_duration_seconds", "idekube_api_forwarded_host_ignored_total")
}

func TestServerSpanJoinsTheCallersTrace(t *testing.T) {
	e := newEnv(t).start()
	const traceID = "4bf92f3577b34da6a3ce929d0e0e4736"
	ctx := callContext(t.Context(), tokenAlice, "traceparent", "00-"+traceID+"-00f067aa0ba902b7-01")
	if _, err := e.exampleClient().UpdateExample(ctx, &apitestv1.UpdateExampleRequest{ExampleId: "ex-1", DisplayName: "renamed"}); err != nil {
		t.Fatal(err)
	}
	spans := e.spans.Ended()
	if len(spans) != 1 || spans[0].Name() != "idekube.apitest.v1.ExampleService/UpdateExample" || spans[0].SpanContext().TraceID().String() != traceID {
		t.Fatalf("spans = %v, want one server span in trace %s", spans, traceID)
	}
	audit, _, _ := e.mem.snapshot()
	if len(audit) != 1 || audit[0].TraceID != traceID {
		t.Errorf("audit = %+v, want trace ID %s", audit, traceID)
	}
}
