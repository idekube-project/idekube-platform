package observability

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

const (
	// Default cardinality caps matching observability/registry.yaml budget.
	DefaultMaxTopTeams           = 50
	DefaultMaxDetailedWorkspaces = 500
	DefaultMaxDetailedVolumes    = 500
	DefaultMaxNodesPerWorker     = 500

	TeamPersonalLabel = "__personal__"
	TeamOtherLabel    = "__other__"

	// Activity tier enum values for idekube_workspaces_by_activity_tier.
	TierInteractiveActive   = "interactive_active"
	TierAgentOutboundActive = "agent_outbound_active"
	TierComputeActive       = "compute_active"
	TierIdleConnected       = "idle_connected"
	TierIdleZombie          = "idle_zombie"

	// Storage accounting kinds for idekube_storage_bytes.
	StorageNominalRequested   = "nominal_requested"
	StorageMountedRequested   = "mounted_requested"
	StorageUnmountedRequested = "unmounted_requested"
	StoragePhysicalUsed       = "physical_used"
	StoragePhysicalCapacity   = "physical_capacity"

	// State drift kinds for idekube_state_drift_objects.
	DriftDBRunningK8sMissing    = "db_running_k8s_missing"
	DriftK8sRunningDBMissing    = "k8s_running_db_missing"
	DriftOrphanUnmountedPVC     = "orphan_unmounted_pvc"
	DriftUsageOpenSessionOrphan = "usage_open_session_orphan"
	DriftSoftDeletedNonTerminal = "soft_deleted_non_terminal"

	// Activity classification thresholds (mirrored in queries.sql).
	activityInteractiveWindow = 5 * time.Minute
	activityOutboundBps       = 1024
	activityComputeCPUm       = 50
	activityComputeGPUPct     = 5
)

