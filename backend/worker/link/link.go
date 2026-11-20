// Package link is the connection between an agent and the control plane: one
// protobuf Frame per WebSocket binary message, with requests and notices in
// both directions. Both ends use it alike; the agent is the one that dials.
package link

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"google.golang.org/protobuf/proto"

	"github.com/idekube-project/idekube-platform/backend/core/safe"
	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
)

const (
	// Protocol is raised on every change to the frames an older peer cannot ignore.
	Protocol = 2
	// MaxFrame bounds one message; a spec or an inventory is far smaller.
	MaxFrame    = 4 << 20
	pingEvery   = 20 * time.Second
	pingTimeout = 10 * time.Second
	// Requests served at once; beyond that, they are answered busy.
	inFlight = 64
)

// Handler answers a request with the body of its reply, or handles a notice
// and returns nil. Its context ends when the link does.
type Handler func(ctx context.Context, in *workerv1.Frame) (*workerv1.Frame, error)

// ErrUnsupported is what a peer answers a request it does not know with.
var ErrUnsupported = errors.New("unsupported")

// Unsupported is what a handler returns for a body it does not know, so
// that the peer fails at once instead of waiting for its deadline.
func Unsupported(in *workerv1.Frame) error {
	return fmt.Errorf("%w frame %T", ErrUnsupported, in.GetBody())
}

// RemoteError is an error the peer answered a request with. What it says
// is the peer's: it is logged, not shown.
type RemoteError struct {
	Code    workerv1.ErrorCode
	Message string
}

func (e RemoteError) Error() string { return e.Message }

// Permanent says whether asking again cannot help.
func (e RemoteError) Permanent() bool {
	return e.Code == workerv1.ErrorCode_ERROR_CODE_UNSUPPORTED || e.Code == workerv1.ErrorCode_ERROR_CODE_INVALID
}

func (e RemoteError) Public() (code, message string) {
	switch e.Code {
	case workerv1.ErrorCode_ERROR_CODE_UNSUPPORTED:
		return "worker_outdated", "the worker's agent is of a release that does not know this"
	case workerv1.ErrorCode_ERROR_CODE_TIMEOUT, workerv1.ErrorCode_ERROR_CODE_BUSY:
		return slow{}.Public()
	}
	return "worker_error", "the worker could not do it"
}

// Invalid marks the error of a request that cannot be served as it stands.
func Invalid(err error) error { return invalid{err} }

type invalid struct{ error }

func (i invalid) Unwrap() error { return i.error }

// codeOf tells the caller of a failed request what may pass.
func codeOf(err error) workerv1.ErrorCode {
	switch {
	case errors.Is(err, ErrUnsupported):
		return workerv1.ErrorCode_ERROR_CODE_UNSUPPORTED
	case errors.As(err, new(invalid)):
		return workerv1.ErrorCode_ERROR_CODE_INVALID
	case errors.Is(err, context.DeadlineExceeded):
		return workerv1.ErrorCode_ERROR_CODE_TIMEOUT
	}
	return workerv1.ErrorCode_ERROR_CODE_UNSPECIFIED
}

// ErrClosed is returned by calls on a link that has ended.
var ErrClosed error = closed{}

type closed struct{}

func (closed) Error() string { return "the link is closed" }
func (closed) Public() (code, message string) {
	return "worker_unreachable", "the link to the worker closed; it is tried again"
}

// slow is a call the peer did not answer in time while the link stayed up:
// the agent is busy or its cluster slow, which passes, not a fault here.
type slow struct{ cause error }

func (s slow) Error() string { return "the agent did not answer in time" }
func (s slow) Unwrap() error { return s.cause }
func (slow) Public() (code, message string) {
	return "worker_slow", "the worker did not answer in time; it is tried again"
}

// queue is a first-in first-out queue whose pushes never wait: a link's
// reading must not wait on its writing, nor on how fast notices are served.
type queue[T any] struct {
	mu    sync.Mutex
	items []T
	ready chan struct{}
}

func newQueue[T any]() *queue[T] { return &queue[T]{ready: make(chan struct{}, 1)} }

func (q *queue[T]) push(item T) {
	q.mu.Lock()
	q.items = append(q.items, item)
	q.mu.Unlock()
	select {
	case q.ready <- struct{}{}:
	default:
	}
}

