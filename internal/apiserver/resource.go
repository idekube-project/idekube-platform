package apiserver

import (
	"context"
	"fmt"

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

// FieldResource reads the resource ID and team ID from string fields of the request, named in proto (snake_case)
// form; an empty field name leaves that value unset. The server checks the fields when a service is registered.
func FieldResource(resourceType, idField, teamIDField string) ResourceResolver {
	return fieldResource{resourceType: resourceType, idField: protoreflect.Name(idField), teamIDField: protoreflect.Name(teamIDField)}
}

type fieldResource struct {
	resourceType         string
	idField, teamIDField protoreflect.Name
}

func (r fieldResource) ResolveResource(_ context.Context, req proto.Message) (Resource, error) {
	message := req.ProtoReflect()
	if err := r.validate(message.Descriptor()); err != nil {
		return Resource{}, err
	}
	return Resource{Type: r.resourceType, ID: r.field(message, r.idField), TeamID: r.field(message, r.teamIDField)}, nil
}

func (r fieldResource) field(message protoreflect.Message, name protoreflect.Name) string {
	if name == "" {
		return ""
	}
	return message.Get(message.Descriptor().Fields().ByName(name)).String()
}

func (r fieldResource) validate(input protoreflect.MessageDescriptor) error {
	if r.resourceType == "" {
		return fmt.Errorf("apiserver: field resource of %s without a resource type", input.FullName())
	}
	for _, name := range []protoreflect.Name{r.idField, r.teamIDField} {
		if name == "" {
			continue
		}
		field := input.Fields().ByName(name)
		if field == nil || field.Kind() != protoreflect.StringKind || field.Cardinality() == protoreflect.Repeated {
			return fmt.Errorf("apiserver: %s has no singular string field %q", input.FullName(), name)
		}
	}
	return nil
}
