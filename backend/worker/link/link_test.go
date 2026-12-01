package link

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
)

// pair connects two links over a real WebSocket: the server end answers with
// serve, the client end with client.
func pair(t *testing.T, serve, client Handler) (*Conn, *Conn) {
	t.Helper()
	return observed(t, serve, client, nil, nil)
}

// observed is pair with observers on either end.
func observed(t *testing.T, serve, client Handler, served, dialing Observer) (*Conn, *Conn) {
	t.Helper()
	accepted := make(chan *Conn, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		c := New(context.Background(), ws, serve, served, slog.Default())
		go func() { _ = c.Run() }()
		accepted <- c
	}))
	t.Cleanup(server.Close)
	ws, upgraded, err := websocket.Dial(t.Context(), "ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if upgraded.Body != nil {
		_ = upgraded.Body.Close()
	}
	dialed := New(context.Background(), ws, client, dialing, slog.Default())
	go func() { _ = dialed.Run() }()
	far := <-accepted
	t.Cleanup(func() {
		dialed.Close(websocket.StatusNormalClosure, "")
		far.Close(websocket.StatusNormalClosure, "")
	})
	return far, dialed
}

func observe(phase workerv1.Phase) *workerv1.Frame {
	return &workerv1.Frame{Body: &workerv1.Frame_Observation{Observation: &workerv1.Observation{Phase: phase}}}
}

func command(id string) *workerv1.Frame {
	return &workerv1.Frame{Body: &workerv1.Frame_Command{Command: &workerv1.Command{
		Body: &workerv1.Command_Delete{Delete: &workerv1.Object{Kind: "workspace", Id: id}},
	}}}
}

func TestRequestsAreAnsweredInEitherDirectionAndInterleave(t *testing.T) {
	slowStarted := make(chan struct{})
	releaseSlow := make(chan struct{})
	answer := func(_ context.Context, in *workerv1.Frame) (*workerv1.Frame, error) {
		id := in.GetCommand().GetDelete().GetId()
		if id == "slow" {
			close(slowStarted)
			<-releaseSlow
		}
		if id == "broken" {
			return nil, errors.New("the cluster said no")
		}
		return observe(workerv1.Phase_PHASE_ABSENT), nil
	}
	server, client := pair(t, answer, answer)
	ctx := t.Context()

	var wg sync.WaitGroup
	slow := make(chan error, 1)
	wg.Go(func() {
		_, err := server.Call(ctx, command("slow"))
		slow <- err
	})
	<-slowStarted
	// The quick request is not held up by the slow one before it.
	reply, err := server.Call(ctx, command("quick"))
	if err != nil || reply.GetObservation().GetPhase() != workerv1.Phase_PHASE_ABSENT {
		close(releaseSlow)
		t.Fatalf("got %v, %v", reply, err)
	}
	select {
	case err := <-slow:
		t.Errorf("the slow request finished first: %v", err)
	default:
	}
	close(releaseSlow)
	wg.Wait()
	if err := <-slow; err != nil {
		t.Fatal(err)
	}

	_, err = client.Call(ctx, command("broken"))
	if remote, ok := errors.AsType[RemoteError](err); !ok || remote.Message != "the cluster said no" {
		t.Fatalf("got %v", err)
	}
}

func TestAnUnknownRequestFailsAtOnce(t *testing.T) {
	refuse := func(_ context.Context, in *workerv1.Frame) (*workerv1.Frame, error) { return nil, Unsupported(in) }
	server, _ := pair(t, refuse, refuse)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	_, err := server.Call(ctx, &workerv1.Frame{Body: &workerv1.Frame_Statuses{Statuses: &workerv1.Statuses{}}})
	remote, ok := errors.AsType[RemoteError](err)
	if !ok || remote.Code != workerv1.ErrorCode_ERROR_CODE_UNSUPPORTED || !remote.Permanent() {
		t.Fatalf("got %#v", err)
	}
	if code, _ := remote.Public(); code != "worker_outdated" {
		t.Errorf("shown as %s", code)
	}
}

