package tests

import (
	"net/http"
	"strings"
	"testing"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
)

// kinds lists the kinds of a user's notifications, newest first, but those
// of templates, which setting the tests up has people told of.
func (e *env) kinds(h headers) []string {
	e.t.Helper()
	listed := e.GET("/v1/notifications", h)
	expect(e.t, listed.status, http.StatusOK, listed.body)
	var out []string
	for _, n := range listed.get("items").([]any) {
		if kind := n.(map[string]any)["kind"].(string); !strings.HasPrefix(kind, "template.") {
			out = append(out, kind)
		}
	}
	return out
}

// A worker silent for minutes is told to those who look after workers, once
// each time it goes silent, and its workspaces to whom they concern.
func TestWorkers_SilentWorkerToldOfOnce(t *testing.T) {
	e := setup(t)
	root, alice := e.admin(), e.alice()
	remote := e.enroll("remote", "ws.remote.example.org")
	e.workspace(alice, e.template(), map[string]any{"worker_id": remote.id})
	e.reconcile()
	remote.stop()
	e.exec("UPDATE workers SET seen_at = now() - interval '10 minutes' WHERE id = $1", remote.id)

	for range 2 {
		e.run("worker.mark_offline")
		e.run("workspace.mark_unreachable")
		e.work()
	}
	expect(t, len(e.kinds(root)), 1, e.kinds(root))
	expect(t, e.kinds(root)[0], "worker.offline")
	if kinds := e.kinds(alice); len(kinds) != 1 || kinds[0] != "workspace.unreachable" {
		t.Fatalf("got %v", kinds)
	}

	// Heard from again after it was told of, then silent anew, it is told of anew.
	e.exec("UPDATE workers SET offline_told_at = now() - interval '20 minutes', seen_at = now() - interval '10 minutes' WHERE id = $1", remote.id)
	e.run("worker.mark_offline")
	e.work()
	expect(t, len(e.kinds(root)), 2, e.kinds(root))
}

// What befalls a workspace whose creator is gone is told to its team's
// owners.
func TestWorkers_OwnersHearOfWorkspaceWhoseCreatorIsGone(t *testing.T) {
	extended(t)
	e := setup(t)
	root, alice := e.admin(), e.alice()
	e.serve("ws.example.org")
	bob := e.user("bob")
	team := e.team(alice, "lab", map[string]string{"bob": "member"})
	id := e.workspace(bob, e.template(), map[string]any{"team_id": team})["id"].(string)
	e.reconcile()
	bobID := e.GET("/v1/users/me", bob).get("id").(string)
	expect(t, e.DELETE("/v1/users/"+bobID, root).status, http.StatusNoContent)
	e.run("user.collect_deleted")
	e.run("team.collect_deleted")
	e.run("user.collect_deleted")
	var creator *string
	e.scan(&creator, "SELECT created_by::text FROM workspaces WHERE id = $1", id)
	if creator != nil {
		t.Fatal("the creator is not gone")
	}

	e.exec("UPDATE workspaces SET idle_timeout_s = 60, last_active_at = now() - interval '1 hour' WHERE id = $1", id)
	e.run("access.sweep_idle")
	e.work()
	if kinds := e.kinds(alice); len(kinds) == 0 || kinds[0] != "workspace.idle" {
		t.Fatalf("got %v", kinds)
	}
}

// A workspace that does not run within the start timeout, e.g. for want of
// room on its worker, is stopped, frees its quota, and its creator is told
// why, as its worker said.
func TestWorkers_WorkspaceNotStartingInTimeStopped(t *testing.T) {
	e := setup(t)
	alice := e.alice()
	e.driver.set(&workerv1.Observation{Phase: workerv1.Phase_PHASE_PENDING, Message: "0/3 nodes are available: insufficient nvidia.com/gpu"}, nil)
	id := e.workspace(alice, e.template(), nil)["id"].(string)
	e.reconcile()
	expect(t, e.GET("/v1/workspaces/"+id, alice).get("phase").(string), "starting")

	e.run("workspace.give_up_starting")
	expect(t, e.GET("/v1/workspaces/"+id, alice).get("desired").(string), "running")

	e.exec("UPDATE workspaces SET starting_at = now() - interval '1 hour' WHERE id = $1", id)
	e.run("workspace.give_up_starting")
	e.work()
	expect(t, e.GET("/v1/workspaces/"+id, alice).get("desired").(string), "stopped")
	listed := e.GET("/v1/notifications", alice)
	expect(t, listed.get("items", 0, "kind").(string), "workspace.unschedulable")
	expect(t, listed.get("items", 0, "params", "message").(string), "0/3 nodes are available: insufficient nvidia.com/gpu")
}

// A worker whose cluster no longer has room for what is meant to run on it,
// e.g. once nodes were taken out, says so on its page, and those who look
// after workers are told, once each time it comes to lack something.
func TestWorkers_LackingRoomToldOf(t *testing.T) {
	extended(t)
	e := setup(t)
	root, alice := e.admin(), e.alice()
	remote := e.enroll("remote", "ws.remote.example.org")
	e.workspace(alice, e.template(), map[string]any{"worker_id": remote.id})
	e.reconcile()
	expect(t, e.worker(remote.id).get("shortfall").(string), "")

	remote.stop()
	remote.mu.Lock()
	remote.inventory = &workerv1.Inventory{CpuM: 100, MemoryMb: 64, LargestCpuM: 100, LargestMemoryMb: 64}
	remote.mu.Unlock()
	_, stop := e.runAgent(remote.token, "remote", "ws.remote.example.org", remote.fakeCluster)
	defer stop()
	e.eventually("the worker says what it lacks", func() bool {
		return strings.Contains(e.worker(remote.id).get("shortfall").(string), "MiB requested of 64")
	})
	e.work()
	if kinds := e.kinds(root); len(kinds) != 1 || kinds[0] != "worker.short" {
		t.Fatalf("got %v", kinds)
	}
}
