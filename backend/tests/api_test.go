package tests

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/security"
	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/modules/auth"
	workers "github.com/idekube-project/idekube-platform/backend/modules/worker"
	"github.com/idekube-project/idekube-platform/backend/worker"
)

func num(v any) int64 {
	n, _ := v.(json.Number).Int64()
	return n
}

func TestLoginRefreshLogout(t *testing.T) {
	e := setup(t)
	expect(t, e.POST("/v1/auth/login", nil, map[string]any{"username": "admin", "password": "nope"}).status, 401)
	tokens := e.POST("/v1/auth/login", nil, admin)
	tokens.body = tokens.get("tokens")
	refresh := func(token any) response {
		return e.POST("/v1/auth/refresh", nil, map[string]any{"refresh_token": token})
	}
	rotated := refresh(tokens.get("refresh_token"))
	expect(t, rotated.status, 200)
	// A client that lost the answer and asks again gets the same successor...
	again := refresh(tokens.get("refresh_token"))
	expect(t, again.get("refresh_token"), rotated.get("refresh_token"))
	next := refresh(rotated.get("refresh_token"))
	expect(t, next.status, 200)
	expect(t, refresh(tokens.get("refresh_token")).get("refresh_token"), rotated.get("refresh_token"))
	// ...for a minute.
	original := e.app.Deps.Bus.Key("refresh", hex.EncodeToString(security.Digest(tokens.get("refresh_token").(string))))
	valkey := e.app.Deps.Bus.Client
	if ttl, _ := valkey.Do(e.ctx, valkey.B().Ttl().Key(original).Build()).AsInt64(); ttl <= 0 || ttl > 60 {
		t.Fatalf("a rotated token lives %ds", ttl)
	}
	expect(t, valkey.Do(e.ctx, valkey.B().Del().Key(original).Build()).Error(), nil)
	expect(t, refresh(tokens.get("refresh_token")).status, 401)
	// Signing out ends the session, whichever of its tokens is presented.
	e.POST("/v1/auth/logout", nil, map[string]any{"refresh_token": rotated.get("refresh_token")})
	expect(t, refresh(rotated.get("refresh_token")).status, 401)
	expect(t, refresh(next.get("refresh_token")).status, 401)

	me := e.GET("/v1/users/me", headers{"Authorization": "Bearer " + tokens.get("access_token").(string)})
	expect(t, len(me.get("permissions").([]any)), 1)
	expect(t, me.get("permissions", 0).(string), "*")
	if me.get("personal_team_id") == nil {
		t.Fatal("the bootstrap administrator has no personal team")
	}
	failures := e.GET("/v1/audit?action=auth.login_failed", e.admin())
	expect(t, num(failures.get("total")), 1)
}

func TestPermissionsFollowRoles(t *testing.T) {
	e := setup(t)
	root, alice := e.admin(), e.alice()
	expect(t, e.GET("/v1/users", alice).status, 403)
	expect(t, e.GET("/v1/settings", alice).status, 403)
	expect(t, e.GET("/v1/users", nil).status, 401)

	promoted := e.POST("/v1/users", root, map[string]any{"username": "bob", "password": "bob-password", "roles": []string{"admin", "user"}})
	bob := e.login("bob", "bob-password")
	// An admin cannot hand out or touch a role that exceeds its own.
	expect(t, e.POST("/v1/users", bob, map[string]any{"username": "eve", "roles": []string{"super_admin"}}).status, 403)
	found := e.GET("/v1/users?q=admin&role=super_admin", bob).get("items", 0, "id").(string)
	expect(t, e.PATCH("/v1/users/"+found, bob, map[string]any{"status": "disabled"}).status, 403)
	expect(t, e.PATCH("/v1/users/"+promoted.get("id").(string), bob, map[string]any{"roles": []string{"user"}}).status, 403)
	expect(t, e.POST("/v1/users", root, map[string]any{"username": "ALICE"}).status, 409)
}

