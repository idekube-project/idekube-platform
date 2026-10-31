package plugingen

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/compiler/protogen"
	"google.golang.org/protobuf/encoding/prototext"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/pluginpb"

	corev1 "github.com/idekube-project/idekube-platform/internal/gen/idekube/plugin/core/v1"
)

func loadFixture(t *testing.T, name string) *descriptorpb.FileDescriptorProto {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	file := &descriptorpb.FileDescriptorProto{}
	if err := prototext.Unmarshal(raw, file); err != nil {
		t.Fatalf("parse %s: %v", name, err)
	}
	return file
}

func generate(t *testing.T, file *descriptorpb.FileDescriptorProto) (*pluginpb.CodeGeneratorResponse, error) {
	t.Helper()
	request := &pluginpb.CodeGeneratorRequest{
		FileToGenerate: []string{file.GetName()},
		Parameter:      proto.String("paths=source_relative"),
		ProtoFile: []*descriptorpb.FileDescriptorProto{
			protodesc.ToFileDescriptorProto(descriptorpb.File_google_protobuf_descriptor_proto),
			protodesc.ToFileDescriptorProto(durationpb.File_google_protobuf_duration_proto),
			protodesc.ToFileDescriptorProto(emptypb.File_google_protobuf_empty_proto),
			protodesc.ToFileDescriptorProto(corev1.File_idekube_plugin_core_v1_options_proto),
			protodesc.ToFileDescriptorProto(corev1.File_idekube_plugin_core_v1_plugin_info_proto),
			file,
		},
	}
	plugin, err := protogen.Options{}.New(request)
	if err != nil {
		t.Fatal(err)
	}
	if err := Generate(plugin); err != nil {
		return nil, err
	}
	return plugin.Response(), nil
}

func TestGenerateEmitsBindingAndSpecInASubpackage(t *testing.T) {
	response, err := generate(t, loadFixture(t, "sample.textproto"))
	if err != nil {
		t.Fatal(err)
	}
	if len(response.GetFile()) != 1 {
		t.Fatalf("generated %d files, want 1", len(response.GetFile()))
	}
	file := response.GetFile()[0]
	if got, want := file.GetName(), "idekube/plugin/sample/v1/samplev1plugin/sample.plugin.go"; got != want {
		t.Fatalf("file = %s, want %s", got, want)
	}
	for _, want := range []string{
		"package samplev1plugin",
		"func SamplePointSpec() plugin.ExtensionPointSpec",
		`Name:              "sample.store.v1"`,
		"Cardinality:       plugin.CardinalityOne",
		"DefaultTimeout:    500 * time.Millisecond",
		`InterfaceVersions: []string{"1.0", "1.1"}`,
		"func NewSampleBinding() plugin.Binding[v1.SampleServer, v1.SampleClient]",
		"Remote: v1.NewSampleClient",
		"IdempotentRead: true",
		"return plugin.LocalClientStream(ctx, c.server.Put), nil",
		"return plugin.LocalServerStream(ctx, in, c.server.Get), nil",
		"return plugin.LocalBidiStream(ctx, c.server.Sync), nil",
		"DefaultDeadline: 10 * time.Minute",
		"Class:             plugin.MethodLongLivedStream",
		"IdleTimeout:       15 * time.Second",
		"KeepaliveInterval: 5 * time.Second",
		"return plugin.InvokeBidiStream(ctx, c.inv, plugin.MethodSpec{",
	} {
		if !strings.Contains(file.GetContent(), want) {
			t.Errorf("generated code lacks %q", want)
		}
	}
	if strings.Contains(file.GetContent(), "\nvar ") {
		t.Error("generated code declares a package-level variable")
	}
}

