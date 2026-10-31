package apiserver

import (
	"context"
	"fmt"
	"slices"

	"connectrpc.com/connect/v2"

	"github.com/idekube-project/idekube-platform/internal/core/iam"
	"github.com/idekube-project/idekube-platform/internal/core/observability"
	"github.com/idekube-project/idekube-platform/internal/gen/idekube"
)

type principalKey struct{}

// PrincipalFrom returns the authenticated principal of the RPC that ctx belongs to.
func PrincipalFrom(ctx context.Context) (iam.Principal, bool) {
	principal, ok := ctx.Value(principalKey{}).(iam.Principal)
	return principal, ok
}

// RequireSubject is the hook through which handlers of service-principal RPCs scope a request to the credential's
// subjectRef: it fails with PERMISSION_DENIED/SHARD_MISMATCH unless the caller is a service principal whose
// subjectRef equals the subject the request names or touches.
func RequireSubject(ctx context.Context, subjectRef string) error {
	principal, ok := PrincipalFrom(ctx)
	if !ok || principal.Type != iam.PrincipalService || principal.SubjectRef == "" {
		return NewError(connect.CodePermissionDenied, ReasonPermissionDenied, "a service principal is required", nil)
	}
	if subjectRef == "" || principal.SubjectRef != subjectRef {
		return NewError(connect.CodePermissionDenied, ReasonShardMismatch, "the request is outside the credential's subject", nil)
	}
	return nil
}

func errUnauthenticated() error {
	return NewError(connect.CodeUnauthenticated, ReasonUnauthenticated, "authentication required", nil)
}

// authenticate resolves the principal with the resolver of the RPC's declared principal kind, so a credential of
// another kind never authenticates it.
func (s *Server) authenticate(ctx context.Context, p *policy) (iam.Principal, error) {
	resolver := s.deps.Users
	if p.principal != idekube.Principal_PRINCIPAL_UNSPECIFIED {
		resolver = s.deps.ServicePrincipals[p.principal]
	}
	if resolver == nil {
		return iam.Principal{}, errUnauthenticated()
	}
	principal, err := resolver.Resolve(ctx, requestInfoFrom(ctx).authRequest)
	if err != nil {
		return iam.Principal{}, err
	}
	switch principal.Type {
	case iam.PrincipalAnonymous:
		return iam.Principal{}, errUnauthenticated()
	case iam.PrincipalUser, iam.PrincipalService:
		if principal.ID == "" {
			return iam.Principal{}, fmt.Errorf("apiserver: principal resolver returned a %s principal without an ID", principal.Type)
		}
		return principal, nil
	}
	return iam.Principal{}, fmt.Errorf("apiserver: principal resolver returned unknown principal type %q", principal.Type)
}

func (s *Server) authorize(ctx context.Context, c *call) error {
	if c.policy.principal != idekube.Principal_PRINCIPAL_UNSPECIFIED {
		return s.authorizeService(ctx, c)
	}
	return s.authorizeUser(ctx, c)
}

func (s *Server) authorizeService(ctx context.Context, c *call) error {
	if c.principal.Type != iam.PrincipalService {
		return s.deny(ctx, c, ReasonPermissionDenied)
	}
	if c.principal.SubjectRef == "" {
		return fmt.Errorf("apiserver: %s principal %s has no subjectRef", c.policy.principal, c.principal.ID)
	}
	return nil
}

// authorizeUser denies by default: only an ACTIVE user within its PAT scopes passes, through an IMPLICIT permission
// or an Authorizer that allows.
func (s *Server) authorizeUser(ctx context.Context, c *call) error {
	principal, permission := c.principal, c.policy.permission
	if principal.Type != iam.PrincipalUser {
		return s.deny(ctx, c, ReasonPermissionDenied)
	}
	switch principal.Status {
	case iam.UserStatusActive:
	case iam.UserStatusSuspended:
		return s.deny(ctx, c, ReasonUserSuspended)
	case iam.UserStatusDeactivated:
		return s.deny(ctx, c, ReasonUserDeactivated)
	default:
		return s.deny(ctx, c, ReasonPermissionDenied)
	}
	if principal.Scopes != nil && !slices.Contains(principal.Scopes, permission) {
		return s.deny(ctx, c, ReasonScopeInsufficient)
	}
	if isImplicit(permission) {
		return nil
	}
	if s.deps.Authorizer == nil {
		return s.deny(ctx, c, ReasonPermissionDenied)
	}
	decision, err := s.deps.Authorizer.Authorize(ctx, principal, permission, c.resource)
	if err != nil {
		return fmt.Errorf("apiserver: authorize %s: %w", permission, err)
	}
	c.via = decision.Via
	if !decision.Allowed {
		reason := decision.Reason
		if reason == "" {
			reason = ReasonPermissionDenied
		}
		return s.deny(ctx, c, reason)
	}
	return nil
}

// deny records the DENIED audit event in its own transaction and returns PERMISSION_DENIED. The denial stands even
// when the audit event cannot be recorded; that failure is logged.
func (s *Server) deny(ctx context.Context, c *call, reason string) error {
	err := NewError(connect.CodePermissionDenied, reason, "permission denied", nil)
	s.recordOutcome(ctx, c, err)
	return err
}

// recordOutcome records the DENIED or FAILURE event of a failed RPC in its own transaction, after the RPC transaction
// (if any) rolled back.
func (s *Server) recordOutcome(ctx context.Context, c *call, rpcErr error) {
	mapped, _ := classify(rpcErr)
	outcome := observability.OutcomeFailure
	if code := mapped.Code(); code == connect.CodePermissionDenied || code == connect.CodeUnauthenticated {
		outcome = observability.OutcomeDenied
	}
	details := c.authorizationDetails()
	details["code"] = mapped.Code().String()
	if reason := ErrorReason(mapped); reason != "" {
		details["reason"] = reason
	}
	if err := s.recordAlone(ctx, s.auditEvent(ctx, c, outcome, details)); err != nil {
		observability.Logger(ctx).Error("audit event of a failed RPC not recorded", observability.FieldError, err)
	}
}

func (c *call) authorizationDetails() map[string]any {
	details := map[string]any{}
	if c.policy.permission != "" {
		details["permission"] = c.policy.permission
	} else {
		details["principal"] = c.policy.principal.String()
	}
	if c.via != nil {
		details["via"] = *c.via
	}
	return details
}
