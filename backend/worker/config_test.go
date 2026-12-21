package worker

import (
	"maps"
	"strings"
	"testing"
)

func TestAcceleratorClassUnitResourcesAndPoolKey(t *testing.T) {
	plain := AcceleratorClass{Name: "nvidia", Resource: "nvidia.com/gpu"}
	if plain.NeedsSliceFeature() {
		t.Fatal("plain accelerator class should not require slice feature")
	}
	if !maps.Equal(plain.UnitResources(), map[string]int64{"nvidia.com/gpu": 1}) {
		t.Fatalf("plain UnitResources = %v", plain.UnitResources())
	}
	if pk := plain.PoolKey(); pk != "" {
		t.Fatalf("empty selector/tolerations PoolKey = %q, want empty", pk)
	}

	slice := AcceleratorClass{
		Name:           "ascend-910b3-1-4",
		Resource:       "huawei.com/Ascend910B3",
		ExtraResources: map[string]int64{"huawei.com/Ascend910B3-memory": 16000},
		NodeSelector:   map[string]string{"accelerator": "ascend-910b3", "zone": "a"},
		Tolerations: []Toleration{
			{Key: "t2", Operator: "Exists", Effect: "NoSchedule"},
			{Key: "t1", Operator: "Equal", Value: "v", Effect: "NoSchedule"},
		},
	}
	if !slice.NeedsSliceFeature() {
		t.Fatal("class with ExtraResources must require slice feature")
	}
	wantUnits := map[string]int64{
		"huawei.com/Ascend910B3":        1,
		"huawei.com/Ascend910B3-memory": 16000,
	}
	if !maps.Equal(slice.UnitResources(), wantUnits) {
		t.Fatalf("slice UnitResources = %v, want %v", slice.UnitResources(), wantUnits)
	}

	// Reordered selectors and duplicated/reordered tolerations must yield the exact same PoolKey.
	sibling := AcceleratorClass{
		Name:           "ascend-910b3-1-8",
		Resource:       "huawei.com/Ascend910B3",
		ExtraResources: map[string]int64{"huawei.com/Ascend910B3-memory": 8000},
		NodeSelector:   map[string]string{"zone": "a", "accelerator": "ascend-910b3"},
		Tolerations: []Toleration{
			{Key: "t1", Operator: "Equal", Value: "v", Effect: "NoSchedule"},
			{Key: "t2", Operator: "Exists", Effect: "NoSchedule"},
			{Key: "t1", Operator: "Equal", Value: "v", Effect: "NoSchedule"},
		},
	}
	if slice.PoolKey() == "" || slice.PoolKey() != sibling.PoolKey() {
		t.Fatalf("sibling PoolKeys differ: %q vs %q", slice.PoolKey(), sibling.PoolKey())
	}

	otherPool := AcceleratorClass{
		Name:         "t4-1-2",
		Resource:     "nvidia.com/gpu",
		NodeSelector: map[string]string{"gpu-model": "t4"},
	}
	if slice.PoolKey() == otherPool.PoolKey() {
		t.Fatalf("disjoint pools collided on PoolKey %q", slice.PoolKey())
	}

	// Repeating Resource in ExtraResources overrides per-unit quantity.
	multiUnit := AcceleratorClass{
		Name:           "vgpu-4u",
		Resource:       "vendor.io/vgpu-unit",
		ExtraResources: map[string]int64{"vendor.io/vgpu-unit": 4},
	}
	if got := multiUnit.UnitResources()["vendor.io/vgpu-unit"]; got != 4 {
		t.Fatalf("overridden primary unit = %d, want 4", got)
	}
}

