package worker

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/worker"
)

func TestAWorkerSaysWhatItLacksForWhatRunsOnIt(t *testing.T) {
	cfg := worker.DefaultConfig()
	cfg.CPUOvercommit, cfg.MemoryOvercommit = 2, 1
	inv := Inventory{CPUm: 4000, MemoryMB: 8192, Accelerators: map[string]int64{"t4": 1}, ReportedAt: time.Now()}
	if lacks := shortfall(cfg, inv, Load{CPUm: 8000, MemoryMB: 8192}); lacks != "" {
		t.Errorf("what fits lacks %q", lacks)
	}
	lacks := shortfall(cfg, inv, Load{CPUm: 10000, MemoryMB: 9000, Devices: map[string]int64{"t4": 2, "a100": 1}})
	want := `5000 mCPU requested of 4000; 9000 MiB requested of 8192; ` +
		`1 accelerators of class "a100" of 0; 2 accelerators of class "t4" of 1`
	if lacks != want {
		t.Errorf("got %q, want %q", lacks, want)
	}
	if lacks := shortfall(cfg, Inventory{}, Load{CPUm: 10000}); lacks != "" {
		t.Errorf("a worker that reported nothing lacks %q", lacks)
	}
}

func TestAGroupGoesWhereThereIsRoomForAllOfIt(t *testing.T) {
	cfg := worker.DefaultConfig()
	cfg.CPUOvercommit, cfg.MemoryOvercommit = 2, 1
	inv := Inventory{
		CPUm: 8000, MemoryMB: 16384, LargestCPUm: 4000, LargestMemoryMB: 8192,
		Accelerators: map[string]int64{"t4": 2}, ReportedAt: time.Now(),
	}
	busy := Load{CPUm: 4000, MemoryMB: 4096, Devices: map[string]int64{"t4": 1}}
	for _, c := range []struct {
		name string
		need Need
		load Load
		fits bool
	}{
		{"four that fill an idle worker", Need{CPUm: 4000, MemoryMB: 4096, Count: 4}, Load{}, true},
		{"one more than it has", Need{CPUm: 4000, MemoryMB: 4096, Count: 5}, Load{}, false},
		{"what runs counts by its requests", Need{CPUm: 4000, MemoryMB: 4096, Count: 3}, busy, true},
		{"memory is requested whole", Need{CPUm: 1000, MemoryMB: 4096, Count: 4}, busy, false},
		{"no node is large enough", Need{CPUm: 9000, MemoryMB: 1024, Count: 2}, Load{}, false},
		{"devices for each", Need{CPUm: 100, MemoryMB: 100, Accelerator: "t4", Devices: 1, Count: 2}, busy, false},
		{"a worker that reported nothing", Need{CPUm: 4000, MemoryMB: 4096, Count: 100}, Load{}, true},
		{"one, on any node large enough", Need{CPUm: 4000, MemoryMB: 8192, Count: 1}, busy, true},
		{"one whose limit is past any node, within overcommit", Need{CPUm: 8000, MemoryMB: 1024, Count: 1}, Load{}, true},
		{"one, when what runs requests all there is", Need{CPUm: 100, MemoryMB: 100, Count: 1},
			Load{CPUm: 16000, MemoryMB: 1024}, false},
		{"one not started yet only has to fit on a node", Need{CPUm: 100, MemoryMB: 100},
			Load{CPUm: 16000, MemoryMB: 1024}, true},
		{"one that runs and grows counts what it holds", Need{CPUm: 8000, MemoryMB: 1024, Count: 1,
			Held: Load{CPUm: 8000, MemoryMB: 1024}}, Load{CPUm: 16000, MemoryMB: 1024}, true},
		{"one larger than any node", Need{CPUm: 100, MemoryMB: 9000, Count: 1}, Load{}, false},
		{"one with more devices than the worker has", Need{Accelerator: "t4", Devices: 3, Count: 1}, Load{}, false},
		{"one with a class the worker no longer has", Need{Accelerator: "a100", Devices: 1, Count: 1}, Load{}, false},
		{"a worker not heard from of late", Need{CPUm: 4000, MemoryMB: 4096, Count: 100}, Load{}, true},
	} {
		at := inv
		switch c.name {
		case "a worker that reported nothing":
			at = Inventory{}
		case "a worker not heard from of late":
			at.ReportedAt = time.Now().Add(-time.Hour)
		}
		if got := c.need.room(cfg, at, c.load) == ""; got != c.fits {
			t.Errorf("%s: fits %v, want %v", c.name, got, c.fits)
		}
	}
}

