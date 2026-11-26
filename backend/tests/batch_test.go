package tests

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/idekube-project/idekube-platform/backend/core/jobs"
)

// Volumes, templates and teams are acted on many at once, each as alone:
// what one cannot do is said of it and leaves the others done.
func TestWorkspaces_ManyActedOnAtOnce(t *testing.T) {
	extended(t)
	e := setup(t)
	root, alice, bob := e.admin(), e.alice(), e.user("bob")

	mine := e.POST("/v1/volumes", alice, map[string]any{"name": "a", "size_mb": 64}).get("id").(string)
	also := e.POST("/v1/volumes", alice, map[string]any{"name": "b", "size_mb": 64}).get("id").(string)
	theirs := e.POST("/v1/volumes", bob, map[string]any{"name": "c", "size_mb": 64}).get("id").(string)
	done := e.POST("/v1/volumes/batch", alice, map[string]any{"ids": []string{mine, theirs, also}, "action": "delete"})
	expect(t, done.status, http.StatusOK, done.body)
	expect(t, len(done.get("succeeded").([]any)), 2)
	expect(t, done.get("failed", theirs, "code"), "not_found")
	expect(t, e.GET("/v1/volumes/"+theirs, bob).status, http.StatusOK)

	one := e.publish(root, strings.Replace(coderTemplate, "name: ", "name: one-", 1), "public")
	two := e.publish(root, strings.Replace(coderTemplate, "name: ", "name: two-", 1), "public")
	disabled := e.POST("/v1/templates/batch", root, map[string]any{"ids": []string{one, two}, "action": "disable"})
	expect(t, len(disabled.get("succeeded").([]any)), 2, disabled.body)
	expect(t, e.GET("/v1/templates/"+one, root).get("enabled").(bool), false)
	expect(t, len(e.POST("/v1/templates/batch", root, map[string]any{"ids": []string{one, two}, "action": "delete"}).get("succeeded").([]any)), 2)

	lab, club := e.team(alice, "lab", nil), e.team(bob, "club", nil)
	gone := e.POST("/v1/teams/batch", alice, map[string]any{"ids": []string{lab, club}, "action": "delete"})
	expect(t, gone.get("succeeded", 0).(string), lab, gone.body)
	expect(t, gone.get("failed", club, "code"), "not_found")
}

// Workers and jobs are found by what is typed.
func TestOps_WorkersAndJobsSearched(t *testing.T) {
	e := setup(t)
	root := e.admin()
	expect(t, len(e.GET("/v1/workers?q=LOC", root).body.([]any)), 1)
	expect(t, len(e.GET("/v1/workers?q=nowhere", root).body.([]any)), 0)
	id := e.enqueue("audit.prune", nil, jobs.Options{})
	expect(t, num(e.GET("/v1/jobs?q=AUDIT.PR", root).get("total")), 1)
	expect(t, e.GET(fmt.Sprintf("/v1/jobs?q=%d", id), root).get("items", 0, "kind").(string), "audit.prune")
	expect(t, num(e.GET("/v1/jobs?q=no-such-kind", root).get("total")), 0)
}
