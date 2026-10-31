package plugin_test

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/idekube-project/idekube-platform/internal/core/plugin"
	"github.com/idekube-project/idekube-platform/internal/core/plugin/plugintest"
	fakev1 "github.com/idekube-project/idekube-platform/internal/core/plugin/plugintest/gen/idekube/plugin/fake/v1"
)

const (
	listMethod       = fakev1.FakePlugin_List_FullMethodName
	leadershipMethod = fakev1.FakePlugin_AcquireLeadership_FullMethodName
	// idleTimeout is the default multiple (3) of the declared keepalive interval.
	idleTimeout = 3 * keepalive
)

func TestBoundedStreamsBridgeBuiltinsWithoutSerialization(t *testing.T) {
	h := newHarness(t)
	client := h.client(t, time.Second)
	ctx := context.Background()

	list, err := client.List(ctx, &fakev1.ListRequest{Count: 3})
	if err != nil {
		t.Fatal(err)
	}
	for i := range int32(3) {
		msg, err := list.Recv()
		if err != nil || msg.GetIndex() != i {
			t.Fatalf("List message %d = %v, %v", i, msg, err)
		}
	}
	if _, err := list.Recv(); !errors.Is(err, io.EOF) {
		t.Fatalf("List end = %v, want io.EOF", err)
	}

	upload, err := client.Upload(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, chunk := range []string{"ab", "cde"} {
		if err := upload.Send(&fakev1.UploadRequest{Chunk: []byte(chunk)}); err != nil {
			t.Fatal(err)
		}
	}
	if res, err := upload.CloseAndRecv(); err != nil || res.GetSize() != 5 {
		t.Fatalf("Upload = %v, %v; want size 5", res, err)
	}

	exchange, err := client.Exchange(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"a", "b"} {
		if err := exchange.Send(&fakev1.ExchangeRequest{Text: text}); err != nil {
			t.Fatal(err)
		}
		if res, err := exchange.Recv(); err != nil || res.GetText() != text {
			t.Fatalf("Exchange echo = %v, %v; want %q", res, err, text)
		}
	}
	if err := exchange.CloseSend(); err != nil {
		t.Fatal(err)
	}
	if _, err := exchange.Recv(); !errors.Is(err, io.EOF) {
		t.Fatalf("Exchange end = %v, want io.EOF", err)
	}

	for _, method := range []string{listMethod, fakev1.FakePlugin_Upload_FullMethodName, fakev1.FakePlugin_Exchange_FullMethodName} {
		if got := h.calls(t, method, "ok"); got != 1 {
			t.Errorf("calls_total{method=%s,outcome=ok} = %v, want 1", method, got)
		}
	}
}

// A bounded stream runs under one overall deadline and its timeout counts as a failure.
func TestBoundedStreamDeadline(t *testing.T) {
	const timeout = 100 * time.Millisecond
	h := newHarness(t, withOptions(func(o *plugin.InvokerOptions) { o.BreakerFailureThreshold = 1 }))
	client := h.client(t, timeout)
	h.fake.BlockList()

	start := time.Now()
	list, err := client.List(context.Background(), &fakev1.ListRequest{Count: 2})
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := list.Recv(); err != nil {
			t.Fatal(err)
		}
	}
	_, err = list.Recv()
	requireStatus(t, err, codes.DeadlineExceeded, plugin.ReasonTimeout)
	if elapsed := time.Since(start); elapsed < timeout || elapsed > timeout+slack {
		t.Fatalf("stream ended after %s, want about %s", elapsed, timeout)
	}
	if _, again := list.Recv(); !errors.Is(again, err) && again.Error() != err.Error() {
		t.Fatalf("a second Recv = %v, want the same terminal error", again)
	}
	if h.calls(t, listMethod, "timeout") != 1 || h.gauge(t, "idekube_plugin_circuit_open") != 1 {
		t.Fatal("the stream timeout was not counted as a failure")
	}
}