func TestARequestThatMayPassIsToldApart(t *testing.T) {
	fail := func(_ context.Context, in *workerv1.Frame) (*workerv1.Frame, error) {
		if in.GetStatuses() != nil {
			return nil, Invalid(errors.New("no such namespace"))
		}
		return nil, errors.New("the API server is down")
	}
	server, _ := pair(t, fail, fail)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	_, err := server.Call(ctx, &workerv1.Frame{Body: &workerv1.Frame_Statuses{Statuses: &workerv1.Statuses{}}})
	if remote, _ := errors.AsType[RemoteError](err); !remote.Permanent() || remote.Message != "no such namespace" {
		t.Errorf("invalid: got %#v", err)
	}
	_, err = server.Call(ctx, &workerv1.Frame{Body: &workerv1.Frame_Changed{Changed: &workerv1.Changed{}}})
	if remote, _ := errors.AsType[RemoteError](err); remote.Permanent() || remote.Code != workerv1.ErrorCode_ERROR_CODE_UNSPECIFIED {
		t.Errorf("down: got %#v", err)
	}
}

func TestCallsFailWhenTheLinkEnds(t *testing.T) {
	started, block := make(chan struct{}), make(chan struct{})
	defer close(block)
	hang := func(ctx context.Context, _ *workerv1.Frame) (*workerv1.Frame, error) {
		close(started)
		select {
		case <-block:
		case <-ctx.Done():
		}
		return nil, ctx.Err()
	}
	server, client := pair(t, hang, hang)
	failed := make(chan error, 1)
	go func() {
		_, err := server.Call(t.Context(), command("abc"))
		failed <- err
	}()
	<-started
	client.Close(websocket.StatusGoingAway, "bye")
	select {
	case err := <-failed:
		if err == nil {
			t.Fatal("a call on a closed link succeeded")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the call outlived the link")
	}
	if _, err := server.Call(t.Context(), command("abc")); !errors.Is(err, ErrClosed) {
		t.Fatalf("got %v", err)
	}
}

func TestAHandlerStopsWithItsLink(t *testing.T) {
	started, stopped := make(chan struct{}), make(chan struct{})
	wait := func(ctx context.Context, _ *workerv1.Frame) (*workerv1.Frame, error) {
		close(started)
		<-ctx.Done()
		close(stopped)
		return nil, ctx.Err()
	}
	_, client := pair(t, wait, wait)
	go func() { _, _ = client.Call(t.Context(), command("abc")) }()
	<-started
	client.Close(websocket.StatusGoingAway, "bye")
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("the handler kept running on a closed link")
	}
}

func TestWhatGoesOverALinkIsObserved(t *testing.T) {
	type seen struct{ direction, kind, result string }
	var mu sync.Mutex
	var log []seen
	record := recorder(func(direction, kind string, _ time.Duration, err error) {
		mu.Lock()
		defer mu.Unlock()
		result := "ok"
		if err != nil {
			result = "error"
		}
		log = append(log, seen{direction, kind, result})
	})
	answer := func(_ context.Context, in *workerv1.Frame) (*workerv1.Frame, error) {
		if in.GetCommand().GetDelete().GetId() == "broken" {
			return nil, errors.New("the cluster said no")
		}
		return observe(workerv1.Phase_PHASE_ABSENT), nil
	}
	server, _ := observed(t, answer, answer, record, record)
	_, _ = server.Call(t.Context(), command("abc"))
	_, _ = server.Call(t.Context(), command("broken"))
	mu.Lock()
	defer mu.Unlock()
	want := []seen{
		{"served", "command.delete.workspace", "ok"}, {"sent", "command.delete.workspace", "ok"},
		{"served", "command.delete.workspace", "error"}, {"sent", "command.delete.workspace", "error"},
	}
	if len(log) != len(want) {
		t.Fatalf("got %v", log)
	}
	for i := range want {
		if log[i] != want[i] {
			t.Errorf("%d: got %v, want %v", i, log[i], want[i])
		}
	}
}

