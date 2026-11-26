package tests

import (
	"net/http"
	"testing"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/worker"
	"github.com/idekube-project/idekube-platform/backend/worker/link"
)

// An agent installed again over a cluster that holds all it did, e.g. its
// chart uninstalled with its memory, takes it over as it is: nothing is
// applied again, and the worker is not held.
func TestWorkers_AgentInstalledAgainTakesClusterOver(t *testing.T) {
	e := setup(t)
	alice := e.alice()
	remote := e.enroll("remote", "ws.remote.example.org")
	id := e.workspace(alice, e.template(), nil)["id"].(string)
	e.reconcile()
	expect(t, e.GET("/v1/workspaces/"+id, alice).get("phase").(string), "running")

	remote.stop()
	remote.mu.Lock()
	remote.memory = worker.Memory{}
	remote.mu.Unlock()
	before := remote.applied()
	_, stop := e.runAgent(remote.token, "remote-again", "ws.remote.example.org", remote.fakeCluster)
	defer stop()
	e.eventually("the agent took its snapshot", func() bool {
		agents := e.worker(remote.id).get("agents").([]any)
		for _, a := range agents {
			if a := a.(map[string]any); a["instance"] == "remote-again" && a["synced_at"] != nil {
				return true
			}
		}
		return false
	})
	e.reconcile()
	expect(t, e.worker(remote.id).get("state").(string), "active")
	if applied := remote.applied() - before; applied != 0 {
		t.Fatalf("%d commands after the agent was installed again", applied)
	}
	expect(t, e.POST("/v1/workspaces/"+id+"/stop", alice, nil).status, http.StatusOK)
	e.eventually("the agent installed again stops the workspace", func() bool {
		e.reconcile()
		return !remote.workspace(id).Running
	})
}

// An agent enrolled as a new worker over a cluster another worker ran
// leaves that one's objects alone, and the new worker shows them, named.
func TestWorkers_ShowsWhatAnotherWorkersAgentsMade(t *testing.T) {
	extended(t)
	e := setup(t)
	root := e.admin()
	remote := e.enroll("remote", "ws.remote.example.org")
	remote.stop()

	created := e.POST("/v1/workers", root, map[string]any{"name": "again"})
	expect(t, created.status, http.StatusCreated, created.body)
	again := created.get("worker", "id").(string)
	cluster := &fakeCluster{FakeDriver: fakeDriver(), strangers: map[string]uint32{remote.id: 2, "elsewhere": 1}}
	_, stop := e.runAgent(created.get("token").(string), "again", "ws.again.example.org", cluster)
	defer stop()
	e.eventually("the strangers are shown", func() bool {
		strangers, _ := e.worker(again).get("strangers").([]any)
		return len(strangers) == 2
	})
	byID := map[string]map[string]any{}
	for _, s := range e.worker(again).get("strangers").([]any) {
		byID[s.(map[string]any)["worker_id"].(string)] = s.(map[string]any)
	}
	expect(t, byID[remote.id]["name"].(string), "remote")
	expect(t, byID["elsewhere"]["name"].(string), "")
}

// Every few minutes an agent asks, in brief, whether its cluster and the
// rows it is compared with are as at the link's last whole snapshot: if so
// nothing more is sent, and it learns the orphans that snapshot found.
func TestWorkers_BriefSnapshotSendsWholeOnlyWhenChanged(t *testing.T) {
	e := setup(t)
	alice := e.alice()
	created := e.POST("/v1/workers", e.admin(), map[string]any{"name": "two"})
	token, id := created.get("token").(string), created.get("worker", "id").(string)
	conn := e.dial(token)
	if err := hello(e.ctx, conn, "a", link.Protocol); err != nil {
		t.Fatal(err)
	}
	brief := func(statuses []*workerv1.ObjectStatus) bool {
		t.Helper()
		reply, err := conn.Call(e.ctx, &workerv1.Frame{Body: &workerv1.Frame_Digest{Digest: &workerv1.Digest{
			Objects: uint32(len(statuses)), Hash: worker.Digest(statuses),
		}}})
		if err != nil {
			t.Fatal(err)
		}
		return reply.GetDigested().GetUnchanged()
	}
	held := []*workerv1.ObjectStatus{
		{Object: worker.Ref(worker.Workspace, "stray"), Generation: 1, Phase: workerv1.Phase_PHASE_READY},
	}
	if brief(held) {
		t.Fatal("a link that sent no whole snapshot was answered unchanged")
	}
	reply, err := conn.Call(e.ctx, &workerv1.Frame{Body: &workerv1.Frame_Statuses{Statuses: &workerv1.Statuses{Objects: held, Last: true}}})
	if err != nil {
		t.Fatal(err)
	}
	expect(t, len(reply.GetOrphans().GetObjects()), 1)

	reply, err = conn.Call(e.ctx, &workerv1.Frame{Body: &workerv1.Frame_Digest{Digest: &workerv1.Digest{
		Objects: 1, Hash: worker.Digest(held),
	}}})
	if err != nil || !reply.GetDigested().GetUnchanged() || len(reply.GetDigested().GetOrphans()) != 1 {
		t.Fatalf("got %v, %v", reply, err)
	}
	// The cluster changed.
	if brief(append(held, &workerv1.ObjectStatus{Object: worker.Ref(worker.Workspace, "other"), Generation: 1})) {
		t.Fatal("a changed cluster was answered unchanged")
	}
	// The rows changed.
	e.workspace(alice, e.template(), map[string]any{"worker_id": id})
	if brief(held) {
		t.Fatal("changed rows were answered unchanged")
	}
}