func TestWorkspaceLifecycle(t *testing.T) {
	e := setup(t)
	alice, template := e.alice(), e.template()
	created := e.workspace(alice, template, nil)
	expect(t, created["phase"].(string), "starting")
	expect(t, created["creator_name"].(string), "alice")
	expect(t, created["personal"].(bool), true)
	expect(t, created["url"], nil)
	e.reconcile()

	id := created["id"].(string)
	spec := e.driver.workspace(id)
	if !spec.Running || spec.CpuM != 1000 || spec.Env["IDEKUBE_USER"] != "alice" {
		t.Fatalf("unexpected spec %v", spec)
	}

	// Renaming must not touch what the worker runs, or it would restart the workspace.
	expect(t, e.PATCH("/v1/workspaces/"+id, alice, map[string]any{"name": "renamed"}).status, http.StatusOK)
	e.reconcile()
	if e.driver.workspace(id) != spec {
		t.Fatal("a rename reached the worker")
	}
	volumes := e.GET("/v1/volumes?workspace_id="+id, alice).get("items").([]any)
	expect(t, len(volumes), 1)
	home := volumes[0].(map[string]any)
	expect(t, home["phase"].(string), "ready")
	expect(t, num(home["size_mb"]), 1024)
	expect(t, home["auto_delete"].(bool), true)
	expect(t, len(spec.Mounts), 1)
	expect(t, spec.Mounts[0].VolumeId, home["id"].(string))
	expect(t, spec.Mounts[0].Path, "/home/idekube")
	expect(t, e.GET("/v1/workspaces/"+id, alice).get("phase").(string), "running")

	expect(t, e.POST("/v1/workspaces/"+id+"/stop", alice, nil).get("phase").(string), "stopping")
	e.reconcile()
	if e.driver.workspace(id).Running {
		t.Fatal("still running")
	}
	expect(t, e.GET("/v1/workspaces/"+id, alice).get("phase").(string), "stopped")

	// Resources can change at any time; the worker receives the new spec.
	expect(t, e.PATCH("/v1/workspaces/"+id, alice, map[string]any{"cpu_m": 2000}).status, 200)
	e.POST("/v1/workspaces/"+id+"/start", alice, nil)
	e.reconcile()
	if spec := e.driver.workspace(id); spec.CpuM != 2000 || !spec.Running {
		t.Fatalf("unexpected spec %v", spec)
	}

	expect(t, e.DELETE("/v1/workspaces/"+id, alice).status, 204)
	expect(t, e.GET("/v1/workspaces/"+id, alice).get("phase").(string), "deleting")
	e.reconcile()
	expect(t, e.GET("/v1/workspaces/"+id, alice).status, 404)
	if e.driver.workspace(id) != nil || e.driver.volumes[home["id"].(string)] != nil {
		t.Fatal("left behind in the cluster")
	}
	expect(t, num(e.GET("/v1/volumes", alice).get("total")), 0)
}

func TestFailureIsReportedAndRecovers(t *testing.T) {
	e := setup(t)
	alice, template := e.alice(), e.template()
	e.driver.set(&workerv1.Observation{Phase: workerv1.Phase_PHASE_FAILED, Message: "ImagePullBackOff: no such image"}, nil)
	id := e.workspace(alice, template, nil)["id"].(string)
	if _, err := e.reconciler("workspaces").RunOnce(e.ctx); err != nil {
		t.Fatal(err)
	}
	seen := e.GET("/v1/workspaces/"+id, alice)
	expect(t, seen.get("phase").(string), "failed")
	expect(t, seen.get("status_message").(string), "ImagePullBackOff: no such image")

	e.driver.set(nil, nil)
	e.exec("UPDATE workspaces SET reconcile_at = NULL WHERE id = $1", id)
	e.POST("/v1/workspaces/"+id+"/stop", alice, nil)
	e.POST("/v1/workspaces/"+id+"/start", alice, nil)
	e.reconcile()
	expect(t, e.GET("/v1/workspaces/"+id, alice).get("phase").(string), "running")
}

