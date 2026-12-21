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
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	otelcodes "go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"

	"github.com/idekube-project/idekube-platform/backend/core/safe"
	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
)

const (
	// Protocol is raised when the link itself changes past what an older
	// peer can ignore: how frames are framed, answered or ordered. What an
	// agent is asked to do is not the protocol: a request or a field it does
	// not know it refuses, and what needs something of it is a feature it
	// lists (worker.Feature), each with a version of its own. A control plane
	// speaks every protocol from Oldest on: it is upgraded before its
	// agents, which may lag a release behind and are upgraded after it,
	// never the other way round.
	Protocol = 4
	// Oldest is the earliest protocol a control plane of this release still
	// speaks: that of the previous release, once there was one.
	Oldest = 3
	// MaxFrame bounds one message; a spec or an inventory is far smaller.
	MaxFrame         = 4 << 20
	HandshakeTimeout = 30 * time.Second
	pingEvery        = 20 * time.Second
	pingTimeout      = 10 * time.Second
	// Requests served at once; beyond that, they are answered busy.
	inFlight = 256
	// Slow background notices (e.g. Usage, MeterReport) dispatched off the serial notice lane.
	bgNoticeSlots = 4
)

// Handler answers a request with the body of its reply, or handles a notice
// and returns nil. Its context ends when the link does.
type Handler func(ctx context.Context, in *workerv1.Frame) (*workerv1.Frame, error)

// ErrMaintenance is what an agent answers a command with while the worker
// is in maintenance; it is asked again once the worker is resumed.
var ErrMaintenance = errors.New("the worker is in maintenance")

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

// Is treats a peer's ERROR_CODE_BUSY reply as ErrBusy so callers such as the
// reconciler apply transient busy backoff uniformly for local and remote busy.
func (e RemoteError) Is(target error) bool {
	return e.Code == workerv1.ErrorCode_ERROR_CODE_BUSY && target == ErrBusy
}

// Permanent says whether asking again cannot help.
func (e RemoteError) Permanent() bool {
	return e.Code == workerv1.ErrorCode_ERROR_CODE_UNSUPPORTED || e.Code == workerv1.ErrorCode_ERROR_CODE_INVALID ||
		e.Code == workerv1.ErrorCode_ERROR_CODE_TOO_LARGE
}

func (e RemoteError) Public() (code, message string) {
	switch e.Code {
	case workerv1.ErrorCode_ERROR_CODE_UNSUPPORTED:
		return "worker_outdated", "this compute environment needs an update to support this feature; contact an administrator"
	case workerv1.ErrorCode_ERROR_CODE_TIMEOUT, workerv1.ErrorCode_ERROR_CODE_BUSY:
		return slow{}.Public()
	case workerv1.ErrorCode_ERROR_CODE_MAINTENANCE:
		return "worker_maintenance", "the compute environment is undergoing maintenance; it will be retried automatically once resumed"
	case workerv1.ErrorCode_ERROR_CODE_TOO_LARGE:
		return "worker_message_too_large", "this configuration is too large to apply; contact an administrator"
	}
	return "worker_error", "the operation could not be completed; it will be retried automatically"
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
	case errors.Is(err, ErrBusy):
		return workerv1.ErrorCode_ERROR_CODE_BUSY
	case errors.Is(err, ErrMaintenance):
		return workerv1.ErrorCode_ERROR_CODE_MAINTENANCE
	}
	return workerv1.ErrorCode_ERROR_CODE_UNSPECIFIED
}

// ErrClosed is returned by calls on a link that has ended.
var ErrClosed error = closed{}

type closed struct{}

func (closed) Error() string { return "the link is closed" }
func (closed) Public() (code, message string) {
	return "worker_unreachable", "the compute service is temporarily unreachable; it will be retried automatically"
}

// slow is a call the peer did not answer in time while the link stayed up:
// the agent is busy or its cluster slow, which passes, not a fault here.
type slow struct{ cause error }

func (s slow) Error() string { return "the agent did not answer in time" }
func (s slow) Unwrap() error { return s.cause }
func (slow) Public() (code, message string) {
	return "worker_slow", "the system is responding slowly; it will be retried automatically"
}

// connState is the explicit lifecycle state of a Conn.
type connState int32

const (
	connInit connState = iota
	connHandshaking
	connOpen
	connClosing
	connClosed
)

// frameKind classifies a wire frame from its header fields (Id, ReplyTo, Cancel).
type frameKind uint8

