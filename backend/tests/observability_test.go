package tests

import (
	"io"
	"net/http"
	"strings"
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

	// Exposed for Prometheus, until the workspace no longer runs.
	metrics := func() string {
		req, err := http.NewRequestWithContext(e.ctx, http.MethodGet, e.server.URL+"/metrics", nil)
		if err != nil {
			t.Fatal(err)
		}
		r, err := e.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = r.Body.Close() }()
		raw, _ := io.ReadAll(r.Body)
		return string(raw)
	}
	exposed := metrics()
	expect(t, strings.Contains(exposed, `idekube_node_allocatable_cpu_cores{node="n1",worker="local"} 4`), true)
	// By default workspace_metrics is off: aggregate team/node series are emitted, per-UUID series are omitted.
	expect(t, strings.Contains(exposed, `idekube_team_volume_used_bytes{team=`), true, exposed)
	expect(t, strings.Contains(exposed, `idekube_volume_used_bytes{`), false, exposed)
	expect(t, strings.Contains(exposed, `idekube_workspace_cpu_cores`), false, exposed)
	expect(t, e.GET("/v1/workspaces/"+id+"/usage", alice).get("measured"), any(false))

	// Enabling workspace_metrics opts into per-UUID workspace/volume series on /metrics.
	expect(t, e.PATCH("/v1/settings/observability", admin, map[string]any{"workspace_metrics": true}).status, http.StatusOK)
	detailed := metrics()
	expect(t, strings.Contains(detailed, `idekube_volume_used_bytes{team=`), true, detailed)
}
