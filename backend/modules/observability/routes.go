package observability

import (
	"cmp"
	"container/list"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"golang.org/x/sync/singleflight"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/modules/observability/store"
	"github.com/idekube-project/idekube-platform/backend/modules/team"
	"github.com/idekube-project/idekube-platform/backend/modules/worker"
	"github.com/idekube-project/idekube-platform/backend/modules/workspace"
)

type NodeUsageOut struct {
	Worker              string    `json:"worker"`
	WorkerTitle         string    `json:"worker_title"`
	Name                string    `json:"name"`
	CPUm                int64     `json:"cpu_m"`
	MemoryMB            int64     `json:"memory_mb"`
	AllocatableCPUm     int64     `json:"allocatable_cpu_m"`
	AllocatableMemoryMB int64     `json:"allocatable_memory_mb"`
	FsUsedMB            int64     `json:"fs_used_mb"`
	FsCapacityMB        int64     `json:"fs_capacity_mb"`
	GPUCount            int32     `json:"gpu_count"`
	GPUUsed             int32     `json:"gpu_used"`
	GPUBusyPercent      int32     `json:"gpu_busy_percent"`
	GPUMemoryUsedMB     int64     `json:"gpu_memory_used_mb"`
	GPUMemoryTotalMB    int64     `json:"gpu_memory_total_mb"`
	At                  time.Time `json:"at"`
}

type WorkspaceUsageOut struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	TeamID   string `json:"team_id"`
	TeamName string `json:"team_name"`
	Worker   string `json:"worker"`
	CPUm     int64  `json:"cpu_m"`
	MemoryMB int64  `json:"memory_mb"`
	// What it may use at most.
	LimitCPUm      int64     `json:"limit_cpu_m"`
	LimitMemoryMB  int64     `json:"limit_memory_mb"`
	RxBps          int64     `json:"rx_bps" doc:"Bytes received per second over the last minute."`
	TxBps          int64     `json:"tx_bps" doc:"Bytes sent per second over the last minute."`
	GPUBusyPercent int32     `json:"gpu_busy_percent"`
	GPUMemoryMB    int64     `json:"gpu_memory_mb"`
	At             time.Time `json:"at"`
}

type VolumeUsageOut struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	TeamID     string    `json:"team_id"`
	TeamName   string    `json:"team_name"`
	Worker     string    `json:"worker"`
	UsedMB     int64     `json:"used_mb"`
	CapacityMB int64     `json:"capacity_mb"`
	At         time.Time `json:"at" doc:"When it was last measured, while mounted."`
}

// WorkspaceUsed is what one workspace uses now; empty when it does not run or its
// worker does not tell.
type WorkspaceUsed struct {
	Measured       bool      `json:"measured" doc:"Whether its worker said lately what it uses."`
	CPUm           int64     `json:"cpu_m"`
	MemoryMB       int64     `json:"memory_mb"`
	RxBps          int64     `json:"rx_bps"`
	TxBps          int64     `json:"tx_bps"`
	GPUBusyPercent int32     `json:"gpu_busy_percent"`
	GPUMemoryMB    int64     `json:"gpu_memory_mb"`
	At             time.Time `json:"at"`
}

// UsagePoint is one value of a series at a time, in seconds since the epoch.
type UsagePoint struct {
	At    int64   `json:"at"`
	Value float64 `json:"value"`
}

type UsageSeries struct {
	Worker string       `json:"worker"`
	Node   string       `json:"node,omitempty"`
	Points []UsagePoint `json:"points"`
}

