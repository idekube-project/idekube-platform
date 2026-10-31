// Package iam is the identity module. So far it holds only the principal types that the API middleware needs.
package iam

import (
	"context"
	"net/http"

	"github.com/idekube-project/idekube-platform/internal/gen/idekube"
)

type PrincipalType string

const (
	PrincipalUser      PrincipalType = "USER"
	PrincipalService   PrincipalType = "SERVICE"
	PrincipalAnonymous PrincipalType = "ANONYMOUS"
)

type UserStatus string

const (
	UserStatusActive      UserStatus = "ACTIVE"
	UserStatusSuspended   UserStatus = "SUSPENDED"
	UserStatusDeactivated UserStatus = "DEACTIVATED"
)

type PrincipalResolver interface {
	// Resolve returns an anonymous principal, not an error, for an unauthenticated request.
	Resolve(ctx context.Context, r *http.Request) (Principal, error)
}

type Principal struct {
	Type PrincipalType
	// Kind is the credential kind of a service principal, the value a service declares as its principal; it is
	// unset for users.
	Kind idekube.Principal
	// ID is the userId or serviceIdentityId.
	ID        string
	SessionID string
	// Unrestricted is true for a session: it carries every permission of the user. Otherwise Scopes bounds the
	// permissions, and a credential without Scopes, such as a PAT whose scopes were not loaded, holds none.
	Unrestricted bool
	Scopes       []string
	Status       UserStatus
	// SubjectRef scopes a service identity, such as the shardId of an Agent credential.
	SubjectRef string
}
