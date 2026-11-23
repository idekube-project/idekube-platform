package tests

import (
	"net/http"
	"strings"
	"testing"
)

const tinyTemplate = `name: tiny
image: nginx
health: ""
resources: {cpu: 500m, memory: 512Mi, storage: 1Gi}
`

func TestTemplatesAreReviewedBeforeAnyoneRunsThem(t *testing.T) {
	e := setup(t)
	root, alice, bob := e.admin(), e.alice(), e.user("bob")
	created := e.POST("/v1/templates", alice, map[string]any{"source": tinyTemplate})
	expect(t, created.status, http.StatusCreated, created.body)
	id := created.get("id").(string)
	expect(t, created.get("open", "status").(string), "draft")
	expect(t, created.get("writable").(bool), true)
	if created.get("published") != nil {
		t.Fatal("nothing is published before a review")
	}
	base := "/v1/templates/" + id

	// Unreviewed, it runs nowhere and only its team sees it.
	expect(t, e.POST("/v1/workspaces", alice, map[string]any{"name": "dev", "template_id": id}).get("code").(string),
		"template_unavailable")
	expect(t, e.GET(base, bob).status, http.StatusNotFound)
	expect(t, num(e.GET("/v1/templates", alice).get("total")), 0)

	expect(t, e.POST(base+"/revisions/1/submit", alice, nil).get("open", "status").(string), "pending")
	expect(t, e.PUT(base+"/draft", alice, map[string]any{"source": tinyTemplate}).get("code").(string), "under_review")
	expect(t, e.POST(base+"/revisions/1/approve", alice, map[string]any{}).status, http.StatusForbidden)
	expect(t, num(e.GET("/v1/templates?scope=review", root).get("total")), 1)
	expect(t, e.GET("/v1/templates?scope=review", alice).status, http.StatusForbidden)

	expect(t, e.POST(base+"/revisions/1/reject", root, map[string]any{}).status, http.StatusUnprocessableEntity)
	rejected := e.POST(base+"/revisions/1/reject", root, map[string]any{"note": "use a pinned image"})
	expect(t, rejected.status, http.StatusOK, rejected.body)
	if rejected.get("open") != nil {
		t.Fatal("a rejected revision is closed")
	}

	revised := strings.Replace(tinyTemplate, "nginx", "nginx:1.27", 1)
	expect(t, num(e.PUT(base+"/draft", alice, map[string]any{"source": revised}).get("open", "number")), 2)
	expect(t, e.POST(base+"/revisions/2/submit", alice, nil).status, http.StatusOK)
	approved := e.POST(base+"/revisions/2/approve", root, map[string]any{"note": "fine"})
	expect(t, approved.status, http.StatusOK, approved.body)
	expect(t, num(approved.get("published", "number")), 2)
	expect(t, approved.get("published", "spec", "image").(string), "nginx:1.27")
	expect(t, approved.get("published", "reviewer_name").(string), "admin")

	// Published to its team: alice runs it, bob still does not see it.
	ws := e.workspace(alice, id, nil)
	expect(t, num(ws["template_revision"]), 2)
	expect(t, e.GET(base, bob).status, http.StatusNotFound)
	expect(t, e.PATCH(base, alice, map[string]any{"visibility": "public"}).status, http.StatusForbidden)
	expect(t, e.PATCH(base, root, map[string]any{"visibility": "public"}).status, http.StatusOK)
	expect(t, num(e.GET("/v1/templates", bob).get("total")), 1)
	if e.GET(base, bob).get("open") != nil || e.GET(base+"/revisions", bob).status != http.StatusNotFound {
		t.Fatal("outside its team, a template shows only what it publishes")
	}
	e.workspace(bob, id, nil)

	// A workspace picks up the next approved revision when it starts.
	e.PUT(base+"/draft", alice, map[string]any{"source": strings.Replace(revised, "500m", "750m", 1)})
	e.POST(base+"/revisions/3/submit", alice, nil)
	e.POST(base+"/revisions/3/approve", root, map[string]any{})
	wsID := ws["id"].(string)
	e.reconcile()
	e.POST("/v1/workspaces/"+wsID+"/stop", alice, nil)
	e.reconcile()
	started := e.POST("/v1/workspaces/"+wsID+"/start", alice, nil)
	expect(t, num(started.get("template_revision")), 3)

	// A withdrawn revision stays as it was submitted; the next change is a new draft.
	e.PUT(base+"/draft", alice, map[string]any{"source": revised})
	e.POST(base+"/revisions/4/submit", alice, nil)
	expect(t, e.POST(base+"/revisions/4/withdraw", alice, nil).status, http.StatusOK)
	expect(t, e.POST(base+"/revisions/4/approve", root, map[string]any{}).get("code").(string), "revision_withdrawn")
	expect(t, num(e.PUT(base+"/draft", alice, map[string]any{"source": revised}).get("open", "number")), 5)
	expect(t, e.DELETE(base+"/draft", alice).get("open"), nil)
	history := e.GET(base+"/revisions", alice).body.([]any)
	statuses := []string{}
	for _, r := range history {
		statuses = append(statuses, r.(map[string]any)["status"].(string))
	}
	expect(t, strings.Join(statuses, ","), "withdrawn,approved,approved,rejected")
	expect(t, num(e.GET(base, alice).get("published", "number")), 3)
}

