package tests

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/idekube-project/idekube-platform/backend/modules/team"
)

func (e *env) user(name string) headers {
	e.t.Helper()
	created := e.POST("/v1/users", e.admin(), map[string]any{"username": name, "password": name + "-password"})
	expect(e.t, created.status, http.StatusCreated, created.body)
	return e.login(name, name+"-password")
}

func (e *env) team(owner headers, name string, members map[string]string) string {
	e.t.Helper()
	created := e.POST("/v1/teams", owner, map[string]any{"name": name})
	expect(e.t, created.status, http.StatusCreated, created.body)
	id := created.get("id").(string)
	for username, role := range members {
		r := e.POST("/v1/teams/"+id+"/members", e.admin(), map[string]any{"username": username, "role": role})
		expect(e.t, r.status, http.StatusCreated, r.body)
	}
	return id
}

func TestTeams_MembersShareWhatTheTeamHolds(t *testing.T) {
	e := setup(t)
	alice, bob, carol, dave := e.alice(), e.user("bob"), e.user("carol"), e.user("dave")
	template := e.template()
	lab := e.team(alice, "lab", map[string]string{"bob": "member", "carol": "viewer"})

	ws := e.workspace(bob, template, map[string]any{"team_id": lab})
	id := ws["id"].(string)
	expect(t, ws["team_name"].(string), "lab")
	expect(t, ws["personal"].(bool), false)
	// Every member sees it; an outsider does not.
	expect(t, num(e.GET("/v1/workspaces?team_id="+lab, carol).get("total")), 1)
	expect(t, e.GET("/v1/workspaces/"+id, dave).status, http.StatusNotFound)
	// A viewer may not act on it, its creator and the team's owner may.
	expect(t, e.POST("/v1/workspaces/"+id+"/stop", carol, nil).status, http.StatusForbidden)
	expect(t, e.POST("/v1/workspaces/"+id+"/stop", alice, nil).status, http.StatusOK)
	expect(t, e.POST("/v1/workspaces/"+id+"/start", bob, nil).status, http.StatusOK)
	// Viewers cannot create anything, outsiders cannot even see the team.
	expect(t, e.POST("/v1/workspaces", carol, map[string]any{"name": "x", "template_id": template, "team_id": lab}).status,
		http.StatusForbidden)
	expect(t, e.POST("/v1/volumes", dave, map[string]any{"name": "x", "size_mb": 64, "team_id": lab}).status,
		http.StatusNotFound)
	// Another member's workspace is out of reach for a plain member.
	other := e.workspace(alice, template, map[string]any{"team_id": lab})["id"].(string)
	expect(t, e.POST("/v1/workspaces/"+other+"/stop", bob, nil).status, http.StatusForbidden)
}

