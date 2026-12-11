package worker

import (
	"maps"
	"time"

	"github.com/idekube-project/idekube-platform/backend/worker"
)

// effectiveBounds combines a worker's configured logical capacity limits with
// its cluster's reported inventory. Configured limits are always enforced
// regardless of whether the agent has reported fresh inventory; when inventory
// is trusted, the tighter of reported capacity and logical limit applies.
type effectiveBounds struct {
	hasCPU        bool
	cpuM          int64
	largestCPU    int64
	hasMemory     bool
	memoryMB      int64
	largestMemory int64
	hasStorage    bool
	storageMB     int64
	invTrusted    bool
	inv           Inventory
	accCaps       map[string]int64
}

func effectiveCapacity(cfg worker.Config, inv Inventory, enforceFresh bool) effectiveBounds {
	invTrusted := !inv.ReportedAt.IsZero()
	if enforceFresh && invTrusted && time.Since(inv.ReportedAt) > staleInventory {
		invTrusted = false
	}
	b := effectiveBounds{
		invTrusted: invTrusted,
		inv:        inv,
		accCaps:    cfg.Capacity.Accelerators,
	}
	switch {
	case cfg.Capacity.CPUm > 0 && invTrusted:
		b.hasCPU = true
		b.cpuM = min(inv.CPUm, cfg.Capacity.CPUm)
		b.largestCPU = min(inv.LargestCPUm, cfg.Capacity.CPUm)
	case cfg.Capacity.CPUm > 0:
		b.hasCPU = true
		b.cpuM = cfg.Capacity.CPUm
		b.largestCPU = cfg.Capacity.CPUm
	case invTrusted:
		b.hasCPU = true
		b.cpuM = inv.CPUm
		b.largestCPU = inv.LargestCPUm
	}
	switch {
	case cfg.Capacity.MemoryMB > 0 && invTrusted:
		b.hasMemory = true
		b.memoryMB = min(inv.MemoryMB, cfg.Capacity.MemoryMB)
		b.largestMemory = min(inv.LargestMemoryMB, cfg.Capacity.MemoryMB)
	case cfg.Capacity.MemoryMB > 0:
		b.hasMemory = true
		b.memoryMB = cfg.Capacity.MemoryMB
		b.largestMemory = cfg.Capacity.MemoryMB
	case invTrusted:
		b.hasMemory = true
		b.memoryMB = inv.MemoryMB
		b.largestMemory = inv.LargestMemoryMB
	}
	if cfg.Capacity.StorageMB > 0 {
		b.hasStorage = true
		b.storageMB = cfg.Capacity.StorageMB
	}
	return b
}

func (b effectiveBounds) classKnown(className string) bool {
	_, capped := b.accCaps[className]
	return b.invTrusted || capped
}

func (b effectiveBounds) classCap(className string) int64 {
	capN, capped := b.accCaps[className]
	switch {
	case capped && b.invTrusted:
		return min(b.inv.Accelerators[className], capN)
	case capped:
		return capN
	case b.invTrusted:
		return b.inv.Accelerators[className]
	default:
		return 0
	}
}

func (b effectiveBounds) hasAnyAccBound(devs map[string]int64) bool {
	if b.invTrusted {
		return true
	}
	for cls := range devs {
		if _, capped := b.accCaps[cls]; capped {
			return true
		}
	}
	return false
}

func (b effectiveBounds) summary(cfg worker.Config) EffectiveCapacity {
	accs := map[string]int64{}
	if b.invTrusted {
		for cls := range b.inv.Accelerators {
			accs[cls] = b.classCap(cls)
		}
	}
	for cls := range b.accCaps {
		accs[cls] = b.classCap(cls)
	}
	return EffectiveCapacity{
		CPUm:         b.cpuM,
		MemoryMB:     b.memoryMB,
		StorageMB:    b.storageMB,
		Accelerators: accs,
		Capped:       cfg.Capacity.HasLimits(),
	}
}

