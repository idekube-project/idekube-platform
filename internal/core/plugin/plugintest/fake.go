// Package plugintest holds a test-only fake extension point (fake.plugin.v1) and a controllable builtin for
// exercising the plugin framework.
package plugintest

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"sync"
	"time"

	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/emptypb"

	fakev1 "github.com/idekube-project/idekube-platform/internal/core/plugin/plugintest/gen/idekube/plugin/fake/v1"
)

const Name = "fake"

// ConfigSchema is the fake's configuration schema: endpoint is required and the x-idekube-secret properties must
// never reach New.
func ConfigSchema() []byte {
	return []byte(`{
  "type": "object",
  "properties": {
    "endpoint": {"type": "string", "minLength": 1},
    "password": {"type": "string", "pattern": "^[^ ]+$", "x-idekube-secret": true},
    "tls": {
      "type": "object",
      "properties": {
        "caFile": {"type": "string"},
        "keyPassphrase": {"$ref": "#/$defs/secret"}
      },
      "additionalProperties": false
    },
    "headers": {
      "type": "array",
      "items": {
        "type": "object",
        "properties": {
          "name": {"type": "string", "minLength": 1},
          "token": {"type": "string", "x-idekube-secret": true}
        },
        "required": ["name"]
      }
    }
  },
  "required": ["endpoint"],
  "additionalProperties": false,
  "$defs": {"secret": {"type": "string", "x-idekube-secret": true}}
}`)
}

// FakeServer is a builtin fake.plugin.v1 implementation whose behavior tests switch at run time.
type FakeServer struct {
	fakev1.UnimplementedFakePluginServer

	keepalive time.Duration

	mu            sync.Mutex
	config        json.RawMessage
	release       chan struct{}
	callErr       error
	statFailures  int
	statErr       error
	listBlocks    bool
	leadership    leadershipMode
	leadershipErr error
	invocations   map[string]int
	spanContexts  []trace.SpanContext
	changed       chan struct{}
}

type leadershipMode int

const (
	leadershipHold leadershipMode = iota
	leadershipSilent
	leadershipFail
	leadershipEnd
)

// NewFakeServer sends HELD every keepalive while it holds leadership.
func NewFakeServer(keepalive time.Duration) *FakeServer {
	return &FakeServer{keepalive: keepalive, invocations: map[string]int{}, changed: make(chan struct{})}
}

// New is the builtin constructor; it records the configuration it receives.
func (f *FakeServer) New(_ context.Context, config json.RawMessage) (fakev1.FakePluginServer, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.config = config
	return f, nil
}

func (f *FakeServer) Config() json.RawMessage {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.config
}

// Block makes Call and Ping block, ignoring their context, until Unblock.
func (f *FakeServer) Block() {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.release == nil {
		f.release = make(chan struct{})
	}
}

func (f *FakeServer) Unblock() {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.release != nil {
		close(f.release)
		f.release = nil
	}
}

func (f *FakeServer) FailCalls(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.callErr = err
}

// FailStat makes the next n Stat calls return err.
func (f *FakeServer) FailStat(n int, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.statFailures, f.statErr = n, err
}

// BlockList makes List block after sending its messages until its context ends.
func (f *FakeServer) BlockList() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.listBlocks = true
}

// StopKeepalives keeps every leadership stream open but silent.
func (f *FakeServer) StopKeepalives() {
	f.setLeadership(leadershipSilent, nil)
}

// FailLeadership ends every leadership stream with err.
func (f *FakeServer) FailLeadership(err error) {
	f.setLeadership(leadershipFail, err)
}

// EndLeadership ends every leadership stream without an error.
func (f *FakeServer) EndLeadership() {
	f.setLeadership(leadershipEnd, nil)
}

func (f *FakeServer) setLeadership(mode leadershipMode, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.leadership, f.leadershipErr = mode, err
	close(f.changed)
	f.changed = make(chan struct{})
}

func (f *FakeServer) Invocations(method string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.invocations[method]
}

// SpanContexts lists the span context each call received, in call order.
func (f *FakeServer) SpanContexts() []trace.SpanContext {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]trace.SpanContext(nil), f.spanContexts...)
}

// behavior is what a blocking or failing method does on this invocation.
type behavior struct {
	release chan struct{}
	err     error
}