func TestTeams_RolesAreGuarded(t *testing.T) {
	e := setup(t)
	alice, bob := e.alice(), e.user("bob")
	e.user("carol")
	lab := e.team(alice, "lab", map[string]string{"bob": "admin"})
	bobID := e.GET("/v1/users/me", bob).get("id").(string)
	aliceID := e.GET("/v1/users/me", alice).get("id").(string)

	// An admin cannot appoint owners nor touch one, and invites rather than adds.
	carolID := e.GET("/v1/teams/"+lab+"/candidates?q=car", bob).get(0, "id").(string)
	expect(t, e.POST("/v1/teams/"+lab+"/invitations", bob, map[string]any{"user_id": carolID, "role": "owner"}).status,
		http.StatusForbidden)
	expect(t, e.DELETE("/v1/teams/"+lab+"/members/"+aliceID, bob).status, http.StatusForbidden)
	expect(t, e.POST("/v1/teams/"+lab+"/members", bob, map[string]any{"username": "carol", "role": "member"}).status,
		http.StatusForbidden)
	expect(t, e.POST("/v1/teams/"+lab+"/invitations", bob, map[string]any{"user_id": carolID, "role": "member"}).status,
		http.StatusCreated)
	// The last owner can neither leave nor step down.
	expect(t, e.DELETE("/v1/teams/"+lab+"/members/"+aliceID, alice).status, http.StatusConflict)
	expect(t, e.PATCH("/v1/teams/"+lab+"/members/"+aliceID, alice, map[string]any{"role": "admin"}).status,
		http.StatusConflict)
	expect(t, e.PATCH("/v1/teams/"+lab+"/members/"+bobID, alice, map[string]any{"role": "owner"}).status,
		http.StatusNoContent)
	expect(t, e.DELETE("/v1/teams/"+lab+"/members/"+aliceID, alice).status, http.StatusNoContent)
	// An owner stepped down while their invitation waited for the team's
	// lock invites no owner.
	e.user("dave")
	daveID := e.GET("/v1/teams/"+lab+"/candidates?q=dav", bob).get(0, "id").(string)
	held, err := e.app.Deps.Pool.Begin(e.ctx)
	expect(t, err, nil)
	_, err = held.Exec(e.ctx, "SELECT 1 FROM teams WHERE id = $1 FOR UPDATE", lab)
	expect(t, err, nil)
	invited := make(chan response, 1)
	go func() {
		invited <- e.POST("/v1/teams/"+lab+"/invitations", bob, map[string]any{"user_id": daveID, "role": "owner"})
	}()
	time.Sleep(200 * time.Millisecond)
	_, err = held.Exec(e.ctx, "UPDATE team_members SET role = 'admin' WHERE team_id = $1 AND user_id = $2", lab, bobID)
	expect(t, err, nil)
	expect(t, held.Commit(e.ctx), nil)
	expect(t, (<-invited).status, http.StatusForbidden)
	// A personal team has no other members, and its quota is not the owner's to set.
	personal := e.personal(bob)
	expect(t, e.POST("/v1/teams/"+personal+"/invitations", bob, map[string]any{"user_id": carolID, "role": "member"}).status,
		http.StatusForbidden)
	expect(t, e.PATCH("/v1/teams/"+personal, bob, map[string]any{"quota": map[string]any{"cpu_m": 1}}).status,
		http.StatusForbidden)
}

func TestTeams_AccountOwnsLimitedNumberOfTeams(t *testing.T) {
	extended(t)
	e := setup(t)
	alice := e.alice()
	e.configure("teams", team.Settings{PersonalQuota: team.DefaultQuota(), TeamQuota: team.DefaultQuota(), MaxOwnedTeams: 1})
	e.team(alice, "one", nil)
	expect(t, e.POST("/v1/teams", alice, map[string]any{"name": "two"}).status, http.StatusUnprocessableEntity)
	mine := e.GET("/v1/teams", alice)
	expect(t, num(mine.get("total")), 2)
	expect(t, mine.get("items", 0, "personal").(bool), true)
}

func TestTeams_DeletedOwnerHandsTheTeamOn(t *testing.T) {
	e := setup(t)
	root, alice, bob := e.admin(), e.alice(), e.user("bob")
	shared := e.team(alice, "shared", map[string]string{"bob": "viewer"})
	solo := e.team(alice, "solo", nil)
	aliceID := e.GET("/v1/users/me", alice).get("id").(string)
	expect(t, e.DELETE("/v1/users/"+aliceID, root).status, http.StatusNoContent)

	r := e.GET("/v1/teams/"+shared, bob)
	expect(t, r.status, http.StatusOK)
	expect(t, r.get("my_role").(string), "owner")
	expect(t, e.GET("/v1/teams/"+solo, root).status, http.StatusNotFound)
}