// each hands every item to f, in order, until ctx ends.
func (q *queue[T]) each(ctx context.Context, f func(T)) {
	for {
		q.mu.Lock()
		items := q.items
		q.items = nil
		q.mu.Unlock()
		for _, item := range items {
			if ctx.Err() != nil {
				return
			}
			f(item)
		}
		select {
		case <-ctx.Done():
			return
		case <-q.ready:
		}
	}
}

type Conn struct {
	ws      *websocket.Conn
	handle  Handler
	observe Observer
	log     *slog.Logger
	ctx     context.Context
	cancel  context.CancelCauseFunc
	next    atomic.Uint64
	// Frames to write, by one writer, with the link's context: a caller that
	// gives up must not end the link.
	out *queue[*workerv1.Frame]
	// Notices, served one at a time in the order they came.
	notices *queue[*workerv1.Frame]
	// Requests served at once; one more is answered busy.
	slots chan struct{}
	mu    sync.Mutex
	// Requests waiting for their reply, by id.
	pending map[uint64]chan *workerv1.Frame
	// Requests being served, by id, for their callers to cancel.
	serving map[uint64]context.CancelFunc
	running sync.WaitGroup
}

// New wraps an open WebSocket. The link lives until ctx ends, the peer goes
// away or Close is called; call Run to serve it. observe may be nil.
func New(ctx context.Context, ws *websocket.Conn, handle Handler, observe Observer, log *slog.Logger) *Conn {
	ws.SetReadLimit(MaxFrame)
	ctx, cancel := context.WithCancelCause(ctx)
	if observe == nil {
		observe = func(string, string, time.Duration, error) {}
	}
	return &Conn{
		ws: ws, handle: handle, observe: observe, log: log, ctx: ctx, cancel: cancel,
		out: newQueue[*workerv1.Frame](), notices: newQueue[*workerv1.Frame](), slots: make(chan struct{}, inFlight),
		pending: map[uint64]chan *workerv1.Frame{}, serving: map[uint64]context.CancelFunc{},
	}
}

// Done is closed when the link has ended.
func (c *Conn) Done() <-chan struct{} { return c.ctx.Done() }

// Context ends with the link.
func (c *Conn) Context() context.Context { return c.ctx }

// Close ends the link, telling the peer why.
func (c *Conn) Close(code websocket.StatusCode, reason string) {
	c.cancel(ErrClosed)
	_ = c.ws.Close(code, reason)
}

// Run serves the link until it ends, then waits for what serves it to stop,
// and returns why it ended.
func (c *Conn) Run() error {
	defer c.running.Wait()
	defer c.fail()
	c.running.Go(c.ping)
	c.running.Go(func() { c.out.each(c.ctx, c.write) })
	c.running.Go(func() { c.notices.each(c.ctx, c.notice) })
	for {
		_, data, err := c.ws.Read(c.ctx)
		if err != nil {
			c.cancel(err)
			return context.Cause(c.ctx)
		}
		frame := &workerv1.Frame{}
		if err := proto.Unmarshal(data, frame); err != nil {
			c.Close(websocket.StatusUnsupportedData, "malformed frame")
			return err
		}
		switch {
		case frame.ReplyTo != 0:
			c.deliver(frame)
		case frame.Cancel != 0:
			c.mu.Lock()
			if stop, ok := c.serving[frame.Cancel]; ok {
				stop()
			}
			c.mu.Unlock()
		case frame.Id == 0:
			c.notices.push(frame)
		default:
			c.request(frame)
		}
	}
}

// request serves a request, or answers busy at once when as many are served
// as may be: reading never waits.
func (c *Conn) request(in *workerv1.Frame) {
	select {
	case c.slots <- struct{}{}:
	default:
		c.out.push(&workerv1.Frame{ReplyTo: in.Id, Error: "too many requests at once", ErrorCode: workerv1.ErrorCode_ERROR_CODE_BUSY})
		return
	}
	ctx, stop := context.WithCancel(c.ctx)
	if in.TimeoutMs > 0 {
		ctx, stop = context.WithTimeout(c.ctx, time.Duration(in.TimeoutMs)*time.Millisecond)
	}
	c.mu.Lock()
	c.serving[in.Id] = stop
	c.mu.Unlock()
	c.running.Go(func() {
		defer func() {
			c.mu.Lock()
			delete(c.serving, in.Id)
			c.mu.Unlock()
			stop()
			<-c.slots
		}()
		out, err := c.serve(ctx, in)
		reply := &workerv1.Frame{ReplyTo: in.Id}
		switch {
		case err != nil:
			reply.Error, reply.ErrorCode = err.Error(), codeOf(err)
		case out != nil:
			reply.Body = out.Body
		}
		c.out.push(reply)
	})
}

