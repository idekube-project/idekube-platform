package version

import (
	"bytes"
	"io"
	"runtime/debug"
	"strings"
	"testing"
)

func TestResolve(t *testing.T) {
	stamped := &debug.BuildInfo{
		Main: debug.Module{Version: "v0.0.0-20261031000000-0123456789ab+dirty"},
		Settings: []debug.BuildSetting{
			{Key: "vcs.revision", Value: "0123456789abcdef"},
			{Key: "vcs.time", Value: "2026-10-31T00:00:00Z"},
			{Key: "vcs.modified", Value: "true"},
		},
	}
	linked := Info{GitVersion: "v1.2.3", GitCommit: "fedcba", GitTreeState: "clean", BuildDate: "2026-10-31T12:00:00Z"}

	tests := []struct {
		name      string
		linked    Info
		buildInfo *debug.BuildInfo
		want      Info
	}{
		{
			name:      "linker values win over stamped VCS metadata",
			linked:    linked,
			buildInfo: stamped,
			want:      linked,
		},
		{
			name:      "stamped VCS metadata fills missing linker values except the build date",
			buildInfo: stamped,
			want: Info{
				GitVersion:   "v0.0.0-20261031000000-0123456789ab+dirty",
				GitCommit:    "0123456789abcdef",
				GitTreeState: "dirty",
				BuildDate:    unknown,
			},
		},
		{
			name: "unmodified checkout is clean",
			buildInfo: &debug.BuildInfo{Settings: []debug.BuildSetting{
				{Key: "vcs.revision", Value: "0123456789abcdef"},
				{Key: "vcs.modified", Value: "false"},
			}},
			want: Info{GitVersion: unknown, GitCommit: "0123456789abcdef", GitTreeState: "clean", BuildDate: unknown},
		},
		{
			name:      "devel main module version is not a version",
			buildInfo: &debug.BuildInfo{Main: debug.Module{Version: "(devel)"}},
			want:      Info{GitVersion: unknown, GitCommit: unknown, GitTreeState: unknown, BuildDate: unknown},
		},
		{
			name: "no build info and no linker values",
			want: Info{GitVersion: unknown, GitCommit: unknown, GitTreeState: unknown, BuildDate: unknown},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := resolve(tt.linked, tt.buildInfo)
			if got.GoVersion == "" || got.Platform == "" {
				t.Fatalf("runtime fields must always be set: %+v", got)
			}
			got.GoVersion, got.Platform = "", ""
			if got != tt.want {
				t.Fatalf("resolve() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestCommandPrintsResolvedInfo(t *testing.T) {
	var out bytes.Buffer
	command := NewCommand()
	command.SetOut(&out)
	command.SetErr(io.Discard)
	command.SetArgs([]string{})
	if err := command.Execute(); err != nil {
		t.Fatalf("execute version command: %v", err)
	}
	info := Get()
	for _, line := range []string{"GitVersion:   " + info.GitVersion, "GitCommit:    " + info.GitCommit, "Platform:     " + info.Platform} {
		if !strings.Contains(out.String(), line+"\n") {
			t.Errorf("output %q lacks line %q", out.String(), line)
		}
	}

	command.SetArgs([]string{"unexpected"})
	if err := command.Execute(); err == nil {
		t.Fatal("version command must reject positional arguments")
	}
}