// The deadline also finishes the accounting of a stream the caller stopped reading.
func TestAbandonedBoundedStreamIsAccountedAtItsDeadline(t *testing.T) {
	h := newHarness(t)
	client := h.client(t, 50*time.Millisecond)
	h.fake.BlockList()
	if _, err := client.List(context.Background(), &fakev1.ListRequest{}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the abandoned stream's timeout", func() bool { return h.calls(t, listMethod, "timeout") == 1 })
}

// AC-PLG-007: a long-lived stream outlives the overall timeout and holds for well over ten idle timeouts while
// keepalives flow; when they stop it ends after the idle timeout, and none of this touches the breaker.
func TestLongLivedStreamHoldsWhileKeepalivesFlowAndEndsWhenTheyStop(t *testing.T) {
	const overall = 20 * time.Millisecond
	h := newHarness(t, withOptions(func(o *plugin.InvokerOptions) { o.BreakerFailureThreshold = 1 }))
	client := h.client(t, overall)

	stream, err := client.AcquireLeadership(context.Background(), &fakev1.AcquireLeadershipRequest{HolderId: "agent-1"})
	if err != nil {
		t.Fatal(err)
	}
	events := make(chan fakev1.LeadershipEvent_Kind, 64)
	followed := make(chan error, 1)
	go func() { followed <- plugintest.FollowLeadership(stream, events) }()
	if kind := <-events; kind != fakev1.LeadershipEvent_ACQUIRED {
		t.Fatalf("first event = %s, want ACQUIRED", kind)
	}

	hold := 11 * idleTimeout
	held := 0
	timer := time.NewTimer(hold)
	defer timer.Stop()
holding:
	for {
		select {
		case kind := <-events:
			if kind != fakev1.LeadershipEvent_HELD {
				t.Fatalf("event %s after %d HELD events, want only HELD while keepalives flow", kind, held)
			}
			held++
		case <-timer.C:
			break holding
		}
	}
	if minimum := int(hold / keepalive / 2); held < minimum {
		t.Fatalf("received %d HELD events in %s, want at least %d", held, hold, minimum)
	}

	stopped := time.Now()
	h.fake.StopKeepalives()
	for kind := range events {
		if kind == fakev1.LeadershipEvent_LOST {
			break
		}
	}
	err = <-followed
	requireStatus(t, err, codes.DeadlineExceeded, plugin.ReasonTimeout)
	if elapsed := time.Since(stopped); elapsed > idleTimeout+keepalive+slack {
		t.Fatalf("stream ended %s after the keepalives stopped, want within the %s idle timeout", elapsed, idleTimeout)
	}
	if h.calls(t, leadershipMethod, "idle_timeout") != 1 {
		t.Fatal("the idle timeout was not counted")
	}
	if h.gauge(t, "idekube_plugin_circuit_open") != 0 {
		t.Fatal("a long-lived stream's idle timeout opened the breaker")
	}
}

// Long-lived streams neither count toward the breaker nor are blocked by it.
func TestLongLivedStreamsBypassTheBreaker(t *testing.T) {
	h := newHarness(t, withOptions(func(o *plugin.InvokerOptions) { o.BreakerFailureThreshold = 1 }))
	client := h.client(t, 30*time.Millisecond)
	h.fake.FailLeadership(status.Error(codes.Internal, "provider crashed"))
	for range 3 {
		stream, err := client.AcquireLeadership(context.Background(), &fakev1.AcquireLeadershipRequest{})
		if err != nil {
			t.Fatal(err)
		}
		for err == nil {
			_, err = stream.Recv()
		}
		if status.Code(err) != codes.Internal {
			t.Fatalf("terminal error = %v, want the plugin's INTERNAL", err)
		}
	}
	if h.gauge(t, "idekube_plugin_circuit_open") != 0 {
		t.Fatal("long-lived stream failures opened the breaker")
	}
	if h.calls(t, leadershipMethod, "error") != 3 {
		t.Fatal("long-lived stream failures were not counted")
	}

	h.fake.Block()
	_, err := client.Call(context.Background(), &fakev1.CallRequest{})
	requireStatus(t, err, codes.DeadlineExceeded, plugin.ReasonTimeout)
	h.fake.Unblock()
	if h.gauge(t, "idekube_plugin_circuit_open") != 1 {
		t.Fatal("the unary timeout did not open the breaker")
	}
	stream, err := client.AcquireLeadership(context.Background(), &fakev1.AcquireLeadershipRequest{})
	if err != nil {
		t.Fatalf("AcquireLeadership with an open breaker: %v", err)
	}
	if event, err := stream.Recv(); err != nil || event.GetKind() != fakev1.LeadershipEvent_ACQUIRED {
		t.Fatalf("Recv with an open breaker = %v, %v; want the stream to reach the plugin", event, err)
	}
}

// Leadership is fail-safe: whatever ends the stream, the follower reports LOST.
func TestAnyTerminalErrorOfALeadershipStreamIsLost(t *testing.T) {
	tests := []struct {
		name     string
		end      func(*harness, context.CancelFunc)
		wantCode codes.Code
	}{
		{"plugin error", func(h *harness, _ context.CancelFunc) { h.fake.FailLeadership(status.Error(codes.Internal, "crash")) }, codes.Internal},
		{"plain error", func(h *harness, _ context.CancelFunc) { h.fake.FailLeadership(errors.New("crash")) }, codes.Unavailable},
		{"stream ended", func(h *harness, _ context.CancelFunc) { h.fake.EndLeadership() }, codes.Unavailable},
		{"keepalives stopped", func(h *harness, _ context.CancelFunc) { h.fake.StopKeepalives() }, codes.DeadlineExceeded},
		{"caller canceled", func(_ *harness, cancel context.CancelFunc) { cancel() }, codes.Canceled},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t)
			client := h.client(t, time.Second)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			stream, err := client.AcquireLeadership(ctx, &fakev1.AcquireLeadershipRequest{})
			if err != nil {
				t.Fatal(err)
			}
			events := make(chan fakev1.LeadershipEvent_Kind, 64)
			followed := make(chan error, 1)
			go func() { followed <- plugintest.FollowLeadership(stream, events) }()
			if kind := <-events; kind != fakev1.LeadershipEvent_ACQUIRED {
				t.Fatalf("first event = %s, want ACQUIRED", kind)
			}
			tt.end(h, cancel)
			last := fakev1.LeadershipEvent_KIND_UNSPECIFIED
			for kind := range events {
				last = kind
			}
			if last != fakev1.LeadershipEvent_LOST {
				t.Fatalf("last event = %s, want LOST", last)
			}
			if err := <-followed; status.Code(err) != tt.wantCode {
				t.Fatalf("terminal error = %v, want code %s", err, tt.wantCode)
			}
		})
	}
}

