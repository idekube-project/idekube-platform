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

func TestTemplates_ReviewedBeforeAnyoneRunsThem(t *testing.T) {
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
func TestTemplates_ReviewerDoesNotApproveOwnTemplate(t *testing.T) {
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

func TestTemplates_CheckedAndKeepUnknownFields(t *testing.T) {
	extended(t)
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

func TestTemplates_AcceleratorsComeFromWhatTemplateOffers(t *testing.T) {
	extended(t)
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

func TestTemplates_TeamTakesItsTemplatesAlong(t *testing.T) {
	extended(t)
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
func TestTemplates_MoveBetweenTeamsAndPlatform(t *testing.T) {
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

func TestTemplates_RootTasksRequireReviewAndEmitWarning(t *testing.T) {
	e := setup(t)
	root, alice := e.admin(), e.alice()
	src := `name: root-course
image: nginx
health: ""
resources: {cpu: 500m, memory: 512Mi, storage: 1Gi}
tasks:
  - name: system-setup
    root: true
    init: mkdir -p /etc/idekube
`
	checked := e.POST("/v1/template-language/check", alice, map[string]any{"source": src})
	expect(t, checked.status, http.StatusOK, checked.body)
	expect(t, checked.get("problems", 0, "path").(string), "tasks.0.root")
	expect(t, checked.get("problems", 0, "severity").(string), "warning")
	expect(t, checked.get("spec", "tasks", 0, "root").(bool), true)

	created := e.POST("/v1/templates", alice, map[string]any{"source": src})
	expect(t, created.status, http.StatusCreated, created.body)
	id := created.get("id").(string)

	// Unapproved draft with root tasks cannot be launched.
	expect(t, e.POST("/v1/workspaces", alice, map[string]any{"name": "blocked", "template_id": id}).get("code").(string),
		"template_unavailable")

	expect(t, e.POST("/v1/templates/"+id+"/revisions/1/submit", alice, nil).status, http.StatusOK)
	approved := e.POST("/v1/templates/"+id+"/revisions/1/approve", root, map[string]any{"note": "reviewed root init"})
	expect(t, approved.status, http.StatusOK, approved.body)
	expect(t, approved.get("published", "spec", "tasks", 0, "root").(bool), true)
}

// POST /v1/templates and PUT /v1/templates/{id}/draft with submit=true persist
// and submit a revision atomically in one transaction, returning open.status ==
// "pending" and rolling back completely on validation or review-state errors.
func TestTemplates_AtomicCreateAndDraftSubmit(t *testing.T) {
	e := setup(t)
	root, alice := e.admin(), e.alice()

	// 1. POST /v1/templates with submit=true creates and submits revision 1 atomically.
	created := e.POST("/v1/templates", alice, map[string]any{"source": tinyTemplate, "submit": true})
	expect(t, created.status, http.StatusCreated, created.body)
	id := created.get("id").(string)
	expect(t, num(created.get("open", "number")), 1)
	expect(t, created.get("open", "status"), any("pending"))
	if created.get("open", "submitted_at") == nil {
		t.Fatalf("expected submitted_at to be populated on atomic create+submit: %v", created.body)
	}
	if created.get("published") != nil {
		t.Fatalf("expected nothing published before review: %v", created.body)
	}
	expect(t, num(e.GET("/v1/templates?scope=review", root).get("total")), 1)

	createAudit := e.GET("/v1/audit?action=template.create", root)
	expect(t, num(createAudit.get("total")), 1)
	expect(t, createAudit.get("items", 0, "target"), any(id))
	submitAudit := e.GET("/v1/audit?action=template.submit", root)
	expect(t, num(submitAudit.get("total")), 1)
	expect(t, submitAudit.get("items", 0, "target"), any(id))
	expect(t, num(submitAudit.get("items", 0, "detail", "revision")), 1)
	expect(t, submitAudit.get("items", 0, "detail", "name"), any("tiny"))

	// 2. Invalid POST /v1/templates with submit=true creates nothing and writes no audit entry.
	auditBefore := e.audited()
	badCreate := e.POST("/v1/templates", alice, map[string]any{"source": "name: broken\n", "submit": true})
	expect(t, badCreate.status, http.StatusUnprocessableEntity, badCreate.body)
	expect(t, badCreate.get("code"), any("invalid_template"))
	expect(t, e.audited(), auditBefore)
	expect(t, num(e.GET("/v1/templates?scope=all", root).get("total")), 1)

	base := "/v1/templates/" + id

	// 3. PUT /draft with submit=true while revision 1 is pending fails 409 under_review with zero side effects.
	auditBefore = e.audited()
	v2 := strings.Replace(strings.Replace(tinyTemplate, "name: tiny", "name: tiny-v2", 1), "nginx", "nginx:1.27", 1)
	blocked := e.PUT(base+"/draft", alice, map[string]any{"source": v2, "submit": true})
	expect(t, blocked.status, http.StatusConflict, blocked.body)
	expect(t, blocked.get("code"), any("under_review"))
	expect(t, e.audited(), auditBefore)
	stillPending := e.GET(base, alice)
	expect(t, num(stillPending.get("open", "number")), 1)
	expect(t, stillPending.get("open", "status"), any("pending"))
	expect(t, stillPending.get("open", "source"), any(tinyTemplate))
	expect(t, len(e.GET(base+"/revisions", alice).body.([]any)), 1)

	// 4. Approve rev 1; invalid PUT /draft with submit=true leaves no partial draft behind.
	expect(t, e.POST(base+"/revisions/1/approve", root, map[string]any{"note": "ok"}).status, http.StatusOK)
	auditBefore = e.audited()
	badDraft := e.PUT(base+"/draft", alice, map[string]any{"source": "name: bad\n", "submit": true})
	expect(t, badDraft.status, http.StatusUnprocessableEntity, badDraft.body)
	expect(t, badDraft.get("code"), any("invalid_template"))
	expect(t, e.audited(), auditBefore)
	afterBad := e.GET(base, alice)
	if afterBad.get("open") != nil {
		t.Fatalf("invalid PUT /draft {submit:true} left behind open draft: %v", afterBad.body)
	}
	expect(t, len(e.GET(base+"/revisions", alice).body.([]any)), 1)

	// 5. PUT /draft with submit=true when no open revision exists creates and submits revision 2 atomically.
	sub2 := e.PUT(base+"/draft", alice, map[string]any{"source": v2, "submit": true})
	expect(t, sub2.status, http.StatusOK, sub2.body)
	expect(t, num(sub2.get("open", "number")), 2)
	expect(t, sub2.get("open", "status"), any("pending"))
	if sub2.get("open", "submitted_at") == nil {
		t.Fatalf("expected submitted_at on atomic PUT /draft {submit:true}: %v", sub2.body)
	}
	expect(t, sub2.get("open", "spec", "image"), any("nginx:1.27"))
	submitAudit = e.GET("/v1/audit?action=template.submit", root)
	expect(t, num(submitAudit.get("total")), 2)
	expect(t, num(submitAudit.get("items", 0, "detail", "revision")), 2)
	expect(t, submitAudit.get("items", 0, "detail", "name"), any("tiny-v2"))

	// 6. Updating an existing draft with submit=true transitions it atomically; invalid submit=true leaves the draft untouched.
	expect(t, e.POST(base+"/revisions/2/withdraw", alice, nil).status, http.StatusOK)
	draft3 := strings.Replace(v2, "500m", "750m", 1)
	saved3 := e.PUT(base+"/draft", alice, map[string]any{"source": draft3})
	expect(t, saved3.status, http.StatusOK, saved3.body)
	expect(t, num(saved3.get("open", "number")), 3)
	expect(t, saved3.get("open", "status"), any("draft"))

	auditBefore = e.audited()
	badUpdate := e.PUT(base+"/draft", alice, map[string]any{"source": "name: broken\n", "submit": true})
	expect(t, badUpdate.status, http.StatusUnprocessableEntity, badUpdate.body)
	expect(t, badUpdate.get("code"), any("invalid_template"))
	expect(t, e.audited(), auditBefore)
	untouched := e.GET(base, alice)
	expect(t, num(untouched.get("open", "number")), 3)
	expect(t, untouched.get("open", "status"), any("draft"))
	expect(t, untouched.get("open", "source"), any(draft3))

	draft3Final := strings.Replace(draft3, "name: tiny-v2", "name: tiny-v3", 1)
	sub3 := e.PUT(base+"/draft", alice, map[string]any{"source": draft3Final, "submit": true})
	expect(t, sub3.status, http.StatusOK, sub3.body)
	expect(t, num(sub3.get("open", "number")), 3)
	expect(t, sub3.get("open", "status"), any("pending"))
	expect(t, sub3.get("open", "source"), any(draft3Final))
	submitAudit = e.GET("/v1/audit?action=template.submit", root)
	expect(t, num(submitAudit.get("total")), 3)
	expect(t, num(submitAudit.get("items", 0, "detail", "revision")), 3)
	expect(t, submitAudit.get("items", 0, "detail", "name"), any("tiny-v3"))

	// 7. Standalone POST /revisions/{number}/submit remains backward-compatible.
	expect(t, e.POST(base+"/revisions/3/withdraw", alice, nil).status, http.StatusOK)
	expect(t, e.PUT(base+"/draft", alice, map[string]any{"source": draft3Final}).get("open", "status"), any("draft"))
	standalone := e.POST(base+"/revisions/4/submit", alice, nil)
	expect(t, standalone.status, http.StatusOK, standalone.body)
	expect(t, num(standalone.get("open", "number")), 4)
	expect(t, standalone.get("open", "status"), any("pending"))
}