// AC-PLG-007: a long_lived_stream method without keepalive_interval fails code generation.
func TestGenerateRejectsLongLivedStreamWithoutKeepalive(t *testing.T) {
	_, err := generate(t, loadFixture(t, "missing_keepalive.textproto"))
	if err == nil {
		t.Fatal("generation succeeded for a long-lived stream without keepalive_interval")
	}
	for _, want := range []string{"idekube.plugin.bad.v1.Bad.Watch", "requires a positive (idekube.plugin.core.v1.keepalive_interval)"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
}

func TestGenerateRejectsInvalidPluginOptions(t *testing.T) {
	method := func(file *descriptorpb.FileDescriptorProto, name string) *descriptorpb.MethodDescriptorProto {
		for _, m := range file.GetService()[0].GetMethod() {
			if m.GetName() == name {
				if m.Options == nil {
					m.Options = &descriptorpb.MethodOptions{}
				}
				return m
			}
		}
		panic("fixture has no method " + name)
	}
	point := func(file *descriptorpb.FileDescriptorProto) *corev1.ExtensionPointSpec {
		return proto.GetExtension(file.GetService()[0].GetOptions(), corev1.E_ExtensionPoint).(*corev1.ExtensionPointSpec)
	}
	tests := []struct {
		name   string
		mutate func(*descriptorpb.FileDescriptorProto)
		want   string
	}{
		{"missing extension point", func(f *descriptorpb.FileDescriptorProto) { f.GetService()[0].Options = nil },
			"missing option (idekube.plugin.core.v1.extension_point)"},
		{"unspecified cardinality", func(f *descriptorpb.FileDescriptorProto) {
			point(f).Cardinality = corev1.ExtensionPointSpec_CARDINALITY_UNSPECIFIED
		},
			"cardinality must be ONE or MANY"},
		{"no default timeout", func(f *descriptorpb.FileDescriptorProto) { point(f).DefaultTimeout = nil },
			"default_timeout is required"},
		{"no interface versions", func(f *descriptorpb.FileDescriptorProto) { point(f).InterfaceVersions = nil },
			"interface_versions is required"},
		{"malformed interface version", func(f *descriptorpb.FileDescriptorProto) { point(f).InterfaceVersions = []string{"v1"} },
			`interface version "v1" is not <major>.<minor>`},
		{"malformed point name", func(f *descriptorpb.FileDescriptorProto) { point(f).Name = "Sample" },
			`name "Sample" is not of the form`},
		{"point version differs from package", func(f *descriptorpb.FileDescriptorProto) { point(f).Name = "sample.store.v2" },
			"has a different version than package"},
		{"long-lived unary method", func(f *descriptorpb.FileDescriptorProto) {
			proto.SetExtension(method(f, "Describe").Options, corev1.E_LongLivedStream, true)
			proto.SetExtension(method(f, "Describe").Options, corev1.E_KeepaliveInterval, durationpb.New(time.Second))
		}, "Sample.Describe: (idekube.plugin.core.v1.long_lived_stream) needs a server or bidirectional stream"},
		{"long-lived client stream", func(f *descriptorpb.FileDescriptorProto) {
			proto.SetExtension(method(f, "Put").Options, corev1.E_LongLivedStream, true)
			proto.SetExtension(method(f, "Put").Options, corev1.E_KeepaliveInterval, durationpb.New(time.Second))
		}, "Sample.Put: (idekube.plugin.core.v1.long_lived_stream) needs a server or bidirectional stream"},
		{"long-lived stream with an overall deadline", func(f *descriptorpb.FileDescriptorProto) {
			proto.SetExtension(method(f, "Watch").Options, corev1.E_DefaultDeadline, durationpb.New(time.Minute))
		}, "Sample.Watch: a long_lived_stream has no overall deadline"},
		{"idle timeout not a multiple of the keepalive", func(f *descriptorpb.FileDescriptorProto) {
			proto.SetExtension(method(f, "Watch").Options, corev1.E_IdleTimeout, durationpb.New(12*time.Second))
		}, "is not an integer multiple of"},
		{"keepalive on a bounded stream", func(f *descriptorpb.FileDescriptorProto) {
			proto.SetExtension(method(f, "Get").Options, corev1.E_KeepaliveInterval, durationpb.New(time.Second))
		}, "Sample.Get: (idekube.plugin.core.v1.idle_timeout) and (idekube.plugin.core.v1.keepalive_interval) apply to long_lived_stream methods only"},
		{"idempotent read on a stream", func(f *descriptorpb.FileDescriptorProto) {
			proto.SetExtension(method(f, "Get").Options, corev1.E_IdempotentRead, true)
		}, "Sample.Get: (idekube.plugin.core.v1.idempotent_read) applies to unary methods only"},
		{"zero duration", func(f *descriptorpb.FileDescriptorProto) {
			proto.SetExtension(method(f, "Get").Options, corev1.E_DefaultDeadline, durationpb.New(0))
		}, "Sample.Get: option (idekube.plugin.core.v1.default_deadline): duration 0s 0ns is not positive"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			file := loadFixture(t, "sample.textproto")
			tt.mutate(file)
			_, err := generate(t, file)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want one containing %q", err, tt.want)
			}
		})
	}
}

func TestGenerateSkipsPluginInfoAndNonPluginPackages(t *testing.T) {
	for _, file := range []*descriptorpb.FileDescriptorProto{
		protodesc.ToFileDescriptorProto(corev1.File_idekube_plugin_core_v1_plugin_info_proto),
		protodesc.ToFileDescriptorProto(corev1.File_idekube_plugin_core_v1_options_proto),
	} {
		request := &pluginpb.CodeGeneratorRequest{
			FileToGenerate: []string{file.GetName()},
			Parameter:      proto.String("paths=source_relative"),
			ProtoFile: []*descriptorpb.FileDescriptorProto{
				protodesc.ToFileDescriptorProto(descriptorpb.File_google_protobuf_descriptor_proto),
				protodesc.ToFileDescriptorProto(durationpb.File_google_protobuf_duration_proto),
				protodesc.ToFileDescriptorProto(emptypb.File_google_protobuf_empty_proto),
				protodesc.ToFileDescriptorProto(corev1.File_idekube_plugin_core_v1_options_proto),
				file,
			},
		}
		if file.GetName() == "idekube/plugin/core/v1/options.proto" {
			request.ProtoFile = request.ProtoFile[:4]
		}
		plugin, err := protogen.Options{}.New(request)
		if err != nil {
			t.Fatal(err)
		}
		if err := Generate(plugin); err != nil {
			t.Fatalf("%s: %v", file.GetName(), err)
		}
		if files := plugin.Response().GetFile(); len(files) != 0 {
			t.Fatalf("%s: generated %d files, want none", file.GetName(), len(files))
		}
	}

	sample := loadFixture(t, "sample.textproto")
	sample.Package = proto.String("idekube.sample.v1")
	sample.GetService()[0].Options = nil
	for _, m := range sample.GetService()[0].GetMethod() {
		m.InputType = proto.String(strings.Replace(m.GetInputType(), ".idekube.plugin.sample.v1.", ".idekube.sample.v1.", 1))
		m.OutputType = proto.String(strings.Replace(m.GetOutputType(), ".idekube.plugin.sample.v1.", ".idekube.sample.v1.", 1))
	}
	if response, err := generate(t, sample); err != nil || len(response.GetFile()) != 0 {
		t.Fatalf("non-plugin package: %v, %d files; want no files", err, len(response.GetFile()))
	}
}
