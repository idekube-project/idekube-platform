package plugin

import (
	"context"
	"errors"
	"io"
	"sync"
	"time"

	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// InvokeUnary runs one unary plugin call under inv's policy. The call runs on its own goroutine so that the deadline
// holds even for a builtin that ignores its context; idempotent reads are retried after retryable failures.
func InvokeUnary[Req, Res any](ctx context.Context, inv *Invoker, method MethodSpec, req *Req, opts []grpc.CallOption,
	call func(context.Context, *Req, ...grpc.CallOption) (*Res, error)) (*Res, error) {
	attempts := 1
	if method.IdempotentRead {
		attempts += inv.options.ReadRetries
	}
	for attempt := 1; ; attempt++ {
		res, err := invokeUnaryOnce(ctx, inv, method, req, opts, call)
		if err == nil || attempt >= attempts || ctx.Err() != nil || !retryable(err) {
			return res, err
		}
	}
}

func invokeUnaryOnce[Req, Res any](ctx context.Context, inv *Invoker, method MethodSpec, req *Req, opts []grpc.CallOption,
	call func(context.Context, *Req, ...grpc.CallOption) (*Res, error)) (*Res, error) {
	adm, err := inv.admit(method)
	if err != nil {
		return nil, err
	}
	start := time.Now()
	callCtx, cancel := context.WithTimeoutCause(ctx, inv.deadline(method), errCallDeadline)
	defer cancel()
	callCtx, span := inv.startSpan(callCtx, method)
	type reply struct {
		res *Res
		err error
	}
	done := make(chan reply, 1)
	go func() {
		res, err := call(callCtx, req, opts...)
		done <- reply{res: res, err: err}
	}()
	var r reply
	select {
	case r = <-done:
	case <-callCtx.Done():
		r.err = callCtx.Err()
	}
	result := inv.classify(callCtx, method, r.err)
	inv.record(method, adm, span, start, result)
	if result.err != nil {
		return nil, result.err
	}
	return r.res, nil
}

func retryable(err error) bool {
	if Reason(err) == ReasonCircuitOpen {
		return false
	}
	switch status.Code(err) {
	case codes.Unavailable, codes.DeadlineExceeded:
		return true
	}
	return false
}

func InvokeServerStream[Req, Res any](ctx context.Context, inv *Invoker, method MethodSpec, req *Req, opts []grpc.CallOption,
	open func(context.Context, *Req, ...grpc.CallOption) (grpc.ServerStreamingClient[Res], error)) (grpc.ServerStreamingClient[Res], error) {
	call, err := inv.startStream(ctx, method)
	if err != nil {
		return nil, err
	}
	stream, err := open(call.ctx, req, opts...)
	if err != nil {
		return nil, call.end(err)
	}
	call.watch()
	return &serverStream[Res]{ServerStreamingClient: stream, call: call}, nil
}

func InvokeClientStream[Req, Res any](ctx context.Context, inv *Invoker, method MethodSpec, opts []grpc.CallOption,
	open func(context.Context, ...grpc.CallOption) (grpc.ClientStreamingClient[Req, Res], error)) (grpc.ClientStreamingClient[Req, Res], error) {
	call, err := inv.startStream(ctx, method)
	if err != nil {
		return nil, err
	}
	stream, err := open(call.ctx, opts...)
	if err != nil {
		return nil, call.end(err)
	}
	call.watch()
	return &clientStream[Req, Res]{ClientStreamingClient: stream, call: call}, nil
}

func InvokeBidiStream[Req, Res any](ctx context.Context, inv *Invoker, method MethodSpec, opts []grpc.CallOption,
	open func(context.Context, ...grpc.CallOption) (grpc.BidiStreamingClient[Req, Res], error)) (grpc.BidiStreamingClient[Req, Res], error) {
	call, err := inv.startStream(ctx, method)
	if err != nil {
		return nil, err
	}
	stream, err := open(call.ctx, opts...)
	if err != nil {
		return nil, call.end(err)
	}
	call.watch()
	return &bidiStream[Req, Res]{BidiStreamingClient: stream, call: call}, nil
}

// streamCall is the policy state of one stream: a bounded stream runs under an overall deadline and the breaker; a
// long-lived stream runs under an idle timer that each received message resets.
type streamCall struct {
	inv         *Invoker
	method      MethodSpec
	adm         admission
	ctx         context.Context
	release     func()
	span        trace.Span
	start       time.Time
	idle        *time.Timer
	idleTimeout time.Duration

	once     sync.Once
	terminal error
}

func (inv *Invoker) startStream(ctx context.Context, method MethodSpec) (*streamCall, error) {
	call := &streamCall{inv: inv, method: method, start: time.Now()}
	if method.Class == MethodLongLivedStream {
		streamCtx, cancel := context.WithCancelCause(ctx)
		call.idleTimeout = inv.idleTimeout(method)
		call.idle = time.AfterFunc(call.idleTimeout, func() { cancel(errIdleTimeout) })
		call.release = func() { cancel(errStreamDone) }
		ctx = streamCtx
	} else {
		adm, err := inv.admit(method)
		if err != nil {
			return nil, err
		}
		call.adm = adm
		streamCtx, cancel := context.WithTimeoutCause(ctx, inv.deadline(method), errCallDeadline)
		call.release = cancel
		ctx = streamCtx
	}
	call.ctx, call.span = inv.startSpan(ctx, method)
	return call, nil
}

// watch finishes the stream's accounting when its context ends, even if the caller stops calling Recv.
func (c *streamCall) watch() {
	context.AfterFunc(c.ctx, func() { c.finish(c.ctx.Err()) })
}

func (c *streamCall) received() {
	if c.idle != nil {
		c.idle.Reset(c.idleTimeout)
	}
}

// end finishes the stream and returns the error every later receive sees: io.EOF after a bounded stream completes,
// nil after a client stream's response, and a status error otherwise.
func (c *streamCall) end(err error) error {
	c.finish(err)
	return c.terminal
}

// finish records the stream's single terminal result.
func (c *streamCall) finish(err error) {
	c.once.Do(func() {
		if c.idle != nil {
			c.idle.Stop()
		}
		result := c.classify(err)
		c.inv.record(c.method, c.adm, c.span, c.start, result)
		c.terminal = result.err
		if result.err == nil && errors.Is(err, io.EOF) {
			c.terminal = io.EOF
		}
		c.release()
	})
}

// classify treats the end of a long-lived stream as a failure the caller must see; the stream never ends on purpose.
func (c *streamCall) classify(err error) callResult {
	if errors.Is(err, io.EOF) && c.ctx.Err() == nil {
		if c.method.Class == MethodLongLivedStream {
			return callResult{outcomeError, verdictNeutral, newCallError(codes.Unavailable, ReasonUnavailable, err,
				"plugin %q (%s): %s ended", c.inv.plugin, c.inv.point, c.method.FullName)}
		}
		return callResult{outcome: outcomeOK, verdict: verdictSuccess}
	}
	return c.inv.classify(c.ctx, c.method, err)
}

type serverStream[Res any] struct {
	grpc.ServerStreamingClient[Res]
	call *streamCall
}

func (s *serverStream[Res]) Recv() (*Res, error) {
	msg, err := s.ServerStreamingClient.Recv()
	if err != nil {
		return nil, s.call.end(err)
	}
	s.call.received()
	return msg, nil
}

func (s *serverStream[Res]) RecvMsg(m any) error {
	if err := s.ServerStreamingClient.RecvMsg(m); err != nil {
		return s.call.end(err)
	}
	s.call.received()
	return nil
}

type clientStream[Req, Res any] struct {
	grpc.ClientStreamingClient[Req, Res]
	call *streamCall
}

func (s *clientStream[Req, Res]) CloseAndRecv() (*Res, error) {
	res, err := s.ClientStreamingClient.CloseAndRecv()
	if err := s.call.end(err); err != nil {
		return nil, err
	}
	return res, nil
}

func (s *clientStream[Req, Res]) RecvMsg(m any) error {
	return s.call.end(s.ClientStreamingClient.RecvMsg(m))
}

type bidiStream[Req, Res any] struct {
	grpc.BidiStreamingClient[Req, Res]
	call *streamCall
}

func (s *bidiStream[Req, Res]) Recv() (*Res, error) {
	msg, err := s.BidiStreamingClient.Recv()
	if err != nil {
		return nil, s.call.end(err)
	}
	s.call.received()
	return msg, nil
}

func (s *bidiStream[Req, Res]) RecvMsg(m any) error {
	if err := s.BidiStreamingClient.RecvMsg(m); err != nil {
		return s.call.end(err)
	}
	s.call.received()
	return nil
}
