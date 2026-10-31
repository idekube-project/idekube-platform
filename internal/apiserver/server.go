// Package apiserver serves the platform's Connect APIs with the middleware chain every RPC passes through:
// request context, authentication, declared authorization, one transaction per write RPC with its audit event, the
// Idempotency-Key, metrics, and the error model. Process assembly builds one Server per listener.
//
// Panics are not recovered: net/http logs a panicking request and drops its connection, and an open RPC transaction
// is rolled back by the database layer while the panic propagates.
package apiserver

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"connectrpc.com/vanguard"
	"github.com/prometheus/client_golang/prometheus"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/idekube-project/idekube-platform/internal/core/db"
	"github.com/idekube-project/idekube-platform/internal/core/iam"
	"github.com/idekube-project/idekube-platform/internal/core/observability"
	"github.com/idekube-project/idekube-platform/internal/gen/idekube"
)

const (
	apiPrefix  = "/api"
	restPrefix = "/api/v1/"
)

// Auditor records an audit event in the caller's transaction; an error fails that transaction.
type Auditor interface {
	Record(ctx context.Context, tx db.Tx, ev observability.AuditEvent) error
}

// Authorizer decides a user principal's permission on a resource. An error is a failure to decide, not a denial.
type Authorizer interface {
	Authorize(ctx context.Context, principal iam.Principal, permission string, resource Resource) (Decision, error)
}

type Decision struct {
	Allowed bool
	// Reason is the error reason of a denial; empty means PERMISSION_DENIED.
	Reason string
	// Via is the grant that decided, recorded as the audit event's details.via.
	Via *Via
}

type Via struct {
	Kind      string `json:"kind"`
	Role      string `json:"role,omitempty"`
	TeamID    string `json:"teamId,omitempty"`
	BindingID string `json:"bindingId,omitempty"`
	Inherited bool   `json:"inherited"`
}

type Config struct {
	// TrustedProxies are the peer CIDRs whose forwarded headers of the TrustedProxyHeader family decide the request
	// host and client IP.
	TrustedProxies     []netip.Prefix
	TrustedProxyHeader TrustedProxyHeader
}

// Dependencies are the collaborators of a Server. A nil Users, ServicePrincipals entry, or Authorizer denies the RPCs
// that need it; the others are required.
type Dependencies struct {
	// Users resolves the principal of RPCs that declare a permission.
	Users iam.PrincipalResolver
	// ServicePrincipals resolves, per declared service principal, only that principal's credential kind.
	ServicePrincipals map[idekube.Principal]iam.PrincipalResolver
	Authorizer        Authorizer
	Auditor           Auditor
	// AuditAction names the audit action of a method without an (idekube.audit_action) annotation.
	AuditAction func(method protoreflect.MethodDescriptor) string
	// AuditCommitted, when set, receives each audit event after the transaction that recorded it committed.
	AuditCommitted func(ctx context.Context, ev observability.AuditEvent)
	// TxRunner opens the transactions of write RPCs and of the audit events of failed RPCs.
	TxRunner    db.TxRunner
	Idempotency db.IdempotencyStore
	Registerer  prometheus.Registerer
	Tracer      trace.Tracer
	Propagator  propagation.TextMapPropagator
	Logger      *slog.Logger
}

// Service registers one generated Connect service. Register calls the generated Register<Service>Handler.
type Service struct {
	Descriptor protoreflect.ServiceDescriptor
	Register   func(server *connect.Server)
	// Resources resolves the resource of a method's request, keyed by method name; methods without one act on no
	// particular resource.
	Resources map[protoreflect.Name]ResourceResolver
}

type Server struct {
	deps           Dependencies
	policies       map[string]*policy
	metrics        *metrics
	apiHandler     http.Handler
	serviceHandler http.Handler
}

