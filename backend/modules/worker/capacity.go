package worker

import (
	"maps"

	"github.com/idekube-project/idekube-platform/backend/worker"
)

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
// a worker given its inventory and current running load, enforcing per-class,
// global physical, and same-pool physical extended-resource bounds. Pre-upgrade
// agents that omit extended_resources and resource_pools fall back cleanly to
// per-class accounting.
func availableForClass(cfg worker.Config, inv Inventory, running Load, className string) int64 {
	avail := inv.Accelerators[className] - running.Devices[className]
	if avail <= 0 {
		return 0
	}
	if len(inv.ExtendedResources) == 0 && len(inv.ResourcePools) == 0 {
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
		if capG, ok := inv.ExtendedResources[res]; ok {
			avail = min(avail, max(int64(0), capG-usedGlobal[res])/perUnit)
		}
		if pool, ok := inv.ResourcePools[pk]; ok {
			if capP, ok := pool[res]; ok {
				avail = min(avail, max(int64(0), capP-usedPool[pk][res])/perUnit)
			}
		}
	}
	return max(int64(0), avail)
}

// extendedRoomOK checks whether adding wantDevices*count (after releasing held)
// stays within per-class, global physical, and per-pool physical bounds.
func extendedRoomOK(cfg worker.Config, inv Inventory, running, held Load, wantDevices map[string]int64, count int64) bool {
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
		if want <= 0 {
			continue
		}
		if projDevices[cls] > inv.Accelerators[cls] {
			return false
		}
	}
	if len(inv.ExtendedResources) == 0 && len(inv.ResourcePools) == 0 {
		return true
	}
	wantGlobal, wantPool := extendedUsage(cfg, wantDevices)
	projGlobal, projPool := extendedUsage(cfg, projDevices)
	for res := range wantGlobal {
		if capG, ok := inv.ExtendedResources[res]; ok && projGlobal[res] > capG {
			return false
		}
	}
	for pk, poolWant := range wantPool {
		poolCap, ok := inv.ResourcePools[pk]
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
