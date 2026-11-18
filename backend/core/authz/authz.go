// Package authz is permission-based authorization. A role is nothing but a set
// of permissions.
//
// Modules contribute their grants; routes ask for a permission, never a role,
// so adding a role later is a data change.
package authz

import (
	"slices"
	"sync"

	"github.com/google/uuid"
)

const (
	All        = "*"
	SuperAdmin = "super_admin"
)

var (
	mu     sync.RWMutex
	grants = map[string]map[string]bool{SuperAdmin: {All: true}}
)

// Grant adds permissions to role. Grants are only ever added, at assembly.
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

func Roles() []string {
	mu.RLock()
	defer mu.RUnlock()
	roles := make([]string, 0, len(grants))
	for role := range grants {
		roles = append(roles, role)
	}
	slices.Sort(roles)
	return roles
}

// PermissionsOf lists what role grants, sorted; unknown roles grant nothing.
func PermissionsOf(role string) []string {
	mu.RLock()
	defer mu.RUnlock()
	permissions := make([]string, 0, len(grants[role]))
	for p := range grants[role] {
		permissions = append(permissions, p)
	}
	slices.Sort(permissions)
	return permissions
}

func Allows(role, permission string) bool {
	mu.RLock()
	defer mu.RUnlock()
	return grants[role][All] || grants[role][permission]
}

// Principal is who a request acts for.
type Principal struct {
	ID       uuid.UUID
	Username string
	Role     string
}

func (p *Principal) Can(permission string) bool {
	return Allows(p.Role, permission)
}
