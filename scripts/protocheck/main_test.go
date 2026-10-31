package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"google.golang.org/protobuf/encoding/prototext"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/known/emptypb"

	"github.com/idekube-project/idekube-platform/internal/gen/idekube"
)

func fixtureSet(t *testing.T, names ...string) *descriptorpb.FileDescriptorSet {
	t.Helper()
	set := &descriptorpb.FileDescriptorSet{File: []*descriptorpb.FileDescriptorProto{
		protodesc.ToFileDescriptorProto(descriptorpb.File_google_protobuf_descriptor_proto),
		protodesc.ToFileDescriptorProto(emptypb.File_google_protobuf_empty_proto),
		protodesc.ToFileDescriptorProto(idekube.File_idekube_annotations_proto),
	}}
	for _, name := range names {
		raw, err := os.ReadFile(filepath.Join("testdata", name+".textproto"))
		if err != nil {
			t.Fatal(err)
		}
		file := &descriptorpb.FileDescriptorProto{}
		if err := prototext.Unmarshal(raw, file); err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		set.File = append(set.File, file)
	}
	return set
}

func fixtureFiles(t *testing.T, names ...string) *protoregistry.Files {
	t.Helper()
	files, err := protodesc.NewFiles(fixtureSet(t, names...))
	if err != nil {
		t.Fatalf("build fixture descriptors: %v", err)
	}
	return files
}

func checkLines(files *protoregistry.Files, persisted ...protoreflect.FullName) ([]string, []string) {
	findings, notes := check(files, persisted)
	lines := make([]string, 0, len(findings))
	for _, f := range findings {
		lines = append(lines, f.String())
	}
	return lines, notes
}

func assertLines(t *testing.T, kind string, got, want []string) {
	t.Helper()
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("%s:\n%s\nwant:\n%s", kind, strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// AC-TEN-020 groundwork: an RPC without an authorization declaration, or with both kinds, is reported at the RPC.
func TestAuthzRule(t *testing.T) {
	got, _ := checkLines(fixtureFiles(t, "authz"))
	assertLines(t, "findings", got, []string{
		"idekube/access/v1/access.proto: [authz] method idekube.access.v1.AgentService.Connect declares both (idekube.authz).permission \"thing.read\" and service principal AGENT",
		"idekube/access/v1/access.proto: [authz] method idekube.access.v1.UserService.DeleteThing declares neither (idekube.authz).permission nor a (idekube.service_authz).principal on its service",
	})
}

func writeImage(t *testing.T, names ...string) string {
	t.Helper()
	raw, err := proto.Marshal(fixtureSet(t, names...))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "image.binpb")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestRunExitCodes(t *testing.T) {
	clean := writeImage(t, "other")
	violating := writeImage(t, "credential", "events")
	tests := []struct {
		name       string
		args       []string
		want       int
		wantStdout string
	}{
		{name: "clean image", args: []string{clean}, want: 0},
		{name: "pending listed message", args: []string{"-persisted-messages", "idekube.absent.v1.Thing", clean}, want: 0,
			wantStdout: "note: persisted message idekube.absent.v1.Thing is not checked yet: no file declares its package\n"},
		{name: "violations", args: []string{violating}, want: exitViolations,
			wantStdout: "idekube/fixture/v1/events.proto:13:3: [secret-containment] persisted message idekube.fixture.v1.Leaky"},
		{name: "missing image", args: []string{filepath.Join(t.TempDir(), "missing.binpb")}, want: exitViolations},
		{name: "no image", args: nil, want: exitUsage},
		{name: "two images", args: []string{clean, clean}, want: exitUsage},
		{name: "invalid listed name", args: []string{"-persisted-messages", "not a name", clean}, want: exitUsage},
		{name: "unknown flag", args: []string{"-bogus", clean}, want: exitUsage},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout bytes.Buffer
			got, err := run(tt.args, &stdout)
			if got != tt.want || (err == nil) != (tt.want == 0) {
				t.Fatalf("run(%v) = %d, %v; want %d\nstdout: %s", tt.args, got, err, tt.want, &stdout)
			}
			if !strings.Contains(stdout.String(), tt.wantStdout) {
				t.Errorf("stdout = %q, want it to contain %q", stdout.String(), tt.wantStdout)
			}
		})
	}
}