const (
	frameNotice frameKind = iota
	frameRequest
	frameReply
	frameCancel
)

func classifyHeader(id, replyTo, cancel uint64) frameKind {
	switch {
	case replyTo != 0:
		return frameReply
	case cancel != 0:
		return frameCancel
	case id != 0:
		return frameRequest
	default:
		return frameNotice
	}
}

func classifyFrame(frame *workerv1.Frame) frameKind {
	return classifyHeader(frame.GetId(), frame.GetReplyTo(), frame.GetCancel())
}

type Conn struct {
	ws       *websocket.Conn
	handle   Handler
	observe  Observer
	queueObs QueueObserver
	log      *slog.Logger
	ctx      context.Context
	cancel   context.CancelCauseFunc
	state    atomic.Int32
	next     atomic.Uint64
	// Frames to write, by one writer, with the link's context: a caller that
	// gives up must not end the link.
	out *fifo
	// Notices, served one at a time in the order they came.
	notices *fifo
	// Slow background notices (e.g. Usage, MeterReport) dispatched off the serial
	// notice lane with bounded concurrency so DB writes never stall Changed or Health.
	bgNotices *fifo
	bgSlots   chan struct{}
	// Requests served at once; one more is answered busy.
	slots chan struct{}
	mu    sync.Mutex
	// Requests waiting for their reply, by id.
	pending map[uint64]chan *workerv1.Frame
	// Requests being served, by id, for their callers to cancel.
	serving          map[uint64]context.CancelFunc
	handshakeTimeout time.Duration
	handshakeDone    chan struct{}
	handshakeOnce    sync.Once
	running          sync.WaitGroup
}

// New wraps an open WebSocket. The link lives until ctx ends, the peer goes
// away or Close is called; call Run to serve it. observe may be nil.
func New(ctx context.Context, ws *websocket.Conn, handle Handler, observe Observer, log *slog.Logger) *Conn {
	ws.SetReadLimit(MaxFrame)
	ctx, cancel := context.WithCancelCause(ctx)
	if observe == nil {
		observe = unobserved{}
	}
	queueObs, ok := observe.(QueueObserver)
	if !ok {
		queueObs = unobserved{}
	}
	c := &Conn{
		ws: ws, handle: handle, observe: observe, queueObs: queueObs, log: log, ctx: ctx, cancel: cancel,
		bgSlots: make(chan struct{}, bgNoticeSlots), slots: make(chan struct{}, inFlight),
		pending: map[uint64]chan *workerv1.Frame{}, serving: map[uint64]context.CancelFunc{},
	}
	c.out = newObservedFIFO(MaxQueued, func(urgent bool, delta int) {
		if urgent {
			c.queueObs.QueueDepth("out_urgent", delta)
			return
		}
		c.queueObs.QueueDepth("out", delta)
	})
	c.notices = newObservedFIFO(MaxQueued, func(_ bool, delta int) {
		c.queueObs.QueueDepth("notices", delta)
	})
	c.bgNotices = newObservedFIFO(MaxQueued, func(_ bool, delta int) {
		c.queueObs.QueueDepth("bg_notices", delta)
	})
	return c
}

// Done is closed when the link has ended.
func (c *Conn) Done() <-chan struct{} { return c.ctx.Done() }

// Context ends with the link.
func (c *Conn) Context() context.Context { return c.ctx }

// Close ends the link, telling the peer why.
func (c *Conn) Close(code websocket.StatusCode, reason string) {
	c.beginClose(ErrClosed, code, reason, false)
}

// RequireHandshake closes the link if HandshakeDone is not called within d of
// Run starting. Must be called before Run.
func (c *Conn) RequireHandshake(d time.Duration) {
	if connState(c.state.Load()) != connInit {
		return
	}
	c.handshakeTimeout = d
	c.handshakeDone = make(chan struct{})
}

// HandshakeDone marks the initial handshake complete, disarming RequireHandshake.
func (c *Conn) HandshakeDone() {
	c.state.CompareAndSwap(int32(connHandshaking), int32(connOpen))
	if c.handshakeDone != nil {
		c.handshakeOnce.Do(func() { close(c.handshakeDone) })
	}
}

// closeNow tears down the underlying WebSocket immediately without waiting for
// a peer close handshake, used when a peer stalls or violates handshake/queue limits.
func (c *Conn) closeNow() {
	c.beginClose(ErrClosed, 0, "", true)
}

