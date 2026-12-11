// Package worker owns the workers: the clusters workspaces run in, each with
// agents that dial the control plane. It enrolls them, holds the links to
// their agents, gives each its settings and places new workspaces on them.
package worker

import (
	"bytes"
	"cmp"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"golang.org/x/sync/singleflight"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/events"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	"github.com/idekube-project/idekube-platform/backend/core/logging"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/ops"
	"github.com/idekube-project/idekube-platform/backend/core/platform"
	"github.com/idekube-project/idekube-platform/backend/core/security"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
	"github.com/idekube-project/idekube-platform/backend/core/text"
	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/modules/worker/store"
	"github.com/idekube-project/idekube-platform/backend/worker"
	"github.com/idekube-project/idekube-platform/backend/worker/link"
)

//go:embed migrations/*.sql
var migrations embed.FS

const (
	Read   = "worker:read"
	Manage = "worker:manage"
	// Local is the worker installed with the control plane.
	Local = "local"
	// Marks a worker token, so that it is told from other tokens at a glance.
	TokenPrefix = "idkw_"
)

// Defaults are the settings of every worker, before its own overrides.
var Defaults = settings.New("worker", "Worker defaults", worker.DefaultConfig)

type Workers struct {
	d *module.Deps
	// The drivers of the workers whose agents are connected to this replica.
	Registry *worker.Registry
	ctx      context.Context
	stop     context.CancelFunc
	mu       sync.Mutex
	sessions map[*session]struct{}
	running  sync.WaitGroup
	observe  link.Observer
	agents   *prometheus.GaugeVec
	refused  *prometheus.CounterVec
	log      *slog.Logger
	// The kinds of resources workers hold, as the modules owning their rows
	// answer for them.
	resources []Resource
	// What modules answer agents, by the body they are asked with, and what
	// they tell them.
	handlers map[protoreflect.FullName]handler
	tellers  []teller
	// What agents ask of this replica at once, split into a high-priority
	// lane for gateway Authorize calls, a dedicated lane for latency-sensitive
	// Sidecar config pushes, and a bounded lane for Usage/Activity/MeterReport/
	// Blob/TransferTarget background traffic.
	authAsking    chan struct{}
	sidecarAsking chan struct{}
	bgAsking      chan struct{}
	askInFlight   *prometheus.GaugeVec
	askRejected   *prometheus.CounterVec
	// Optional overrides for session.tellCh debounce windows (used by tests).
	tellQuiet time.Duration
	tellMax   time.Duration
	// Cached worker_state row to avoid querying it on every agent heartbeat.
	stateMu    sync.Mutex
	stateCache store.StateRow
	stateAt    time.Time
	// Short-TTL placement load cache (uses a dedicated read replica when
	// configured, or reuses q inside active transactions to prevent pool
	// starvation deadlocks; kept fresh on this replica via commit deltas).
	api       atomic.Pointer[api.API]
	loadMu    sync.Mutex
	loadSnap  map[string]map[uuid.UUID]Load
	loadAt    time.Time
	loadGen   uint64
	loadOne   map[loadOneKey]cachedLoadOne
	loadGroup singleflight.Group
	// In-memory worker CA and per-workspace sidecar certificate cache to avoid
	// repeated DB loads, key opens, and ECDSA signing on every reconcile tick.
	pkiMu        sync.Mutex
	caCache      map[uuid.UUID]cachedCA
	sidecarCache map[sidecarCacheKey]cachedSidecarCert
	// Listeners notified after a worker is deleted so modules can evict
	// per-worker in-memory caches.
	onDelete []func(uuid.UUID)
}

type loadOneKey struct {
	kind string
	id   uuid.UUID
}

type cachedLoadOne struct {
	load Load
	at   time.Time
}

const (
	stateTTL         = 10 * time.Second
	minAuthAskers    = 64
	minSidecarAskers = 48
	placementLoadTTL = 5 * time.Second
)

func New(d *module.Deps) *Workers {
	ctx, stop := context.WithCancel(context.Background())
	agents := prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "idekube_worker_agents", Help: "Agents of each worker linked to this replica",
	}, []string{"worker"})
	refused := prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "idekube_worker_agents_refused_total", Help: "Agents refused: with an unknown token, or at hello",
	}, []string{"reason"})
	askInFlight := prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "idekube_worker_ask_in_flight", Help: "Agent requests currently served by this replica, by lane",
	}, []string{"lane"})
	askRejected := prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "idekube_worker_ask_rejected_total", Help: "Agent requests rejected busy due to ask lane saturation, by lane",
	}, []string{"lane"})
	d.Metrics.MustRegister(agents, refused, askInFlight, askRejected)
	w := &Workers{
		d: d, Registry: worker.NewRegistry(), ctx: ctx, stop: stop, sessions: map[*session]struct{}{},
		handlers: map[protoreflect.FullName]handler{},
		observe:  link.Instrument(d.Metrics), agents: agents, refused: refused,
		askInFlight: askInFlight, askRejected: askRejected, log: logging.For("worker"),
		authAsking:    make(chan struct{}, authAskers(d)),
		sidecarAsking: make(chan struct{}, sidecarAskers(d)),
		bgAsking:      make(chan struct{}, bgAskers(d)),
	}
	if d.Bus != nil {
		d.Bus.Subscribe(topic, w.recheck)
		d.Bus.Subscribe(RevisionsTopic, w.nudgeRevisions)
	}
	if d.Settings != nil {
		d.Settings.OnReload(w.settingsReloaded)
	}
	return w
}

func (w *Workers) settingsReloaded(_ context.Context, changed []string) {
	if slices.Contains(changed, Defaults.Name()) || slices.Contains(changed, platform.Section.Name()) {
		w.nudgeSessions()
	}
}

// OnDelete registers a callback invoked after a worker is removed; called at
// assembly only.
func (w *Workers) OnDelete(fn func(uuid.UUID)) {
	w.onDelete = append(w.onDelete, fn)
}

func (w *Workers) fireDeleted(id uuid.UUID) {
	w.invalidateLoadCache(id)
	for _, fn := range w.onDelete {
		fn(id)
	}
}