func TestMultiAcceleratorRoomAndUnmet(t *testing.T) {
	cfg := worker.DefaultConfig()
	cfg.Accelerators = []worker.AcceleratorClass{
		{Name: "a100", Resource: "nvidia.com/gpu", NodeSelector: map[string]string{"tier": "gpu"}},
		{Name: "t4", Resource: "nvidia.com/t4", NodeSelector: map[string]string{"tier": "gpu"}},
		{Name: "npu", Resource: "huawei.com/npu", NodeSelector: map[string]string{"tier": "npu"}},
	}
	inv := Inventory{
		CPUm: 8000, MemoryMB: 16384, LargestCPUm: 4000, LargestMemoryMB: 8192,
		Accelerators: map[string]int64{"a100": 2, "t4": 4}, ReportedAt: time.Now(),
	}
	busy := Load{CPUm: 1000, MemoryMB: 1024, Devices: map[string]int64{"a100": 1, "t4": 2}}

	// Compatible multi-class request fits when all classes have room.
	okNeed := Need{CPUm: 1000, MemoryMB: 1024, Accelerators: map[string]int64{"a100": 1, "t4": 2}, Count: 1}
	if unmet := okNeed.unmet(cfg); unmet != "" {
		t.Fatalf("compatible multi-class unmet = %q", unmet)
	}
	if lacks := okNeed.room(cfg, inv, busy); lacks != "" {
		t.Fatalf("compatible multi-class room = %q", lacks)
	}

	// Short on second class fails room check.
	shortNeed := Need{CPUm: 1000, MemoryMB: 1024, Accelerators: map[string]int64{"a100": 1, "t4": 3}, Count: 1}
	if lacks := shortNeed.room(cfg, inv, busy); lacks == "" {
		t.Fatal("expected room failure when t4 is short")
	}

	// Held devices of both classes are subtracted when updating a running workspace.
	heldNeed := Need{
		CPUm: 1000, MemoryMB: 1024, Accelerators: map[string]int64{"a100": 2, "t4": 3}, Count: 1,
		Held: Load{CPUm: 1000, MemoryMB: 1024, Devices: map[string]int64{"a100": 1, "t4": 2}},
	}
	if lacks := heldNeed.room(cfg, inv, busy); lacks != "" {
		t.Fatalf("running workspace updating its own devices: room = %q", lacks)
	}

	// Conflicting NodeSelector classes rejected by unmet.
	conflictNeed := Need{Accelerators: map[string]int64{"a100": 1, "npu": 1}}
	if unmet := conflictNeed.unmet(cfg); unmet == "" {
		t.Fatal("expected unmet for conflicting accelerator node selectors")
	}

	// Unoffered class rejected by unmet.
	missingNeed := Need{Accelerators: map[string]int64{"a100": 1, "h100": 1}}
	if unmet := missingNeed.unmet(cfg); unmet == "" {
		t.Fatal("expected unmet for unoffered class h100")
	}
}

