// Package observability keeps what workers' agents say their workspaces,
// the volumes these mount and their nodes use: the latest of it, shown to
// administrators and to the people of each workspace, and exposed as
// low-cardinality leader-only cluster metrics for Prometheus. It also tells
// people whose volume is nearly full.
package observability

import (
	"cmp"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"google.golang.org/protobuf/proto"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/events"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/notice"
	"github.com/idekube-project/idekube-platform/backend/core/safe"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/modules/observability/store"
	"github.com/idekube-project/idekube-platform/backend/modules/team"
	"github.com/idekube-project/idekube-platform/backend/modules/worker"
)

const (
	Name = "observability"
	// A sample older than this no longer tells what runs: agents sample
	// every minute.
	fresh = 5 * time.Minute
	// volumeFull is the event of a volume nearly full.
	volumeFull = "observability.volume_full"

	// Lease and background snapshot timing for leader-only cluster metrics.
	clusterMetricsLeaseName = "cluster_metrics"
	snapshotInterval        = 30 * time.Second
	clusterMetricsLeaseTTL  = 45 * time.Second
	collectorStaleTTL       = 2 * time.Minute
	collectorTimeout        = 5 * time.Second
	minRefreshInterval      = 5 * time.Second
	maxReportedNodes        = 5000
	maxReportedClasses      = 256
	// A single reading is in MiB, millicores or bytes/s. Leave room to
	// aggregate and convert units before exposing data to consumers.
	maxReading = 1 << 40
)

//go:embed migrations/*.sql
var migrations embed.FS

type Settings struct {
	PrometheusURL    string `json:"prometheus_url" doc:"A Prometheus that scrapes the API servers, to show how use went over time, e.g. http://idekube-prometheus:9090; empty shows only what is used now."`
	VolumeFull       int    `json:"volume_full_percent" minimum:"0" maximum:"100" doc:"Tell the people of a volume once it is this full, in percent; 0 tells nobody."`
	WorkspaceMetrics bool   `json:"workspace_metrics" advanced:"true" doc:"Emit per-workspace and per-volume UUID series on /metrics. Off by default to avoid high Prometheus cardinality at scale; worker, team and node aggregates are always emitted."`
}

func (s Settings) Validate() error {
	if s.PrometheusURL == "" {
		return nil
	}
	if u, err := url.Parse(s.PrometheusURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("prometheus_url: not an http(s) URL")
	}
	return nil
}

var Section = settings.New(Name, "Observability", func() Settings { return Settings{VolumeFull: 90} })

// UsageHook observes raw worker Usage frames after they are recorded.
type UsageHook func(ctx context.Context, workerID uuid.UUID, u *workerv1.Usage) error

// OrphanSessionCounter returns per-worker counts of open billing usage sessions
// whose workspaces are no longer running (injected in Wave 2 from workspace module).
type OrphanSessionCounter func(ctx context.Context) (map[string]int64, error)

// TelemetrySummary is the lightweight JSON payload exposed on the internal ops
// plane (/internal/v1/telemetry/summary) for Lite/Netdata deployments.
type TelemetrySummary struct {
	GeneratedAt              time.Time             `json:"generated_at"`
	Replica                  string                `json:"replica"`
	Leader                   bool                  `json:"leader"`
	Stale                    bool                  `json:"stale"`
	Workers                  []WorkerSummary       `json:"workers"`
	WorkspacesByPhase        map[string]int64      `json:"workspaces_by_phase"`
	WorkspacesByActivityTier map[string]int64      `json:"workspaces_by_activity_tier"`
	IdleMemoryBytes          int64                 `json:"idle_memory_bytes"`
	Storage                  []StorageClassSummary `json:"storage"`
	Drift                    map[string]int64      `json:"drift"`
	DroppedSeries            int64                 `json:"dropped_series"`
}

// WorkerSummary summarizes one worker in TelemetrySummary.
type WorkerSummary struct {
	Worker          string  `json:"worker"`
	State           string  `json:"state"`
	Online          bool    `json:"online"`
	Workspaces      int64   `json:"workspaces"`
	CPUCores        float64 `json:"cpu_cores"`
	MemoryBytes     int64   `json:"memory_bytes"`
	RxBps           int64   `json:"rx_bps"`
	TxBps           int64   `json:"tx_bps"`
	IdleMemoryBytes int64   `json:"idle_memory_bytes"`
}

// StorageClassSummary summarizes nominal vs physical storage in TelemetrySummary.
type StorageClassSummary struct {
	Worker                string `json:"worker"`
	StorageClass          string `json:"storage_class"`
	Shared                bool   `json:"shared"`
	NominalBytes          int64  `json:"nominal_bytes"`
	MountedBytes          int64  `json:"mounted_bytes"`
	UnmountedBytes        int64  `json:"unmounted_bytes"`
	PhysicalUsedBytes     int64  `json:"physical_used_bytes"`
	PhysicalCapacityBytes int64  `json:"physical_capacity_bytes"`
}