// ExpectedSidecarImages returns each worker's effective sidecar image as
// parallel slices for SQL filtering.
func (w *Workers) ExpectedSidecarImages(ctx context.Context, q db.DBTX) ([]uuid.UUID, []string, error) {
	rows, err := store.New(q).ListWorkers(ctx)
	if err != nil {
		return nil, nil, err
	}
	ids := make([]uuid.UUID, 0, len(rows))
	images := make([]string, 0, len(rows))
	for _, row := range rows {
		cfg, err := w.Effective(row.Worker.Overrides)
		if err != nil {
			return nil, nil, err
		}
		ids = append(ids, row.Worker.ID)
		images = append(images, SidecarImage(cfg.Sidecar.Image, row.Worker.AgentVersion))
	}
	return ids, images, nil
}

func (w *Workers) state(ctx context.Context) (store.StateRow, error) {
	w.stateMu.Lock()
	if !w.stateAt.IsZero() && time.Since(w.stateAt) < stateTTL {
		row := w.stateCache
		w.stateMu.Unlock()
		return row, nil
	}
	w.stateMu.Unlock()
	return w.freshState(ctx)
}

func (w *Workers) freshState(ctx context.Context) (store.StateRow, error) {
	row, err := store.New(w.d.Pool).State(ctx)
	if err != nil {
		return store.StateRow{}, err
	}
	w.stateMu.Lock()
	w.stateCache, w.stateAt = row, time.Now()
	w.stateMu.Unlock()
	return row, nil
}

func (w *Workers) invalidateState() {
	w.stateMu.Lock()
	w.stateAt = time.Time{}
	w.stateMu.Unlock()
}

// authAskers sizes the high-priority Authorize lane decoupled from DB pool
// contention so gateway auth checks are never starved by usage or activity
// bursts (cached principals and read-replica routing handle the bulk in-memory).
func authAskers(d *module.Deps) int32 {
	if d == nil || d.Pool == nil {
		return 1
	}
	return max(d.Pool.Config().MaxConns*2, minAuthAskers)
}

// sidecarAskers sizes the dedicated Sidecar config lane so concurrent agent
// pushers (>= 48) are never starved by slower background Usage/Activity bursts.
func sidecarAskers(d *module.Deps) int32 {
	if d == nil || d.Pool == nil {
		return minSidecarAskers
	}
	return max(d.Pool.Config().MaxConns*2, minSidecarAskers)
}

// bgAskers is how many non-auth, non-sidecar requests of agents a replica
// serves at once: half its database connections, leaving the rest to the API.
func bgAskers(d *module.Deps) int32 {
	if d == nil || d.Pool == nil {
		return 1
	}
	return max(d.Pool.Config().MaxConns/2, 1)
}

func (w *Workers) askLane(msg proto.Message) (chan struct{}, string) {
	switch msg.(type) {
	case *workerv1.Authorize:
		return w.authAsking, "auth"
	case *workerv1.Sidecar:
		if w.sidecarAsking != nil {
			return w.sidecarAsking, "sidecar"
		}
	}
	return w.bgAsking, "bg"
}

// Effective is a worker's settings: the defaults with its overrides.
func (w *Workers) Effective(overrides json.RawMessage) (worker.Config, error) {
	doc := settings.Doc{}
	if len(overrides) > 0 {
		if err := json.Unmarshal(overrides, &doc); err != nil {
			return worker.Config{}, err
		}
	}
	return Defaults.Overlay(w.d.Settings, doc)
}

// Grows says whether a worker's cluster lets a claim of storageClass grow,
// as its inventory has it: one it says nothing of may.
func (w *Workers) Grows(ctx context.Context, q db.DBTX, id uuid.UUID, storageClass string) (bool, error) {
	row, err := store.New(q).GetWorker(ctx, id)
	if err != nil {
		return false, err
	}
	inv, err := InventoryOf(row.Inventory)
	return !slices.Contains(inv.FixedClasses, storageClass), err
}

// Config is the effective settings of one worker.
func (w *Workers) Config(ctx context.Context, q db.DBTX, id uuid.UUID) (worker.Config, error) {
	row, err := store.New(q).GetWorker(ctx, id)
	if err != nil {
		return worker.Config{}, err
	}
	return w.Effective(row.Overrides)
}

// Configs are the effective settings of every active worker: what the
// platform as a whole offers.
func (w *Workers) Configs(ctx context.Context, q db.DBTX) ([]worker.Config, error) {
	rows, err := store.New(q).Candidates(ctx)
	if err != nil {
		return nil, err
	}
	configs := make([]worker.Config, 0, len(rows))
	for _, row := range rows {
		cfg, err := w.Effective(row.Worker.Overrides)
		if err != nil {
			return nil, err
		}
		configs = append(configs, cfg)
	}
	return configs, nil
}

// Offered is what the active workers offer between them, as one Config:
// every accelerator class, runtime, network and volume class at least one of
// them offers, the first worker's definition of a class winning.
func (w *Workers) Offered(ctx context.Context, q db.DBTX) (worker.Config, error) {
	configs, err := w.Configs(ctx, q)
	union := worker.Config{
		Accelerators: []worker.AcceleratorClass{}, Runtimes: []string{}, Networks: []string{},
		VolumeClasses: []worker.VolumeClass{},
	}
	for _, cfg := range configs {
		for _, class := range cfg.Accelerators {
			if !hasAccelerator(union, class.Name) {
				union.Accelerators = append(union.Accelerators, class)
			}
		}
		for _, class := range cfg.VolumeClasses {
			if !hasVolumeClass(union, class.Name) {
				union.VolumeClasses = append(union.VolumeClasses, class)
			}
		}
		for _, runtime := range cfg.Runtimes {
			if !slices.Contains(union.Runtimes, runtime) {
				union.Runtimes = append(union.Runtimes, runtime)
			}
		}
		for _, network := range cfg.Networks {
			if !slices.Contains(union.Networks, network) {
				union.Networks = append(union.Networks, network)
			}
		}
	}
	return union, err
}

// Need is what a workspace or volume asks of the worker it is placed on.
type Need struct {
	CPUm         int64
	MemoryMB     int64
	StorageMB    int64
	Accelerator  string
	Devices      int64
	Accelerators map[string]int64
	Runtime      string
	Networks     []string
	// Empty takes the worker's default class.
	VolumeClass string
	// Of volumes it mounts that are on no worker yet: they go where it does.
	VolumeClasses []string
	// A volume rather than a workspace: balanced by count, not by CPU.
	Volume bool
	// How many such workspaces start now, all or none, e.g. the nodes of a
	// cluster: the worker must have room for all of them besides what runs.
	// None only has to fit on a node, as what is not started yet.
	Count int64
	// What they hold already among what runs, as one that runs and changes.
	Held Load
	// What an agent of the worker must do for it.
	Features []worker.Feature
}

