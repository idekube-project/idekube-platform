// Package observability keeps what workers' agents say their workspaces,
// the volumes these mount and their nodes use: the latest of it, shown to
// administrators and to the people of each workspace, and exposed as
// metrics for Prometheus to keep the history of. It tells people whose
// volume is nearly full.
package observability

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"slices"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"golang.org/x/sync/singleflight"
	"google.golang.org/protobuf/proto"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/events"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/notice"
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

// A workspace's traffic is charged at the rate its worker said for as long
// as a sample could be this late: the agents tell every minute.
const trafficFresh = 5 * time.Minute

var Section = settings.New(Name, "Observability", func() Settings { return Settings{VolumeFull: 90} })

type Observability struct {
	d    *module.Deps
	prom *promHistory
	api  atomic.Pointer[api.API]
}

func (o *Observability) readPool() *pgxpool.Pool {
	if a := o.api.Load(); a != nil {
		return a.ReadPool()
	}
	return o.d.Pool
}

func New(d *module.Deps, workers *worker.Workers) *module.Module {
	o := &Observability{d: d, prom: newPromHistory()}
	worker.Serve(workers, o.usage)
	d.Metrics.MustRegister(newCollector(
		func(ctx context.Context) ([]store.FreshRow, error) {
			return store.New(o.readPool()).Fresh(ctx, fresh.Seconds())
		},
		func() bool {
			return Section.Of(o.d.Settings).WorkspaceMetrics
		},
	))
	return &module.Module{
		Name:       Name,
		Migrations: module.Migrations(migrations),
		Settings:   []settings.Entry{Section},
		Events:     []string{volumeFull},
		Notices:    notices,
		Routes:     o.routes,
		Billable:   o.traffic,
	}
}

// traffic is what a team's running workspaces send and receive, as their
// workers measured it last: charged as a rate, like what they hold. A
// sample too old to be told of any longer counts no more.
func (o *Observability) traffic(ctx context.Context, tx *db.Tx, teamID uuid.UUID, _ *uuid.UUID) (map[string]int64, error) {
	bps, err := store.New(tx).TeamTraffic(ctx, store.TeamTrafficParams{TeamID: teamID, Within: trafficFresh.Seconds()})
	if err != nil || bps == 0 {
		return nil, err
	}
	return map[string]int64{team.Traffic: bps}, nil
}