// The series administrators may ask Prometheus for, by name: they choose
// what is plotted, never the query. Low-cardinality worker and deduplicated
// storage aggregates are tried first, falling back to legacy team and
// per-workspace/volume series across upgrades.
var queries = map[string]string{
	"cpu":    `sum by (worker) (max by (worker, node) (idekube_node_cpu_cores))`,
	"memory": `sum by (worker) (max by (worker, node) (idekube_node_memory_bytes))`,
	"workspaces": `max by (worker) (idekube_worker_workspaces)` +
		` or sum by (worker) (max by (worker, team) (idekube_team_workspaces))` +
		` or count by (worker) (max by (worker, workspace) (idekube_workspace_cpu_cores))`,
	"network": `(max by (worker) (idekube_worker_network_receive_bytes_per_second) + max by (worker) (idekube_worker_network_transmit_bytes_per_second))` +
		` or sum by (worker) (max by (worker, team) (idekube_team_network_receive_bytes_per_second) + max by (worker, team) (idekube_team_network_transmit_bytes_per_second))` +
		` or sum by (worker) (max by (worker, workspace) (idekube_workspace_network_receive_bytes_per_second)` +
		` + max by (worker, workspace) (idekube_workspace_network_transmit_bytes_per_second))`,
	"storage": `sum by (worker) (max by (worker, storage_class) (idekube_storage_bytes{kind="physical_used"}))` +
		` or sum by (worker) (max by (worker, node) (idekube_node_fs_used_bytes))` +
		` or sum by (worker) (max by (worker, team) (idekube_team_volume_used_bytes))` +
		` or sum by (worker) (max by (worker, volume) (idekube_volume_used_bytes))`,
	"gpu": `avg by (worker) (max by (worker, node) (idekube_node_gpu_busy_percent))` +
		` or avg by (worker) (max by (worker, gpu, Hostname) (DCGM_FI_DEV_GPU_UTIL))`,
}

const (
	maxWorkerLabelLen = 63
	maxNodeLabelLen   = 253
)

// safeLabel matches Kubernetes node and worker names to prevent PromQL injection.
var safeLabel = regexp.MustCompile(`^[a-zA-Z0-9._-]+$`)

func historyQuery(of, workerName, nodeName string) (string, error) {
	if workerName != "" && (len(workerName) > maxWorkerLabelLen || !safeLabel.MatchString(workerName)) {
		return "", apierr.Invalid("worker: invalid label value")
	}
	if nodeName != "" && (len(nodeName) > maxNodeLabelLen || !safeLabel.MatchString(nodeName)) {
		return "", apierr.Invalid("node: invalid label value")
	}
	if nodeName == "" && workerName == "" {
		return queries[of], nil
	}
	var matchers []string
	if workerName != "" {
		matchers = append(matchers, fmt.Sprintf(`worker=%q`, workerName))
	}
	if nodeName != "" {
		matchers = append(matchers, fmt.Sprintf(`node=%q`, nodeName))
	}
	sel := "{" + strings.Join(matchers, ",") + "}"
	if nodeName != "" {
		switch of {
		case "cpu":
			return fmt.Sprintf(`max by (worker, node) (idekube_node_cpu_cores%s)`, sel), nil
		case "memory":
			return fmt.Sprintf(`max by (worker, node) (idekube_node_memory_bytes%s)`, sel), nil
		case "storage":
			return fmt.Sprintf(`max by (worker, node) (idekube_node_fs_used_bytes%s)`, sel), nil
		case "gpu":
			dcgmSel := fmt.Sprintf(`Hostname=%q`, nodeName)
			if workerName != "" {
				dcgmSel = fmt.Sprintf(`worker=%q,%s`, workerName, dcgmSel)
			}
			return fmt.Sprintf(`max by (worker, node) (idekube_node_gpu_busy_percent%s) or avg by (worker, Hostname) (DCGM_FI_DEV_GPU_UTIL{%s})`, sel, dcgmSel), nil
		default:
			return "", apierr.Invalid("of: %q is not available per node", of)
		}
	}
	switch of {
	case "cpu":
		return fmt.Sprintf(`sum by (worker) (max by (worker, node) (idekube_node_cpu_cores%s))`, sel), nil
	case "memory":
		return fmt.Sprintf(`sum by (worker) (max by (worker, node) (idekube_node_memory_bytes%s))`, sel), nil
	case "workspaces":
		return fmt.Sprintf(`max by (worker) (idekube_worker_workspaces%s) or sum by (worker) (max by (worker, team) (idekube_team_workspaces%s)) or count by (worker) (max by (worker, workspace) (idekube_workspace_cpu_cores%s))`, sel, sel, sel), nil
	case "network":
		return fmt.Sprintf(`(max by (worker) (idekube_worker_network_receive_bytes_per_second%s) + max by (worker) (idekube_worker_network_transmit_bytes_per_second%s)) or sum by (worker) (max by (worker, team) (idekube_team_network_receive_bytes_per_second%s) + max by (worker, team) (idekube_team_network_transmit_bytes_per_second%s)) or sum by (worker) (max by (worker, workspace) (idekube_workspace_network_receive_bytes_per_second%s) + max by (worker, workspace) (idekube_workspace_network_transmit_bytes_per_second%s))`, sel, sel, sel, sel, sel, sel), nil
	case "storage":
		storageSel := fmt.Sprintf(`{worker=%q,kind="physical_used"}`, workerName)
		return fmt.Sprintf(`sum by (worker) (max by (worker, storage_class) (idekube_storage_bytes%s)) or sum by (worker) (max by (worker, node) (idekube_node_fs_used_bytes%s)) or sum by (worker) (max by (worker, team) (idekube_team_volume_used_bytes%s)) or sum by (worker) (max by (worker, volume) (idekube_volume_used_bytes%s))`, storageSel, sel, sel, sel), nil
	case "gpu":
		return fmt.Sprintf(`avg by (worker) (max by (worker, node) (idekube_node_gpu_busy_percent%s)) or avg by (worker) (max by (worker, gpu, Hostname) (DCGM_FI_DEV_GPU_UTIL%s))`, sel, sel), nil
	}
	return queries[of], nil
}