// beginClose transitions the connection into connClosing at most once. If Run
// was never started (connInit), it immediately completes teardown.
func (c *Conn) beginClose(cause error, code websocket.StatusCode, reason string, immediate bool) {
	for {
		cur := connState(c.state.Load())
		if cur == connClosing || cur == connClosed {
			return
		}
		if c.state.CompareAndSwap(int32(cur), int32(connClosing)) {
			c.cancel(cause)
			if immediate {
				_ = c.ws.CloseNow()
			} else {
				_ = c.ws.Close(code, reason)
			}
			if cur == connInit {
				c.finishClose()
			}
			return
		}
	}
}

func (c *Conn) finishClose() {
	c.fail()
	c.out.close()
	c.notices.close()
	c.bgNotices.close()
	c.state.Store(int32(connClosed))
}

// pushUrgent queues a reply or cancel frame, closing the link immediately if
// the peer is not draining replies fast enough to stay within the urgent queue cap.
func (c *Conn) pushUrgent(frame *workerv1.Frame) {
	if err := c.out.push(frame, true); err != nil && !errors.Is(err, ErrClosed) {
		c.queueObs.Drop("out_urgent", "full")
		c.closeNow()
	}
}

// Run serves the link until it ends, then waits for what serves it to stop,
// and returns why it ended.
func (c *Conn) Run() error {
	startState := connOpen
	if c.handshakeTimeout > 0 && c.handshakeDone != nil {
		startState = connHandshaking
	}
	if !c.state.CompareAndSwap(int32(connInit), int32(startState)) {
		return context.Cause(c.ctx)
	}
	defer func() {
		c.running.Wait()
		c.finishClose()
	}()
	defer c.fail()
	if startState == connHandshaking {
		c.running.Go(func() {
			timer := time.NewTimer(c.handshakeTimeout)
			defer timer.Stop()
			select {
			case <-c.handshakeDone:
			case <-c.ctx.Done():
			case <-timer.C:
				c.closeNow()
			}
		})
	}
	c.running.Go(c.ping)
	c.running.Go(func() { c.out.each(c.ctx, c.write) })
	c.running.Go(func() { c.notices.each(c.ctx, c.notice) })
	c.running.Go(c.serveBackgroundNotices)
	for {
		_, data, err := c.ws.Read(c.ctx)
		if err != nil {
			c.cancel(err)
			c.state.Store(int32(connClosing))
			return context.Cause(c.ctx)
		}
		frame := &workerv1.Frame{}
		if err := proto.Unmarshal(data, frame); err != nil {
			c.observe.Frame("read", "malformed", len(data))
			c.malformed(data, err)
			continue
		}
		c.observe.Frame("read", kind(frame), len(data))
		switch classifyFrame(frame) {
		case frameReply:
			c.deliver(frame)
		case frameCancel:
			c.mu.Lock()
			if stop, ok := c.serving[frame.Cancel]; ok {
				stop()
			}
			c.mu.Unlock()
		case frameNotice:
			target, qName := c.notices, "notices"
			if isBackgroundNotice(frame) {
				target, qName = c.bgNotices, "bg_notices"
			}
			if err := target.push(frame, false); err != nil {
				c.queueObs.Drop(qName, "full")
				c.Close(websocket.StatusPolicyViolation, "notices arrive faster than they are served")
				return err
			}
		case frameRequest:
			c.request(frame)
		}
	}
}

func isBackgroundNotice(frame *workerv1.Frame) bool {
	switch frame.Body.(type) {
	case *workerv1.Frame_Usage, *workerv1.Frame_MeterReport:
		return true
	default:
		return false
	}
}

func isLastBackgroundNotice(frame *workerv1.Frame) bool {
	if u := frame.GetUsage(); u != nil && u.Last {
		return true
	}
	if m := frame.GetMeterReport(); m != nil && m.Last {
		return true
	}
	return false
}

func (c *Conn) serveBackgroundNotices() {
	var inFlightWG sync.WaitGroup
	defer inFlightWG.Wait()
	c.bgNotices.each(c.ctx, func(in *workerv1.Frame) {
		if isLastBackgroundNotice(in) {
			// Ensure earlier pages of the same usage or meter sample finish
			// before the final page triggers completion/pruning logic.
			inFlightWG.Wait()
			select {
			case c.bgSlots <- struct{}{}:
			case <-c.ctx.Done():
				return
			}
			defer func() { <-c.bgSlots }()
			c.notice(in)
			return
		}
		select {
		case c.bgSlots <- struct{}{}:
		case <-c.ctx.Done():
			return
		}
		inFlightWG.Go(func() {
			defer func() { <-c.bgSlots }()
			c.notice(in)
		})
	})
}

