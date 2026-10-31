package apiannotations_test

import (
	"fmt"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/known/emptypb"

	"github.com/idekube-project/idekube-platform/internal/apiannotations"
	apitestv1 "github.com/idekube-project/idekube-platform/internal/apitest/gen/idekube/apitest/v1"
	"github.com/idekube-project/idekube-platform/internal/gen/idekube"
)

type rpcFixture struct {
	name       string
	permission *string
}

type serviceFixture struct {
	pkg       string
	name      string
	principal *idekube.Principal
	rpcs      []rpcFixture
}

func ptr[T any](v T) *T { return &v }

func buildFiles(t *testing.T, services ...serviceFixture) *protoregistry.Files {
	t.Helper()
	set := &descriptorpb.FileDescriptorSet{File: []*descriptorpb.FileDescriptorProto{
		protodesc.ToFileDescriptorProto(descriptorpb.File_google_protobuf_descriptor_proto),
		protodesc.ToFileDescriptorProto(emptypb.File_google_protobuf_empty_proto),
		protodesc.ToFileDescriptorProto(idekube.File_idekube_annotations_proto),
	}}
	for i, fixture := range services {
		service := &descriptorpb.ServiceDescriptorProto{Name: proto.String(fixture.name), Options: &descriptorpb.ServiceOptions{}}
		if fixture.principal != nil {
			proto.SetExtension(service.GetOptions(), idekube.E_ServiceAuthz, &idekube.ServiceAuthz{Principal: *fixture.principal})
		}
		for _, rpc := range fixture.rpcs {
			method := &descriptorpb.MethodDescriptorProto{
				Name:       proto.String(rpc.name),
				InputType:  proto.String(".google.protobuf.Empty"),
				OutputType: proto.String(".google.protobuf.Empty"),
				Options:    &descriptorpb.MethodOptions{},
			}
			if rpc.permission != nil {
				proto.SetExtension(method.GetOptions(), idekube.E_Authz, &idekube.MethodAuthz{Permission: *rpc.permission})
			}
			service.Method = append(service.Method, method)
		}
		set.File = append(set.File, &descriptorpb.FileDescriptorProto{
			Name:       proto.String(fmt.Sprintf("%s/fixture%d.proto", strings.ReplaceAll(fixture.pkg, ".", "/"), i)),
			Package:    proto.String(fixture.pkg),
			Dependency: []string{"google/protobuf/empty.proto", "idekube/annotations.proto"},
			Service:    []*descriptorpb.ServiceDescriptorProto{service},
			Syntax:     proto.String("proto3"),
		})
	}
	files, err := protodesc.NewFiles(set)
	if err != nil {
		t.Fatalf("build fixture descriptors: %v", err)
	}
	return files
}

func findMethod(t *testing.T, files *protoregistry.Files, name protoreflect.FullName) protoreflect.MethodDescriptor {
	t.Helper()
	desc, err := files.FindDescriptorByName(name)
	if err != nil {
		t.Fatalf("find %s: %v", name, err)
	}
	return desc.(protoreflect.MethodDescriptor)
}