var spans = map[string]time.Duration{"1h": time.Hour, "6h": 6 * time.Hour, "24h": 24 * time.Hour, "7d": 7 * 24 * time.Hour}

const (
	promHTTPTimeout  = 8 * time.Second
	promFreshTTL     = 30 * time.Second
	promStaleTTL     = 15 * time.Minute
	promMaxEntries   = 256
	breakerThreshold = 3
	breakerCooldown  = 30 * time.Second
)

var errCircuitOpen = errors.New("prometheus circuit breaker is open")

func newPrometheusClient() *http.Client {
	return &http.Client{
		Timeout: promHTTPTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
		Transport: &http.Transport{
			Proxy: http.ProxyFromEnvironment,
			DialContext: (&net.Dialer{
				Timeout:   3 * time.Second,
				KeepAlive: 30 * time.Second,
			}).DialContext,
			TLSHandshakeTimeout:   3 * time.Second,
			ResponseHeaderTimeout: 6 * time.Second,
			IdleConnTimeout:       60 * time.Second,
			MaxIdleConns:          16,
			MaxIdleConnsPerHost:   8,
		},
	}
}

type historyKey struct {
	base  string
	query string
	span  time.Duration
}

type historyEntry struct {
	key    historyKey
	series []UsageSeries
	at     time.Time
	elem   *list.Element
}

type breakerState int

const (
	breakerClosed breakerState = iota
	breakerOpen
	breakerHalfOpen
)

// promBreaker stops hammering an unreachable Prometheus after consecutive
// failures, allowing a single probe after the cooldown or resetting at once
// when the configured Prometheus URL changes.
type promBreaker struct {
	mu        sync.Mutex
	base      string
	state     breakerState
	failures  int
	openUntil time.Time
	probing   bool
}

func (b *promBreaker) syncBaseLocked(base string) {
	if b.base == base {
		return
	}
	b.base = base
	b.state = breakerClosed
	b.failures = 0
	b.openUntil = time.Time{}
	b.probing = false
}

func (b *promBreaker) allow(base string, now time.Time) (allowed, isProbe bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.syncBaseLocked(base)
	switch b.state {
	case breakerClosed:
		return true, false
	case breakerOpen:
		if now.Before(b.openUntil) {
			return false, false
		}
		b.state = breakerHalfOpen
		b.probing = true
		return true, true
	case breakerHalfOpen:
		if b.probing {
			return false, false
		}
		b.probing = true
		return true, true
	}
	return true, false
}

func (b *promBreaker) recordSuccess(base string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.base != base {
		return
	}
	b.state = breakerClosed
	b.failures = 0
	b.openUntil = time.Time{}
	b.probing = false
}

func (b *promBreaker) recordFailure(base string, now time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.base != base {
		return
	}
	if b.state == breakerHalfOpen {
		b.state = breakerOpen
		b.openUntil = now.Add(breakerCooldown)
		b.probing = false
		return
	}
	b.failures++
	if b.failures >= breakerThreshold {
		b.state = breakerOpen
		b.openUntil = now.Add(breakerCooldown)
		b.probing = false
	}
}

func (b *promBreaker) releaseProbe(base string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.base != base {
		return
	}
	if b.state == breakerHalfOpen {
		b.probing = false
	}
}

type promHistory struct {
	client     *http.Client
	now        func() time.Time
	maxEntries int
	mu         sync.Mutex
	entries    map[historyKey]*historyEntry
	order      *list.List
	group      singleflight.Group
	breaker    promBreaker
}

