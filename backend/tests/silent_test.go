package tests

import (
	"net/http"
	"strings"
	"testing"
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
func TestASilentWorkerIsToldOfOnce(t *testing.T) {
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
func TestTheOwnersHearOfAWorkspaceWhoseCreatorIsGone(t *testing.T) {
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