func TestMixedSliceSharedPhysicalCapacityAntiOversell(t *testing.T) {
	ascend18 := worker.AcceleratorClass{
		Name: "ascend-910b3-1-8", Title: "Ascend 910B3 1/8", Description: "8 GB HBM",
		Resource:       "huawei.com/Ascend910B3",
		ExtraResources: map[string]int64{"huawei.com/Ascend910B3-memory": 8000},
		NodeSelector:   map[string]string{"accelerator": "ascend-910b3"},
	}
	ascend14 := worker.AcceleratorClass{
		Name: "ascend-910b3-1-4", Title: "Ascend 910B3 1/4", Description: "16 GB HBM",
		Resource:       "huawei.com/Ascend910B3",
		ExtraResources: map[string]int64{"huawei.com/Ascend910B3-memory": 16000},
		NodeSelector:   map[string]string{"accelerator": "ascend-910b3"},
	}
	ascend12 := worker.AcceleratorClass{
		Name: "ascend-910b3-1-2", Title: "Ascend 910B3 1/2", Description: "32 GB HBM",
		Resource:       "huawei.com/Ascend910B3",
		ExtraResources: map[string]int64{"huawei.com/Ascend910B3-memory": 32000},
		NodeSelector:   map[string]string{"accelerator": "ascend-910b3"},
	}
	cfg := worker.DefaultConfig()
	cfg.Accelerators = []worker.AcceleratorClass{ascend18, ascend14, ascend12}
	pk := ascend14.PoolKey()
	inv := Inventory{
		CPUm: 32000, MemoryMB: 131072, LargestCPUm: 32000, LargestMemoryMB: 131072,
		Accelerators: map[string]int64{
			"ascend-910b3-1-8": 8,
			"ascend-910b3-1-4": 4,
			"ascend-910b3-1-2": 2,
		},
		ExtendedResources: map[string]int64{
			"huawei.com/Ascend910B3":        8,
			"huawei.com/Ascend910B3-memory": 64000,
		},
		ResourcePools: map[string]map[string]int64{
			pk: {
				"huawei.com/Ascend910B3":        8,
				"huawei.com/Ascend910B3-memory": 64000,
			},
		},
		ReportedAt: time.Now(),
	}

	// Idle: every tier reports full capacity.
	if got := availableForClass(cfg, inv, Load{}, "ascend-910b3-1-2"); got != 2 {
		t.Fatalf("idle 1/2 available = %d, want 2", got)
	}
	if got := availableForClass(cfg, inv, Load{}, "ascend-910b3-1-4"); got != 4 {
		t.Fatalf("idle 1/4 available = %d, want 4", got)
	}
	if got := availableForClass(cfg, inv, Load{}, "ascend-910b3-1-8"); got != 8 {
		t.Fatalf("idle 1/8 available = %d, want 8", got)
	}

	// Running 1x 1/2 (32 GB) + 1x 1/4 (16 GB) = 48 GB used, 16 GB remaining.
	busy := Load{
		CPUm: 2000, MemoryMB: 4096,
		Devices: map[string]int64{"ascend-910b3-1-2": 1, "ascend-910b3-1-4": 1},
	}
	if got := availableForClass(cfg, inv, busy, "ascend-910b3-1-2"); got != 0 {
		t.Fatalf("busy 1/2 available = %d, want 0", got)
	}
	if got := availableForClass(cfg, inv, busy, "ascend-910b3-1-4"); got != 1 {
		t.Fatalf("busy 1/4 available = %d, want 1", got)
	}
	if got := availableForClass(cfg, inv, busy, "ascend-910b3-1-8"); got != 2 {
		t.Fatalf("busy 1/8 available = %d, want 2", got)
	}

	// 2nd 1/2 (32 GB > 16 GB) must be rejected; 1x 1/4 and 2x 1/8 fit; 3x 1/8 and 1/4+1/8 rejected.
	if lacks := (Need{CPUm: 1000, MemoryMB: 1024, Accelerator: "ascend-910b3-1-2", Devices: 1, Count: 1}).room(cfg, inv, busy); lacks == "" {
		t.Fatal("expected room rejection for second 1/2 slice (would oversell 64 GB card)")
	}
	if lacks := (Need{CPUm: 1000, MemoryMB: 1024, Accelerator: "ascend-910b3-1-4", Devices: 1, Count: 1}).room(cfg, inv, busy); lacks != "" {
		t.Fatalf("expected 1x 1/4 to fit, got %q", lacks)
	}
	if lacks := (Need{CPUm: 1000, MemoryMB: 1024, Accelerator: "ascend-910b3-1-8", Devices: 1, Count: 2}).room(cfg, inv, busy); lacks != "" {
		t.Fatalf("expected gang of 2x 1/8 to fit, got %q", lacks)
	}
	if lacks := (Need{CPUm: 1000, MemoryMB: 1024, Accelerator: "ascend-910b3-1-8", Devices: 1, Count: 3}).room(cfg, inv, busy); lacks == "" {
		t.Fatal("expected gang of 3x 1/8 to be rejected (24 GB > 16 GB remaining)")
	}
	if lacks := (Need{CPUm: 1000, MemoryMB: 1024, Accelerators: map[string]int64{"ascend-910b3-1-4": 1, "ascend-910b3-1-8": 1}, Count: 1}).room(cfg, inv, busy); lacks == "" {
		t.Fatal("expected combined 1/4 + 1/8 (24 GB) to be rejected when only 16 GB remains")
	}

	// Upgrading the running 1/4 workspace in place to 1/2 releases 16 GB and adds 32 GB -> 64 GB <= 64 GB -> fits.
	upgrade := Need{
		CPUm: 1000, MemoryMB: 1024, Accelerator: "ascend-910b3-1-2", Devices: 1, Count: 1,
		Held: Load{CPUm: 1000, MemoryMB: 2048, Devices: map[string]int64{"ascend-910b3-1-4": 1}},
	}
	if lacks := upgrade.room(cfg, inv, busy); lacks != "" {
		t.Fatalf("in-place upgrade from 1/4 to 1/2 should fit: %q", lacks)
	}
}

