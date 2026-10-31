package plugin_test

import (
	"context"
	"errors"
	"testing"
	"time"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/idekube-project/idekube-platform/internal/core/plugin"
	fakev1 "github.com/idekube-project/idekube-platform/internal/core/plugin/plugintest/gen/idekube/plugin/fake/v1"
)

const (
	callMethod = fakev1.FakePlugin_Call_FullMethodName
	statMethod = fakev1.FakePlugin_Stat_FullMethodName
	// slack bounds how late a deadline may fire on a loaded test machine without the test failing.
	slack = time.Second
)

// AC-PLG-007 / INV-PLG-002: a builtin that blocks and ignores its context still returns DEADLINE_EXCEEDED within
// the injected timeout; the timeouts are counted and open the breaker, which later half-opens for one probe.
func TestBlockingBuiltinTimesOutAndOpensTheBreaker(t *testing.T) {
	const timeout = 30 * time.Millisecond
	h := newHarness(t, withOptions(func(o *plugin.InvokerOptions) { o.BreakerFailureThreshold = 3 }))
	client := h.client(t, timeout)
	h.fake.Block()

	for i := range 3 {
		start := time.Now()
		_, err := client.Call(context.Background(), &fakev1.CallRequest{})
		elapsed := time.Since(start)
		requireStatus(t, err, codes.DeadlineExceeded, plugin.ReasonTimeout)
		if elapsed < timeout || elapsed > timeout+slack {
			t.Fatalf("call %d returned after %s, want about %s", i, elapsed, timeout)
		}
	}
	if got := h.calls(t, callMethod, "timeout"); got != 3 {
		t.Fatalf("calls_total{outcome=timeout} = %v, want 3", got)
	}
	if h.gauge(t, "idekube_plugin_circuit_open") != 1 || h.gauge(t, "idekube_plugin_health") != 0 {
		t.Fatal("breaker did not open after 3 consecutive timeouts")
	}

	_, err := client.Call(context.Background(), &fakev1.CallRequest{})
	requireStatus(t, err, codes.Unavailable, plugin.ReasonCircuitOpen)
	if got := h.fake.Invocations("Call"); got != 3 {
		t.Fatalf("an open breaker let a call reach the plugin (%d invocations)", got)
	}
	if got := h.calls(t, callMethod, "circuit_open"); got != 1 {
		t.Fatalf("calls_total{outcome=circuit_open} = %v, want 1", got)
	}

	// Half-open: exactly one probe reaches the plugin; it times out and the breaker opens again.
	h.clock.Advance(plugin.DefaultInvokerOptions().BreakerOpenDuration)
	probe := make(chan error, 1)
	go func() {
		_, err := client.Call(context.Background(), &fakev1.CallRequest{})
		probe <- err
	}()
	eventually(t, "the half-open probe", func() bool { return h.fake.Invocations("Call") == 4 })
	_, err = client.Call(context.Background(), &fakev1.CallRequest{})
	requireStatus(t, err, codes.Unavailable, plugin.ReasonCircuitOpen)
	requireStatus(t, <-probe, codes.DeadlineExceeded, plugin.ReasonTimeout)
	_, err = client.Call(context.Background(), &fakev1.CallRequest{})
	requireStatus(t, err, codes.Unavailable, plugin.ReasonCircuitOpen)

	// A successful probe closes it.
	h.fake.Unblock()
	h.clock.Advance(plugin.DefaultInvokerOptions().BreakerOpenDuration)
	if _, err := client.Call(context.Background(), &fakev1.CallRequest{Payload: "p"}); err != nil {
		t.Fatalf("probe after recovery: %v", err)
	}
	if h.gauge(t, "idekube_plugin_circuit_open") != 0 || h.gauge(t, "idekube_plugin_health") != 1 {
		t.Fatal("breaker did not close after a successful probe")
	}
	if _, err := client.Call(context.Background(), &fakev1.CallRequest{}); err != nil {
		t.Fatal(err)
	}
}

// A method's own default_deadline wins over the plugin's configured timeout.
func TestMethodDeadlineWinsOverPluginTimeout(t *testing.T) {
	h := newHarness(t)
	client := h.client(t, time.Hour)
	h.fake.Block()
	start := time.Now()
	_, err := client.Ping(context.Background(), &fakev1.PingRequest{})
	requireStatus(t, err, codes.DeadlineExceeded, plugin.ReasonTimeout)
	if elapsed := time.Since(start); elapsed > slack {
		t.Fatalf("Ping returned after %s; its 100ms default_deadline did not apply", elapsed)
	}
}

func TestOnlyIdempotentReadsAreRetried(t *testing.T) {
	unavailable := status.Error(codes.Unavailable, "flaky")
	tests := []struct {
		name        string
		call        func(context.Context, fakev1.FakePluginClient) error
		arrange     func(*harness)
		method      string
		wantCode    codes.Code
		invocations int
	}{
		{
			name:        "read succeeds after two retries",
			arrange:     func(h *harness) { h.fake.FailStat(2, unavailable) },
			call:        stat,
			method:      "Stat",
			wantCode:    codes.OK,
			invocations: 3,
		},
		{
			name:        "read gives up after two retries",
			arrange:     func(h *harness) { h.fake.FailStat(10, unavailable) },
			call:        stat,
			method:      "Stat",
			wantCode:    codes.Unavailable,
			invocations: 3,
		},
		{
			name:        "read is not retried after a definite answer",
			arrange:     func(h *harness) { h.fake.FailStat(10, status.Error(codes.NotFound, "no such key")) },
			call:        stat,
			method:      "Stat",
			wantCode:    codes.NotFound,
			invocations: 1,
		},
		{
			name:    "write is never retried",
			arrange: func(h *harness) { h.fake.FailCalls(unavailable) },
			call: func(ctx context.Context, c fakev1.FakePluginClient) error {
				_, err := c.Call(ctx, &fakev1.CallRequest{})
				return err
			},
			method:      "Call",
			wantCode:    codes.Unavailable,
			invocations: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t)
			client := h.client(t, time.Second)
			tt.arrange(h)
			if err := tt.call(context.Background(), client); status.Code(err) != tt.wantCode {
				t.Fatalf("error = %v, want code %s", err, tt.wantCode)
			}
			if got := h.fake.Invocations(tt.method); got != tt.invocations {
				t.Fatalf("%s reached the plugin %d times, want %d", tt.method, got, tt.invocations)
			}
		})
	}
}