func TestTeams_CustomRolesBundlePermissions(t *testing.T) {
	e := setup(t)
	root, alice := e.admin(), e.alice()
	e.workspace(e.user("bob"), e.template(), nil)

	expect(t, e.POST("/v1/roles", root, map[string]any{"name": "watcher", "permissions": []string{"nope:nothing"}}).status,
		http.StatusUnprocessableEntity)
	created := e.POST("/v1/roles", root, map[string]any{
		"name": "watcher", "description": "Sees every workspace", "permissions": []string{"workspace:read"},
	})
	expect(t, created.status, http.StatusCreated, created.body)
	expect(t, e.PATCH("/v1/roles/admin", root, map[string]any{"permissions": []string{}}).status, http.StatusForbidden)

	aliceID := e.GET("/v1/users/me", alice).get("id").(string)
	expect(t, num(e.GET("/v1/workspaces?all=true", alice).get("total")), 0)
	expect(t, e.PATCH("/v1/users/"+aliceID, root, map[string]any{"roles": []string{"user", "watcher"}}).status,
		http.StatusOK)
	expect(t, num(e.GET("/v1/workspaces?all=true", alice).get("total")), 1)

	// A role cannot grant more than its author holds.
	expect(t, e.PATCH("/v1/users/"+aliceID, root, map[string]any{"roles": []string{"user", "hr"}}).status, http.StatusOK)
	hr := e.login("alice", "alice-password")
	expect(t, e.POST("/v1/roles", hr, map[string]any{"name": "x", "permissions": []string{"settings:write"}}).status,
		http.StatusForbidden)

	// A change of the description while another change takes a permission
	// away keeps it away.
	expect(t, e.PATCH("/v1/roles/watcher", root, map[string]any{"permissions": []string{"workspace:read", "storage:read"}}).status,
		http.StatusOK)
	other, err := e.app.Deps.Pool.Begin(e.ctx)
	expect(t, err, nil)
	_, err = other.Exec(e.ctx, "SELECT 1 FROM roles WHERE name = 'watcher' FOR UPDATE")
	expect(t, err, nil)
	described := make(chan response, 1)
	go func() {
		described <- e.PATCH("/v1/roles/watcher", root, map[string]any{"description": "Sees workspaces"})
	}()
	time.Sleep(200 * time.Millisecond)
	_, err = other.Exec(e.ctx, "UPDATE roles SET permissions = '{workspace:read}' WHERE name = 'watcher'")
	expect(t, err, nil)
	expect(t, other.Commit(e.ctx), nil)
	expect(t, (<-described).status, http.StatusOK)
	permissions := e.GET("/v1/roles", root).body.([]any)
	for _, role := range permissions {
		if dig(role, "name") == "watcher" {
			expect(t, len(dig(role, "permissions").([]any)), 1)
		}
	}

	expect(t, e.DELETE("/v1/roles/watcher", root).status, http.StatusNoContent)
	roles := e.GET("/v1/users/"+aliceID, root).get("roles").([]any)
	expect(t, len(roles), 2)
}

// Those who manage accounts tag them, note about them and find them by
// their tags; nobody else sees either, the accounts themselves included.
func TestTeams_AccountsTaggedAndNotedForManagers(t *testing.T) {
	extended(t)
	e := setup(t)
	root := e.admin()
	alice, bob := e.alice(), e.user("bob")
	monitor := e.POST("/v1/users", root, map[string]any{"username": "mona", "password": "mona-password", "roles": []string{"monitor"}})
	expect(t, monitor.status, http.StatusCreated, monitor.body)
	mona := e.login("mona", "mona-password")
	aliceID := e.GET("/v1/users/me", alice).get("id").(string)
	bobID := e.GET("/v1/users/me", bob).get("id").(string)

	changed := e.PATCH("/v1/users/"+aliceID, root, map[string]any{"tags": []string{"cs101", "ta", "ta"}, "note": "grades the labs"})
	expect(t, changed.status, http.StatusOK, changed.body)
	expect(t, len(changed.get("tags").([]any)), 2)
	expect(t, changed.get("note").(string), "grades the labs")
	expect(t, e.PATCH("/v1/users/"+aliceID, root, map[string]any{"tags": []string{" padded"}}).status, http.StatusUnprocessableEntity)
	tagged := e.POST("/v1/users/batch", root, map[string]any{"ids": []string{aliceID, bobID}, "action": "tag", "tag": "cs101"})
	expect(t, tagged.status, http.StatusOK, tagged.body)

	found := e.GET("/v1/users?tag=cs101&tag=ta", root)
	expect(t, num(found.get("total")), 1)
	expect(t, found.get("items", 0, "username").(string), "alice")
	expect(t, num(e.GET("/v1/users?tag=cs101", root).get("total")), 2)
	tags := e.GET("/v1/users/tags", root)
	expect(t, tags.get(0, "tag").(string), "cs101")
	expect(t, num(tags.get(0, "accounts")), 2)

	// Who only sees accounts, and the account itself, see neither.
	seen := e.GET("/v1/users/"+aliceID, mona)
	expect(t, seen.get("tags"), nil)
	expect(t, seen.get("note"), nil)
	expect(t, e.GET("/v1/users?tag=cs101", mona).status, http.StatusForbidden)
	expect(t, e.GET("/v1/users/tags", mona).status, http.StatusForbidden)
	expect(t, e.GET("/v1/users/me", alice).get("note"), nil)
}

