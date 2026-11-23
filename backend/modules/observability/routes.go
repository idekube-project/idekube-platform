package observability

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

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
	LimitCPUm     int64     `json:"limit_cpu_m"`
	LimitMemoryMB int64     `json:"limit_memory_mb"`
	RxBps         int64     `json:"rx_bps" doc:"Bytes received per second over the last minute."`
	TxBps         int64     `json:"tx_bps" doc:"Bytes sent per second over the last minute."`
	At            time.Time `json:"at"`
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
	Measured bool      `json:"measured" doc:"Whether its worker said lately what it uses."`
	CPUm     int64     `json:"cpu_m"`
	MemoryMB int64     `json:"memory_mb"`
	RxBps    int64     `json:"rx_bps"`
	TxBps    int64     `json:"tx_bps"`
	At       time.Time `json:"at"`
}

// UsagePoint is one value of a series at a time, in seconds since the epoch.
type UsagePoint struct {
	At    int64   `json:"at"`
	Value float64 `json:"value"`
}

type UsageSeries struct {
	Worker string       `json:"worker"`
	Points []UsagePoint `json:"points"`
}

// The series administrators may ask Prometheus for, by name: they choose
// what is plotted, never the query.
var queries = map[string]string{
	"cpu":        `sum by (worker) (max by (worker, node) (idekube_node_cpu_cores))`,
	"memory":     `sum by (worker) (max by (worker, node) (idekube_node_memory_bytes))`,
	"workspaces": `count by (worker) (max by (worker, workspace) (idekube_workspace_cpu_cores))`,
	"network": `sum by (worker) (max by (worker, workspace) (idekube_workspace_network_receive_bytes_per_second)` +
		` + max by (worker, workspace) (idekube_workspace_network_transmit_bytes_per_second))`,
}

var spans = map[string]time.Duration{"1h": time.Hour, "6h": 6 * time.Hour, "24h": 24 * time.Hour, "7d": 7 * 24 * time.Hour}

var client = &http.Client{Timeout: 15 * time.Second}

func (o *Observability) routes(a *api.API) {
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
					AllocatableCPUm: n.AllocatableCpuM, AllocatableMemoryMB: n.AllocatableMemoryMb, At: n.At,
				}
			}
			return api.Reply(out), err
		})

	top := op(http.MethodGet, "/v1/usage/workspaces", "list_workspace_usage")
	top.Description = "The running workspaces that use the most CPU or memory."
	api.Register(a, top, api.Require(worker.Read),
		func(ctx context.Context, r *api.Request, in *struct {
			WorkerID string `query:"worker_id" format:"uuid" doc:"Of one worker; every worker when empty."`
			By       string `query:"by" enum:"cpu,memory" default:"cpu"`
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
					RxBps: w.RxBps, TxBps: w.TxBps, At: w.At,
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
	api.Register(a, mine, api.Authenticated,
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
				team.Override{Read: workspace.Read, Manage: workspace.Manage})
			if apierr.IsNotFound(err) {
				return nil, apierr.NotFound("not_found", "workspace not found")
			}
			if err != nil {
				return nil, err
			}
			out := WorkspaceUsed{}
			if row.At != nil && time.Since(*row.At) < fresh {
				out = WorkspaceUsed{Measured: true, CPUm: *row.CPUm, MemoryMB: *row.MemoryMB, RxBps: *row.RxBps, TxBps: *row.TxBps, At: *row.At}
			}
			return api.Reply(out), nil
		})

	history := op(http.MethodGet, "/v1/usage/history", "get_usage_history")
	history.Description = "How a measure of every worker went over a span, from the Prometheus the settings name."
	api.Register(a, history, api.Require(worker.Read),
		func(ctx context.Context, _ *api.Request, in *struct {
			Of   string `query:"of" enum:"cpu,memory,workspaces,network"`
			Span string `query:"span" enum:"1h,6h,24h,7d" default:"24h"`
		},
		) (*api.Body[[]UsageSeries], error) {
			out, err := o.history(ctx, queries[in.Of], spans[in.Span])
			return api.Reply(out), err
		})
}

// history asks Prometheus for a query over the span, at about 120 points.
func (o *Observability) history(ctx context.Context, query string, span time.Duration) ([]UsageSeries, error) {
	base := strings.TrimRight(Section.Of(o.d.Settings).PrometheusURL, "/")
	if base == "" {
		return nil, apierr.Conflict("prometheus_unset", "no Prometheus is set to keep the history")
	}
	end := time.Now()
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
	unreachable := func(err error) error {
		return apierr.New(http.StatusBadGateway, "prometheus_unreachable", "%s", err.Error())
	}
	response, err := client.Do(r)
	if err != nil {
		return nil, unreachable(err)
	}
	defer func() { _ = response.Body.Close() }()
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
		return nil, unreachable(err)
	}
	if said.Status != "success" {
		return nil, unreachable(fmt.Errorf("%s", said.Error))
	}
	out := make([]UsageSeries, 0, len(said.Data.Result))
	for _, result := range said.Data.Result {
		s := UsageSeries{Worker: result.Metric["worker"], Points: make([]UsagePoint, 0, len(result.Values))}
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
