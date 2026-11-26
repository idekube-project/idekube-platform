package tests

import (
	"net/http"
	"testing"
)

func TestAuth_ImpersonationActsAsAccountAndRecordedAsBoth(t *testing.T) {
	e := setup(t)
	admin := e.admin()
	alice := e.user("alice")
	id := e.GET("/v1/users/me", alice).get("id").(string)

	// Only after confirming who one is.
	r := e.POST("/v1/users/"+id+"/impersonate", admin, nil)
	expect(t, r.status, http.StatusForbidden, r.body)
	expect(t, r.get("code"), "reauth_required")
	e.confirm(admin, "admin-password")
	tokens := e.POST("/v1/users/"+id+"/impersonate", admin, nil)
	expect(t, tokens.status, http.StatusOK, tokens.body)
	as := headers{"Authorization": "Bearer " + tokens.get("access_token").(string)}

	me := e.GET("/v1/users/me", as)
	expect(t, me.get("username"), "alice")
	expect(t, me.get("impersonator", "username"), "admin")
	expect(t, me.get("permissions", 0), e.GET("/v1/users/me", alice).get("permissions", 0))

	created := e.POST("/v1/teams", as, map[string]any{"name": "Acted"})
	expect(t, created.status, http.StatusCreated, created.body)
	var recorded string
	e.scan(&recorded, `SELECT actor_name || ' by ' || impersonator_name FROM audit_logs
		WHERE action = 'team.create' ORDER BY id DESC LIMIT 1`)
	expect(t, recorded, "alice by admin")
	audits := e.GET("/v1/audit?q=admin&action=auth.impersonate", admin)
	expect(t, audits.get("items", 0, "target"), any(id))

	// What only alice may do, no one acting as her does.
	for _, call := range []response{
		e.POST("/v1/users/me/tokens", as, map[string]any{"name": "mine"}),
		e.PATCH("/v1/users/me", as, map[string]any{"email": "taken@example.test"}),
		e.POST("/v1/auth/confirm", as, map[string]any{"method": "password", "password": "alice-password"}),
		e.GET("/v1/auth/confirm", as),
		e.DELETE("/v1/users/me/sessions", as),
	} {
		expect(t, call.status, http.StatusForbidden, call.body)
		expect(t, call.get("code"), "impersonating")
	}

	// Refreshing keeps who acts.
	refreshed := e.POST("/v1/auth/refresh", nil, map[string]any{"refresh_token": tokens.get("refresh_token")})
	expect(t, refreshed.status, http.StatusOK, refreshed.body)
	again := headers{"Authorization": "Bearer " + refreshed.get("access_token").(string)}
	expect(t, e.GET("/v1/users/me", again).get("impersonator", "username"), "admin")
}

func TestAuth_ImpersonationNeedsEveryPermissionOfAccount(t *testing.T) {
	e := setup(t)
	admin := e.admin()
	role := e.POST("/v1/roles", admin, map[string]any{"name": "helper", "permissions": []string{"user:impersonate", "user:read"}})
	expect(t, role.status, http.StatusCreated, role.body)
	made := e.POST("/v1/users", admin, map[string]any{"username": "bob", "password": "bob-password", "roles": []string{"user", "helper"}})
	expect(t, made.status, http.StatusCreated, made.body)
	bob := e.login("bob", "bob-password")
	e.confirm(bob, "bob-password")
	alice := e.user("alice")
	aliceID := e.GET("/v1/users/me", alice).get("id").(string)
	adminID := e.GET("/v1/users/me", admin).get("id").(string)
	bobID := e.GET("/v1/users/me", bob).get("id").(string)

	beyond := e.POST("/v1/users/"+adminID+"/impersonate", bob, nil)
	expect(t, beyond.status, http.StatusForbidden, beyond.body)
	expect(t, beyond.get("code"), "impersonation_beyond")
	expect(t, e.POST("/v1/users/"+bobID+"/impersonate", bob, nil).status, http.StatusUnprocessableEntity)
	expect(t, e.POST("/v1/users/"+aliceID+"/impersonate", alice, nil).status, http.StatusForbidden)

	tokens := e.POST("/v1/users/"+aliceID+"/impersonate", bob, nil)
	expect(t, tokens.status, http.StatusOK, tokens.body)
	as := headers{"Authorization": "Bearer " + tokens.get("access_token").(string)}
	// Acting as someone, one does not act as a third.
	expect(t, e.POST("/v1/users/"+bobID+"/impersonate", as, nil).status, http.StatusForbidden)

	// Once bob may no longer, the session ends at its next refresh.
	demoted := e.PATCH("/v1/users/"+bobID, admin, map[string]any{"roles": []string{"user"}})
	expect(t, demoted.status, http.StatusOK, demoted.body)
	refreshed := e.POST("/v1/auth/refresh", nil, map[string]any{"refresh_token": tokens.get("refresh_token")})
	expect(t, refreshed.status, http.StatusUnauthorized, refreshed.body)
}