type Observability struct {
	d         *module.Deps
	prom      *promHistory
	api       atomic.Pointer[api.API]
	replica   string
	collector *Collector

	cardinalityDropped *prometheus.CounterVec
	collectorStale     *prometheus.GaugeVec
	collectorDuration  *prometheus.HistogramVec
	recordCollector    func(collector string, stale bool, took time.Duration)
	metaMu             sync.RWMutex
	stale              atomic.Bool

	refreshMu sync.Mutex

	hooksMu         sync.RWMutex
	usageHooks      []UsageHook
	orphanSessions  OrphanSessionCounter
	leadershipHooks []func(ctx context.Context, leading bool)

	loopMu      sync.Mutex
	loopCancel  context.CancelFunc
	loopDone    chan struct{}
	loopRunning atomic.Bool
	wakeCh      chan struct{}
}

func (o *Observability) readPool() *pgxpool.Pool {
	if a := o.api.Load(); a != nil {
		return a.ReadPool()
	}
	return o.d.Pool
}

// New builds the observability module with its default wiring.
func New(d *module.Deps, workers *worker.Workers) *module.Module {
	_, mod := NewService(d, workers)
	return mod
}

// NewService builds the observability service and its module descriptor so
// assembly can wire Start, Summary, OnUsage, and SetOrphanSessionCounter.
func NewService(d *module.Deps, workers *worker.Workers) (*Observability, *module.Module) {
	replica := SanitizeLabel(cmp.Or(d.Config.Replica, "r_"+shortHash(uuid.NewString(), 8)), "r")
	o := &Observability{
		d:       d,
		prom:    newPromHistory(),
		replica: replica,
		wakeCh:  make(chan struct{}, 1),
	}
	o.collector = NewCollector(replica, func() bool {
		if o.d == nil || o.d.Settings == nil {
			return false
		}
		return Section.Of(o.d.Settings).WorkspaceMetrics
	})
	if d != nil && d.Metrics != nil {
		o.cardinalityDropped = registerCounterVec(d.Metrics, prometheus.CounterOpts{
			Name: "idekube_observability_cardinality_dropped_total",
			Help: "Metric observations folded or dropped by runtime cardinality caps",
		}, []string{"metric", "reason"})
		o.collectorStale = registerGaugeVec(d.Metrics, prometheus.GaugeOpts{
			Name: "idekube_metrics_collector_stale",
			Help: "Whether a background or cached metrics collector is currently serving stale data (1=stale, 0=fresh)",
		}, []string{"collector"})
		o.collectorDuration = registerHistogramVec(d.Metrics, prometheus.HistogramOpts{
			Name:    "idekube_observability_collector_duration_seconds",
			Help:    "Duration of metrics collector refresh runs in seconds",
			Buckets: []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10},
		}, []string{"collector"})
		o.collector.onDrop = func(metric, reason string, delta float64) {
			o.metaMu.RLock()
			c := o.cardinalityDropped
			o.metaMu.RUnlock()
			if c != nil {
				c.WithLabelValues(metric, reason).Add(delta)
			}
		}
		d.Metrics.MustRegister(o.collector)
	}
	if workers != nil {
		worker.Serve(workers, o.usage)
	}
	if d != nil && d.Settings != nil {
		d.Settings.OnUpdate(Name, func(_ context.Context, tx *db.Tx, before, after any) error {
			b, _ := before.(Settings)
			a, _ := after.(Settings)
			if b.WorkspaceMetrics != a.WorkspaceMetrics && tx != nil {
				detailed := a.WorkspaceMetrics
				tx.OnCommit(func(ctx context.Context) {
					rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), collectorTimeout)
					defer cancel()
					_ = o.refreshWithDetailed(rctx, detailed)
				})
			}
			return nil
		})
	}
	mod := &module.Module{
		Name:       Name,
		Migrations: module.Migrations(migrations),
		Settings:   []settings.Entry{Section},
		Events:     []string{volumeFull},
		Notices:    notices,
		Routes:     o.routes,
		Start:      o.Start,
		Stop:       o.Stop,
		TelemetrySummary: func(ctx context.Context) (any, error) {
			return o.Summary(ctx)
		},
	}
	return o, mod
}

// Collector returns the underlying non-blocking Prometheus collector.
func (o *Observability) Collector() *Collector { return o.collector }

// OnUsage registers a callback invoked after worker Usage frames are persisted.
func (o *Observability) OnUsage(fn UsageHook) {
	if fn == nil {
		return
	}
	o.hooksMu.Lock()
	o.usageHooks = append(o.usageHooks, fn)
	o.hooksMu.Unlock()
}

// SetOrphanSessionCounter injects an optional provider for usage_open_session_orphan drift counts.
func (o *Observability) SetOrphanSessionCounter(fn OrphanSessionCounter) {
	o.hooksMu.Lock()
	o.orphanSessions = fn
	o.hooksMu.Unlock()
}

// OnLeadershipRefresh registers a callback invoked on each refresh cycle with
// whether this replica holds the cluster_metrics leader lease, and with
// leading=false when Stop releases leadership.
func (o *Observability) OnLeadershipRefresh(fn func(ctx context.Context, leading bool)) {
	if fn == nil {
		return
	}
	o.hooksMu.Lock()
	o.leadershipHooks = append(o.leadershipHooks, fn)
	o.hooksMu.Unlock()
}

func (o *Observability) notifyLeadership(ctx context.Context, leading bool) {
	o.hooksMu.RLock()
	hooks := slices.Clone(o.leadershipHooks)
	o.hooksMu.RUnlock()
	for _, fn := range hooks {
		_ = safe.Do("observability.leadership", func() error {
			fn(ctx, leading)
			return nil
		})
	}
}

