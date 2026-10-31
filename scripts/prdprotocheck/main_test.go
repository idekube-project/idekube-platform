package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/emptypb"

	corev1 "github.com/idekube-project/idekube-platform/internal/gen/idekube/plugin/core/v1"
)

// treeImage stands in for the buf image of proto/: the plugin core protos.
func treeImage(t *testing.T) string {
	t.Helper()
	set := &descriptorpb.FileDescriptorSet{File: []*descriptorpb.FileDescriptorProto{
		protodesc.ToFileDescriptorProto(descriptorpb.File_google_protobuf_descriptor_proto),
		protodesc.ToFileDescriptorProto(durationpb.File_google_protobuf_duration_proto),
		protodesc.ToFileDescriptorProto(emptypb.File_google_protobuf_empty_proto),
		protodesc.ToFileDescriptorProto(corev1.File_idekube_plugin_core_v1_options_proto),
		protodesc.ToFileDescriptorProto(corev1.File_idekube_plugin_core_v1_plugin_info_proto),
	}}
	raw, err := proto.Marshal(set)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "image.binpb")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func fixtureArgs(t *testing.T, extra ...string) []string {
	return append([]string{
		"-image", treeImage(t),
		"-baseline", "testdata/baseline.txt",
		"-frame-packages", "idekube.fixture.agent.v1",
		"-module", "core=kernel",
	}, append(extra, "testdata/docs/agent/interfaces.md", "testdata/docs/core/interfaces.md")...)
}

// T-BASE-12 proto criterion: an undefined or unqualified protocol frame fails even when the baseline lists it, a gap
// missing from the baseline fails, and a baseline entry whose gap no longer occurs fails; known gaps of every kind
// pass, and *Request/*Response wrappers, google.protobuf types, and types of the proto/ tree are never gaps.
func TestRunReportsFramesNewGapsAndStaleEntries(t *testing.T) {
	var stdout bytes.Buffer
	code, err := run(fixtureArgs(t), &stdout)
	if code != exitViolations || err == nil {
		t.Fatalf("run = %d, %v; want %d with an error", code, err, exitViolations)
	}
	want := []string{
		"testdata/docs/agent/interfaces.md:14: [unqualified] protocol frame: Capacity is not visible from idekube.fixture.agent.v1; write the fully qualified name; defined as idekube.fixture.core.v1.Capacity (field idekube.fixture.agent.v1.Hello.capacity)",
		"testdata/docs/agent/interfaces.md:22: [undefined] protocol frame: Command, referenced in idekube.fixture.agent.v1, is defined in no proto block, in proto/, or in google.protobuf (field idekube.fixture.agent.v1.ControlFrame.command)",
		"testdata/docs/core/interfaces.md:15: [undefined] not in baseline: Status, referenced in idekube.fixture.core.v1, is defined in no proto block, in proto/, or in google.protobuf (field idekube.fixture.core.v1.Condition.status)",
		`testdata/baseline.txt:8: stale baseline entry "undefined idekube.fixture.core.v1 Gone": the gap no longer occurs; delete the line`,
		"prdprotocheck: 2 gap(s) in protocol frames, 1 gap(s) not in the baseline, 1 stale baseline entr(ies), 4 known gap(s)",
	}
	if got := strings.TrimSuffix(stdout.String(), "\n"); got != strings.Join(want, "\n") {
		t.Fatalf("stdout:\n%s\nwant:\n%s", got, strings.Join(want, "\n"))
	}
}

