package link

import (
	"context"
	"maps"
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
// frames, replies and cancels, are taken before the others, which are
// bounded by max bytes.
type fifo struct {
	mu     sync.Mutex
	urgent lane
	rest   lane
	max    int
	ready  chan struct{}
}

func newFIFO(max int) *fifo { return &fifo{max: max, ready: make(chan struct{}, 1)} }

// push adds a frame, or merges a notice into one still waiting; ErrBusy
// when there is no room for it.
func (q *fifo) push(frame *workerv1.Frame, urgent bool) error {
	q.mu.Lock()
	var err error
	if urgent {
		_ = q.urgent.add(frame, 0) // unbounded: at most so many are served at once
	} else {
		err = q.rest.add(frame, q.max)
	}
	q.mu.Unlock()
	if err == nil {
		select {
		case q.ready <- struct{}{}:
		default:
		}
	}
	return err
}

// each hands every frame to f, urgent ones first, until ctx ends.
func (q *fifo) each(ctx context.Context, f func(*workerv1.Frame)) {
	for {
		q.mu.Lock()
		frame, ok := q.urgent.take()
		if !ok {
			frame, ok = q.rest.take()
		}
		q.mu.Unlock()
		if ok {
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

type lane struct {
	frames []*workerv1.Frame
	sizes  []int
	bytes  int
}

func (l *lane) add(frame *workerv1.Frame, max int) error {
	size := proto.Size(frame)
	if notice(frame) {
		for i, waiting := range l.frames {
			if merged, ok := merge(waiting, frame); ok {
				size := proto.Size(merged)
				l.bytes += size - l.sizes[i]
				l.frames[i], l.sizes[i] = merged, size
				return nil
			}
		}
	}
	if max > 0 && l.bytes+size > max {
		return ErrBusy
	}
	l.frames = append(l.frames, frame)
	l.sizes = append(l.sizes, size)
	l.bytes += size
	return nil
}

func (l *lane) take() (*workerv1.Frame, bool) {
	if len(l.frames) == 0 {
		return nil, false
	}
	frame := l.frames[0]
	l.bytes -= l.sizes[0]
	l.frames, l.sizes = l.frames[1:], l.sizes[1:]
	return frame, true
}

func notice(frame *workerv1.Frame) bool {
	return frame.Id == 0 && frame.ReplyTo == 0 && frame.Cancel == 0
}

// merge folds a notice into one of the same kind still waiting, when what
// it tells is a state, of which the latest is all that matters, or adds up.
func merge(waiting, next *workerv1.Frame) (*workerv1.Frame, bool) {
	if !notice(waiting) {
		return nil, false
	}
	switch body := next.Body.(type) {
	case *workerv1.Frame_Inventory, *workerv1.Frame_Configure, *workerv1.Frame_Revisions, *workerv1.Frame_Health:
		if kind(waiting) == kind(next) {
			return next, true
		}
	case *workerv1.Frame_Activity:
		if earlier := waiting.GetActivity(); earlier != nil {
			bytes := maps.Clone(earlier.Bytes)
			if bytes == nil {
				bytes = map[string]uint64{}
			}
			for id, n := range body.Activity.Bytes {
				bytes[id] += n
			}
			return &workerv1.Frame{Body: &workerv1.Frame_Activity{Activity: &workerv1.Activity{Bytes: bytes}}}, true
		}
	case *workerv1.Frame_Logs:
		if earlier := waiting.GetLogs(); earlier != nil {
			return &workerv1.Frame{Body: &workerv1.Frame_Logs{Logs: &workerv1.Logs{
				Lines: append(append([]*workerv1.LogLine{}, earlier.Lines...), body.Logs.Lines...), Dropped: earlier.Dropped + body.Logs.Dropped,
			}}}, true
		}
	case *workerv1.Frame_Changed:
		if earlier := waiting.GetChanged(); earlier != nil {
			objects := append([]*workerv1.Object{}, earlier.Objects...)
			seen := make(map[[2]string]bool, len(objects))
			for _, o := range objects {
				seen[[2]string{o.Kind, o.Id}] = true
			}
			for _, o := range body.Changed.Objects {
				if !seen[[2]string{o.Kind, o.Id}] {
					objects = append(objects, o)
				}
			}
			return &workerv1.Frame{Body: &workerv1.Frame_Changed{Changed: &workerv1.Changed{Objects: objects}}}, true
		}
	}
	return nil, false
}
