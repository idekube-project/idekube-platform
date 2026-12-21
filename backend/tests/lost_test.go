package tests

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
)

// homeOf is the id of the volume a workspace was made with.
func (e *env) homeOf(h headers, workspace string) string {
	e.t.Helper()
	listed := e.GET("/v1/volumes?workspace_id="+workspace, h)
	expect(e.t, listed.status, http.StatusOK, listed.body)
	return listed.get("items", 0, "id").(string)
}

// A volume that held data and whose claim is gone from its worker's cluster
// is lost: it is not claimed again empty, its workspace stops and does not
// start, and its people are told, until someone has it recreated.
func TestWorkspaces_LostVolumeNotMadeAgainEmpty(t *testing.T) {
	e := setup(t)
	alice := e.alice()
	remote := e.enroll("remote", "ws.remote.example.org")
	id := e.workspace(alice, e.template(), nil)["id"].(string)
	e.reconcile()
	expect(t, e.GET("/v1/workspaces/"+id, alice).get("phase").(string), "running")
	home := e.homeOf(alice, id)
	if remote.volume(home) == nil {
		t.Fatal("the home volume is not on the remote worker")
	}

	// Its claim goes while the link is down; the next snapshot misses it.
	remote.stop()
	remote.loseVolume(home)
	_, stop := e.runAgent(remote.token, "remote", "ws.remote.example.org", remote.fakeCluster)
	defer stop()
	e.eventually("the volume is lost", func() bool {
		e.reconcile()
		return e.GET("/v1/volumes/"+home, alice).get("phase") == "lost"
	})
	if remote.volume(home) != nil {
		t.Fatal("the lost volume was claimed again")
	}
	expect(t, e.GET("/v1/volumes/"+home, alice).get("mountable"), any(false))
	if strings.Contains(e.worker(remote.id).get("state").(string), "maintenance") {
		t.Fatal("one volume gone put the worker in maintenance")
	}

	// Its workspace stops, and its creator is told.
	e.work()
	e.reconcile()
	expect(t, e.GET("/v1/workspaces/"+id, alice).get("desired").(string), "stopped")
	listed := e.GET("/v1/notifications", alice)
	if !strings.Contains(fmt.Sprint(listed.body), "storage.volume_lost") {
		t.Fatalf("got %v", listed.body)
	}
	refused := e.POST("/v1/workspaces/"+id+"/start", alice, nil)
	expect(t, refused.status, http.StatusConflict, refused.body)
	expect(t, refused.get("code").(string), "volume_lost")

	// Recreated, it holds nothing, and the workspace starts again.
	expect(t, e.POST("/v1/volumes/"+id+"x/recreate", alice, nil).status, http.StatusNotFound)
	recreated := e.POST("/v1/volumes/"+home+"/recreate", alice, nil)
	expect(t, recreated.status, http.StatusOK, recreated.body)
	again := e.POST("/v1/volumes/"+home+"/recreate", alice, nil)
	expect(t, again.status, http.StatusConflict, again.body)
	expect(t, again.get("code").(string), "volume_not_lost")
	e.reconcile()
	expect(t, e.GET("/v1/volumes/"+home, alice).get("phase").(string), "ready")
	if spec := remote.volume(home); spec == nil || spec.Existing {
		t.Fatalf("got %v", spec)
	}
	expect(t, e.POST("/v1/workspaces/"+id+"/start", alice, nil).status, http.StatusOK)
	e.reconcile()
	expect(t, e.GET("/v1/workspaces/"+id, alice).get("phase").(string), "running")
	expect(t, e.GET("/v1/audit?action=volume.recreate", e.admin()).get("total").(json.Number).String(), "1")
}

// An agent that remembers no control plane and whose cluster lacks the
// volumes known to hold data is in a cluster made anew: the worker is put
// in maintenance before anything is marked lost.
func TestWorkspaces_ClusterMadeAnewPutsWorkerInMaintenance(t *testing.T) {
	e := setup(t)
	alice := e.alice()
	remote := e.enroll("remote", "ws.remote.example.org")
	id := e.workspace(alice, e.template(), nil)["id"].(string)
	e.reconcile()
	home := e.homeOf(alice, id)

	remote.stop()
	remote.wipe()
	_, stop := e.runAgent(remote.token, "remote", "ws.remote.example.org", remote.fakeCluster)
	defer stop()
	e.eventually("the worker is in maintenance", func() bool {
		w := e.worker(remote.id)
		return w.get("state") == "maintenance" && strings.Contains(w.get("maintenance_reason").(string), "looks new")
	})
	var due bool
	e.scan(&due, "SELECT reconcile_at IS NOT NULL FROM volumes WHERE id = $1", home)
	expect(t, due, false)
	e.reconcile()
	if phase := e.GET("/v1/volumes/"+home, alice).get("phase"); phase != "ready" {
		t.Fatalf("a volume of a worker in maintenance is %v", phase)
	}

	// Resumed, its volumes are found lost, one at a time.
	expect(t, e.POST("/v1/workers/"+remote.id+"/resume", e.admin(), nil).status, http.StatusOK)
	e.eventually("the volume is lost", func() bool {
		e.reconcile()
		return e.GET("/v1/volumes/"+home, alice).get("phase") == "lost"
	})
}

// A volume whose storage refuses to grow it goes back to what its claim
// holds: it frees the quota the growth took, is charged for what it holds,
// and says why.
func TestWorkspaces_VolumeStorageWillNotGrowGoesBack(t *testing.T) {
	extended(t)
	e := setup(t)
	alice := e.alice()
	created := e.POST("/v1/volumes", alice, map[string]any{"name": "data", "size_mb": 1024})
	expect(t, created.status, http.StatusCreated, created.body)
	id := created.get("id").(string)
	attach := e.workspace(alice, e.template(), map[string]any{"volumes": []map[string]any{{"volume_id": id, "mount_path": "/data"}}})
	e.reconcile()
	expect(t, e.GET("/v1/volumes/"+id, alice).get("phase").(string), "ready", attach["id"])

	e.driver.mu.Lock()
	e.driver.volumeSeen = &workerv1.Observation{Phase: workerv1.Phase_PHASE_FAILED, Message: "storage class standard does not allow expansion", CapacityMb: 1024}
	e.driver.mu.Unlock()
	grown := e.PATCH("/v1/volumes/"+id, alice, map[string]any{"size_mb": 4096})
	expect(t, grown.status, http.StatusOK, grown.body)
	e.reconcile()
	seen := e.GET("/v1/volumes/"+id, alice)
	expect(t, num(seen.get("size_mb")), 1024)
	expect(t, num(seen.get("capacity_mb")), 1024)
	expect(t, seen.get("phase").(string), "ready")
	if !strings.Contains(seen.get("status_message").(string), "does not allow expansion") {
		t.Fatalf("got %v", seen.body)
	}
	var billed int64
	e.scan(&billed, "SELECT sum(LEAST(size_mb, coalesce(capacity_mb, size_mb))) FROM volumes WHERE id = $1", id)
	expect(t, billed, int64(1024))
}
