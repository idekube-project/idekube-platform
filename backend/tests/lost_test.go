package tests

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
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
func TestALostVolumeIsNotMadeAgainEmpty(t *testing.T) {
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