func stat(ctx context.Context, client fakev1.FakePluginClient) error {
	_, err := client.Stat(ctx, &fakev1.StatRequest{Key: "k"})
	return err
}

// Unknown and non-status errors become UNAVAILABLE and count as failures; definite answers pass through unchanged
// and keep the breaker closed.
func TestErrorMapping(t *testing.T) {
	boom := errors.New("boom")
	tests := []struct {
		name       string
		pluginErr  error
		wantCode   codes.Code
		wantReason string
		wantCause  error
		opens      bool
	}{
		{"plain error", boom, codes.Unavailable, plugin.ReasonUnavailable, boom, true},
		{"unknown status", status.Error(codes.Unknown, "?"), codes.Unavailable, plugin.ReasonUnavailable, nil, true},
		{"internal status", status.Error(codes.Internal, "bug"), codes.Internal, "", nil, true},
		{"invalid argument", status.Error(codes.InvalidArgument, "bad"), codes.InvalidArgument, "", nil, false},
		{"plugin's own deadline", context.DeadlineExceeded, codes.DeadlineExceeded, plugin.ReasonTimeout, context.DeadlineExceeded, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t, withOptions(func(o *plugin.InvokerOptions) { o.BreakerFailureThreshold = 1 }))
			client := h.client(t, time.Second)
			h.fake.FailCalls(tt.pluginErr)
			_, err := client.Call(context.Background(), &fakev1.CallRequest{})
			requireStatus(t, err, tt.wantCode, tt.wantReason)
			if tt.wantCause != nil && !errors.Is(err, tt.wantCause) {
				t.Errorf("error %v does not wrap %v", err, tt.wantCause)
			}
			if got := h.gauge(t, "idekube_plugin_circuit_open") == 1; got != tt.opens {
				t.Errorf("breaker open = %v, want %v", got, tt.opens)
			}
		})
	}
}

// The caller canceling its own context is not the plugin's failure.
func TestCallerCancellationIsNeutral(t *testing.T) {
	h := newHarness(t, withOptions(func(o *plugin.InvokerOptions) { o.BreakerFailureThreshold = 1 }))
	client := h.client(t, time.Hour)
	h.fake.Block()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	_, err := client.Call(ctx, &fakev1.CallRequest{})
	if status.Code(err) != codes.DeadlineExceeded || plugin.Reason(err) != "" {
		t.Fatalf("error = %v (reason %q), want the caller's DEADLINE_EXCEEDED", err, plugin.Reason(err))
	}
	if h.calls(t, callMethod, "canceled") != 1 || h.gauge(t, "idekube_plugin_circuit_open") != 0 {
		t.Fatal("the caller's own deadline counted against the plugin")
	}
}

// Every call runs in its own span, so a builtin receives the caller's trace in its context.
func TestBuiltinReceivesTheCallersTrace(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	h := newHarness(t, withTracerProvider(provider))
	client := h.client(t, time.Second)

	ctx, parent := provider.Tracer("test").Start(context.Background(), "parent")
	if _, err := client.Describe(ctx, nil); err != nil {
		t.Fatal(err)
	}
	parent.End()

	received := h.fake.SpanContexts()
	if len(received) != 1 || received[0].TraceID() != parent.SpanContext().TraceID() {
		t.Fatalf("plugin received span contexts %v, want one in trace %s", received, parent.SpanContext().TraceID())
	}
	var call sdktrace.ReadOnlySpan
	for _, span := range recorder.Ended() {
		if span.Name() == "idekube.plugin.fake.v1.FakePlugin/Describe" {
			call = span
		}
	}
	if call == nil || call.Parent().SpanID() != parent.SpanContext().SpanID() || call.SpanContext().SpanID() != received[0].SpanID() {
		t.Fatalf("no call span between the caller's span and the plugin; spans: %v", recorder.Ended())
	}
	if got := h.calls(t, fakev1.FakePlugin_Describe_FullMethodName, "ok"); got != 1 {
		t.Fatalf("calls_total{outcome=ok} = %v, want 1", got)
	}
	if got := h.metric(t, "idekube_plugin_call_duration_seconds", map[string]string{"method": fakev1.FakePlugin_Describe_FullMethodName}); got != 1 {
		t.Fatalf("call_duration_seconds observations = %v, want 1", got)
	}
}

func TestStatMetricsCountEachAttempt(t *testing.T) {
	h := newHarness(t)
	client := h.client(t, time.Second)
	h.fake.FailStat(1, status.Error(codes.Unavailable, "flaky"))
	if err := stat(context.Background(), client); err != nil {
		t.Fatal(err)
	}
	if h.calls(t, statMethod, "error") != 1 || h.calls(t, statMethod, "ok") != 1 {
		t.Fatal("each attempt of a retried read is not counted")
	}
}