func TestRunVerboseListsKnownGapsAndExcludedFrames(t *testing.T) {
	var stdout bytes.Buffer
	if code, _ := run(fixtureArgs(t, "-v"), &stdout); code != exitViolations {
		t.Fatalf("run = %d, want %d", code, exitViolations)
	}
	for _, want := range []string{
		"testdata/docs/core/interfaces.md:8: [undefined] known: Descriptor, referenced in idekube.fixture.core.v1, is defined in no proto block, in proto/, or in google.protobuf (response of rpc idekube.fixture.core.v1.CoreService.Describe)",
		`testdata/docs/core/interfaces.md:9: [placeholder] known: rpc idekube.fixture.core.v1.CoreService.Validate has "..." instead of a message (request of rpc idekube.fixture.core.v1.CoreService.Validate)`,
		`testdata/docs/core/interfaces.md:9: [placeholder] known: rpc idekube.fixture.core.v1.CoreService.Validate has "..." instead of a message (response of rpc idekube.fixture.core.v1.CoreService.Validate)`,
		"testdata/docs/core/interfaces.md:16: [duplicate] known: idekube.fixture.core.v1.Health is defined more than once; first defined at testdata/docs/core/interfaces.md:12 (message idekube.fixture.core.v1.Health)",
		"testdata/docs/core/interfaces.md:25: [unqualified] known: Health is not visible from idekube.kernel.v1; write the fully qualified name; defined as idekube.fixture.core.v1.Health (response of rpc idekube.kernel.v1.CoreAdminService.GetHealth)",
		"testdata/docs/agent/interfaces.md:11: [info] protocol frame RegisterRequest is not defined (request of rpc idekube.fixture.agent.v1.AgentService.Register); *Request/*Response types are outside the criterion",
		"testdata/docs/agent/interfaces.md:11: [info] protocol frame RegisterResponse is not defined (response of rpc idekube.fixture.agent.v1.AgentService.Register); *Request/*Response types are outside the criterion",
	} {
		if !strings.Contains(stdout.String(), want+"\n") {
			t.Errorf("verbose output lacks\n%s\ngot:\n%s", want, &stdout)
		}
	}
	for _, unwanted := range []string{"GetRequest", "ListThings", "Timestamp", "PluginDescriptor", "Phase", "Thing,", "MethodOptions"} {
		if strings.Contains(stdout.String(), unwanted) {
			t.Errorf("verbose output reports %s, which is defined or outside the criterion:\n%s", unwanted, &stdout)
		}
	}
}

func TestRunPassesWhenEveryGapIsKnown(t *testing.T) {
	var stdout bytes.Buffer
	code, err := run([]string{
		"-image", treeImage(t),
		"-baseline", "testdata/clean/baseline.txt",
		"-frame-packages", "idekube.fixture.gateway.v1",
		"testdata/clean/gateway/interfaces.md",
	}, &stdout)
	if code != 0 || err != nil {
		t.Fatalf("run = %d, %v; want 0\nstdout: %s", code, err, &stdout)
	}
	if want := "prdprotocheck: 0 gap(s) in protocol frames, 0 gap(s) not in the baseline, 0 stale baseline entr(ies), 0 known gap(s)\n"; stdout.String() != want {
		t.Errorf("stdout = %q, want %q", stdout.String(), want)
	}
}

func TestRunRejectsBadInvocations(t *testing.T) {
	image := treeImage(t)
	docs := []string{"testdata/docs/agent/interfaces.md", "testdata/docs/core/interfaces.md"}
	tests := []struct {
		name    string
		args    []string
		want    int
		wantErr string
	}{
		{name: "no docs", args: []string{"-image", image, "-baseline", "testdata/baseline.txt", "-frame-packages", "a.v1"}, want: exitUsage, wantErr: "usage"},
		{name: "no frame packages", args: append([]string{"-image", image, "-baseline", "testdata/baseline.txt"}, docs...), want: exitUsage, wantErr: "usage"},
		{name: "bad module mapping", args: append([]string{"-module", "core", "-image", image, "-baseline", "testdata/baseline.txt", "-frame-packages", "a.v1"}, docs...), want: exitUsage, wantErr: "<dir>=<module>"},
		{name: "frame package without services", args: append([]string{"-image", image, "-baseline", "testdata/baseline.txt", "-frame-packages", "idekube.fixture.absent.v1", "-module", "core=kernel"}, docs...), want: exitViolations, wantErr: "frame package idekube.fixture.absent.v1 has no service"},
		{name: "missing image", args: append([]string{"-image", filepath.Join(t.TempDir(), "none"), "-baseline", "testdata/baseline.txt", "-frame-packages", "a.v1", "-module", "core=kernel"}, docs...), want: exitViolations, wantErr: "read image"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout bytes.Buffer
			code, err := run(tt.args, &stdout)
			if code != tt.want || err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("run = %d, %v; want %d with an error containing %q", code, err, tt.want, tt.wantErr)
			}
		})
	}
}

func TestReadBaselineRejectsMalformedFiles(t *testing.T) {
	tests := map[string]string{
		"undefined idekube.x.v1\n":                                      "want \"<",
		"missing idekube.x.v1 Foo\n":                                    "want \"<",
		"undefined idekube.x.v1 Foo\n# c\nundefined idekube.x.v1 Foo\n": ":3: duplicate of line 1",
	}
	for content, wantErr := range tests {
		path := filepath.Join(t.TempDir(), "baseline.txt")
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := readBaseline(path); err == nil || !strings.Contains(err.Error(), wantErr) {
			t.Errorf("readBaseline(%q) error = %v, want one containing %q", content, err, wantErr)
		}
	}
}