// A reviewer writes templates as anyone does, and another reviewer lets
// them in; an administrator, who manages every template, approves their own.
func TestAReviewerDoesNotApproveTheirOwnTemplate(t *testing.T) {
	e := setup(t)
	root := e.admin()
	made := func(h headers, name string) string {
		created := e.POST("/v1/templates", h, map[string]any{"source": strings.Replace(tinyTemplate, "name: tiny", "name: "+name, 1)})
		expect(t, created.status, http.StatusCreated, created.body)
		id := created.get("id").(string)
		expect(t, e.POST("/v1/templates/"+id+"/revisions/1/submit", h, nil).status, http.StatusOK)
		return "/v1/templates/" + id + "/revisions/1/approve"
	}
	for _, name := range []string{"rita", "ross"} {
		expect(t, e.POST("/v1/users", root, map[string]any{
			"username": name, "password": name + "-password", "roles": []string{"user", "template_reviewer"},
		}).status, http.StatusCreated)
	}
	rita, ross := e.login("rita", "rita-password"), e.login("ross", "ross-password")
	own := made(rita, "ritas")
	refused := e.POST(own, rita, map[string]any{})
	expect(t, refused.get("code"), "own_revision", refused.body)
	expect(t, e.POST(own, ross, map[string]any{}).status, http.StatusOK)
	expect(t, e.POST(made(root, "roots"), root, map[string]any{}).status, http.StatusOK)
}

func TestTemplatesAreCheckedAndKeepUnknownFields(t *testing.T) {
	e := setup(t)
	root, alice := e.admin(), e.alice()
	checked := e.POST("/v1/template-language/check", alice, map[string]any{"source": "name: x\nimage: nginx\nport: high\nwhat: 1\n"})
	expect(t, checked.status, http.StatusOK, checked.body)
	expect(t, checked.get("problems", 0, "path").(string), "port")
	expect(t, num(checked.get("problems", 0, "line")), 3)
	expect(t, checked.get("problems", 1, "severity").(string), "warning")
	if checked.get("spec") != nil {
		t.Error("a document with errors has no spec")
	}
	refused := e.POST("/v1/templates", alice, map[string]any{"source": "name: x\n"})
	expect(t, refused.get("code").(string), "invalid_template")

	id := e.template()
	published := e.GET("/v1/templates/"+id, alice)
	if !strings.Contains(published.get("published", "source").(string), "x-plugin: {anything: true}") {
		t.Error("the document is kept as written")
	}
	language := e.GET("/v1/template-language", alice)
	expect(t, language.get("accelerators", 0, "name").(string), "nvidia")
	if len(language.get("examples").([]any)) < 5 {
		t.Error("examples to start from")
	}

	e.PATCH("/v1/templates/"+id, root, map[string]any{"enabled": false})
	expect(t, num(e.GET("/v1/templates", alice).get("total")), 0)
	expect(t, e.POST("/v1/workspaces", alice, map[string]any{"name": "dev", "template_id": id}).status, http.StatusNotFound)
}

func TestAWorkspaceAcceptsTheSSHKeysOfItsCreator(t *testing.T) {
	e := setup(t)
	alice := e.alice()
	key := "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl"
	e.confirm(alice, "alice-password")
	expect(t, e.POST("/v1/users/me/ssh-keys", alice, map[string]any{"public_key": key}).status, http.StatusCreated)
	e.serve("ws.example.org")
	ws := e.workspace(alice, e.template(), nil)
	expect(t, ws["endpoints"].([]any)[1].(map[string]any)["url"].(string), "https://"+ws["id"].(string)+".ws.example.org/ssh")
	e.reconcile()

	spec := e.driver.workspace(ws["id"].(string))
	cfg := e.sidecar(e.local, ws["id"].(string))
	expect(t, cfg.AuthorizedKeys, key+"\n")
	expect(t, strings.Join(spec.PublicPaths, ","), "/ssh")
	expect(t, spec.HealthPath, "/health")
}

