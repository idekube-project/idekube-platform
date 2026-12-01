package link

import (
	"context"
	"maps"
	"slices"
	"sync"

	"google.golang.org/protobuf/proto"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
)

// MaxQueued bounds the bytes of requests and notices waiting to be written,
// and of notices waiting to be served: a peer that does not keep up makes
// calls fail busy instead of growing memory.
const MaxQueued = 16 << 20

// ErrBusy is returned for a frame the link has no room for; later may pass.
var ErrBusy error = busy{}

type busy struct{}

func (busy) Error() string                  { return "the link holds as much as it may" }
func (busy) Public() (code, message string) { return slow{}.Public() }

// fifo is frames in order, pushed without waiting: a link's reading must
// not wait on its writing, nor on how fast notices are served. Urgent
// frames, replies and cancels, are taken before the others; both lanes are
// bounded by max bytes so a stalled peer cannot exhaust memory.
type fifo struct {
	mu      sync.Mutex
	closed  bool
	urgent  lane
	rest    lane
	max     int
	ready   chan struct{}
	onDepth func(urgent bool, delta int)
}

func newFIFO(max int) *fifo { return &fifo{max: max, ready: make(chan struct{}, 1)} }

func newObservedFIFO(max int, onDepth func(urgent bool, delta int)) *fifo {
	return &fifo{max: max, ready: make(chan struct{}, 1), onDepth: onDepth}
}

// push adds a frame, or merges a notice into one still waiting; ErrBusy
// when there is no room for it, ErrClosed once closed.
func (q *fifo) push(frame *workerv1.Frame, urgent bool) error {
	q.mu.Lock()
	if q.closed {
		q.mu.Unlock()
		return ErrClosed
	}
	var (
		added bool
		err   error
	)
	if urgent {
		added, err = q.urgent.add(frame, q.max)
	} else {
		added, err = q.rest.add(frame, q.max)
	}
	onDepth := q.onDepth
	q.mu.Unlock()
	if err == nil {
		if added && onDepth != nil {
			onDepth(urgent, 1)
		}
		select {
		case q.ready <- struct{}{}:
		default:
		}
	}
	return err
}

// close rejects further pushes, drops all queued entries, and reports the
// negative depth deltas so queue depth gauges return to zero when a link ends.
func (q *fifo) close() {
	q.mu.Lock()
	q.closed = true
	urgentN := len(q.urgent.entries)
	restN := len(q.rest.entries)
	q.urgent.entries, q.urgent.bytes = nil, 0
	q.rest.entries, q.rest.bytes = nil, 0
	onDepth := q.onDepth
	q.mu.Unlock()
	if onDepth != nil {
		if urgentN > 0 {
			onDepth(true, -urgentN)
		}
		if restN > 0 {
			onDepth(false, -restN)
		}
	}
}

// each hands every frame to f, urgent ones first, until ctx ends.
func (q *fifo) each(ctx context.Context, f func(*workerv1.Frame)) {
	for {
		q.mu.Lock()
		urgent := true
		frame, ok := q.urgent.take()
		if !ok {
			urgent = false
			frame, ok = q.rest.take()
		}
		onDepth := q.onDepth
		q.mu.Unlock()
		if ok {
			if onDepth != nil {
				onDepth(urgent, -1)
			}
			if ctx.Err() != nil {
				return
			}
			f(frame)
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-q.ready:
		}
	}
}

type entry struct {
	frame *workerv1.Frame
	size  int
	owned bool
	seen  map[[2]string]struct{}
}

type lane struct {
	entries  []entry
	bytes    int
	maxFrame int
}

func (l *lane) frameLimit() int {
	if l.maxFrame > 0 {
		return l.maxFrame
	}
	return MaxFrame
}

func (l *lane) add(frame *workerv1.Frame, max int) (bool, error) {
	size := proto.Size(frame)
	if notice(frame) {
		k := kind(frame)
		for i := range slices.Backward(l.entries) {
			if !notice(l.entries[i].frame) || kind(l.entries[i].frame) != k {
				continue
			}
			if l.mergeAt(i, frame, size, max) {
				return false, nil
			}
			break
		}
	}
	if max > 0 && l.bytes+size > max {
		return false, ErrBusy
	}
	l.entries = append(l.entries, entry{frame: frame, size: size})
	l.bytes += size
	return true, nil
}

func (l *lane) take() (*workerv1.Frame, bool) {
	if len(l.entries) == 0 {
		return nil, false
	}
	e := l.entries[0]
	l.bytes -= e.size
	l.entries[0] = entry{}
	l.entries = l.entries[1:]
	if len(l.entries) == 0 {
		l.entries = nil
	}
	return e.frame, true
}

func notice(frame *workerv1.Frame) bool {
	return frame.Id == 0 && frame.ReplyTo == 0 && frame.Cancel == 0
}

// frameOverhead reserves bytes for protobuf outer varint length growth when
// folding messages so merged frames never exceed MaxFrame.
const frameOverhead = 64