func (c *Conn) notice(in *workerv1.Frame) {
	if _, err := c.serve(c.ctx, in); err != nil && c.ctx.Err() == nil {
		c.log.Warn("handling a notice failed", "frame", fmt.Sprintf("%T", in.GetBody()), "error", err)
	}
}

func (c *Conn) serve(ctx context.Context, in *workerv1.Frame) (out *workerv1.Frame, err error) {
	started := time.Now()
	err = safe.Do("link", func() (err error) {
		out, err = c.handle(ctx, in)
		return err
	})
	c.observe("served", kind(in), time.Since(started), err)
	return out, err
}

func (c *Conn) deliver(reply *workerv1.Frame) {
	c.mu.Lock()
	waiting, ok := c.pending[reply.ReplyTo]
	delete(c.pending, reply.ReplyTo)
	c.mu.Unlock()
	if ok {
		waiting <- reply
	}
}

// fail releases every call still waiting once the link has ended.
func (c *Conn) fail() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for id, waiting := range c.pending {
		close(waiting)
		delete(c.pending, id)
	}
}

func (c *Conn) ping() {
	ticker := time.NewTicker(pingEvery)
	defer ticker.Stop()
	for {
		select {
		case <-c.ctx.Done():
			return
		case <-ticker.C:
			ctx, cancel := context.WithTimeout(c.ctx, pingTimeout)
			err := c.ws.Ping(ctx)
			cancel()
			if err != nil && c.ctx.Err() == nil {
				c.Close(websocket.StatusPolicyViolation, "no pong")
				return
			}
		}
	}
}

// write sends a frame; a link that cannot be written to has ended.
func (c *Conn) write(frame *workerv1.Frame) {
	data, err := proto.Marshal(frame)
	if err == nil {
		err = c.ws.Write(c.ctx, websocket.MessageBinary, data)
	}
	if err != nil && c.ctx.Err() == nil {
		c.cancel(err)
		_ = c.ws.Close(websocket.StatusInternalError, "writing failed")
	}
}

// Call sends a request and waits for its reply, until ctx or the link ends.
// The peer is told how long the caller waits, and when it gives up.
func (c *Conn) Call(ctx context.Context, request *workerv1.Frame) (reply *workerv1.Frame, err error) {
	started := time.Now()
	defer func() { c.observe("sent", kind(request), time.Since(started), err) }()
	id := c.next.Add(1)
	waiting := make(chan *workerv1.Frame, 1)
	c.mu.Lock()
	if c.ctx.Err() != nil {
		c.mu.Unlock()
		return nil, ErrClosed
	}
	c.pending[id] = waiting
	c.mu.Unlock()
	frame := &workerv1.Frame{Id: id, Body: request.Body}
	if deadline, ok := ctx.Deadline(); ok {
		frame.TimeoutMs = uint32(max(time.Until(deadline).Milliseconds(), 1))
	}
	c.out.push(frame)
	select {
	case reply, ok := <-waiting:
		if !ok {
			return nil, ErrClosed
		}
		if reply.Error != "" {
			return nil, RemoteError{Code: reply.ErrorCode, Message: reply.Error}
		}
		return reply, nil
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		c.out.push(&workerv1.Frame{Cancel: id})
		switch {
		case c.ctx.Err() != nil:
			return nil, ErrClosed
		case errors.Is(context.Cause(ctx), context.DeadlineExceeded):
			return nil, slow{cause: ctx.Err()}
		}
		return nil, ctx.Err()
	}
}

// Notify sends a notice, which is not answered; notices are served in the
// order they are sent.
func (c *Conn) Notify(notice *workerv1.Frame) error {
	if c.ctx.Err() != nil {
		return ErrClosed
	}
	c.out.push(&workerv1.Frame{Body: notice.Body})
	return nil
}