// features are what the agents connected to each worker do. A worker with
// none connected is not in it, and is not held to what it would do.
func (w *Workers) features(ctx context.Context, q db.DBTX) (map[uuid.UUID][]string, error) {
	rows, err := store.New(q).AgentFeatures(ctx)
	features := make(map[uuid.UUID][]string, len(rows))
	for _, row := range rows {
		features[row.WorkerID] = row.Features
	}
	return features, err
}

// requiredFeatures returns the features need asks for, adding
// AcceleratorSlices whenever any requested device class uses slice settings.
func (n Need) requiredFeatures(cfg worker.Config) []worker.Feature {
	devs := n.devices()
	if len(devs) == 0 || !cfg.NeedsSliceFeature(slices.Collect(maps.Keys(devs))) {
		return n.Features
	}
	if slices.Contains(n.Features, worker.AcceleratorSlices) {
		return n.Features
	}
	out := make([]worker.Feature, len(n.Features)+1)
	copy(out, n.Features)
	out[len(n.Features)] = worker.AcceleratorSlices
	return out
}

// lacksFor is the first feature need asks for on a worker with cfg that its
// connected agents, if any, do not have.
func (n Need) lacksFor(cfg worker.Config, features map[uuid.UUID][]string, id uuid.UUID) string {
	have, connected := features[id]
	for _, f := range n.requiredFeatures(cfg) {
		if connected && !slices.Contains(have, f.String()) {
			return f.String()
		}
	}
	return ""
}

// An inventory older than this is not held against what asks for room: the
// worker's agents report a changed one at once, and the same every few
// minutes, so that one this old is of a worker that is not heard from.
const staleInventory = 30 * time.Minute

// room says what a worker lacks for need's workspaces, as its inventory has
// it, or "" if nothing: a node large enough for what one requests and the
// accelerators of its class at all, and room for all of them besides what
// its workspaces meant to run request. Requests are limits divided by the
// worker's overcommit, so that limits may add up to more than the cluster
// has. A worker that reported nothing of late is not held to it. What the
// worker's other pods hold is not known: the cluster's scheduler has the
// last word, and what does not get its room in time is stopped.
func (n Need) devices() map[string]int64 {
	if len(n.Accelerators) > 0 {
		out := make(map[string]int64, len(n.Accelerators))
		for class, count := range n.Accelerators {
			if count > 0 {
				out[class] = count
			}
		}
		return out
	}
	if n.Devices > 0 {
		return map[string]int64{n.Accelerator: n.Devices}
	}
	return nil
}

func (n Need) room(cfg worker.Config, inv Inventory, running Load) string {
	b := effectiveCapacity(cfg, inv, true)
	if n.StorageMB > 0 && b.storage.Known {
		usedStorage := max(int64(0), running.StorageMB-n.Held.StorageMB)
		if n.StorageMB > b.storage.Limit-usedStorage {
			return fmt.Sprintf("room for %d MiB of storage", n.StorageMB)
		}
	}
	if n.Volume {
		return ""
	}
	if !b.cpu.Known && !b.memory.Known && !b.hasAnyAccBound(n.devices()) {
		return ""
	}
	cpu, memory := cfg.Requests(n.CPUm, n.MemoryMB)
	running.CPUm, running.MemoryMB = running.CPUm-n.Held.CPUm, running.MemoryMB-n.Held.MemoryMB
	busyCPU, busyMemory := requested(cfg, running)
	if (b.cpu.Known && cpu > b.cpu.Largest) || (b.memory.Known && memory > b.memory.Largest) {
		return fmt.Sprintf("a node of %d mCPU and %d MiB", cpu, memory)
	}
	devs := n.devices()
	for _, class := range slices.Sorted(maps.Keys(devs)) {
		if !b.classKnown(class) {
			continue
		}
		if want := devs[class]; want > b.classCap(class) {
			return fmt.Sprintf("%d accelerators of class %q", want, class)
		}
	}
	if len(devs) > 0 && b.hasAnyAccBound(devs) && !b.extendedRoomOK(cfg, Load{}, Load{}, devs, 1) {
		return "enough accelerator capacity"
	}
	if n.Count == 0 {
		return ""
	}
	short := (b.cpu.Known && cpu*n.Count > b.cpu.Limit-busyCPU) || (b.memory.Known && memory*n.Count > b.memory.Limit-busyMemory)
	if !short && len(devs) > 0 && b.hasAnyAccBound(devs) {
		short = !b.extendedRoomOK(cfg, running, n.Held, devs, n.Count)
	}
	if short {
		if n.Count == 1 {
			return fmt.Sprintf("room for a workspace of %d mCPU and %d MiB", n.CPUm, n.MemoryMB)
		}
		return fmt.Sprintf("room for %d workspaces of %d mCPU and %d MiB at once", n.Count, n.CPUm, n.MemoryMB)
	}
	return ""
}

// requested is what a load asks of the scheduler.
func requested(cfg worker.Config, load Load) (cpu, memory int64) {
	if load.CPUm == 0 && load.MemoryMB == 0 {
		return 0, 0
	}
	return cfg.Requests(load.CPUm, load.MemoryMB)
}

func (n Need) unmet(cfg worker.Config) string {
	if !cfg.Offers(n.Runtime) {
		return fmt.Sprintf("runtime %q", n.Runtime)
	}
	if devs := n.devices(); len(devs) > 0 {
		if _, problem := cfg.ResolveAccelerators(n.Runtime, slices.Sorted(maps.Keys(devs))); problem != "" {
			return problem
		}
	}
	if n.VolumeClass != "" && !hasVolumeClass(cfg, n.VolumeClass) {
		return fmt.Sprintf("volume class %q", n.VolumeClass)
	}
	for _, class := range n.VolumeClasses {
		if !hasVolumeClass(cfg, class) {
			return fmt.Sprintf("volume class %q", class)
		}
	}
	for _, network := range n.Networks {
		if !slices.Contains(cfg.Networks, network) {
			return fmt.Sprintf("network %q", network)
		}
	}
	return ""
}

func hasAccelerator(cfg worker.Config, name string) bool {
	_, ok := cfg.Accelerator(name)
	return ok
}

func hasVolumeClass(cfg worker.Config, name string) bool {
	_, ok := cfg.VolumeClass(name)
	return ok
}

