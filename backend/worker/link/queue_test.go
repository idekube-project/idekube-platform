package link

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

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

// What waits is bounded on both lanes: past max, frames are refused busy
// rather than growing memory; replies have their own urgent lane separate
// from normal traffic so a full normal queue does not block replies, while
// urgent itself is strictly capped against a stalled peer.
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
		t.Fatal("a reply was refused while urgent lane had room:", err)
	}
	// Flooding urgent replies past q.max must return ErrBusy instead of OOM.
	reply := &workerv1.Frame{ReplyTo: 2, Error: "too many requests at once", ErrorCode: workerv1.ErrorCode_ERROR_CODE_BUSY}
	var urgentErr error
	for range 100 {
		if urgentErr = q.push(reply, true); urgentErr != nil {
			break
		}
	}
	if !errors.Is(urgentErr, ErrBusy) {
		t.Fatalf("urgent queue overflow got %v, want ErrBusy", urgentErr)
	}
	if q.urgent.bytes > q.max {
		t.Fatalf("urgent bytes %d exceeded cap %d", q.urgent.bytes, q.max)
	}
}

// A notice of a state replaces one of its kind still waiting; activity adds
// up; changed objects join.
func TestNoticesStillWaitingMerge(t *testing.T) {
	q := newFIFO(MaxQueued)
	inventory := func(cpu uint64) *workerv1.Frame {
		return &workerv1.Frame{Body: &workerv1.Frame_Inventory{Inventory: &workerv1.Inventory{CpuM: cpu}}}
	}
	activity := func(id string, n, ws uint64, conns uint32) *workerv1.Frame {
		return &workerv1.Frame{Body: &workerv1.Frame_Activity{Activity: &workerv1.Activity{
			Bytes:             map[string]uint64{id: n},
			WsBytes:           map[string]uint64{id: ws},
			ActiveConnections: map[string]uint32{id: conns},
		}}}
	}
	changed := func(ids ...string) *workerv1.Frame {
		var objects []*workerv1.Object
		for _, id := range ids {
			objects = append(objects, &workerv1.Object{Kind: "workspace", Id: id})
		}
		return &workerv1.Frame{Body: &workerv1.Frame_Changed{Changed: &workerv1.Changed{Objects: objects}}}
	}
	for _, f := range []*workerv1.Frame{
		inventory(1), activity("a", 1, 1, 2), changed("a"), command("between"),
		inventory(2), activity("a", 2, 0, 0), activity("b", 5, 4, 1), changed("a", "b"),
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
	act := frames[1].GetActivity()
	if got := act.GetBytes(); got["a"] != 3 || got["b"] != 5 {
		t.Errorf("activity bytes %v", got)
	}
	if got := act.GetWsBytes(); got["a"] != 1 || got["b"] != 4 {
		t.Errorf("activity ws_bytes %v", got)
	}
	// Latest active connection count replaces the earlier one.
	if got := act.GetActiveConnections(); got["a"] != 0 || got["b"] != 1 {
		t.Errorf("activity active_connections %v", got)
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

func TestLogsAndChangedBurstMergeWithoutMutatingCallers(t *testing.T) {
	q := newFIFO(MaxQueued)
	firstLogs := &workerv1.Frame{Body: &workerv1.Frame_Logs{Logs: &workerv1.Logs{
		Lines: []*workerv1.LogLine{{Message: "line-0"}}, Dropped: 1,
	}}}
	firstChanged := &workerv1.Frame{Body: &workerv1.Frame_Changed{Changed: &workerv1.Changed{
		Objects: []*workerv1.Object{{Kind: "workspace", Id: "w-0"}},
	}}}
	if err := q.push(firstLogs, false); err != nil {
		t.Fatal(err)
	}
	if err := q.push(firstChanged, false); err != nil {
		t.Fatal(err)
	}
	const n = 2000
	for i := 1; i < n; i++ {
		id := strconv.Itoa(i)
		if err := q.push(&workerv1.Frame{Body: &workerv1.Frame_Logs{Logs: &workerv1.Logs{
			Lines: []*workerv1.LogLine{{Message: "line-" + id}}, Dropped: 1,
		}}}, false); err != nil {
			t.Fatal(err)
		}
		if err := q.push(&workerv1.Frame{Body: &workerv1.Frame_Changed{Changed: &workerv1.Changed{
			Objects: []*workerv1.Object{
				{Kind: "workspace", Id: "w-0"},
				{Kind: "workspace", Id: "w-" + id},
			},
		}}}, false); err != nil {
			t.Fatal(err)
		}
	}
	if len(firstLogs.GetLogs().GetLines()) != 1 || len(firstChanged.GetChanged().GetObjects()) != 1 {
		t.Fatal("merging mutated the caller's original frame")
	}
	frames := drain(q)
	if len(frames) != 2 {
		t.Fatalf("got %d frames, want 2", len(frames))
	}
	logs := frames[0].GetLogs()
	if len(logs.GetLines()) != n || logs.GetDropped() != n || logs.GetLines()[n-1].GetMessage() != "line-1999" {
		t.Fatalf("merged logs: len=%d dropped=%d", len(logs.GetLines()), logs.GetDropped())
	}
	changed := frames[1].GetChanged().GetObjects()
	if len(changed) != n || changed[0].GetId() != "w-0" || changed[n-1].GetId() != "w-1999" {
		t.Fatalf("merged changed: len=%d", len(changed))
	}
	if q.rest.bytes != 0 || cap(q.rest.entries) != 0 {
		t.Fatalf("lane not reset after drain: bytes=%d cap=%d", q.rest.bytes, cap(q.rest.entries))
	}
}

func TestLaneTakeResetsBackingSliceAfterSpike(t *testing.T) {
	q := newFIFO(MaxQueued)
	for i := range 256 {
		if err := q.push(command(strconv.Itoa(i)), false); err != nil {
			t.Fatal(err)
		}
	}
	if cap(q.rest.entries) < 256 {
		t.Fatalf("unexpected cap %d", cap(q.rest.entries))
	}
	frames := drain(q)
	if len(frames) != 256 {
		t.Fatalf("got %d frames", len(frames))
	}
	if q.rest.bytes != 0 || len(q.rest.entries) != 0 || cap(q.rest.entries) != 0 {
		t.Fatalf("lane retained spike backing array: bytes=%d len=%d cap=%d", q.rest.bytes, len(q.rest.entries), cap(q.rest.entries))
	}
}

func TestMergeAtBoundsMergedFramesToMaxFrame(t *testing.T) {
	q := newFIFO(MaxQueued)
	// Push 5 x 1 MiB Logs frames (5 MiB total > MaxFrame=4 MiB): must spill into >= 2 frames, each <= MaxFrame.
	chunk := strings.Repeat("x", 1<<20)
	for range 5 {
		if err := q.push(&workerv1.Frame{Body: &workerv1.Frame_Logs{Logs: &workerv1.Logs{
			Lines: []*workerv1.LogLine{{Message: chunk}},
		}}}, false); err != nil {
			t.Fatal(err)
		}
	}
	frames := drain(q)
	if len(frames) < 2 {
		t.Fatalf("expected logs to spill into >= 2 frames, got %d", len(frames))
	}
	totalLines := 0
	for i, f := range frames {
		if size := proto.Size(f); size > MaxFrame {
			t.Fatalf("frame %d exceeded MaxFrame: %d > %d", i, size, MaxFrame)
		}
		totalLines += len(f.GetLogs().GetLines())
	}
	if totalLines != 5 {
		t.Fatalf("total log lines = %d, want 5", totalLines)
	}

	// Same check for Changed objects spilling cleanly across frames.
	bigID := strings.Repeat("a", 512<<10)
	for i := range 10 {
		if err := q.push(&workerv1.Frame{Body: &workerv1.Frame_Changed{Changed: &workerv1.Changed{
			Objects: []*workerv1.Object{{Kind: "workspace", Id: bigID + strconv.Itoa(i)}},
		}}}, false); err != nil {
			t.Fatal(err)
		}
	}
	changedFrames := drain(q)
	if len(changedFrames) < 2 {
		t.Fatalf("expected changed to spill into >= 2 frames, got %d", len(changedFrames))
	}
	totalObjs := 0
	for i, f := range changedFrames {
		if size := proto.Size(f); size > MaxFrame {
			t.Fatalf("changed frame %d exceeded MaxFrame: %d > %d", i, size, MaxFrame)
		}
		totalObjs += len(f.GetChanged().GetObjects())
	}
	if totalObjs != 10 {
		t.Fatalf("total changed objects = %d, want 10", totalObjs)
	}
}

func TestMergePreservesFIFOOrderAndLatestActivityAcrossSpills(t *testing.T) {
	t.Run("Logs keep strict FIFO order across MaxFrame spills", func(t *testing.T) {
		q := newFIFO(MaxQueued)
		q.rest.maxFrame = 256

		mkLog := func(msg string) *workerv1.Frame {
			return &workerv1.Frame{Body: &workerv1.Frame_Logs{Logs: &workerv1.Logs{
				Lines: []*workerv1.LogLine{{Message: msg}},
			}}}
		}
		l1 := mkLog("t1:" + strings.Repeat("a", 120))
		l2 := mkLog("t2:" + strings.Repeat("b", 180))
		l3 := mkLog("t3")
		l4 := mkLog("t4")

		// Verify fixture reproduces the leapfrog geometry: l3 would fit into l1,
		// does not fit into l2, and l1+l2 must spill.
		if proto.Size(l1)+proto.Size(l2)+frameOverhead <= q.rest.maxFrame {
			t.Fatalf("fixture setup invalid: l1+l2 should spill")
		}
		if proto.Size(l2)+proto.Size(l3)+frameOverhead <= q.rest.maxFrame {
			t.Fatalf("fixture setup invalid: l2+l3 should spill")
		}
		if proto.Size(l1)+proto.Size(l3)+frameOverhead > q.rest.maxFrame {
			t.Fatalf("fixture setup invalid: l3 should fit into l1 to guard against leapfrogging")
		}

		for _, f := range []*workerv1.Frame{l1, l2, l3, l4} {
			if err := q.push(f, false); err != nil {
				t.Fatal(err)
			}
		}

		frames := drain(q)
		if len(frames) != 3 {
			t.Fatalf("got %d frames, want 3 (t1, t2, t3+t4)", len(frames))
		}
		var order []string
		for i, f := range frames {
			if size := proto.Size(f); size > q.rest.maxFrame {
				t.Fatalf("frame %d exceeded maxFrame: %d > %d", i, size, q.rest.maxFrame)
			}
			for _, line := range f.GetLogs().GetLines() {
				tag, _, _ := strings.Cut(line.GetMessage(), ":")
				order = append(order, tag)
			}
		}
		want := []string{"t1", "t2", "t3", "t4"}
		if strings.Join(order, ",") != strings.Join(want, ",") {
			t.Fatalf("drained log order = %v, want %v", order, want)
		}
		if got := len(frames[2].GetLogs().GetLines()); got != 2 {
			t.Fatalf("tail frame lines = %d, want 2 (t3 and t4 coalesced)", got)
		}
	})

	t.Run("Activity preserves latest-wins ActiveConnections across MaxFrame spills", func(t *testing.T) {
		q := newFIFO(MaxQueued)
		q.rest.maxFrame = 256

		a1 := &workerv1.Frame{Body: &workerv1.Frame_Activity{Activity: &workerv1.Activity{
			Bytes:             map[string]uint64{strings.Repeat("p", 90): 1},
			ActiveConnections: map[string]uint32{"ws": 1},
		}}}
		a2 := &workerv1.Frame{Body: &workerv1.Frame_Activity{Activity: &workerv1.Activity{
			Bytes:             map[string]uint64{strings.Repeat("q", 160): 2},
			ActiveConnections: map[string]uint32{"ws": 1},
		}}}
		a3 := &workerv1.Frame{Body: &workerv1.Frame_Activity{Activity: &workerv1.Activity{
			Bytes:             map[string]uint64{"ws": 7},
			ActiveConnections: map[string]uint32{"ws": 0},
		}}}
		a4 := &workerv1.Frame{Body: &workerv1.Frame_Activity{Activity: &workerv1.Activity{
			Bytes:             map[string]uint64{"ws": 3},
			ActiveConnections: map[string]uint32{"ws": 0},
		}}}

		if proto.Size(a1)+proto.Size(a2)+frameOverhead <= q.rest.maxFrame {
			t.Fatalf("fixture setup invalid: a1+a2 should spill")
		}
		if proto.Size(a2)+proto.Size(a3)+frameOverhead <= q.rest.maxFrame {
			t.Fatalf("fixture setup invalid: a2+a3 should spill")
		}
		if proto.Size(a1)+proto.Size(a3)+frameOverhead > q.rest.maxFrame {
			t.Fatalf("fixture setup invalid: a3 should fit into a1 to guard against leapfrogging")
		}

		for _, f := range []*workerv1.Frame{a1, a2, a3, a4} {
			if err := q.push(f, false); err != nil {
				t.Fatal(err)
			}
		}

		frames := drain(q)
		if len(frames) != 3 {
			t.Fatalf("got %d frames, want 3 (a1, a2, a3+a4)", len(frames))
		}
		var lastConn uint32 = 99
		var wsBytes uint64
		for i, f := range frames {
			if size := proto.Size(f); size > q.rest.maxFrame {
				t.Fatalf("frame %d exceeded maxFrame: %d > %d", i, size, q.rest.maxFrame)
			}
			act := f.GetActivity()
			wsBytes += act.GetBytes()["ws"]
			if v, ok := act.GetActiveConnections()["ws"]; ok {
				lastConn = v
			}
		}
		if got, ok := frames[len(frames)-1].GetActivity().GetActiveConnections()["ws"]; !ok || got != 0 {
			t.Fatalf("last drained frame ActiveConnections[ws] = (%d, %v), want (0, true)", got, ok)
		}
		if lastConn != 0 || wsBytes != 10 {
			t.Fatalf("replayed activity got active=%d wsBytes=%d, want active=0 wsBytes=10", lastConn, wsBytes)
		}
	})
}
