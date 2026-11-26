package worker

import (
	"testing"
	"time"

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
