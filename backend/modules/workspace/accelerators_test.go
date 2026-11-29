package workspace

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/idekube-project/idekube-platform/backend/modules/team"
	"github.com/idekube-project/idekube-platform/backend/modules/template"
	"github.com/idekube-project/idekube-platform/backend/modules/workspace/store"
	"github.com/idekube-project/idekube-platform/backend/worker"
)

func TestEquipMultiAcceleratorValidationAndSync(t *testing.T) {
	spec := template.Spec{Resources: template.Resources{Accelerators: []string{"a100", "t4", "l4"}}}

	w := store.Workspace{CPUm: 2000, MemoryMB: 4096}
	if err := equip(spec, &w, []AcceleratorRequest{{Class: "t4", Count: 2}, {Class: "a100", Count: 1}}); err != nil {
		t.Fatalf("equip valid multi-accelerator: %v", err)
	}
	if w.GPU != 3 || w.Accelerator != "a100" {
		t.Fatalf("legacy columns = (gpu=%d, acc=%q), want (3, a100)", w.GPU, w.Accelerator)
	}
	decoded := DecodeAccelerators(w.Accelerators, w.Accelerator, w.GPU)
	if len(decoded) != 2 || decoded[0] != (AcceleratorRequest{Class: "a100", Count: 1}) || decoded[1] != (AcceleratorRequest{Class: "t4", Count: 2}) {
		t.Fatalf("decoded = %+v, want sorted [a100:1, t4:2]", decoded)
	}

	// Holdings and load include every class and total gpu.
	held := holdings(w)
	if held["gpu"] != 3 || held[team.Devices("a100")] != 1 || held[team.Devices("t4")] != 2 {
		t.Fatalf("holdings = %v", held)
	}
	ld := load(w)
	if ld.Devices["a100"] != 1 || ld.Devices["t4"] != 2 {
		t.Fatalf("load.Devices = %v", ld.Devices)
	}

	// Need requires MultiAccelerator only when >1 class, and together preserves it alongside Gang.
	n := together(need(spec, w, ""), 3)
	if !slices.Contains(n.Features, worker.MultiAccelerator) || !slices.Contains(n.Features, worker.Gang) {
		t.Fatalf("features = %v, want MultiAccelerator and Gang", n.Features)
	}

	// Single class does not require MultiAccelerator.
	if err := equip(spec, &w, []AcceleratorRequest{{Class: "t4", Count: 2}}); err != nil {
		t.Fatalf("equip single: %v", err)
	}
	if n1 := need(spec, w, ""); slices.Contains(n1.Features, worker.MultiAccelerator) {
		t.Fatalf("single accelerator unexpectedly required %v", n1.Features)
	}

	// Clearing devices clears legacy columns too.
	if err := equip(spec, &w, nil); err != nil {
		t.Fatalf("equip empty: %v", err)
	}
	if w.GPU != 0 || w.Accelerator != "" || string(w.Accelerators) != "[]" {
		t.Fatalf("cleared = (gpu=%d, acc=%q, raw=%s)", w.GPU, w.Accelerator, string(w.Accelerators))
	}

	// Legacy fallback when JSONB column is empty.
	legacy := DecodeAccelerators(json.RawMessage("[]"), "nvidia", 2)
	if len(legacy) != 1 || legacy[0] != (AcceleratorRequest{Class: "nvidia", Count: 2}) {
		t.Fatalf("legacy fallback = %+v", legacy)
	}

	// Rejects duplicates, unoffered classes, and >64 total.
	for name, bad := range map[string][]AcceleratorRequest{
		"duplicate": {{Class: "t4", Count: 1}, {Class: "t4", Count: 2}},
		"unoffered": {{Class: "h100", Count: 1}},
		"over64":    {{Class: "a100", Count: 33}, {Class: "t4", Count: 32}},
		"empty":     {{Class: "", Count: 1}},
		"zero":      {{Class: "t4", Count: 0}},
	} {
		if err := equip(spec, &w, bad); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
}

func TestNeedRequiresTaskRootWhenTemplateHasRootTasks(t *testing.T) {
	w := store.Workspace{CPUm: 2000, MemoryMB: 4096}
	plain := template.Spec{Tasks: []template.Task{{Name: "deps", Init: "echo hi"}}}
	if n := need(plain, w, ""); slices.Contains(n.Features, worker.TaskRoot) {
		t.Fatalf("plain template unexpectedly required TaskRoot: %v", n.Features)
	}

	privileged := template.Spec{
		Resources: template.Resources{Accelerators: []string{"a100", "t4"}},
		Tasks:     []template.Task{{Name: "setup", Init: "mkdir -p /etc/idekube", Root: true}},
	}
	if err := equip(privileged, &w, []AcceleratorRequest{{Class: "a100", Count: 1}, {Class: "t4", Count: 1}}); err != nil {
		t.Fatalf("equip: %v", err)
	}
	n := together(need(privileged, w, ""), 2)
	for _, want := range []worker.Feature{worker.MultiAccelerator, worker.TaskRoot, worker.Gang} {
		if !slices.Contains(n.Features, want) {
			t.Errorf("features = %v, missing %s", n.Features, want)
		}
	}
}