// SetDetailedCap configures the hard runtime cap applied when workspace_metrics is enabled.
func (o *Observability) SetDetailedCap(maxWorkspaces, maxVolumes int) {
	caps := o.collector.Caps()
	if maxWorkspaces > 0 {
		caps.MaxDetailedWorkspaces = maxWorkspaces
	}
	if maxVolumes > 0 {
		caps.MaxDetailedVolumes = maxVolumes
	}
	o.collector.SetCaps(caps)
}

// SetMetaMetrics binds shared meta-observability collectors owned by core/metrics
// (used during Wave 2 assembly when core/metrics registers them first).
func (o *Observability) SetMetaMetrics(dropped *prometheus.CounterVec, stale *prometheus.GaugeVec, duration *prometheus.HistogramVec) {
	o.metaMu.Lock()
	if dropped != nil {
		o.cardinalityDropped = dropped
	}
	if stale != nil {
		o.collectorStale = stale
	}
	if duration != nil {
		o.collectorDuration = duration
	}
	o.metaMu.Unlock()
}

// SetCollectorRecorder wires core/metrics's RecordCollector callback so stale
// and duration metrics are reported directly through the shared registry.
func (o *Observability) SetCollectorRecorder(fn func(collector string, stale bool, took time.Duration)) {
	o.metaMu.Lock()
	o.recordCollector = fn
	o.metaMu.Unlock()
}

// Start runs the leader-gated background snapshot loop every 30s until ctx or Stop ends it.
func (o *Observability) Start(ctx context.Context) {
	if o.d == nil || o.d.Pool == nil {
		return
	}
	o.loopMu.Lock()
	if o.loopCancel != nil {
		o.loopMu.Unlock()
		return
	}
	loopCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	o.loopCancel = cancel
	o.loopDone = done
	o.loopRunning.Store(true)
	if o.wakeCh == nil {
		o.wakeCh = make(chan struct{}, 1)
	}
	o.loopMu.Unlock()

	go func() {
		defer func() {
			o.loopRunning.Store(false)
			close(done)
		}()
		runOnce := func() {
			if err := safe.Do("observability.snapshot", func() error {
				rctx, rcancel := context.WithTimeout(loopCtx, collectorTimeout)
				defer rcancel()
				return o.Refresh(rctx)
			}); err != nil && loopCtx.Err() == nil {
				slog.Warn("cluster metrics snapshot refresh failed", "replica", o.replica, "error", err)
			}
		}
		runSnapshots(loopCtx, o.wakeCh, runOnce)
	}()
}

func runSnapshots(ctx context.Context, wake <-chan struct{}, run func()) {
	last := time.Now()
	ticker := time.NewTicker(minRefreshInterval)
	defer ticker.Stop()
	run()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			select {
			case <-wake:
			default:
				if now.Sub(last) < snapshotInterval {
					continue
				}
			}
			last = now
			run()
		}
	}
}

// Stop terminates the background snapshot loop and releases the leader lease so
// another replica can assume cluster-metrics emission immediately.
func (o *Observability) Stop(ctx context.Context) {
	o.loopMu.Lock()
	cancel := o.loopCancel
	done := o.loopDone
	o.loopCancel = nil
	o.loopDone = nil
	o.loopMu.Unlock()

	if cancel != nil {
		cancel()
	}
	if done != nil {
		select {
		case <-done:
		case <-ctx.Done():
		}
	}
	if o.collector.IsLeader() && o.d != nil && o.d.Pool != nil {
		rctx, rcancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer rcancel()
		_ = store.New(o.d.Pool).ReleaseLease(rctx, store.ReleaseLeaseParams{
			Name:  clusterMetricsLeaseName,
			Owner: o.replica,
		})
	}
	o.collector.SetFollower()
	o.notifyLeadership(ctx, false)
}

// Refresh acquires or renews the transactional leader lease and, when leading,
// refreshes the in-memory cluster metrics snapshot from SQL aggregates.
func (o *Observability) Refresh(ctx context.Context) error {
	detailed := false
	if o.d != nil && o.d.Settings != nil {
		detailed = Section.Of(o.d.Settings).WorkspaceMetrics
	}
	return o.refreshWithDetailed(ctx, detailed)
}

func (o *Observability) refreshWithDetailed(ctx context.Context, detailed bool) error {
	if o.d == nil || o.d.Pool == nil {
		return nil
	}
	o.refreshMu.Lock()
	defer o.refreshMu.Unlock()

	start := time.Now()
	_, err := store.New(o.d.Pool).AcquireLease(ctx, store.AcquireLeaseParams{
		Name:  clusterMetricsLeaseName,
		Owner: o.replica,
		TtlS:  clusterMetricsLeaseTTL.Seconds(),
	})
	if db.IsNotFound(err) {
		o.collector.SetFollower()
		o.notifyLeadership(ctx, false)
		o.recordRefresh(false, time.Since(start))
		return nil
	}
	if err != nil {
		o.recordRefresh(true, time.Since(start))
		return err
	}

	snap, err := o.querySnapshot(ctx, detailed)
	if err != nil {
		o.recordRefresh(true, time.Since(start))
		o.notifyLeadership(ctx, true)
		return err
	}
	o.recordRefresh(false, time.Since(start))
	o.collector.SetLeaderSnapshot(snap)
	o.notifyLeadership(ctx, true)
	return nil
}