// A peer that serves as many requests as it may answers one more busy at
// once, and goes on reading: its link stays up.
func TestARequestBeyondWhatIsServedIsAnsweredBusy(t *testing.T) {
	release := make(chan struct{})
	var holding sync.WaitGroup
	holding.Add(inFlight)
	held := func(ctx context.Context, in *workerv1.Frame) (*workerv1.Frame, error) {
		if in.GetCommand().GetDelete().GetId() == "hold" {
			holding.Done()
			select {
			case <-release:
			case <-ctx.Done():
			}
		}
		return observe(workerv1.Phase_PHASE_ABSENT), nil
	}
	_, client := pair(t, held, held)
	var busy sync.WaitGroup
	for range inFlight {
		busy.Go(func() { _, _ = client.Call(t.Context(), command("hold")) })
	}
	holding.Wait()
	_, err := client.Call(t.Context(), command("one more"))
	if remote, ok := errors.AsType[RemoteError](err); !ok || remote.Code != workerv1.ErrorCode_ERROR_CODE_BUSY {
		t.Fatalf("got %v, want busy", err)
	}
	if !errors.Is(err, ErrBusy) {
		t.Fatalf("RemoteError(ERROR_CODE_BUSY) should satisfy errors.Is(_, ErrBusy): %v", err)
	}
	close(release)
	busy.Wait()
	if _, err := client.Call(t.Context(), command("after")); err != nil {
		t.Fatal("the link did not go on:", err)
	}
}

// Notices are served one at a time, in the order they were sent.
func TestNoticesAreServedInOrder(t *testing.T) {
	var mu sync.Mutex
	var got []string
	all := make(chan struct{})
	record := func(_ context.Context, in *workerv1.Frame) (*workerv1.Frame, error) {
		id := in.GetCommand().GetDelete().GetId()
		// The first takes longest: served at once, the rest would overtake it.
		if id == "0" {
			time.Sleep(50 * time.Millisecond)
		}
		mu.Lock()
		defer mu.Unlock()
		got = append(got, id)
		if len(got) == 20 {
			close(all)
		}
		return nil, nil
	}
	server, _ := pair(t, record, record)
	var want []string
	for i := range 20 {
		id := strconv.Itoa(i)
		want = append(want, id)
		if err := server.Notify(command(id)); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case <-all:
	case <-time.After(5 * time.Second):
		t.Fatal("not every notice was served")
	}
	expectEqual(t, got, want)
}

// The peer serves a request no longer than its caller waits, and stops
// when the caller gives up; a caller giving up leaves the link up.
func TestACallerThatGivesUpStopsWhatServesIt(t *testing.T) {
	deadline := make(chan bool, 1)
	started, stopped := make(chan struct{}), make(chan struct{}, 1)
	wait := func(ctx context.Context, in *workerv1.Frame) (*workerv1.Frame, error) {
		if in.GetCommand().GetDelete().GetId() != "wait" {
			return observe(workerv1.Phase_PHASE_ABSENT), nil
		}
		_, ok := ctx.Deadline()
		deadline <- ok
		close(started)
		<-ctx.Done()
		stopped <- struct{}{}
		return nil, ctx.Err()
	}
	_, client := pair(t, wait, wait)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	go func() {
		<-started
		cancel()
	}()
	if _, err := client.Call(ctx, command("wait")); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
	if !<-deadline {
		t.Error("the peer was not told how long the caller waits")
	}
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("the peer went on serving a request its caller gave up on")
	}
	if _, err := client.Call(t.Context(), command("after")); err != nil {
		t.Fatal("a caller giving up ended the link:", err)
	}
}

// A call the peer does not answer in time, while the link stays up, is a
// slow worker, which passes; once the link ends, the worker is unreachable.
func TestACallThatTimesOutIsToldFromALostLink(t *testing.T) {
	lost := make(chan struct{})
	never := func(ctx context.Context, in *workerv1.Frame) (*workerv1.Frame, error) {
		if in.GetCommand().GetDelete().GetId() == "lost" {
			close(lost)
		}
		<-ctx.Done()
		return nil, ctx.Err()
	}
	far, client := pair(t, never, never)
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	_, err := client.Call(ctx, command("slow"))
	public, ok := errors.AsType[interface {
		error
		Public() (string, string)
	}](err)
	// The peer, told how long the caller waits, may answer that it timed out first.
	if code, _ := public.Public(); !ok || code != "worker_slow" {
		t.Fatalf("got %v", err)
	}
	go func() {
		<-lost
		far.Close(websocket.StatusGoingAway, "")
	}()
	if _, err := client.Call(t.Context(), command("lost")); !errors.Is(err, ErrClosed) {
		t.Fatalf("got %v", err)
	}
}

