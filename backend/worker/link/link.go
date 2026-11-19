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
	Protocol = 1
	// MaxFrame bounds one message; a spec or an inventory is far smaller.
	MaxFrame    = 4 << 20
	pingEvery   = 20 * time.Second
	pingTimeout = 10 * time.Second
	// Requests handled at once; beyond that, reading waits.
	inFlight = 64
)

// Handler answers a request with the body of its reply, or handles a notice
// and returns nil. Its context ends when the link does.
type Handler func(ctx context.Context, in *workerv1.Frame) (*workerv1.Frame, error)

// Unsupported is what a handler returns for a body it does not know, so
// that the peer fails at once instead of waiting for its deadline.
func Unsupported(in *workerv1.Frame) error {
	return fmt.Errorf("unsupported frame %T", in.GetBody())
}

// RemoteError is an error the peer answered a request with.
type RemoteError struct{ Message string }

func (e RemoteError) Error() string { return e.Message }

// ErrClosed is returned by calls on a link that has ended.
var ErrClosed = errors.New("the link is closed")

type Conn struct {
	ws      *websocket.Conn
	handle  Handler
	observe Observer
	log     *slog.Logger
	ctx     context.Context
	cancel  context.CancelCauseFunc
	next    atomic.Uint64
	mu      sync.Mutex
	pending map[uint64]chan *workerv1.Frame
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
		pending: map[uint64]chan *workerv1.Frame{},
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

// Run reads frames until the link ends and returns why it did.
func (c *Conn) Run() error {
	defer c.fail()
	go c.ping()
	limit := make(chan struct{}, inFlight)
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
		if frame.ReplyTo != 0 {
			c.deliver(frame)
			continue
		}
		select {
		case limit <- struct{}{}:
		case <-c.ctx.Done():
			return context.Cause(c.ctx)
		}
		go func() {
			defer func() { <-limit }()
			c.serve(frame)
		}()
	}
}

func (c *Conn) serve(in *workerv1.Frame) {
	started := time.Now()
	var out *workerv1.Frame
	err := safe.Do("link", func() (err error) {
		out, err = c.handle(c.ctx, in)
		return err
	})
	c.observe("served", kind(in), time.Since(started), err)
	if in.Id == 0 {
		if err != nil && c.ctx.Err() == nil {
			c.log.Warn("handling a notice failed", "frame", fmt.Sprintf("%T", in.GetBody()), "error", err)
		}
		return
	}
	reply := &workerv1.Frame{ReplyTo: in.Id}
	switch {
	case err != nil:
		reply.Error = err.Error()
	case out != nil:
		reply.Body = out.Body
	}
	if err := c.write(c.ctx, reply); err != nil && c.ctx.Err() == nil {
		c.log.Warn("replying failed", "error", err)
	}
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

func (c *Conn) write(ctx context.Context, frame *workerv1.Frame) error {
	data, err := proto.Marshal(frame)
	if err != nil {
		return err
	}
	return c.ws.Write(ctx, websocket.MessageBinary, data)
}

// Call sends a request and waits for its reply, until ctx or the link ends.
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
	forget := func() {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
	}
	if err := c.write(ctx, &workerv1.Frame{Id: id, Body: request.Body}); err != nil {
		forget()
		return nil, err
	}
	select {
	case reply, ok := <-waiting:
		if !ok {
			return nil, ErrClosed
		}
		if reply.Error != "" {
			return nil, RemoteError{Message: reply.Error}
		}
		return reply, nil
	case <-ctx.Done():
		forget()
		return nil, ctx.Err()
	}
}

// Notify sends a notice, which is not answered.
func (c *Conn) Notify(ctx context.Context, notice *workerv1.Frame) error {
	return c.write(ctx, &workerv1.Frame{Body: notice.Body})
}