// AC-TEN-020 groundwork: every RPC declares exactly one authorization.
func TestMethodAuthorization(t *testing.T) {
	tests := []struct {
		name      string
		principal *idekube.Principal
		rpc       rpcFixture
		want      apiannotations.Authorization
		wantErr   string
	}{
		{name: "permission only", rpc: rpcFixture{permission: ptr("workspace.create")}, want: apiannotations.Authorization{Permission: "workspace.create"}},
		{name: "service principal only", principal: ptr(idekube.Principal_AGENT), want: apiannotations.Authorization{Principal: idekube.Principal_AGENT}},
		{name: "both", principal: ptr(idekube.Principal_GATEWAY), rpc: rpcFixture{permission: ptr("workspace.read")}, wantErr: "declares both"},
		{name: "neither", wantErr: "declares neither"},
		{name: "empty permission", rpc: rpcFixture{permission: ptr("")}, wantErr: "empty (idekube.authz).permission"},
		{name: "unspecified principal", principal: ptr(idekube.Principal_PRINCIPAL_UNSPECIFIED), wantErr: "invalid (idekube.service_authz).principal"},
		{name: "undefined principal number", principal: ptr(idekube.Principal(99)), wantErr: "invalid (idekube.service_authz).principal"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.rpc.name = "Call"
			files := buildFiles(t, serviceFixture{pkg: "idekube.fixture.v1", name: "FixtureService", principal: tt.principal, rpcs: []rpcFixture{tt.rpc}})
			got, err := apiannotations.MethodAuthorization(findMethod(t, files, "idekube.fixture.v1.FixtureService.Call"))
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error = %v, want one containing %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tt.want {
				t.Errorf("authorization = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestValidateAuthorization(t *testing.T) {
	files := buildFiles(t,
		serviceFixture{pkg: "idekube.fixture.v1", name: "UserService", rpcs: []rpcFixture{
			{name: "Declared", permission: ptr("fixture.read")},
			{name: "Undeclared"},
		}},
		serviceFixture{pkg: "idekube.fixture.v1", name: "AgentService", principal: ptr(idekube.Principal_AGENT), rpcs: []rpcFixture{
			{name: "Connect"},
			{name: "DoublyDeclared", permission: ptr("fixture.read")},
		}},
		serviceFixture{pkg: "idekube.plugin.fixture.v1", name: "Scorer", rpcs: []rpcFixture{{name: "Score"}}},
		serviceFixture{pkg: "acme.fixture.v1", name: "ForeignService", rpcs: []rpcFixture{{name: "Call"}}},
	)

	err := apiannotations.ValidateAuthorization(files)
	if err == nil {
		t.Fatal("ValidateAuthorization accepted a registry with violations")
	}
	lines := strings.Split(err.Error(), "\n")
	if len(lines) != 2 {
		t.Fatalf("violations = %q, want exactly two", lines)
	}
	if !strings.Contains(lines[0], "idekube.fixture.v1.AgentService.DoublyDeclared declares both") ||
		!strings.Contains(lines[1], "idekube.fixture.v1.UserService.Undeclared declares neither") {
		t.Errorf("violations = %q, want DoublyDeclared (both) and Undeclared (neither)", lines)
	}

	valid := buildFiles(t,
		serviceFixture{pkg: "idekube.fixture.v1", name: "UserService", rpcs: []rpcFixture{{name: "Declared", permission: ptr("fixture.read")}}},
		serviceFixture{pkg: "idekube.fixture.v1", name: "AgentService", principal: ptr(idekube.Principal_SHARD_AGENT), rpcs: []rpcFixture{{name: "Connect"}}},
	)
	if err := apiannotations.ValidateAuthorization(valid); err != nil {
		t.Errorf("ValidateAuthorization rejected a valid registry: %v", err)
	}
}

func TestRequiresAuthorization(t *testing.T) {
	files := buildFiles(t,
		serviceFixture{pkg: "idekube", name: "RootService"},
		serviceFixture{pkg: "idekube.workspace.v1", name: "WorkspaceService"},
		serviceFixture{pkg: "idekube.runtime.agent.v1", name: "RuntimeAgentService"},
		serviceFixture{pkg: "idekube.plugin.runtime.v1", name: "RuntimeProvider"},
		serviceFixture{pkg: "idekubex.v1", name: "LookalikeService"},
	)
	want := map[protoreflect.FullName]bool{
		"idekube.RootService":                          true,
		"idekube.workspace.v1.WorkspaceService":        true,
		"idekube.runtime.agent.v1.RuntimeAgentService": true,
		"idekube.plugin.runtime.v1.RuntimeProvider":    false,
		"idekubex.v1.LookalikeService":                 false,
	}
	for name, required := range want {
		desc, err := files.FindDescriptorByName(name)
		if err != nil {
			t.Fatalf("find %s: %v", name, err)
		}
		if got := apiannotations.RequiresAuthorization(desc.(protoreflect.ServiceDescriptor)); got != required {
			t.Errorf("RequiresAuthorization(%s) = %v, want %v", name, got, required)
		}
	}
}

func TestGeneratedExampleAnnotations(t *testing.T) {
	service := apitestv1.File_idekube_apitest_v1_example_proto.Services().ByName("ExampleService")
	if _, ok := apiannotations.ServicePrincipal(service); ok {
		t.Error("ExampleService declares a service principal, want none")
	}

	get := service.Methods().ByName("GetExample")
	if permission, ok := apiannotations.Permission(get); !ok || permission != "example.read" {
		t.Errorf("GetExample permission = %q, %v; want example.read", permission, ok)
	}
	if action, ok := apiannotations.AuditAction(get); ok {
		t.Errorf("GetExample audit action = %q, want none", action)
	}

	update := service.Methods().ByName("UpdateExample")
	if authz, err := apiannotations.MethodAuthorization(update); err != nil || authz.Permission != "example.update" {
		t.Errorf("UpdateExample authorization = %+v, %v; want permission example.update", authz, err)
	}
	if action, ok := apiannotations.AuditAction(update); !ok || action != "example.update" {
		t.Errorf("UpdateExample audit action = %q, %v; want example.update", action, ok)
	}

	fields := (&apitestv1.UpdateExampleRequest{}).ProtoReflect().Descriptor().Fields()
	if !apiannotations.IsSecret(fields.ByName("access_token")) {
		t.Error("access_token is not marked secret")
	}
	if apiannotations.IsSecret(fields.ByName("display_name")) {
		t.Error("display_name is marked secret")
	}
}