// shortfall says what a worker lacks for what is meant to run on it,
// combining its cluster's reported inventory with any configured logical
// capacity limits.
func shortfall(cfg worker.Config, inv Inventory, running Load) string {
	b := effectiveCapacity(cfg, inv, false)
	if !b.cpu.Known && !b.memory.Known && !b.storage.Known && len(b.accCaps) == 0 && !b.invTrusted {
		return ""
	}
	var lacks []string
	cpu, memory := requested(cfg, running)
	if b.cpu.Known && cpu > b.cpu.Limit {
		lacks = append(lacks, fmt.Sprintf("%d mCPU requested of %d", cpu, b.cpu.Limit))
	}
	if b.memory.Known && memory > b.memory.Limit {
		lacks = append(lacks, fmt.Sprintf("%d MiB requested of %d", memory, b.memory.Limit))
	}
	if b.storage.Known && running.StorageMB > b.storage.Limit {
		lacks = append(lacks, fmt.Sprintf("%d MiB storage allocated of %d", running.StorageMB, b.storage.Limit))
	}
	for _, class := range slices.Sorted(maps.Keys(running.Devices)) {
		if !b.classKnown(class) {
			continue
		}
		if n, capN := running.Devices[class], b.classCap(class); n > capN {
			lacks = append(lacks, fmt.Sprintf("%d accelerators of class %q of %d", n, class, capN))
		}
	}
	if b.invTrusted && (len(inv.ExtendedResources) > 0 || len(inv.ResourcePools) > 0) {
		usedGlobal, usedPool := extendedUsage(cfg, running.Devices)
		reportedGlobal := map[string]bool{}
		for _, res := range slices.Sorted(maps.Keys(usedGlobal)) {
			capG, ok := inv.ExtendedResources[res]
			if !ok {
				continue
			}
			if usedGlobal[res] > capG {
				reportedGlobal[res] = true
				lacks = append(lacks, fmt.Sprintf("%d of %d extended resource %q", usedGlobal[res], capG, res))
			}
		}
		for _, pk := range slices.Sorted(maps.Keys(usedPool)) {
			poolCap, ok := inv.ResourcePools[pk]
			if !ok {
				continue
			}
			for _, res := range slices.Sorted(maps.Keys(usedPool[pk])) {
				capP, ok := poolCap[res]
				if !ok || usedPool[pk][res] <= capP {
					continue
				}
				if reportedGlobal[res] && usedPool[pk][res] == usedGlobal[res] && capP == inv.ExtendedResources[res] {
					continue
				}
				lacks = append(lacks, fmt.Sprintf("%d of %d extended resource %q in pool", usedPool[pk][res], capP, res))
			}
		}
	}
	return text.Clip(strings.Join(lacks, "; "), 256)
}

// assessTx recomputes and persists a worker's shortfall within tx, publishing
// worker.short when shortfall changes to a non-empty value.
func (w *Workers) assessTx(ctx context.Context, tx *db.Tx, id uuid.UUID, cfg worker.Config, inv Inventory) error {
	running, err := w.loadOf(ctx, tx, worker.Workspace, id)
	if err != nil {
		return err
	}
	volumes, err := w.loadOf(ctx, tx, worker.Volume, id)
	if err != nil {
		return err
	}
	running.StorageMB = volumes.StorageMB
	lacks := shortfall(cfg, inv, running)
	changed, err := store.New(tx).SetShortfall(ctx, store.SetShortfallParams{ID: id, Shortfall: lacks})
	if err != nil || len(changed) == 0 || lacks == "" {
		return err
	}
	stamp := inv.ReportedAt.UnixNano()
	if inv.ReportedAt.IsZero() {
		stamp = time.Now().UnixNano()
	}
	return w.d.Events.Publish(ctx, tx, events.Event{
		ID: fmt.Sprintf("worker.short:%s:%d", id, stamp), Type: "worker.short", Target: id.String(),
		Detail: map[string]any{"name": changed[0], "lacks": lacks},
	})
}

// assess records what a worker lacks for what is meant to run on it, and
// publishes it when that changes to something.
func (w *Workers) assess(ctx context.Context, id uuid.UUID) error {
	return db.In(ctx, w.d.Pool, func(tx *db.Tx) error {
		row, err := store.New(tx).GetWorker(ctx, id)
		if err != nil {
			return err
		}
		cfg, err := w.Effective(row.Overrides)
		if err != nil {
			return err
		}
		inv, err := InventoryOf(row.Inventory)
		if err != nil {
			return err
		}
		return w.assessTx(ctx, tx, id, cfg, inv)
	})
}

// Pick checks that a worker chosen for something new is active and offers
// what it needs.
func (w *Workers) Pick(ctx context.Context, q db.DBTX, id uuid.UUID, need Need) (worker.Config, error) {
	row, err := store.New(q).GetWorker(ctx, id)
	if db.IsNotFound(err) {
		return worker.Config{}, apierr.NotFound("not_found", "worker not found")
	}
	if err != nil {
		return worker.Config{}, err
	}
	if !ClassifyWorker(row.State, row.MaintenanceReason).CanPlace() {
		return worker.Config{}, apierr.Conflict("worker_cordoned", "the worker takes nothing new")
	}
	return w.Offers(ctx, q, id, need)
}

