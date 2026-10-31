package apiserver_test

import (
	"context"
	"testing"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"

	"github.com/idekube-project/idekube-platform/internal/apiserver"
	"github.com/idekube-project/idekube-platform/internal/gen/idekube"
)

// dynamicMethod is a method shape that the example proto lacks, the only method of its service. The service declares
// principal when it is set; otherwise the method declares permission. It takes a GetExampleRequest and returns a
// GetExampleResponse.
type dynamicMethod struct {
	name                             string
	principal                        idekube.Principal
	permission                       string
	clientStreaming, serverStreaming bool
	readOnly                         bool
	handler                          connect.ServerFunc
}

// dynamicService builds the service of method in a file of its own, outside the global registry, and registers the
// method's handler for it.
func dynamicService(t *testing.T, method dynamicMethod) apiserver.Service {
	t.Helper()
	methodOptions := &descriptorpb.MethodOptions{}
	if method.permission != "" {
		proto.SetExtension(methodOptions, idekube.E_Authz, &idekube.MethodAuthz{Permission: method.permission})
	}
	if method.readOnly {
		methodOptions.IdempotencyLevel = descriptorpb.MethodOptions_NO_SIDE_EFFECTS.Enum()
	}
	serviceOptions := &descriptorpb.ServiceOptions{}
	if method.principal != idekube.Principal_PRINCIPAL_UNSPECIFIED {
		proto.SetExtension(serviceOptions, idekube.E_ServiceAuthz, &idekube.ServiceAuthz{Principal: method.principal})
	}
	file, err := protodesc.NewFile(&descriptorpb.FileDescriptorProto{
		Name:       proto.String("idekube/apiservertest/v1/dynamic.proto"),
		Package:    proto.String("idekube.apiservertest.v1"),
		Dependency: []string{"idekube/annotations.proto", "idekube/apitest/v1/example.proto"},
		Syntax:     proto.String("proto3"),
		Service: []*descriptorpb.ServiceDescriptorProto{{
			Name:    proto.String("DynamicService"),
			Options: serviceOptions,
			Method: []*descriptorpb.MethodDescriptorProto{{
				Name:            proto.String(method.name),
				InputType:       proto.String(".idekube.apitest.v1.GetExampleRequest"),
				OutputType:      proto.String(".idekube.apitest.v1.GetExampleResponse"),
				ClientStreaming: proto.Bool(method.clientStreaming),
				ServerStreaming: proto.Bool(method.serverStreaming),
				Options:         methodOptions,
			}},
		}},
	}, protoregistry.GlobalFiles)
	if err != nil {
		t.Fatalf("build dynamic service: %v", err)
	}
	descriptor := file.Services().Get(0)
	spec := methodSpec(descriptor.Methods().Get(0))
	if method.readOnly {
		spec.IdempotencyLevel = connect.IdempotencyNoSideEffects
	}
	handler := method.handler
	if handler == nil {
		handler = func(context.Context, connect.Spec, connect.ServerStream) error {
			return connect.NewError(connect.CodeUnimplemented, "no handler")
		}
	}
	return apiserver.Service{
		Descriptor: descriptor,
		Register:   func(s *connect.Server) { s.Register(connect.Method{Spec: spec, Handler: handler}) },
	}
}

func methodSpec(method protoreflect.MethodDescriptor) connect.Spec {
	streamType := connect.StreamTypeUnary
	if method.IsStreamingClient() {
		streamType |= connect.StreamTypeClient
	}
	if method.IsStreamingServer() {
		streamType |= connect.StreamTypeServer
	}
	return connect.Spec{
		StreamType: streamType,
		Schema:     method,
		Procedure:  "/" + string(method.Parent().FullName()) + "/" + string(method.Name()),
	}
}

func (e *env) dynamicClient() *connect.Client {
	return connect.NewClient(connecthttp.NewTransport(e.http.Client(), e.http.URL+"/api"))
}