func TestDualPoolIsolationPreventsCrossSubsidization(t *testing.T) {
	a100Half := worker.AcceleratorClass{
		Name: "a100-1-2", Resource: "nvidia.com/gpu",
		ExtraResources: map[string]int64{"nvidia.com/gpumem": 40000, "nvidia.com/gpucores": 50},
		SchedulerName:  "hami-scheduler",
		NodeSelector:   map[string]string{"gpu-model": "a100"},
	}
	a100Quarter := worker.AcceleratorClass{
		Name: "a100-1-4", Resource: "nvidia.com/gpu",
		ExtraResources: map[string]int64{"nvidia.com/gpumem": 20000, "nvidia.com/gpucores": 25},
		SchedulerName:  "hami-scheduler",
		NodeSelector:   map[string]string{"gpu-model": "a100"},
	}
	t4Half := worker.AcceleratorClass{
		Name: "t4-1-2", Resource: "nvidia.com/gpu",
		ExtraResources: map[string]int64{"nvidia.com/gpumem": 8000, "nvidia.com/gpucores": 50},
		SchedulerName:  "hami-scheduler",
		NodeSelector:   map[string]string{"gpu-model": "t4"},
	}
	cfg := worker.DefaultConfig()
	cfg.Accelerators = []worker.AcceleratorClass{a100Half, a100Quarter, t4Half}

	// A100 pool has 1 card (80 GB gpumem, 100 gpucores); T4 pool has 2 cards (32 GB gpumem, 200 gpucores).
	inv := Inventory{
		CPUm: 32000, MemoryMB: 131072, LargestCPUm: 16000, LargestMemoryMB: 65536,
		Accelerators: map[string]int64{"a100-1-2": 2, "a100-1-4": 4, "t4-1-2": 4},
		ExtendedResources: map[string]int64{
			"nvidia.com/gpu":      8,
			"nvidia.com/gpumem":   112000,
			"nvidia.com/gpucores": 300,
		},
		ResourcePools: map[string]map[string]int64{
			a100Half.PoolKey(): {"nvidia.com/gpu": 4, "nvidia.com/gpumem": 80000, "nvidia.com/gpucores": 100},
			t4Half.PoolKey():   {"nvidia.com/gpu": 4, "nvidia.com/gpumem": 32000, "nvidia.com/gpucores": 200},
		},
		ReportedAt: time.Now(),
	}

	// A100 pool is 100% full (80 GB used), T4 pool is idle (32 GB free).
	busy := Load{Devices: map[string]int64{"a100-1-2": 2}}
	if got := availableForClass(cfg, inv, busy, "a100-1-4"); got != 0 {
		t.Fatalf("full A100 pool cross-subsidized by T4 pool: a100-1-4 available = %d, want 0", got)
	}
	if lacks := (Need{CPUm: 1000, MemoryMB: 1024, Accelerator: "a100-1-4", Devices: 1, Count: 1}).room(cfg, inv, busy); lacks == "" {
		t.Fatal("expected A100 request to fail when A100 pool is full even though T4 pool has 32 GB gpumem free")
	}
	if got := availableForClass(cfg, inv, busy, "t4-1-2"); got != 4 {
		t.Fatalf("idle T4 pool affected by A100 load: t4-1-2 available = %d, want 4", got)
	}
	if lacks := (Need{CPUm: 1000, MemoryMB: 1024, Accelerator: "t4-1-2", Devices: 1, Count: 1}).room(cfg, inv, busy); lacks != "" {
		t.Fatalf("expected T4 request to fit, got %q", lacks)
	}

	// Pool shortfall is reported even when global gpumem is still under total.
	oversubscribedA100 := Load{Devices: map[string]int64{"a100-1-2": 2, "a100-1-4": 1}}
	if lacks := shortfall(cfg, inv, oversubscribedA100); !strings.Contains(lacks, "nvidia.com/gpumem") {
		t.Fatalf("expected pool shortfall to report nvidia.com/gpumem, got %q", lacks)
	}
}