// Offers checks that a given worker can take need; it is what pins a
// workspace to the worker its volumes are on. Workspaces that go at once
// must also have room there.
func (w *Workers) Offers(ctx context.Context, q db.DBTX, id uuid.UUID, need Need) (worker.Config, error) {
	row, err := store.New(q).GetWorker(ctx, id)
	if err != nil {
		return worker.Config{}, err
	}
	if err := ClassifyWorker(row.State, row.MaintenanceReason).CheckOffer(); err != nil {
		return worker.Config{}, err
	}
	cfg, err := w.Effective(row.Overrides)
	if err != nil {
		return cfg, err
	}
	cfg.Sidecar.Image = SidecarImage(cfg.Sidecar.Image, row.AgentVersion)
	if unmet := need.unmet(cfg); unmet != "" {
		if unmet == worker.AcceleratorConflict {
			return cfg, apierr.New(http.StatusUnprocessableEntity, "worker_unoffered", "%s", unmet)
		}
		return cfg, apierr.New(http.StatusUnprocessableEntity, "worker_unoffered", "%s is not available in this environment", unmet)
	}
	required := need.requiredFeatures(cfg)
	if len(required) > 0 {
		agentFeatures, err := store.New(q).WorkerAgentFeatures(ctx, id)
		if err != nil {
			return cfg, err
		}
		if agentFeatures.Connected {
			for _, f := range required {
				if !slices.Contains(agentFeatures.Features, f.String()) {
					return cfg, apierr.New(http.StatusUnprocessableEntity, "worker_outdated",
						"this compute environment needs an update to support the requested feature")
				}
			}
		}
	}
	inv, err := InventoryOf(row.Inventory)
	if err != nil {
		return cfg, err
	}
	if cfg.Capacity.HasLimits() {
		if tx, ok := q.(*db.Tx); ok && tx != nil {
			if err := store.New(tx).LockWorkerCapacity(ctx, id.String()); err != nil {
				return cfg, err
			}
		}
		var used Load
		if !need.Volume {
			running, err := w.loadOf(ctx, q, worker.Workspace, id)
			if err != nil {
				return cfg, err
			}
			used = running
		}
		if need.StorageMB > 0 {
			vols, err := w.loadOf(ctx, q, worker.Volume, id)
			if err != nil {
				return cfg, err
			}
			used.StorageMB = vols.StorageMB
		}
		if lacks := need.room(cfg, inv, used); lacks != "" {
			return cfg, apierr.Conflict("worker_full", "the worker has no %s now", lacks)
		}
		w.notePlaced(q, id, need)
		return cfg, nil
	}
	if need.Volume {
		w.notePlaced(q, id, need)
		return cfg, nil
	}
	running, cached, err := w.placementLoadOf(ctx, q, worker.Workspace, id)
	if err != nil {
		return cfg, err
	}
	if lacks := need.room(cfg, inv, running); lacks != "" {
		if cached {
			running, err = w.refreshLoadOf(ctx, q, worker.Workspace, id)
			if err != nil {
				return cfg, err
			}
			lacks = need.room(cfg, inv, running)
		}
		if lacks != "" {
			return cfg, apierr.Conflict("worker_full", "the worker has no %s now", lacks)
		}
	}
	w.notePlaced(q, id, need)
	return cfg, nil
}

type candidate struct {
	id     uuid.UUID
	name   string
	cfg    worker.Config
	inv    Inventory
	online bool
	score  float64
}

