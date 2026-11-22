package tests

import (
	"net/http"
	"testing"

	"github.com/idekube-project/idekube-platform/backend/worker"
)

// An agent installed again over a cluster that holds all it did, e.g. its
// chart uninstalled with its memory, takes it over as it is: nothing is
// applied again, and the worker is not held.
func TestAnAgentInstalledAgainTakesItsClusterOver(t *testing.T) {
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
func TestAWorkerShowsWhatAnotherWorkersAgentsMade(t *testing.T) {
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
