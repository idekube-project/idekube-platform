package link

import (
	"context"
	"errors"
	"testing"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
)

func drain(q *fifo) []*workerv1.Frame {
	var frames []*workerv1.Frame
	for {
		q.mu.Lock()
		frame, ok := q.urgent.take()
		if !ok {
			frame, ok = q.rest.take()
		}
		q.mu.Unlock()
		if !ok {
			return frames
		}
		frames = append(frames, frame)
	}
}

// Replies are written before what waits: a peer's call never waits behind
// notices and requests.
func TestRepliesGoFirst(t *testing.T) {
	q := newFIFO(MaxQueued)
	_ = q.push(command("first"), false)
	_ = q.push(&workerv1.Frame{ReplyTo: 9}, true)
	frames := drain(q)
	if len(frames) != 2 || frames[0].ReplyTo != 9 {
		t.Fatalf("got %v", frames)
	}
}

// What waits is bounded: past it, a frame is refused busy rather than
// growing memory; replies are not, as at most so many are served at once.
func TestWhatWaitsIsBounded(t *testing.T) {
	request := &workerv1.Frame{Id: 1, Body: command("x").Body}
	q := newFIFO(2 * len(request.String()))
	var err error
	for range 100 {
		if err = q.push(request, false); err != nil {
			break
		}
	}
	if !errors.Is(err, ErrBusy) {
		t.Fatalf("got %v", err)
	}
	if err := q.push(&workerv1.Frame{ReplyTo: 1}, true); err != nil {
		t.Fatal("a reply was refused:", err)
	}
}

// A notice of a state replaces one of its kind still waiting; activity adds
// up; changed objects join.
func TestNoticesStillWaitingMerge(t *testing.T) {
	q := newFIFO(MaxQueued)
	inventory := func(cpu uint64) *workerv1.Frame {
		return &workerv1.Frame{Body: &workerv1.Frame_Inventory{Inventory: &workerv1.Inventory{CpuM: cpu}}}
	}
	activity := func(id string, n uint64) *workerv1.Frame {
		return &workerv1.Frame{Body: &workerv1.Frame_Activity{Activity: &workerv1.Activity{Bytes: map[string]uint64{id: n}}}}
	}
	changed := func(ids ...string) *workerv1.Frame {
		var objects []*workerv1.Object
		for _, id := range ids {
			objects = append(objects, &workerv1.Object{Kind: "workspace", Id: id})
		}
		return &workerv1.Frame{Body: &workerv1.Frame_Changed{Changed: &workerv1.Changed{Objects: objects}}}
	}
	for _, f := range []*workerv1.Frame{
		inventory(1), activity("a", 1), changed("a"), command("between"),
		inventory(2), activity("a", 2), activity("b", 5), changed("a", "b"),
	} {
		if err := q.push(f, false); err != nil {
			t.Fatal(err)
		}
	}
	frames := drain(q)
	if len(frames) != 4 {
		t.Fatalf("got %d frames: %v", len(frames), frames)
	}
	if got := frames[0].GetInventory().GetCpuM(); got != 2 {
		t.Errorf("inventory %d, want the latest", got)
	}
	if got := frames[1].GetActivity().GetBytes(); got["a"] != 3 || got["b"] != 5 {
		t.Errorf("activity %v", got)
	}
	if got := frames[2].GetChanged().GetObjects(); len(got) != 2 {
		t.Errorf("changed %v", got)
	}
	if frames[3].GetCommand() == nil {
		t.Errorf("the command moved: %v", frames[3])
	}
}

func TestEachStopsWithItsContext(t *testing.T) {
	q := newFIFO(MaxQueued)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	q.each(ctx, func(*workerv1.Frame) { t.Error("handed a frame after its context ended") })
}