func New(config Config, deps Dependencies, services ...Service) (*Server, error) {
	if err := deps.validate(); err != nil {
		return nil, err
	}
	for _, prefix := range config.TrustedProxies {
		if !prefix.IsValid() {
			return nil, fmt.Errorf("apiserver: invalid trusted proxy prefix %q", prefix)
		}
	}
	if !config.TrustedProxyHeader.valid() {
		return nil, fmt.Errorf("apiserver: invalid trusted proxy header family %d", config.TrustedProxyHeader)
	}
	m, err := newMetrics(deps.Registerer)
	if err != nil {
		return nil, err
	}
	s := &Server{deps: deps, policies: map[string]*policy{}, metrics: m}
	for _, service := range services {
		if err := s.addPolicies(service); err != nil {
			return nil, err
		}
	}
	server := connect.NewServer(s.intercept)
	for _, service := range services {
		service.Register(server)
	}
	if err := s.checkRegistered(server); err != nil {
		return nil, err
	}

	rpcMux := http.NewServeMux()
	connecthttp.Mount(rpcMux, server)
	restMux := http.NewServeMux()
	if err := vanguard.Mount(restMux, server); err != nil {
		return nil, fmt.Errorf("apiserver: mount REST aliases: %w", err)
	}
	apiMux := http.NewServeMux()
	apiMux.Handle(restPrefix, restMux)
	apiMux.Handle(apiPrefix+"/", http.StripPrefix(apiPrefix, rpcMux))
	serviceMux := http.NewServeMux()
	connecthttp.Mount(serviceMux, server)
	s.apiHandler = s.withRequestContext(config, apiMux)
	s.serviceHandler = s.withRequestContext(config, serviceMux)
	return s, nil
}

func (d Dependencies) validate() error {
	var missing []string
	for _, dep := range []struct {
		name string
		set  bool
	}{
		{"Auditor", d.Auditor != nil},
		{"TxRunner", d.TxRunner != nil},
		{"Idempotency", d.Idempotency != nil},
		{"Registerer", d.Registerer != nil},
		{"Tracer", d.Tracer != nil},
		{"Propagator", d.Propagator != nil},
		{"Logger", d.Logger != nil},
	} {
		if !dep.set {
			missing = append(missing, dep.name)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("apiserver: missing dependencies %v", missing)
	}
	return nil
}

func (s *Server) withRequestContext(config Config, next http.Handler) http.Handler {
	return &requestContext{
		trustedProxies:     append([]netip.Prefix(nil), config.TrustedProxies...),
		trustedProxyHeader: config.TrustedProxyHeader,
		logger:             s.deps.Logger,
		propagator:         s.deps.Propagator,
		ignoredHosts:       s.metrics.ignoredHosts,
		next:               next,
	}
}

// Handler serves Connect, gRPC, and gRPC-Web under /api/<package.Service>/<Method> and the google.api.http REST
// aliases under /api/v1/. Mount it on /api/ of the listener's mux.
func (s *Server) Handler() http.Handler {
	return s.apiHandler
}

// ServiceHandler serves the same procedures at the root path, for gRPC clients that cannot use a path prefix; give
// it its own listener.
func (s *Server) ServiceHandler() http.Handler {
	return s.serviceHandler
}

func (s *Server) addPolicies(service Service) error {
	if service.Descriptor == nil || service.Register == nil {
		return errors.New("apiserver: service registration needs a descriptor and a register function")
	}
	policies, err := newPolicies(service, s.deps.AuditAction)
	if err != nil {
		return err
	}
	for _, p := range policies {
		if _, dup := s.policies[p.procedure]; dup {
			return fmt.Errorf("apiserver: procedure %s registered twice", p.procedure)
		}
		s.policies[p.procedure] = p
	}
	return nil
}

// checkRegistered requires that the registered handlers serve exactly the methods of the declared services.
func (s *Server) checkRegistered(server *connect.Server) error {
	registered := map[string]bool{}
	for spec := range server.Specs() {
		if _, ok := s.policies[spec.Procedure]; !ok {
			return fmt.Errorf("apiserver: procedure %s was registered without its service descriptor", spec.Procedure)
		}
		registered[spec.Procedure] = true
	}
	for procedure := range s.policies {
		if !registered[procedure] {
			return fmt.Errorf("apiserver: procedure %s of a declared service has no registered handler", procedure)
		}
	}
	return nil
}
