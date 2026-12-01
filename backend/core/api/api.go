// Package api is how modules expose HTTP operations.
//
// Every operation runs in one database transaction, opened lazily and
// committed before the response is written, so a client that reads right
// after a write sees it and a failed commit becomes an error response.
// Authentication and the permission check run before the input is validated.
package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/bus"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/logging"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
)

const (
	// How long an actor's GET/HEAD requests stay on the primary pool after a
	// committed write when a separate read replica pool is configured.
	readAfterWriteTTL     = 2 * time.Second
	readAfterWriteTimeout = 500 * time.Millisecond
	// Default bounds on raw HTTP routes registered via API.HandleFunc.
	defaultRawMaxBodyBytes = 1 << 20
	defaultRawReadDeadline = 30 * time.Second

	// Delegated LMS / third-party service client headers, honored only when the
	// authenticated API token explicitly holds DelegatedSubject.
	HeaderSubject = "X-Idekube-Subject"
	HeaderGroup   = "X-Idekube-Group"
)

var (
	delegatedSubjectRE = regexp.MustCompile(`^[!-~]{1,128}$`)
	delegatedGroupRE   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,63}$`)
)

type freshAuthKey struct{}

// WithFreshAuth marks ctx so authenticators bypass in-memory caches and
// validate live credentials against primary state.
func WithFreshAuth(ctx context.Context) context.Context {
	return context.WithValue(ctx, freshAuthKey{}, true)
}

// FreshAuth reports whether ctx requires bypassing in-memory auth caches.
func FreshAuth(ctx context.Context) bool {
	fresh, _ := ctx.Value(freshAuthKey{}).(bool)
	return fresh
}

func init() {
	// Lists are never null in this API.
	huma.DefaultArrayNullable = false
	huma.NewError = newError
	huma.NewErrorWithContext = func(_ huma.Context, status int, msg string, errs ...error) huma.StatusError {
		return newError(status, msg, errs...)
	}
}

// newError shapes the errors Huma raises itself, e.g. on invalid input.
func newError(status int, msg string, errs ...error) huma.StatusError {
	for _, err := range errs {
		if apiErr, ok := errors.AsType[*apierr.Error](err); ok {
			return apiErr
		}
	}
	if status == http.StatusUnprocessableEntity || status == http.StatusBadRequest {
		var problems []apierr.ErrorDetail
		for _, err := range errs {
			if detailer, ok := err.(huma.ErrorDetailer); ok {
				detail := detailer.ErrorDetail()
				problems = append(problems, apierr.ErrorDetail{Location: detail.Location, Message: detail.Message})
			}
		}
		invalid := apierr.Invalid("%s", msg)
		if len(problems) > 0 {
			invalid = apierr.Invalid("%s: %s", problems[0].Location, problems[0].Message)
			invalid.Details = problems
		}
		return invalid
	}
	return apierr.New(status, apierr.CodeFor(status), "%s", msg)
}

// Access says who may call an operation.
type Access struct {
	authenticated bool
	permissions   []string
	scopes        []string
	personal      bool
	fresh         bool
}

var (
	Public        = Access{}
	Authenticated = Access{authenticated: true}
	// Personal is what only the account's own person does, e.g. change how
	// it signs in, which no one acting as it may.
	Personal = Access{authenticated: true, personal: true}
)

func Require(permission string) Access {
	return Access{authenticated: true, permissions: []string{permission}}
}

// RequireAny allows any caller holding at least one of permissions.
func RequireAny(permissions ...string) Access {
	return Access{authenticated: true, permissions: slices.Clone(permissions)}
}

// Scoped allows any authenticated caller and binds the API token scopes or
// permissions accepted for this operation (e.g. "workspaces:read",
// "workspace:maintain", or authz.AnyScope).
func Scoped(scopes ...string) Access {
	return Access{authenticated: true, scopes: slices.Clone(scopes)}
}

// WithScope returns a copy of a with declarative API token scopes attached,
// e.g. api.Personal.WithScope("account:write").
func (a Access) WithScope(scopes ...string) Access {
	a.authenticated = true
	a.scopes = append(slices.Clone(a.scopes), scopes...)
	return a
}

// Fresh forces authentication to bypass in-memory auth caches and validate live
// primary state in the request's transaction (always enabled for mutating
// operations and api.Personal).
func (a Access) Fresh() Access {
	a.authenticated = true
	a.fresh = true
	return a
}

// Scopes returns a copy of the declarative API token scopes bound to a.
func (a Access) Scopes() []string {
	return slices.Clone(a.scopes)
}

func (a Access) primaryPermission() string {
	if len(a.permissions) > 0 {
		return a.permissions[0]
	}
	return ""
}

// Request is what a handler gets besides its input.
type Request struct {
	Tx *db.Tx
	// Nil for public operations.
	Actor *authz.Principal
}

// Authenticator resolves a bearer token to the principal it stands for.
// Authenticator resolves a bearer token to who it acts for. It reads on its
// own, before the request's transaction begins: that transaction starts with
// the handler's first statement, once the body is read, and a slow client
// holds no connection until then.
type Authenticator func(ctx context.Context, q db.DBTX, token string) (*authz.Principal, error)

// API is where modules register operations. Every module of a build shares
// one; a plugin gets a view of it behind a gate that closes while it is off.
type API struct {
	huma.API
	Mux *http.ServeMux
	*shared
	gate     func() error
	onMutate []func(context.Context)
}

type shared struct {
	pool     *pgxpool.Pool
	readPool atomic.Pointer[pgxpool.Pool]
	bus      *bus.Bus
	rawTTL   time.Duration
	sticky   stickyWrites
	settings *settings.Store
	errors   *apierr.Errors
	// The permissions and token scopes operations declare, for assembly to
	// check that some module declares each.
	required        map[string]bool
	scoped          map[string]bool
	authenticate    Authenticator
	afterCommit     []func(context.Context)
	observeCtx      ContextObserver
	observeDuration DurationObserver
	log             *slog.Logger
	requests        *slog.Logger
}

func New(pool *pgxpool.Pool, store *settings.Store, errs *apierr.Errors, version string) *API {
	config := huma.DefaultConfig("IDEKube Platform", version)
	config.Info.Description = "Control plane API for IDEKube Platform: browser-accessible Kubernetes workspaces, volumes, teams, templates, and worker clusters."
	config.Info.License = &huma.License{
		Name:       "Apache-2.0",
		Identifier: "Apache-2.0",
	}
	config.Info.Contact = &huma.Contact{
		Name: "IDEKube Project",
		URL:  "https://idekube.io",
	}
	// No $schema property or Link header in responses.
	config.CreateHooks = nil
	config.OpenAPIPath = "/openapi"
	config.SchemasPath = ""
	mux := http.NewServeMux()
	s := &shared{
		pool: pool, rawTTL: readAfterWriteTTL, settings: store, errors: errs,
		required: map[string]bool{}, scoped: map[string]bool{},
		log: logging.For("api"), requests: logging.For("access"),
	}
	s.readPool.Store(pool)
	return &API{API: humago.New(mux, config), Mux: mux, shared: s}
}

// SetReadPool configures the pool read-only GET/HEAD operations read from.
// Passing nil resets it to the primary pool.
func (a *API) SetReadPool(pool *pgxpool.Pool) {
	if pool == nil {
		pool = a.pool
	}
	a.readPool.Store(pool)
}

// ReadPool returns the pool configured for read-only requests (primary when
// no separate read replica is set).
func (a *API) ReadPool() *pgxpool.Pool {
	if rp := a.readPool.Load(); rp != nil {
		return rp
	}
	return a.pool
}

// SetBus attaches the Valkey bus used for cross-replica read-after-write
// primary stickiness when a separate read replica is configured.
func (a *API) SetBus(b *bus.Bus) {
	a.bus = b
}

// Gated is a view of the API whose operations answer what gate returns
// while it returns an error, e.g. because their plugin is off.
func (a *API) Gated(gate func() error) *API {
	view := *a
	view.gate = gate
	return &view
}

// OnMutate is a view of the API that runs fn after any non-GET/HEAD operation
// registered through it commits.
func (a *API) OnMutate(fn func(context.Context)) *API {
	view := *a
	view.onMutate = append(slices.Clone(a.onMutate), fn)
	return &view
}

// AfterCommit registers a callback invoked after any operation commits a
// mutating request or a primary transaction.
func (a *API) AfterCommit(fn func(context.Context)) {
	a.afterCommit = append(a.afterCommit, fn)
}

// HandleFunc serves a route outside of Huma, e.g. a form post or raw HTTP
// endpoint, behind the view's gate with default body size and read deadline bounds.
func (a *API) HandleFunc(pattern string, handler http.HandlerFunc) {
	gate := a.gate
	a.Mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		if gate != nil {
			if err := gate(); err != nil {
				writeError(w, a.fail(r.Context(), err))
				return
			}
		}
		if r.Body != nil {
			r.Body = http.MaxBytesReader(w, r.Body, defaultRawMaxBodyBytes)
		}
		_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(defaultRawReadDeadline))
		handler(w, r)
	})
}

// Required lists the permissions the registered operations require.
func (a *API) Required() []string {
	return slices.Sorted(maps.Keys(a.required))
}

// Scoped lists the API token scopes declared on registered operations.
func (a *API) Scoped() []string {
	return slices.Sorted(maps.Keys(a.scoped))
}

// Authenticate sets how bearer tokens are resolved; the user module owns accounts.
func (a *API) Authenticate(authenticator Authenticator) {
	a.authenticate = authenticator
}

type requestKey struct{}

type requestState struct {
	req           *Request
	authHeader    string
	subjectHeader string
	groupHeader   string
}

// Register adds an operation whose handler runs inside the request's transaction.
func Register[I, O any](a *API, op Op, access Access,
	handler func(ctx context.Context, r *Request, in *I) (*O, error),
) {
	failed := func(description string) *huma.Response {
		return &huma.Response{Description: description, Content: map[string]*huma.MediaType{"application/json": {
			Schema: (&apierr.Error{}).Schema(a.OpenAPI().Components.Schemas),
		}}}
	}
	op.Responses = map[string]*huma.Response{
		"4XX": failed("The request cannot be served as it stands; code says why."),
		"5XX": failed("The server or what it depends on failed; trying again may help."),
	}
	for _, p := range access.permissions {
		if p != "" {
			a.required[p] = true
		}
	}
	for _, s := range access.scopes {
		if s != "" {
			a.scoped[s] = true
		}
	}
	isRead := op.Method == http.MethodGet || op.Method == http.MethodHead
	needsFresh := !isRead || access.personal || access.fresh
	gate := a.gate
	onMutate := slices.Clone(a.onMutate)
	op.Middlewares = append(op.Middlewares, func(ctx huma.Context, next func(huma.Context)) {
		if gate != nil {
			if err := gate(); err != nil {
				_ = huma.WriteErr(a, ctx, 0, "", a.fail(ctx.Context(), err))
				return
			}
		}
		var actor *authz.Principal
		var authHeader, subjectHeader, groupHeader string
		if access.authenticated {
			authHeader = ctx.Header("Authorization")
			subjectHeader = ctx.Header(HeaderSubject)
			groupHeader = ctx.Header(HeaderGroup)
			authCtx := ctx.Context()
			// Mutating routes re-validate with WithFreshAuth inside r.Tx below, so the
			// pre-body middleware check stays cached to block unauthenticated/wrong-scope
			// callers before schema validation without opening a write transaction or
			// hitting the primary twice.
			if isRead && (access.personal || access.fresh) {
				authCtx = WithFreshAuth(authCtx)
			}
			var err error
			actor, err = a.authorizeRequest(authCtx, a.pool, authHeader, subjectHeader, groupHeader, op.Method, op.Path, access)
			if err != nil {
				_ = huma.WriteErr(a, ctx, 0, "", a.fail(ctx.Context(), err))
				return
			}
		}
		var tx *db.Tx
		if isRead {
			if needsFresh {
				tx = db.BeginRead(a.pool, a.pool)
			} else {
				tx = db.BeginRead(a.pool, a.readPoolFor(ctx.Context(), actor))
			}
		} else {
			tx = db.Begin(a.pool)
		}
		r := &Request{Tx: tx, Actor: actor}
		defer r.Tx.Rollback(ctx.Context())
		next(huma.WithValue(ctx, requestKey{}, &requestState{
			req: r, authHeader: authHeader, subjectHeader: subjectHeader, groupHeader: groupHeader,
		}))
	})
	huma.Register(a.API, op, func(ctx context.Context, in *I) (*O, error) {
		st := ctx.Value(requestKey{}).(*requestState)
		r := st.req
		if access.authenticated && !isRead {
			actor, err := a.authorizeRequest(WithFreshAuth(ctx), r.Tx, st.authHeader, st.subjectHeader, st.groupHeader, op.Method, op.Path, access)
			if err != nil {
				return nil, a.fail(ctx, err)
			}
			r.Actor = actor
		}
		out, err := handler(ctx, r, in)
		wrote := r.Tx.Active()
		if err == nil {
			err = r.Tx.Commit(ctx)
		}
		if err != nil {
			return nil, a.fail(ctx, err)
		}
		if (!isRead || wrote) && r.Actor != nil {
			a.markWrite(ctx, stickyKeyFor(r.Actor))
		}
		if !isRead {
			for _, fn := range onMutate {
				fn(context.WithoutCancel(ctx))
			}
		}
		if !isRead || wrote {
			for _, fn := range a.afterCommit {
				fn(context.WithoutCancel(ctx))
			}
		}
		return out, nil
	})
}

type stickyKey struct {
	actor   uuid.UUID
	subject string
}

func stickyKeyFor(actor *authz.Principal) stickyKey {
	if actor == nil {
		return stickyKey{}
	}
	if !actor.DelegatedSubject {
		return stickyKey{actor: actor.ID}
	}
	return stickyKey{actor: actor.ID, subject: actor.Subject}
}

func (a *API) stickyBusKey(k stickyKey) string {
	if k.subject == "" {
		return a.bus.Key("raw", k.actor.String())
	}
	sum := sha256.Sum256([]byte(k.subject))
	return a.bus.Key("raw", k.actor.String(), hex.EncodeToString(sum[:8]))
}

func (a *API) readPoolFor(ctx context.Context, actor *authz.Principal) *pgxpool.Pool {
	rp := a.ReadPool()
	if rp == nil || rp == a.pool {
		return a.pool
	}
	if actor != nil && a.recentlyWrote(ctx, stickyKeyFor(actor)) {
		return a.pool
	}
	return rp
}

func (a *API) markWrite(ctx context.Context, key stickyKey) {
	rp := a.ReadPool()
	if rp == nil || rp == a.pool {
		return
	}
	ttl := a.rawTTL
	if a.bus != nil {
		wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), readAfterWriteTimeout)
		defer cancel()
		err := a.bus.Client.Do(wctx, a.bus.Client.B().Set().Key(a.stickyBusKey(key)).Value("1").Px(ttl).Build()).Error()
		if err == nil {
			return
		}
	}
	a.sticky.mark(key, ttl)
}

func (a *API) recentlyWrote(ctx context.Context, key stickyKey) bool {
	if a.sticky.has(key) {
		return true
	}
	if a.bus == nil {
		return false
	}
	rctx, cancel := context.WithTimeout(ctx, readAfterWriteTimeout)
	defer cancel()
	n, err := a.bus.Client.Do(rctx, a.bus.Client.B().Exists().Key(a.stickyBusKey(key)).Build()).AsInt64()
	if err != nil {
		// Fail safe to primary so replica lag cannot violate read-your-own-writes
		// while Valkey is unreachable.
		return true
	}
	return n > 0
}

const (
	stickyPruneThreshold = 1024
	maxStickyWrites      = 10000
	maxStickyPerActor    = 2048
	// MaxOffset caps list pagination offsets to prevent deep-offset full-table scans.
	MaxOffset = 100000
)

type stickyWrites struct {
	mu        sync.Mutex
	entries   map[stickyKey]time.Time
	perActor  map[uuid.UUID]int
	lastSweep time.Time
}

func (s *stickyWrites) deleteLocked(k stickyKey) {
	if _, ok := s.entries[k]; !ok {
		return
	}
	delete(s.entries, k)
	if n := s.perActor[k.actor] - 1; n <= 0 {
		delete(s.perActor, k.actor)
	} else {
		s.perActor[k.actor] = n
	}
}

func (s *stickyWrites) sweepLocked(now time.Time) {
	for k, exp := range s.entries {
		if !now.Before(exp) {
			s.deleteLocked(k)
		}
	}
	s.lastSweep = now
}

func (s *stickyWrites) evictOldestLocked(actor *uuid.UUID) {
	var (
		oldestKey stickyKey
		oldestExp time.Time
		found     bool
	)
	for k, exp := range s.entries {
		if actor != nil && k.actor != *actor {
			continue
		}
		if !found || exp.Before(oldestExp) {
			oldestKey, oldestExp, found = k, exp, true
		}
	}
	if found {
		s.deleteLocked(oldestKey)
	}
}

func (s *stickyWrites) mark(key stickyKey, ttl time.Duration) {
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.entries == nil {
		s.entries = map[stickyKey]time.Time{}
		s.perActor = map[uuid.UUID]int{}
	}
	_, exists := s.entries[key]
	needSweep := len(s.entries) > stickyPruneThreshold && (now.Sub(s.lastSweep) >= ttl/2 || (len(s.entries) >= maxStickyWrites && s.lastSweep.IsZero()))
	if !exists && (needSweep || s.perActor[key.actor] >= maxStickyPerActor || len(s.entries) >= maxStickyWrites) {
		s.sweepLocked(now)
	}
	if !exists {
		// Evict the noisy actor's oldest subjects first so one service account
		// cannot evict other tenants' stickiness during a Valkey outage.
		for s.perActor[key.actor] >= maxStickyPerActor {
			s.evictOldestLocked(&key.actor)
		}
		for len(s.entries) >= maxStickyWrites {
			s.evictOldestLocked(nil)
		}
		s.perActor[key.actor]++
	}
	s.entries[key] = now.Add(ttl)
}

func (s *stickyWrites) has(key stickyKey) bool {
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	exp, ok := s.entries[key]
	if !ok {
		return false
	}
	if !now.Before(exp) {
		s.deleteLocked(key)
		return false
	}
	return true
}

// Principal authenticates an HTTP Authorization header outside Huma, bypassing
// in-memory auth caches and returning the resolved principal and raw bearer token.
func (a *API) Principal(ctx context.Context, header string) (*authz.Principal, string, error) {
	token, ok := strings.CutPrefix(header, "Bearer ")
	if !ok || token == "" {
		return nil, "", apierr.Unauthorized("unauthorized", "missing bearer token")
	}
	actor, err := a.authenticate(WithFreshAuth(ctx), a.pool, token)
	if err != nil {
		return nil, "", err
	}
	return actor, token, nil
}

// WriteError classifies err and writes a JSON error response on w.
func (a *API) WriteError(w http.ResponseWriter, ctx context.Context, err error) {
	writeError(w, a.fail(ctx, err))
}

func (a *API) authorizeRequest(ctx context.Context, q db.DBTX, header, subjectHeader, groupHeader, method, path string, access Access) (*authz.Principal, error) {
	token, ok := strings.CutPrefix(header, "Bearer ")
	if !ok || token == "" {
		return nil, apierr.Unauthorized("unauthorized", "missing bearer token")
	}
	actor, err := a.authenticate(ctx, q, token)
	if err != nil {
		return nil, err
	}
	if len(access.permissions) > 0 && !slices.ContainsFunc(access.permissions, actor.Can) {
		return nil, apierr.Forbidden("forbidden", "missing permission '%s'", strings.Join(access.permissions, "' or '"))
	}
	if access.personal && actor.Impersonator != nil {
		return nil, apierr.Forbidden("impersonating", "only %s may do this, not someone acting as them", actor.Username)
	}
	var allowed bool
	if len(access.scopes) > 0 {
		allowed = actor.AllowsAnyScope(access.scopes...)
	} else {
		allowed = actor.MayAccessRoute(method, path, access.primaryPermission())
	}
	if !allowed {
		return nil, apierr.Forbidden("insufficient_scope", "token lacks the scope required for %s %s", method, path)
	}
	if actor.DelegatedSubject {
		subject := strings.TrimSpace(subjectHeader)
		if subject != "" && !delegatedSubjectRE.MatchString(subject) {
			return nil, apierr.Invalid("invalid %s header", HeaderSubject)
		}
		group := strings.TrimSpace(groupHeader)
		if group != "" && !delegatedGroupRE.MatchString(group) {
			return nil, apierr.Invalid("invalid %s header", HeaderGroup)
		}
		// Shallow-clone so shared cached principals are never mutated across requests.
		actor = actor.WithDelegated(actor.ClientID, subject, group)
		if span := trace.SpanFromContext(ctx); span.IsRecording() {
			if actor.ClientID != "" {
				span.SetAttributes(attribute.String("idekube.client_id", actor.ClientID))
			}
			if actor.Subject != "" {
				span.SetAttributes(attribute.String("enduser.id", actor.Subject))
			}
			if actor.Group != "" {
				span.SetAttributes(attribute.String("idekube.group", actor.Group))
			}
		}
	}
	return actor, nil
}

func (a *API) fail(ctx context.Context, err error) *apierr.Error {
	failure := a.errors.Classify(err)
	// A client that went away is not a failure of the server.
	if failure.Fault && ctx.Err() == nil {
		a.log.ErrorContext(ctx, "request failed", "error", err)
	}
	return failure.Error
}

// Page is one slice of a list.
type Page[T any] struct {
	Items []T   `json:"items"`
	Total int64 `json:"total"`
}

// Paging is embedded in the input of list operations.
type Paging struct {
	Limit  int32 `query:"limit" default:"50" minimum:"1" maximum:"500"`
	Offset int32 `query:"offset" default:"0" minimum:"0" maximum:"100000"`
}

// Body wraps an output body, for operations that return one.
type Body[T any] struct {
	Body T
}

func Reply[T any](body T) *Body[T] {
	return &Body[T]{Body: body}
}

// Operation fills the boilerplate of an operation.
func Operation(method, path, id string, tags ...string) Op {
	return huma.Operation{Method: method, Path: path, OperationID: id, Tags: tags}
}

// Created is an operation answering 201.
func Created(op Op) Op {
	op.DefaultStatus = http.StatusCreated
	return op
}

// Hidden keeps an operation out of the OpenAPI document.
func Hidden(op Op) Op {
	op.Hidden = true
	return op
}

// Op is an operation's description; see Operation.
type Op = huma.Operation

// Enum adds a named string enum to the OpenAPI document, for values known
// only once the modules are assembled, e.g. the audit actions they declare.
func (a *API) Enum(name, description string, values []string) {
	enum := make([]any, len(values))
	for i, v := range values {
		enum[i] = v
	}
	a.OpenAPI().Components.Schemas.Map()[name] = &huma.Schema{Type: "string", Description: description, Enum: enum}
}

// Object adds a named object schema whose properties have the given Go
// types, for shapes known only once the modules are assembled, e.g. what
// plugins add to a resource. Values of a type Ref(name) is the schema of are
// validated against it.
func (a *API) Object(name, description string, properties map[string]reflect.Type, required ...string) {
	object := &huma.Schema{Type: "object", Description: description, Properties: map[string]*huma.Schema{},
		AdditionalProperties: false, Required: required}
	for key, t := range properties {
		// Each in a registry of its own, written out in full: types of two
		// modules may share a name, e.g. what two plugins are Asked.
		own := huma.NewMapRegistry("#/components/schemas/", huma.DefaultSchemaNamer)
		object.Properties[key] = inline(own, own.Schema(t, true, name+key), 0)
	}
	object.PrecomputeMessages()
	a.OpenAPI().Components.Schemas.Map()[name] = object
}

// inline writes a schema out with what it refers to in r, to a depth that
// only a recursive type reaches.
func inline(r huma.Registry, s *huma.Schema, depth int) *huma.Schema {
	if s == nil || depth > 16 {
		return s
	}
	if s.Ref != "" {
		s = r.SchemaFromRef(s.Ref)
	}
	out := *s
	out.Items = inline(r, s.Items, depth+1)
	out.Not = inline(r, s.Not, depth+1)
	if more, ok := s.AdditionalProperties.(*huma.Schema); ok {
		out.AdditionalProperties = inline(r, more, depth+1)
	}
	if s.Properties != nil {
		out.Properties = make(map[string]*huma.Schema, len(s.Properties))
		for key, property := range s.Properties {
			out.Properties[key] = inline(r, property, depth+1)
		}
	}
	for _, list := range []*[]*huma.Schema{&out.OneOf, &out.AnyOf, &out.AllOf} {
		if *list == nil {
			continue
		}
		inlined := make([]*huma.Schema, len(*list))
		for i, item := range *list {
			inlined[i] = inline(r, item, depth+1)
		}
		*list = inlined
	}
	return &out
}

// Ref is a schema that refers to a named one, e.g. one Object adds.
func Ref(name string) *huma.Schema {
	return &huma.Schema{Ref: "#/components/schemas/" + name}
}