func TestConfigValidateAcceleratorSlices(t *testing.T) {
	valid := DefaultConfig()
	valid.Accelerators = []AcceleratorClass{
		{
			Name:           "ascend-910b3-1-4",
			Title:          "Ascend 910B3 1/4",
			Description:    "16 GB HBM",
			Resource:       "huawei.com/Ascend910B3",
			ExtraResources: map[string]int64{"huawei.com/Ascend910B3-memory": 16000},
			NodeSelector:   map[string]string{"accelerator": "ascend-910b3"},
		},
		{
			Name:           "a100-1-4",
			Title:          "NVIDIA A100 1/4",
			Description:    "20 GB VRAM",
			Resource:       "nvidia.com/gpu",
			ExtraResources: map[string]int64{"nvidia.com/gpumem": 20480, "nvidia.com/gpucores": 25},
			SchedulerName:  "hami-scheduler",
			Annotations:    map[string]string{"nvidia.com/use-gputype": "A100"},
			NodeSelector:   map[string]string{"gpu-model": "a100"},
		},
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
	if err := DefaultConfig().Validate(); err != nil {
		t.Fatalf("DefaultConfig rejected: %v", err)
	}

	cases := []struct {
		name string
		accs []AcceleratorClass
	}{
		{
			name: "duplicate accelerator name",
			accs: []AcceleratorClass{
				{Name: "gpu", Resource: "nvidia.com/gpu"},
				{Name: "gpu", Resource: "nvidia.com/gpu"},
			},
		},
		{
			name: "built-in cpu resource",
			accs: []AcceleratorClass{{Name: "bad", Resource: "cpu"}},
		},
		{
			name: "built-in extra resource memory",
			accs: []AcceleratorClass{{Name: "bad", Resource: "nvidia.com/gpu", ExtraResources: map[string]int64{"memory": 1024}}},
		},
		{
			name: "built-in extra resource ephemeral-storage",
			accs: []AcceleratorClass{{Name: "bad", Resource: "nvidia.com/gpu", ExtraResources: map[string]int64{"ephemeral-storage": 10}}},
		},
		{
			name: "built-in requests prefix",
			accs: []AcceleratorClass{{Name: "bad", Resource: "nvidia.com/gpu", ExtraResources: map[string]int64{"requests.cpu": 1}}},
		},
		{
			name: "zero extra resource count",
			accs: []AcceleratorClass{{Name: "bad", Resource: "nvidia.com/gpu", ExtraResources: map[string]int64{"nvidia.com/gpumem": 0}}},
		},
		{
			name: "negative extra resource count",
			accs: []AcceleratorClass{{Name: "bad", Resource: "nvidia.com/gpu", ExtraResources: map[string]int64{"nvidia.com/gpumem": -100}}},
		},
		{
			name: "overflow extra resource count",
			accs: []AcceleratorClass{{Name: "bad", Resource: "nvidia.com/gpu", ExtraResources: map[string]int64{"nvidia.com/gpumem": maxExtraResourcePerUnit + 1}}},
		},
		{
			name: "invalid scheduler name",
			accs: []AcceleratorClass{{Name: "bad", Resource: "nvidia.com/gpu", SchedulerName: "Bad_Scheduler"}},
		},
		{
			name: "scheduler name too long",
			accs: []AcceleratorClass{{Name: "bad", Resource: "nvidia.com/gpu", SchedulerName: strings.Repeat("a", 64)}},
		},
		{
			name: "reserved idekube.io annotation",
			accs: []AcceleratorClass{{Name: "bad", Resource: "nvidia.com/gpu", Annotations: map[string]string{"idekube.io/sidecar-mtls": "0"}}},
		},
		{
			name: "reserved subdomain idekube.io annotation",
			accs: []AcceleratorClass{{Name: "bad", Resource: "nvidia.com/gpu", Annotations: map[string]string{"sub.idekube.io/x": "1"}}},
		},
		{
			name: "reserved kubernetes.io annotation",
			accs: []AcceleratorClass{{Name: "bad", Resource: "nvidia.com/gpu", Annotations: map[string]string{"kubernetes.io/ingress-bandwidth": "999M"}}},
		},
		{
			name: "reserved subdomain kubernetes.io annotation",
			accs: []AcceleratorClass{{Name: "bad", Resource: "nvidia.com/gpu", Annotations: map[string]string{"seccomp.security.alpha.kubernetes.io/pod": "unconfined"}}},
		},
		{
			name: "reserved k8s.v1.cni.cncf.io annotation",
			accs: []AcceleratorClass{{Name: "bad", Resource: "nvidia.com/gpu", Annotations: map[string]string{"k8s.v1.cni.cncf.io/networks": "admin"}}},
		},
		{
			name: "annotation control char",
			accs: []AcceleratorClass{{Name: "bad", Resource: "nvidia.com/gpu", Annotations: map[string]string{"nvidia.com/use-gputype": "A100\nBAD"}}},
		},
		{
			name: "annotation value too long",
			accs: []AcceleratorClass{{Name: "bad", Resource: "nvidia.com/gpu", Annotations: map[string]string{"nvidia.com/use-gputype": strings.Repeat("x", maxAnnotationValueLen+1)}}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := DefaultConfig()
			cfg.Accelerators = tc.accs
			if err := cfg.Validate(); err == nil {
				t.Fatalf("expected Validate() error for %s", tc.name)
			}
		})
	}
}

func TestResolveAcceleratorsSchedulerAndAnnotationsConflicts(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Accelerators = []AcceleratorClass{
		{
			Name:          "a",
			Resource:      "nvidia.com/gpu",
			SchedulerName: "hami-scheduler",
			Annotations:   map[string]string{"nvidia.com/use-gputype": "A100", "vendor.io/mode": "shared"},
		},
		{
			Name:          "b",
			Resource:      "vendor.io/other",
			SchedulerName: "hami-scheduler",
			Annotations:   map[string]string{"nvidia.com/use-gputype": "A100", "vendor.io/extra": "yes"},
		},
		{
			Name:          "sched-conflict",
			Resource:      "vendor.io/c",
			SchedulerName: "volcano",
		},
		{
			Name:        "ann-conflict",
			Resource:    "vendor.io/d",
			Annotations: map[string]string{"nvidia.com/use-gputype": "H100"},
		},
	}

	plan, problem := cfg.ResolveAccelerators("", []string{"a", "b"})
	if problem != "" {
		t.Fatalf("compatible classes failed: %s", problem)
	}
	if plan.SchedulerName != "hami-scheduler" {
		t.Fatalf("SchedulerName = %q, want hami-scheduler", plan.SchedulerName)
	}
	wantAnn := map[string]string{
		"nvidia.com/use-gputype": "A100",
		"vendor.io/mode":         "shared",
		"vendor.io/extra":        "yes",
	}
	if !maps.Equal(plan.Annotations, wantAnn) {
		t.Fatalf("Annotations = %v, want %v", plan.Annotations, wantAnn)
	}

	if _, problem := cfg.ResolveAccelerators("", []string{"a", "sched-conflict"}); problem != AcceleratorConflict {
		t.Fatalf("scheduler conflict: got %q, want %q", problem, AcceleratorConflict)
	}
	if _, problem := cfg.ResolveAccelerators("", []string{"a", "ann-conflict"}); problem != AcceleratorConflict {
		t.Fatalf("annotation conflict: got %q, want %q", problem, AcceleratorConflict)
	}
}

func TestValidateSubPath(t *testing.T) {
	valid := []string{
		"",
		"a",
		"course/lab/student",
		"cs101/lab-1/stu_42",
		"dir.v2/sub.dir",
		"a..b/c",
		".hidden/file",
		"..hidden",
		strings.Repeat("a", 512),
		"课程/实验1",
	}
	for _, p := range valid {
		if err := ValidateSubPath(p); err != nil {
			t.Errorf("ValidateSubPath(%q) unexpected error: %v", p, err)
		}
	}

	invalid := []string{
		"/",
		"/etc",
		"/a/b",
		"a/",
		"a/b/",
		".",
		"..",
		"./a",
		"a/.",
		"a/./b",
		"../sibling",
		"a/../b",
		"a/..",
		"a//b",
		"a///b",
		`a\b`,
		`..\sibling`,
		"a,b",
		"a,ro",
		" a",
		"a ",
		"a b",
		"a\tb",
		"a\nb",
		"a\rb",
		"a\u00a0b",
		"a\x00b",
		"a\x1fb",
		"a\x7fb",
		"a\u0085b",
		strings.Repeat("a", 513),
		strings.Repeat("中", 171), // 513 UTF-8 bytes
	}
	for _, p := range invalid {
		if err := ValidateSubPath(p); err == nil {
			t.Errorf("ValidateSubPath(%q) accepted invalid sub_path", p)
		}
	}
}

func TestConfigValidateCapacity(t *testing.T) {
	cfg := DefaultConfig()
	if cfg.Capacity.HasLimits() {
		t.Fatal("default config should have no logical capacity limits")
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("default config invalid: %v", err)
	}

	cfg.Capacity = CapacityConfig{
		CPUm:         8000,
		MemoryMB:     16384,
		StorageMB:    102400,
		Accelerators: map[string]int64{"nvidia": 2, "h100": 0},
	}
	if !cfg.Capacity.HasLimits() {
		t.Fatal("configured capacity should report HasLimits() == true")
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("valid capacity rejected: %v", err)
	}

	for _, tc := range []struct {
		name string
		cap  CapacityConfig
	}{
		{"negative cpu", CapacityConfig{CPUm: -1}},
		{"negative memory", CapacityConfig{MemoryMB: -1}},
		{"negative storage", CapacityConfig{StorageMB: -1}},
		{"empty accelerator class", CapacityConfig{Accelerators: map[string]int64{" ": 1}}},
		{"negative accelerator limit", CapacityConfig{Accelerators: map[string]int64{"nvidia": -1}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bad := DefaultConfig()
			bad.Capacity = tc.cap
			if err := bad.Validate(); err == nil {
				t.Fatalf("expected validation error for %s", tc.name)
			}
		})
	}
}
