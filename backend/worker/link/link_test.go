package link

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
)

// pair connects two links over a real WebSocket: the server end answers with
// serve, the client end with client.
func pair(t *testing.T, serve, client Handler) (*Conn, *Conn) {
	t.Helper()
	accepted := make(chan *Conn, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		c := New(context.Background(), ws, serve, slog.Default())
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
	dialed := New(context.Background(), ws, client, slog.Default())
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
		Body: &workerv1.Command_DeleteWorkspace{DeleteWorkspace: id},
	}}}
}

func TestRequestsAreAnsweredInEitherDirectionAndInterleave(t *testing.T) {
	answer := func(_ context.Context, in *workerv1.Frame) (*workerv1.Frame, error) {
		id := in.GetCommand().GetDeleteWorkspace()
		if id == "slow" {
			time.Sleep(100 * time.Millisecond)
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
	// The quick request is not held up by the slow one before it.
	reply, err := server.Call(ctx, command("quick"))
	if err != nil || reply.GetObservation().GetPhase() != workerv1.Phase_PHASE_ABSENT {
		t.Fatalf("got %v, %v", reply, err)
	}
	select {
	case err := <-slow:
		t.Errorf("the slow request finished first: %v", err)
	default:
	}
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
	_, err := server.Call(ctx, &workerv1.Frame{Body: &workerv1.Frame_Sweep{Sweep: &workerv1.Sweep{}}})
	if _, ok := errors.AsType[RemoteError](err); !ok {
		t.Fatalf("got %v", err)
	}
}

func TestCallsFailWhenTheLinkEnds(t *testing.T) {
	block := make(chan struct{})
	defer close(block)
	hang := func(ctx context.Context, _ *workerv1.Frame) (*workerv1.Frame, error) {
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
	time.Sleep(50 * time.Millisecond)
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
	stopped := make(chan struct{})
	wait := func(ctx context.Context, _ *workerv1.Frame) (*workerv1.Frame, error) {
		<-ctx.Done()
		close(stopped)
		return nil, ctx.Err()
	}
	_, client := pair(t, wait, wait)
	go func() { _, _ = client.Call(t.Context(), command("abc")) }()
	time.Sleep(50 * time.Millisecond)
	client.Close(websocket.StatusGoingAway, "bye")
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("the handler kept running on a closed link")
	}
}