var (
	allActivityTiers = []string{
		TierInteractiveActive,
		TierAgentOutboundActive,
		TierComputeActive,
		TierIdleConnected,
		TierIdleZombie,
	}
	allDriftKinds = []string{
		DriftDBRunningK8sMissing,
		DriftK8sRunningDBMissing,
		DriftOrphanUnmountedPVC,
		DriftUsageOpenSessionOrphan,
		DriftSoftDeletedNonTerminal,
	}

	uuidRe    = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	ipv4Re    = regexp.MustCompile(`^(?:(?:25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)\.){3}(?:25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)(?::\d+)?$`)
	ipv6Re    = regexp.MustCompile(`^[0-9a-fA-F]*:[0-9a-fA-F]*:[0-9a-fA-F:]+$`)
	emailRe   = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[^@\s]+$`)
	rawPathRe = regexp.MustCompile(`^/v[0-9]+/.*/[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-`)
	nonSlugRe = regexp.MustCompile(`[^a-zA-Z0-9._-]+`)
)

// Caps bounds dynamic Prometheus metric labels to stay strictly within TSDB budget.
type Caps struct {
	MaxTopTeams           int
	MaxDetailedWorkspaces int
	MaxDetailedVolumes    int
	MaxNodesPerWorker     int
}

func (c Caps) normalized() Caps {
	if c.MaxTopTeams <= 0 {
		c.MaxTopTeams = DefaultMaxTopTeams
	}
	if c.MaxDetailedWorkspaces <= 0 {
		c.MaxDetailedWorkspaces = DefaultMaxDetailedWorkspaces
	}
	if c.MaxDetailedVolumes <= 0 {
		c.MaxDetailedVolumes = DefaultMaxDetailedVolumes
	}
	if c.MaxNodesPerWorker <= 0 {
		c.MaxNodesPerWorker = DefaultMaxNodesPerWorker
	}
	return c
}

// WorkerMetrics holds low-cardinality worker-level workspace totals.
type WorkerMetrics struct {
	Worker     string
	Workspaces int64
	CPUm       int64
	MemoryMB   int64
	RxBps      int64
	TxBps      int64
	GPUMemMB   int64
}

// TeamMetrics holds per-(worker, team) aggregate workspace and volume usage.
type TeamMetrics struct {
	Worker     string
	TeamKey    string
	TeamName   string
	Personal   bool
	TeamLabel  string
	Workspaces int64
	CPUm       int64
	MemoryMB   int64
	RxBps      int64
	TxBps      int64
	GPUMemMB   int64
	VolUsedMB  int64
	VolCapMB   int64
	HasVolume  bool
}

// NodeMetrics holds per-(worker, node) usage.
type NodeMetrics struct {
	Worker              string
	Node                string
	CPUm                int64
	MemoryMB            int64
	AllocatableCPUm     int64
	AllocatableMemoryMB int64
	FsUsedMB            int64
	FsCapacityMB        int64
	GPUCount            int64
	GPUUsed             int64
	GPUBusyPercent      int64
	GPUMemoryUsedMB     int64
	GPUMemoryTotalMB    int64
}

// StorageClassMetrics holds nominal vs physical storage breakdown for one (worker, storage_class).
type StorageClassMetrics struct {
	Worker             string
	StorageClass       string
	Shared             bool
	NominalMB          int64
	MountedMB          int64
	UnmountedMB        int64
	PhysicalUsedMB     int64
	PhysicalCapacityMB int64
	HasPhysical        bool
}

// ActivityTierMetrics holds workspace counts and memory by activity tier on a worker.
type ActivityTierMetrics struct {
	Worker     string
	Tier       string
	Workspaces int64
	MemoryMB   int64
}

// DriftMetric holds a state drift object count for one (worker, kind).
type DriftMetric struct {
	Worker string
	Kind   string
	Count  int64
}

// DetailedWorkspaceMetrics holds opt-in capped per-workspace diagnostic metrics.
type DetailedWorkspaceMetrics struct {
	Worker         string
	Workspace      string
	TeamKey        string
	TeamName       string
	Personal       bool
	TeamLabel      string
	CPUm           int64
	MemoryMB       int64
	RxBps          int64
	TxBps          int64
	GPUBusyPercent int64
	GPUMemoryMB    int64
}

// DetailedVolumeMetrics holds opt-in capped per-volume diagnostic metrics.
type DetailedVolumeMetrics struct {
	Worker     string
	Volume     string
	TeamKey    string
	TeamName   string
	Personal   bool
	TeamLabel  string
	UsedMB     int64
	CapacityMB int64
}

// WorkerInfo describes a configured worker for TelemetrySummary.
type WorkerInfo struct {
	Name   string `json:"name"`
	State  string `json:"state"`
	Online bool   `json:"online"`
}

// Snapshot is an immutable point-in-time cluster metrics snapshot read lock-free
// during Prometheus scrapes.
type Snapshot struct {
	At                time.Time
	Workers           []WorkerMetrics
	Teams             []TeamMetrics
	Nodes             []NodeMetrics
	Storage           []StorageClassMetrics
	ActivityTiers     []ActivityTierMetrics
	Drift             []DriftMetric
	Workspaces        []DetailedWorkspaceMetrics
	Volumes           []DetailedVolumeMetrics
	TotalNodes        int64
	TotalWorkspaces   int64
	TotalVolumes      int64
	WorkerOverview    []WorkerInfo
	WorkspacesByPhase map[string]int64
	DroppedSeries     int64
}

// SanitizeLabel formats a dynamic Prometheus label value so it never emits raw
// UUIDs, IP addresses, emails, or raw API paths while remaining deterministic.
func SanitizeLabel(raw, prefix string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "unknown"
	}
	if trimmed == TeamPersonalLabel || trimmed == TeamOtherLabel {
		return trimmed
	}
	if looksForbiddenLabel(trimmed) {
		return prefix + "_" + shortHash(trimmed, 8)
	}
	cleaned := nonSlugRe.ReplaceAllString(trimmed, "_")
	cleaned = strings.Trim(cleaned, "._-")
	if cleaned == "" || looksForbiddenLabel(cleaned) {
		return prefix + "_" + shortHash(trimmed, 8)
	}
	if len(cleaned) > 48 || cleaned != trimmed {
		return strings.TrimRight(cleaned[:min(len(cleaned), 39)], "._-") + "_" + shortHash(trimmed, 8)
	}
	return cleaned
}

func looksForbiddenLabel(s string) bool {
	return uuidRe.MatchString(s) || ipv4Re.MatchString(s) || ipv6Re.MatchString(s) || emailRe.MatchString(s) || rawPathRe.MatchString(s)
}

func shortHash(s string, hexLen int) string {
	sum := sha256.Sum256([]byte(s))
	encoded := hex.EncodeToString(sum[:])
	if hexLen >= len(encoded) {
		return encoded
	}
	return encoded[:hexLen]
}

// Usage counters are nonnegative and may already be saturated by SQL.
func usageSum(a, b int64) int64 {
	return a + min(b, math.MaxInt64-a)
}

func percentThreshold(capacity, percent int64) int64 {
	return capacity/100*percent + (capacity%100*percent+99)/100
}

// ClassifyActivityTier classifies a running workspace by fusing gateway activity,
// pod network I/O, and CPU/GPU utilization. Mirrors WorkspaceActivityTiers in queries.sql.
func ClassifyActivityTier(lastActiveAt time.Time, disconnectedAt *time.Time, rxBps, txBps, cpuM int64, gpuBusy int32, now time.Time) string {
	if now.Sub(lastActiveAt) < activityInteractiveWindow && (disconnectedAt == nil || disconnectedAt.Before(lastActiveAt)) {
		return TierInteractiveActive
	}
	if usageSum(rxBps, txBps) >= activityOutboundBps {
		return TierAgentOutboundActive
	}
	if cpuM >= activityComputeCPUm || gpuBusy >= activityComputeGPUPct {
		return TierComputeActive
	}
	if disconnectedAt == nil {
		return TierIdleConnected
	}
	return TierIdleZombie
}

// ShouldUpdateVolume reports whether a volume usage sample passes the change-filter
// predicate used by RecordVolumes (skipping <1% used_mb drift within 4 minutes,
// leaving a 1m buffer below the 5m fresh window, unless capacity, storage class,
// shared mode, or alert threshold changed).
func ShouldUpdateVolume(prevAt, nextAt time.Time, prevUsed, prevCap, nextUsed, nextCap int64, prevClass, nextClass string, prevShared, nextShared, alerted bool, alertPct int64) bool {
	if nextAt.Before(prevAt) {
		return false
	}
	if nextAt.Sub(prevAt) > 4*time.Minute {
		return true
	}
	if prevCap != nextCap || prevClass != nextClass || prevShared != nextShared {
		return true
	}
	if prevUsed != nextUsed {
		diff := nextUsed - prevUsed
		if diff < 0 {
			diff = -diff
		}
		if diff >= percentThreshold(prevCap, 1) {
			return true
		}
	}
	if alertPct > 0 && nextCap > 0 {
		clearPct := max(alertPct-5, 0)
		if !alerted && nextUsed >= percentThreshold(nextCap, alertPct) {
			return true
		}
		if alerted && nextUsed < percentThreshold(nextCap, clearPct) {
			return true
		}
	}
	return false
}

// ApplyCaps enforces hard cardinality limits on a cluster snapshot, collapsing
// personal teams into __personal__, bounding shared teams to Top-K + __other__,
// sanitizing label values, and returning per-metric dropped counts.
func ApplyCaps(raw Snapshot, caps Caps) (Snapshot, map[string]int64) {
	caps = caps.normalized()
	dropped := map[string]int64{}

	out := Snapshot{
		At:                raw.At,
		TotalNodes:        raw.TotalNodes,
		TotalWorkspaces:   raw.TotalWorkspaces,
		TotalVolumes:      raw.TotalVolumes,
		WorkerOverview:    slices.Clone(raw.WorkerOverview),
		WorkspacesByPhase: map[string]int64{},
	}
	maps.Copy(out.WorkspacesByPhase, raw.WorkspacesByPhase)

	// Sanitize and merge worker aggregates (deriving from teams if Workers is empty).
	workerMap := map[string]*WorkerMetrics{}
	for _, w := range raw.Workers {
		wk := SanitizeLabel(w.Worker, "w")
		agg, ok := workerMap[wk]
		if !ok {
			agg = &WorkerMetrics{Worker: wk}
			workerMap[wk] = agg
		}
		agg.Workspaces = usageSum(agg.Workspaces, w.Workspaces)
		agg.CPUm = usageSum(agg.CPUm, w.CPUm)
		agg.MemoryMB = usageSum(agg.MemoryMB, w.MemoryMB)
		agg.RxBps = usageSum(agg.RxBps, w.RxBps)
		agg.TxBps = usageSum(agg.TxBps, w.TxBps)
		agg.GPUMemMB = usageSum(agg.GPUMemMB, w.GPUMemMB)
	}
	deriveWorkers := len(workerMap) == 0

	// Group teams per worker, collapsing personal teams and resolving label collisions.
	type teamGroup struct {
		personal *TeamMetrics
		shared   map[string]*TeamMetrics
	}
	byWorker := map[string]*teamGroup{}
	for _, t := range raw.Teams {
		wk := SanitizeLabel(t.Worker, "w")
		if deriveWorkers && (t.Workspaces > 0 || t.CPUm > 0 || t.MemoryMB > 0 || t.RxBps > 0 || t.TxBps > 0 || t.GPUMemMB > 0) {
			agg, ok := workerMap[wk]
			if !ok {
				agg = &WorkerMetrics{Worker: wk}
				workerMap[wk] = agg
			}
			agg.Workspaces = usageSum(agg.Workspaces, t.Workspaces)
			agg.CPUm = usageSum(agg.CPUm, t.CPUm)
			agg.MemoryMB = usageSum(agg.MemoryMB, t.MemoryMB)
			agg.RxBps = usageSum(agg.RxBps, t.RxBps)
			agg.TxBps = usageSum(agg.TxBps, t.TxBps)
			agg.GPUMemMB = usageSum(agg.GPUMemMB, t.GPUMemMB)
		}
		grp, ok := byWorker[wk]
		if !ok {
			grp = &teamGroup{shared: map[string]*TeamMetrics{}}
			byWorker[wk] = grp
		}
		if t.Personal || t.TeamKey == TeamPersonalLabel || t.TeamName == TeamPersonalLabel {
			if grp.personal == nil {
				grp.personal = &TeamMetrics{
					Worker:    wk,
					TeamKey:   TeamPersonalLabel,
					TeamName:  TeamPersonalLabel,
					Personal:  true,
					TeamLabel: TeamPersonalLabel,
				}
			}
			mergeTeam(grp.personal, t)
			continue
		}
		key := cmp.Or(t.TeamKey, t.TeamName, "unknown")
		agg, ok := grp.shared[key]
		if !ok {
			agg = &TeamMetrics{
				Worker:   wk,
				TeamKey:  key,
				TeamName: cmp.Or(t.TeamName, key),
			}
			grp.shared[key] = agg
		}
		mergeTeam(agg, t)
	}

	workerNames := make([]string, 0, len(workerMap))
	for wk := range workerMap {
		workerNames = append(workerNames, wk)
	}
	slices.Sort(workerNames)
	out.Workers = make([]WorkerMetrics, 0, len(workerNames))
	for _, wk := range workerNames {
		out.Workers = append(out.Workers, *workerMap[wk])
	}

	// Rank shared teams per worker by active usage, keep Top-K, fold tail into __other__.
	teamWorkers := make([]string, 0, len(byWorker))
	for wk := range byWorker {
		teamWorkers = append(teamWorkers, wk)
	}
	slices.Sort(teamWorkers)
	teamLabelByKey := map[string]string{}
	for _, wk := range teamWorkers {
		grp := byWorker[wk]
		if grp.personal != nil {
			out.Teams = append(out.Teams, *grp.personal)
		}
		shared := make([]*TeamMetrics, 0, len(grp.shared))
		for _, tm := range grp.shared {
			shared = append(shared, tm)
		}
		slices.SortFunc(shared, func(a, b *TeamMetrics) int {
			if c := cmp.Compare(teamScore(*b), teamScore(*a)); c != 0 {
				return c
			}
			return cmp.Compare(a.TeamKey, b.TeamKey)
		})

		limit := min(len(shared), caps.MaxTopTeams)
		kept := shared[:limit]
		assignUniqueTeamLabels(kept)
		for _, tm := range kept {
			teamLabelByKey[tm.TeamKey] = tm.TeamLabel
			out.Teams = append(out.Teams, *tm)
		}
		if len(shared) > limit {
			other := TeamMetrics{
				Worker:    wk,
				TeamKey:   TeamOtherLabel,
				TeamName:  TeamOtherLabel,
				TeamLabel: TeamOtherLabel,
			}
			var wsFolded, volFolded int64
			for _, tm := range shared[limit:] {
				mergeTeam(&other, *tm)
				if tm.Workspaces > 0 || tm.CPUm > 0 || tm.MemoryMB > 0 || tm.RxBps > 0 || tm.TxBps > 0 || tm.GPUMemMB > 0 {
					wsFolded++
				}
				if tm.HasVolume || tm.VolUsedMB > 0 || tm.VolCapMB > 0 {
					volFolded++
				}
			}
			out.Teams = append(out.Teams, other)
			if wsFolded > 0 {
				dropped["idekube_team_workspaces"] += wsFolded
			}
			if volFolded > 0 {
				dropped["idekube_team_volume_used_bytes"] += volFolded
			}
		}
	}

	// Cap nodes per worker and sanitize labels.
	nodesByWorker := map[string][]NodeMetrics{}
	for _, n := range raw.Nodes {
		n.Worker = SanitizeLabel(n.Worker, "w")
		n.Node = SanitizeLabel(n.Node, "n")
		nodesByWorker[n.Worker] = append(nodesByWorker[n.Worker], n)
	}
	nodeWorkers := make([]string, 0, len(nodesByWorker))
	for wk := range nodesByWorker {
		nodeWorkers = append(nodeWorkers, wk)
	}
	slices.Sort(nodeWorkers)
	for _, wk := range nodeWorkers {
		list := nodesByWorker[wk]
		slices.SortStableFunc(list, func(a, b NodeMetrics) int { return cmp.Compare(a.Node, b.Node) })
		list = slices.CompactFunc(list, func(a, b NodeMetrics) bool { return a.Node == b.Node })
		if duplicates := len(nodesByWorker[wk]) - len(list); duplicates > 0 {
			dropped["idekube_node_cpu_cores"] += int64(duplicates)
		}
		if len(list) > caps.MaxNodesPerWorker {
			dropped["idekube_node_cpu_cores"] += int64(len(list) - caps.MaxNodesPerWorker)
			list = list[:caps.MaxNodesPerWorker]
		}
		out.Nodes = append(out.Nodes, list...)
	}
	if raw.TotalNodes > int64(len(out.Nodes)) {
		if extra := raw.TotalNodes - int64(len(out.Nodes)) - dropped["idekube_node_cpu_cores"]; extra > 0 {
			dropped["idekube_node_cpu_cores"] += extra
		}
	}

	// Sanitize storage class entries (already deduplicated per worker/class).
	type scKey struct{ worker, class string }
	scMap := map[scKey]*StorageClassMetrics{}
	for _, s := range raw.Storage {
		wk := SanitizeLabel(s.Worker, "w")
		cls := SanitizeLabel(cmp.Or(s.StorageClass, "default"), "sc")
		key := scKey{wk, cls}
		agg, ok := scMap[key]
		if !ok {
			agg = &StorageClassMetrics{Worker: wk, StorageClass: cls}
			scMap[key] = agg
		}
		agg.NominalMB = usageSum(agg.NominalMB, s.NominalMB)
		agg.MountedMB = usageSum(agg.MountedMB, s.MountedMB)
		agg.UnmountedMB = usageSum(agg.UnmountedMB, s.UnmountedMB)
		if s.HasPhysical {
			agg.HasPhysical = true
			if s.Shared || agg.Shared {
				agg.Shared = true
				agg.PhysicalUsedMB = max(agg.PhysicalUsedMB, s.PhysicalUsedMB)
				agg.PhysicalCapacityMB = max(agg.PhysicalCapacityMB, s.PhysicalCapacityMB)
			} else {
				agg.PhysicalUsedMB = usageSum(agg.PhysicalUsedMB, s.PhysicalUsedMB)
				agg.PhysicalCapacityMB = usageSum(agg.PhysicalCapacityMB, s.PhysicalCapacityMB)
			}
		}
	}
	scKeys := make([]scKey, 0, len(scMap))
	for k := range scMap {
		scKeys = append(scKeys, k)
	}
	slices.SortFunc(scKeys, func(a, b scKey) int {
		if c := cmp.Compare(a.worker, b.worker); c != 0 {
			return c
		}
		return cmp.Compare(a.class, b.class)
	})
	classCounts := make(map[string]int)
	out.Storage = make([]StorageClassMetrics, 0, len(scKeys))
	for _, k := range scKeys {
		if classCounts[k.worker] >= maxReportedClasses {
			dropped["idekube_storage_bytes"]++
			continue
		}
		classCounts[k.worker]++
		out.Storage = append(out.Storage, *scMap[k])
	}

	// Series must be unique after label sanitization, including hash collisions.
	type series struct{ worker, category string }
	tierIndex := make(map[series]int, len(raw.ActivityTiers))
	for _, a := range raw.ActivityTiers {
		if !slices.Contains(allActivityTiers, a.Tier) {
			continue
		}
		a.Worker = SanitizeLabel(a.Worker, "w")
		key := series{a.Worker, a.Tier}
		if i, found := tierIndex[key]; found {
			out.ActivityTiers[i].Workspaces = usageSum(out.ActivityTiers[i].Workspaces, a.Workspaces)
			out.ActivityTiers[i].MemoryMB = usageSum(out.ActivityTiers[i].MemoryMB, a.MemoryMB)
			continue
		}
		tierIndex[key] = len(out.ActivityTiers)
		out.ActivityTiers = append(out.ActivityTiers, a)
	}

	driftIndex := make(map[series]int, len(raw.Drift))
	for _, d := range raw.Drift {
		if !slices.Contains(allDriftKinds, d.Kind) {
			continue
		}
		d.Worker = SanitizeLabel(d.Worker, "w")
		key := series{d.Worker, d.Kind}
		if i, found := driftIndex[key]; found {
			out.Drift[i].Count = usageSum(out.Drift[i].Count, d.Count)
			continue
		}
		driftIndex[key] = len(out.Drift)
		out.Drift = append(out.Drift, d)
	}

	// Cap opt-in detailed workspace series.
	wsList := slices.Clone(raw.Workspaces)
	slices.SortFunc(wsList, func(a, b DetailedWorkspaceMetrics) int {
		if c := cmp.Compare(b.CPUm, a.CPUm); c != 0 {
			return c
		}
		if c := cmp.Compare(b.MemoryMB, a.MemoryMB); c != 0 {
			return c
		}
		return cmp.Compare(a.Workspace, b.Workspace)
	})
	if len(wsList) > caps.MaxDetailedWorkspaces {
		dropped["idekube_workspace_cpu_cores"] += int64(len(wsList) - caps.MaxDetailedWorkspaces)
		wsList = wsList[:caps.MaxDetailedWorkspaces]
	}
	if raw.TotalWorkspaces > int64(len(wsList)) {
		if extra := raw.TotalWorkspaces - int64(len(wsList)) - dropped["idekube_workspace_cpu_cores"]; extra > 0 {
			dropped["idekube_workspace_cpu_cores"] += extra
		}
	}
	for i := range wsList {
		wsList[i].Worker = SanitizeLabel(wsList[i].Worker, "w")
		wsList[i].Workspace = SanitizeLabel(wsList[i].Workspace, "ws")
		wsList[i].TeamLabel = resolveDetailTeamLabel(wsList[i].TeamKey, wsList[i].TeamName, wsList[i].Personal, teamLabelByKey)
	}
	type detailKey struct{ worker, id, team string }
	details := make(map[detailKey]bool, len(wsList))
	out.Workspaces = slices.DeleteFunc(wsList, func(w DetailedWorkspaceMetrics) bool {
		key := detailKey{w.Worker, w.Workspace, w.TeamLabel}
		if details[key] {
			dropped["idekube_workspace_cpu_cores"]++
			return true
		}
		details[key] = true
		return false
	})

	// Cap opt-in detailed volume series.
	volList := slices.Clone(raw.Volumes)
	slices.SortFunc(volList, func(a, b DetailedVolumeMetrics) int {
		if c := cmp.Compare(b.UsedMB, a.UsedMB); c != 0 {
			return c
		}
		return cmp.Compare(a.Volume, b.Volume)
	})
	if len(volList) > caps.MaxDetailedVolumes {
		dropped["idekube_volume_used_bytes"] += int64(len(volList) - caps.MaxDetailedVolumes)
		volList = volList[:caps.MaxDetailedVolumes]
	}
	if raw.TotalVolumes > int64(len(volList)) {
		if extra := raw.TotalVolumes - int64(len(volList)) - dropped["idekube_volume_used_bytes"]; extra > 0 {
			dropped["idekube_volume_used_bytes"] += extra
		}
	}
	for i := range volList {
		volList[i].Worker = SanitizeLabel(volList[i].Worker, "w")
		volList[i].Volume = SanitizeLabel(volList[i].Volume, "vol")
		volList[i].TeamLabel = resolveDetailTeamLabel(volList[i].TeamKey, volList[i].TeamName, volList[i].Personal, teamLabelByKey)
	}
	clear(details)
	out.Volumes = slices.DeleteFunc(volList, func(v DetailedVolumeMetrics) bool {
		key := detailKey{v.Worker, v.Volume, v.TeamLabel}
		if details[key] {
			dropped["idekube_volume_used_bytes"]++
			return true
		}
		details[key] = true
		return false
	})

	for _, n := range dropped {
		out.DroppedSeries += n
	}
	return out, dropped
}

func mergeTeam(dst *TeamMetrics, src TeamMetrics) {
	dst.Workspaces = usageSum(dst.Workspaces, src.Workspaces)
	dst.CPUm = usageSum(dst.CPUm, src.CPUm)
	dst.MemoryMB = usageSum(dst.MemoryMB, src.MemoryMB)
	dst.RxBps = usageSum(dst.RxBps, src.RxBps)
	dst.TxBps = usageSum(dst.TxBps, src.TxBps)
	dst.GPUMemMB = usageSum(dst.GPUMemMB, src.GPUMemMB)
	if src.HasVolume || src.VolUsedMB > 0 || src.VolCapMB > 0 {
		dst.HasVolume = true
		dst.VolUsedMB = usageSum(dst.VolUsedMB, src.VolUsedMB)
		dst.VolCapMB = usageSum(dst.VolCapMB, src.VolCapMB)
	}
}

func teamScore(t TeamMetrics) float64 {
	return float64(t.CPUm)*10 + float64(t.MemoryMB) + float64(t.Workspaces)*1000 + float64(t.VolUsedMB) +
		(float64(t.RxBps)+float64(t.TxBps))/1024 + float64(t.GPUMemMB)
}

func assignUniqueTeamLabels(teams []*TeamMetrics) {
	counts := map[string]int{}
	for _, tm := range teams {
		base := SanitizeLabel(cmp.Or(tm.TeamName, tm.TeamKey), "t")
		tm.TeamLabel = base
		counts[base]++
	}
	for _, tm := range teams {
		if counts[tm.TeamLabel] > 1 || tm.TeamLabel == TeamOtherLabel || tm.TeamLabel == TeamPersonalLabel {
			base := tm.TeamLabel
			if len(base) > 40 {
				base = base[:40]
			}
			tm.TeamLabel = base + "_" + shortHash(tm.TeamKey, 6)
			for i := 1; counts[tm.TeamLabel] != 0; i++ {
				tm.TeamLabel = base + "_" + strconv.Itoa(i)
			}
			counts[tm.TeamLabel] = 1
		}
	}
}

func resolveDetailTeamLabel(key, name string, personal bool, topLabels map[string]string) string {
	if personal || key == TeamPersonalLabel || name == TeamPersonalLabel {
		return TeamPersonalLabel
	}
	if lbl, ok := topLabels[key]; ok {
		return lbl
	}
	return SanitizeLabel(cmp.Or(name, key), "t")
}

// Collector serves cluster observability metrics exclusively from an atomic
// in-memory snapshot populated by the leader background loop. Collect never
// hits PostgreSQL, never blocks, and emits zero cluster gauges on followers.
type Collector struct {
	replica  string
	detailed func() bool
	now      func() time.Time
	staleTTL time.Duration
	caps     atomic.Pointer[Caps]
	leader   atomic.Bool
	snapshot atomic.Pointer[Snapshot]
	onDrop   func(metric, reason string, delta float64)
}

// NewCollector builds a non-blocking, leader-gated observability collector.
func NewCollector(replica string, detailed func() bool) *Collector {
	if detailed == nil {
		detailed = func() bool { return false }
	}
	c := &Collector{
		replica:  SanitizeLabel(cmp.Or(replica, "replica"), "r"),
		detailed: detailed,
		now:      time.Now,
		staleTTL: collectorStaleTTL,
	}
	caps := Caps{}.normalized()
	c.caps.Store(&caps)
	return c
}

// SetCaps updates runtime cardinality caps applied on subsequent snapshots.
func (c *Collector) SetCaps(caps Caps) {
	n := caps.normalized()
	c.caps.Store(&n)
}

// Caps returns the active cardinality caps.
func (c *Collector) Caps() Caps {
	if p := c.caps.Load(); p != nil {
		return *p
	}
	return Caps{}.normalized()
}

// SetLeaderSnapshot applies cardinality caps, records any dropped series via
// onDrop, atomically swaps the active snapshot, and marks this replica as leader.
func (c *Collector) SetLeaderSnapshot(raw Snapshot) {
	if raw.At.IsZero() {
		raw.At = c.now()
	}
	capped, dropped := ApplyCaps(raw, c.Caps())
	if c.onDrop != nil {
		for metric, n := range dropped {
			if n > 0 {
				c.onDrop(metric, "cap_exceeded", float64(n))
			}
		}
	}
	c.snapshot.Store(&capped)
	c.leader.Store(true)
}

// SetFollower marks this replica as a non-leader and clears cached cluster series
// so followers emit only idekube_cluster_metrics_leader{replica}=0.
func (c *Collector) SetFollower() {
	c.leader.Store(false)
	c.snapshot.Store(nil)
}

// IsLeader reports whether this collector currently serves cluster metrics.
func (c *Collector) IsLeader() bool { return c.leader.Load() }

// Snapshot returns the currently cached cluster snapshot, if any.
func (c *Collector) Snapshot() *Snapshot { return c.snapshot.Load() }

var (
	leaderDesc = prometheus.NewDesc(
		"idekube_cluster_metrics_leader",
		"Whether this API server replica currently holds the cluster-metrics leader lease (1) or is a follower (0).",
		[]string{"replica"},
		nil,
	)
	workerLabels  = []string{"worker"}
	teamLabels    = []string{"worker", "team"}
	storageLabels = []string{"worker", "storage_class", "kind"}
	tierLabels    = []string{"worker", "tier"}
	driftLabels   = []string{"worker", "kind"}
	nodeLabels    = []string{"worker", "node"}
	wsLabels      = []string{"worker", "workspace", "team"}
	volLabels     = []string{"worker", "volume", "team"}

	descs = map[string][]*prometheus.Desc{
		"worker": {
			prometheus.NewDesc("idekube_worker_workspaces", "Total running workspaces freshly measured on a worker.", workerLabels, nil),
			prometheus.NewDesc("idekube_worker_cpu_cores", "Total CPU cores used by measured workspaces on a worker.", workerLabels, nil),
			prometheus.NewDesc("idekube_worker_memory_bytes", "Total memory bytes used by measured workspaces on a worker.", workerLabels, nil),
			prometheus.NewDesc("idekube_worker_network_receive_bytes_per_second", "Total workspace network receive rate on a worker.", workerLabels, nil),
			prometheus.NewDesc("idekube_worker_network_transmit_bytes_per_second", "Total workspace network transmit rate on a worker.", workerLabels, nil),
		},
		"worker_gpu": {
			prometheus.NewDesc("idekube_worker_gpu_memory_bytes", "Total workspace GPU memory bytes used on a worker.", workerLabels, nil),
		},
		"activity_tier": {
			prometheus.NewDesc("idekube_workspaces_by_activity_tier", "Running workspaces classified by fused gateway, network, and compute activity tier.", tierLabels, nil),
		},
		"idle_memory": {
			prometheus.NewDesc("idekube_workspace_idle_memory_bytes", "Total memory bytes held by running workspaces in idle_connected or idle_zombie tiers.", workerLabels, nil),
		},
		"storage": {
			prometheus.NewDesc("idekube_storage_bytes", "Storage bytes by worker, storage class, and accounting kind.", storageLabels, nil),
		},
		"drift": {
			prometheus.NewDesc("idekube_state_drift_objects", "Control-plane vs worker-cluster state drift counts by worker and drift kind.", driftLabels, nil),
		},
		"team_workspace": {
			prometheus.NewDesc("idekube_team_workspaces", "Running workspaces measured per bounded Top-K team (__personal__ and __other__ folded).", teamLabels, nil),
			prometheus.NewDesc("idekube_team_cpu_cores", "CPU cores used per bounded Top-K team on a worker.", teamLabels, nil),
			prometheus.NewDesc("idekube_team_memory_bytes", "Memory bytes used per bounded Top-K team on a worker.", teamLabels, nil),
			prometheus.NewDesc("idekube_team_network_receive_bytes_per_second", "Network receive rate per bounded Top-K team on a worker.", teamLabels, nil),
			prometheus.NewDesc("idekube_team_network_transmit_bytes_per_second", "Network transmit rate per bounded Top-K team on a worker.", teamLabels, nil),
		},
		"team_gpu": {
			prometheus.NewDesc("idekube_team_gpu_memory_bytes", "GPU memory bytes used per bounded Top-K team on a worker.", teamLabels, nil),
		},
		"team_volume": {
			prometheus.NewDesc("idekube_team_volume_used_bytes", "Deduplicated measured volume bytes used per bounded Top-K team on a worker.", teamLabels, nil),
			prometheus.NewDesc("idekube_team_volume_capacity_bytes", "Deduplicated measured volume capacity bytes per bounded Top-K team on a worker.", teamLabels, nil),
		},
		"workspace": {
			prometheus.NewDesc("idekube_workspace_cpu_cores", "Opt-in capped per-workspace CPU core usage.", wsLabels, nil),
			prometheus.NewDesc("idekube_workspace_memory_bytes", "Opt-in capped per-workspace working-set memory bytes.", wsLabels, nil),
			prometheus.NewDesc("idekube_workspace_network_receive_bytes_per_second", "Opt-in capped per-workspace network receive rate.", wsLabels, nil),
			prometheus.NewDesc("idekube_workspace_network_transmit_bytes_per_second", "Opt-in capped per-workspace network transmit rate.", wsLabels, nil),
		},
		"workspace_gpu": {
			prometheus.NewDesc("idekube_workspace_gpu_busy_percent", "Opt-in capped per-workspace average GPU utilization percent.", wsLabels, nil),
			prometheus.NewDesc("idekube_workspace_gpu_memory_bytes", "Opt-in capped per-workspace GPU memory bytes.", wsLabels, nil),
		},
		"volume": {
			prometheus.NewDesc("idekube_volume_used_bytes", "Opt-in capped per-volume measured bytes used while mounted.", volLabels, nil),
			prometheus.NewDesc("idekube_volume_capacity_bytes", "Opt-in capped per-volume measured capacity bytes.", volLabels, nil),
		},
		"node": {
			prometheus.NewDesc("idekube_node_cpu_cores", "CPU cores currently used on a worker node.", nodeLabels, nil),
			prometheus.NewDesc("idekube_node_memory_bytes", "Memory bytes currently used on a worker node.", nodeLabels, nil),
			prometheus.NewDesc("idekube_node_allocatable_cpu_cores", "Allocatable CPU cores on a worker node.", nodeLabels, nil),
			prometheus.NewDesc("idekube_node_allocatable_memory_bytes", "Allocatable memory bytes on a worker node.", nodeLabels, nil),
		},
		"node_fs": {
			prometheus.NewDesc("idekube_node_fs_used_bytes", "Root filesystem bytes used on a worker node.", nodeLabels, nil),
			prometheus.NewDesc("idekube_node_fs_capacity_bytes", "Root filesystem capacity in bytes on a worker node.", nodeLabels, nil),
		},
		"node_gpu": {
			prometheus.NewDesc("idekube_node_gpu_count", "Total allocatable GPUs on a worker node.", nodeLabels, nil),
			prometheus.NewDesc("idekube_node_gpu_used", "GPUs currently allocated or active on a worker node.", nodeLabels, nil),
			prometheus.NewDesc("idekube_node_gpu_busy_percent", "Average GPU utilization percentage on a worker node.", nodeLabels, nil),
			prometheus.NewDesc("idekube_node_gpu_memory_used_bytes", "GPU memory bytes currently used on a worker node.", nodeLabels, nil),
			prometheus.NewDesc("idekube_node_gpu_memory_total_bytes", "Total GPU memory bytes on a worker node.", nodeLabels, nil),
		},
	}
)

func (c *Collector) Describe(ch chan<- *prometheus.Desc) {
	ch <- leaderDesc
	for _, list := range descs {
		for _, d := range list {
			ch <- d
		}
	}
}

func (c *Collector) Collect(ch chan<- prometheus.Metric) {
	leading := c.leader.Load()
	leaderVal := 0.0
	if leading {
		leaderVal = 1.0
	}
	ch <- prometheus.MustNewConstMetric(leaderDesc, prometheus.GaugeValue, leaderVal, c.replica)
	if !leading {
		return
	}
	snap := c.snapshot.Load()
	if snap == nil {
		return
	}
	if !snap.At.IsZero() && c.staleTTL > 0 && c.now().Sub(snap.At) > c.staleTTL {
		return
	}

	const mb = 1 << 20
	for _, w := range snap.Workers {
		values := []float64{float64(w.Workspaces), float64(w.CPUm) / 1000, float64(w.MemoryMB) * mb, float64(w.RxBps), float64(w.TxBps)}
		for i, desc := range descs["worker"] {
			ch <- prometheus.MustNewConstMetric(desc, prometheus.GaugeValue, values[i], w.Worker)
		}
		if w.GPUMemMB > 0 {
			ch <- prometheus.MustNewConstMetric(descs["worker_gpu"][0], prometheus.GaugeValue, float64(w.GPUMemMB)*mb, w.Worker)
		}
	}

	idleMemByWorker := map[string]int64{}
	for _, a := range snap.ActivityTiers {
		ch <- prometheus.MustNewConstMetric(descs["activity_tier"][0], prometheus.GaugeValue, float64(a.Workspaces), a.Worker, a.Tier)
		if a.Tier == TierIdleConnected || a.Tier == TierIdleZombie {
			idleMemByWorker[a.Worker] = usageSum(idleMemByWorker[a.Worker], a.MemoryMB)
		} else if _, exists := idleMemByWorker[a.Worker]; !exists {
			idleMemByWorker[a.Worker] = 0
		}
	}
	for wk, memMB := range idleMemByWorker {
		ch <- prometheus.MustNewConstMetric(descs["idle_memory"][0], prometheus.GaugeValue, float64(memMB)*mb, wk)
	}

	for _, s := range snap.Storage {
		ch <- prometheus.MustNewConstMetric(descs["storage"][0], prometheus.GaugeValue, float64(s.NominalMB)*mb, s.Worker, s.StorageClass, StorageNominalRequested)
		ch <- prometheus.MustNewConstMetric(descs["storage"][0], prometheus.GaugeValue, float64(s.MountedMB)*mb, s.Worker, s.StorageClass, StorageMountedRequested)
		ch <- prometheus.MustNewConstMetric(descs["storage"][0], prometheus.GaugeValue, float64(s.UnmountedMB)*mb, s.Worker, s.StorageClass, StorageUnmountedRequested)
		if s.HasPhysical {
			ch <- prometheus.MustNewConstMetric(descs["storage"][0], prometheus.GaugeValue, float64(s.PhysicalUsedMB)*mb, s.Worker, s.StorageClass, StoragePhysicalUsed)
			ch <- prometheus.MustNewConstMetric(descs["storage"][0], prometheus.GaugeValue, float64(s.PhysicalCapacityMB)*mb, s.Worker, s.StorageClass, StoragePhysicalCapacity)
		}
	}

	for _, d := range snap.Drift {
		ch <- prometheus.MustNewConstMetric(descs["drift"][0], prometheus.GaugeValue, float64(d.Count), d.Worker, d.Kind)
	}

	for _, tm := range snap.Teams {
		tl := []string{tm.Worker, tm.TeamLabel}
		if tm.Workspaces > 0 || tm.CPUm > 0 || tm.MemoryMB > 0 || tm.RxBps > 0 || tm.TxBps > 0 || tm.GPUMemMB > 0 {
			values := []float64{float64(tm.Workspaces), float64(tm.CPUm) / 1000, float64(tm.MemoryMB) * mb, float64(tm.RxBps), float64(tm.TxBps)}
			for i, desc := range descs["team_workspace"] {
				ch <- prometheus.MustNewConstMetric(desc, prometheus.GaugeValue, values[i], tl...)
			}
			if tm.GPUMemMB > 0 {
				ch <- prometheus.MustNewConstMetric(descs["team_gpu"][0], prometheus.GaugeValue, float64(tm.GPUMemMB)*mb, tl...)
			}
		}
		if tm.HasVolume {
			values := []float64{float64(tm.VolUsedMB) * mb, float64(tm.VolCapMB) * mb}
			for i, desc := range descs["team_volume"] {
				ch <- prometheus.MustNewConstMetric(desc, prometheus.GaugeValue, values[i], tl...)
			}
		}
	}

	for _, n := range snap.Nodes {
		nl := []string{n.Worker, n.Node}
		values := []float64{float64(n.CPUm) / 1000, float64(n.MemoryMB) * mb, float64(n.AllocatableCPUm) / 1000, float64(n.AllocatableMemoryMB) * mb}
		for i, desc := range descs["node"] {
			ch <- prometheus.MustNewConstMetric(desc, prometheus.GaugeValue, values[i], nl...)
		}
		if n.FsCapacityMB > 0 {
			fsVals := []float64{float64(n.FsUsedMB) * mb, float64(n.FsCapacityMB) * mb}
			for i, desc := range descs["node_fs"] {
				ch <- prometheus.MustNewConstMetric(desc, prometheus.GaugeValue, fsVals[i], nl...)
			}
		}
		if n.GPUCount > 0 || n.GPUBusyPercent > 0 || n.GPUMemoryTotalMB > 0 {
			gpuVals := []float64{float64(n.GPUCount), float64(n.GPUUsed), float64(n.GPUBusyPercent), float64(n.GPUMemoryUsedMB) * mb, float64(n.GPUMemoryTotalMB) * mb}
			for i, desc := range descs["node_gpu"] {
				ch <- prometheus.MustNewConstMetric(desc, prometheus.GaugeValue, gpuVals[i], nl...)
			}
		}
	}

	if !c.detailed() {
		return
	}
	for _, w := range snap.Workspaces {
		labels := []string{w.Worker, w.Workspace, w.TeamLabel}
		values := []float64{float64(w.CPUm) / 1000, float64(w.MemoryMB) * mb, float64(w.RxBps), float64(w.TxBps)}
		for i, desc := range descs["workspace"] {
			ch <- prometheus.MustNewConstMetric(desc, prometheus.GaugeValue, values[i], labels...)
		}
		if w.GPUBusyPercent > 0 || w.GPUMemoryMB > 0 {
			gpuVals := []float64{float64(w.GPUBusyPercent), float64(w.GPUMemoryMB) * mb}
			for i, desc := range descs["workspace_gpu"] {
				ch <- prometheus.MustNewConstMetric(desc, prometheus.GaugeValue, gpuVals[i], labels...)
			}
		}
	}
	for _, v := range snap.Volumes {
		labels := []string{v.Worker, v.Volume, v.TeamLabel}
		values := []float64{float64(v.UsedMB) * mb, float64(v.CapacityMB) * mb}
		for i, desc := range descs["volume"] {
			ch <- prometheus.MustNewConstMetric(desc, prometheus.GaugeValue, values[i], labels...)
		}
	}
}

func registerCounterVec(reg prometheus.Registerer, opts prometheus.CounterOpts, labels []string) *prometheus.CounterVec {
	c := prometheus.NewCounterVec(opts, labels)
	if reg == nil {
		return c
	}
	if err := reg.Register(c); err != nil {
		if already, ok := errors.AsType[prometheus.AlreadyRegisteredError](err); ok {
			if existing, ok := already.ExistingCollector.(*prometheus.CounterVec); ok {
				return existing
			}
		}
	}
	return c
}

func registerGaugeVec(reg prometheus.Registerer, opts prometheus.GaugeOpts, labels []string) *prometheus.GaugeVec {
	g := prometheus.NewGaugeVec(opts, labels)
	if reg == nil {
		return g
	}
	if err := reg.Register(g); err != nil {
		if already, ok := errors.AsType[prometheus.AlreadyRegisteredError](err); ok {
			if existing, ok := already.ExistingCollector.(*prometheus.GaugeVec); ok {
				return existing
			}
		}
	}
	return g
}

func registerHistogramVec(reg prometheus.Registerer, opts prometheus.HistogramOpts, labels []string) *prometheus.HistogramVec {
	h := prometheus.NewHistogramVec(opts, labels)
	if reg == nil {
		return h
	}
	if err := reg.Register(h); err != nil {
		if already, ok := errors.AsType[prometheus.AlreadyRegisteredError](err); ok {
			if existing, ok := already.ExistingCollector.(*prometheus.HistogramVec); ok {
				return existing
			}
		}
	}
	return h
}
