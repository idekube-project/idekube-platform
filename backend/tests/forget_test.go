package tests

import (
	"encoding/json"
	"net/http"
	"testing"
)

// What was deleted on a worker that is gone waits for it forever, and with
// it the account it was deleted with: an administrator sees it on the
// worker's page and forgets it, one at a time, once the worker is silent.
func TestWorkers_WhatWaitsForGoneWorkerForgottenOneAtATime(t *testing.T) {
	extended(t)
	e := setup(t)
	root := e.admin()
	remote := e.enroll("remote", "ws.remote.example.org")
	bob := e.user("bob")
	id := e.workspace(bob, e.template(), map[string]any{"worker_id": remote.id})["id"].(string)
	e.reconcile()
	home := e.homeOf(bob, id)

	remote.stop()
	bobID := e.GET("/v1/users/me", bob).get("id").(string)
	expect(t, e.DELETE("/v1/users/"+bobID, root).status, http.StatusNoContent)
	e.reconcile()
	e.run("user.collect_deleted")
	deleting := e.GET("/v1/users?status=deleting", root)
	expect(t, deleting.get("total").(json.Number).String(), "1", deleting.body)

	waiting := e.GET("/v1/workers/"+remote.id+"/removing", root)
	expect(t, waiting.status, http.StatusOK, waiting.body)
	// The workspace, and its home volume deleted with it.
	expect(t, len(waiting.body.([]any)), 2, waiting.body)
	expect(t, waiting.get(0, "id").(string), home)
	expect(t, waiting.get(1, "id").(string), id)

	// While the worker may still be heard from, it removes what is deleted.
	refused := e.POST("/v1/workers/"+remote.id+"/forget", root, map[string]any{"kind": "workspace", "id": id})
	expect(t, refused.status, http.StatusConflict, refused.body)
	expect(t, refused.get("code").(string), "worker_heard")

	e.exec("UPDATE workers SET seen_at = now() - interval '10 minutes' WHERE id = $1", remote.id)
	expect(t, e.POST("/v1/workers/"+remote.id+"/forget", root, map[string]any{"kind": "workspace", "id": "nope"}).status,
		http.StatusConflict)
	forgot := e.POST("/v1/workers/"+remote.id+"/forget", root, map[string]any{"kind": "workspace", "id": id})
	expect(t, forgot.status, http.StatusNoContent, forgot.body)

	forgot = e.POST("/v1/workers/"+remote.id+"/forget", root, map[string]any{"kind": "volume", "id": home})
	expect(t, forgot.status, http.StatusNoContent, forgot.body)

	expect(t, len(e.GET("/v1/workers/"+remote.id+"/removing", root).body.([]any)), 0)
	e.run("team.collect_deleted")
	e.run("user.collect_deleted")
	expect(t, e.GET("/v1/users?status=deleting", root).get("total").(json.Number).String(), "0")
	expect(t, e.GET("/v1/audit?action=workspace.forget", root).get("total").(json.Number).String(), "1")
	expect(t, e.GET("/v1/audit?action=volume.forget", root).get("total").(json.Number).String(), "1")
}