// A reply too large for a frame fails its call, not the link.
func TestAnOversizedReplyFailsOnlyItsCall(t *testing.T) {
	large := func(_ context.Context, in *workerv1.Frame) (*workerv1.Frame, error) {
		if in.GetCommand().GetDelete().GetId() == "large" {
			return &workerv1.Frame{Body: &workerv1.Frame_Observation{Observation: &workerv1.Observation{
				Message: strings.Repeat("x", MaxFrame),
			}}}, nil
		}
		return observe(workerv1.Phase_PHASE_ABSENT), nil
	}
	_, client := pair(t, large, large)
	_, err := client.Call(t.Context(), command("large"))
	if remote, ok := errors.AsType[RemoteError](err); !ok || remote.Code != workerv1.ErrorCode_ERROR_CODE_TOO_LARGE || !remote.Permanent() {
		t.Fatalf("got %v", err)
	}
	if _, err := client.Call(t.Context(), command("small")); err != nil {
		t.Fatal("the link did not outlive an oversized reply:", err)
	}
}

// A frame that cannot be read is refused, and the link goes on.
func TestAMalformedFrameIsRefusedWithoutEndingTheLink(t *testing.T) {
	served := make(chan *Conn, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		c := New(context.Background(), ws, func(context.Context, *workerv1.Frame) (*workerv1.Frame, error) {
			return observe(workerv1.Phase_PHASE_ABSENT), nil
		}, nil, slog.Default())
		served <- c
		_ = c.Run()
	}))
	defer server.Close()
	ws, upgraded, err := websocket.Dial(t.Context(), "ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if upgraded.Body != nil {
		_ = upgraded.Body.Close()
	}
	defer func() { _ = ws.CloseNow() }()
	defer func() { (<-served).Close(websocket.StatusNormalClosure, "") }()
	answer := func() *workerv1.Frame {
		t.Helper()
		_, data, err := ws.Read(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		frame := &workerv1.Frame{}
		if err := proto.Unmarshal(data, frame); err != nil {
			t.Fatal(err)
		}
		return frame
	}
	// id 7, then a body that claims more bytes than follow.
	malformed := protowire.AppendVarint(protowire.AppendTag(nil, 1, protowire.VarintType), 7)
	malformed = protowire.AppendVarint(protowire.AppendTag(malformed, 21, protowire.BytesType), 100)
	if err := ws.Write(t.Context(), websocket.MessageBinary, malformed); err != nil {
		t.Fatal(err)
	}
	if got := answer(); got.ReplyTo != 7 || got.ErrorCode != workerv1.ErrorCode_ERROR_CODE_INVALID {
		t.Fatalf("got %v", got)
	}
	valid, _ := proto.Marshal(&workerv1.Frame{Id: 8, Body: command("after").Body})
	if err := ws.Write(t.Context(), websocket.MessageBinary, valid); err != nil {
		t.Fatal(err)
	}
	if got := answer(); got.ReplyTo != 8 || got.GetObservation().GetPhase() != workerv1.Phase_PHASE_ABSENT {
		t.Fatalf("got %v", got)
	}
}