func (o *Observability) recordRefresh(stale bool, d time.Duration) {
	o.stale.Store(stale)
	o.metaMu.RLock()
	rec := o.recordCollector
	g := o.collectorStale
	h := o.collectorDuration
	o.metaMu.RUnlock()
	if rec != nil {
		rec(Name, stale, d)
		return
	}
	if g != nil {
		val := 0.0
		if stale {
			val = 1.0
		}
		g.WithLabelValues(Name).Set(val)
	}
	if h != nil {
		h.WithLabelValues(Name).Observe(d.Seconds())
	}
}

func (o *Observability) querySnapshot(ctx context.Context, detailed bool) (Snapshot, error) {
	q := store.New(o.readPool())
	freshSec := fresh.Seconds()
	caps := o.collector.Caps()
	snap := Snapshot{
		At:                time.Now().UTC(),
		WorkspacesByPhase: map[string]int64{},
	}

	workerRows, err := q.WorkerWorkspaceAggregates(ctx, freshSec)
	if err != nil {
		return Snapshot{}, err
	}
	snap.Workers = make([]WorkerMetrics, len(workerRows))
	for i, r := range workerRows {
		snap.Workers[i] = WorkerMetrics{
			Worker:     r.Worker,
			Workspaces: r.Workspaces,
			CPUm:       r.CPUm,
			MemoryMB:   r.MemoryMB,
			RxBps:      r.RxBps,
			TxBps:      r.TxBps,
			GPUMemMB:   r.GpuMemoryMb,
		}
	}

	teamWS, err := q.TeamWorkspaceAggregates(ctx, freshSec)
	if err != nil {
		return Snapshot{}, err
	}
	for _, r := range teamWS {
		snap.Teams = append(snap.Teams, TeamMetrics{
			Worker:     r.Worker,
			TeamKey:    r.TeamKey,
			TeamName:   r.TeamName,
			Personal:   r.Personal,
			Workspaces: r.Workspaces,
			CPUm:       r.CPUm,
			MemoryMB:   r.MemoryMB,
			RxBps:      r.RxBps,
			TxBps:      r.TxBps,
			GPUMemMB:   r.GpuMemoryMb,
		})
	}

	teamVol, err := q.TeamVolumeAggregates(ctx, freshSec)
	if err != nil {
		return Snapshot{}, err
	}
	for _, r := range teamVol {
		snap.Teams = append(snap.Teams, TeamMetrics{
			Worker:    r.Worker,
			TeamKey:   r.TeamKey,
			TeamName:  r.TeamName,
			Personal:  r.Personal,
			VolUsedMB: r.UsedMb,
			VolCapMB:  r.CapacityMb,
			HasVolume: true,
		})
	}

	nomRows, err := q.StorageClassNominal(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	for _, r := range nomRows {
		snap.Storage = append(snap.Storage, StorageClassMetrics{
			Worker:       r.Worker,
			StorageClass: r.StorageClass,
			NominalMB:    r.NominalMb,
			MountedMB:    r.MountedMb,
			UnmountedMB:  r.UnmountedMb,
		})
	}
	physRows, err := q.StorageClassPhysical(ctx, freshSec)
	if err != nil {
		return Snapshot{}, err
	}
	for _, r := range physRows {
		snap.Storage = append(snap.Storage, StorageClassMetrics{
			Worker:             r.Worker,
			StorageClass:       r.StorageClass,
			Shared:             r.Shared,
			PhysicalUsedMB:     r.PhysicalUsedMb,
			PhysicalCapacityMB: r.PhysicalCapacityMb,
			HasPhysical:        true,
		})
	}

	tierRows, err := q.WorkspaceActivityTiers(ctx, freshSec)
	if err != nil {
		return Snapshot{}, err
	}
	snap.ActivityTiers = make([]ActivityTierMetrics, len(tierRows))
	for i, r := range tierRows {
		snap.ActivityTiers[i] = ActivityTierMetrics{
			Worker:     r.Worker,
			Tier:       r.Tier,
			Workspaces: r.Workspaces,
			MemoryMB:   r.MemoryMB,
		}
	}

	workersOverview, err := q.WorkersOverview(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	snap.WorkerOverview = make([]WorkerInfo, len(workersOverview))
	for i, w := range workersOverview {
		snap.WorkerOverview[i] = WorkerInfo{Name: w.Name, State: w.State, Online: w.Online}
	}

	phaseRows, err := q.WorkspacePhaseCounts(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	for _, r := range phaseRows {
		snap.WorkspacesByPhase[r.Phase] = r.N
	}

	driftRows, err := q.StateDriftCounts(ctx, freshSec)
	if err != nil {
		return Snapshot{}, err
	}
	type driftKey struct{ worker, kind string }
	driftMap := map[driftKey]int64{}
	for _, w := range workersOverview {
		for _, kind := range allDriftKinds {
			driftMap[driftKey{w.Name, kind}] = 0
		}
	}
	for _, r := range driftRows {
		driftMap[driftKey{r.Worker, r.Kind}] = r.N
	}
	o.hooksMu.RLock()
	orphanFn := o.orphanSessions
	o.hooksMu.RUnlock()
	if orphanFn != nil {
		if counts, err := orphanFn(ctx); err == nil {
			for wk, n := range counts {
				driftMap[driftKey{wk, DriftUsageOpenSessionOrphan}] = n
			}
		}
	}
	for k, n := range driftMap {
		snap.Drift = append(snap.Drift, DriftMetric{Worker: k.worker, Kind: k.kind, Count: n})
	}
	slices.SortFunc(snap.Drift, func(a, b DriftMetric) int {
		if c := cmp.Compare(a.Worker, b.Worker); c != 0 {
			return c
		}
		return cmp.Compare(a.Kind, b.Kind)
	})

	nodeLimit := int32(caps.MaxNodesPerWorker)
	nodeRows, err := q.FreshNodesCapped(ctx, store.FreshNodesCappedParams{FreshS: freshSec, Lim: nodeLimit})
	if err != nil {
		return Snapshot{}, err
	}
	totalNodes, err := q.CountFreshNodes(ctx, freshSec)
	if err != nil {
		return Snapshot{}, err
	}
	snap.TotalNodes = totalNodes
	snap.Nodes = make([]NodeMetrics, len(nodeRows))
	for i, n := range nodeRows {
		snap.Nodes[i] = NodeMetrics{
			Worker:              n.WorkerName,
			Node:                n.Name,
			CPUm:                n.CPUm,
			MemoryMB:            n.MemoryMB,
			AllocatableCPUm:     n.AllocatableCpuM,
			AllocatableMemoryMB: n.AllocatableMemoryMb,
			FsUsedMB:            n.FsUsedMb,
			FsCapacityMB:        n.FsCapacityMb,
			GPUCount:            int64(n.GpuCount),
			GPUUsed:             int64(n.GpuUsed),
			GPUBusyPercent:      int64(n.GpuBusyPercent),
			GPUMemoryUsedMB:     n.GpuMemoryUsedMb,
			GPUMemoryTotalMB:    n.GpuMemoryTotalMb,
		}
	}

	if detailed {
		wsRows, err := q.FreshWorkspacesCapped(ctx, store.FreshWorkspacesCappedParams{FreshS: freshSec, Lim: int32(caps.MaxDetailedWorkspaces)})
		if err != nil {
			return Snapshot{}, err
		}
		totalWS, err := q.CountFreshWorkspaces(ctx, freshSec)
		if err != nil {
			return Snapshot{}, err
		}
		snap.TotalWorkspaces = totalWS
		snap.Workspaces = make([]DetailedWorkspaceMetrics, len(wsRows))
		for i, w := range wsRows {
			snap.Workspaces[i] = DetailedWorkspaceMetrics{
				Worker:         w.Worker,
				Workspace:      w.WorkspaceID,
				TeamKey:        w.TeamKey,
				TeamName:       w.TeamName,
				Personal:       w.Personal,
				CPUm:           w.CPUm,
				MemoryMB:       w.MemoryMB,
				RxBps:          w.RxBps,
				TxBps:          w.TxBps,
				GPUBusyPercent: int64(w.GpuBusyPercent),
				GPUMemoryMB:    w.GpuMemoryMb,
			}
		}

		volRows, err := q.FreshVolumesCapped(ctx, store.FreshVolumesCappedParams{FreshS: freshSec, Lim: int32(caps.MaxDetailedVolumes)})
		if err != nil {
			return Snapshot{}, err
		}
		totalVol, err := q.CountFreshVolumes(ctx, freshSec)
		if err != nil {
			return Snapshot{}, err
		}
		snap.TotalVolumes = totalVol
		snap.Volumes = make([]DetailedVolumeMetrics, len(volRows))
		for i, v := range volRows {
			snap.Volumes[i] = DetailedVolumeMetrics{
				Worker:     v.Worker,
				Volume:     v.VolumeID,
				TeamKey:    v.TeamKey,
				TeamName:   v.TeamName,
				Personal:   v.Personal,
				UsedMB:     v.UsedMb,
				CapacityMB: v.CapacityMb,
			}
		}
	}

	return snap, nil
}

// Summary builds a lightweight JSON telemetry summary for /internal/v1/telemetry/summary
// (Lite/Netdata mode). Reads from the leader's in-memory snapshot when fresh, or
// executes read-replica SQL aggregates on followers.
func (o *Observability) Summary(ctx context.Context) (TelemetrySummary, error) {
	snap := o.collector.Snapshot()
	if snap == nil || time.Since(snap.At) > snapshotInterval {
		if o.d != nil && o.d.Pool != nil {
			qctx, cancel := context.WithTimeout(ctx, collectorTimeout)
			defer cancel()
			freshSnap, err := o.querySnapshot(qctx, false)
			if err != nil {
				if snap == nil {
					return TelemetrySummary{}, err
				}
			} else {
				capped, _ := ApplyCaps(freshSnap, o.collector.Caps())
				snap = &capped
			}
		}
	}
	if snap == nil {
		return TelemetrySummary{
			GeneratedAt:              time.Now().UTC(),
			Replica:                  o.replica,
			Leader:                   o.collector.IsLeader(),
			Stale:                    o.stale.Load(),
			Workers:                  []WorkerSummary{},
			WorkspacesByPhase:        map[string]int64{},
			WorkspacesByActivityTier: map[string]int64{},
			Storage:                  []StorageClassSummary{},
			Drift:                    map[string]int64{},
		}, nil
	}
	return buildTelemetrySummary(*snap, o.replica, o.collector.IsLeader(), o.stale.Load()), nil
}

func usageBytes(mib int64) int64 {
	if mib > math.MaxInt64>>20 {
		return math.MaxInt64
	}
	return mib << 20
}

func buildTelemetrySummary(snap Snapshot, replica string, leader, stale bool) TelemetrySummary {
	out := TelemetrySummary{
		GeneratedAt:              snap.At,
		Replica:                  replica,
		Leader:                   leader,
		Stale:                    stale,
		WorkspacesByPhase:        map[string]int64{},
		WorkspacesByActivityTier: map[string]int64{},
		Drift:                    map[string]int64{},
	}
	maps.Copy(out.WorkspacesByPhase, snap.WorkspacesByPhase)

	idleByWorker := map[string]int64{}
	for _, a := range snap.ActivityTiers {
		out.WorkspacesByActivityTier[a.Tier] += a.Workspaces
		if a.Tier == TierIdleConnected || a.Tier == TierIdleZombie {
			idleByWorker[a.Worker] = usageSum(idleByWorker[a.Worker], usageBytes(a.MemoryMB))
			out.IdleMemoryBytes = usageSum(out.IdleMemoryBytes, usageBytes(a.MemoryMB))
		}
	}

	workerStats := map[string]WorkerMetrics{}
	for _, w := range snap.Workers {
		workerStats[w.Worker] = w
	}
	seenWorkers := map[string]bool{}
	for _, info := range snap.WorkerOverview {
		wk := SanitizeLabel(info.Name, "w")
		seenWorkers[wk] = true
		ws := workerStats[wk]
		out.Workers = append(out.Workers, WorkerSummary{
			Worker:          wk,
			State:           info.State,
			Online:          info.Online,
			Workspaces:      ws.Workspaces,
			CPUCores:        float64(ws.CPUm) / 1000,
			MemoryBytes:     usageBytes(ws.MemoryMB),
			RxBps:           ws.RxBps,
			TxBps:           ws.TxBps,
			IdleMemoryBytes: idleByWorker[wk],
		})
	}
	for _, ws := range snap.Workers {
		if seenWorkers[ws.Worker] {
			continue
		}
		out.Workers = append(out.Workers, WorkerSummary{
			Worker:          ws.Worker,
			State:           "active",
			Online:          true,
			Workspaces:      ws.Workspaces,
			CPUCores:        float64(ws.CPUm) / 1000,
			MemoryBytes:     usageBytes(ws.MemoryMB),
			RxBps:           ws.RxBps,
			TxBps:           ws.TxBps,
			IdleMemoryBytes: idleByWorker[ws.Worker],
		})
	}
	if out.Workers == nil {
		out.Workers = []WorkerSummary{}
	}

	out.Storage = make([]StorageClassSummary, len(snap.Storage))
	for i, s := range snap.Storage {
		out.Storage[i] = StorageClassSummary{
			Worker:                s.Worker,
			StorageClass:          s.StorageClass,
			Shared:                s.Shared,
			NominalBytes:          usageBytes(s.NominalMB),
			MountedBytes:          usageBytes(s.MountedMB),
			UnmountedBytes:        usageBytes(s.UnmountedMB),
			PhysicalUsedBytes:     usageBytes(s.PhysicalUsedMB),
			PhysicalCapacityBytes: usageBytes(s.PhysicalCapacityMB),
		}
	}

	for _, d := range snap.Drift {
		out.Drift[d.Kind] += d.Count
	}
	out.DroppedSeries = snap.DroppedSeries
	return out
}

// One row per key avoids conflicting upserts within a page. Database
// limits additionally cover multiple pages and overlapping agent sessions.
func usagePage[T any](items []*T, key func(*T) string, maxLen, limit int) []*T {
	out := make([]*T, 0, min(len(items), limit))
	seen := make(map[string]bool, cap(out))
	for _, item := range items {
		k := key(item)
		if k == "" || len(k) > maxLen || strings.ContainsRune(k, 0) || seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, item)
		if len(out) == limit {
			break
		}
	}
	return out
}

// usage keeps what an agent says its worker uses. A sample comes in pages;
// the last one says what no longer runs.
func (o *Observability) usage(ctx context.Context, workerID uuid.UUID, u *workerv1.Usage) (proto.Message, error) {
	now := time.Now()
	if u.At < now.Add(-fresh).Unix() {
		return nil, nil
	}
	clockAhead := u.At > now.Add(time.Minute).Unix()
	at := time.Unix(min(u.At, now.Add(time.Minute).Unix()), 0)
	window := max(uint64(u.WindowS), 1)
	u = &workerv1.Usage{
		At: at.Unix(), WindowS: u.WindowS, Last: u.Last,
		Workspaces:     usagePage(u.Workspaces, (*workerv1.WorkspaceUsage).GetId, 16, len(u.Workspaces)),
		Volumes:        usagePage(u.Volumes, (*workerv1.VolumeUsage).GetId, 16, len(u.Volumes)),
		Nodes:          usagePage(u.Nodes, (*workerv1.NodeUsage).GetName, 253, maxReportedNodes),
		StorageClasses: usagePage(u.StorageClasses, (*workerv1.StorageClassUsage).GetStorageClass, 128, maxReportedClasses),
	}
	type ws struct {
		ID             string `json:"id"`
		CPUm           uint64 `json:"cpu_m"`
		MemoryMB       uint64 `json:"memory_mb"`
		RxBps          uint64 `json:"rx_bps"`
		TxBps          uint64 `json:"tx_bps"`
		GPUBusyPercent uint32 `json:"gpu_busy_percent"`
		GPUMemoryMB    uint64 `json:"gpu_memory_mb"`
	}
	type vol struct {
		ID           string `json:"id"`
		UsedMB       uint64 `json:"used_mb"`
		CapacityMB   uint64 `json:"capacity_mb"`
		StorageClass string `json:"storage_class"`
		Shared       bool   `json:"shared"`
	}
	type storageClass struct {
		StorageClass       string `json:"storage_class"`
		Shared             bool   `json:"shared"`
		PhysicalUsedMB     uint64 `json:"physical_used_mb"`
		PhysicalCapacityMB uint64 `json:"physical_capacity_mb"`
	}
	type node struct {
		Name                string `json:"name"`
		CPUm                uint64 `json:"cpu_m"`
		MemoryMB            uint64 `json:"memory_mb"`
		AllocatableCPUm     uint64 `json:"allocatable_cpu_m"`
		AllocatableMemoryMB uint64 `json:"allocatable_memory_mb"`
		FsUsedMB            uint64 `json:"fs_used_mb"`
		FsCapacityMB        uint64 `json:"fs_capacity_mb"`
		GPUCount            uint32 `json:"gpu_count"`
		GPUUsed             uint32 `json:"gpu_used"`
		GPUBusyPercent      uint32 `json:"gpu_busy_percent"`
		GPUMemoryUsedMB     uint64 `json:"gpu_memory_used_mb"`
		GPUMemoryTotalMB    uint64 `json:"gpu_memory_total_mb"`
	}
	workspaces := make([]ws, len(u.Workspaces))
	for i, w := range u.Workspaces {
		var busySum, memSum uint64
		for _, a := range w.Accelerators {
			busySum += uint64(min(a.GetBusyPercent(), 100))
			memSum = min(maxReading, memSum+min(a.GetMemoryMb(), maxReading))
		}
		var busyPct uint32
		if len(w.Accelerators) > 0 {
			busyPct = uint32(busySum / uint64(len(w.Accelerators)))
		}
		workspaces[i] = ws{
			w.Id, min(w.CpuM, maxReading), min(w.MemoryMb, maxReading),
			min(w.NetworkRxBytes/window, maxReading), min(w.NetworkTxBytes/window, maxReading),
			busyPct, memSum,
		}
	}
	volumes := make([]vol, len(u.Volumes))
	for i, v := range u.Volumes {
		class := v.StorageClass
		if len(class) > 128 || strings.ContainsRune(class, 0) {
			class = ""
		}
		volumes[i] = vol{v.Id, min(v.UsedMb, maxReading), min(v.CapacityMb, maxReading), class, v.Shared}
	}
	storageClasses := make([]storageClass, len(u.StorageClasses))
	for i, sc := range u.StorageClasses {
		storageClasses[i] = storageClass{sc.StorageClass, sc.Shared, min(sc.PhysicalUsedMb, maxReading), min(sc.PhysicalCapacityMb, maxReading)}
	}
	nodes := make([]node, len(u.Nodes))
	for i, n := range u.Nodes {
		nodes[i] = node{
			n.Name, min(n.CpuM, maxReading), min(n.MemoryMb, maxReading), min(n.AllocatableCpuM, maxReading), min(n.AllocatableMemoryMb, maxReading),
			min(n.FsUsedMb, maxReading), min(n.FsCapacityMb, maxReading), min(n.GpuCount, math.MaxInt32), min(n.GpuUsed, math.MaxInt32),
			min(n.GpuBusyPercent, 100), min(n.GpuMemoryUsedMb, maxReading), min(n.GpuMemoryTotalMb, maxReading),
		}
	}
	rows := func(v any) json.RawMessage {
		raw, _ := json.Marshal(v)
		return raw
	}
	alertPct := int64(0)
	if o.d != nil && o.d.Settings != nil {
		alertPct = int64(Section.Of(o.d.Settings).VolumeFull)
	}
	err := db.In(ctx, o.d.Pool, func(tx *db.Tx) error {
		q := store.New(tx)
		if err := q.LockUsage(ctx, workerID.String()); err != nil {
			return err
		}
		if err := q.RecordWorkspaces(ctx, store.RecordWorkspacesParams{WorkerID: workerID, At: at, Rows: rows(workspaces)}); err != nil {
			return err
		}
		if err := q.RecordVolumes(ctx, store.RecordVolumesParams{
			WorkerID:          &workerID,
			At:                at,
			Rows:              rows(volumes),
			AlertPercent:      alertPct,
			AlertClearPercent: max(alertPct-5, 0),
		}); err != nil {
			return err
		}
		if len(storageClasses) > 0 {
			if err := q.RecordStorageClasses(ctx, store.RecordStorageClassesParams{WorkerID: workerID, At: at, Rows: rows(storageClasses)}); err != nil {
				return err
			}
			if err := q.TrimStorageClasses(ctx, store.TrimStorageClassesParams{WorkerID: workerID, KeepRows: maxReportedClasses}); err != nil {
				return err
			}
		}
		if len(nodes) > 0 {
			if err := q.RecordNodes(ctx, store.RecordNodesParams{WorkerID: workerID, At: at, Rows: rows(nodes)}); err != nil {
				return err
			}
			if err := q.TrimNodes(ctx, store.TrimNodesParams{WorkerID: workerID, KeepRows: maxReportedNodes}); err != nil {
				return err
			}
		}
		if !u.Last {
			return nil
		}
		if err := q.ForgetWorkspaces(ctx, store.ForgetWorkspacesParams{WorkerID: workerID, At: at}); err != nil {
			return err
		}
		if err := q.ForgetNodes(ctx, store.ForgetNodesParams{WorkerID: workerID, At: at}); err != nil {
			return err
		}
		if err := q.ForgetStorageClasses(ctx, store.ForgetStorageClassesParams{WorkerID: workerID, At: at}); err != nil {
			return err
		}
		return o.alert(ctx, tx, workerID, at)
	})
	if err != nil {
		return nil, err
	}

	// Billing uses the original timestamp for deduplication. Replaying a
	// clamped timestamp would charge the same sample at different times.
	if !clockAhead {
		o.hooksMu.RLock()
		hooks := slices.Clone(o.usageHooks)
		o.hooksMu.RUnlock()
		for _, hook := range hooks {
			if err := hook(ctx, workerID, u); err != nil {
				return nil, err
			}
		}
	}

	if u.Last {
		if o.loopRunning.Load() {
			select {
			case o.wakeCh <- struct{}{}:
			default:
			}
		} else {
			rctx, cancel := context.WithTimeout(ctx, collectorTimeout)
			defer cancel()
			if err := o.Refresh(rctx); err != nil {
				return nil, err
			}
		}
	}
	return nil, nil
}

// alert tells the people of the worker's volumes that became nearly full,
// once each time.
func (o *Observability) alert(ctx context.Context, tx *db.Tx, workerID uuid.UUID, at time.Time) error {
	percent := int64(Section.Of(o.d.Settings).VolumeFull)
	if percent == 0 {
		return nil
	}
	q := store.New(tx)
	if err := q.ClearAlerted(ctx, store.ClearAlertedParams{WorkerID: workerID, BelowPercent: max(percent-5, 0)}); err != nil {
		return err
	}
	filling, err := q.Filling(ctx, store.FillingParams{WorkerID: workerID, Percent: percent})
	if err != nil {
		return err
	}
	for _, v := range filling {
		detail := map[string]any{
			"name": v.Name, "percent": fmt.Sprint(int64(100 * float64(min(v.UsedMb, maxReading)) / float64(v.CapacityMb))), "team": v.TeamID.String(),
			"used": fmt.Sprintf("%.1f GiB", float64(v.UsedMb)/1024), "size": fmt.Sprintf("%.1f GiB", float64(v.CapacityMb)/1024),
		}
		if v.CreatedBy != nil {
			detail["creator"] = v.CreatedBy.String()
		}
		if err := o.d.Events.Publish(ctx, tx, events.Event{
			ID: fmt.Sprintf("%s:%s:%d", volumeFull, v.VolumeID, at.Unix()), Type: volumeFull, Target: v.VolumeID, Detail: detail,
		}); err != nil {
			return err
		}
		if err := q.SetAlerted(ctx, v.VolumeID); err != nil {
			return err
		}
	}
	return nil
}

var notices = []notice.Kind{
	{Name: volumeFull, Email: true, On: volumeFull, Tell: toVolumePeople, Texts: map[string]notice.Text{
		"en": {Subject: "The volume {name} is {percent}% full", Body: "The volume {name} holds {used} of its {size}. Make room, or grow it, before it is full: writing to a full volume fails."},
		"zh": {Subject: "存储卷 {name} 已用 {percent}%", Body: "存储卷 {name} 已使用 {used}，容量为 {size}。请在写满之前清理空间或扩容：写满后写入会失败。"},
		"fr": {Subject: "Le volume {name} est plein à {percent} %", Body: "Le volume {name} contient {used} sur {size}. Faites de la place ou agrandissez-le avant qu'il soit plein : écrire sur un volume plein échoue."},
	}},
}

// toVolumePeople tells a volume's creator, or the owners of its team once
// the creator is gone.
func toVolumePeople(ctx context.Context, q db.DBTX, e events.Event) (*notice.Notice, error) {
	params := map[string]string{}
	for _, key := range []string{"name", "percent", "used", "size"} {
		params[key], _ = e.Detail[key].(string)
	}
	link := "/volumes/" + e.Target + "/edit"
	if creator, err := uuid.Parse(fmt.Sprint(e.Detail["creator"])); err == nil {
		return &notice.Notice{To: []uuid.UUID{creator}, Link: link, Params: params}, nil
	}
	teamID, err := uuid.Parse(fmt.Sprint(e.Detail["team"]))
	if err != nil {
		return nil, err
	}
	owners, err := team.Owners(ctx, q, teamID)
	return &notice.Notice{To: owners, Link: link, Params: params}, err
}
