package apiserver

import (
	"context"
	"fmt"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// Resource is what an RPC acts on, for authorization and the audit event. TeamID is required by TEAM-class
// permissions; OwnerUserID by permissions with the own qualifier.
type Resource struct {
	Type, ID, TeamID, OwnerUserID, Name string
}

// ResourceResolver resolves the resource of an RPC from its request before authorization. A lookup error fails the
// RPC; it runs outside the RPC transaction.
type ResourceResolver interface {
	ResolveResource(ctx context.Context, req proto.Message) (Resource, error)
}

type ResourceResolverFunc func(ctx context.Context, req proto.Message) (Resource, error)

func (f ResourceResolverFunc) ResolveResource(ctx context.Context, req proto.Message) (Resource, error) {
	return f(ctx, req)
}

// ResourceLookup loads the stored team, owner, and name of the resource with the given ID.
type ResourceLookup func(ctx context.Context, id string) (Resource, error)

// StoredResource is the resolver of an RPC that addresses an existing resource: it reads the resource ID from a string
// field of the request, named in proto (snake_case) form, and takes everything else from lookup, never from the
// request. The server checks the field when a service is registered.
func StoredResource(resourceType, idField string, lookup ResourceLookup) ResourceResolver {
	return storedResource{resourceType: resourceType, idField: protoreflect.Name(idField), lookup: lookup}
}

// TeamResource is the resolver of an RPC that creates or lists resources in the team its request names: the team ID
// comes from a string field of the request. It reads no resource ID, because a client-supplied team never decides the
// authorization of an existing resource; use StoredResource for those.
func TeamResource(resourceType, teamIDField string) ResourceResolver {
	return teamResource{resourceType: resourceType, teamIDField: protoreflect.Name(teamIDField)}
}

// registrationCheck is implemented by resolvers whose request fields the server checks at registration.
type registrationCheck interface {
	validate(input protoreflect.MessageDescriptor) error
}

type storedResource struct {
	resourceType string
	idField      protoreflect.Name
	lookup       ResourceLookup
}

func (r storedResource) ResolveResource(ctx context.Context, req proto.Message) (Resource, error) {
	id, err := requiredField(req, r.idField, r.resourceType)
	if err != nil {
		return Resource{}, err
	}
	stored, err := r.lookup(ctx, id)
	if err != nil {
		return Resource{}, fmt.Errorf("apiserver: look up %s %s: %w", r.resourceType, id, err)
	}
	stored.Type, stored.ID = r.resourceType, id
	return stored, nil
}

func (r storedResource) validate(input protoreflect.MessageDescriptor) error {
	if r.lookup == nil {
		return fmt.Errorf("apiserver: stored resource of %s without a lookup", input.FullName())
	}
	return validateField(input, r.resourceType, r.idField)
}

type teamResource struct {
	resourceType string
	teamIDField  protoreflect.Name
}

func (r teamResource) ResolveResource(_ context.Context, req proto.Message) (Resource, error) {
	teamID, err := requiredField(req, r.teamIDField, "team")
	if err != nil {
		return Resource{}, err
	}
	return Resource{Type: r.resourceType, TeamID: teamID}, nil
}

func (r teamResource) validate(input protoreflect.MessageDescriptor) error {
	return validateField(input, r.resourceType, r.teamIDField)
}

func requiredField(req proto.Message, name protoreflect.Name, what string) (string, error) {
	message := req.ProtoReflect()
	field := message.Descriptor().Fields().ByName(name)
	if field == nil {
		return "", fmt.Errorf("apiserver: %s has no field %q", message.Descriptor().FullName(), name)
	}
	value := message.Get(field).String()
	if value == "" {
		return "", NewError(connect.CodeInvalidArgument, ReasonInvalidArgument, fmt.Sprintf("the request names no %s", what), nil)
	}
	return value, nil
}

func validateField(input protoreflect.MessageDescriptor, resourceType string, name protoreflect.Name) error {
	if resourceType == "" {
		return fmt.Errorf("apiserver: resource resolver of %s without a resource type", input.FullName())
	}
	field := input.Fields().ByName(name)
	if field == nil || field.Kind() != protoreflect.StringKind || field.Cardinality() == protoreflect.Repeated {
		return fmt.Errorf("apiserver: %s has no singular string field %q", input.FullName(), name)
	}
	return nil
}
