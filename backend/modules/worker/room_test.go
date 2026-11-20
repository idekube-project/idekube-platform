package worker

import (
	"testing"
	"time"

	"github.com/idekube-project/idekube-platform/backend/worker"
)

func TestAGroupGoesWhereThereIsRoomForAllOfIt(t *testing.T) {
	cfg := worker.DefaultConfig()
	cfg.CPURequestPercent, cfg.MemoryRequestPercent = 50, 100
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
		{"no node is large enough", Need{CPUm: 5000, MemoryMB: 1024, Count: 2}, Load{}, false},
		{"devices for each", Need{CPUm: 100, MemoryMB: 100, Accelerator: "t4", Devices: 1, Count: 2}, busy, false},
		{"a worker that reported nothing", Need{CPUm: 4000, MemoryMB: 4096, Count: 100}, Load{}, true},
	} {
		at := inv
		if c.name == "a worker that reported nothing" {
			at = Inventory{}
		}
		if got := c.need.room(cfg, at, c.load) == ""; got != c.fits {
			t.Errorf("%s: fits %v, want %v", c.name, got, c.fits)
		}
	}
}
