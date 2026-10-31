package apiserver

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/protobuf/proto"

	"github.com/idekube-project/idekube-platform/internal/core/iam"
	"github.com/idekube-project/idekube-platform/internal/core/observability"
	"github.com/idekube-project/idekube-platform/internal/gen/idekube"
)

const rpcSystem = "connect_rpc"

// call is the per-RPC state the middleware steps share.
type call struct {
	policy    *policy
	info      *requestInfo
	principal iam.Principal
	request   proto.Message
	resource  Resource
	via       *Via
	// subject is set for service-principal RPCs; their handler must scope the request before answering.
	subject *subjectScope
}

func (s *Server) intercept(next connect.ServerFunc) connect.ServerFunc {
	return func(ctx context.Context, spec connect.Spec, stream connect.ServerStream) error {
		start := time.Now()
		p, ok := s.policies[spec.Procedure]
		if !ok {
			return NewError(connect.CodeUnimplemented, ReasonUnimplemented, "procedure not served", nil)
		}
		service, method, _ := strings.Cut(strings.TrimPrefix(p.procedure, "/"), "/")
		ctx, span := s.deps.Tracer.Start(ctx, strings.TrimPrefix(p.procedure, "/"),
			trace.WithSpanKind(trace.SpanKindServer),
			trace.WithAttributes(
				attribute.String("rpc.system", rpcSystem),
				attribute.String("rpc.service", service),
				attribute.String("rpc.method", method),
			))
		err := ToConnectError(ctx, s.serve(ctx, p, spec, next, stream))
		s.metrics.observe(p.procedure, err, time.Since(start))
		if err != nil {
			code := connect.CodeOf(err).String()
			span.SetAttributes(attribute.String("rpc.connect_rpc.error_code", code))
			span.SetStatus(codes.Error, code)
		}
		span.End()
		return err
	}
}

func (s *Server) serve(ctx context.Context, p *policy, spec connect.Spec, next connect.ServerFunc, stream connect.ServerStream) error {
	info := requestInfoFrom(ctx)
	if info == nil {
		return fmt.Errorf("apiserver: %s was served without the request context of Server.Handler", p.procedure)
	}
	c := &call{policy: p, info: info}
	principal, err := s.authenticate(ctx, p)
	if err != nil {
		return err
	}
	c.principal = principal
	ctx = context.WithValue(ctx, principalKey{}, principal)
	if principal.Type == iam.PrincipalUser {
		ctx = observability.WithUserID(ctx, principal.ID)
	}
	if p.principal != idekube.Principal_PRINCIPAL_UNSPECIFIED {
		c.subject = &subjectScope{procedure: p.procedure}
		ctx = context.WithValue(ctx, subjectScopeKey{}, c.subject)
		stream = &scopedStream{ServerStream: stream, scope: c.subject}
	}
	if ctx, stream, err = s.admit(ctx, c, stream); err != nil {
		s.recordOutcome(ctx, c, err)
		return err
	}
	if p.transactional {
		return s.serveWrite(ctx, c, spec, next, stream)
	}
	err = next(ctx, spec, stream)
	if err != nil {
		if mapped, _ := classify(err); mapped.Code() == connect.CodePermissionDenied {
			s.recordOutcome(ctx, c, err)
		}
	}
	return err
}

// admit reads the request, resolves its resource, and authorizes the authenticated principal. Its failures are
// audited by the caller.
func (s *Server) admit(ctx context.Context, c *call, stream connect.ServerStream) (context.Context, connect.ServerStream, error) {
	p := c.policy
	if p.singleRequest {
		request := p.input.New().Interface()
		if err := stream.Receive(request); err != nil {
			return ctx, nil, err
		}
		c.request = request
		stream = &receivedStream{ServerStream: stream, request: request}
	}
	if p.resource != nil {
		resource, err := p.resource.ResolveResource(ctx, c.request)
		if err != nil {
			return ctx, nil, err
		}
		c.resource = resource
		if resource.TeamID != "" {
			ctx = observability.WithTeamID(ctx, resource.TeamID)
		}
	}
	if err := s.authorize(ctx, c); err != nil {
		return ctx, nil, err
	}
	return ctx, stream, nil
}

// receivedStream hands the request the middleware already read to the handler.
type receivedStream struct {
	connect.ServerStream
	request  proto.Message
	consumed bool
}

func (r *receivedStream) Receive(msg any) error {
	if r.consumed {
		return r.ServerStream.Receive(msg)
	}
	target, ok := msg.(proto.Message)
	if !ok {
		return fmt.Errorf("apiserver: Receive into %T, not a proto message", msg)
	}
	r.consumed = true
	proto.Reset(target)
	proto.Merge(target, r.request)
	return nil
}

// capturingStream holds the response of a unary write until its transaction committed.
type capturingStream struct {
	connect.ServerStream
	response proto.Message
}

func (c *capturingStream) Send(msg any) error {
	if c.response != nil {
		return errors.New("apiserver: unary handler sent a second response")
	}
	response, ok := msg.(proto.Message)
	if !ok {
		return fmt.Errorf("apiserver: Send of %T, not a proto message", msg)
	}
	c.response = response
	return nil
}

// SendHeaders is deferred to the Send after commit, so a failed transaction can still report its error.
func (c *capturingStream) SendHeaders() error {
	return nil
}
