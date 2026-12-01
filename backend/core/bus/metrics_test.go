package bus

import (
	"context"
	"errors"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
)

func TestBusMetricsRegistrationAndObservations(t *testing.T) {
	reg := prometheus.NewRegistry()
	if err := RegisterMetrics(reg); err != nil {
		t.Fatalf("RegisterMetrics: %v", err)
	}
	// Duplicate registration must be an idempotent no-op.
	if err := RegisterMetrics(reg); err != nil {
		t.Fatalf("duplicate RegisterMetrics: %v", err)
	}
	if err := RegisterMetrics(nil); err != nil {
		t.Fatalf("RegisterMetrics(nil): %v", err)
	}

	beforeOK := testutil.ToFloat64(publishTotal.WithLabelValues("ok"))
	beforeErr := testutil.ToFloat64(publishTotal.WithLabelValues("error"))
	beforeRecvOK := testutil.ToFloat64(receiveTotal.WithLabelValues("ok"))
	beforeRecvErr := testutil.ToFloat64(receiveTotal.WithLabelValues("error"))
	beforeStreamUnavail := testutil.ToFloat64(streamOpsTotal.WithLabelValues("add", "unavailable"))

	b := newBus(nil, "metrics-test")
	var calls int
	b.publish = func(_ context.Context, topic string) error {
		calls++
		if topic == "fail" {
			return errors.New("valkey timeout")
		}
		return nil
	}
	go b.runPublisher()

	b.PublishAfter("ok-topic")(context.Background())
	b.PublishAfter("fail")(context.Background())
	b.Close()

	b.Subscribe("h-ok", func(context.Context) error { return nil })
	b.Subscribe("h-err", func(context.Context) error { return errors.New("boom") })
	b.dispatch(context.Background(), "h-ok")
	b.dispatch(context.Background(), "h-err")

	_, _ = b.StreamAdd(context.Background(), "events", 10, map[string]string{"k": "v"})

	if got := testutil.ToFloat64(publishTotal.WithLabelValues("ok")) - beforeOK; got != 1 {
		t.Errorf("publish ok delta = %v, want 1", got)
	}
	if got := testutil.ToFloat64(publishTotal.WithLabelValues("error")) - beforeErr; got != 1 {
		t.Errorf("publish error delta = %v, want 1", got)
	}
	if got := testutil.ToFloat64(receiveTotal.WithLabelValues("ok")) - beforeRecvOK; got != 1 {
		t.Errorf("receive ok delta = %v, want 1", got)
	}
	if got := testutil.ToFloat64(receiveTotal.WithLabelValues("error")) - beforeRecvErr; got != 1 {
		t.Errorf("receive error delta = %v, want 1", got)
	}
	if got := testutil.ToFloat64(streamOpsTotal.WithLabelValues("add", "unavailable")) - beforeStreamUnavail; got != 1 {
		t.Errorf("stream add unavailable delta = %v, want 1", got)
	}
	if err := b.Ping(context.Background()); !errors.Is(err, ErrUnavailable) {
		t.Errorf("Ping(nil client) = %v, want ErrUnavailable", err)
	}
}