// A team's admins find accounts and invite them, or send a link to an
// address; nobody joins without accepting, and an invitation is spent once.
func TestTeams_InviteAndPeopleAccept(t *testing.T) {
	e := setup(t)
	mails := e.mailing()
	e.PATCH("/v1/settings/platform", e.admin(), map[string]any{"external_url": "https://idekube.example.org"})
	alice, bob, carol := e.alice(), e.user("bob"), e.user("carol")
	e.addressed(bob, "bob@example.org")
	lab := e.team(alice, "lab", nil)
	bobID := e.GET("/v1/users/me", bob).get("id").(string)

	// Found by the start of the name or the whole address, never by part of it.
	expect(t, e.GET("/v1/teams/"+lab+"/candidates?q=bo", alice).get(0, "username").(string), "bob")
	expect(t, len(e.GET("/v1/teams/"+lab+"/candidates?q=example.org", alice).body.([]any)), 0)
	expect(t, e.GET("/v1/teams/"+lab+"/candidates?q=BOB@example.org", alice).get(0, "id").(string), bobID)
	expect(t, e.GET("/v1/teams/"+lab+"/candidates?q=bo", carol).status, http.StatusNotFound)

	invited := e.POST("/v1/teams/"+lab+"/invitations", alice, map[string]any{"user_id": bobID, "role": "admin"})
	expect(t, invited.status, http.StatusCreated, invited.body)
	expect(t, e.POST("/v1/teams/"+lab+"/invitations", alice, map[string]any{"user_id": bobID, "role": "member"}).get("code").(string),
		"already_invited")
	// Not yet a member: the team stays hidden from bob, who is told.
	expect(t, e.GET("/v1/teams/"+lab, bob).status, http.StatusNotFound)
	e.work()
	expect(t, e.GET("/v1/notifications", bob).get("items", 0, "kind").(string), "team.invited")
	mine := e.GET("/v1/invitations", bob)
	expect(t, mine.get(0, "team_name").(string), "lab")
	id := mine.get(0, "id").(string)
	expect(t, e.POST("/v1/invitations/"+id+"/accept", carol, nil).status, http.StatusNotFound)
	expect(t, e.POST("/v1/invitations/"+id+"/accept", bob, nil).status, http.StatusOK)
	expect(t, e.GET("/v1/teams/"+lab, bob).get("my_role").(string), "admin")
	expect(t, e.POST("/v1/invitations/"+id+"/accept", bob, nil).status, http.StatusNotFound)

	// An address is sent a link; whoever signs in with it joins.
	sent := e.POST("/v1/teams/"+lab+"/invitations", alice, map[string]any{"email": "dave@example.org", "role": "member"})
	expect(t, sent.status, http.StatusCreated, sent.body)
	e.work()
	e.run("notification.email")
	received := mails.received("dave@example.org")
	expect(t, len(received), 1)
	_, link, found := strings.Cut(received[0][1], "/invitations#")
	if !found {
		t.Fatalf("no link in %q", received[0][1])
	}
	token := strings.Fields(link)[0]
	dave := e.user("dave")
	expect(t, e.POST("/v1/invitations/find", dave, map[string]any{"token": token}).get("team_name").(string), "lab")
	expect(t, e.POST("/v1/invitations/accept", dave, map[string]any{"token": token}).status, http.StatusOK)
	expect(t, e.GET("/v1/teams/"+lab, dave).get("my_role").(string), "member")
	expect(t, e.POST("/v1/invitations/accept", carol, map[string]any{"token": token}).status, http.StatusNotFound)

	// Declined or withdrawn, an invitation is gone; expired, it no longer counts.
	carolID := e.GET("/v1/users/me", carol).get("id").(string)
	first := e.POST("/v1/teams/"+lab+"/invitations", bob, map[string]any{"user_id": carolID, "role": "viewer"}).get("id").(string)
	expect(t, e.DELETE("/v1/invitations/"+first, carol).status, http.StatusNoContent)
	again := e.POST("/v1/teams/"+lab+"/invitations", bob, map[string]any{"user_id": carolID, "role": "viewer"}).get("id").(string)
	expect(t, len(e.GET("/v1/teams/"+lab+"/invitations", alice).body.([]any)), 1)
	expect(t, e.DELETE("/v1/teams/"+lab+"/invitations/"+again, alice).status, http.StatusNoContent)
	late := e.POST("/v1/teams/"+lab+"/invitations", bob, map[string]any{"user_id": carolID, "role": "viewer"}).get("id").(string)
	e.exec("UPDATE team_invitations SET expires_at = now() - interval '1 second' WHERE id = $1", late)
	expect(t, e.POST("/v1/invitations/"+late+"/accept", carol, nil).get("code").(string), "invitation_gone")
	expect(t, e.POST("/v1/teams/"+lab+"/invitations", bob, map[string]any{"user_id": carolID, "role": "viewer"}).status, http.StatusCreated)
}

