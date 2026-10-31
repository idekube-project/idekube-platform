// Package iam is the identity module. So far it holds only the principal types that the API middleware needs.
package iam

import (
	"context"
	"net/http"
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
	// ID is the userId or serviceIdentityId.
	ID        string
	SessionID string
	// Scopes is non-empty for PATs and service identities; nil means unrestricted (a session).
	Scopes []string
	Status UserStatus
	// SubjectRef scopes a service identity, such as the shardId of an Agent credential.
	SubjectRef string
}