// request serves a request, or answers busy at once when as many are served
// as may be: reading never waits.
func (c *Conn) request(in *workerv1.Frame) {
	select {
	case c.slots <- struct{}{}:
	default:
		c.queueObs.Drop("requests", "busy")
		c.pushUrgent(&workerv1.Frame{ReplyTo: in.Id, Error: "too many requests at once", ErrorCode: workerv1.ErrorCode_ERROR_CODE_BUSY})
		return
	}
	var ctx context.Context
	var stop context.CancelFunc
	if in.TimeoutMs > 0 {
		ctx, stop = context.WithTimeout(c.ctx, time.Duration(in.TimeoutMs)*time.Millisecond)
	} else {
		ctx, stop = context.WithCancel(c.ctx)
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
		c.pushUrgent(reply)
	})
}

func (c *Conn) notice(in *workerv1.Frame) {
	if _, err := c.serve(c.ctx, in); err != nil && c.ctx.Err() == nil {
		c.log.Warn("handling a notice failed", "frame", fmt.Sprintf("%T", in.GetBody()), "error", err)
	}
}

func (c *Conn) serve(ctx context.Context, in *workerv1.Frame) (out *workerv1.Frame, err error) {
	started := time.Now()
	k := kind(in)
	if in.Traceparent != "" {
		ctx = extractTraceparent(ctx, in.Traceparent)
	}
	ctx, span := otel.Tracer("idekube").Start(ctx, "link.serve."+k,
		trace.WithSpanKind(trace.SpanKindServer),
		trace.WithAttributes(attribute.String("link.kind", k)),
	)
	defer func() {
		if err != nil {
			span.RecordError(err)
			span.SetStatus(otelcodes.Error, err.Error())
		}
		span.End()
	}()
	err = safe.Do("link", func() (err error) {
		out, err = c.handle(ctx, in)
		return err
	})
	c.observe.Request("served", k, time.Since(started), err)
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

// malformed answers a frame that cannot be read: the request it was fails,
// or the call it answered does, and the link goes on.
func (c *Conn) malformed(data []byte, err error) {
	id, replyTo := header(data)
	c.log.Warn("a malformed frame was refused", "id", id, "reply_to", replyTo, "error", err)
	refusal := "malformed frame: " + err.Error()
	switch classifyHeader(id, replyTo, 0) {
	case frameReply:
		c.deliver(&workerv1.Frame{ReplyTo: replyTo, Error: refusal, ErrorCode: workerv1.ErrorCode_ERROR_CODE_INVALID})
	case frameRequest:
		c.pushUrgent(&workerv1.Frame{ReplyTo: id, Error: refusal, ErrorCode: workerv1.ErrorCode_ERROR_CODE_INVALID})
	}
}

// header reads the id and reply_to of a frame whose body cannot be read.
func header(data []byte) (id, replyTo uint64) {
	for len(data) > 0 {
		number, typ, n := protowire.ConsumeTag(data)
		if n < 0 {
			return id, replyTo
		}
		data = data[n:]
		if typ == protowire.VarintType && (number == 1 || number == 2) {
			value, m := protowire.ConsumeVarint(data)
			if m < 0 {
				return id, replyTo
			}
			if number == 1 {
				id = value
			} else {
				replyTo = value
			}
		}
		if n = protowire.ConsumeFieldValue(number, typ, data); n < 0 {
			return id, replyTo
		}
		data = data[n:]
	}
	return id, replyTo
}

// Compression is how both ends of a link compress what it carries, should
// both support it: snapshots and inventories repeat ids and labels a lot.
// Each frame of 512 bytes or more is compressed on its own, which keeps
// what a link that is mostly idle holds small on a control plane that
// holds many.
const Compression = websocket.CompressionNoContextTakeover

// write sends a frame; a link that cannot be written to has ended. A frame
// larger than the peer reads is not sent: what it was fails instead.
func (c *Conn) write(frame *workerv1.Frame) {
	if frame.Id != 0 {
		c.mu.Lock()
		_, waiting := c.pending[frame.Id]
		c.mu.Unlock()
		if !waiting {
			return // its caller gave up before it was sent
		}
	}
	data, err := proto.Marshal(frame)
	if err == nil && len(data) > MaxFrame {
		c.oversized(frame, len(data))
		return
	}
	if err == nil {
		c.observe.Frame("written", kind(frame), len(data))
		err = c.ws.Write(c.ctx, websocket.MessageBinary, data)
	}
	if err != nil && c.ctx.Err() == nil {
		c.beginClose(err, websocket.StatusInternalError, "writing failed", false)
	}
}

// oversized fails what a frame too large to send was: a reply becomes an
// error reply, a request fails its call, a notice is dropped.
func (c *Conn) oversized(frame *workerv1.Frame, size int) {
	c.queueObs.Drop("out", "oversized")
	refusal := fmt.Sprintf("a frame of %d bytes is larger than the %d a link carries", size, MaxFrame)
	c.log.Warn("an oversized frame was not sent", "frame", fmt.Sprintf("%T", frame.GetBody()), "bytes", size)
	switch classifyFrame(frame) {
	case frameReply:
		c.write(&workerv1.Frame{ReplyTo: frame.ReplyTo, Error: refusal, ErrorCode: workerv1.ErrorCode_ERROR_CODE_TOO_LARGE})
	case frameRequest:
		c.deliver(&workerv1.Frame{ReplyTo: frame.Id, Error: refusal, ErrorCode: workerv1.ErrorCode_ERROR_CODE_TOO_LARGE})
	}
}

// Call sends a request and waits for its reply, until ctx or the link ends.
// The peer is told how long the caller waits, and when it gives up.
func (c *Conn) Call(ctx context.Context, request *workerv1.Frame) (reply *workerv1.Frame, err error) {
	started := time.Now()
	k := kind(request)
	ctx, span := otel.Tracer("idekube").Start(ctx, "link.call."+k,
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(attribute.String("link.kind", k)),
	)
	defer func() {
		if err != nil {
			span.RecordError(err)
			span.SetStatus(otelcodes.Error, err.Error())
		}
		span.End()
		c.observe.Request("sent", k, time.Since(started), err)
	}()
	id := c.next.Add(1)
	waiting := make(chan *workerv1.Frame, 1)
	c.mu.Lock()
	if c.ctx.Err() != nil {
		c.mu.Unlock()
		return nil, ErrClosed
	}
	c.pending[id] = waiting
	c.mu.Unlock()
	tp := request.Traceparent
	if tp == "" {
		tp = injectTraceparent(ctx)
	}
	frame := &workerv1.Frame{Id: id, Body: request.Body, Traceparent: tp}
	if deadline, ok := ctx.Deadline(); ok {
		frame.TimeoutMs = uint32(max(time.Until(deadline).Milliseconds(), 1))
	}
	if err := c.out.push(frame, false); err != nil {
		if !errors.Is(err, ErrClosed) {
			c.queueObs.Drop("out", "full")
		}
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return nil, err
	}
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
		c.pushUrgent(&workerv1.Frame{Cancel: id})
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
	err := c.out.push(&workerv1.Frame{Body: notice.Body, Traceparent: notice.Traceparent}, false)
	if err != nil && !errors.Is(err, ErrClosed) {
		c.queueObs.Drop("out", "full")
	}
	return err
}

// NotifyContext sends a notice carrying W3C traceparent from ctx when the
// notice does not already specify one.
func (c *Conn) NotifyContext(ctx context.Context, notice *workerv1.Frame) error {
	if c.ctx.Err() != nil {
		return ErrClosed
	}
	tp := notice.Traceparent
	if tp == "" {
		tp = injectTraceparent(ctx)
	}
	err := c.out.push(&workerv1.Frame{Body: notice.Body, Traceparent: tp}, false)
	if err != nil && !errors.Is(err, ErrClosed) {
		c.queueObs.Drop("out", "full")
	}
	return err
}

func injectTraceparent(ctx context.Context) string {
	if !trace.SpanContextFromContext(ctx).IsValid() {
		return ""
	}
	carrier := propagation.MapCarrier{}
	otel.GetTextMapPropagator().Inject(ctx, carrier)
	if tp := carrier.Get("traceparent"); tp != "" {
		return tp
	}
	propagation.TraceContext{}.Inject(ctx, carrier)
	return carrier.Get("traceparent")
}

func extractTraceparent(ctx context.Context, tp string) context.Context {
	carrier := propagation.MapCarrier{"traceparent": tp}
	extracted := otel.GetTextMapPropagator().Extract(ctx, carrier)
	if trace.SpanContextFromContext(extracted).IsValid() {
		return extracted
	}
	return propagation.TraceContext{}.Extract(ctx, carrier)
}