func TestPreUpgradeAgentFallbackAndFeatureGating(t *testing.T) {
	cfg := worker.DefaultConfig()
	cfg.Accelerators = []worker.AcceleratorClass{
		{Name: "plain", Resource: "nvidia.com/gpu"},
		{
			Name:           "sliced",
			Resource:       "huawei.com/Ascend910B3",
			ExtraResources: map[string]int64{"huawei.com/Ascend910B3-memory": 16000},
		},
	}

	// Pre-upgrade agent inventory omits ExtendedResources and ResourcePools.
	legacyInv := Inventory{
		CPUm: 8000, MemoryMB: 16384, LargestCPUm: 8000, LargestMemoryMB: 16384,
		Accelerators: map[string]int64{"plain": 2, "sliced": 4},
		ReportedAt:   time.Now(),
	}
	busy := Load{Devices: map[string]int64{"plain": 1, "sliced": 2}}
	if got := availableForClass(cfg, legacyInv, busy, "sliced"); got != 2 {
		t.Fatalf("pre-upgrade fallback available = %d, want 2", got)
	}
	if lacks := (Need{CPUm: 500, MemoryMB: 512, Accelerator: "sliced", Devices: 2, Count: 1}).room(cfg, legacyInv, busy); lacks != "" {
		t.Fatalf("pre-upgrade fallback room failed: %q", lacks)
	}

	// Feature gating: plain class does not require AcceleratorSlices; sliced class does.
	workerID := uuid.New()
	oldFeatures := map[uuid.UUID][]string{workerID: {"gang.v1", "mount.read_only.v1"}}
	newFeatures := map[uuid.UUID][]string{workerID: {"gang.v1", worker.AcceleratorSlices.String()}}

	plainNeed := Need{Accelerator: "plain", Devices: 1}
	if lacks := plainNeed.lacksFor(cfg, oldFeatures, workerID); lacks != "" {
		t.Fatalf("plain class unexpectedly gated on old agent: %q", lacks)
	}

	slicedNeed := Need{Accelerator: "sliced", Devices: 1}
	if lacks := slicedNeed.lacksFor(cfg, oldFeatures, workerID); lacks != worker.AcceleratorSlices.String() {
		t.Fatalf("sliced class lacksFor(old) = %q, want %q", lacks, worker.AcceleratorSlices.String())
	}
	if lacks := slicedNeed.lacksFor(cfg, newFeatures, workerID); lacks != "" {
		t.Fatalf("sliced class lacksFor(new) = %q, want empty", lacks)
	}
}