func TestSlowUsageNoticeDoesNotStallChangedAndMetricsNormalizeDeleteKind(t *testing.T) {
	// Verify Delete.Kind metric label is bounded to known kinds.
	for in, want := range map[string]string{
		"workspace":          "command.delete.workspace",
		"volume":             "command.delete.volume",
		"arbitrary-attacker": "command.delete.other",
		"":                   "command.delete.other",
	} {
		got := kind(&workerv1.Frame{Body: &workerv1.Frame_Command{Command: &workerv1.Command{
			Body: &workerv1.Command_Delete{Delete: &workerv1.Object{Kind: in, Id: "1"}},
		}}})
		if got != want {
			t.Errorf("kindOf(delete %q) = %q, want %q", in, got, want)
		}
	}

	// Slow Usage notice must NOT block Changed notices on the serial lane,
	// and a Last=true Usage page must wait for earlier in-flight Usage pages.
	usageStarted := make(chan struct{})
	releaseUsage := make(chan struct{})
	changedDone := make(chan struct{})
	lastDone := make(chan struct{})
	var mu sync.Mutex
	var usageOrder []string

	handler := func(ctx context.Context, in *workerv1.Frame) (*workerv1.Frame, error) {
		switch b := in.GetBody().(type) {
		case *workerv1.Frame_Usage:
			if !b.Usage.Last {
				close(usageStarted)
				select {
				case <-releaseUsage:
				case <-ctx.Done():
				}
				mu.Lock()
				usageOrder = append(usageOrder, "page")
				mu.Unlock()
			} else {
				mu.Lock()
				usageOrder = append(usageOrder, "last")
				mu.Unlock()
				close(lastDone)
			}
		case *workerv1.Frame_Changed:
			close(changedDone)
		}
		return nil, nil
	}
	server, _ := pair(t, handler, handler)
	if err := server.Notify(&workerv1.Frame{Body: &workerv1.Frame_Usage{Usage: &workerv1.Usage{Last: false}}}); err != nil {
		t.Fatal(err)
	}
	<-usageStarted
	if err := server.Notify(&workerv1.Frame{Body: &workerv1.Frame_Usage{Usage: &workerv1.Usage{Last: true}}}); err != nil {
		t.Fatal(err)
	}
	if err := server.Notify(&workerv1.Frame{Body: &workerv1.Frame_Changed{Changed: &workerv1.Changed{
		Objects: []*workerv1.Object{{Kind: "workspace", Id: "w1"}},
	}}}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-changedDone:
	case <-time.After(2 * time.Second):
		t.Fatal("Changed notice stalled behind blocked Usage notice")
	}
	select {
	case <-lastDone:
		t.Fatal("Usage(Last=true) ran before earlier Usage page completed")
	default:
	}
	close(releaseUsage)
	select {
	case <-lastDone:
	case <-time.After(2 * time.Second):
		t.Fatal("Usage(Last=true) never completed after release")
	}
	mu.Lock()
	defer mu.Unlock()
	expectEqual(t, usageOrder, []string{"page", "last"})
}

func TestUrgentQueueOverflowClosesConnection(t *testing.T) {
	// Set up a server link with a tiny urgent byte cap where the writer goroutine
	// is not started yet (simulating a peer that stopped draining its TCP window).
	serverClosed := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		c := New(context.Background(), ws, func(context.Context, *workerv1.Frame) (*workerv1.Frame, error) {
			return observe(workerv1.Phase_PHASE_ABSENT), nil
		}, nil, slog.New(slog.DiscardHandler))
		c.out = newFIFO(64)
		// Fill all inFlight request slots so incoming requests generate urgent BUSY replies.
		for range inFlight {
			c.slots <- struct{}{}
		}
		// Flood urgent busy replies via c.request without running the writer goroutine.
		for i := uint64(1); i <= 20; i++ {
			c.request(&workerv1.Frame{Id: i, Body: command("x").Body})
		}
		if c.out.urgent.bytes > c.out.max {
			t.Errorf("urgent bytes %d exceeded cap %d", c.out.urgent.bytes, c.out.max)
		}
		<-c.Done()
		close(serverClosed)
	}))
	defer srv.Close()

	ws, upgraded, err := websocket.Dial(t.Context(), "ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if upgraded.Body != nil {
		_ = upgraded.Body.Close()
	}
	defer func() { _ = ws.CloseNow() }()

	select {
	case <-serverClosed:
	case <-time.After(2 * time.Second):
		t.Fatal("urgent queue overflow did not close the connection")
	}
}

