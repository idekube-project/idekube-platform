package tests

import (
	"net/http"
	"strings"
	"testing"
)

// revise publishes the next revision of a template, its image changed.
func (e *env) revise(id string, number int, image string) {
	e.t.Helper()
	root := e.admin()
	base := "/v1/templates/" + id
	source := strings.Replace(coderTemplate, "idekube-container-coder:latest", image, 1)
	drafted := e.PUT(base+"/draft", root, map[string]any{"source": source})
	expect(e.t, drafted.status, http.StatusOK, drafted.body)
	revision := base + "/revisions/" + string(rune('0'+number)) + "/"
	expect(e.t, e.POST(revision+"submit", root, nil).status, http.StatusOK)
	approved := e.POST(revision+"approve", root, map[string]any{})
	expect(e.t, approved.status, http.StatusOK, approved.body)
}

// A workspace takes the revision its template publishes when it starts,
// unless its people turned that off; one its template's people require is
// taken all the same, and at once by the running ones when they ask.
func TestAWorkspaceTakesItsTemplatesRevisionAsItsPeopleChose(t *testing.T) {
	e := setup(t)
	alice := e.alice()
	template := e.template()
	follows := e.workspace(alice, template, map[string]any{"name": "follows"})["id"].(string)
	pinned := e.workspace(alice, template, map[string]any{"name": "pinned"})["id"].(string)
	running := e.workspace(alice, template, map[string]any{"name": "running"})["id"].(string)
	e.reconcile()
	for _, id := range []string{follows, pinned} {
		expect(t, e.POST("/v1/workspaces/"+id+"/stop", alice, nil).status, http.StatusOK)
	}
	expect(t, e.PATCH("/v1/workspaces/"+pinned, alice, map[string]any{"auto_upgrade": false}).status, http.StatusOK)
	e.reconcile()

	e.revise(template, 2, "idekube-container-coder:next")
	seen := e.GET("/v1/workspaces/"+pinned, alice)
	expect(t, num(seen.get("template_revision")), 1)
	expect(t, num(seen.get("latest_revision")), 2)
	for _, id := range []string{follows, pinned} {
		expect(t, e.POST("/v1/workspaces/"+id+"/start", alice, nil).status, http.StatusOK)
	}
	expect(t, num(e.GET("/v1/workspaces/"+follows, alice).get("template_revision")), 2)
	expect(t, num(e.GET("/v1/workspaces/"+pinned, alice).get("template_revision")), 1)

	// Required, it is taken whatever they chose; the running one restarts on it.
	// Only its people may; to anyone else it is none of theirs to see.
	expect(t, e.POST("/v1/templates/"+template+"/require", alice, map[string]any{}).status, http.StatusNotFound)
	required := e.POST("/v1/templates/"+template+"/require", e.admin(), map[string]any{"restart": true})
	expect(t, required.status, http.StatusOK, required.body)
	expect(t, num(required.get("revision")), 2)
	expect(t, num(required.get("restarted")), 2)
	e.reconcile()
	for _, id := range []string{pinned, running} {
		seen := e.GET("/v1/workspaces/"+id, alice)
		expect(t, num(seen.get("template_revision")), 2, id)
		expect(t, seen.get("required_revision"), nil, id)
	}
	if spec := e.driver.workspace(pinned); spec == nil || !strings.Contains(spec.Image, "coder:next") {
		t.Fatalf("got %v", spec)
	}
	expect(t, e.GET("/v1/workspaces/"+pinned, alice).get("auto_upgrade").(bool), false)
	e.work()
	if kinds := e.kinds(alice); len(kinds) == 0 || kinds[0] != "workspace.revision_required" {
		t.Fatalf("got %v", kinds)
	}
}
