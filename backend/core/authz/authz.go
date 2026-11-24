// Package authz is permission-based authorization. A role is nothing but a set
// of permissions, and a person holds any number of roles.
//
// Modules declare the permissions they check and grant them to the built-in
// roles; routes ask for a permission, never a role. Custom roles are rows that
// bundle permissions from the same catalog, so adding a role is a data change.
package authz

import (
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
)

const (
	All        = "*"
	SuperAdmin = "super_admin"
	// Every account holds it.
	Default = "user"
)

// Builtin are the roles that ship with the platform, in the order they are listed.
var Builtin = []string{SuperAdmin, "admin", "operator", "monitor", "hr", "template_reviewer", "auditor", "billing_admin", Default}

// Permission is one capability a route may require.
type Permission struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

var (
	mu      sync.RWMutex
	catalog = map[string]Permission{}
	grants  = map[string]map[string]bool{SuperAdmin: {All: true}}
)

// Declare adds permissions to the catalog; at assembly only.
func Declare(permissions ...Permission) {
	mu.Lock()
	defer mu.Unlock()
	for _, p := range permissions {
		catalog[p.Name] = p
	}
}

// Catalog lists every declared permission by name.
func Catalog() []Permission {
	mu.RLock()
	defer mu.RUnlock()
	out := make([]Permission, 0, len(catalog))
	for _, name := range slices.Sorted(maps.Keys(catalog)) {
		out = append(out, catalog[name])
	}
	return out
}

func Known(permission string) bool {
	mu.RLock()
	defer mu.RUnlock()
	_, ok := catalog[permission]
	return ok || permission == All
}

// Grant adds permissions to a built-in role; at assembly only.
func Grant(role string, permissions ...string) {
	mu.Lock()
	defer mu.Unlock()
	if grants[role] == nil {
		grants[role] = map[string]bool{}
	}
	for _, p := range permissions {
		grants[role][p] = true
	}
}

func IsBuiltin(role string) bool {
	return slices.Contains(Builtin, role)
}

// PermissionsOf lists what a built-in role grants, sorted.
func PermissionsOf(role string) []string {
	mu.RLock()
	defer mu.RUnlock()
	return slices.Sorted(maps.Keys(grants[role]))
}

// Granting lists the built-in roles that grant a permission, sorted.
func Granting(permission string) []string {
	mu.RLock()
	defer mu.RUnlock()
	var roles []string
	for role, granted := range grants {
		if granted[permission] || granted[All] {
			roles = append(roles, role)
		}
	}
	slices.Sort(roles)
	return roles
}

// Principal is who a request acts for, with what its roles grant.
type Principal struct {
	ID       uuid.UUID
	Username string
	Roles    []string
	// The sign-in session the request belongs to; empty for an API token.
	Session string
	// Who acts as the account, if someone does.
	Impersonator *Impersonator
	permissions  map[string]bool
}

// Impersonator is someone acting as another account, with its permissions,
// until a time; what they do is recorded as theirs too.
type Impersonator struct {
	ID       uuid.UUID
	Username string
	Until    time.Time
}

// NewPrincipal resolves roles to permissions; custom holds the permissions
// of the custom roles among them.
func NewPrincipal(id uuid.UUID, username string, roles []string, custom map[string][]string) *Principal {
	p := &Principal{ID: id, Username: username, Roles: roles, permissions: map[string]bool{}}
	for _, role := range roles {
		granted := custom[role]
		if IsBuiltin(role) {
			granted = PermissionsOf(role)
		}
		for _, permission := range granted {
			p.permissions[permission] = true
		}
	}
	return p
}

func (p *Principal) Can(permission string) bool {
	return p.permissions[All] || p.permissions[permission]
}

// Covers reports whether p holds every one of permissions, i.e. may hand them out.
func (p *Principal) Covers(permissions []string) bool {
	for _, permission := range permissions {
		if !p.Can(permission) {
			return false
		}
	}
	return true
}

// Permissions lists what p may do, sorted; ["*"] for a super administrator.
func (p *Principal) Permissions() []string {
	if p.permissions[All] {
		return []string{All}
	}
	return slices.Sorted(maps.Keys(p.permissions))
}
