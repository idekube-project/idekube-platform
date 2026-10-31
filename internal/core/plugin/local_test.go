package plugin

import (
	"context"
	"errors"
	"io"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	fakev1 "github.com/idekube-project/idekube-platform/internal/core/plugin/plugintest/gen/idekube/plugin/fake/v1"
)

// The handler's Send blocks until the caller receives: a slow consumer throttles the builtin.
func TestLocalServerStreamAppliesBackPressure(t *testing.T) {
	var sent atomic.Int32
	stream := LocalServerStream(context.Background(), &fakev1.ListRequest{Count: 3},
		func(req *fakev1.ListRequest, server grpc.ServerStreamingServer[fakev1.ListResponse]) error {
			for i := range req.GetCount() {
				if err := server.Send(&fakev1.ListResponse{Index: i}); err != nil {
					return err
				}
				sent.Add(1)
			}
			return nil
		})
	time.Sleep(20 * time.Millisecond)
	if got := sent.Load(); got != 0 {
		t.Fatalf("handler sent %d messages nobody received", got)
	}
	for i := range int32(3) {
		msg, err := stream.Recv()
		if err != nil || msg.GetIndex() != i {
			t.Fatalf("Recv %d = %v, %v", i, msg, err)
		}
	}
	if _, err := stream.Recv(); !errors.Is(err, io.EOF) {
		t.Fatalf("Recv after the handler returned = %v, want io.EOF", err)
	}
}

func TestLocalServerStreamDeliversHandlerErrorAfterMessages(t *testing.T) {
	failure := status.Error(codes.DataLoss, "torn")
	stream := LocalServerStream(context.Background(), &fakev1.ListRequest{},
		func(_ *fakev1.ListRequest, server grpc.ServerStreamingServer[fakev1.ListResponse]) error {
			if err := server.Send(&fakev1.ListResponse{Index: 7}); err != nil {
				return err
			}
			return failure
		})
	if msg, err := stream.Recv(); err != nil || msg.GetIndex() != 7 {
		t.Fatalf("Recv = %v, %v", msg, err)
	}
	for range 2 {
		if _, err := stream.Recv(); !errors.Is(err, failure) {
			t.Fatalf("Recv = %v, want the handler's error", err)
		}
	}
}

// Canceling the caller's context unblocks both sides, even when the handler ignores its context.
func TestLocalStreamHonoursCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	release := make(chan struct{})
	defer close(release)
	handlerErr := make(chan error, 1)
	stream := LocalServerStream(ctx, &fakev1.ListRequest{},
		func(_ *fakev1.ListRequest, server grpc.ServerStreamingServer[fakev1.ListResponse]) error {
			<-release
			err := server.Send(&fakev1.ListResponse{})
			handlerErr <- err
			return err
		})
	received := make(chan error, 1)
	go func() {
		_, err := stream.Recv()
		received <- err
	}()
	cancel()
	if err := <-received; status.Code(err) != codes.Canceled {
		t.Fatalf("Recv = %v, want CANCELED", err)
	}
	release <- struct{}{}
	if err := <-handlerErr; status.Code(err) != codes.Canceled {
		t.Fatalf("handler Send after cancellation = %v, want CANCELED", err)
	}
}

func TestLocalClientStream(t *testing.T) {
	stream := LocalClientStream(context.Background(),
		func(server grpc.ClientStreamingServer[fakev1.UploadRequest, fakev1.UploadResponse]) error {
			var size int64
			for {
				req, err := server.Recv()
				if errors.Is(err, io.EOF) {
					server.SetTrailer(metadata.Pairs("chunks", "2"))
					return server.SendAndClose(&fakev1.UploadResponse{Size: size})
				}
				if err != nil {
					return err
				}
				size += int64(len(req.GetChunk()))
			}
		})
	for _, chunk := range []string{"ab", "c"} {
		if err := stream.SendMsg(&fakev1.UploadRequest{Chunk: []byte(chunk)}); err != nil {
			t.Fatal(err)
		}
	}
	if err := stream.CloseSend(); err != nil {
		t.Fatal(err)
	}
	if err := stream.Send(&fakev1.UploadRequest{}); err == nil {
		t.Fatal("Send after CloseSend succeeded")
	}
	var res fakev1.UploadResponse
	if err := stream.RecvMsg(&res); err != nil || res.GetSize() != 3 {
		t.Fatalf("RecvMsg = %v, %v; want size 3", &res, err)
	}
	if got := stream.Trailer().Get("chunks"); len(got) != 1 || got[0] != "2" {
		t.Fatalf("trailer = %v", stream.Trailer())
	}
}

func TestLocalClientStreamWithoutResponseIsAnError(t *testing.T) {
	stream := LocalClientStream(context.Background(),
		func(grpc.ClientStreamingServer[fakev1.UploadRequest, fakev1.UploadResponse]) error { return nil })
	if _, err := stream.CloseAndRecv(); status.Code(err) != codes.Internal {
		t.Fatalf("CloseAndRecv = %v, want INTERNAL", err)
	}
}

func TestLocalBidiStream(t *testing.T) {
	stream := LocalBidiStream(context.Background(),
		func(server grpc.BidiStreamingServer[fakev1.ExchangeRequest, fakev1.ExchangeResponse]) error {
			if err := server.SetHeader(metadata.Pairs("echo", "on")); err != nil {
				return err
			}
			for {
				var req fakev1.ExchangeRequest
				if err := server.RecvMsg(&req); errors.Is(err, io.EOF) {
					return nil
				} else if err != nil {
					return err
				}
				if err := server.SendMsg(&fakev1.ExchangeResponse{Text: req.GetText()}); err != nil {
					return err
				}
			}
		})
	if err := stream.Send(&fakev1.ExchangeRequest{Text: "x"}); err != nil {
		t.Fatal(err)
	}
	var res fakev1.ExchangeResponse
	if err := stream.RecvMsg(&res); err != nil || res.GetText() != "x" {
		t.Fatalf("RecvMsg = %v, %v", &res, err)
	}
	if header, err := stream.Header(); err != nil || header.Get("echo")[0] != "on" {
		t.Fatalf("Header = %v, %v", header, err)
	}
	if err := stream.CloseSend(); err != nil {
		t.Fatal(err)
	}
	if _, err := stream.Recv(); !errors.Is(err, io.EOF) {
		t.Fatalf("Recv after CloseSend = %v, want io.EOF", err)
	}
	if err := stream.SendMsg(&fakev1.ListRequest{}); status.Code(err) != codes.Internal {
		t.Fatalf("SendMsg of the wrong type = %v, want INTERNAL", err)
	}
}

func TestCopyMessageNeedsMatchingProtoMessages(t *testing.T) {
	src := &fakev1.CallRequest{Payload: "p"}
	var dst fakev1.CallRequest
	if err := copyMessage(&dst, src); err != nil || !proto.Equal(&dst, src) {
		t.Fatalf("copyMessage = %v, %v", &dst, err)
	}
	var plain struct{}
	if err := copyMessage(&plain, src); err == nil {
		t.Fatal("copyMessage into a non-message succeeded")
	}
	if err := copyMessage(&fakev1.ListResponse{}, src); err == nil {
		t.Fatal("copyMessage into another message type succeeded")
	}
}