// RecvMsg on a decorated stream finishes the stream's accounting just like Recv and CloseAndRecv.
func TestDecoratedStreamsAccountRecvMsg(t *testing.T) {
	h := newHarness(t)
	client := h.client(t, time.Second)
	ctx := context.Background()

	list, err := client.List(ctx, &fakev1.ListRequest{Count: 1})
	if err != nil {
		t.Fatal(err)
	}
	var item fakev1.ListResponse
	if err := list.RecvMsg(&item); err != nil {
		t.Fatal(err)
	}
	if err := list.RecvMsg(&item); !errors.Is(err, io.EOF) {
		t.Fatalf("RecvMsg at the end = %v, want io.EOF", err)
	}

	upload, err := client.Upload(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := upload.Send(&fakev1.UploadRequest{Chunk: []byte("xyz")}); err != nil {
		t.Fatal(err)
	}
	if err := upload.CloseSend(); err != nil {
		t.Fatal(err)
	}
	var uploaded fakev1.UploadResponse
	if err := upload.RecvMsg(&uploaded); err != nil || uploaded.GetSize() != 3 {
		t.Fatalf("RecvMsg = %v, %v; want size 3", &uploaded, err)
	}

	exchange, err := client.Exchange(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := exchange.CloseSend(); err != nil {
		t.Fatal(err)
	}
	var echoed fakev1.ExchangeResponse
	if err := exchange.RecvMsg(&echoed); !errors.Is(err, io.EOF) {
		t.Fatalf("RecvMsg at the end = %v, want io.EOF", err)
	}

	for _, method := range []string{listMethod, fakev1.FakePlugin_Upload_FullMethodName, fakev1.FakePlugin_Exchange_FullMethodName} {
		if got := h.calls(t, method, "ok"); got != 1 {
			t.Errorf("calls_total{method=%s,outcome=ok} = %v, want 1", method, got)
		}
	}
}
