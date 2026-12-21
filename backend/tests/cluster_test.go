package tests

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	"github.com/idekube-project/idekube-platform/backend/core/events"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/worker"
)

func (e *env) cluster(h headers, template string, size int, extra map[string]any) response {
	e.t.Helper()
	body := map[string]any{"name": "c", "template_id": template, "size": size}
	maps.Copy(body, extra)
	return e.POST("/v1/clusters", h, body)
}

func nodesOf(c response) []string {
	var ids []string
	for _, n := range c.get("nodes").([]any) {
		ids = append(ids, n.(map[string]any)["workspace_id"].(string))
	}
	return ids
}

func TestCluster_RunsNodesTogether(t *testing.T) {
	e := setup(t)
	alice, template := e.alice(), e.template()
	made := e.cluster(alice, template, 3, nil)
	expect(t, made.status, http.StatusCreated, made.body)
	id, nodes := made.get("id").(string), nodesOf(made)
	expect(t, len(nodes), 3)
	expect(t, made.get("phase").(string), "starting")
	e.reconcile()
	expect(t, e.GET("/v1/clusters/"+id, alice).get("phase").(string), "running")

	hosts := make([]string, len(nodes))
	for i, node := range nodes {
		hosts[i] = worker.MemberHost(node)
	}
	for rank, node := range nodes {
		spec := e.driver.workspace(node)
		expect(t, spec.GetGang().GetName(), id)
		expect(t, spec.GetGang().GetSize(), uint32(3))
		expect(t, spec.GetGang().GetRank(), uint32(rank))
		expect(t, spec.Env["IDEKUBE_CLUSTER_RANK"], fmt.Sprint(rank))
		ws := e.GET("/v1/workspaces/"+node, alice)
		expect(t, num(ws.get("extensions", "cluster", "rank")), int64(rank))
		expect(t, num(ws.get("idle_timeout_s")), 0)
	}

	// Every node accepts the cluster's key and reaches the others by rank.
	on := uuid.MustParse(e.GET("/v1/workspaces/"+nodes[0], alice).get("worker", "id").(string))
	cfg := e.sidecar(on, nodes[0])
	if !strings.Contains(cfg.AuthorizedKeys, "idekube-cluster-"+id) || !strings.HasPrefix(cfg.Ssh.GetIdentity(), "-----BEGIN OPENSSH PRIVATE KEY-----") {
		t.Fatalf("the node holds no key of its cluster: %q", cfg.AuthorizedKeys)
	}
	expect(t, cfg.Env["IDEKUBE_CLUSTER_NODES"], strings.Join(hosts, ","))
	expect(t, cfg.Env["IDEKUBE_CLUSTER_SIZE"], "3")
	expect(t, cfg.Env["IDEKUBE_CLUSTER_RANK"], "0")
	expect(t, cfg.Ssh.Hosts[2].Alias, "node-2")
	expect(t, cfg.Ssh.Hosts[2].Hostname, hosts[2])

	// A node is not acted on alone.
	expect(t, e.POST("/v1/workspaces/"+nodes[1]+"/stop", alice, nil).get("code").(string), "workspace_managed")
	solo := e.workspace(alice, template, nil)["id"].(string)
	batch := e.POST("/v1/workspaces/batch", alice, map[string]any{"ids": []string{solo, nodes[0]}, "action": "stop"})
	expect(t, batch.get("succeeded", 0).(string), solo)
	expect(t, batch.get("failed", nodes[0], "code").(string), "workspace_managed")
	expect(t, e.PUT("/v1/workspaces/"+nodes[1]+"/mounts", alice, map[string]any{"mounts": []any{}}).get("code").(string),
		"workspace_managed")
	expect(t, e.PUT("/v1/workspaces/"+nodes[1]+"/variables/X", alice, map[string]any{"value": "1"}).get("code").(string),
		"workspace_managed")
	expect(t, e.PUT("/v1/workspaces/"+nodes[1]+"/network", alice, map[string]any{"rules": []any{}}).get("code").(string),
		"workspace_managed")
	home := e.homeOf(alice, nodes[1])
	expect(t, e.GET("/v1/workspaces/"+nodes[1], alice).get("managed", "id").(string), id)
	expect(t, e.GET("/v1/volumes/"+home, alice).get("managed", "id").(string), id)
	expect(t, e.PATCH("/v1/volumes/"+home, alice, map[string]any{"size_mb": 1 << 16}).get("code").(string), "volume_managed")
	sneaky := e.POST("/v1/workspaces", alice, map[string]any{"name": "x", "template_id": template, "extensions": map[string]any{"cluster": map[string]any{}}})
	expect(t, sneaky.status, http.StatusUnprocessableEntity, sneaky.body)

	// Changed, a cluster changes each of its nodes alike, named after it.
	changed := e.PATCH("/v1/clusters/"+id, alice, map[string]any{
		"name": "mpi", "description": "training", "cpu_m": 500, "shm_mb": 256, "idle_timeout_s": 900, "auto_upgrade": false,
	})
	expect(t, changed.status, http.StatusOK, changed.body)
	expect(t, num(changed.get("cpu_m")), 500)
	expect(t, num(changed.get("shm_mb")), 256)
	expect(t, changed.get("description").(string), "training")
	expect(t, changed.get("auto_upgrade").(bool), false)
	expect(t, num(changed.get("idle_timeout_s")), 900)
	expect(t, num(e.GET("/v1/clusters?q=mpi", alice).get("total")), 1)
	expect(t, num(e.GET("/v1/clusters?q=nomatch", alice).get("total")), 0)
	e.reconcile()
	for rank, node := range nodes {
		ws := e.GET("/v1/workspaces/"+node, alice)
		expect(t, ws.get("name").(string), fmt.Sprintf("mpi-node-%d", rank))
		expect(t, num(ws.get("cpu_m")), 500)
		expect(t, ws.get("description").(string), "training")
		expect(t, ws.get("auto_upgrade").(bool), false)
		expect(t, e.driver.workspace(node).GetGang().GetName(), id)
	}
	expect(t, e.PATCH("/v1/clusters/"+id, e.user("bob"), map[string]any{"name": "theirs"}).status, http.StatusNotFound)

	// The nodes reach each other, whatever the rules say.
	e.reconcile()
	if !strings.Contains(e.network(nodes[0]), `"ingress":[{"peers":[{"workspaces":{"ids":["`+nodes[0]) {
		t.Fatalf("the nodes are kept apart: %s", e.network(nodes[0]))
	}

	stopped := e.POST("/v1/clusters/"+id+"/stop", alice, nil)
	expect(t, stopped.get("desired").(string), "stopped")
	e.reconcile()
	expect(t, e.GET("/v1/clusters/"+id, alice).get("phase").(string), "stopped")
	for _, node := range nodes {
		expect(t, e.GET("/v1/workspaces/"+node, alice).get("desired").(string), "stopped")
	}

	path := "/v1/clusters/" + id
	expect(t, e.DELETE(path, alice).status, http.StatusNoContent)
	for range 2 {
		// A replay is a no-op and must not produce another audit event.
		req, err := http.NewRequestWithContext(e.ctx, http.MethodDelete, e.server.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", alice["Authorization"])
		res, err := e.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		expect(t, res.StatusCode, http.StatusNoContent)
		expect(t, e.GET(path, alice).get("phase"), any("deleting"))
		e.run("cluster.watch")
	}
	var count int
	e.scan(&count, "SELECT count(*) FROM cluster_members WHERE cluster_id = $1", id)
	expect(t, count, len(nodes))
	e.scan(&count, "SELECT count(*) FROM audit_logs WHERE action = 'cluster.delete'")
	expect(t, count, 1)
	expect(t, e.GET(path+"/variables", alice).status, http.StatusNotFound)
	expect(t, e.GET(path+"/network", alice).status, http.StatusNotFound)
	expect(t, e.PUT(path+"/variables/X", alice, map[string]any{"value": "1"}).status, http.StatusNotFound)
	expect(t, e.DELETE(path+"/variables/X", alice).status, http.StatusNotFound)
	expect(t, e.PUT(path+"/network", alice, map[string]any{"rules": []any{}}).status, http.StatusNotFound)
	e.reconcile()
	expect(t, e.GET(path, alice).status, http.StatusNotFound)
	e.run("cluster.watch")
	e.scan(&count, "SELECT count(*) FROM cluster_clusters WHERE id = $1", id)
	expect(t, count, 0)
	for _, node := range nodes {
		expect(t, e.GET("/v1/workspaces/"+node, alice).status, http.StatusNotFound)
	}
}

func TestCluster_AdmittedWhole(t *testing.T) {
	e := setup(t)
	alice, template := e.alice(), e.template()
	me := e.personal(alice)
	expect(t, e.PATCH("/v1/teams/"+me, e.admin(), map[string]any{"quota": map[string]any{
		"workspaces": 10, "cpu_m": 5000, "memory_mb": 100000, "storage_mb": 100000, "gpu": 0,
	}}).status, http.StatusOK)
	// Five nodes of the template's one core are within the quota; six are not,
	// and leave nothing behind.
	refused := e.cluster(alice, template, 6, nil)
	expect(t, refused.get("code").(string), "quota_exceeded.cpu_m", refused.body)
	expect(t, num(e.GET("/v1/clusters", alice).get("total")), 0)
	expect(t, num(e.GET("/v1/workspaces", alice).get("total")), 0)
	five := e.cluster(alice, template, 5, nil)
	expect(t, five.status, http.StatusCreated, five.body)

	// Nor does a worker that reported room for fewer nodes than asked.
	expect(t, e.PATCH("/v1/teams/"+me, e.admin(), map[string]any{"quota": nil}).status, http.StatusOK)
	e.exec(`UPDATE workers SET inventory = jsonb_set('{"cpu_m": 200, "memory_mb": 16384, "largest_cpu_m": 4000,
		"largest_memory_mb": 8192}', '{reported_at}', to_jsonb(now()))`)
	placed := e.cluster(alice, template, 2, nil)
	expect(t, placed.get("code").(string), "worker_unoffered", placed.body)
	local := e.GET("/v1/workers/locations", alice).get(0, "id")
	chosen := e.cluster(alice, template, 2, map[string]any{"worker_id": local})
	expect(t, chosen.get("code").(string), "worker_full", chosen.body)
}

func TestCluster_StopEventRechecksNodeAfterRestart(t *testing.T) {
	e := setup(t)
	alice := e.alice()
	made := e.cluster(alice, e.template(), 2, nil)
	expect(t, made.status, http.StatusCreated, made.body)
	e.reconcile()
	path := "/v1/clusters/" + made.get("id").(string)
	node := nodesOf(made)[0]
	payload, err := json.Marshal(events.Event{Type: "workspace.stop", Target: node, Detail: map[string]any{"reason": "credit"}})
	if err != nil {
		t.Fatal(err)
	}
	kind, ok := e.app.Jobs.Kind("cluster.on.workspace.stop")
	expect(t, ok, true)
	deliver := func() {
		t.Helper()
		if err := kind.Run(e.ctx, &jobs.Job{Payload: payload}); err != nil {
			t.Fatal(err)
		}
	}
	e.exec("UPDATE workspaces SET desired = 'stopped' WHERE id = $1", node)
	deliver()
	expect(t, e.GET(path, alice).get("desired"), any("stopped"))
	e.reconcile()
	expect(t, e.POST(path+"/start", alice, nil).status, http.StatusOK)
	deliver()
	e.reconcile()
	deliver()
	expect(t, e.GET(path, alice).get("phase"), any("running"))
}

func TestCluster_WatchStopsClusterWhole(t *testing.T) {
	e := setup(t)
	alice, template := e.alice(), e.template()
	stuck := e.cluster(alice, template, 2, nil)
	idle := e.cluster(alice, template, 2, map[string]any{"idle_timeout_s": 600})
	lost := e.cluster(alice, template, 2, nil)
	expect(t, lost.status, http.StatusCreated, lost.body)
	e.reconcile()

	// A node that did not get to run in time, and a cluster nobody used.
	e.exec(`UPDATE workspaces SET phase = 'starting' WHERE id = $1`, nodesOf(stuck)[1])
	e.exec(`UPDATE workspaces SET starting_at = now() - interval '1 hour' WHERE id = ANY($1)`, nodesOf(stuck))
	e.exec(`UPDATE cluster_clusters SET started_at = now() - interval '1 hour' WHERE id IN ($1, $2)`,
		stuck.get("id"), idle.get("id"))
	// A cluster grown long after it started waits for its new node by that
	// node's start.
	expect(t, e.PATCH("/v1/teams/"+e.personal(alice), e.admin(), map[string]any{"quota": map[string]any{
		"workspaces": 20, "cpu_m": 64000, "memory_mb": 65536, "storage_mb": 65536,
	}}).status, http.StatusOK)
	grown := e.cluster(alice, template, 2, map[string]any{"name": "grown"})
	expect(t, grown.status, http.StatusCreated, grown.body)
	e.reconcile()
	e.exec(`UPDATE cluster_clusters SET started_at = now() - interval '1 hour' WHERE id = $1`, grown.get("id"))
	e.exec(`UPDATE workspaces SET starting_at = now() - interval '1 hour' WHERE id = ANY($1)`, nodesOf(grown))
	grow := e.PATCH("/v1/clusters/"+grown.get("id").(string), alice, map[string]any{"size": 3})
	expect(t, grow.status, http.StatusOK, grow.body)
	e.exec(`UPDATE workspaces SET last_active_at = now() - interval '1 hour' WHERE id = ANY($1)`, nodesOf(idle))
	// A node the platform stopped, e.g. for credit.
	e.exec(`UPDATE workspaces SET desired = 'stopped' WHERE id = $1`, nodesOf(lost)[0])
	e.run("cluster.watch")

	expect(t, e.GET("/v1/clusters/"+grown.get("id").(string), alice).get("desired").(string), "running")
	for c, reason := range map[string]string{
		stuck.get("id").(string): "unschedulable", idle.get("id").(string): "idle", lost.get("id").(string): "node",
	} {
		got := e.GET("/v1/clusters/"+c, alice)
		expect(t, got.get("desired").(string), "stopped", c)
		expect(t, got.get("stop_reason").(string), reason, c)
		for _, node := range nodesOf(got) {
			expect(t, e.GET("/v1/workspaces/"+node, alice).get("desired").(string), "stopped")
		}
	}
	e.reconcile()
	expect(t, e.GET("/v1/clusters/"+stuck.get("id").(string), alice).get("phase").(string), "unschedulable")
	var audited int64
	e.scan(&audited, `SELECT count(*) FROM audit_logs WHERE action = 'cluster.stop' AND detail->>'reason' = 'unschedulable'`)
	expect(t, audited, int64(1))

	// Whoever made them is told once of each cluster, not of its nodes; a
	// cluster that lost a node is told of by that node.
	e.work()
	told := map[string]string{}
	for _, n := range e.GET("/v1/notifications", alice).get("items").([]any) {
		n := n.(map[string]any)
		told[n["kind"].(string)] = n["link"].(string)
	}
	expect(t, len(told), 2, told)
	expect(t, told["cluster.unschedulable"], "/clusters?c="+stuck.get("id").(string))
	expect(t, told["cluster.idle"], "/clusters?c="+idle.get("id").(string))

	// A cluster that lost every node, e.g. with its team, goes too.
	e.exec(`DELETE FROM workspaces WHERE id = ANY($1)`, nodesOf(lost))
	e.run("cluster.watch")
	expect(t, e.GET("/v1/clusters/"+lost.get("id").(string), alice).status, http.StatusNotFound)
}

func TestCluster_EveryNodeMountsSharedVolumes(t *testing.T) {
	extended(t)
	e := setup(t)
	cfg := worker.DefaultConfig()
	cfg.VolumeClasses = append(cfg.VolumeClasses, worker.VolumeClass{Name: "nfs", Shared: true})
	e.configure("worker", cfg)
	alice, template := e.alice(), e.template()
	data := e.POST("/v1/volumes", alice, map[string]any{"name": "data", "size_mb": 1024, "class": "nfs"}).get("id").(string)
	made := e.cluster(alice, template, 2, map[string]any{"mounts": []any{map[string]any{"volume_id": data, "mount_path": "/shared"}}})
	expect(t, made.status, http.StatusCreated, made.body)
	expect(t, made.get("mounts", 0, "volume_id").(string), data)
	e.reconcile()
	mounted := func(node, volume string) bool {
		for _, m := range e.driver.workspace(node).Mounts {
			if m.VolumeId == volume {
				return true
			}
		}
		return false
	}
	for _, node := range nodesOf(made) {
		expect(t, mounted(node, data), true, node)
	}

	// Others replace it on every node, its own volumes left as they are.
	other := e.POST("/v1/volumes", alice, map[string]any{"name": "other", "size_mb": 1024, "class": "nfs"}).get("id").(string)
	path := "/v1/clusters/" + made.get("id").(string)
	moved := e.PATCH(path, alice, map[string]any{"mounts": []any{
		map[string]any{"volume_id": other, "mount_path": "/shared", "read_only": true},
		map[string]any{"volume_id": data, "mount_path": "/data"},
	}})
	expect(t, moved.status, http.StatusOK, moved.body)
	expect(t, len(moved.get("mounts").([]any)), 2, moved.body)
	e.reconcile()
	for _, node := range nodesOf(made) {
		expect(t, mounted(node, data), true, node)
		expect(t, mounted(node, other), true, node)
		expect(t, len(e.driver.workspace(node).Mounts), 3, "with its home")
	}

	// What a workspace has of its own, the cluster has of every node, and
	// gives a node it is given later.
	expect(t, e.PUT(path+"/variables/MASTER_PORT", alice, map[string]any{"value": "29500"}).status, http.StatusOK)
	solo := e.workspace(alice, template, nil)["id"].(string)
	rules := map[string]any{"rules": []any{map[string]any{"protocol": "tcp", "ports": "8265", "peer": solo}}}
	reached := e.PUT(path+"/network", alice, rules)
	expect(t, reached.status, http.StatusOK, reached.body)
	nodes := nodesOf(made)
	inward := map[string]any{"rules": []any{map[string]any{"protocol": "tcp", "peer": nodes[1]}}}
	expect(t, e.PUT(path+"/network", alice, inward).status, http.StatusUnprocessableEntity)
	grown := e.PATCH(path, alice, map[string]any{"size": 3})
	expect(t, grown.status, http.StatusOK, grown.body)
	e.reconcile()
	on := uuid.MustParse(e.GET("/v1/workspaces/"+nodes[0], alice).get("worker", "id").(string))
	for _, node := range nodesOf(grown) {
		expect(t, mounted(node, other), true, node)
		expect(t, e.sidecar(on, node).Env["MASTER_PORT"], "29500")
		expect(t, e.GET("/v1/workspaces/"+node+"/network", alice).get("rules", 0, "peer").(string), solo)
	}
	expect(t, len(e.GET(path+"/variables", alice).body.([]any)), 1)
	expect(t, e.DELETE(path+"/variables/MASTER_PORT", alice).status, http.StatusNoContent)
	expect(t, len(e.GET("/v1/workspaces/"+nodesOf(grown)[2]+"/variables", alice).body.([]any)), 0)
	expect(t, len(e.PATCH(path, alice, map[string]any{"mounts": []any{}}).get("mounts").([]any)), 0)
}

// A cluster goes to a worker whose agents hold its nodes back until all are
// there, which they say they do when they connect.
func TestCluster_GoesWhereAgentsHoldNodesBack(t *testing.T) {
	e := setup(t)
	alice, template := e.alice(), e.template()
	created := e.POST("/v1/workers", e.admin(), map[string]any{"name": "plain"})
	expect(t, created.status, http.StatusCreated, created.body)
	plain := created.get("worker", "id").(string)
	e.runAgent(created.get("token").(string), "plain", "ws.plain.example.org",
		&fakeCluster{FakeDriver: fakeDriver(), features: []worker.Feature{worker.ReadOnlyMounts}})
	e.eventually("the agent says what it does", func() bool {
		agents, _ := e.GET("/v1/workers/"+plain, e.admin()).get("agents").([]any)
		return len(agents) == 1 && fmt.Sprint(agents[0].(map[string]any)["features"]) == "[mount.read_only.v1]"
	})
	expect(t, e.PATCH("/v1/workers/"+plain, e.admin(), map[string]any{"state": "active"}).status, http.StatusOK)

	refused := e.cluster(alice, template, 2, map[string]any{"worker_id": plain})
	expect(t, refused.status, http.StatusUnprocessableEntity, refused.body)
	expect(t, refused.get("code").(string), "worker_outdated")
	// Alone, a workspace needs nothing of them; placed, a cluster goes elsewhere.
	solo := e.POST("/v1/workspaces", alice, map[string]any{"name": "solo", "template_id": template, "worker_id": plain})
	expect(t, solo.status, http.StatusCreated, solo.body)
	placed := e.cluster(alice, template, 2, nil)
	expect(t, placed.status, http.StatusCreated, placed.body)
	if placed.get("worker_id").(string) == plain {
		t.Fatal("the cluster went to agents that do not hold its nodes back")
	}
}

// deployed is what of a node's spec its pod is made from: what changes
// while it runs — its network rules, sidecar TLS cert and gang size — left out,
// matching kubernetes.SpecDigest.
func deployed(spec *workerv1.WorkspaceSpec) *workerv1.WorkspaceSpec {
	spec = proto.CloneOf(spec)
	spec.Network, spec.SidecarTls, spec.Gang.Size = nil, nil, 0
	return spec
}

// A cluster grows and shrinks while it runs: the nodes added are made like
// the first and start, the last ones go with their homes, and those that
// stay are only told of the others.
func TestCluster_GrowsAndShrinksWhileRunning(t *testing.T) {
	e := setup(t)
	alice, template := e.alice(), e.template()
	made := e.cluster(alice, template, 2, map[string]any{"cpu_m": 500})
	expect(t, made.status, http.StatusCreated, made.body)
	id, nodes := made.get("id").(string), nodesOf(made)
	e.reconcile()
	on := uuid.MustParse(e.GET("/v1/workspaces/"+nodes[0], alice).get("worker", "id").(string))
	before := map[string]*workerv1.WorkspaceSpec{}
	revisions := map[string]int64{}
	started := map[string]string{}
	for _, node := range nodes {
		before[node] = deployed(e.driver.workspace(node))
		revisions[node] = e.sidecar(on, node).Revision
		started[node] = e.GET("/v1/workspaces/"+node, alice).get("started_at").(string)
	}

	// The template changed since, and is turned off: the new nodes still run
	// what the others do.
	e.revise(template, 2, "idekube-container-coder:next")
	disabled := e.PATCH("/v1/templates/"+template, e.admin(), map[string]any{"enabled": false})
	expect(t, disabled.status, http.StatusOK, disabled.body)
	grown := e.PATCH("/v1/clusters/"+id, alice, map[string]any{"size": 4})
	expect(t, grown.status, http.StatusOK, grown.body)
	e.reconcile()
	grown = e.GET("/v1/clusters/"+id, alice)
	expect(t, grown.get("phase").(string), "running", grown.body)
	all := nodesOf(grown)
	expect(t, len(all), 4)
	expect(t, all[0], nodes[0])
	first := e.GET("/v1/workspaces/"+nodes[0], alice)
	hosts := make([]string, len(all))
	for i, node := range all {
		hosts[i] = worker.MemberHost(node)
	}
	for rank, node := range all {
		ws := e.GET("/v1/workspaces/"+node, alice)
		expect(t, ws.get("name").(string), fmt.Sprintf("c-node-%d", rank))
		expect(t, num(ws.get("cpu_m")), 500)
		expect(t, num(ws.get("template_revision")), num(first.get("template_revision")))
		expect(t, e.driver.workspace(node).GetGang().GetSize(), uint32(4))
		cfg := e.sidecar(on, node)
		expect(t, cfg.Env["IDEKUBE_CLUSTER_SIZE"], "4")
		expect(t, cfg.Env["IDEKUBE_CLUSTER_NODES"], strings.Join(hosts, ","))
		expect(t, len(cfg.Ssh.Hosts), 4)
		if rank >= 2 {
			expect(t, e.homeOf(alice, node) != "", true)
			continue
		}
		if !proto.Equal(deployed(e.driver.workspace(node)), before[node]) {
			t.Errorf("node %d is made anew", rank)
		}
		expect(t, ws.get("started_at").(string), started[node])
		expect(t, cfg.Revision > revisions[node], true)
	}

	shrunk := e.PATCH("/v1/clusters/"+id, alice, map[string]any{"size": 3})
	expect(t, shrunk.status, http.StatusOK, shrunk.body)
	expect(t, len(nodesOf(shrunk)), 3)
	gone := e.homeOf(alice, all[3])
	e.reconcile()
	expect(t, e.GET("/v1/workspaces/"+all[3], alice).status, http.StatusNotFound)
	expect(t, e.GET("/v1/volumes/"+gone, alice).status, http.StatusNotFound)
	for _, node := range all[:3] {
		expect(t, e.sidecar(on, node).Env["IDEKUBE_CLUSTER_SIZE"], "3")
		expect(t, e.GET("/v1/workspaces/"+node, alice).get("desired").(string), "running")
	}
	for _, node := range nodes {
		if !proto.Equal(deployed(e.driver.workspace(node)), before[node]) {
			t.Errorf("%s is made anew", node)
		}
	}
	resized := e.GET("/v1/audit?action=cluster.update", e.admin())
	expect(t, fmt.Sprint(resized.get("items", 0, "detail", "size_to")), "3", resized.body)

	// What does not fit leaves the cluster as it was.
	me := e.personal(alice)
	expect(t, e.PATCH("/v1/teams/"+me, e.admin(), map[string]any{"quota": map[string]any{
		"workspaces": 10, "cpu_m": 1500, "memory_mb": 100000, "storage_mb": 100000, "gpu": 0,
	}}).status, http.StatusOK)
	refused := e.PATCH("/v1/clusters/"+id, alice, map[string]any{"size": 5})
	expect(t, refused.get("code").(string), "quota_exceeded.cpu_m", refused.body)
	expect(t, len(nodesOf(e.GET("/v1/clusters/"+id, alice))), 3)
	expect(t, e.PATCH("/v1/clusters/"+id, alice, map[string]any{"size": 1}).status, http.StatusUnprocessableEntity)
}

// Nodes a team administrator adds to a member's cluster are the member's,
// as its first ones are: who opens one, by being its maker, opens all.
func TestCluster_NodesAddedAreItsMakers(t *testing.T) {
	extended(t)
	e := setup(t)
	alice, bob, template := e.alice(), e.user("bob"), e.template()
	lab := e.team(alice, "lab", map[string]string{"bob": "member"})
	made := e.cluster(bob, template, 2, map[string]any{"team_id": lab})
	expect(t, made.status, http.StatusCreated, made.body)
	e.reconcile()
	grown := e.PATCH("/v1/clusters/"+made.get("id").(string), alice, map[string]any{"size": 3})
	expect(t, grown.status, http.StatusOK, grown.body)
	e.reconcile()
	bobID := e.GET("/v1/users/me", bob).get("id").(string)
	for _, node := range nodesOf(grown) {
		ws := e.GET("/v1/workspaces/"+node, bob)
		expect(t, ws.get("created_by").(string), bobID, node)
	}
}
