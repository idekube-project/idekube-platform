package apiserver

import (
	"fmt"
	"strings"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"

	"github.com/idekube-project/idekube-platform/internal/apiannotations"
	"github.com/idekube-project/idekube-platform/internal/core/db"
	"github.com/idekube-project/idekube-platform/internal/gen/idekube"
)

// Permissions of the IMPLICIT class: every ACTIVE user holds them; they are never granted or revoked.
const (
	PermissionSelfManage  = "self.manage"
	PermissionCatalogRead = "catalog.read"
)

func isImplicit(permission string) bool {
	return permission == PermissionSelfManage || permission == PermissionCatalogRead
}

// policy is everything the middleware needs to know about one procedure, computed once at startup.
type policy struct {
	procedure string
	// permission and principal are the RPC's single authorization declaration: exactly one is set.
	permission string
	principal  idekube.Principal
	action     string
	// resourceType names the audit resource when the RPC has no resolver: the resource part of the action.
	resourceType string
	// singleRequest is true when the client sends exactly one message, which the middleware reads up front.
	singleRequest bool
	// transactional is true for methods not declared NO_SIDE_EFFECTS, which are all unary: they run in one
	// transaction with their audit event and support Idempotency-Key.
	transactional  bool
	input, output  protoreflect.MessageType
	secretResponse bool
	resource       ResourceResolver
}

func newPolicies(service Service, auditAction func(protoreflect.MethodDescriptor) string) ([]*policy, error) {
	descriptor := service.Descriptor
	if !apiannotations.RequiresAuthorization(descriptor) {
		return nil, fmt.Errorf("apiserver: %s is not a platform service with authorization declarations", descriptor.FullName())
	}
	methods := descriptor.Methods()
	for name := range service.Resources {
		if methods.ByName(name) == nil {
			return nil, fmt.Errorf("apiserver: resource resolver for unknown method %s.%s", descriptor.FullName(), name)
		}
	}
	policies := make([]*policy, 0, methods.Len())
	for i := range methods.Len() {
		p, err := newPolicy(methods.Get(i), service.Resources[methods.Get(i).Name()], auditAction)
		if err != nil {
			return nil, err
		}
		policies = append(policies, p)
	}
	return policies, nil
}

func newPolicy(method protoreflect.MethodDescriptor, resource ResourceResolver, auditAction func(protoreflect.MethodDescriptor) string) (*policy, error) {
	authorization, err := apiannotations.MethodAuthorization(method)
	if err != nil {
		return nil, fmt.Errorf("apiserver: %w", err)
	}
	action, ok := apiannotations.AuditAction(method)
	if !ok && auditAction != nil {
		action = auditAction(method)
	}
	if action == "" {
		return nil, fmt.Errorf("apiserver: method %s has no audit action: annotate (idekube.audit_action) or provide Dependencies.AuditAction", method.FullName())
	}
	input, err := protoregistry.GlobalTypes.FindMessageByName(method.Input().FullName())
	if err != nil {
		return nil, fmt.Errorf("apiserver: request type of %s: %w", method.FullName(), err)
	}
	output, err := protoregistry.GlobalTypes.FindMessageByName(method.Output().FullName())
	if err != nil {
		return nil, fmt.Errorf("apiserver: response type of %s: %w", method.FullName(), err)
	}
	readOnly := idempotencyLevel(method) == descriptorpb.MethodOptions_NO_SIDE_EFFECTS
	if (method.IsStreamingClient() || method.IsStreamingServer()) && !readOnly {
		return nil, fmt.Errorf("apiserver: streaming method %s must declare idempotency_level = NO_SIDE_EFFECTS: a streaming write would run without its transaction and audit event", method.FullName())
	}
	p := &policy{
		procedure:      "/" + string(method.Parent().FullName()) + "/" + string(method.Name()),
		permission:     authorization.Permission,
		principal:      authorization.Principal,
		action:         action,
		resourceType:   resourceTypeOf(action),
		singleRequest:  !method.IsStreamingClient(),
		transactional:  !readOnly,
		input:          input,
		output:         output,
		secretResponse: containsSecret(method.Output()),
		resource:       resource,
	}
	if resource != nil {
		if !p.singleRequest {
			return nil, fmt.Errorf("apiserver: client-streaming method %s cannot resolve a resource from its request", method.FullName())
		}
		switch resource.(type) {
		case storedResource:
		case teamResource:
			name := string(method.Name())
			if !strings.HasPrefix(name, "Create") && !strings.HasPrefix(name, "List") {
				return nil, fmt.Errorf("apiserver: method %s cannot use TeamResource: only creation and listing take the team from the request", method.FullName())
			}
		default:
			return nil, fmt.Errorf("apiserver: method %s must use StoredResource or TeamResource", method.FullName())
		}
		if err := resource.(registrationCheck).validate(method.Input()); err != nil {
			return nil, err
		}
	}
	return p, nil
}

func idempotencyLevel(method protoreflect.MethodDescriptor) descriptorpb.MethodOptions_IdempotencyLevel {
	options, ok := method.Options().(*descriptorpb.MethodOptions)
	if !ok {
		return descriptorpb.MethodOptions_IDEMPOTENCY_UNKNOWN
	}
	return options.GetIdempotencyLevel()
}

func resourceTypeOf(action string) string {
	resourceType, _, _ := strings.Cut(action, ".")
	return resourceType
}

// replay decodes the response stored under an Idempotency-Key.
func (p *policy) replay(rec db.IdempotencyRecord) (proto.Message, error) {
	if !rec.Completed {
		return nil, fmt.Errorf("apiserver: idempotency record of %s is not completed", p.procedure)
	}
	if p.secretResponse {
		return nil, NewError(connect.CodeFailedPrecondition, ReasonIdempotencyResponseNotStored,
			"the request already succeeded, but its response carries secrets and was not stored for replay", nil)
	}
	response := p.output.New().Interface()
	if err := proto.Unmarshal(rec.Response, response); err != nil {
		return nil, fmt.Errorf("apiserver: decode stored response of %s: %w", p.procedure, err)
	}
	return response, nil
}

// storedResponse is what Idempotency-Key keeps of a response: nothing when the response type can carry a secret.
func (p *policy) storedResponse(response proto.Message) ([]byte, error) {
	if p.secretResponse {
		return nil, nil
	}
	encoded, err := proto.MarshalOptions{Deterministic: true}.Marshal(response)
	if err != nil {
		return nil, fmt.Errorf("apiserver: encode response of %s: %w", p.procedure, err)
	}
	return encoded, nil
}