// Place picks the worker a new workspace or volume goes to: among active
// workers that offer what it needs and have devices to spare, an online one
// before one that is not, then the least loaded relative to its weight.
// For workers with configured logical capacity limits, admission is verified
// against primary database state under a transaction-scoped capacity lock so
// concurrent requests across replicas cannot exceed the logical cap.
func (w *Workers) Place(ctx context.Context, q db.DBTX, need Need) (uuid.UUID, worker.Config, error) {
	rows, err := store.New(q).Candidates(ctx)
	if err != nil {
		return uuid.Nil, worker.Config{}, err
	}
	loads, cached, err := w.placementLoads(ctx, q)
	if err != nil {
		return uuid.Nil, worker.Config{}, err
	}
	features, err := w.features(ctx, q)
	if err != nil {
		return uuid.Nil, worker.Config{}, err
	}
	candidates, unmet, err := w.rankCandidates(rows, loads, features, need)
	if err != nil {
		return uuid.Nil, worker.Config{}, err
	}
	if len(candidates) == 0 && cached {
		// Re-check live once before rejecting so freed capacity is never hidden
		// by the short placement cache.
		loads, err = w.refreshLoads(ctx, q)
		if err != nil {
			return uuid.Nil, worker.Config{}, err
		}
		candidates, unmet, err = w.rankCandidates(rows, loads, features, need)
		if err != nil {
			return uuid.Nil, worker.Config{}, err
		}
	}
	slices.SortFunc(candidates, func(a, b candidate) int {
		if a.online != b.online {
			if a.online {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(a.score, b.score), strings.Compare(a.name, b.name))
	})
	var maxLocked uuid.UUID
	for _, c := range candidates {
		if !c.cfg.Capacity.HasLimits() {
			w.notePlaced(q, c.id, need)
			return c.id, c.cfg, nil
		}
		if tx, ok := q.(*db.Tx); ok && tx != nil {
			if bytes.Compare(c.id[:], maxLocked[:]) > 0 {
				if err := store.New(tx).LockWorkerCapacity(ctx, c.id.String()); err != nil {
					return uuid.Nil, worker.Config{}, err
				}
				maxLocked = c.id
			} else {
				acquired, err := store.New(tx).TryLockWorkerCapacity(ctx, c.id.String())
				if err != nil {
					return uuid.Nil, worker.Config{}, err
				}
				if !acquired {
					continue
				}
			}
		}
		var used Load
		if !need.Volume {
			running, err := w.loadOf(ctx, q, worker.Workspace, c.id)
			if err != nil {
				return uuid.Nil, worker.Config{}, err
			}
			used = running
		}
		if need.StorageMB > 0 {
			vols, err := w.loadOf(ctx, q, worker.Volume, c.id)
			if err != nil {
				return uuid.Nil, worker.Config{}, err
			}
			used.StorageMB = vols.StorageMB
		}
		if lacks := need.room(c.cfg, c.inv, used); lacks != "" {
			unmet = cmp.Or(unmet, lacks)
			continue
		}
		if short := acceleratorShortfall(c.cfg, c.inv, used, need); short != "" {
			unmet = cmp.Or(unmet, short)
			continue
		}
		w.notePlaced(q, c.id, need)
		return c.id, c.cfg, nil
	}
	if unmet == "" {
		return uuid.Nil, worker.Config{}, apierr.Conflict("no_worker", "no compute environment is available for new workspaces")
	}
	if unmet == worker.AcceleratorConflict {
		return uuid.Nil, worker.Config{}, apierr.New(http.StatusUnprocessableEntity, "worker_unoffered", "%s", unmet)
	}
	return uuid.Nil, worker.Config{}, apierr.New(http.StatusUnprocessableEntity, "worker_unoffered",
		"no available environment offers %s", unmet)
}

func acceleratorShortfall(cfg worker.Config, inv Inventory, running Load, need Need) string {
	devs := need.devices()
	if len(devs) == 0 {
		return ""
	}
	b := effectiveCapacity(cfg, inv, true)
	if !b.hasAnyAccBound(devs) {
		return ""
	}
	for _, class := range slices.Sorted(maps.Keys(devs)) {
		if !b.classKnown(class) {
			continue
		}
		want := devs[class]
		if free := b.availableForClass(cfg, running, class); free < want {
			return fmt.Sprintf("%d free devices of class %q", want, class)
		}
	}
	if !b.extendedRoomOK(cfg, running, Load{}, devs, max(need.Count, 1)) {
		return "enough free accelerator capacity"
	}
	return ""
}

func (w *Workers) rankCandidates(rows []store.CandidatesRow, loads map[string]map[uuid.UUID]Load,
	features map[uuid.UUID][]string, need Need,
) ([]candidate, string, error) {
	var candidates []candidate
	unmet := ""
	for _, row := range rows {
		cfg, err := w.Effective(row.Worker.Overrides)
		if err != nil {
			return nil, "", err
		}
		if why := need.unmet(cfg); why != "" {
			unmet = cmp.Or(unmet, why)
			continue
		}
		if lacks := need.lacksFor(cfg, features, row.Worker.ID); lacks != "" {
			unmet = cmp.Or(unmet, "the required capability")
			continue
		}
		inv, err := InventoryOf(row.Worker.Inventory)
		if err != nil {
			return nil, "", err
		}
		running := loads[worker.Workspace][row.Worker.ID]
		volumes := loads[worker.Volume][row.Worker.ID]
		used := running
		used.StorageMB = volumes.StorageMB
		if lacks := need.room(cfg, inv, used); lacks != "" {
			unmet = cmp.Or(unmet, lacks)
			continue
		}
		if short := acceleratorShortfall(cfg, inv, running, need); short != "" {
			unmet = cmp.Or(unmet, short)
			continue
		}
		b := effectiveCapacity(cfg, inv, true)
		weight := float64(row.Worker.Weight)
		score := float64(volumes.Count) / weight
		if need.Volume {
			if b.storage.Known {
				score = float64(volumes.StorageMB) / (float64(max(b.storage.Limit, 1)) * weight)
			}
		} else if b.cpu.Known {
			score = float64(running.CPUm) / (float64(max(b.cpu.Limit, 1)) * weight)
		} else {
			score = float64(running.CPUm) / weight
		}
		cfg.Sidecar.Image = SidecarImage(cfg.Sidecar.Image, row.Worker.AgentVersion)
		candidates = append(candidates, candidate{
			id: row.Worker.ID, name: row.Worker.Name, cfg: cfg, inv: inv, online: row.Online, score: score,
		})
	}
	return candidates, unmet, nil
}

func cloneLoad(l Load) Load {
	if l.Devices != nil {
		l.Devices = maps.Clone(l.Devices)
	}
	return l
}

func cloneLoadsMap(m map[string]map[uuid.UUID]Load) map[string]map[uuid.UUID]Load {
	out := make(map[string]map[uuid.UUID]Load, len(m))
	for kind, byWorker := range m {
		copied := make(map[uuid.UUID]Load, len(byWorker))
		for id, l := range byWorker {
			copied[id] = cloneLoad(l)
		}
		out[kind] = copied
	}
	return out
}

// loadSrc returns the DBTX to query on placement load cache miss and whether
// it is a goroutine-safe pool detached from q's transaction. Never acquires a
// second connection from w.d.Pool while q already holds an active transaction
// on it (which would self-deadlock when active_txs >= pool_max_conns).
func (w *Workers) loadSrc(q db.DBTX) (db.DBTX, bool) {
	if a := w.api.Load(); a != nil {
		if rp := a.ReadPool(); rp != nil && (w.d == nil || rp != w.d.Pool) {
			return rp, true
		}
	}
	if tx, ok := q.(*db.Tx); ok {
		if tx != nil && tx.Active() {
			return tx, false
		}
		if w.d != nil && w.d.Pool != nil {
			return w.d.Pool, true
		}
		return q, false
	}
	if pool, ok := q.(*pgxpool.Pool); ok && pool != nil {
		return pool, true
	}
	if q != nil {
		return q, false
	}
	if w.d != nil && w.d.Pool != nil {
		return w.d.Pool, true
	}
	return q, false
}

func (w *Workers) placementLoads(ctx context.Context, q db.DBTX) (map[string]map[uuid.UUID]Load, bool, error) {
	w.loadMu.Lock()
	if !w.loadAt.IsZero() && time.Since(w.loadAt) < placementLoadTTL {
		out := cloneLoadsMap(w.loadSnap)
		w.loadMu.Unlock()
		return out, true, nil
	}
	w.loadMu.Unlock()

	src, detached := w.loadSrc(q)
	run := func() (any, error) {
		w.loadMu.Lock()
		if !w.loadAt.IsZero() && time.Since(w.loadAt) < placementLoadTTL {
			out := cloneLoadsMap(w.loadSnap)
			w.loadMu.Unlock()
			return out, nil
		}
		gen := w.loadGen
		w.loadMu.Unlock()

		fetchCtx := ctx
		var cancel context.CancelFunc
		if detached {
			fetchCtx, cancel = context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			defer cancel()
		}
		fetched, err := w.loads(fetchCtx, src)
		if err != nil {
			return nil, err
		}
		now := time.Now()
		w.loadMu.Lock()
		if w.loadGen == gen {
			w.loadSnap = fetched
			w.loadAt = now
			w.loadOne = nil
		}
		w.loadMu.Unlock()
		return cloneLoadsMap(fetched), nil
	}

	var (
		val any
		err error
	)
	if detached {
		ch := w.loadGroup.DoChan("all", run)
		select {
		case <-ctx.Done():
			return nil, false, ctx.Err()
		case res := <-ch:
			val, err = res.Val, res.Err
		}
	} else {
		// Synchronous Do keeps non-goroutine-safe DBTX (active *db.Tx) on the
		// caller's goroutine so fn always completes before defer tx.Rollback.
		val, err, _ = w.loadGroup.Do("all", run)
	}
	if err != nil {
		if ctx.Err() == nil && (errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)) {
			fetched, ferr := w.loads(ctx, src)
			if ferr != nil {
				return nil, false, ferr
			}
			return fetched, false, nil
		}
		return nil, false, err
	}
	return cloneLoadsMap(val.(map[string]map[uuid.UUID]Load)), false, nil
}

