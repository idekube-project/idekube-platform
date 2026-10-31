package plugin

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

// LocalServerStream runs a builtin's server-streaming handler on its own goroutine and hands each message to the
// caller through an unbuffered channel, so the handler's Send blocks until the caller receives (back-pressure).
func LocalServerStream[Req, Res any](ctx context.Context, req *Req, handler func(*Req, grpc.ServerStreamingServer[Res]) error) grpc.ServerStreamingClient[Res] {
	p := newPipe[Req, Res](ctx, serverStreaming)
	go p.run(func(server *localServer[Req, Res]) error { return handler(req, server) })
	return &localClient[Req, Res]{p: p}
}

func LocalClientStream[Req, Res any](ctx context.Context, handler func(grpc.ClientStreamingServer[Req, Res]) error) grpc.ClientStreamingClient[Req, Res] {
	p := newPipe[Req, Res](ctx, clientStreaming)
	go p.run(func(server *localServer[Req, Res]) error { return handler(server) })
	return &localClient[Req, Res]{p: p}
}

func LocalBidiStream[Req, Res any](ctx context.Context, handler func(grpc.BidiStreamingServer[Req, Res]) error) grpc.BidiStreamingClient[Req, Res] {
	p := newPipe[Req, Res](ctx, bidiStreaming)
	go p.run(func(server *localServer[Req, Res]) error { return handler(server) })
	return &localClient[Req, Res]{p: p}
}

type streamKind int

const (
	serverStreaming streamKind = iota + 1
	clientStreaming
	bidiStreaming
)

// pipe connects the caller (localClient) with a builtin handler (localServer) in one process.
type pipe[Req, Res any] struct {
	kind   streamKind
	ctx    context.Context
	cancel context.CancelFunc
	req    chan *Req
	res    chan *Res
	// sendClosed is closed by CloseSend; the handler's Recv then returns io.EOF.
	sendClosed    chan struct{}
	sendClosedSet atomic.Bool
	closeSendOnce sync.Once
	// done is closed after the handler returns; result and response are written before.
	done     chan struct{}
	result   error
	response *Res

	mu      sync.Mutex
	header  metadata.MD
	trailer metadata.MD
}

func newPipe[Req, Res any](ctx context.Context, kind streamKind) *pipe[Req, Res] {
	ctx, cancel := context.WithCancel(ctx)
	p := &pipe[Req, Res]{kind: kind, ctx: ctx, cancel: cancel, done: make(chan struct{})}
	if kind != clientStreaming {
		p.res = make(chan *Res)
	}
	if kind != serverStreaming {
		p.req = make(chan *Req)
		p.sendClosed = make(chan struct{})
	}
	return p
}

func (p *pipe[Req, Res]) run(handler func(*localServer[Req, Res]) error) {
	p.result = handler(&localServer[Req, Res]{p: p})
	close(p.done)
	p.cancel()
}

// finished reports the handler's result once it has returned. Checking it before the context lets a caller observe
// the result even though the handler's return also cancels the pipe's context.
func (p *pipe[Req, Res]) finished() (bool, error) {
	select {
	case <-p.done:
		if p.result != nil {
			return true, p.result
		}
		return true, io.EOF
	default:
		return false, nil
	}
}

func (p *pipe[Req, Res]) contextErr() error {
	return status.FromContextError(p.ctx.Err()).Err()
}

type localClient[Req, Res any] struct {
	p *pipe[Req, Res]
}

func (c *localClient[Req, Res]) Send(m *Req) error {
	p := c.p
	if p.kind == serverStreaming {
		return status.Error(codes.Internal, "plugin: Send on a server-streaming call")
	}
	if p.sendClosedSet.Load() {
		return status.Error(codes.Internal, "plugin: Send after CloseSend")
	}
	select {
	case p.req <- m:
		return nil
	case <-p.done:
		return io.EOF
	case <-p.ctx.Done():
		if done, _ := p.finished(); done {
			return io.EOF
		}
		return p.contextErr()
	}
}

func (c *localClient[Req, Res]) Recv() (*Res, error) {
	p := c.p
	if p.kind == clientStreaming {
		return nil, status.Error(codes.Internal, "plugin: Recv on a client-streaming call")
	}
	select {
	case m := <-p.res:
		return m, nil
	case <-p.done:
		_, err := p.finished()
		return nil, err
	case <-p.ctx.Done():
		if done, err := p.finished(); done {
			return nil, err
		}
		return nil, p.contextErr()
	}
}

func (c *localClient[Req, Res]) CloseAndRecv() (*Res, error) {
	if err := c.CloseSend(); err != nil {
		return nil, err
	}
	return c.response()
}