func (f *FakeServer) enter(ctx context.Context, method string) behavior {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.invocations[method]++
	f.spanContexts = append(f.spanContexts, trace.SpanContextFromContext(ctx))
	return behavior{release: f.release, err: f.callErr}
}

func (f *FakeServer) Describe(ctx context.Context, _ *emptypb.Empty) (*fakev1.FakeDescriptor, error) {
	f.enter(ctx, "Describe")
	return &fakev1.FakeDescriptor{Name: Name}, nil
}

func (f *FakeServer) Call(ctx context.Context, req *fakev1.CallRequest) (*fakev1.CallResponse, error) {
	b := f.enter(ctx, "Call")
	if b.release != nil {
		<-b.release
	}
	if b.err != nil {
		return nil, b.err
	}
	return &fakev1.CallResponse{Payload: req.GetPayload()}, nil
}

func (f *FakeServer) Ping(ctx context.Context, _ *fakev1.PingRequest) (*fakev1.PingResponse, error) {
	if b := f.enter(ctx, "Ping"); b.release != nil {
		<-b.release
	}
	return &fakev1.PingResponse{}, nil
}

func (f *FakeServer) Stat(ctx context.Context, req *fakev1.StatRequest) (*fakev1.StatResponse, error) {
	f.enter(ctx, "Stat")
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.statFailures > 0 {
		f.statFailures--
		return nil, f.statErr
	}
	return &fakev1.StatResponse{Key: req.GetKey(), Size: int64(len(req.GetKey()))}, nil
}

func (f *FakeServer) List(req *fakev1.ListRequest, stream grpc.ServerStreamingServer[fakev1.ListResponse]) error {
	f.enter(stream.Context(), "List")
	for i := range req.GetCount() {
		if err := stream.Send(&fakev1.ListResponse{Index: i}); err != nil {
			return err
		}
	}
	f.mu.Lock()
	blocks := f.listBlocks
	f.mu.Unlock()
	if blocks {
		<-stream.Context().Done()
		return stream.Context().Err()
	}
	return nil
}

func (f *FakeServer) Upload(stream grpc.ClientStreamingServer[fakev1.UploadRequest, fakev1.UploadResponse]) error {
	f.enter(stream.Context(), "Upload")
	var size int64
	for {
		req, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			return stream.SendAndClose(&fakev1.UploadResponse{Size: size})
		}
		if err != nil {
			return err
		}
		size += int64(len(req.GetChunk()))
	}
}

func (f *FakeServer) Exchange(stream grpc.BidiStreamingServer[fakev1.ExchangeRequest, fakev1.ExchangeResponse]) error {
	f.enter(stream.Context(), "Exchange")
	for {
		req, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := stream.Send(&fakev1.ExchangeResponse{Text: req.GetText()}); err != nil {
			return err
		}
	}
}

// AcquireLeadership grants leadership at once and then follows the mode the test sets.
func (f *FakeServer) AcquireLeadership(_ *fakev1.AcquireLeadershipRequest, stream grpc.ServerStreamingServer[fakev1.LeadershipEvent]) error {
	ctx := stream.Context()
	f.enter(ctx, "AcquireLeadership")
	const term = 1
	if err := stream.Send(&fakev1.LeadershipEvent{Kind: fakev1.LeadershipEvent_ACQUIRED, Term: term}); err != nil {
		return err
	}
	ticker := time.NewTicker(f.keepalive)
	defer ticker.Stop()
	for {
		f.mu.Lock()
		mode, err, changed := f.leadership, f.leadershipErr, f.changed
		f.mu.Unlock()
		switch mode {
		case leadershipFail:
			return err
		case leadershipEnd:
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-changed:
		case <-ticker.C:
			if mode == leadershipSilent {
				continue
			}
			if err := stream.Send(&fakev1.LeadershipEvent{Kind: fakev1.LeadershipEvent_HELD, Term: term}); err != nil {
				return err
			}
		}
	}
}

// FollowLeadership forwards the kind of every event on a leadership stream and ends with LOST on any terminal
// error, including an idle timeout or the stream ending: a leader that cannot see its stream must stop acting.
func FollowLeadership(stream grpc.ServerStreamingClient[fakev1.LeadershipEvent], events chan<- fakev1.LeadershipEvent_Kind) error {
	defer close(events)
	for {
		event, err := stream.Recv()
		if err != nil {
			events <- fakev1.LeadershipEvent_LOST
			return err
		}
		events <- event.GetKind()
	}
}