// mergeAt folds next into the waiting notice at index i when what it tells
// is a state, of which the latest is all that matters, or adds up, while
// staying within both the single-frame limit and the queue byte budget.
func (l *lane) mergeAt(i int, next *workerv1.Frame, nextSize, max int) bool {
	e := &l.entries[i]
	if !notice(e.frame) {
		return false
	}
	limit := l.frameLimit()
	fits := func(mergedSize int) bool {
		if mergedSize > limit {
			return false
		}
		if max > 0 && l.bytes+(mergedSize-e.size) > max {
			return false
		}
		return true
	}
	switch body := next.Body.(type) {
	case *workerv1.Frame_Inventory, *workerv1.Frame_Configure, *workerv1.Frame_Revisions, *workerv1.Frame_Health, *workerv1.Frame_ExternalVolumesNotice:
		if kind(e.frame) == kind(next) {
			if max > 0 && nextSize > e.size && l.bytes+(nextSize-e.size) > max {
				return false
			}
			l.bytes += nextSize - e.size
			*e = entry{frame: next, size: nextSize}
			return true
		}
	case *workerv1.Frame_Activity:
		earlier := e.frame.GetActivity()
		if earlier == nil {
			return false
		}
		// Spill to a new frame before mutating if combining could exceed MaxFrame or max.
		if !fits(e.size + nextSize + frameOverhead) {
			return false
		}
		var dst, wsDst map[string]uint64
		var connDst map[string]uint32
		if !e.owned {
			dst = maps.Clone(earlier.Bytes)
			wsDst = maps.Clone(earlier.WsBytes)
			connDst = maps.Clone(earlier.ActiveConnections)
			tp := earlierTraceparent(e.frame, next)
			e.frame = &workerv1.Frame{Traceparent: tp, Body: &workerv1.Frame_Activity{Activity: &workerv1.Activity{
				Bytes: dst, WsBytes: wsDst, ActiveConnections: connDst,
			}}}
			earlier = e.frame.GetActivity()
			e.owned = true
		} else {
			dst, wsDst, connDst = earlier.Bytes, earlier.WsBytes, earlier.ActiveConnections
			if next.Traceparent != "" {
				e.frame.Traceparent = next.Traceparent
			}
		}
		if len(body.Activity.Bytes) > 0 {
			if dst == nil {
				dst = make(map[string]uint64, len(body.Activity.Bytes))
				earlier.Bytes = dst
			}
			for id, n := range body.Activity.Bytes {
				dst[id] += n
			}
		}
		if len(body.Activity.WsBytes) > 0 {
			if wsDst == nil {
				wsDst = make(map[string]uint64, len(body.Activity.WsBytes))
				earlier.WsBytes = wsDst
			}
			for id, n := range body.Activity.WsBytes {
				wsDst[id] += n
			}
		}
		if len(body.Activity.ActiveConnections) > 0 {
			if connDst == nil {
				connDst = make(map[string]uint32, len(body.Activity.ActiveConnections))
				earlier.ActiveConnections = connDst
			}
			maps.Copy(connDst, body.Activity.ActiveConnections)
		}
		size := proto.Size(e.frame)
		l.bytes += size - e.size
		e.size = size
		return true
	case *workerv1.Frame_Logs:
		earlier := e.frame.GetLogs()
		if earlier == nil {
			return false
		}
		delta := proto.Size(&workerv1.Logs{Lines: body.Logs.Lines})
		if !fits(e.size + delta + frameOverhead) {
			return false
		}
		if !e.owned {
			lines := make([]*workerv1.LogLine, len(earlier.Lines), len(earlier.Lines)+len(body.Logs.Lines))
			copy(lines, earlier.Lines)
			lines = append(lines, body.Logs.Lines...)
			e.frame = &workerv1.Frame{Traceparent: earlierTraceparent(e.frame, next), Body: &workerv1.Frame_Logs{Logs: &workerv1.Logs{
				Lines: lines, Dropped: earlier.Dropped + body.Logs.Dropped,
			}}}
			e.owned = true
			size := proto.Size(e.frame)
			l.bytes += size - e.size
			e.size = size
			return true
		}
		earlier.Lines = append(earlier.Lines, body.Logs.Lines...)
		earlier.Dropped += body.Logs.Dropped
		e.size += delta
		l.bytes += delta
		return true
	case *workerv1.Frame_Changed:
		earlier := e.frame.GetChanged()
		if earlier == nil {
			return false
		}
		var seen map[[2]string]struct{}
		if e.owned {
			seen = e.seen
		} else {
			seen = make(map[[2]string]struct{}, len(earlier.Objects)+len(body.Changed.Objects))
			for _, o := range earlier.Objects {
				seen[[2]string{o.Kind, o.Id}] = struct{}{}
			}
		}
		var added []*workerv1.Object
		addedSeen := make(map[[2]string]struct{}, len(body.Changed.Objects))
		for _, o := range body.Changed.Objects {
			key := [2]string{o.Kind, o.Id}
			if _, ok := seen[key]; ok {
				continue
			}
			if _, ok := addedSeen[key]; ok {
				continue
			}
			addedSeen[key] = struct{}{}
			added = append(added, o)
		}
		if len(added) == 0 {
			return true
		}
		delta := proto.Size(&workerv1.Changed{Objects: added})
		if !fits(e.size + delta + frameOverhead) {
			return false
		}
		if !e.owned {
			objects := make([]*workerv1.Object, len(earlier.Objects), len(earlier.Objects)+len(added))
			copy(objects, earlier.Objects)
			objects = append(objects, added...)
			for k := range addedSeen {
				seen[k] = struct{}{}
			}
			e.frame = &workerv1.Frame{Traceparent: earlierTraceparent(e.frame, next), Body: &workerv1.Frame_Changed{Changed: &workerv1.Changed{Objects: objects}}}
			e.owned = true
			e.seen = seen
			size := proto.Size(e.frame)
			l.bytes += size - e.size
			e.size = size
			return true
		}
		for k := range addedSeen {
			e.seen[k] = struct{}{}
		}
		earlier.Objects = append(earlier.Objects, added...)
		e.size += delta
		l.bytes += delta
		return true
	}
	return false
}

func earlierTraceparent(earlier, next *workerv1.Frame) string {
	if next.Traceparent != "" {
		return next.Traceparent
	}
	return earlier.Traceparent
}
