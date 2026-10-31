package main

import (
	"bytes"
	"strings"
	"testing"
)

// AC-PLG-007 / AC-INV-PLG-001: every layering, cycle, blank-import, and lease-caller rule fires on the fixture
// module, and nothing else does. Package-level findings come first, then findings with a source position.
func TestCheckReportsEveryRuleViolation(t *testing.T) {
	violations, err := check("testdata/arch")
	if err != nil {
		t.Fatal(err)
	}
	got := make([]string, 0, len(violations))
	for _, v := range violations {
		got = append(got, v.String())
	}
	want := []string{
		"internal/core/crypto imports internal/core/plugin: L0 crypto must not import the upper L0 plugin",
		"internal/core/foo: unknown core module \"foo\"; add it to the module layer table",
		"internal/core/iam imports internal/config: internal/core may import only core modules, generated code, and leaf helpers",
		"internal/core/iam imports internal/core/tenancy: L1 iam must not import the upper L2 tenancy",
		"internal/core/observability imports internal/core/observability/service: L0 observability must not import the upper L6 observability/service",
		"internal/core/observability/service imports internal/core/gateway: L6 observability/service and L6 gateway share a layer and observability/service -> gateway is not a declared same-layer edge",
		"internal/core/runtime imports internal/core/scm: L3 runtime and L3 scm share a layer and runtime -> scm is not a declared same-layer edge",
		"internal/core/scm/sub imports internal/core/runtime: L3 scm and L3 runtime share a layer and scm -> runtime is not a declared same-layer edge",
		"internal/core/storage imports internal/gen/idekube/x/v1/xv1plugin: plugin bindings are for process assembly; core modules receive the decorated client interface",
		"internal/gen/idekube/x/v1 imports internal/core/db: generated code and leaf helpers must not depend on any internal/core, assembly, or plugin package",
		"internal/gen/idekube/x/v1/xv1plugin imports internal/core/iam: a generated plugin binding may import only generated code and internal/core/plugin",
		"module import cycle among gateway, observability/service",
		"module import cycle among runtime, scm",
		"cmd/x/main.go:3:8: blank import of fixture.test/arch/plugins/runtime/fake; register builtin plugins explicitly in process assembly",
		"cmd/x/main_test.go:6:2: blank import of fixture.test/arch/plugins/runtime/fake; register builtin plugins explicitly in process assembly",
		"internal/core/workspace/workspace.go:9:42: only internal/core/runtime may use db.ShardLeaseStore",
		"internal/core/workspace/workspace.go:13:18: only internal/core/runtime may call db.ShardLeaseStore.Acquire",
		"internal/core/workspace/workspace.go:18:37: only internal/core/runtime may call db.ShardLeaseStore.Release",
		"internal/server/server.go:6:2: blank import of fixture.test/arch/plugins/runtime/fake; register builtin plugins explicitly in process assembly",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("violations:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestRunExitCodes(t *testing.T) {
	tests := []struct {
		args []string
		want int
	}{
		{[]string{"testdata/clean"}, 0},
		{[]string{"testdata/arch"}, exitViolations},
		{[]string{"testdata/missing"}, exitViolations},
		{nil, exitUsage},
		{[]string{"testdata/clean", "testdata/arch"}, exitUsage},
	}
	for _, tt := range tests {
		var stdout bytes.Buffer
		got, err := run(tt.args, &stdout)
		if got != tt.want || (err == nil) != (tt.want == 0) {
			t.Errorf("run(%v) = %d, %v; want %d\nstdout: %s", tt.args, got, err, tt.want, &stdout)
		}
	}
}