// A team's admins say how much of what the team holds each member may make,
// and may give one member limits of their own; admins are not limited.
func TestTeams_MembersLimitedToTheirShare(t *testing.T) {
	e := setup(t)
	alice, bob, carol := e.alice(), e.user("bob"), e.user("carol")
	template := e.template()
	lab := e.team(alice, "lab", map[string]string{"bob": "member", "carol": "member"})
	carolID := e.GET("/v1/users/me", carol).get("id").(string)

	expect(t, e.PATCH("/v1/teams/"+lab, bob, map[string]any{"member_quota": map[string]any{"workspaces": 1}}).status,
		http.StatusForbidden)
	set := e.PATCH("/v1/teams/"+lab, alice, map[string]any{"member_quota": map[string]any{"workspaces": 1, "storage_mb": 1024}})
	expect(t, set.status, http.StatusOK, set.body)
	expect(t, num(set.get("member_quota", "workspaces")), 1)

	e.workspace(bob, template, map[string]any{"team_id": lab, "start": false})
	refused := e.POST("/v1/workspaces", bob, map[string]any{"name": "more", "template_id": template, "team_id": lab, "start": false})
	expect(t, refused.status, http.StatusUnprocessableEntity, refused.body)
	expect(t, refused.get("code").(string), "member_quota_exceeded.workspaces")
	big := e.POST("/v1/volumes", bob, map[string]any{"name": "data", "size_mb": 2048, "team_id": lab})
	expect(t, big.get("code").(string), "member_quota_exceeded.storage_mb")

	// Her own limits take the place of the team's; the owner has none.
	expect(t, e.PUT("/v1/teams/"+lab+"/members/"+carolID+"/quota", alice, map[string]any{"quota": map[string]any{"workspaces": 2}}).status,
		http.StatusNoContent)
	e.workspace(carol, template, map[string]any{"team_id": lab, "start": false})
	e.workspace(carol, template, map[string]any{"team_id": lab, "start": false, "name": "second"})
	for i := range 3 {
		e.workspace(alice, template, map[string]any{"team_id": lab, "start": false, "name": "mine-" + string(rune('a'+i))})
	}
	members := e.GET("/v1/teams/"+lab+"/members", bob).body.([]any)
	for _, m := range members {
		if dig(m, "username") == "carol" {
			expect(t, num(dig(m, "used", "workspaces")), 2)
			expect(t, num(dig(m, "quota", "workspaces")), 2)
		}
	}
}