func newPromHistory() *promHistory {
	return &promHistory{
		client:     newPrometheusClient(),
		now:        time.Now,
		maxEntries: promMaxEntries,
		entries:    map[historyKey]*historyEntry{},
		order:      list.New(),
	}
}

func (p *promHistory) cached(key historyKey, now time.Time, maxAge time.Duration) ([]UsageSeries, time.Duration, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	entry, ok := p.entries[key]
	if !ok {
		return nil, 0, false
	}
	age := now.Sub(entry.at)
	if age >= maxAge {
		return nil, age, false
	}
	p.order.MoveToFront(entry.elem)
	return entry.series, age, true
}

func (p *promHistory) stale(key historyKey, now time.Time, maxAge time.Duration) ([]UsageSeries, time.Duration, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	entry, ok := p.entries[key]
	if !ok {
		return nil, 0, false
	}
	age := now.Sub(entry.at)
	if age > maxAge {
		return nil, age, false
	}
	p.order.MoveToFront(entry.elem)
	return entry.series, age, true
}

func (p *promHistory) store(key historyKey, series []UsageSeries, now time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for k, v := range p.entries {
		if k.base != key.base || now.Sub(v.at) > promStaleTTL {
			p.order.Remove(v.elem)
			delete(p.entries, k)
		}
	}
	if existing, ok := p.entries[key]; ok {
		existing.series = series
		existing.at = now
		p.order.MoveToFront(existing.elem)
		return
	}
	entry := &historyEntry{key: key, series: series, at: now}
	entry.elem = p.order.PushFront(entry)
	p.entries[key] = entry
	limit := p.maxEntries
	if limit <= 0 {
		limit = promMaxEntries
	}
	for len(p.entries) > limit {
		oldest := p.order.Back()
		if oldest == nil {
			break
		}
		evicted := oldest.Value.(*historyEntry)
		p.order.Remove(oldest)
		delete(p.entries, evicted.key)
	}
}

