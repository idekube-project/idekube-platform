package tests

import (
	"net/http"
	"testing"
)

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
