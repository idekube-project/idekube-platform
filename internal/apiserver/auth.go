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
	if principal.Type == iam.PrincipalAnonymous {
		return iam.Principal{}, errUnauthenticated()
	}
	if err := validatePrincipal(principal); err != nil {
		return iam.Principal{}, fmt.Errorf("apiserver: principal resolver returned %w", err)
	}
	return principal, nil
}

func validatePrincipal(principal iam.Principal) error {
	switch {
	case principal.Type != iam.PrincipalUser && principal.Type != iam.PrincipalService:
		return fmt.Errorf("unknown principal type %q", principal.Type)
	case principal.ID == "":
		return fmt.Errorf("a %s principal without an ID", principal.Type)
	case principal.Type == iam.PrincipalUser && principal.Kind != idekube.Principal_PRINCIPAL_UNSPECIFIED:
		return fmt.Errorf("user principal %s with service principal kind %s", principal.ID, principal.Kind)
	case principal.Unrestricted && len(principal.Scopes) > 0:
		return fmt.Errorf("principal %s that is both unrestricted and limited to scopes", principal.ID)
	}
	return nil
}

func (s *Server) authorize(ctx context.Context, c *call) error {
	if c.policy.principal != idekube.Principal_PRINCIPAL_UNSPECIFIED {
		return s.authorizeService(c)
	}
	return s.authorizeUser(ctx, c)
}

// authorizeService admits only a credential of the service's declared principal kind, even when one resolver serves
// several kinds.
func (s *Server) authorizeService(c *call) error {
	if c.principal.Type != iam.PrincipalService || c.principal.Kind != c.policy.principal {
		return deny(ReasonPermissionDenied)
	}
	if c.principal.SubjectRef == "" {
		return fmt.Errorf("apiserver: %s principal %s has no subjectRef", c.policy.principal, c.principal.ID)
	}
	return nil
}

// authorizeUser denies by default: only an ACTIVE user within its credential's scopes passes, through an IMPLICIT
// permission or an Authorizer that allows.
func (s *Server) authorizeUser(ctx context.Context, c *call) error {
	principal, permission := c.principal, c.policy.permission
	if principal.Type != iam.PrincipalUser {
		return deny(ReasonPermissionDenied)
	}
	switch principal.Status {
	case iam.UserStatusActive:
	case iam.UserStatusSuspended:
		return deny(ReasonUserSuspended)
	case iam.UserStatusDeactivated:
		return deny(ReasonUserDeactivated)
	default:
		return deny(ReasonPermissionDenied)
	}
	if !principal.Unrestricted && !slices.Contains(principal.Scopes, permission) {
		return deny(ReasonScopeInsufficient)
	}
	if isImplicit(permission) {
		return nil
	}
	if s.deps.Authorizer == nil {
		return deny(ReasonPermissionDenied)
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
		return deny(reason)
	}
	return nil
}

func deny(reason string) error {
	return NewError(connect.CodePermissionDenied, reason, "permission denied", nil)
}

// recordOutcome records the DENIED or FAILURE event of a failed RPC in its own transaction, after the RPC transaction
// (if any) rolled back. The RPC fails the same way even when the audit event cannot be recorded; that failure is
// logged.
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