// extendedUsage converts per-class device counts into physical Kubernetes
// extended-resource consumption globally and per canonical node pool.
func extendedUsage(cfg worker.Config, devices map[string]int64) (global map[string]int64, byPool map[string]map[string]int64) {
	global = map[string]int64{}
	byPool = map[string]map[string]int64{}
	for className, count := range devices {
		if count <= 0 {
			continue
		}
		class, ok := cfg.Accelerator(className)
		if !ok {
			continue
		}
		pk := class.PoolKey()
		for res, perUnit := range class.UnitResources() {
			if perUnit <= 0 {
				continue
			}
			used := perUnit * count
			global[res] += used
			if byPool[pk] == nil {
				byPool[pk] = map[string]int64{}
			}
			byPool[pk][res] += used
		}
	}
	return global, byPool
}

// availableForClass returns how many additional units of className can fit on
// a worker given its logical capacity limits, inventory, and current running
// load, enforcing per-class, global physical, and same-pool physical
// extended-resource bounds. Pre-upgrade agents that omit extended_resources
// and resource_pools fall back cleanly to per-class accounting.
func (b effectiveBounds) availableForClass(cfg worker.Config, running Load, className string) int64 {
	if !b.classKnown(className) {
		return 0
	}
	avail := b.classCap(className) - running.Devices[className]
	if avail <= 0 {
		return 0
	}
	if !b.invTrusted || (len(b.inv.ExtendedResources) == 0 && len(b.inv.ResourcePools) == 0) {
		return avail
	}
	class, ok := cfg.Accelerator(className)
	if !ok {
		return avail
	}
	usedGlobal, usedPool := extendedUsage(cfg, running.Devices)
	pk := class.PoolKey()
	for res, perUnit := range class.UnitResources() {
		if perUnit <= 0 {
			continue
		}
		if capG, ok := b.inv.ExtendedResources[res]; ok {
			avail = min(avail, max(int64(0), capG-usedGlobal[res])/perUnit)
		}
		if pool, ok := b.inv.ResourcePools[pk]; ok {
			if capP, ok := pool[res]; ok {
				avail = min(avail, max(int64(0), capP-usedPool[pk][res])/perUnit)
			}
		}
	}
	return max(int64(0), avail)
}

func availableForClass(cfg worker.Config, inv Inventory, running Load, className string) int64 {
	return effectiveCapacity(cfg, inv, false).availableForClass(cfg, running, className)
}

// extendedRoomOK checks whether adding wantDevices*count (after releasing held)
// stays within logical per-class limits, reported per-class capacity, global
// physical, and per-pool physical bounds.
func (b effectiveBounds) extendedRoomOK(cfg worker.Config, running, held Load, wantDevices map[string]int64, count int64) bool {
	if len(wantDevices) == 0 || count <= 0 {
		return true
	}
	baseDevices := make(map[string]int64, len(running.Devices))
	for cls, n := range running.Devices {
		if n > 0 {
			baseDevices[cls] = n
		}
	}
	for cls, n := range held.Devices {
		if n > 0 {
			baseDevices[cls] = max(int64(0), baseDevices[cls]-n)
		}
	}
	projDevices := maps.Clone(baseDevices)
	for cls, want := range wantDevices {
		if want <= 0 {
			continue
		}
		projDevices[cls] += want * count
	}
	for cls, want := range wantDevices {
		if want <= 0 || !b.classKnown(cls) {
			continue
		}
		if projDevices[cls] > b.classCap(cls) {
			return false
		}
	}
	if !b.invTrusted || (len(b.inv.ExtendedResources) == 0 && len(b.inv.ResourcePools) == 0) {
		return true
	}
	wantGlobal, wantPool := extendedUsage(cfg, wantDevices)
	projGlobal, projPool := extendedUsage(cfg, projDevices)
	for res := range wantGlobal {
		if capG, ok := b.inv.ExtendedResources[res]; ok && projGlobal[res] > capG {
			return false
		}
	}
	for pk, poolWant := range wantPool {
		poolCap, ok := b.inv.ResourcePools[pk]
		if !ok {
			continue
		}
		for res := range poolWant {
			if capP, ok := poolCap[res]; ok && projPool[pk][res] > capP {
				return false
			}
		}
	}
	return true
}