func TestAcceleratorsComeFromWhatTheTemplateOffers(t *testing.T) {
	e := setup(t)
	root, alice := e.admin(), e.alice()
	plain := e.publish(root, tinyTemplate, "public")
	refused := e.POST("/v1/workspaces", alice, map[string]any{"name": "dev", "template_id": plain, "gpu": 1})
	expect(t, refused.status, http.StatusUnprocessableEntity, refused.body)

	gpu := e.publish(root, "name: gpu\nimage: nginx\nresources: {shm: 256Mi, accelerator: {class: nvidia}}\n", "public")
	quota := map[string]any{"workspaces": 5, "cpu_m": 8000, "memory_mb": 16384, "storage_mb": 102400, "gpu": 1}
	expect(t, e.PATCH("/v1/teams/"+e.personal(alice), root, map[string]any{"quota": quota}).status, http.StatusOK)
	ws := e.workspace(alice, gpu, nil)
	expect(t, num(ws["gpu"]), 1)
	expect(t, ws["accelerator"].(string), "nvidia")
	e.reconcile()
	spec := e.driver.workspace(ws["id"].(string))
	if spec.Accelerator.GetClass() != "nvidia" || spec.Accelerator.GetCount() != 1 || spec.ShmMb != 256 {
		t.Fatalf("got %v", spec)
	}

	// Once the class is no longer offered, the workspace no longer starts.
	id := ws["id"].(string)
	e.POST("/v1/workspaces/"+id+"/stop", alice, nil)
	expect(t, e.PATCH("/v1/settings/worker", root, map[string]any{"accelerators": []any{}}).status, http.StatusOK)
	expect(t, e.POST("/v1/workspaces/"+id+"/start", alice, nil).get("code").(string), "worker_unoffered")
}

func TestATeamTakesItsTemplatesAlong(t *testing.T) {
	e := setup(t)
	alice := e.alice()
	team := e.POST("/v1/teams", alice, map[string]any{"name": "course"})
	expect(t, team.status, http.StatusCreated, team.body)
	teamID := team.get("id").(string)
	created := e.POST("/v1/templates", alice, map[string]any{"source": tinyTemplate, "team_id": teamID})
	expect(t, created.status, http.StatusCreated, created.body)
	expect(t, num(e.GET("/v1/templates?scope=team&team_id="+teamID, alice).get("total")), 1)

	expect(t, e.DELETE("/v1/teams/"+teamID, alice).status, http.StatusNoContent)
	e.run("team.collect_deleted")
	expect(t, e.GET("/v1/templates/"+created.get("id").(string), e.admin()).status, http.StatusNotFound)
}

// Those who manage templates and teams move a template to another team, or
// to none, which makes it the platform's own: everyone may use it, and only
// they change it. Workspaces made from it are left as they are.
func TestTemplatesMoveBetweenTeamsAndThePlatform(t *testing.T) {
	e := setup(t)
	root, alice, bob := e.admin(), e.alice(), e.user("bob")
	id := e.publish(alice, "name: mine\nimage: nginx\nhealth: \"\"\nhome: \"\"\n", "team")
	ws := e.workspace(alice, id, nil)
	expect(t, e.GET("/v1/templates/"+id, bob).status, http.StatusNotFound)
	expect(t, e.POST("/v1/templates/"+id+"/move", alice, map[string]any{"team_id": nil}).status, http.StatusForbidden)

	global := e.POST("/v1/templates/"+id+"/move", root, map[string]any{"team_id": nil})
	expect(t, global.status, http.StatusOK, global.body)
	expect(t, global.get("team_id"), nil)
	expect(t, num(e.GET("/v1/templates?scope=global", root).get("total")), 1)
	e.workspace(bob, id, nil)
	// Its author no longer changes it; those who manage templates do.
	expect(t, e.GET("/v1/templates/"+id, alice).get("writable").(bool), false)
	expect(t, e.PATCH("/v1/templates/"+id, alice, map[string]any{"enabled": false}).status, http.StatusNotFound)
	made := e.POST("/v1/templates", root, map[string]any{"source": "name: platform\nimage: nginx\n", "global": true})
	expect(t, made.status, http.StatusCreated, made.body)
	expect(t, made.get("team_id"), nil)
	expect(t, e.POST("/v1/templates", alice, map[string]any{"source": "name: x\nimage: nginx\n", "global": true}).status, http.StatusForbidden)

	lab := e.team(root, "lab", nil)
	moved := e.POST("/v1/templates/"+id+"/move", root, map[string]any{"team_id": lab})
	expect(t, moved.get("team_name").(string), "lab")
	expect(t, e.GET("/v1/templates/"+id, bob).status, http.StatusNotFound)
	// What was made from it still starts.
	wsID := ws["id"].(string)
	expect(t, e.POST("/v1/workspaces/"+wsID+"/stop", alice, nil).status, http.StatusOK)
	expect(t, e.POST("/v1/workspaces/"+wsID+"/start", alice, nil).status, http.StatusOK)
}