// The administrators decide what is sent by email: with invitations not
// sent so, nobody is invited by address, and people invited by account
// hear of it in the inbox alone.
func TestTeams_InvitationsByAddressFollowEmailSettings(t *testing.T) {
	extended(t)
	e := setup(t)
	mails := e.mailing()
	root, alice, bob := e.admin(), e.alice(), e.user("bob")
	e.addressed(bob, "bob@example.org")
	lab := e.team(alice, "lab", nil)
	expect(t, e.GET("/v1/meta", nil).get("team", "invite_by_email").(bool), true)

	expect(t, e.PATCH("/v1/settings/notification", root, map[string]any{"email_off": []string{"nope.kind"}}).status,
		http.StatusUnprocessableEntity)
	expect(t, e.PATCH("/v1/settings/notification", root, map[string]any{"email_off": []string{"team.invited"}}).status,
		http.StatusOK)
	expect(t, e.GET("/v1/meta", nil).get("team", "invite_by_email").(bool), false)
	refused := e.POST("/v1/teams/"+lab+"/invitations", alice, map[string]any{"email": "dave@example.org", "role": "member"})
	expect(t, refused.get("code"), "invite_by_email_off", refused.body)

	bobID := e.GET("/v1/users/me", bob).get("id").(string)
	expect(t, e.POST("/v1/teams/"+lab+"/invitations", alice, map[string]any{"user_id": bobID, "role": "member"}).status,
		http.StatusCreated)
	e.work()
	e.run("notification.email")
	expect(t, e.GET("/v1/notifications", bob).get("items", 0, "kind").(string), "team.invited")
	expect(t, len(mails.received("bob@example.org")), 0)
	for _, p := range e.GET("/v1/notifications/preferences", bob).body.([]any) {
		if dig(p, "kind") == "team.invited" {
			expect(t, dig(p, "email_off").(bool), true)
		}
	}
}