func TestInventoryRoundtripAndOpaqueLocationAccelerator(t *testing.T) {
	pb := &workerv1.Inventory{
		CpuM: 16000, MemoryMb: 65536, LargestCpuM: 8000, LargestMemoryMb: 32768,
		Accelerators:      map[string]uint32{"ascend-910b3-1-4": 4},
		ExtendedResources: map[string]uint64{"huawei.com/Ascend910B3-memory": 64000, "huge": math.MaxUint64},
		ResourcePools: []*workerv1.ResourcePool{
			{Selector: `{"s":[["accelerator","ascend-910b3"]]}`, Resources: map[string]uint64{"huawei.com/Ascend910B3-memory": 64000}},
		},
		ReportedAt: time.Now().UnixNano(),
	}
	inv := inventoryOf(pb)
	if inv.ExtendedResources["huge"] != math.MaxInt64 {
		t.Fatalf("overflow clamp = %d, want MaxInt64", inv.ExtendedResources["huge"])
	}
	raw, err := json.Marshal(inv)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := InventoryOf(raw)
	if err != nil {
		t.Fatal(err)
	}
	if decoded.ExtendedResources["huawei.com/Ascend910B3-memory"] != 64000 {
		t.Fatalf("roundtrip ExtendedResources = %v", decoded.ExtendedResources)
	}
	if decoded.ResourcePools[`{"s":[["accelerator","ascend-910b3"]]}`]["huawei.com/Ascend910B3-memory"] != 64000 {
		t.Fatalf("roundtrip ResourcePools = %v", decoded.ResourcePools)
	}

	// Non-admin LocationAccelerator JSON must include description and never expose K8s fields.
	locJSON, err := json.Marshal(LocationAccelerator{
		Name: "ascend-910b3-1-4", Title: "Ascend 910B3 · 1/4", Description: "16 GB HBM", Total: 4, Available: 1, Known: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	s := string(locJSON)
	if !strings.Contains(s, `"description":"16 GB HBM"`) {
		t.Fatalf("LocationAccelerator JSON missing description: %s", s)
	}
	for _, forbidden := range []string{"resource", "extra_resources", "scheduler_name", "annotations"} {
		if strings.Contains(s, `"`+forbidden+`"`) {
			t.Fatalf("LocationAccelerator JSON leaked %q: %s", forbidden, s)
		}
	}
}

func TestLogicalCapacityLimitsOverrideReportedInventory(t *testing.T) {
	cfg := worker.DefaultConfig()
	cfg.CPUOvercommit = 1
	cfg.MemoryOvercommit = 1
	cfg.Accelerators = []worker.AcceleratorClass{
		{Name: "nvidia", Resource: "nvidia.com/gpu"},
		{Name: "h100", Resource: "nvidia.com/h100"},
	}
	cfg.Capacity = worker.CapacityConfig{
		CPUm:      4000,
		MemoryMB:  8192,
		StorageMB: 20480,
		Accelerators: map[string]int64{
			"nvidia": 2,
			"h100":   0,
		},
	}

	// Physical cluster reports far more than the logical cap (shared cluster).
	bigInv := Inventory{
		CPUm:            64000,
		MemoryMB:        262144,
		LargestCPUm:     32000,
		LargestMemoryMB: 131072,
		Accelerators:    map[string]int64{"nvidia": 8, "h100": 4},
		ReportedAt:      time.Now(),
	}

	// Single workspace larger than logical CPU/mem cap is rejected even with Count=0.
	if lacks := (Need{CPUm: 5000, MemoryMB: 1024}).room(cfg, bigInv, Load{}); lacks == "" {
		t.Fatal("expected CPU above logical cap to be rejected")
	}
	if lacks := (Need{CPUm: 1000, MemoryMB: 9000}).room(cfg, bigInv, Load{}); lacks == "" {
		t.Fatal("expected memory above logical cap to be rejected")
	}

	// Running load fills logical CPU/mem cap even though physical cluster is mostly free.
	busy := Load{CPUm: 3000, MemoryMB: 6144, StorageMB: 16384, Devices: map[string]int64{"nvidia": 2}}
	if lacks := (Need{CPUm: 2000, MemoryMB: 1024, Count: 1}).room(cfg, bigInv, busy); lacks == "" {
		t.Fatal("expected CPU exceeding remaining logical cap to be rejected")
	}
	if lacks := (Need{CPUm: 1000, MemoryMB: 3072, Count: 1}).room(cfg, bigInv, busy); lacks == "" {
		t.Fatal("expected memory exceeding remaining logical cap to be rejected")
	}
	if lacks := (Need{CPUm: 1000, MemoryMB: 2048, Count: 1}).room(cfg, bigInv, busy); lacks != "" {
		t.Fatalf("expected exact logical fit to succeed, got %q", lacks)
	}

	// Storage cap applies to both volumes and workspaces creating/binding volumes.
	if lacks := (Need{Volume: true, StorageMB: 4097}).room(cfg, bigInv, busy); lacks == "" {
		t.Fatal("expected volume exceeding logical storage cap to be rejected")
	}
	if lacks := (Need{Volume: true, StorageMB: 4096}).room(cfg, bigInv, busy); lacks != "" {
		t.Fatalf("expected volume within logical storage cap to fit, got %q", lacks)
	}
	// Resize accounts for Held.StorageMB.
	if lacks := (Need{Volume: true, StorageMB: 10240, Held: Load{StorageMB: 6144}}).room(cfg, bigInv, busy); lacks != "" {
		t.Fatalf("expected volume resize within logical storage cap to fit, got %q", lacks)
	}
	if lacks := (Need{Volume: true, StorageMB: 10241, Held: Load{StorageMB: 6144}}).room(cfg, bigInv, busy); lacks == "" {
		t.Fatal("expected volume resize exceeding logical storage cap to be rejected")
	}

	// Accelerator caps: nvidia capped at 2 (currently 2 used), h100 disallowed (0).
	if avail := availableForClass(cfg, bigInv, busy, "nvidia"); avail != 0 {
		t.Fatalf("availableForClass(nvidia) = %d, want 0", avail)
	}
	if avail := availableForClass(cfg, bigInv, Load{}, "nvidia"); avail != 2 {
		t.Fatalf("availableForClass(nvidia, empty) = %d, want 2", avail)
	}
	if avail := availableForClass(cfg, bigInv, Load{}, "h100"); avail != 0 {
		t.Fatalf("availableForClass(h100) = %d, want 0", avail)
	}
	if lacks := (Need{CPUm: 1000, MemoryMB: 1024, Accelerator: "h100", Devices: 1, Count: 1}).room(cfg, bigInv, Load{}); lacks == "" {
		t.Fatal("expected accelerator capped at 0 to be rejected")
	}
	if lacks := (Need{CPUm: 1000, MemoryMB: 1024, Accelerator: "nvidia", Devices: 1, Count: 1}).room(cfg, bigInv, busy); lacks == "" {
		t.Fatal("expected nvidia beyond logical cap 2 to be rejected")
	}

	// Logical caps remain enforced even when inventory was never reported or is stale.
	for name, inv := range map[string]Inventory{
		"unreported": {},
		"stale":      {CPUm: 64000, MemoryMB: 262144, LargestCPUm: 32000, LargestMemoryMB: 131072, Accelerators: map[string]int64{"nvidia": 8}, ReportedAt: time.Now().Add(-2 * time.Hour)},
	} {
		t.Run(name, func(t *testing.T) {
			if lacks := (Need{CPUm: 5000, MemoryMB: 1024, Count: 1}).room(cfg, inv, Load{}); lacks == "" {
				t.Fatalf("%s: expected CPU cap to hold", name)
			}
			if lacks := (Need{Volume: true, StorageMB: 20481}).room(cfg, inv, Load{}); lacks == "" {
				t.Fatalf("%s: expected storage cap to hold", name)
			}
			if lacks := (Need{CPUm: 1000, MemoryMB: 1024, Accelerator: "nvidia", Devices: 3, Count: 1}).room(cfg, inv, Load{}); lacks == "" {
				t.Fatalf("%s: expected accelerator cap to hold", name)
			}
		})
	}

	// When physical cluster shrinks below logical cap, the tighter physical bound wins.
	smallInv := Inventory{
		CPUm: 2000, MemoryMB: 4096, LargestCPUm: 2000, LargestMemoryMB: 4096,
		Accelerators: map[string]int64{"nvidia": 1}, ReportedAt: time.Now(),
	}
	if lacks := (Need{CPUm: 3000, MemoryMB: 1024, Count: 1}).room(cfg, smallInv, Load{}); lacks == "" {
		t.Fatal("expected smaller physical CPU to win over larger logical cap")
	}
	if avail := availableForClass(cfg, smallInv, Load{}, "nvidia"); avail != 1 {
		t.Fatalf("availableForClass(nvidia on smaller cluster) = %d, want 1", avail)
	}

	// Shortfall reports CPU, memory, storage, and accelerator over-subscription against logical caps.
	over := Load{CPUm: 5000, MemoryMB: 9000, StorageMB: 24576, Devices: map[string]int64{"nvidia": 3}}
	lacks := shortfall(cfg, bigInv, over)
	for _, want := range []string{"5000 mCPU requested of 4000", "9000 MiB requested of 8192", "24576 MiB storage allocated of 20480", `3 accelerators of class "nvidia" of 2`} {
		if !strings.Contains(lacks, want) {
			t.Errorf("shortfall = %q, missing %q", lacks, want)
		}
	}
}