func (w *Workers) placementLoadOf(ctx context.Context, q db.DBTX, kind string, id uuid.UUID) (Load, bool, error) {
	key := loadOneKey{kind: kind, id: id}
	w.loadMu.Lock()
	if !w.loadAt.IsZero() && time.Since(w.loadAt) < placementLoadTTL {
		out := cloneLoad(w.loadSnap[kind][id])
		w.loadMu.Unlock()
		return out, true, nil
	}
	if e, ok := w.loadOne[key]; ok && time.Since(e.at) < placementLoadTTL {
		out := cloneLoad(e.load)
		w.loadMu.Unlock()
		return out, true, nil
	}
	w.loadMu.Unlock()

	src, detached := w.loadSrc(q)
	run := func() (any, error) {
		w.loadMu.Lock()
		if !w.loadAt.IsZero() && time.Since(w.loadAt) < placementLoadTTL {
			out := cloneLoad(w.loadSnap[kind][id])
			w.loadMu.Unlock()
			return out, nil
		}
		if e, ok := w.loadOne[key]; ok && time.Since(e.at) < placementLoadTTL {
			out := cloneLoad(e.load)
			w.loadMu.Unlock()
			return out, nil
		}
		gen := w.loadGen
		w.loadMu.Unlock()

		fetchCtx := ctx
		var cancel context.CancelFunc
		if detached {
			fetchCtx, cancel = context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			defer cancel()
		}
		fetched, err := w.loadOf(fetchCtx, src, kind, id)
		if err != nil {
			return Load{}, err
		}
		now := time.Now()
		w.loadMu.Lock()
		if w.loadGen == gen {
			if w.loadOne == nil {
				w.loadOne = map[loadOneKey]cachedLoadOne{}
			}
			w.loadOne[key] = cachedLoadOne{load: cloneLoad(fetched), at: now}
		}
		w.loadMu.Unlock()
		return cloneLoad(fetched), nil
	}

	var (
		val any
		err error
	)
	if detached {
		ch := w.loadGroup.DoChan(kind+":"+id.String(), run)
		select {
		case <-ctx.Done():
			return Load{}, false, ctx.Err()
		case res := <-ch:
			val, err = res.Val, res.Err
		}
	} else {
		// Synchronous Do keeps non-goroutine-safe DBTX (active *db.Tx) on the
		// caller's goroutine so fn always completes before defer tx.Rollback.
		val, err, _ = w.loadGroup.Do(kind+":"+id.String(), run)
	}
	if err != nil {
		if ctx.Err() == nil && (errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)) {
			fetched, ferr := w.loadOf(ctx, src, kind, id)
			if ferr != nil {
				return Load{}, false, ferr
			}
			return fetched, false, nil
		}
		return Load{}, false, err
	}
	return cloneLoad(val.(Load)), false, nil
}

func (w *Workers) refreshLoads(ctx context.Context, q db.DBTX) (map[string]map[uuid.UUID]Load, error) {
	fetched, err := w.loads(ctx, q)
	if err != nil {
		return nil, err
	}
	w.loadMu.Lock()
	if tx, ok := q.(*db.Tx); ok && tx.Active() {
		w.loadAt = time.Time{}
		w.loadOne = nil
	} else {
		w.loadSnap = cloneLoadsMap(fetched)
		w.loadAt = time.Now()
		w.loadOne = nil
	}
	w.loadMu.Unlock()
	return fetched, nil
}

func (w *Workers) refreshLoadOf(ctx context.Context, q db.DBTX, kind string, id uuid.UUID) (Load, error) {
	fetched, err := w.loadOf(ctx, q, kind, id)
	if err != nil {
		return Load{}, err
	}
	key := loadOneKey{kind: kind, id: id}
	w.loadMu.Lock()
	if tx, ok := q.(*db.Tx); ok && tx.Active() {
		delete(w.loadOne, key)
		w.loadAt = time.Time{}
	} else {
		if w.loadOne == nil {
			w.loadOne = map[loadOneKey]cachedLoadOne{}
		}
		w.loadOne[key] = cachedLoadOne{load: cloneLoad(fetched), at: time.Now()}
		if !w.loadAt.IsZero() && w.loadSnap[kind] != nil {
			w.loadSnap[kind][id] = cloneLoad(fetched)
		}
	}
	w.loadMu.Unlock()
	return fetched, nil
}

func (w *Workers) invalidateLoadCache(id uuid.UUID) {
	w.loadMu.Lock()
	defer w.loadMu.Unlock()
	w.loadGen++
	if id == uuid.Nil {
		w.loadAt = time.Time{}
		w.loadSnap = nil
		w.loadOne = nil
		return
	}
	w.loadAt = time.Time{}
	for _, byWorker := range w.loadSnap {
		delete(byWorker, id)
	}
	for k := range w.loadOne {
		if k.id == id {
			delete(w.loadOne, k)
		}
	}
}

func (w *Workers) notePlaced(q db.DBTX, id uuid.UUID, need Need) {
	apply := func() {
		if !need.Volume && need.Count > 1 {
			// Multi-node/gang creates call Place/Offers/Fits/Start multiple times
			// in one transaction; invalidate on commit so the next read refreshes
			// exact cluster load without double-counting.
			w.invalidateLoadCache(id)
			return
		}
		w.applyPlacedDelta(id, need)
	}
	if tx, ok := q.(*db.Tx); ok && tx != nil {
		tx.OnCommit(func(context.Context) { apply() })
		return
	}
	apply()
}

func (w *Workers) applyPlacedDelta(id uuid.UUID, need Need) {
	if !need.Volume && need.Count <= 0 {
		return
	}
	kind := worker.Workspace
	if need.Volume {
		kind = worker.Volume
	}
	update := func(l *Load) {
		if need.Volume {
			if need.Held.StorageMB == 0 {
				l.Count++
			}
			l.StorageMB = max(int64(0), l.StorageMB+need.StorageMB-need.Held.StorageMB)
			return
		}
		if need.Held.CPUm == 0 && need.Held.MemoryMB == 0 && len(need.Held.Devices) == 0 {
			l.Count++
			l.Running++
		}
		l.CPUm = max(int64(0), l.CPUm+need.CPUm-need.Held.CPUm)
		l.MemoryMB = max(int64(0), l.MemoryMB+need.MemoryMB-need.Held.MemoryMB)
		devs := need.devices()
		if len(devs) > 0 || len(need.Held.Devices) > 0 {
			if l.Devices == nil {
				l.Devices = map[string]int64{}
			}
			for cls, n := range need.Held.Devices {
				l.Devices[cls] = max(int64(0), l.Devices[cls]-n)
			}
			for cls, n := range devs {
				l.Devices[cls] += n
			}
		}
	}

	w.loadMu.Lock()
	defer w.loadMu.Unlock()
	w.loadGen++
	if !w.loadAt.IsZero() && time.Since(w.loadAt) < placementLoadTTL {
		if w.loadSnap[kind] == nil {
			w.loadSnap[kind] = map[uuid.UUID]Load{}
		}
		cur := cloneLoad(w.loadSnap[kind][id])
		update(&cur)
		w.loadSnap[kind][id] = cur
	}
	key := loadOneKey{kind: kind, id: id}
	if e, ok := w.loadOne[key]; ok && time.Since(e.at) < placementLoadTTL {
		cur := cloneLoad(e.load)
		update(&cur)
		e.load = cur
		w.loadOne[key] = e
	}
}