func (o *Observability) routes(a *api.API) {
	o.api.Store(a)
	op := func(method, path, id string) api.Op { return api.Operation(method, path, id, "observability") }

	nodes := op(http.MethodGet, "/v1/usage/nodes", "list_node_usage")
	nodes.Description = "What the nodes of every worker use now, as their agents said within five minutes."
	api.Register(a, nodes, api.Require(worker.Read),
		func(ctx context.Context, r *api.Request, _ *struct{}) (*api.Body[[]NodeUsageOut], error) {
			rows, err := store.New(r.Tx).Nodes(ctx, fresh.Seconds())
			out := make([]NodeUsageOut, len(rows))
			for i, n := range rows {
				out[i] = NodeUsageOut{
					Worker: n.WorkerName, WorkerTitle: n.WorkerTitle, Name: n.Name, CPUm: n.CPUm, MemoryMB: n.MemoryMB,
					AllocatableCPUm: n.AllocatableCpuM, AllocatableMemoryMB: n.AllocatableMemoryMb,
					FsUsedMB: n.FsUsedMb, FsCapacityMB: n.FsCapacityMb,
					GPUCount: n.GpuCount, GPUUsed: n.GpuUsed, GPUBusyPercent: n.GpuBusyPercent,
					GPUMemoryUsedMB: n.GpuMemoryUsedMb, GPUMemoryTotalMB: n.GpuMemoryTotalMb,
					At: n.At,
				}
			}
			return api.Reply(out), err
		})

	top := op(http.MethodGet, "/v1/usage/workspaces", "list_workspace_usage")
	top.Description = "The running workspaces that use the most CPU, memory or GPU."
	api.Register(a, top, api.Require(worker.Read),
		func(ctx context.Context, r *api.Request, in *struct {
			WorkerID string `query:"worker_id" format:"uuid" doc:"Of one worker; every worker when empty."`
			By       string `query:"by" enum:"cpu,memory,gpu" default:"cpu"`
			Limit    int32  `query:"limit" minimum:"1" maximum:"100" default:"20"`
		},
		) (*api.Body[[]WorkspaceUsageOut], error) {
			var id *uuid.UUID
			if in.WorkerID != "" {
				parsed, err := uuid.Parse(in.WorkerID)
				if err != nil {
					return nil, apierr.Invalid("worker_id: not an ID")
				}
				id = &parsed
			}
			rows, err := store.New(r.Tx).TopWorkspaces(ctx, store.TopWorkspacesParams{FreshS: fresh.Seconds(), WorkerID: id, By: in.By, Lim: in.Limit})
			out := make([]WorkspaceUsageOut, len(rows))
			for i, w := range rows {
				out[i] = WorkspaceUsageOut{
					ID: w.WorkspaceID, Name: w.Name, TeamID: w.TeamID.String(), TeamName: w.TeamName, Worker: w.WorkerName,
					CPUm: w.CPUm, MemoryMB: w.MemoryMB, LimitCPUm: int64(w.LimitCpuM), LimitMemoryMB: int64(w.LimitMemoryMb),
					RxBps: w.RxBps, TxBps: w.TxBps, GPUBusyPercent: w.GpuBusyPercent, GPUMemoryMB: w.GpuMemoryMb, At: w.At,
				}
			}
			return api.Reply(out), err
		})

	full := op(http.MethodGet, "/v1/usage/volumes", "list_volume_usage")
	full.Description = "The volumes fullest, as last measured while mounted."
	api.Register(a, full, api.Require(worker.Read),
		func(ctx context.Context, r *api.Request, in *struct {
			Percent int64 `query:"percent" minimum:"0" maximum:"100" default:"80" doc:"At least this full."`
			Limit   int32 `query:"limit" minimum:"1" maximum:"100" default:"20"`
		},
		) (*api.Body[[]VolumeUsageOut], error) {
			rows, err := store.New(r.Tx).FullVolumes(ctx, store.FullVolumesParams{Percent: in.Percent, Lim: in.Limit})
			out := make([]VolumeUsageOut, len(rows))
			for i, v := range rows {
				out[i] = VolumeUsageOut{
					ID: v.VolumeID, Name: v.Name, TeamID: v.TeamID.String(), TeamName: v.TeamName, Worker: v.WorkerName,
					UsedMB: v.UsedMb, CapacityMB: v.CapacityMb, At: v.At,
				}
			}
			return api.Reply(out), err
		})

	mine := op(http.MethodGet, "/v1/workspaces/{workspace_id}/usage", "get_workspace_usage")
	mine.Description = "What a workspace uses now, for whoever may see it."
	api.Register(a, mine, api.Scoped("workspaces:read", workspace.Read, workspace.Maintain, workspace.Manage),
		func(ctx context.Context, r *api.Request, in *struct {
			WorkspaceID string `path:"workspace_id"`
		},
		) (*api.Body[WorkspaceUsed], error) {
			row, err := store.New(r.Tx).WorkspaceUsage(ctx, in.WorkspaceID)
			if db.IsNotFound(err) {
				return nil, apierr.NotFound("not_found", "workspace not found")
			}
			if err != nil {
				return nil, err
			}
			err = team.Authorize(ctx, r.Tx, r.Actor, row.TeamID, row.CreatedBy, false,
				workspace.ReadOverride(r.Actor))
			if apierr.IsNotFound(err) {
				return nil, apierr.NotFound("not_found", "workspace not found")
			}
			if err != nil {
				return nil, err
			}
			out := WorkspaceUsed{}
			if row.At != nil && time.Since(*row.At) < fresh {
				var gpuBusy int32
				var gpuMem int64
				if row.GpuBusyPercent != nil {
					gpuBusy = *row.GpuBusyPercent
				}
				if row.GpuMemoryMb != nil {
					gpuMem = *row.GpuMemoryMb
				}
				out = WorkspaceUsed{
					Measured: true, CPUm: *row.CPUm, MemoryMB: *row.MemoryMB, RxBps: *row.RxBps, TxBps: *row.TxBps,
					GPUBusyPercent: gpuBusy, GPUMemoryMB: gpuMem, At: *row.At,
				}
			}
			return api.Reply(out), nil
		})

	history := op(http.MethodGet, "/v1/usage/history", "get_usage_history")
	history.Description = "How a measure of every worker or a node went over a span, from the Prometheus the settings name."
	api.Register(a, history, api.Require(worker.Read),
		func(ctx context.Context, _ *api.Request, in *struct {
			Of     string `query:"of" enum:"cpu,memory,workspaces,network,storage,gpu"`
			Span   string `query:"span" enum:"1h,6h,24h,7d" default:"24h"`
			Worker string `query:"worker" maxLength:"63" doc:"Optional worker name filter."`
			Node   string `query:"node" maxLength:"253" doc:"Optional node name for per-node time series."`
		},
		) (*api.Body[[]UsageSeries], error) {
			q, err := historyQuery(in.Of, in.Worker, in.Node)
			if err != nil {
				return nil, err
			}
			out, err := o.history(ctx, q, spans[in.Span])
			return api.Reply(out), err
		})
}

