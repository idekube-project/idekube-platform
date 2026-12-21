package tests

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/idekube-project/idekube-platform/backend/core/security"
	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/modules/access"
	"github.com/idekube-project/idekube-platform/backend/modules/user"
	"github.com/idekube-project/idekube-platform/backend/worker"
)

func TestWorkspaces_OperatorOperationalIsolation(t *testing.T) {
	e := setup(t)
	cfg := worker.DefaultConfig()
	cfg.VolumeClasses = append(cfg.VolumeClasses, worker.VolumeClass{Name: "nfs", StorageClass: "nfs", Shared: true})
	e.configure("worker", cfg)
	e.bucket()
	f := e.forge()
	e.gitting(f)
	remote := e.enroll("remote", "ws.example.org")

	root, alice := e.admin(), e.alice()
	expect(t, e.POST("/v1/users", root, map[string]any{
		"username": "ops", "password": "ops-password", "roles": []string{"user", "operator"},
	}).status, http.StatusCreated)
	op := e.login("ops", "ops-password")
	expect(t, e.POST("/v1/users", root, map[string]any{
		"username": "adm", "password": "adm-password", "roles": []string{"user", "admin"},
	}).status, http.StatusCreated)
	adm := e.login("adm", "adm-password")

	// Verify operator holds maintain permissions and NOT manage permissions.
	opMe := e.GET("/v1/users/me", op)
	opPersonal := opMe.get("personal_team_id").(string)
	alicePersonal := e.personal(alice)
	var opPerms []string
	for _, p := range opMe.get("permissions").([]any) {
		opPerms = append(opPerms, p.(string))
	}
	for _, want := range []string{"workspace:read", "workspace:maintain", "storage:read", "storage:maintain"} {
		if !slices.Contains(opPerms, want) {
			t.Fatalf("operator missing %q in %v", want, opPerms)
		}
	}
	for _, forbid := range []string{"workspace:manage", "storage:manage"} {
		if slices.Contains(opPerms, forbid) {
			t.Fatalf("operator unexpectedly holds %q in %v", forbid, opPerms)
		}
	}

	tpl := e.template()
	altTpl := e.publish(root, "name: alt\nimage: alpine\nhealth: \"\"\nhome: /home/idekube\n", "public")

	// Alice owns a workspace, extra volumes, and a multi-node cluster on the remote worker.
	ws := e.workspace(alice, tpl, map[string]any{"worker_id": remote.id})
	wsID := ws["id"].(string)
	expect(t, e.PUT("/v1/workspaces/"+wsID+"/variables/SECRET", alice, map[string]any{"value": "alice-secret"}).status, http.StatusOK)

	volRWO := e.POST("/v1/volumes", alice, map[string]any{"name": "alice-rwo", "size_mb": 512, "worker_id": remote.id}).get("id").(string)
	volRWX := e.POST("/v1/volumes", alice, map[string]any{"name": "alice-rwx", "size_mb": 512, "class": "nfs", "worker_id": remote.id}).get("id").(string)
	cl := e.cluster(alice, tpl, 2, map[string]any{"name": "alice-cl", "worker_id": remote.id})
	expect(t, cl.status, http.StatusCreated, cl.body)
	clID := cl.get("id").(string)
	expect(t, e.PUT("/v1/clusters/"+clID+"/variables/CL_SECRET", alice, map[string]any{"value": "cluster-secret"}).status, http.StatusOK)

	// Operator also owns a personal workspace to prove own-resource access stays intact.
	opWS := e.workspace(op, tpl, map[string]any{"name": "op-own", "worker_id": remote.id})["id"].(string)
	e.reconcile()

	// 1. Operator CAN inspect metadata, usage, and perform operational lifecycle on Alice's resources.
	expect(t, e.GET("/v1/workspaces/"+wsID, op).status, http.StatusOK)
	expect(t, e.GET("/v1/workspaces/"+wsID+"/usage", op).status, http.StatusOK)
	expect(t, e.GET("/v1/workspaces/"+wsID+"/network", op).status, http.StatusOK)
	expect(t, num(e.GET("/v1/workspaces?all=true&q="+wsID, op).get("total")) >= 0, true)
	expect(t, e.GET("/v1/clusters/"+clID, op).status, http.StatusOK)
	expect(t, e.GET("/v1/clusters/"+clID+"/network", op).status, http.StatusOK)
	expect(t, num(e.GET("/v1/clusters?all=true", op).get("total")), 1)
	expect(t, e.GET("/v1/volumes/"+volRWO, op).status, http.StatusOK)
	expect(t, num(e.GET("/v1/volumes?all=true", op).get("total")) >= 2, true)

	// Workspace lifecycle: stop, start, batch.
	expect(t, e.POST("/v1/workspaces/"+wsID+"/stop", op, nil).status, http.StatusOK)
	e.reconcile()
	expect(t, e.GET("/v1/workspaces/"+wsID, op).get("phase"), any("stopped"))
	expect(t, e.POST("/v1/workspaces/"+wsID+"/start", op, nil).status, http.StatusOK)
	e.reconcile()
	expect(t, e.GET("/v1/workspaces/"+wsID, op).get("phase"), any("running"))
	wsBatch := e.POST("/v1/workspaces/batch", op, map[string]any{"ids": []string{wsID}, "action": "stop"})
	expect(t, wsBatch.status, http.StatusOK, wsBatch.body)
	expect(t, wsBatch.get("succeeded", 0), any(wsID))
	expect(t, e.POST("/v1/workspaces/batch", op, map[string]any{"ids": []string{wsID}, "action": "start"}).get("succeeded", 0), any(wsID))
	e.reconcile()

	// Cluster lifecycle: stop, start.
	expect(t, e.POST("/v1/clusters/"+clID+"/stop", op, nil).status, http.StatusOK)
	e.reconcile()
	expect(t, e.GET("/v1/clusters/"+clID, op).get("phase"), any("stopped"))
	expect(t, e.POST("/v1/clusters/"+clID+"/start", op, nil).status, http.StatusOK)
	e.reconcile()

	// Volume lifecycle: archive, cancel, batch archive & restore.
	expect(t, e.POST("/v1/volumes/"+volRWO+"/archive", op, nil).status, http.StatusOK)
	expect(t, e.POST("/v1/volumes/"+volRWO+"/archive/cancel", op, nil).status, http.StatusOK)
	e.reconcile()
	expect(t, e.GET("/v1/volumes/"+volRWO, op).get("phase"), any("ready"))

	volBatchArchive := e.POST("/v1/volumes/batch", op, map[string]any{"ids": []string{volRWO}, "action": "archive"})
	expect(t, volBatchArchive.status, http.StatusOK, volBatchArchive.body)
	expect(t, volBatchArchive.get("succeeded", 0), any(volRWO))
	e.putArchive(volRWO)
	e.reconcile()
	expect(t, e.GET("/v1/volumes/"+volRWO, op).get("phase"), any("archived"))

	volBatchRestore := e.POST("/v1/volumes/batch", op, map[string]any{"ids": []string{volRWO}, "action": "restore"})
	expect(t, volBatchRestore.status, http.StatusOK, volBatchRestore.body)
	expect(t, volBatchRestore.get("succeeded", 0), any(volRWO))
	e.reconcile()
	expect(t, e.GET("/v1/volumes/"+volRWO, op).get("phase"), any("ready"))

	// Operator retains full access to their own personal workspace.
	expect(t, e.POST("/v1/workspaces/"+opWS+"/session", op, map[string]any{}).status, http.StatusOK)
	expect(t, e.POST("/v1/workspaces/"+opWS+"/token", op, nil).status, http.StatusOK)
	expect(t, e.GET("/v1/workspaces/"+opWS+"/variables", op).status, http.StatusOK)

	// 2. Operator gets 403 on EVERY content/shell/config/credential/exfiltration endpoint on Alice's resources.
	expect(t, e.POST("/v1/workspaces/"+wsID+"/session", op, map[string]any{}).status, http.StatusForbidden)
	expect(t, e.POST("/v1/workspaces/"+wsID+"/token", op, nil).status, http.StatusForbidden)

	// Gateway ext_authz Access.admits() rejects operator even with a validly signed session token.
	signFor := func(h headers) string {
		t.Helper()
		claims, err := e.app.Deps.Signer.DecodeClaims(user.Access, strings.TrimPrefix(h["Authorization"], "Bearer "))
		if err != nil {
			t.Fatal(err)
		}
		return e.app.Deps.Signer.EncodeClaims(access.Audience(wsID), security.Claims{
			Subject: claims.Subject, Session: fmt.Sprintf("v%d|%s", *claims.CredentialsVersion, claims.Session),
		}, time.Hour)
	}
	opSignedSession := signFor(op)
	opAuthz, err := remote.agent.Authorize(e.ctx, &workerv1.Authorize{Workspace: wsID, Session: opSignedSession})
	if err != nil {
		t.Fatal(err)
	}
	expect(t, opAuthz.Allowed, false, "gateway admits() must deny operator")

	expect(t, e.GET("/v1/workspaces/"+wsID+"/variables", op).status, http.StatusForbidden)
	expect(t, e.PUT("/v1/workspaces/"+wsID+"/variables/INJECTED", op, map[string]any{"value": "bad"}).status, http.StatusForbidden)
	expect(t, e.DELETE("/v1/workspaces/"+wsID+"/variables/SECRET", op).status, http.StatusForbidden)
	expect(t, e.PUT("/v1/workspaces/"+wsID+"/git/repositories", op, map[string]any{
		"repositories": []map[string]any{{"url": f.URL + "/alice-git/project.git"}},
	}).status, http.StatusForbidden)
	expect(t, e.PATCH("/v1/workspaces/"+wsID, op, map[string]any{"name": "pwned"}).status, http.StatusForbidden)
	expect(t, e.PATCH("/v1/workspaces/"+wsID, op, map[string]any{"template_id": altTpl}).status, http.StatusForbidden)
	expect(t, e.PUT("/v1/workspaces/"+wsID+"/mounts", op, map[string]any{"mounts": []any{}}).status, http.StatusForbidden)
	expect(t, e.PUT("/v1/workspaces/"+wsID+"/network", op, map[string]any{"rules": []any{}}).status, http.StatusForbidden)
	expect(t, e.POST("/v1/workspaces", op, map[string]any{
		"name": "cross-team", "template_id": tpl, "team_id": alicePersonal,
	}).status, http.StatusForbidden)

	// Cluster content/config/creation isolation.
	expect(t, e.GET("/v1/clusters/"+clID+"/variables", op).status, http.StatusForbidden)
	expect(t, e.PUT("/v1/clusters/"+clID+"/variables/INJECTED", op, map[string]any{"value": "bad"}).status, http.StatusForbidden)
	expect(t, e.DELETE("/v1/clusters/"+clID+"/variables/CL_SECRET", op).status, http.StatusForbidden)
	expect(t, e.PATCH("/v1/clusters/"+clID, op, map[string]any{"name": "pwned"}).status, http.StatusForbidden)
	expect(t, e.PUT("/v1/clusters/"+clID+"/network", op, map[string]any{"rules": []any{}}).status, http.StatusForbidden)
	expect(t, e.POST("/v1/clusters", op, map[string]any{
		"name": "cross-team-cl", "template_id": tpl, "size": 2, "team_id": alicePersonal,
	}).status, http.StatusForbidden)

	// Storage exfiltration bypasses closed: clone, share, unshare, patch, cross-team create, cross-team mount.
	expect(t, e.POST("/v1/volumes/"+volRWO+"/clone", op, map[string]any{"name": "exfil-rwo"}).status, http.StatusForbidden)
	expect(t, e.POST("/v1/volumes/"+volRWX+"/clone", op, map[string]any{"name": "exfil-rwx"}).status, http.StatusForbidden)
	expect(t, e.PUT("/v1/volumes/"+volRWX+"/shares/"+opPersonal, op, map[string]any{"access": "ro"}).status, http.StatusForbidden)
	expect(t, e.PUT("/v1/volumes/"+volRWO+"/shares/"+opPersonal, op, map[string]any{"access": "clone"}).status, http.StatusForbidden)
	expect(t, e.DELETE("/v1/volumes/"+volRWX+"/shares/"+opPersonal, op).status, http.StatusForbidden)
	expect(t, e.PATCH("/v1/volumes/"+volRWO, op, map[string]any{"name": "renamed"}).status, http.StatusForbidden)
	expect(t, e.POST("/v1/volumes", op, map[string]any{
		"name": "cross-team-vol", "size_mb": 128, "team_id": alicePersonal,
	}).status, http.StatusForbidden)
	// Operator cannot mount Alice's volume onto operator's own workspace.
	opHome := e.homeOf(op, opWS)
	mountAttempt := e.PUT("/v1/workspaces/"+opWS+"/mounts", op, map[string]any{
		"mounts": []map[string]any{
			{"volume_id": opHome, "mount_path": "/home/idekube"},
			{"volume_id": volRWX, "mount_path": "/stolen"},
		},
	})
	if mountAttempt.status != http.StatusNotFound && mountAttempt.status != http.StatusForbidden {
		t.Fatalf("expected 404/403 mounting Alice's volume, got %d: %v", mountAttempt.status, mountAttempt.body)
	}

	// 3. Admin (workspace:manage + storage:manage) retains full break-glass access.
	expect(t, e.POST("/v1/workspaces/"+wsID+"/session", adm, map[string]any{}).status, http.StatusOK)
	expect(t, e.POST("/v1/workspaces/"+wsID+"/token", adm, nil).status, http.StatusOK)
	admSignedSession := signFor(adm)
	admAuthz, err := remote.agent.Authorize(e.ctx, &workerv1.Authorize{Workspace: wsID, Session: admSignedSession})
	if err != nil {
		t.Fatal(err)
	}
	expect(t, admAuthz.Allowed, true, "admin break-glass must remain admitted by gateway")
	vars := e.GET("/v1/workspaces/"+wsID+"/variables", adm)
	expect(t, vars.status, http.StatusOK, vars.body)
	expect(t, vars.get(0, "value"), any("alice-secret"))
	expect(t, e.PATCH("/v1/workspaces/"+wsID, adm, map[string]any{"description": "admin-note"}).status, http.StatusOK)
	expect(t, e.PUT("/v1/volumes/"+volRWX+"/shares/"+alicePersonal, adm, map[string]any{"access": "ro"}).status, http.StatusOK)
	expect(t, e.POST("/v1/volumes/"+volRWX+"/clone", adm, map[string]any{"name": "adm-copy"}).status, http.StatusCreated)

	// 4. Operator CAN delete Alice's cluster, workspace, and detached volume.
	expect(t, e.DELETE("/v1/clusters/"+clID, op).status, http.StatusNoContent)
	expect(t, e.DELETE("/v1/workspaces/"+wsID, op).status, http.StatusNoContent)
	expect(t, e.DELETE("/v1/volumes/"+volRWO, op).status, http.StatusNoContent)
}