func TestHandshakeDeadlineClosesSilentOrStallingPeer(t *testing.T) {
	runServer := func(t *testing.T, timeout time.Duration, completeOnCommand bool) (*httptest.Server, chan *Conn) {
		t.Helper()
		accepted := make(chan *Conn, 1)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ws, err := websocket.Accept(w, r, nil)
			if err != nil {
				t.Error(err)
				return
			}
			var c *Conn
			c = New(context.Background(), ws, func(_ context.Context, _ *workerv1.Frame) (*workerv1.Frame, error) {
				if completeOnCommand {
					c.HandshakeDone()
					return observe(workerv1.Phase_PHASE_ABSENT), nil
				}
				return nil, errors.New("say hello first")
			}, nil, slog.New(slog.DiscardHandler))
			c.RequireHandshake(timeout)
			accepted <- c
			_ = c.Run()
		}))
		t.Cleanup(srv.Close)
		return srv, accepted
	}

	t.Run("silent peer closed after deadline", func(t *testing.T) {
		srv, accepted := runServer(t, 80*time.Millisecond, false)
		ws, upgraded, err := websocket.Dial(t.Context(), "ws"+strings.TrimPrefix(srv.URL, "http"), nil)
		if err != nil {
			t.Fatal(err)
		}
		if upgraded.Body != nil {
			_ = upgraded.Body.Close()
		}
		defer func() { _ = ws.CloseNow() }()
		far := <-accepted
		select {
		case <-far.Done():
		case <-time.After(2 * time.Second):
			t.Fatal("silent peer link was not closed after handshake deadline")
		}
	})

	t.Run("non-hello traffic does not extend handshake deadline", func(t *testing.T) {
		srv, accepted := runServer(t, 80*time.Millisecond, false)
		ws, upgraded, err := websocket.Dial(t.Context(), "ws"+strings.TrimPrefix(srv.URL, "http"), nil)
		if err != nil {
			t.Fatal(err)
		}
		if upgraded.Body != nil {
			_ = upgraded.Body.Close()
		}
		client := New(context.Background(), ws, nil, nil, slog.New(slog.DiscardHandler))
		go func() { _ = client.Run() }()
		defer client.Close(websocket.StatusNormalClosure, "")
		far := <-accepted
		// Send a rejected non-hello request; deadline must still fire.
		_, _ = client.Call(t.Context(), command("not-hello"))
		select {
		case <-far.Done():
		case <-time.After(2 * time.Second):
			t.Fatal("stalling peer link was not closed after handshake deadline")
		}
	})

	t.Run("completed handshake disarms deadline", func(t *testing.T) {
		srv, accepted := runServer(t, 80*time.Millisecond, true)
		ws, upgraded, err := websocket.Dial(t.Context(), "ws"+strings.TrimPrefix(srv.URL, "http"), nil)
		if err != nil {
			t.Fatal(err)
		}
		if upgraded.Body != nil {
			_ = upgraded.Body.Close()
		}
		client := New(context.Background(), ws, nil, nil, slog.New(slog.DiscardHandler))
		go func() { _ = client.Run() }()
		defer client.Close(websocket.StatusNormalClosure, "")
		far := <-accepted
		defer far.Close(websocket.StatusNormalClosure, "")
		if _, err := client.Call(t.Context(), command("hello")); err != nil {
			t.Fatalf("handshake call failed: %v", err)
		}
		time.Sleep(140 * time.Millisecond)
		select {
		case <-far.Done():
			t.Fatal("link closed even though handshake completed in time")
		default:
		}
	})
}

