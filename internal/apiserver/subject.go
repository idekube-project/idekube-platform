package apiserver

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"connectrpc.com/connect/v2"

	"github.com/idekube-project/idekube-platform/internal/core/iam"
)

// RequireSubject is the hook through which handlers of service-principal RPCs scope a request to the credential's
// subjectRef: it fails with PERMISSION_DENIED/SHARD_MISMATCH unless the caller is a service principal whose
// subjectRef equals the subject the request names or touches. A service-principal RPC answers only after its handler
// called RequireSubject successfully or SubjectNotRequired.
func RequireSubject(ctx context.Context, subjectRef string) error {
	principal, ok := PrincipalFrom(ctx)
	if !ok || principal.Type != iam.PrincipalService || principal.SubjectRef == "" {
		return NewError(connect.CodePermissionDenied, ReasonPermissionDenied, "a service principal is required", nil)
	}
	if subjectRef == "" || principal.SubjectRef != subjectRef {
		return NewError(connect.CodePermissionDenied, ReasonShardMismatch, "the request is outside the credential's subject", nil)
	}
	if scope, ok := ctx.Value(subjectScopeKey{}).(*subjectScope); ok {
		scope.mark()
	}
	return nil
}

// SubjectNotRequired declares that the handler of a service-principal RPC deliberately serves the request without
// scoping it to the credential's subjectRef.
func SubjectNotRequired(ctx context.Context) error {
	scope, ok := ctx.Value(subjectScopeKey{}).(*subjectScope)
	if !ok {
		return errors.New("apiserver: SubjectNotRequired outside a service-principal RPC")
	}
	scope.mark()
	return nil
}

type subjectScopeKey struct{}

// subjectScope records whether the handler of a service-principal RPC scoped its request. The handler's goroutines
// share it, so scoped is guarded by mu.
type subjectScope struct {
	procedure string
	mu        sync.Mutex
	scoped    bool
}

func (s *subjectScope) mark() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.scoped = true
}

// check fails a response of a handler that never scoped its request; it is nil for user RPCs, which have no scope.
func (s *subjectScope) check() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.scoped {
		return fmt.Errorf("apiserver: the handler of %s answered without RequireSubject or SubjectNotRequired", s.procedure)
	}
	return nil
}

// scopedStream holds back every response of a service-principal RPC until its handler scoped the request.
type scopedStream struct {
	connect.ServerStream
	scope *subjectScope
}

func (s *scopedStream) Send(msg any) error {
	if err := s.scope.check(); err != nil {
		return err
	}
	return s.ServerStream.Send(msg)
}