// usage keeps what an agent says its worker uses. A sample comes in pages;
// the last one says what no longer runs.
func (o *Observability) usage(ctx context.Context, workerID uuid.UUID, u *workerv1.Usage) (proto.Message, error) {
	at := time.Unix(u.At, 0)
	window := max(float64(u.WindowS), 1)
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
		ID         string `json:"id"`
		UsedMB     uint64 `json:"used_mb"`
		CapacityMB uint64 `json:"capacity_mb"`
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
			busySum += uint64(a.BusyPercent)
			memSum += a.MemoryMb
		}
		var busyPct uint32
		if len(w.Accelerators) > 0 {
			busyPct = uint32(busySum / uint64(len(w.Accelerators)))
		}
		workspaces[i] = ws{
			w.Id, w.CpuM, w.MemoryMb,
			uint64(float64(w.NetworkRxBytes) / window), uint64(float64(w.NetworkTxBytes) / window),
			busyPct, memSum,
		}
	}
	volumes := make([]vol, len(u.Volumes))
	for i, v := range u.Volumes {
		volumes[i] = vol{v.Id, v.UsedMb, v.CapacityMb}
	}
	nodes := make([]node, len(u.Nodes))
	for i, n := range u.Nodes {
		nodes[i] = node{
			n.Name, n.CpuM, n.MemoryMb, n.AllocatableCpuM, n.AllocatableMemoryMb,
			n.FsUsedMb, n.FsCapacityMb, n.GpuCount, n.GpuUsed, n.GpuBusyPercent, n.GpuMemoryUsedMb, n.GpuMemoryTotalMb,
		}
	}
	rows := func(v any) json.RawMessage {
		raw, _ := json.Marshal(v)
		return raw
	}
	return nil, db.In(ctx, o.d.Pool, func(tx *db.Tx) error {
		q := store.New(tx)
		if err := q.RecordWorkspaces(ctx, store.RecordWorkspacesParams{WorkerID: workerID, At: at, Rows: rows(workspaces)}); err != nil {
			return err
		}
		if err := q.RecordVolumes(ctx, store.RecordVolumesParams{WorkerID: &workerID, At: at, Rows: rows(volumes)}); err != nil {
			return err
		}
		if err := q.RecordNodes(ctx, store.RecordNodesParams{WorkerID: workerID, At: at, Rows: rows(nodes)}); err != nil {
			return err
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
		return o.alert(ctx, tx, workerID, at)
	})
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
			"name": v.Name, "percent": fmt.Sprint(v.UsedMb * 100 / v.CapacityMb), "team": v.TeamID.String(),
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

const (
	collectorFreshTTL = 15 * time.Second
	collectorStaleTTL = 2 * time.Minute
	collectorTimeout  = 5 * time.Second
)

type freshSnapshot struct {
	rows []store.FreshRow
	at   time.Time
}

// collector exposes what was measured lately as metrics, cached briefly so
// frequent or concurrent scrapes do not hammer PostgreSQL: every replica
// tells the same, so aggregate with max.
type collector struct {
	fetch    func(context.Context) ([]store.FreshRow, error)
	detailed func() bool
	now      func() time.Time
	group    singleflight.Group
	snapshot atomic.Pointer[freshSnapshot]
}

func newCollector(fetch func(context.Context) ([]store.FreshRow, error), detailed func() bool) *collector {
	if detailed == nil {
		detailed = func() bool { return false }
	}
	return &collector{fetch: fetch, detailed: detailed, now: time.Now}
}

var (
	teamLabels      = []string{"worker", "team"}
	workspaceLabels = []string{"worker", "workspace", "team"}
	nodeLabels      = []string{"worker", "node"}
	descs           = map[string][]*prometheus.Desc{
		"team_workspace": {
			prometheus.NewDesc("idekube_team_workspaces", "Running workspaces measured for a team on a worker.", teamLabels, nil),
			prometheus.NewDesc("idekube_team_cpu_cores", "Total CPU used by a team's workspaces on a worker.", teamLabels, nil),
			prometheus.NewDesc("idekube_team_memory_bytes", "Total memory used by a team's workspaces on a worker.", teamLabels, nil),
			prometheus.NewDesc("idekube_team_network_receive_bytes_per_second", "Total network receive rate of a team's workspaces on a worker.", teamLabels, nil),
			prometheus.NewDesc("idekube_team_network_transmit_bytes_per_second", "Total network transmit rate of a team's workspaces on a worker.", teamLabels, nil),
		},
		"team_gpu": {
			prometheus.NewDesc("idekube_team_gpu_memory_bytes", "Total GPU memory used by a team's workspaces on a worker.", teamLabels, nil),
		},
		"team_volume": {
			prometheus.NewDesc("idekube_team_volume_used_bytes", "Total bytes used by a team's measured volumes on a worker.", teamLabels, nil),
			prometheus.NewDesc("idekube_team_volume_capacity_bytes", "Total capacity of a team's measured volumes on a worker.", teamLabels, nil),
		},
		"workspace": {
			prometheus.NewDesc("idekube_workspace_cpu_cores", "CPU a workspace uses.", workspaceLabels, nil),
			prometheus.NewDesc("idekube_workspace_memory_bytes", "Memory a workspace uses that it cannot give back.", workspaceLabels, nil),
			prometheus.NewDesc("idekube_workspace_network_receive_bytes_per_second", "What a workspace received, per second over the last minute.", workspaceLabels, nil),
			prometheus.NewDesc("idekube_workspace_network_transmit_bytes_per_second", "What a workspace sent, per second over the last minute.", workspaceLabels, nil),
		},
		"workspace_gpu": {
			prometheus.NewDesc("idekube_workspace_gpu_busy_percent", "Average GPU utilization of a workspace, in percent.", workspaceLabels, nil),
			prometheus.NewDesc("idekube_workspace_gpu_memory_bytes", "GPU memory used by a workspace.", workspaceLabels, nil),
		},
		"volume": {
			prometheus.NewDesc("idekube_volume_used_bytes", "What a volume holds, as last measured while mounted.", []string{"worker", "volume", "team"}, nil),
			prometheus.NewDesc("idekube_volume_capacity_bytes", "What a volume may hold.", []string{"worker", "volume", "team"}, nil),
		},
		"node": {
			prometheus.NewDesc("idekube_node_cpu_cores", "CPU a node of a worker uses.", nodeLabels, nil),
			prometheus.NewDesc("idekube_node_memory_bytes", "Memory a node of a worker uses.", nodeLabels, nil),
			prometheus.NewDesc("idekube_node_allocatable_cpu_cores", "CPU a node of a worker can give to pods.", nodeLabels, nil),
			prometheus.NewDesc("idekube_node_allocatable_memory_bytes", "Memory a node of a worker can give to pods.", nodeLabels, nil),
		},
		"node_fs": {
			prometheus.NewDesc("idekube_node_fs_used_bytes", "Root filesystem bytes used on a node.", nodeLabels, nil),
			prometheus.NewDesc("idekube_node_fs_capacity_bytes", "Root filesystem capacity in bytes on a node.", nodeLabels, nil),
		},
		"node_gpu": {
			prometheus.NewDesc("idekube_node_gpu_count", "Total allocatable GPUs on a node.", nodeLabels, nil),
			prometheus.NewDesc("idekube_node_gpu_used", "GPUs currently allocated or active on a node.", nodeLabels, nil),
			prometheus.NewDesc("idekube_node_gpu_busy_percent", "Average GPU utilization on a node, in percent.", nodeLabels, nil),
			prometheus.NewDesc("idekube_node_gpu_memory_used_bytes", "GPU memory used on a node.", nodeLabels, nil),
			prometheus.NewDesc("idekube_node_gpu_memory_total_bytes", "Total GPU memory on a node.", nodeLabels, nil),
		},
	}
)

func (c *collector) Describe(ch chan<- *prometheus.Desc) {
	for _, list := range descs {
		for _, d := range list {
			ch <- d
		}
	}
}

func (c *collector) rows() ([]store.FreshRow, bool) {
	if snap := c.snapshot.Load(); snap != nil && c.now().Sub(snap.at) < collectorFreshTTL {
		return snap.rows, true
	}
	v, err, _ := c.group.Do("fresh", func() (any, error) {
		if snap := c.snapshot.Load(); snap != nil && c.now().Sub(snap.at) < collectorFreshTTL {
			return snap.rows, nil
		}
		ctx, cancel := context.WithTimeout(context.Background(), collectorTimeout)
		defer cancel()
		rows, err := c.fetch(ctx)
		if err != nil {
			return nil, err
		}
		cloned := slices.Clone(rows)
		c.snapshot.Store(&freshSnapshot{rows: cloned, at: c.now()})
		return cloned, nil
	})
	if err != nil {
		if snap := c.snapshot.Load(); snap != nil && c.now().Sub(snap.at) <= collectorStaleTTL {
			slog.Warn("reading usage for the metrics failed, serving stale snapshot", "error", err, "age", c.now().Sub(snap.at))
			return snap.rows, true
		}
		slog.Warn("reading usage for the metrics failed", "error", err)
		return nil, false
	}
	return v.([]store.FreshRow), true
}

func (c *collector) Collect(ch chan<- prometheus.Metric) {
	rows, ok := c.rows()
	if !ok {
		return
	}
	const mb = 1 << 20
	emitDetail := c.detailed()
	type teamKey struct{ worker, team string }
	type teamWS struct {
		count, cpuM, memMB, rxBps, txBps, gpuMemMB int64
	}
	type teamVol struct {
		usedMB, capMB int64
	}
	wsTotals := map[teamKey]teamWS{}
	volTotals := map[teamKey]teamVol{}

	for _, r := range rows {
		switch r.Kind {
		case "workspace":
			tk := teamKey{r.Worker, r.Team}
			agg := wsTotals[tk]
			agg.count++
			agg.cpuM += r.A
			agg.memMB += r.B
			agg.rxBps += r.C
			agg.txBps += r.D
			agg.gpuMemMB += r.F
			wsTotals[tk] = agg
			if emitDetail {
				labels := []string{r.Worker, r.ID, r.Team}
				values := []float64{float64(r.A) / 1000, float64(r.B) * mb, float64(r.C), float64(r.D)}
				for i, desc := range descs["workspace"] {
					ch <- prometheus.MustNewConstMetric(desc, prometheus.GaugeValue, values[i], labels...)
				}
				if r.E > 0 || r.F > 0 {
					gpuVals := []float64{float64(r.E), float64(r.F) * mb}
					for i, desc := range descs["workspace_gpu"] {
						ch <- prometheus.MustNewConstMetric(desc, prometheus.GaugeValue, gpuVals[i], labels...)
					}
				}
			}
		case "volume":
			tk := teamKey{r.Worker, r.Team}
			agg := volTotals[tk]
			agg.usedMB += r.A
			agg.capMB += r.B
			volTotals[tk] = agg
			if emitDetail {
				labels := []string{r.Worker, r.ID, r.Team}
				values := []float64{float64(r.A) * mb, float64(r.B) * mb}
				for i, desc := range descs["volume"] {
					ch <- prometheus.MustNewConstMetric(desc, prometheus.GaugeValue, values[i], labels...)
				}
			}
		case "node":
			nl := []string{r.Worker, r.ID}
			values := []float64{float64(r.A) / 1000, float64(r.B) * mb, float64(r.C) / 1000, float64(r.D) * mb}
			for i, desc := range descs["node"] {
				ch <- prometheus.MustNewConstMetric(desc, prometheus.GaugeValue, values[i], nl...)
			}
			if r.F > 0 {
				fsVals := []float64{float64(r.E) * mb, float64(r.F) * mb}
				for i, desc := range descs["node_fs"] {
					ch <- prometheus.MustNewConstMetric(desc, prometheus.GaugeValue, fsVals[i], nl...)
				}
			}
			if r.G > 0 || r.I > 0 || r.K > 0 {
				gpuVals := []float64{float64(r.G), float64(r.H), float64(r.I), float64(r.J) * mb, float64(r.K) * mb}
				for i, desc := range descs["node_gpu"] {
					ch <- prometheus.MustNewConstMetric(desc, prometheus.GaugeValue, gpuVals[i], nl...)
				}
			}
		}
	}
	for tk, agg := range wsTotals {
		tl := []string{tk.worker, tk.team}
		values := []float64{float64(agg.count), float64(agg.cpuM) / 1000, float64(agg.memMB) * mb, float64(agg.rxBps), float64(agg.txBps)}
		for i, desc := range descs["team_workspace"] {
			ch <- prometheus.MustNewConstMetric(desc, prometheus.GaugeValue, values[i], tl...)
		}
		if agg.gpuMemMB > 0 {
			ch <- prometheus.MustNewConstMetric(descs["team_gpu"][0], prometheus.GaugeValue, float64(agg.gpuMemMB)*mb, tl...)
		}
	}
	for tk, agg := range volTotals {
		tl := []string{tk.worker, tk.team}
		values := []float64{float64(agg.usedMB) * mb, float64(agg.capMB) * mb}
		for i, desc := range descs["team_volume"] {
			ch <- prometheus.MustNewConstMetric(desc, prometheus.GaugeValue, values[i], tl...)
		}
	}
}