func (c *localClient[Req, Res]) response() (*Res, error) {
	p := c.p
	if p.kind != clientStreaming {
		return nil, status.Error(codes.Internal, "plugin: CloseAndRecv on a call that is not client-streaming")
	}
	select {
	case <-p.done:
	case <-p.ctx.Done():
		if done, _ := p.finished(); !done {
			return nil, p.contextErr()
		}
	}
	if p.result != nil {
		return nil, p.result
	}
	if p.response == nil {
		return nil, status.Error(codes.Internal, "plugin: client-streaming handler returned without SendAndClose")
	}
	return p.response, nil
}

func (c *localClient[Req, Res]) CloseSend() error {
	p := c.p
	if p.sendClosed == nil {
		return nil
	}
	p.closeSendOnce.Do(func() {
		p.sendClosedSet.Store(true)
		close(p.sendClosed)
	})
	return nil
}

func (c *localClient[Req, Res]) Header() (metadata.MD, error) {
	c.p.mu.Lock()
	defer c.p.mu.Unlock()
	return c.p.header.Copy(), nil
}

func (c *localClient[Req, Res]) Trailer() metadata.MD {
	c.p.mu.Lock()
	defer c.p.mu.Unlock()
	return c.p.trailer.Copy()
}

func (c *localClient[Req, Res]) Context() context.Context {
	return c.p.ctx
}

func (c *localClient[Req, Res]) SendMsg(m any) error {
	msg, ok := m.(*Req)
	if !ok {
		return status.Errorf(codes.Internal, "plugin: SendMsg got %T", m)
	}
	return c.Send(msg)
}

func (c *localClient[Req, Res]) RecvMsg(m any) error {
	receive := c.Recv
	if c.p.kind == clientStreaming {
		receive = c.response
	}
	msg, err := receive()
	if err != nil {
		return err
	}
	return copyMessage(m, msg)
}

type localServer[Req, Res any] struct {
	p *pipe[Req, Res]
}

func (s *localServer[Req, Res]) Send(m *Res) error {
	if s.p.kind == clientStreaming {
		return status.Error(codes.Internal, "plugin: Send on a client-streaming call; use SendAndClose")
	}
	select {
	case s.p.res <- m:
		return nil
	case <-s.p.ctx.Done():
		return s.p.contextErr()
	}
}

func (s *localServer[Req, Res]) Recv() (*Req, error) {
	p := s.p
	if p.kind == serverStreaming {
		return nil, status.Error(codes.Internal, "plugin: Recv on a server-streaming call")
	}
	select {
	case m := <-p.req:
		return m, nil
	case <-p.sendClosed:
		return nil, io.EOF
	case <-p.ctx.Done():
		return nil, p.contextErr()
	}
}

func (s *localServer[Req, Res]) SendAndClose(m *Res) error {
	s.p.response = m
	return nil
}

func (s *localServer[Req, Res]) SetHeader(md metadata.MD) error {
	s.p.mu.Lock()
	defer s.p.mu.Unlock()
	s.p.header = metadata.Join(s.p.header, md)
	return nil
}

func (s *localServer[Req, Res]) SendHeader(md metadata.MD) error {
	return s.SetHeader(md)
}

func (s *localServer[Req, Res]) SetTrailer(md metadata.MD) {
	s.p.mu.Lock()
	defer s.p.mu.Unlock()
	s.p.trailer = metadata.Join(s.p.trailer, md)
}

func (s *localServer[Req, Res]) Context() context.Context {
	return s.p.ctx
}

func (s *localServer[Req, Res]) SendMsg(m any) error {
	msg, ok := m.(*Res)
	if !ok {
		return status.Errorf(codes.Internal, "plugin: SendMsg got %T", m)
	}
	return s.Send(msg)
}

func (s *localServer[Req, Res]) RecvMsg(m any) error {
	msg, err := s.Recv()
	if err != nil {
		return err
	}
	return copyMessage(m, msg)
}

func copyMessage[M any](dst any, src *M) error {
	to, ok := dst.(proto.Message)
	from, isMessage := any(src).(proto.Message)
	if !ok || !isMessage {
		return errors.New("plugin: RecvMsg on a local stream needs proto messages")
	}
	if to.ProtoReflect().Descriptor() != from.ProtoReflect().Descriptor() {
		return fmt.Errorf("plugin: RecvMsg into %s, stream carries %s", to.ProtoReflect().Descriptor().FullName(), from.ProtoReflect().Descriptor().FullName())
	}
	proto.Reset(to)
	proto.Merge(to, from)
	return nil
}
