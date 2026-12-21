// Package authz is permission-based authorization. A role is nothing but a set
// of permissions, and a person holds any number of roles.
//
// Modules declare the permissions they check and grant them to the built-in
// roles; routes ask for a permission, never a role. Custom roles are rows that
// bundle permissions from the same catalog, so adding a role is a data change.
package authz

import (
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

const (
	All        = "*"
	SuperAdmin = "super_admin"
	// Every account holds it.
	Default = "user"
	// AnyScope marks a route as accessible to any valid scoped API token.
	AnyScope = "*"
)

// DomainScope is a resource capability scope an API token may restrict itself
// to, declared by the module or plugin that owns the resource.
type DomainScope struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// DomainScopes are the built-in resource capability scopes an API token may
// restrict itself to, orthogonal to the cross-team administrative permissions
// in Catalog. Modules and plugins may declare additional scopes via
// DeclareScopes (wired through module.Module.DomainScopes).
var DomainScopes = []string{
	"workspaces:read", "workspaces:write",
	"volumes:read", "volumes:write",
	"clusters:read", "clusters:write",
	"templates:read", "templates:write",
	"teams:read", "teams:write",
	"account:read", "account:write",
}

func init() {
	for _, s := range DomainScopes {
		domainScopes[s] = DomainScope{Name: s}
	}
}

// DeclareScopes adds resource capability scopes to the registry; at assembly only.
func DeclareScopes(scopes ...DomainScope) {
	mu.Lock()
	defer mu.Unlock()
	for _, s := range scopes {
		if s.Name == "" {
			continue
		}
		domainScopes[s.Name] = s
	}
}

// AllDomainScopes returns every built-in and module-declared domain scope name, sorted.
func AllDomainScopes() []string {
	mu.RLock()
	defer mu.RUnlock()
	seen := make(map[string]bool, len(domainScopes)+len(DomainScopes))
	out := make([]string, 0, len(domainScopes)+len(DomainScopes))
	for _, name := range DomainScopes {
		if !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	for name := range domainScopes {
		if !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

// DomainScopeCatalog lists every declared domain scope by name.
func DomainScopeCatalog() []DomainScope {
	mu.RLock()
	defer mu.RUnlock()
	out := make([]DomainScope, 0, len(domainScopes))
	for _, name := range slices.Sorted(maps.Keys(domainScopes)) {
		out = append(out, domainScopes[name])
	}
	return out
}

func IsDomainScope(scope string) bool {
	if slices.Contains(DomainScopes, scope) {
		return true
	}
	mu.RLock()
	defer mu.RUnlock()
	_, ok := domainScopes[scope]
	return ok
}

// Builtin are the roles that ship with the platform, in the order they are listed.
var Builtin = []string{SuperAdmin, "admin", "operator", "monitor", "hr", "template_reviewer", "auditor", "billing_admin", Default}

// Permission is one capability a route may require.
type Permission struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

var (
	mu           sync.RWMutex
	catalog      = map[string]Permission{}
	grants       = map[string]map[string]bool{SuperAdmin: {All: true}}
	domainScopes = map[string]DomainScope{}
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
	Session            string
	CredentialsVersion int64
	// Prefix of the API token used, e.g. idk_ab12cd34; empty for a session.
	TokenPrefix string
	TokenID     uuid.UUID
	// Who acts as the account, if someone does.
	Impersonator *Impersonator
	// Whether the API token is authorized to pass delegated end-user subject/group headers.
	DelegatedSubject bool
	// External client/application identifier bound to a delegated service API token.
	ClientID string
	// End-user subject propagated by an authorized delegated service client (never a metric label).
	Subject string
	// Logical group/course slug propagated by an authorized delegated service client.
	Group       string
	permissions map[string]bool
	scopes      map[string]bool
}

// Impersonator is someone acting as another account, with its permissions,
// until a time; what they do is recorded as theirs too.
type Impersonator struct {
	ID                 uuid.UUID
	Username           string
	Until              time.Time
	Session            string
	CredentialsVersion *int64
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

// Clone returns an independent copy of p without per-request session,
// impersonation, or delegated subject/group state.
func (p *Principal) Clone() *Principal {
	if p == nil {
		return nil
	}
	cp := *p
	cp.Roles = slices.Clone(p.Roles)
	cp.Session = ""
	cp.Impersonator = nil
	cp.Subject = ""
	cp.Group = ""
	cp.permissions = maps.Clone(p.permissions)
	cp.scopes = maps.Clone(p.scopes)
	return &cp
}

// WithDelegated returns a shallow copy of p with delegated client, subject, and
// group metadata attached without mutating the receiver (safe on shared cached
// principals). When p is nil or not authorized for delegated subjects, Subject
// and Group are cleared.
func (p *Principal) WithDelegated(clientID, subject, group string) *Principal {
	if p == nil {
		return nil
	}
	cp := *p
	if !cp.DelegatedSubject {
		cp.Subject = ""
		cp.Group = ""
		return &cp
	}
	if clientID != "" {
		cp.ClientID = clientID
	}
	cp.Subject = subject
	cp.Group = group
	return &cp
}

// WithToken narrows a principal to what an API token allows. An empty scopes
// slice leaves the account's full capabilities intact.
func (p *Principal) WithToken(prefix string, scopes []string) *Principal {
	cp := p.Clone()
	cp.TokenPrefix = prefix
	if len(scopes) == 0 {
		cp.scopes = nil
		return cp
	}
	allowed := make(map[string]bool, len(scopes))
	for _, s := range scopes {
		allowed[s] = true
	}
	cp.scopes = allowed
	if allowed[All] {
		return cp
	}
	narrowed := map[string]bool{}
	if cp.permissions[All] {
		for _, perm := range Catalog() {
			if allowed[perm.Name] {
				narrowed[perm.Name] = true
			}
		}
	} else {
		for perm := range cp.permissions {
			if allowed[perm] {
				narrowed[perm] = true
			}
		}
	}
	cp.permissions = narrowed
	return cp
}

// TokenScopes lists the explicit scopes of the token used, sorted; empty for a
// session or an unrestricted token.
func (p *Principal) TokenScopes() []string {
	if len(p.scopes) == 0 {
		return []string{}
	}
	return slices.Sorted(maps.Keys(p.scopes))
}

// HasScope reports whether p holds a domain scope; :write implies :read, and an
// unrestricted principal holds every domain scope.
func (p *Principal) HasScope(scope string) bool {
	if len(p.scopes) == 0 || p.scopes[All] {
		return true
	}
	if p.scopes[scope] {
		return true
	}
	if domain, ok := strings.CutSuffix(scope, ":read"); ok {
		return p.scopes[domain+":write"]
	}
	return false
}

// AllowsAnyScope reports whether a scoped API token satisfies at least one of
// the declaratively bound route scopes or permissions. Unrestricted principals
// (sessions or tokens without explicit scopes) are always allowed.
//
// Domain scopes are checked via HasScope (:write implies :read). Administrative
// permissions are checked via Can, ensuring role revocations take effect even
// for previously issued tokens.
func (p *Principal) AllowsAnyScope(scopes ...string) bool {
	if len(p.scopes) == 0 || p.scopes[All] {
		return true
	}
	for _, s := range scopes {
		if s == AnyScope {
			return true
		}
		if IsDomainScope(s) {
			if p.HasScope(s) {
				return true
			}
		} else if p.Can(s) {
			return true
		}
	}
	return false
}

// MayAccessRoute reports whether a scoped token allows calling method on path.
// Operations guarded by an explicit permission are already checked via Can.
//
// Legacy URL-prefix fallback for routes not yet migrated to declarative scope
// binding (api.Scoped / Access.WithScope + module.Module.DomainScopes).
func (p *Principal) MayAccessRoute(method, path, requiredPermission string) bool {
	if len(p.scopes) == 0 || p.scopes[All] || requiredPermission != "" {
		return true
	}
	if path == "/v1/mcp" || strings.HasPrefix(path, "/v1/mcp/") {
		return true
	}
	isGet := method == http.MethodGet || method == http.MethodHead
	if isGet && (path == "/v1/users/me" || path == "/v1/permissions") {
		return true
	}
	// Environment variable endpoints return decrypted secret values, so reading
	// them requires the corresponding write capability rather than :read.
	secrets := path == "/v1/users/me/variables" || strings.HasSuffix(path, "/variables")
	read := !secrets && (isGet || path == "/v1/template-language/check" || path == "/v1/invitations/find")
	match := func(prefix string) bool {
		return path == prefix || strings.HasPrefix(path, prefix+"/")
	}
	switch {
	case path == "/v1/workers/locations":
		return read && (p.HasScope("workspaces:read") || p.HasScope("clusters:read") || p.HasScope("volumes:read") ||
			p.Can("workspace:read") || p.Can("workspace:maintain") || p.Can("workspace:manage") ||
			p.Can("storage:read") || p.Can("storage:maintain") || p.Can("storage:manage") || p.Can("worker:read"))
	case match("/v1/workspaces"):
		if read {
			return p.HasScope("workspaces:read") || p.Can("workspace:read") || p.Can("workspace:maintain") || p.Can("workspace:manage")
		}
		return p.HasScope("workspaces:write") || p.Can("workspace:manage") ||
			(p.Can("workspace:maintain") && isWorkspaceMaintainRoute(method, path))
	case match("/v1/volumes"):
		if read {
			return p.HasScope("volumes:read") || p.Can("storage:read") || p.Can("storage:maintain") || p.Can("storage:manage")
		}
		return p.HasScope("volumes:write") || p.Can("storage:manage") ||
			(p.Can("storage:maintain") && isVolumeMaintainRoute(method, path))
	case match("/v1/clusters"):
		if read {
			return p.HasScope("clusters:read") || p.Can("workspace:read") || p.Can("workspace:maintain") || p.Can("workspace:manage")
		}
		return p.HasScope("clusters:write") || p.Can("workspace:manage") ||
			(p.Can("workspace:maintain") && isClusterMaintainRoute(method, path))
	case match("/v1/templates"), match("/v1/template-language"):
		if strings.HasSuffix(path, "/require") {
			return p.HasScope("templates:write") || p.HasScope("workspaces:write") || p.Can("template:manage") || p.Can("workspace:manage")
		}
		if read {
			return p.HasScope("templates:read") || p.HasScope("workspaces:read") || p.HasScope("clusters:read") ||
				p.Can("template:read") || p.Can("template:author") || p.Can("template:review") || p.Can("template:manage")
		}
		return p.HasScope("templates:write") || p.Can("template:author") || p.Can("template:review") || p.Can("template:manage")
	case match("/v1/teams"), match("/v1/invitations"), match("/v1/plans"), match("/v1/requests"), match("/v1/billing"):
		if strings.HasSuffix(path, "/idle") {
			if read {
				return p.HasScope("teams:read") || p.HasScope("workspaces:read") ||
					p.Can("team:read") || p.Can("team:manage") || p.Can("workspace:read") || p.Can("workspace:maintain") || p.Can("workspace:manage")
			}
			return p.HasScope("teams:write") || p.HasScope("workspaces:write") || p.Can("team:manage") || p.Can("workspace:manage")
		}
		if read {
			return p.HasScope("teams:read") || p.Can("team:read") || p.Can("team:manage") ||
				p.Can("billing:read") || p.Can("billing:manage") || p.Can("billing:credit") || p.Can("billing:quota")
		}
		if method == http.MethodPatch && isSingleTeamPath(path) && p.Can("billing:quota") {
			return true
		}
		return p.HasScope("teams:write") || p.Can("team:manage")
	case match("/v1/users/me"), match("/v1/auth"), match("/v1/notifications"), match("/v1/announcements"):
		if read {
			return p.HasScope("account:read")
		}
		return p.HasScope("account:write")
	default:
		return false
	}
}

func isWorkspaceMaintainRoute(method, path string) bool {
	if method == http.MethodPost && path == "/v1/workspaces/batch" {
		return true
	}
	rest, ok := strings.CutPrefix(path, "/v1/workspaces/")
	if !ok || rest == "" {
		return false
	}
	parts := strings.Split(rest, "/")
	if parts[0] == "" {
		return false
	}
	switch len(parts) {
	case 1:
		return method == http.MethodDelete && parts[0] != "batch"
	case 2:
		return method == http.MethodPost && (parts[1] == "start" || parts[1] == "stop")
	default:
		return false
	}
}

func isClusterMaintainRoute(method, path string) bool {
	rest, ok := strings.CutPrefix(path, "/v1/clusters/")
	if !ok || rest == "" {
		return false
	}
	parts := strings.Split(rest, "/")
	if parts[0] == "" {
		return false
	}
	switch len(parts) {
	case 1:
		return method == http.MethodDelete
	case 2:
		return method == http.MethodPost && (parts[1] == "start" || parts[1] == "stop")
	default:
		return false
	}
}

func isVolumeMaintainRoute(method, path string) bool {
	if method == http.MethodPost && path == "/v1/volumes/batch" {
		return true
	}
	rest, ok := strings.CutPrefix(path, "/v1/volumes/")
	if !ok || rest == "" {
		return false
	}
	parts := strings.Split(rest, "/")
	if parts[0] == "" {
		return false
	}
	switch len(parts) {
	case 1:
		return method == http.MethodDelete && parts[0] != "batch"
	case 2:
		return method == http.MethodPost && (parts[1] == "archive" || parts[1] == "restore")
	case 3:
		return method == http.MethodPost && parts[1] == "archive" && parts[2] == "cancel"
	default:
		return false
	}
}

// isSingleTeamPath reports whether path is /v1/teams/{team_id}, excluding /v1/teams/batch and subpaths.
func isSingleTeamPath(path string) bool {
	rest, ok := strings.CutPrefix(path, "/v1/teams/")
	return ok && rest != "" && rest != "batch" && !strings.Contains(rest, "/")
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