// history asks Prometheus for a query over the span, at about 120 points.
func (o *Observability) history(ctx context.Context, query string, span time.Duration) ([]UsageSeries, error) {
	base := strings.TrimRight(Section.Of(o.d.Settings).PrometheusURL, "/")
	if base == "" {
		return nil, apierr.Conflict("prometheus_unset", "no Prometheus is set to keep the history")
	}
	return o.prom.query(ctx, base, query, span)
}

func (p *promHistory) query(ctx context.Context, base, query string, span time.Duration) ([]UsageSeries, error) {
	key := historyKey{base: base, query: query, span: span}
	if series, _, ok := p.cached(key, p.now(), promFreshTTL); ok {
		return series, nil
	}
	sfKey := fmt.Sprintf("%s\x00%s\x00%d", base, query, span)
	ch := p.group.DoChan(sfKey, func() (any, error) {
		now := p.now()
		if series, _, ok := p.cached(key, now, promFreshTTL); ok {
			return series, nil
		}
		allowed, isProbe := p.breaker.allow(base, now)
		var fetchErr error
		if !allowed {
			fetchErr = errCircuitOpen
		} else {
			recorded := false
			defer func() {
				if !recorded && isProbe {
					p.breaker.releaseProbe(base)
				}
			}()
			timeout := p.client.Timeout
			if timeout <= 0 {
				timeout = promHTTPTimeout
			}
			fetchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
			defer cancel()
			var series []UsageSeries
			series, fetchErr = p.fetch(fetchCtx, base, query, span, now)
			if fetchErr == nil {
				p.breaker.recordSuccess(base)
				recorded = true
				p.store(key, series, p.now())
				return series, nil
			}
			p.breaker.recordFailure(base, p.now())
			recorded = true
		}
		if stale, age, ok := p.stale(key, p.now(), promStaleTTL); ok {
			slog.Warn("prometheus history unavailable, serving stale cache", "error", fetchErr, "age", age)
			return stale, nil
		}
		return nil, fetchErr
	})
	var res singleflight.Result
	select {
	case res = <-ch:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if res.Err != nil {
		err := apierr.New(http.StatusBadGateway, "prometheus_unreachable", "%s", res.Err.Error())
		err.RetryAfter = int(breakerCooldown.Seconds())
		return nil, err
	}
	return res.Val.([]UsageSeries), nil
}

func (p *promHistory) fetch(ctx context.Context, base, query string, span time.Duration, end time.Time) ([]UsageSeries, error) {
	params := url.Values{
		"query": {query},
		"start": {strconv.FormatInt(end.Add(-span).Unix(), 10)},
		"end":   {strconv.FormatInt(end.Unix(), 10)},
		"step":  {strconv.Itoa(max(int(span.Seconds())/120, 30))},
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/v1/query_range?"+params.Encode(), nil)
	if err != nil {
		return nil, err
	}
	response, err := p.client.Do(r)
	if err != nil {
		return nil, err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4<<10))
		return nil, fmt.Errorf("prometheus returned HTTP %d %s", response.StatusCode, http.StatusText(response.StatusCode))
	}
	var said struct {
		Status string `json:"status"`
		Error  string `json:"error"`
		Data   struct {
			Result []struct {
				Metric map[string]string `json:"metric"`
				Values [][2]any          `json:"values"`
			} `json:"result"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 16<<20)).Decode(&said); err != nil {
		return nil, err
	}
	if said.Status != "success" {
		if said.Error != "" {
			return nil, fmt.Errorf("prometheus error: %s", said.Error)
		}
		return nil, fmt.Errorf("prometheus returned status %q", said.Status)
	}
	out := make([]UsageSeries, 0, len(said.Data.Result))
	for _, result := range said.Data.Result {
		s := UsageSeries{
			Worker: result.Metric["worker"],
			Node:   cmp.Or(result.Metric["node"], result.Metric["Hostname"]),
			Points: make([]UsagePoint, 0, len(result.Values)),
		}
		for _, v := range result.Values {
			at, _ := v[0].(float64)
			text, _ := v[1].(string)
			value, err := strconv.ParseFloat(text, 64)
			if err != nil {
				continue
			}
			s.Points = append(s.Points, UsagePoint{At: int64(at), Value: value})
		}
		out = append(out, s)
	}
	return out, nil
}