func TestMeterReportBackgroundNoticeAndKind(t *testing.T) {
	if inFlight != 256 {
		t.Fatalf("inFlight = %d, want 256", inFlight)
	}
	frame := &workerv1.Frame{Body: &workerv1.Frame_MeterReport{MeterReport: &workerv1.MeterReport{Sequence: 1}}}
	if got := kind(frame); got != "meter_report" {
		t.Fatalf("kind(MeterReport) = %q, want meter_report", got)
	}
	if !isBackgroundNotice(frame) {
		t.Fatal("MeterReport must be classified as a background notice")
	}

	pageStarted := make(chan struct{})
	releasePage := make(chan struct{})
	changedDone := make(chan struct{})
	lastDone := make(chan struct{})
	var mu sync.Mutex
	var order []string

	handler := func(ctx context.Context, in *workerv1.Frame) (*workerv1.Frame, error) {
		switch b := in.GetBody().(type) {
		case *workerv1.Frame_MeterReport:
			if !b.MeterReport.Last {
				close(pageStarted)
				select {
				case <-releasePage:
				case <-ctx.Done():
				}
				mu.Lock()
				order = append(order, "page")
				mu.Unlock()
			} else {
				mu.Lock()
				order = append(order, "last")
				mu.Unlock()
				close(lastDone)
			}
		case *workerv1.Frame_Changed:
			close(changedDone)
		}
		return nil, nil
	}

	server, _ := pair(t, handler, handler)
	if err := server.Notify(&workerv1.Frame{Body: &workerv1.Frame_MeterReport{MeterReport: &workerv1.MeterReport{Sequence: 1, Last: false}}}); err != nil {
		t.Fatal(err)
	}
	<-pageStarted
	if err := server.Notify(&workerv1.Frame{Body: &workerv1.Frame_MeterReport{MeterReport: &workerv1.MeterReport{Sequence: 1, Last: true}}}); err != nil {
		t.Fatal(err)
	}
	if err := server.Notify(&workerv1.Frame{Body: &workerv1.Frame_Changed{Changed: &workerv1.Changed{
		Objects: []*workerv1.Object{{Kind: "workspace", Id: "ws-meter"}},
	}}}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-changedDone:
	case <-time.After(2 * time.Second):
		t.Fatal("Changed notice stalled behind blocked MeterReport notice")
	}
	select {
	case <-lastDone:
		t.Fatal("MeterReport(Last=true) ran before earlier MeterReport page completed")
	default:
	}
	close(releasePage)
	select {
	case <-lastDone:
	case <-time.After(2 * time.Second):
		t.Fatal("MeterReport(Last=true) never completed after release")
	}
	mu.Lock()
	defer mu.Unlock()
	expectEqual(t, order, []string{"page", "last"})
}

