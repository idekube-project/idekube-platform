package apiserver_test

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"

	"github.com/idekube-project/idekube-platform/internal/apiserver"
	apitestv1 "github.com/idekube-project/idekube-platform/internal/apitest/gen/idekube/apitest/v1"
	"github.com/idekube-project/idekube-platform/internal/core/db"
	"github.com/idekube-project/idekube-platform/internal/core/observability"
	"github.com/idekube-project/idekube-platform/internal/gen/idekube"
)

// INV-IAM-006: a service accepts only the credential kind it declares, even from a resolver that serves several kinds.
func TestServicePrincipalKindMustMatch(t *testing.T) {
	e := newEnv(t).start()
	_, err := e.agentClient().ReportExample(callContext(t.Context(), tokenRegistration), &apitestv1.ReportExampleRequest{ShardId: shardA, ExampleId: "ex-1"})
	requireCode(t, err, connect.CodePermissionDenied, apiserver.ReasonPermissionDenied)
	audit, writes, _ := e.mem.snapshot()
	if len(writes) != 0 {
		t.Errorf("writes = %v, want none from a registration token", writes)
	}
	if denied := eventsWith(audit, observability.OutcomeDenied); len(denied) != 1 || denied[0].Actor.ID != agents()[tokenRegistration].ID {
		t.Errorf("audit = %+v, want one DENIED event of the registration token", audit)
	}
}

// reportHandler serves ReportExample with a configurable subject check.
type reportHandler struct {
	runner db.TxRunner
	scope  func(ctx context.Context, req *apitestv1.ReportExampleRequest) error
}

func (h *reportHandler) ReportExample(ctx context.Context, req *apitestv1.ReportExampleRequest) (*apitestv1.ReportExampleResponse, error) {
	if err := h.scope(ctx, req); err != nil {
		return nil, err
	}
	err := h.runner.InTx(ctx, db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
		return writeExample(ctx, tx, req.GetExampleId(), "reported")
	})
	if err != nil {
		return nil, err
	}
	return &apitestv1.ReportExampleResponse{ExampleId: req.GetExampleId()}, nil
}

// INV-IAM-006: a service-principal RPC answers only after its handler scoped the request to the credential's subject or
// declared that it needs no subject; otherwise its response becomes a logged internal error and its write rolls back.
func TestServicePrincipalHandlerMustScopeTheRequest(t *testing.T) {
	tests := map[string]struct {
		scope   func(ctx context.Context, req *apitestv1.ReportExampleRequest) error
		allowed bool
	}{
		"no subject check": {scope: func(context.Context, *apitestv1.ReportExampleRequest) error { return nil }},
		"ignored subject mismatch": {scope: func(ctx context.Context, _ *apitestv1.ReportExampleRequest) error {
			if err := apiserver.RequireSubject(ctx, "shard-b"); err == nil {
				return errors.New("RequireSubject accepted another shard")
			}
			return nil
		}},
		"declared without subject": {scope: func(ctx context.Context, _ *apitestv1.ReportExampleRequest) error {
			return apiserver.SubjectNotRequired(ctx)
		}, allowed: true},
		"scoped": {scope: func(ctx context.Context, req *apitestv1.ReportExampleRequest) error {
			return apiserver.RequireSubject(ctx, req.GetShardId())
		}, allowed: true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			joining, err := apiserver.NewJoiningTxRunner(e.mem)
			if err != nil {
				t.Fatal(err)
			}
			e.agentImpl = &reportHandler{runner: joining, scope: tt.scope}
			e.start()
			_, err = e.agentClient().ReportExample(callContext(t.Context(), tokenAgent), &apitestv1.ReportExampleRequest{ShardId: shardA, ExampleId: "ex-1"})
			audit, writes, _ := e.mem.snapshot()
			if tt.allowed {
				if err != nil || len(writes) != 1 || len(eventsWith(audit, observability.OutcomeSuccess)) != 1 {
					t.Fatalf("ReportExample = %v, writes %v, audit %+v; want the write and its SUCCESS event", err, writes, audit)
				}
				return
			}
			requireCode(t, err, connect.CodeInternal, apiserver.ReasonInternal)
			if len(writes) != 0 || len(eventsWith(audit, observability.OutcomeSuccess)) != 0 || len(eventsWith(audit, observability.OutcomeFailure)) != 1 {
				t.Errorf("writes %v, audit %+v; want the write rolled back and one FAILURE event", writes, audit)
			}
			if !strings.Contains(e.logs.String(), "answered without RequireSubject or SubjectNotRequired") {
				t.Errorf("the unscoped response was not logged:\n%s", e.logs)
			}
		})
	}
	if err := apiserver.SubjectNotRequired(t.Context()); err == nil {
		t.Error("SubjectNotRequired outside a service-principal RPC succeeded")
	}
}