func TestWorkspaces_MaintainOnlyCustomRoleAndTokenScopes(t *testing.T) {
	e := setup(t)
	e.bucket()
	e.serve("ws.example.org")
	root, alice := e.admin(), e.alice()
	tpl := e.template()

	// Custom role holding ONLY workspace:maintain + storage:maintain (no :read, no team:read).
	expect(t, e.POST("/v1/roles", root, map[string]any{
		"name":        "maintainer",
		"permissions": []string{"workspace:maintain", "storage:maintain"},
	}).status, http.StatusCreated)
	expect(t, e.POST("/v1/users", root, map[string]any{
		"username": "maint", "password": "maint-password", "roles": []string{"user", "maintainer"},
	}).status, http.StatusCreated)
	maint := e.login("maint", "maint-password")

	wsID := e.workspace(alice, tpl, nil)["id"].(string)
	volID := e.POST("/v1/volumes", alice, map[string]any{"name": "v", "size_mb": 512, "worker_id": e.local.String()}).get("id").(string)
	e.reconcile()

	// Maintain-only custom role can inspect and operate, and gets 403 (not 404) on denied writes/opens.
	expect(t, e.GET("/v1/workspaces/"+wsID, maint).status, http.StatusOK)
	expect(t, e.GET("/v1/workspaces/"+wsID+"/usage", maint).status, http.StatusOK)
	expect(t, num(e.GET("/v1/workspaces?all=true", maint).get("total")), 1)
	expect(t, e.GET("/v1/volumes/"+volID, maint).status, http.StatusOK)
	expect(t, num(e.GET("/v1/volumes?all=true", maint).get("total")) >= 1, true)
	expect(t, e.POST("/v1/workspaces/"+wsID+"/stop", maint, nil).status, http.StatusOK)
	expect(t, e.POST("/v1/workspaces/"+wsID+"/session", maint, map[string]any{}).status, http.StatusForbidden)
	expect(t, e.POST("/v1/workspaces/"+wsID+"/token", maint, nil).status, http.StatusForbidden)
	expect(t, e.GET("/v1/workspaces/"+wsID+"/variables", maint).status, http.StatusForbidden)
	expect(t, e.PATCH("/v1/workspaces/"+wsID, maint, map[string]any{"name": "no"}).status, http.StatusForbidden)
	expect(t, e.POST("/v1/volumes/"+volID+"/clone", maint, map[string]any{"name": "no"}).status, http.StatusForbidden)
	expect(t, e.PATCH("/v1/volumes/"+volID, maint, map[string]any{"name": "no"}).status, http.StatusForbidden)

	// Scoped API token carrying only workspace:maintain + storage:maintain enforces route and MCP boundaries.
	e.confirm(maint, "maint-password")
	tokResp := e.POST("/v1/users/me/tokens", maint, map[string]any{
		"name":   "ops-scoped",
		"scopes": []string{"workspace:maintain", "storage:maintain"},
	})
	expect(t, tokResp.status, http.StatusCreated, tokResp.body)
	tok := tokResp.get("token").(string)
	tokH := headers{"Authorization": "Bearer " + tok}

	expect(t, e.GET("/v1/workspaces/"+wsID, tokH).status, http.StatusOK)
	expect(t, e.POST("/v1/workspaces/"+wsID+"/start", tokH, nil).status, http.StatusOK)
	expect(t, e.POST("/v1/workspaces/"+wsID+"/session", tokH, map[string]any{}).get("code"), any("insufficient_scope"))
	expect(t, e.POST("/v1/workspaces/"+wsID+"/token", tokH, nil).get("code"), any("insufficient_scope"))
	expect(t, e.GET("/v1/workspaces/"+wsID+"/variables", tokH).get("code"), any("insufficient_scope"))
	expect(t, e.PATCH("/v1/workspaces/"+wsID, tokH, map[string]any{"name": "no"}).get("code"), any("insufficient_scope"))
	expect(t, e.POST("/v1/volumes/"+volID+"/archive", tokH, nil).status, http.StatusOK)
	expect(t, e.POST("/v1/volumes/"+volID+"/clone", tokH, map[string]any{"name": "no"}).get("code"), any("insufficient_scope"))
	expect(t, e.PUT("/v1/volumes/"+volID+"/shares/"+e.personal(maint), tokH, map[string]any{"access": "clone"}).get("code"), any("insufficient_scope"))

	// MCP over /v1/mcp with the maintain-scoped token hides content/shell/config tools.
	sess := connectMCP(t, e.server.URL, tok)
	tools := listedTools(t, sess)
	for _, want := range []string{"list_workspaces", "get_workspace", "set_workspace_power", "delete_workspace", "list_volumes", "manage_volume"} {
		if !slices.Contains(tools, want) {
			t.Fatalf("maintain-scoped MCP missing %q in %v", want, tools)
		}
	}
	for _, forbid := range []string{"create_workspace", "update_workspace", "list_variables", "set_variable", "workspace_read_file", "workspace_get_tasks", "workspace_exec"} {
		if slices.Contains(tools, forbid) {
			t.Fatalf("maintain-scoped MCP unexpectedly exposed %q in %v", forbid, tools)
		}
	}
}