func TestTeams_AuditPropagationAndTenantIsolation(t *testing.T) {
	e := setup(t)
	root := e.admin()
	alice := e.alice()
	bob := e.user("bob")
	tpl := e.template()

	teamA := e.team(alice, "course-a", nil)
	teamB := e.team(bob, "course-b", nil)

	// Platform-global action (must remain team_id IS NULL and never leak into team audit logs).
	expect(t, e.POST("/v1/plans", root, map[string]any{"name": "global-plan"}).status, http.StatusCreated)

	// Issue a delegated service token as admin to exercise LMS-style workspace actions on teamA.
	e.confirm(root, "admin-password")
	tokRes := e.POST("/v1/users/me/tokens", root, map[string]any{
		"name":              "lms-svc",
		"delegated_subject": true,
		"client_id":         "lms-portal",
	})
	expect(t, tokRes.status, http.StatusCreated, tokRes.body)
	lmsAuth := headers{
		"Authorization":     "Bearer " + tokRes.get("token").(string),
		"X-Idekube-Subject": "lms-student-0001",
	}

	// Team A actions: delegated workspace create/start/stop, variable set, volume create/update/share, team update.
	wsA := e.POST("/v1/workspaces", lmsAuth, map[string]any{
		"name": "lab-a", "team_id": teamA, "template_id": tpl, "start": false,
	})
	expect(t, wsA.status, http.StatusCreated, wsA.body)
	wsAID := wsA.get("id").(string)
	expect(t, e.POST("/v1/workspaces/"+wsAID+"/start", lmsAuth, nil).status, http.StatusOK)
	e.reconcile()
	expect(t, e.POST("/v1/workspaces/"+wsAID+"/stop", lmsAuth, nil).status, http.StatusOK)
	expect(t, e.PUT("/v1/workspaces/"+wsAID+"/variables/COURSE_TOKEN", alice, map[string]any{"value": "v1"}).status, http.StatusOK)

	volA := e.POST("/v1/volumes", alice, map[string]any{"name": "data-a", "team_id": teamA, "size_mb": 1024})
	expect(t, volA.status, http.StatusCreated, volA.body)
	volAID := volA.get("id").(string)
	expect(t, e.PATCH("/v1/volumes/"+volAID, alice, map[string]any{"name": "data-a2"}).status, http.StatusOK)
	// Sharing volA with teamB must attribute the audit record to owner teamA, not recipient teamB.
	expect(t, e.PUT("/v1/volumes/"+volAID+"/shares/"+teamB, root, map[string]any{"access": "clone"}).status, http.StatusOK)
	expect(t, e.PATCH("/v1/teams/"+teamA, alice, map[string]any{"description": "updated"}).status, http.StatusOK)

	// Team B actions (must never appear in teamA's audit feed).
	wsB := e.POST("/v1/workspaces", bob, map[string]any{
		"name": "lab-b", "team_id": teamB, "template_id": tpl, "start": false,
	})
	expect(t, wsB.status, http.StatusCreated, wsB.body)
	volB := e.POST("/v1/volumes", bob, map[string]any{"name": "data-b", "team_id": teamB, "size_mb": 1024})
	expect(t, volB.status, http.StatusCreated, volB.body)

	// Global auditor exporting teamA's logs puts team_id in detail, but audit.export must stay
	// team_id IS NULL so the auditor's investigation never leaks into teamA's tenant audit feed.
	expReq, err := http.NewRequestWithContext(e.ctx, http.MethodGet, e.server.URL+"/v1/audit/export?team_id="+teamA+"&q=secret-investigation", nil)
	if err != nil {
		t.Fatal(err)
	}
	expReq.Header.Set("Authorization", root["Authorization"])
	expResp, err := e.client.Do(expReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = expResp.Body.Close()
	expect(t, expResp.StatusCode, http.StatusOK)

	// Team A owner (without global audit:read) sees every teamA action and zero cross-tenant or global rows.
	teamAAudit := e.GET("/v1/teams/"+teamA+"/audit?limit=100", alice)
	expect(t, teamAAudit.status, http.StatusOK, teamAAudit.body)
	seenA := map[string]bool{}
	for _, raw := range teamAAudit.get("items").([]any) {
		item := raw.(map[string]any)
		expect(t, item["team_id"], any(teamA), item)
		seenA[item["action"].(string)] = true
	}
	for _, want := range []string{
		"team.create", "team.update",
		"workspace.create", "workspace.start", "workspace.stop", "workspace.variable_set",
		"volume.create", "volume.update", "volume.share",
	} {
		if !seenA[want] {
			t.Fatalf("GET /v1/teams/%s/audit missing action %q (got %v)", teamA, want, seenA)
		}
	}
	for _, forbidden := range []string{"user.create", "team.plan_create", "user.token_create", "audit.export"} {
		if seenA[forbidden] {
			t.Fatalf("GET /v1/teams/%s/audit leaked global action %q", teamA, forbidden)
		}
	}

	// Delegated LMS subject filter works on both team-scoped and global audit endpoints.
	for _, path := range []string{
		"/v1/teams/" + teamA + "/audit?subject=lms-student-0001",
		"/v1/audit?team_id=" + teamA + "&subject=lms-student-0001",
	} {
		who := alice
		if strings.HasPrefix(path, "/v1/audit") {
			who = root
		}
		res := e.GET(path, who)
		expect(t, res.status, http.StatusOK, res.body)
		subActions := map[string]bool{}
		for _, raw := range res.get("items").([]any) {
			item := raw.(map[string]any)
			expect(t, item["team_id"], any(teamA), item)
			expect(t, item["actor_client_id"], any("lms-portal"), item)
			expect(t, item["end_user_subject"], any("lms-student-0001"), item)
			subActions[item["action"].(string)] = true
		}
		for _, want := range []string{"workspace.create", "workspace.start", "workspace.stop"} {
			if !subActions[want] {
				t.Fatalf("%s missing delegated action %q (got %v)", path, want, subActions)
			}
		}
	}

	// Team B sees only teamB's rows (never teamA's volume.share or global plan_create) and gets 404 on teamA's audit.
	expect(t, e.GET("/v1/teams/"+teamA+"/audit", bob).status, http.StatusNotFound)
	teamBAudit := e.GET("/v1/teams/"+teamB+"/audit?limit=100", bob)
	expect(t, teamBAudit.status, http.StatusOK, teamBAudit.body)
	seenB := map[string]bool{}
	for _, raw := range teamBAudit.get("items").([]any) {
		item := raw.(map[string]any)
		expect(t, item["team_id"], any(teamB), item)
		seenB[item["action"].(string)] = true
	}
	for _, want := range []string{"team.create", "workspace.create", "volume.create"} {
		if !seenB[want] {
			t.Fatalf("GET /v1/teams/%s/audit missing action %q (got %v)", teamB, want, seenB)
		}
	}
	if seenB["volume.share"] || seenB["team.plan_create"] {
		t.Fatalf("GET /v1/teams/%s/audit leaked cross-tenant/global actions: %v", teamB, seenB)
	}
}
