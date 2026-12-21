package tests

import (
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
)

func TestOps_WorkerUsageShownAndExposed(t *testing.T) {
	e := setup(t)
	admin, alice, bob := e.admin(), e.alice(), e.user("bob")
	id := e.workspace(alice, e.template(), nil)["id"].(string)
	e.reconcile()
	home := e.GET("/v1/volumes?workspace_id="+id, alice).get("items", 0, "id").(string)
	tell := func(u *workerv1.Usage) {
		t.Helper()
		if _, err := e.fleet.Ask(e.ctx, e.local, u); err != nil {
			t.Fatal(err)
		}
	}
	at := time.Now().Unix()
	tell(&workerv1.Usage{
		At: at, WindowS: 60,
		Workspaces: []*workerv1.WorkspaceUsage{
			{Id: id, CpuM: 250, MemoryMb: 512, NetworkRxBytes: 6000, NetworkTxBytes: 600},
			// Not of this worker: left out.
			{Id: "elsewhere", CpuM: 9999},
		},
		Volumes: []*workerv1.VolumeUsage{{Id: home, UsedMb: 950, CapacityMb: 1024}},
		Nodes:   []*workerv1.NodeUsage{{Name: "n1", CpuM: 1500, MemoryMb: 4096, AllocatableCpuM: 4000, AllocatableMemoryMb: 8192}},
		Last:    true,
	})

	mine := e.GET("/v1/workspaces/"+id+"/usage", alice)
	expect(t, mine.status, http.StatusOK, mine.body)
	expect(t, mine.get("measured"), any(true))
	expect(t, num(mine.get("cpu_m")), 250)
	expect(t, num(mine.get("rx_bps")), 100)
	expect(t, e.GET("/v1/workspaces/"+id+"/usage", bob).status, http.StatusNotFound)
	expect(t, e.GET("/v1/usage/nodes", alice).status, http.StatusForbidden)
	nodes := e.GET("/v1/usage/nodes", admin)
	expect(t, num(nodes.get(0, "allocatable_cpu_m")), 4000)
	expect(t, num(e.GET("/v1/usage/workspaces?by=memory", admin).get(0, "memory_mb")), 512)
	expect(t, e.GET("/v1/usage/volumes?percent=90", admin).get(0, "id"), any(home))
	expect(t, e.GET("/v1/usage/history?of=cpu", admin).get("code"), any("prometheus_unset"))

	// Its creator hears once that it is nearly full.
	e.work()
	told := e.GET("/v1/notifications", alice).get("items", 0).(map[string]any)
	expect(t, told["kind"], any("observability.volume_full"))
	// The next sample no longer has the workspace running.
	tell(&workerv1.Usage{
		At: at + 60, WindowS: 60, Volumes: []*workerv1.VolumeUsage{{Id: home, UsedMb: 960, CapacityMb: 1024}},
		Nodes: []*workerv1.NodeUsage{{Name: "n1", CpuM: 100, MemoryMb: 1024, AllocatableCpuM: 4000, AllocatableMemoryMb: 8192}},
		Last:  true,
	})
	e.work()
	expect(t, num(e.GET("/v1/notifications", alice).get("total")), 1)

	// Business API port must not expose /metrics (404); ops plane serves /metrics and probes.
	bizReq, err := http.NewRequestWithContext(e.ctx, http.MethodGet, e.server.URL+"/metrics", nil)
	if err != nil {
		t.Fatal(err)
	}
	bizResp, err := e.client.Do(bizReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = bizResp.Body.Close()
	expect(t, bizResp.StatusCode, http.StatusNotFound)

	// Exposed for Prometheus on the isolated ops server, until the workspace no longer runs.
	metrics := func() string {
		req, err := http.NewRequestWithContext(e.ctx, http.MethodGet, e.ops.URL+"/metrics", nil)
		if err != nil {
			t.Fatal(err)
		}
		r, err := e.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = r.Body.Close() }()
		expect(t, r.StatusCode, http.StatusOK)
		raw, _ := io.ReadAll(r.Body)
		return string(raw)
	}
	exposed := metrics()
	expect(t, strings.Contains(exposed, `idekube_node_allocatable_cpu_cores{node="n1",worker="local"} 4`), true, exposed)
	expect(t, strings.Contains(exposed, `idekube_objects{`), true, exposed)
	expect(t, strings.Contains(exposed, `idekube_db_pool_acquired{pool="primary"}`), true, exposed)
	expect(t, strings.Contains(exposed, `idekube_bus_publish_pending`), true, exposed)
	// By default workspace_metrics is off: aggregate team/node series are emitted, per-UUID series are omitted.
	expect(t, strings.Contains(exposed, `idekube_team_volume_used_bytes{team=`), true, exposed)
	expect(t, strings.Contains(exposed, `idekube_volume_used_bytes{`), false, exposed)
	expect(t, strings.Contains(exposed, `idekube_workspace_cpu_cores`), false, exposed)
	expect(t, e.GET("/v1/workspaces/"+id+"/usage", alice).get("measured"), any(false))

	// Ops probes and telemetry summary are wired on the isolated ops server.
	for _, path := range []string{"/healthz/liveness", "/healthz/startup", "/healthz/readiness", "/internal/v1/telemetry/summary"} {
		req, err := http.NewRequestWithContext(e.ctx, http.MethodGet, e.ops.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := e.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		expect(t, resp.StatusCode, http.StatusOK, path+": "+string(raw))
		if path == "/internal/v1/telemetry/summary" {
			expect(t, strings.Contains(string(raw), `"workspaces_by_phase"`), true, string(raw))
		}
	}
	// Mark local worker online so /healthz/dependencies reports all dependencies ok.
	e.exec("UPDATE workers SET seen_at = now() WHERE name = 'local'")
	depReq, err := http.NewRequestWithContext(e.ctx, http.MethodGet, e.ops.URL+"/healthz/dependencies", nil)
	if err != nil {
		t.Fatal(err)
	}
	depResp, err := e.client.Do(depReq)
	if err != nil {
		t.Fatal(err)
	}
	depRaw, _ := io.ReadAll(depResp.Body)
	_ = depResp.Body.Close()
	expect(t, depResp.StatusCode, http.StatusOK, string(depRaw))
	for _, dep := range []string{`"postgres_primary"`, `"valkey"`, `"object_store"`, `"workers"`} {
		expect(t, strings.Contains(string(depRaw), dep), true, string(depRaw))
	}

	// Enabling workspace_metrics opts into per-UUID workspace/volume series on /metrics.
	expect(t, e.PATCH("/v1/settings/observability", admin, map[string]any{"workspace_metrics": true}).status, http.StatusOK)
	detailed := metrics()
	expect(t, strings.Contains(detailed, `idekube_volume_used_bytes{team=`), true, detailed)
}

func TestOps_UsageBoundsAcrossAgentPages(t *testing.T) {
	e := setup(t)
	admin, alice := e.admin(), e.alice()
	tpl := e.template()
	var workspaces []*workerv1.WorkspaceUsage
	var volumes []*workerv1.VolumeUsage
	for range 2 {
		id := e.workspace(alice, tpl, nil)["id"].(string)
		workspaces = append(workspaces, &workerv1.WorkspaceUsage{
			Id: id, CpuM: math.MaxUint64, MemoryMb: math.MaxUint64,
			NetworkRxBytes: math.MaxUint64, NetworkTxBytes: math.MaxUint64,
			Accelerators: []*workerv1.AcceleratorUsage{{BusyPercent: math.MaxUint32, MemoryMb: math.MaxUint64}},
		})
		volumes = append(volumes, &workerv1.VolumeUsage{Id: e.homeOf(alice, id), UsedMb: math.MaxUint64, CapacityMb: math.MaxUint64})
	}
	e.reconcile()
	tell := func(sample *workerv1.Usage) {
		t.Helper()
		if _, err := e.fleet.Ask(e.ctx, e.local, sample); err != nil {
			t.Errorf("usage: %v", err)
		}
	}
	tell(&workerv1.Usage{
		At: math.MaxInt64, Last: true, Workspaces: append(workspaces, workspaces[0]), Volumes: append(volumes, volumes[0]),
		Nodes: []*workerv1.NodeUsage{{Name: "node", GpuCount: math.MaxUint32, GpuBusyPercent: math.MaxUint32}, {Name: "node"}},
	})
	var meters int
	e.scan(&meters, "SELECT count(*) FROM workspace_traffic_meters WHERE worker_id = $1", e.local)
	expect(t, meters, 0)
	var sampleOK bool
	e.scan(&sampleOK, `SELECT bool_and(at <= now() + interval '1 minute' AND cpu_m BETWEEN 0 AND 1099511627776
		AND memory_mb BETWEEN 0 AND 1099511627776 AND gpu_busy_percent = 100) FROM observability_workspaces`)
	expect(t, sampleOK, true)
	nodes := e.GET("/v1/usage/nodes", admin)
	expect(t, nodes.status, http.StatusOK)
	expect(t, len(nodes.body.([]any)), 1)
	expect(t, num(nodes.get(0, "gpu_busy_percent")), 100)
	// A previous writer may already have recorded large counters. Reading
	// aggregates and calculating alert thresholds must still work.
	e.exec("UPDATE observability_workspaces SET memory_mb = $1, cpu_m = $1, rx_bps = $1, tx_bps = $1", int64(math.MaxInt64))
	e.exec("UPDATE observability_volumes SET used_mb = $1, capacity_mb = $1", int64(math.MaxInt64))
	tell(&workerv1.Usage{At: time.Now().Unix(), Last: true})
	full := e.GET("/v1/usage/volumes?percent=95", admin)
	expect(t, full.status, http.StatusOK)
	expect(t, len(full.body.([]any)), 2)
	for _, path := range []string{"/metrics", "/internal/v1/telemetry/summary"} {
		req, err := http.NewRequestWithContext(e.ctx, http.MethodGet, e.ops.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		res, err := e.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		expect(t, res.StatusCode, http.StatusOK)
	}

}

func TestOps_UsageBoundsConcurrentPages(t *testing.T) {
	extended(t)
	e := setup(t)
	var concurrent sync.WaitGroup
	for page := range 6 {
		concurrent.Go(func() {
			sample := &workerv1.Usage{At: time.Now().Unix()}
			for i := range 1000 {
				sample.Nodes = append(sample.Nodes, &workerv1.NodeUsage{Name: fmt.Sprintf("worker-%d-%d", page, i)})
			}
			for i := range 60 {
				sample.StorageClasses = append(sample.StorageClasses, &workerv1.StorageClassUsage{StorageClass: fmt.Sprintf("sc-%d-%d", page, i)})
			}
			if _, err := e.fleet.Ask(e.ctx, e.local, sample); err != nil {
				t.Errorf("usage: %v", err)
			}
		})
	}
	concurrent.Wait()
	var count int
	e.scan(&count, "SELECT count(*) FROM observability_nodes WHERE worker_id = $1", e.local)
	expect(t, count, 5000)
	e.scan(&count, "SELECT count(*) FROM observability_storage_classes WHERE worker_id = $1", e.local)
	expect(t, count, 256)
}