// setup gives the local worker the token its agent was installed with.
func (w *Workers) setup(ctx context.Context) error {
	token := w.d.Config.BootstrapWorkerToken
	if token == "" {
		return nil
	}
	return db.In(ctx, w.d.Pool, func(tx *db.Tx) error {
		q := store.New(tx)
		local, err := q.GetWorkerByName(ctx, Local)
		if db.IsNotFound(err) {
			local, err = q.CreateWorker(ctx, store.CreateWorkerParams{
				Name: Local, Title: "Local", InstallConfig: json.RawMessage("{}"),
			})
		}
		if err != nil {
			return err
		}
		return q.SetWorkerToken(ctx, store.SetWorkerTokenParams{
			ID: local.ID, TokenDigest: security.Digest(token), TokenPrefix: prefix(token),
		})
	})
}

func prefix(token string) string {
	return token[:min(len(token), 12)]
}

// bootstrapped tells the worker whose token the deployment sets: rotating
// it here would be undone at the next start.
func (w *Workers) bootstrapped(row store.Worker) bool {
	return row.Name == Local && w.d.Config.BootstrapWorkerToken != ""
}

func (w *Workers) Module() *module.Module {
	return &module.Module{
		Name:       "worker",
		Migrations: module.Migrations(migrations),
		Actions:    []string{"worker.create", "worker.update", "worker.delete", "worker.rotate_token", "worker.rotate_ca", "worker.resume", "worker.drain"},
		Jobs: []jobs.Kind{
			// The installation's epoch grows while its database does, so
			// that an agent tells a database gone back from its own; see
			// the agent's maintenance.
			{Name: "worker.advance_epoch", Every: time.Minute, Priority: jobs.PriorityHigh, Run: w.advanceEpoch},
			{Name: "worker.trim_logs", Every: 10 * time.Minute, Priority: jobs.PriorityLow, Run: w.trimLogs},
			{Name: "worker.mark_offline", Every: time.Minute, Run: w.markOffline},
			{Name: "worker.prune_agents", Every: time.Hour, Priority: jobs.PriorityLow, Run: func(ctx context.Context, job *jobs.Job) error {
				pruned, err := store.New(w.d.Pool).PruneAllAgents(ctx)
				job.Result = map[string]int64{"pruned": pruned}
				return err
			}},
			{Name: drainJob, MaxAttempts: drainMaxAttempts, Run: w.runDrain},
		},
		Events:   []string{"worker.offline", "worker.short"},
		Notices:  notices,
		Routes:   w.routes,
		Settings: []settings.Entry{Defaults},
		Public:   module.Tells(w.public),
		Permissions: []authz.Permission{
			{Name: Read, Description: "See the workers, their state and capacity."},
			{Name: Manage, Description: "Enroll, configure, cordon and remove workers."},
		},
		Grants: map[string][]string{"admin": {Read, Manage}, "operator": {Read}, "monitor": {Read}},
		Setup:  w.setup,
		Stop:   w.close,
		Reseal: w.reseal,
		HealthChecks: []ops.DependencyCheck{
			{Name: "workers", Check: w.HealthCheck},
		},
	}
}

// HealthCheck verifies that at least one active worker is online when active
// workers are registered (or succeeds when none are enrolled yet).
func (w *Workers) HealthCheck(ctx context.Context) error {
	if w.d == nil || w.d.Pool == nil {
		return nil
	}
	rows, err := store.New(w.d.Pool).Candidates(ctx)
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		return nil
	}
	for _, r := range rows {
		if r.Online {
			return nil
		}
	}
	return fmt.Errorf("0 of %d active workers online", len(rows))
}

func (w *Workers) trimLogs(ctx context.Context, _ *jobs.Job) error {
	q := store.New(w.d.Pool)
	if err := q.TrimOldLogs(ctx); err != nil {
		return err
	}
	cutoffs, err := q.TrimAgentLogCutoffs(ctx)
	if err != nil {
		return err
	}
	for _, c := range cutoffs {
		if err := q.TrimAgentLogsBefore(ctx, store.TrimAgentLogsBeforeParams(c)); err != nil {
			return err
		}
	}
	return nil
}

const restoreFenceReason = "the database was restored from a backup; verify cluster state before resuming"

// RotateRestoreFence rotates the installation's persistent restore fence and
// places workers into maintenance so every agent that observed pre-restore
// state (including pre-upgrade agents without restore_id support) holds its
// cluster as it is until an administrator explicitly resumes it.
func RotateRestoreFence(ctx context.Context, q db.DBTX) (uuid.UUID, error) {
	st := store.New(q)
	id, err := st.RotateRestoreFence(ctx)
	if err != nil {
		return uuid.Nil, err
	}
	if err := st.FenceWorkersForRestore(ctx, restoreFenceReason); err != nil {
		return uuid.Nil, err
	}
	return id, nil
}

func (w *Workers) advanceEpoch(ctx context.Context, _ *jobs.Job) error {
	_, err := store.New(w.d.Pool).AdvanceEpoch(ctx)
	if err == nil {
		w.invalidateState()
	}
	return err
}

// Public is what the workers offer, as the forms show it.
type Public struct {
	VolumeClasses []VolumeClass `json:"volume_classes" doc:"The first is the default."`
}

type VolumeClass struct {
	Name       string `json:"name"`
	Title      string `json:"title"`
	Expandable bool   `json:"expandable"`
	Shared     bool   `json:"shared"`
}

func (w *Workers) public(ctx context.Context, q db.DBTX) (Public, error) {
	offered, err := w.Offered(ctx, q)
	out := Public{VolumeClasses: []VolumeClass{}}
	for _, c := range offered.VolumeClasses {
		out.VolumeClasses = append(out.VolumeClasses, VolumeClass{Name: c.Name, Title: cmp.Or(c.Title, c.Name), Expandable: c.Expandable, Shared: c.Shared})
	}
	return out, err
}
