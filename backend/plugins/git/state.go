package git

import (
	"github.com/idekube-project/idekube-platform/backend/plugins/git/store"
)

// AuthKind distinguishes static personal access tokens from OAuth accounts.
type AuthKind string

const (
	AuthPAT   AuthKind = "pat"
	AuthOAuth AuthKind = "oauth"
)

// AccountStatus is the explicit lifecycle state of a git_accounts row.
type AccountStatus string

const (
	StatusActive         AccountStatus = "active"
	StatusReauthRequired AccountStatus = "reauth_required"
	StatusRevoking       AccountStatus = "revoking"
)

func (a AccountStatus) CanProvideCredentials() bool {
	return a == StatusActive
}

func authKindOf(a store.GitAccount) AuthKind {
	if a.AuthKind != "" {
		return AuthKind(a.AuthKind)
	}
	if a.Provider != "" {
		return AuthOAuth
	}
	return AuthPAT
}