func TestQuotaHoldsUnderConcurrency(t *testing.T) {
	e := setup(t)
	root, alice, template := e.admin(), e.alice(), e.template()
	personal := e.personal(alice)
	quota := map[string]any{"workspaces": 2, "cpu_m": 8000, "memory_mb": 8192, "storage_mb": 8192, "gpu": 0}
	expect(t, e.PATCH("/v1/teams/"+personal, root, map[string]any{"quota": quota}).status, 200)

	responses := make([]response, 6)
	var wg sync.WaitGroup
	for i := range responses {
		wg.Go(func() {
			responses[i] = e.POST("/v1/workspaces", alice, map[string]any{"name": "w", "template_id": template})
		})
	}
	wg.Wait()
	var statuses []int
	first := ""
	for _, r := range responses {
		statuses = append(statuses, r.status)
		switch r.status {
		case 201:
			first = cmpOr(first, r.get("id").(string))
		case 422:
			expect(t, r.get("code").(string), "quota_exceeded.workspaces")
		}
	}
	slices.Sort(statuses)
	expect(t, slices.Equal(statuses, []int{201, 201, 422, 422, 422, 422}), true, statuses)
	used := e.GET("/v1/teams/"+personal, alice).get("usage", "used").(map[string]any)
	for dimension, want := range map[string]int64{"workspaces": 2, "cpu_m": 2000, "memory_mb": 2048, "storage_mb": 2048, "gpu": 0} {
		expect(t, num(used[dimension]), want, dimension)
	}

	// A stopped workspace gives its compute back but keeps its storage.
	e.POST("/v1/workspaces/"+first+"/stop", alice, nil)
	used = e.GET("/v1/teams/"+personal, alice).get("usage", "used").(map[string]any)
	expect(t, num(used["cpu_m"]), 1000)
	expect(t, num(used["storage_mb"]), 2048)
	expect(t, e.PATCH("/v1/workspaces/"+first, alice, map[string]any{"memory_mb": 9000}).status, 200)
	expect(t, e.POST("/v1/workspaces/"+first+"/start", alice, nil).get("code").(string), "quota_exceeded.memory_mb")
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func TestIsolationBetweenUsers(t *testing.T) {
	e := setup(t)
	root, alice, template := e.admin(), e.alice(), e.template()
	e.POST("/v1/users", root, map[string]any{"username": "bob", "password": "bob-password"})
	bob := e.login("bob", "bob-password")
	id := e.workspace(alice, template, nil)["id"].(string)

	expect(t, e.GET("/v1/workspaces/"+id, bob).status, 404)
	expect(t, e.DELETE("/v1/workspaces/"+id, bob).status, 404)
	expect(t, num(e.GET("/v1/workspaces?all=true", bob).get("total")), 0)
	expect(t, num(e.GET("/v1/workspaces?all=true&q=ali", root).get("total")), 1)
	expect(t, num(e.GET("/v1/workspaces", root).get("total")), 0)

	batch := e.POST("/v1/workspaces/batch", root, map[string]any{"ids": []string{id, "missing"}, "action": "stop"})
	expect(t, len(batch.get("succeeded").([]any)), 1)
	expect(t, batch.get("succeeded", 0).(string), id)
	expect(t, batch.get("failed", "missing", "code").(string), "not_found")
	expect(t, batch.get("failed", "missing", "message").(string), "workspace not found")
}

func TestVolumes(t *testing.T) {
	e := setup(t)
	alice, template := e.alice(), e.template()
	id := e.workspace(alice, template, map[string]any{"start": false})["id"].(string)
	data := e.POST("/v1/volumes", alice, map[string]any{"name": "data", "size_mb": 512}).get("id").(string)
	home := e.GET("/v1/volumes?workspace_id="+id, alice).get("items", 0, "id").(string)
	mount := func(more ...map[string]any) response {
		return e.PUT("/v1/workspaces/"+id+"/mounts", alice, map[string]any{
			"mounts": append([]map[string]any{{"volume_id": home, "mount_path": "/home/idekube"}}, more...),
		})
	}
	expect(t, mount(map[string]any{"volume_id": data, "mount_path": "/data"}).status, 200)
	clash := e.POST("/v1/volumes", alice, map[string]any{"name": "other", "size_mb": 512}).get("id").(string)
	taken := mount(map[string]any{"volume_id": data, "mount_path": "/data"}, map[string]any{"volume_id": clash, "mount_path": "/data"})
	expect(t, taken.get("code").(string), "mount_path_taken")
	// A path passes from one volume to another in one change.
	expect(t, mount(map[string]any{"volume_id": clash, "mount_path": "/data"}).status, 200)
	expect(t, mount(map[string]any{"volume_id": data, "mount_path": "/data", "read_only": true}).status, 200)
	expect(t, len(e.GET("/v1/volumes/"+clash, alice).get("mounts").([]any)), 0)
	e.reconcile()
	var paths []string
	for _, m := range e.driver.workspace(id).Mounts {
		paths = append(paths, fmt.Sprint(m.Path, m.ReadOnly))
	}
	slices.Sort(paths)
	expect(t, strings.Join(paths, ","), "/datatrue,/home/idekubefalse")

	expect(t, e.DELETE("/v1/volumes/"+data, alice).get("code").(string), "volume_attached")
	expect(t, e.PATCH("/v1/volumes/"+data, alice, map[string]any{"size_mb": 256}).get("code").(string), "volume_shrink")
	expect(t, e.PATCH("/v1/volumes/"+data, alice, map[string]any{"size_mb": 1024}).status, 200)
	huge := e.POST("/v1/volumes", alice, map[string]any{"name": "huge", "size_mb": 10_000_000})
	expect(t, huge.get("code").(string), "quota_exceeded.storage_mb")

	// Deleting the workspace removes its home volume and leaves the user's own volumes.
	e.DELETE("/v1/workspaces/"+id, alice)
	e.reconcile()
	var left []string
	for _, v := range e.GET("/v1/volumes", alice).get("items").([]any) {
		v := v.(map[string]any)
		if len(v["mounts"].([]any)) > 0 {
			t.Fatalf("%v is still attached", v["name"])
		}
		left = append(left, v["name"].(string))
	}
	slices.Sort(left)
	expect(t, strings.Join(left, ","), "data,other")
	expect(t, len(e.driver.volumes), 2)
}

func TestDeletingAUserReleasesEverything(t *testing.T) {
	e := setup(t)
	root, alice, template := e.admin(), e.alice(), e.template()
	e.workspace(alice, template, nil)
	e.POST("/v1/volumes", alice, map[string]any{"name": "data", "size_mb": 512})
	e.reconcile()
	me := e.GET("/v1/users/me", alice).get("id").(string)

	expect(t, e.DELETE("/v1/users/"+me, root).status, 204)
	expect(t, e.GET("/v1/users/me", alice).status, 401)
	exists := func() bool {
		var n int
		if err := e.app.Deps.Pool.QueryRow(e.ctx, "SELECT count(*) FROM users WHERE username = 'alice'").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n > 0
	}
	e.run("user.collect_deleted")
	expect(t, exists(), true)
	e.reconcile()
	e.run("team.collect_deleted")
	e.run("user.collect_deleted")
	expect(t, exists(), false)
	expect(t, len(e.driver.workspaces)+len(e.driver.volumes), 0)
	if num(e.GET("/v1/audit?q=alice", root).get("total")) == 0 {
		t.Fatal("no audit record outlives the user")
	}
}

func TestSettingsAreTypedMaskedAndLive(t *testing.T) {
	e := setup(t)
	root := e.admin()
	provider := map[string]any{
		"name": "sso", "client_id": "idekube", "client_secret": "s3cret", "issuer": "https://sso.example.org",
	}
	saved := e.PATCH("/v1/settings/auth", root, map[string]any{"providers": []any{provider}})
	expect(t, saved.get("value", "providers", 0, "client_secret").(string), "**********")
	meta := e.GET("/v1/meta", nil)
	expect(t, meta.get("auth", "providers", 0, "name").(string), "sso")
	expect(t, meta.get("auth", "providers", 0, "display_name").(string), "sso")

	// Sending the mask back keeps the secret.
	masked := saved.get("value", "providers").([]any)
	masked[0].(map[string]any)["display_name"] = "Company SSO"
	e.PATCH("/v1/settings/auth", root, map[string]any{"providers": masked})
	live := auth.Section.Of(e.app.Deps.Settings).Providers[0]
	expect(t, live.DisplayName, "Company SSO")
	expect(t, string(live.ClientSecret), "s3cret")

	// A mask the stored value no longer stands behind, e.g. read before the
	// list was replaced, is refused rather than taken for no secret.
	e.PATCH("/v1/settings/auth", root, map[string]any{"providers": []any{map[string]any{
		"name": "other", "client_id": "x", "client_secret": "x", "issuer": "https://other.example.org",
	}}})
	stale := e.PATCH("/v1/settings/auth", root, map[string]any{"providers": masked})
	expect(t, stale.status, http.StatusUnprocessableEntity, stale.body)
	expect(t, stale.get("code").(string), "secret_unknown")
	expect(t, auth.Section.Of(e.app.Deps.Settings).Providers[0].Name, "other")

	expect(t, e.PATCH("/v1/settings/worker", root, map[string]any{"image_pull_policy": "Sometimes"}).status, 422)
	expect(t, e.PATCH("/v1/settings/nope", root, map[string]any{}).status, 404)
	e.PATCH("/v1/settings/worker", root, map[string]any{"image_pull_policy": "Always"})
	expect(t, workers.Defaults.Of(e.app.Deps.Settings).ImagePullPolicy, "Always")
}

func TestWorkspaceAccessAndIdleStop(t *testing.T) {
	e := setup(t)
	alice, template := e.alice(), e.template()
	remote := e.enroll("remote", "ws.example.org")
	created := e.workspace(alice, template, map[string]any{"idle_timeout_s": 600})
	id := created["id"].(string)
	expect(t, created["url"].(string), "https://"+id+".ws.example.org/")
	e.reconcile()

	// The worker's gateway asks over its agent's link.
	authorize := func(in *workerv1.Authorize) *workerv1.Authorized {
		t.Helper()
		out, err := remote.agent.Authorize(e.ctx, in)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	origin := "https://" + id + ".ws.example.org"
	opened := e.POST("/v1/workspaces/"+id+"/session", alice, map[string]any{"path": "/coder?folder=/x"}).get("url").(string)
	if !strings.HasPrefix(opened, origin+"/coder?folder=%2Fx&idekube_ticket=") {
		t.Fatalf("unexpected session url %s", opened)
	}
	_, ticket, _ := strings.Cut(opened, "idekube_ticket=")
	expect(t, authorize(&workerv1.Authorize{Workspace: id, Session: "forged"}).Allowed, false)
	granted := authorize(&workerv1.Authorize{Workspace: id, Ticket: ticket, Session: "stale"})
	expect(t, granted.Allowed, true)
	// The gateway remembers the decision no longer than the ticket lasts.
	expect(t, time.Until(time.UnixMilli(granted.ExpiresAt)) <= time.Minute && time.Until(time.UnixMilli(granted.ExpiresAt)) > 0, true)
	cookie, err := http.ParseSetCookie(granted.SetCookie)
	if err != nil {
		t.Fatal(err)
	}
	expect(t, cookie.Name, worker.SessionCookie)
	expect(t, cookie.Secure && cookie.HttpOnly, true)
	byCookie := authorize(&workerv1.Authorize{Workspace: id, Session: cookie.Value})
	expect(t, byCookie.Allowed, true)
	expect(t, byCookie.SetCookie, "")
	// A session is bound to one workspace, and only its worker may ask.
	expect(t, authorize(&workerv1.Authorize{Workspace: "other", Session: cookie.Value}).Allowed, false)
	elsewhere, err := ask[*workerv1.Authorized](e, e.ctx, e.local, &workerv1.Authorize{Workspace: id, Session: cookie.Value})
	if err != nil || elsewhere.Allowed {
		t.Fatalf("another worker was answered: %v, %v", elsewhere, err)
	}

	// Activity is traffic through the gateway, beyond the keep-alives of an idle tab.
	worker := mustUUID(t, remote.id)
	e.exec("UPDATE workspaces SET last_active_at = now() - interval '1 hour'")
	if _, err := e.fleet.Ask(e.ctx, worker, &workerv1.Activity{Bytes: map[string]uint64{id: 200}}); err != nil {
		t.Fatal(err)
	}
	e.run("access.sweep_idle")
	expect(t, e.GET("/v1/workspaces/"+id, alice).get("phase").(string), "stopping")

	expect(t, e.POST("/v1/workspaces/"+id+"/start", alice, nil).status, http.StatusOK)
	e.exec("UPDATE workspaces SET last_active_at = now() - interval '1 hour'")
	if _, err := e.fleet.Ask(e.ctx, worker, &workerv1.Activity{Bytes: map[string]uint64{id: 1 << 20}}); err != nil {
		t.Fatal(err)
	}
	e.run("access.sweep_idle")
	expect(t, e.GET("/v1/workspaces/"+id, alice).get("desired").(string), "running")
}

func TestDeploymentSettingsSitBelowOperatorOverrides(t *testing.T) {
	e := setup(t)
	root := e.admin()
	write := func(content string) {
		if err := os.WriteFile(e.settings, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := e.app.Deps.Settings.Reload(e.ctx); err != nil {
			t.Fatal(err)
		}
	}
	write("worker: {cpu_overcommit: 2, memory_overcommit: 3}\n")
	expect(t, workers.Defaults.Of(e.app.Deps.Settings).CPUOvercommit, 2.0)

	e.PATCH("/v1/settings/worker", root, map[string]any{"cpu_overcommit": 5})
	write("worker: {cpu_overcommit: 4, memory_overcommit: 6}\n")
	// The override wins; what the operator never touched follows the deployment.
	expect(t, workers.Defaults.Of(e.app.Deps.Settings).CPUOvercommit, 5.0)
	expect(t, workers.Defaults.Of(e.app.Deps.Settings).MemoryOvercommit, 6.0)

	e.PATCH("/v1/settings/worker", root, map[string]any{"cpu_overcommit": nil})
	expect(t, workers.Defaults.Of(e.app.Deps.Settings).CPUOvercommit, 4.0)
	expect(t, e.POST("/v1/auth/login", nil, map[string]any{"username": "admin"}).get("code").(string), "invalid")
}

func TestUnknownRoutesAnswerWithAnErrorBody(t *testing.T) {
	e := setup(t)
	missing := e.GET("/v1/nope", nil)
	expect(t, missing.status, http.StatusNotFound)
	expect(t, missing.get("code").(string), "not_found")
	wrong := e.DELETE("/v1/meta", nil)
	expect(t, wrong.status, http.StatusMethodNotAllowed)
	expect(t, wrong.get("code").(string), "method_not_allowed")
}

// What a client is told for breaking a constraint is declared by its name;
// a name that matches none would never be told.
func TestDeclaredConstraintsExist(t *testing.T) {
	e := setup(t)
	for _, name := range e.app.Deps.Errors.Constraints() {
		var found bool
		err := e.app.Deps.Pool.QueryRow(e.ctx, `SELECT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = $1)
			OR EXISTS (SELECT 1 FROM pg_class WHERE relname = $1 AND relkind = 'i')`, name).Scan(&found)
		if err != nil {
			t.Fatal(err)
		}
		if !found {
			t.Errorf("constraint %s is declared but does not exist", name)
		}
	}
}

// A request wrong in several places is told about each, for a form to show
// every field's problem at once.
func TestEveryProblemOfARequestIsTold(t *testing.T) {
	e := setup(t)
	r := e.POST("/v1/users", e.admin(), map[string]any{"username": "", "password": "short"})
	expect(t, r.status, http.StatusUnprocessableEntity, r.body)
	expect(t, r.get("code").(string), "invalid")
	details := r.get("details").([]any)
	locations := map[string]bool{}
	for _, d := range details {
		locations[dig(d, "location").(string)] = true
	}
	expect(t, locations["body.username"] && locations["body.password"], true, r.body)
}

// No statement of the platform waits on a lock, idles in a transaction or
// runs without end, unless the database URL says otherwise.
func TestConnectionsDoNotWaitForever(t *testing.T) {
	e := setup(t)
	for param, want := range db.Timeouts {
		var got string
		if err := e.app.Deps.Pool.QueryRow(e.ctx, "SELECT current_setting($1)", param).Scan(&got); err != nil {
			t.Fatal(err)
		}
		expect(t, got, want, param)
	}
}
