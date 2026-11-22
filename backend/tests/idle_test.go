package tests

import (
	"net/http"
	"testing"
)

// The platform says how long workspaces may stay idle, and how much longer
// a team's admins may let theirs; a team's admins set its own default and
// most within that, and a most lowered stops what idled past it.
func TestTeamsSetHowLongTheirWorkspacesMayIdleWithinThePlatformsCeiling(t *testing.T) {
	e := setup(t)
	alice, bob := e.alice(), e.user("bob")
	template := e.template()
	e.configure("workspaces", map[string]any{
		"idle_timeout_s": 3600, "idle_timeout_max_s": 7200, "team_idle_timeout_max_s": 86400, "start_timeout_s": 900,
	})
	lab := e.team(alice, "lab", map[string]string{"bob": "member"})

	for _, idle := range []int{0, 7201} {
		refused := e.POST("/v1/workspaces", bob, map[string]any{"name": "long", "template_id": template, "team_id": lab, "idle_timeout_s": idle})
		expect(t, refused.status, http.StatusUnprocessableEntity, refused.body)
		expect(t, refused.get("code").(string), "idle_timeout_too_long")
	}
	limits := e.GET("/v1/teams/"+lab+"/idle", bob)
	expect(t, num(limits.get("max_s")), 7200)
	expect(t, num(limits.get("ceiling_s")), 86400)

	// Only its admins raise it, and no further than the ceiling.
	expect(t, e.PUT("/v1/teams/"+lab+"/idle", bob, map[string]any{"idle_timeout_max_s": 86400}).status, http.StatusForbidden)
	past := e.PUT("/v1/teams/"+lab+"/idle", alice, map[string]any{"idle_timeout_max_s": 0})
	expect(t, past.get("code").(string), "idle_limit_too_long")
	raised := e.PUT("/v1/teams/"+lab+"/idle", alice, map[string]any{"idle_timeout_s": 14400, "idle_timeout_max_s": 86400})
	expect(t, raised.status, http.StatusOK, raised.body)
	expect(t, num(raised.get("default_s")), 14400)

	ws := e.workspace(bob, template, map[string]any{"team_id": lab})
	expect(t, num(ws["idle_timeout_s"]), 14400)
	long := e.workspace(bob, template, map[string]any{"team_id": lab, "idle_timeout_s": 86400})
	id := long["id"].(string)
	// The personal team still has the platform's, which its owner cannot raise.
	expect(t, num(e.workspace(bob, template, nil)["idle_timeout_s"]), 3600)
	expect(t, e.PUT("/v1/teams/"+e.personal(bob)+"/idle", bob, map[string]any{"idle_timeout_max_s": 86400}).status,
		http.StatusForbidden)

	// Lowered, it holds for what runs at once.
	e.serve("ws.example.org")
	e.reconcile()
	e.exec("UPDATE workspaces SET last_active_at = now() - interval '2 hours' WHERE id = $1", id)
	e.run("access.sweep_idle")
	expect(t, e.GET("/v1/workspaces/"+id, bob).get("desired").(string), "running")
	expect(t, e.PUT("/v1/teams/"+lab+"/idle", alice, map[string]any{"idle_timeout_max_s": 3600}).status, http.StatusOK)
	e.run("access.sweep_idle")
	expect(t, e.GET("/v1/workspaces/"+id, bob).get("desired").(string), "stopped")
}