func TestTraceparentRoundTripAcrossLink(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	prevTP := otel.GetTracerProvider()
	prevProp := otel.GetTextMapPropagator()
	otel.SetTracerProvider(tp)
	otel.SetTextMapPropagator(propagation.TraceContext{})
	t.Cleanup(func() {
		otel.SetTracerProvider(prevTP)
		otel.SetTextMapPropagator(prevProp)
		_ = tp.Shutdown(context.Background())
	})

	callTraceCh := make(chan trace.TraceID, 1)
	callTPCh := make(chan string, 1)
	noticeTraceCh := make(chan trace.TraceID, 1)

	handler := func(ctx context.Context, in *workerv1.Frame) (*workerv1.Frame, error) {
		sc := trace.SpanFromContext(ctx).SpanContext()
		switch in.GetBody().(type) {
		case *workerv1.Frame_Command:
			callTraceCh <- sc.TraceID()
			callTPCh <- in.GetTraceparent()
			return observe(workerv1.Phase_PHASE_READY), nil
		case *workerv1.Frame_MeterReport:
			noticeTraceCh <- sc.TraceID()
			return nil, nil
		}
		return nil, nil
	}

	server, _ := pair(t, handler, handler)
	rootCtx, rootSpan := otel.Tracer("idekube").Start(t.Context(), "test.root")
	wantTraceID := rootSpan.SpanContext().TraceID()
	if _, err := server.Call(rootCtx, command("traced")); err != nil {
		rootSpan.End()
		t.Fatalf("Call: %v", err)
	}
	if err := server.NotifyContext(rootCtx, &workerv1.Frame{
		Body: &workerv1.Frame_MeterReport{MeterReport: &workerv1.MeterReport{Sequence: 7, Last: true}},
	}); err != nil {
		rootSpan.End()
		t.Fatalf("NotifyContext: %v", err)
	}
	rootSpan.End()

	gotCallTrace := <-callTraceCh
	gotCallTP := <-callTPCh
	if gotCallTrace != wantTraceID {
		t.Fatalf("served Call traceID = %s, want %s (traceparent=%q)", gotCallTrace, wantTraceID, gotCallTP)
	}
	if !strings.Contains(gotCallTP, wantTraceID.String()) {
		t.Fatalf("wire traceparent = %q, missing traceID %s", gotCallTP, wantTraceID)
	}
	select {
	case gotNoticeTrace := <-noticeTraceCh:
		if gotNoticeTrace != wantTraceID {
			t.Fatalf("served NotifyContext traceID = %s, want %s", gotNoticeTrace, wantTraceID)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for traced MeterReport notice")
	}
}

func metricValue(t *testing.T, reg *prometheus.Registry, name string, want map[string]string) float64 {
	t.Helper()
	families, err := reg.Gather()
	if err != nil {
		t.Fatalf("Gather: %v", err)
	}
	for _, fam := range families {
		if fam.GetName() != name {
			continue
		}
		for _, m := range fam.GetMetric() {
			if labelsMatch(m.GetLabel(), want) {
				if g := m.GetGauge(); g != nil {
					return g.GetValue()
				}
				if c := m.GetCounter(); c != nil {
					return c.GetValue()
				}
			}
		}
	}
	return 0
}

func labelsMatch(pairs []*dto.LabelPair, want map[string]string) bool {
	if len(pairs) != len(want) {
		return false
	}
	for _, p := range pairs {
		if want[p.GetName()] != p.GetValue() {
			return false
		}
	}
	return true
}

func TestLinkQueueDepthAndDropsMetrics(t *testing.T) {
	reg := prometheus.NewRegistry()
	obs := Instrument(reg)

	// Verify queue depth increments on push, stays unchanged on merge, decrements on drain.
	q := newObservedFIFO(MaxQueued, func(urgent bool, delta int) {
		if urgent {
			obs.(QueueObserver).QueueDepth("out_urgent", delta)
			return
		}
		obs.(QueueObserver).QueueDepth("out", delta)
	})
	if err := q.push(&workerv1.Frame{Body: &workerv1.Frame_Changed{Changed: &workerv1.Changed{
		Objects: []*workerv1.Object{{Kind: "workspace", Id: "a"}},
	}}}, false); err != nil {
		t.Fatal(err)
	}
	if err := q.push(&workerv1.Frame{Body: &workerv1.Frame_Changed{Changed: &workerv1.Changed{
		Objects: []*workerv1.Object{{Kind: "workspace", Id: "b"}},
	}}}, false); err != nil {
		t.Fatal(err)
	}
	if got := metricValue(t, reg, "idekube_link_queue_depth", map[string]string{"queue": "out"}); got != 1 {
		t.Fatalf("merged queue depth = %v, want 1", got)
	}
	q.close()
	if got := metricValue(t, reg, "idekube_link_queue_depth", map[string]string{"queue": "out"}); got != 0 {
		t.Fatalf("closed queue depth = %v, want 0", got)
	}
	if err := q.push(&workerv1.Frame{Body: &workerv1.Frame_Changed{Changed: &workerv1.Changed{
		Objects: []*workerv1.Object{{Kind: "workspace", Id: "c"}},
	}}}, false); !errors.Is(err, ErrClosed) {
		t.Fatalf("push after close err = %v, want ErrClosed", err)
	}
	if got := metricValue(t, reg, "idekube_link_queue_depth", map[string]string{"queue": "out"}); got != 0 {
		t.Fatalf("queue depth after rejected closed push = %v, want 0", got)
	}

	// Verify oversized frame increments drop counter with reason="oversized".
	large := func(_ context.Context, _ *workerv1.Frame) (*workerv1.Frame, error) {
		return &workerv1.Frame{Body: &workerv1.Frame_Observation{Observation: &workerv1.Observation{
			Message: strings.Repeat("x", MaxFrame),
		}}}, nil
	}
	_, client := observed(t, large, large, obs, obs)
	if _, err := client.Call(t.Context(), command("huge")); err == nil {
		t.Fatal("expected oversized reply error")
	}
	if got := metricValue(t, reg, "idekube_link_drops_total", map[string]string{"queue": "out", "reason": "oversized"}); got < 1 {
		t.Fatalf("oversized drop counter = %v, want >= 1", got)
	}
}

func expectEqual(t *testing.T, got, want []string) {
	t.Helper()
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("got %v, want %v", got, want)
	}
}

// recorder observes requests only.
type recorder func(direction, kind string, took time.Duration, err error)

func (r recorder) Request(direction, kind string, took time.Duration, err error) {
	r(direction, kind, took, err)
}
func (recorder) Frame(string, string, int) {}
