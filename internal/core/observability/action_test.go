package observability_test

import (
	"testing"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/known/emptypb"

	"github.com/idekube-project/idekube-platform/internal/core/observability"
	"github.com/idekube-project/idekube-platform/internal/gen/idekube"
)

func methodDescriptor(t *testing.T, service, method string, action *string) protoreflect.MethodDescriptor {
	t.Helper()
	options := &descriptorpb.MethodOptions{}
	if action != nil {
		proto.SetExtension(options, idekube.E_AuditAction, *action)
	}
	set := &descriptorpb.FileDescriptorSet{File: []*descriptorpb.FileDescriptorProto{
		protodesc.ToFileDescriptorProto(descriptorpb.File_google_protobuf_descriptor_proto),
		protodesc.ToFileDescriptorProto(emptypb.File_google_protobuf_empty_proto),
		protodesc.ToFileDescriptorProto(idekube.File_idekube_annotations_proto),
		{
			Name:       proto.String("idekube/fixture/v1/fixture.proto"),
			Package:    proto.String("idekube.fixture.v1"),
			Dependency: []string{"google/protobuf/empty.proto", "idekube/annotations.proto"},
			Syntax:     proto.String("proto3"),
			Service: []*descriptorpb.ServiceDescriptorProto{{
				Name: proto.String(service),
				Method: []*descriptorpb.MethodDescriptorProto{{
					Name:       proto.String(method),
					InputType:  proto.String(".google.protobuf.Empty"),
					OutputType: proto.String(".google.protobuf.Empty"),
					Options:    options,
				}},
			}},
		},
	}}
	files, err := protodesc.NewFiles(set)
	if err != nil {
		t.Fatal(err)
	}
	desc, err := files.FindDescriptorByName(protoreflect.FullName("idekube.fixture.v1." + service + "." + method))
	if err != nil {
		t.Fatal(err)
	}
	return desc.(protoreflect.MethodDescriptor)
}

func TestActionFromRPC(t *testing.T) {
	declared, empty := "workspace.started", ""
	tests := []struct {
		service, method string
		action          *string
		want            string
	}{
		{"WorkspaceService", "CreateWorkspace", nil, "workspace.create"},
		{"WorkspaceService", "StartWorkspace", nil, "workspace.start"},
		{"WorkspaceService", "StartWorkspace", &declared, "workspace.started"},
		{"WorkspaceService", "StartWorkspace", &empty, "workspace.start"},
		{"NotificationAdminService", "UpsertIDERule", nil, "ide_rule.upsert"},
		{"AuditService", "QueryTeamAuditEvents", nil, "team_audit_events.query"},
		{"SSHKeyService", "AddSSHKey", nil, "ssh_key.add"},
		{"TokenService", "CreatePAT", nil, "pat.create"},
		{"ClusterService", "GetV2Capacity", nil, "v2_capacity.get"},
		{"AuthService", "Login", nil, "auth.login"},
		{"PATService", "Rotate", nil, "pat.rotate"},
	}
	for _, tt := range tests {
		got := observability.ActionFromRPC(methodDescriptor(t, tt.service, tt.method, tt.action))
		if got != tt.want {
			t.Errorf("ActionFromRPC(%s.%s) = %q, want %q", tt.service, tt.method, got, tt.want)
		}
	}
}