// The subject check also holds back the responses of service-principal reads and streams, which have no transaction.
func TestServicePrincipalReadsAndStreamsMustScopeTheRequest(t *testing.T) {
	send := func(scoped bool, count int) connect.ServerFunc {
		return func(ctx context.Context, _ connect.Spec, stream connect.ServerStream) error {
			var req apitestv1.GetExampleRequest
			if err := stream.Receive(&req); err != nil {
				return err
			}
			if scoped {
				if err := apiserver.RequireSubject(ctx, shardA); err != nil {
					return err
				}
			}
			for range count {
				if err := stream.Send(&apitestv1.GetExampleResponse{Example: &apitestv1.Example{Id: req.GetExampleId()}}); err != nil {
					return err
				}
			}
			return nil
		}
	}
	tests := map[string]struct {
		streaming, scoped bool
	}{
		"unscoped read":   {},
		"scoped read":     {scoped: true},
		"unscoped stream": {streaming: true},
		"scoped stream":   {streaming: true, scoped: true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			count := 1
			if tt.streaming {
				count = 2
			}
			service := dynamicService(t, dynamicMethod{name: "WatchReports", principal: idekube.Principal_AGENT, serverStreaming: tt.streaming, readOnly: true, handler: send(tt.scoped, count)})
			e.extra = []apiserver.Service{service}
			e.start()
			received, err := receiveAll(callContext(t.Context(), tokenAgent), e.dynamicClient(), methodSpec(service.Descriptor.Methods().Get(0)))
			if !tt.scoped {
				requireCode(t, err, connect.CodeInternal, apiserver.ReasonInternal)
				if received != 0 {
					t.Errorf("received %d responses of an unscoped handler", received)
				}
				return
			}
			if err != nil || received != count {
				t.Fatalf("received %d responses, %v; want %d", received, err, count)
			}
		})
	}
}

func receiveAll(ctx context.Context, client *connect.Client, spec connect.Spec) (int, error) {
	req := &apitestv1.GetExampleRequest{ExampleId: "ex-1"}
	if spec.StreamType == connect.StreamTypeUnary {
		if err := client.CallUnary(ctx, spec, req, &apitestv1.GetExampleResponse{}); err != nil {
			return 0, err
		}
		return 1, nil
	}
	stream, err := client.CallServerStream(ctx, spec, req)
	if err != nil {
		return 0, err
	}
	var received int
	for {
		err := stream.Receive(&apitestv1.GetExampleResponse{})
		if errors.Is(err, io.EOF) {
			return received, nil
		}
		if err != nil {
			return received, err
		}
		received++
	}
}

// The replay of a service-principal write returns the response its scoped handler stored for the same request.
func TestServicePrincipalReplayNeedsNoNewSubjectCheck(t *testing.T) {
	e := newEnv(t).start()
	req := &apitestv1.ReportExampleRequest{ShardId: shardA, ExampleId: "ex-1"}
	for range 2 {
		res, err := e.agentClient().ReportExample(callContext(t.Context(), tokenAgent, apiserver.HeaderIdempotencyKey, "key-1"), req)
		if err != nil || res.GetExampleId() != "ex-1" {
			t.Fatalf("ReportExample = %v, %v", res, err)
		}
	}
	if _, writes, _ := e.mem.snapshot(); len(writes) != 1 {
		t.Errorf("writes = %v, want the handler to run once", writes)
	}
}
