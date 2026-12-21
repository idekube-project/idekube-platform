package tests

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"golang.org/x/crypto/ssh"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/worker"
	"github.com/idekube-project/idekube-platform/backend/worker/sidecar"
)

const tasksTemplate = `name: tasks
image: nginx
home: /home/idekube
endpoints:
  - {name: SSH, path: /ssh, protocol: ssh}
tasks:
  - {name: deps, init: pip install -r requirements.txt}
  - {name: serve, command: python -m http.server}
`

func (e *env) workspaceTokens(id string) (string, string) {
	e.t.Helper()
	var sealed []byte
	e.scan(&sealed, "SELECT sealed_tokens FROM workspaces WHERE id = $1 AND access_token = '' AND sidecar_token = ''", id)
	raw, err := e.app.Deps.Signer.Open(sealed)
	if err != nil {
		e.t.Fatal(err)
	}
	var pair struct{ Access, Sidecar string }
	if err := json.Unmarshal(raw, &pair); err != nil {
		e.t.Fatal(err)
	}
	return pair.Access, pair.Sidecar
}

func (e *env) sidecarToken(id string) string {
	_, token := e.workspaceTokens(id)
	return token
}

func (e *env) accessToken(id string) string {
	token, _ := e.workspaceTokens(id)
	return token
}

// sidecar is what the control plane serves a workspace's sidecar, as its worker asks.
func (e *env) sidecar(worker uuid.UUID, id string) *workerv1.SidecarConfig {
	e.t.Helper()
	cfg, err := ask[*workerv1.SidecarConfig](e, e.ctx, worker, &workerv1.Sidecar{Workspace: id, AccessToken: e.accessToken(id)})
	if err != nil {
		e.t.Fatal(err)
	}
	return cfg
}

func TestWorkspaces_SidecarFollowsChangesWhileRunning(t *testing.T) {
	e := setup(t)
	root, alice := e.admin(), e.alice()
	remote := e.enroll("remote", "ws.example.org")
	template := e.publish(root, tasksTemplate, "public")
	id := e.workspace(alice, template, nil)["id"].(string)
	e.reconcile()
	token := e.accessToken(id)

	// A real sidecar, which its agent configures as soon as it runs.
	dir := t.TempDir()
	listener, err := new(net.ListenConfig).Listen(e.ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	_ = listener.Close()
	ctx, cancel := context.WithCancel(e.ctx)
	ran := make(chan error, 1)
	go func() {
		ran <- sidecar.New(sidecar.Options{Workspace: id, Token: token, AgentToken: e.sidecarToken(id), Dir: dir,
			TasksDir: t.TempDir(), Listen: address, Log: slog.New(slog.DiscardHandler)}).Run(ctx)
	}()
	defer func() {
		cancel()
		if err := <-ran; err != nil {
			t.Error("the sidecar failed:", err)
		}
	}()
	e.eventually("the sidecar listens", func() bool {
		conn, err := new(net.Dialer).DialContext(e.ctx, "tcp", address)
		if err != nil {
			return false
		}
		_ = conn.Close()
		return true
	})
	remote.sidecarRuns(worker.SidecarTarget{Workspace: id, Address: address, Token: e.sidecarToken(id), AccessToken: token, Container: "c1"})
	read := func(name string) string {
		raw, _ := os.ReadFile(filepath.Join(dir, name))
		return string(raw)
	}
	e.eventually("the sidecar is configured", func() bool { return read("revision") != "" })
	if !strings.Contains(read("tasks.sh"), "pip install -r requirements.txt") || strings.Contains(read("env.sh"), "export") {
		t.Fatalf("got tasks %q, env %q", read("tasks.sh"), read("env.sh"))
	}

	// A change reaches the sidecar as soon as its agent hears of it.
	expect(t, e.PUT("/v1/users/me/variables/HF_TOKEN", alice, map[string]any{"value": "hf_123"}).status, http.StatusOK)
	e.eventually("the change reaches the sidecar", func() bool { return strings.Contains(read("env.sh"), "hf_123") })

	// The workspace's own variables win over its creator's.
	own := e.PUT("/v1/workspaces/"+id+"/variables/HF_TOKEN", alice, map[string]any{"value": "hf_own"})
	expect(t, own.status, http.StatusOK, own.body)
	key := "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl"
	e.confirm(alice, "alice-password")
	addedKey := e.POST("/v1/users/me/ssh-keys", alice, map[string]any{"public_key": key})
	expect(t, addedKey.status, http.StatusCreated)
	e.work()
	e.eventually("the added SSH key reaches the sidecar", func() bool {
		return strings.Contains(read("ssh/authorized_keys"), key)
	})
	cfg := e.sidecar(mustUUID(t, remote.id), id)
	expect(t, cfg.Env["HF_TOKEN"], "hf_own")
	expect(t, cfg.AuthorizedKeys, key+"\n")
	expect(t, e.DELETE("/v1/users/me/ssh-keys/"+addedKey.get("id").(string), alice).status, http.StatusNoContent)
	e.work()
	e.eventually("the deleted SSH key leaves the sidecar", func() bool {
		return !strings.Contains(read("ssh/authorized_keys"), key)
	})

	// Only the workspace's worker may ask, with its token.
	if _, err := ask[*workerv1.SidecarConfig](e, e.ctx, e.local, &workerv1.Sidecar{Workspace: id, AccessToken: token}); err == nil {
		t.Error("another worker was answered")
	}
	// A restart draws a new token: the old one no longer works anywhere.
	expect(t, e.POST("/v1/workspaces/"+id+"/stop", alice, nil).status, http.StatusOK)
	expect(t, e.POST("/v1/workspaces/"+id+"/start", alice, nil).status, http.StatusOK)
	if _, err := ask[*workerv1.SidecarConfig](e, context.Background(), mustUUID(t, remote.id), &workerv1.Sidecar{
		Workspace: id, AccessToken: token,
	}); err == nil {
		t.Error("the token of an earlier start was accepted")
	}
}

// A disabled account's keys and variables leave the sidecars of its
// workspaces at once, and come back with the account.
func TestWorkspaces_DisabledCreatorHandsWorkspacesNothing(t *testing.T) {
	e := setup(t)
	root, alice := e.admin(), e.alice()
	key := "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl"
	e.confirm(alice, "alice-password")
	expect(t, e.POST("/v1/users/me/ssh-keys", alice, map[string]any{"public_key": key}).status, http.StatusCreated)
	expect(t, e.PUT("/v1/users/me/variables/HF_TOKEN", alice, map[string]any{"value": "hf_123"}).status, http.StatusOK)
	e.serve("ws.example.org")
	id := e.workspace(alice, e.template(), nil)["id"].(string)
	e.reconcile()
	before := e.sidecar(e.local, id)
	expect(t, before.AuthorizedKeys, key+"\n")
	expect(t, before.Env["HF_TOKEN"], "hf_123")

	user := e.GET("/v1/users/me", alice).get("id").(string)
	expect(t, e.PATCH("/v1/users/"+user, root, map[string]any{"status": "disabled"}).status, http.StatusOK)
	disabled := e.sidecar(e.local, id)
	if disabled.Revision <= before.Revision {
		t.Errorf("revision %d after %d: the sidecar is not told", disabled.Revision, before.Revision)
	}
	expect(t, disabled.AuthorizedKeys, "")
	expect(t, len(disabled.Env), 0)

	expect(t, e.PATCH("/v1/users/"+user, root, map[string]any{"status": "active"}).status, http.StatusOK)
	expect(t, e.sidecar(e.local, id).AuthorizedKeys, key+"\n")
}

func TestWorkspaces_VariablesCheckedAndKeptToOwners(t *testing.T) {
	e := setup(t)
	alice := e.alice()
	for name, value := range map[string]string{"1ABC": "x", "A-B": "x", "IDEKUBE_TOKEN": "x", "LD_PRELOAD": "x", "OK": "two\nlines"} {
		expect(t, e.PUT("/v1/users/me/variables/"+url.PathEscape(name), alice, map[string]any{"value": value}).status,
			http.StatusUnprocessableEntity, name)
	}
	expect(t, e.PUT("/v1/users/me/variables/API_KEY", alice, map[string]any{"value": "s3cret"}).status, http.StatusOK)
	expect(t, e.PUT("/v1/users/me/variables/API_KEY", alice, map[string]any{"value": "rotated"}).status, http.StatusOK)
	listed := e.GET("/v1/users/me/variables", alice)
	expect(t, listed.get(0, "value").(string), "rotated")
	var stored []byte
	if err := e.app.Deps.Pool.QueryRow(e.ctx, "SELECT value FROM variables WHERE name = 'API_KEY'").Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if string(stored) == "rotated" {
		t.Error("a value is stored in the clear")
	}

	// A workspace of a shared team does not get its creator's variables:
	// the team's administrators may open it.
	course := e.POST("/v1/teams", alice, map[string]any{"name": "course"}).get("id").(string)
	shared := e.workspace(alice, e.template(), map[string]any{"team_id": course})["id"].(string)
	personal := e.workspace(alice, e.template(), map[string]any{"name": "own"})["id"].(string)
	expect(t, len(e.sidecar(e.local, shared).Env), 0)
	expect(t, e.sidecar(e.local, personal).Env["API_KEY"], "rotated")

	bob := e.user("bob")
	expect(t, e.GET("/v1/workspaces/"+personal+"/variables", bob).status, http.StatusNotFound)
	expect(t, e.DELETE("/v1/users/me/variables/API_KEY", alice).status, http.StatusNoContent)
	expect(t, e.DELETE("/v1/users/me/variables/API_KEY", alice).status, http.StatusNotFound)
	expect(t, e.GET("/v1/audit?action=user.variable_", e.admin()).get("total").(json.Number).String(), "3")
}

// What one owner holds is bounded in all, as a sidecar is handed it in one
// message; a variable may still be replaced once the bound is reached.
func TestWorkspaces_OwnersVariablesBoundedInAll(t *testing.T) {
	extended(t)
	e := setup(t)
	alice := e.alice()
	large := strings.Repeat("x", 32000)
	for i := range 8 {
		expect(t, e.PUT(fmt.Sprintf("/v1/users/me/variables/LARGE_%d", i), alice, map[string]any{"value": large}).status, http.StatusOK)
	}
	refused := e.PUT("/v1/users/me/variables/ONE_MORE", alice, map[string]any{"value": large})
	expect(t, refused.status, http.StatusConflict, refused.body)
	expect(t, refused.get("code").(string), "variables_too_large")
	expect(t, e.PUT("/v1/users/me/variables/LARGE_0", alice, map[string]any{"value": "short"}).status, http.StatusOK)
	expect(t, e.PUT("/v1/users/me/variables/ONE_MORE", alice, map[string]any{"value": "small"}).status, http.StatusOK)
}

func genTestSSHKey(t *testing.T) string {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	sshPub, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sshPub)))
}

func TestWorkspaces_SSHKeysLivePushAndRevocation(t *testing.T) {
	e := setup(t)
	root, alice := e.admin(), e.alice()
	sshTmpl := e.template()

	k1, k2, k3 := genTestSSHKey(t), genTestSSHKey(t), genTestSSHKey(t)
	rsa1024, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatal(err)
	}
	sshRSA1024, err := ssh.NewPublicKey(&rsa1024.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	weakRSA := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sshRSA1024)))

	// Adversarial SSH key inputs are rejected with 422 invalid.
	tooMany := make([]string, 51)
	for i := range tooMany {
		tooMany[i] = k1
	}
	for name, bad := range map[string][]string{
		"options":    {`command="/bin/sh" ` + k1},
		"multi-line": {k1 + "\n" + k2},
		"rsa-1024":   {weakRSA},
		"too-many":   tooMany,
		"oversized":  {k1 + " " + strings.Repeat("x", 16385)},
	} {
		r := e.POST("/v1/workspaces", alice, map[string]any{
			"name": "bad-" + name, "template_id": sshTmpl, "ssh_keys": bad,
		})
		expect(t, r.status, http.StatusUnprocessableEntity, name)
		expect(t, r.get("code").(string), "invalid", name)
	}

	// Create workspace with workspace-level ssh_keys (comments stripped, deduplicated).
	created := e.workspace(alice, sshTmpl, map[string]any{
		"ssh_keys": []string{k1 + " alice@laptop", k1 + " duplicate"},
	})
	id := created["id"].(string)
	expect(t, len(created["ssh_keys"].([]any)), 1)
	expect(t, created["ssh_keys"].([]any)[0].(string), k1)
	e.reconcile()

	// Add creator's personal SSH keys (including duplicate k1 and distinct k2): merged & deduplicated.
	e.confirm(alice, "alice-password")
	expect(t, e.POST("/v1/users/me/ssh-keys", alice, map[string]any{"public_key": k1}).status, http.StatusCreated)
	expect(t, e.POST("/v1/users/me/ssh-keys", alice, map[string]any{"public_key": k2}).status, http.StatusCreated)
	cfg := e.sidecar(e.local, id)
	expect(t, strings.Count(cfg.AuthorizedKeys, k1), 1)
	expect(t, strings.Count(cfg.AuthorizedKeys, k2), 1)

	// Live-push PATCH ssh_keys bumps config_revision WITHOUT bumping generation or restarting pod.
	var genBefore int32
	var revBefore int64
	e.scan(&genBefore, "SELECT generation FROM workspaces WHERE id = $1", id)
	e.scan(&revBefore, "SELECT config_revision FROM workspaces WHERE id = $1", id)
	commandsBefore := e.driver.commands

	patched := e.PATCH("/v1/workspaces/"+id, alice, map[string]any{"ssh_keys": []string{k3 + " deploy"}})
	expect(t, patched.status, http.StatusOK, patched.body)
	expect(t, len(patched.get("ssh_keys").([]any)), 1)
	expect(t, patched.get("ssh_keys", 0).(string), k3)

	var genAfter int32
	var revAfter int64
	e.scan(&genAfter, "SELECT generation FROM workspaces WHERE id = $1", id)
	e.scan(&revAfter, "SELECT config_revision FROM workspaces WHERE id = $1", id)
	expect(t, genAfter, genBefore)
	if revAfter <= revBefore {
		t.Fatalf("config_revision %d did not advance past %d", revAfter, revBefore)
	}
	e.reconcile()
	expect(t, e.driver.commands, commandsBefore)
	afterCfg := e.sidecar(e.local, id)
	expect(t, strings.Contains(afterCfg.AuthorizedKeys, k3), true)
	expect(t, strings.Contains(afterCfg.AuthorizedKeys, k1), true)
	expect(t, strings.Contains(afterCfg.AuthorizedKeys, k2), true)

	// Repeating the same ssh_keys or omitting ssh_keys does not bump config_revision.
	expect(t, e.PATCH("/v1/workspaces/"+id, alice, map[string]any{"ssh_keys": []string{k3}}).status, http.StatusOK)
	var revSame int64
	e.scan(&revSame, "SELECT config_revision FROM workspaces WHERE id = $1", id)
	expect(t, revSame, revAfter)

	expect(t, e.PATCH("/v1/workspaces/"+id, alice, map[string]any{"name": "renamed"}).status, http.StatusOK)
	e.scan(&revSame, "SELECT config_revision FROM workspaces WHERE id = $1", id)
	expect(t, revSame, revAfter)
	expect(t, e.GET("/v1/workspaces/"+id, alice).get("ssh_keys", 0).(string), k3)

	// Disabling personal workspace owner revokes ALL SSH keys (account + workspace).
	aliceID := e.GET("/v1/users/me", alice).get("id").(string)
	expect(t, e.PATCH("/v1/users/"+aliceID, root, map[string]any{"status": "disabled"}).status, http.StatusOK)
	expect(t, e.sidecar(e.local, id).AuthorizedKeys, "")
	expect(t, e.PATCH("/v1/users/"+aliceID, root, map[string]any{"status": "active"}).status, http.StatusOK)
	alice = e.login("alice", "alice-password")
	expect(t, strings.Contains(e.sidecar(e.local, id).AuthorizedKeys, k3), true)

	// Clearing ssh_keys with [] removes workspace key immediately without restart.
	cleared := e.PATCH("/v1/workspaces/"+id, alice, map[string]any{"ssh_keys": []string{}})
	expect(t, cleared.status, http.StatusOK, cleared.body)
	expect(t, len(cleared.get("ssh_keys").([]any)), 0)
	expect(t, strings.Contains(e.sidecar(e.local, id).AuthorizedKeys, k3), false)

	// Shared team workspace keeps workspace ssh_keys even if creator is disabled, and admin can clear them.
	course := e.POST("/v1/teams", alice, map[string]any{"name": "course"}).get("id").(string)
	sharedID := e.workspace(alice, sshTmpl, map[string]any{
		"name": "shared", "team_id": course, "ssh_keys": []string{k3},
	})["id"].(string)
	e.reconcile()
	expect(t, e.PATCH("/v1/users/"+aliceID, root, map[string]any{"status": "disabled"}).status, http.StatusOK)
	expect(t, e.sidecar(e.local, sharedID).AuthorizedKeys, k3+"\n")
	expect(t, e.PATCH("/v1/workspaces/"+sharedID, root, map[string]any{"ssh_keys": []string{}}).status, http.StatusOK)
	expect(t, e.sidecar(e.local, sharedID).AuthorizedKeys, "")
	expect(t, e.PATCH("/v1/users/"+aliceID, root, map[string]any{"status": "active"}).status, http.StatusOK)
	alice = e.login("alice", "alice-password")

	// Non-SSH template never serves SSH keys even when workspace ssh_keys are set.
	noSSHTmpl := e.publish(root, "name: web\nimage: nginx\nendpoints:\n  - {name: Web, path: /}\n", "public")
	noSSHID := e.workspace(alice, noSSHTmpl, map[string]any{
		"name": "web", "ssh_keys": []string{k1},
	})["id"].(string)
	e.reconcile()
	expect(t, e.sidecar(e.local, noSSHID).AuthorizedKeys, "")
}

func TestWorkspaces_RootTasksGatedByWorkerFeatureAndPropagatedToSidecar(t *testing.T) {
	e := setup(t)
	root, alice := e.admin(), e.alice()

	rootTpl := e.publish(root, `name: root-tpl
image: nginx
health: ""
resources: {cpu: 500m, memory: 512Mi, storage: 1Gi}
tasks:
  - name: sys-setup
    root: true
    init: mkdir -p /etc/idekube
  - name: user-deps
    init: echo ok
`, "public")
	plainTpl := e.publish(root, `name: plain-tpl
image: nginx
health: ""
resources: {cpu: 500m, memory: 512Mi, storage: 1Gi}
tasks:
  - name: user-deps
    init: echo ok
`, "public")

	// Enroll a legacy worker lacking worker.TaskRoot.
	createdWorker := e.POST("/v1/workers", root, map[string]any{"name": "legacy-worker"})
	expect(t, createdWorker.status, http.StatusCreated, createdWorker.body)
	legacyID := createdWorker.get("worker", "id").(string)
	legacyFeatures := make([]worker.Feature, 0, len(features))
	for _, f := range features {
		if f != worker.TaskRoot {
			legacyFeatures = append(legacyFeatures, f)
		}
	}
	e.runAgent(createdWorker.get("token").(string), "legacy-worker", "legacy.example.org",
		&fakeCluster{FakeDriver: fakeDriver(), features: legacyFeatures})
	e.eventually("legacy agent reports features", func() bool {
		agents, _ := e.GET("/v1/workers/"+legacyID, root).get("agents").([]any)
		return len(agents) == 1
	})
	expect(t, e.PATCH("/v1/workers/"+legacyID, root, map[string]any{"state": "active"}).status, http.StatusOK)

	// 1. Creating a root-task workspace on a legacy worker fails with 422 worker_outdated.
	refusedCreate := e.POST("/v1/workspaces", alice, map[string]any{
		"name": "root-legacy", "template_id": rootTpl, "worker_id": legacyID,
	})
	expect(t, refusedCreate.status, http.StatusUnprocessableEntity, refusedCreate.body)
	expect(t, refusedCreate.get("code").(string), "worker_outdated")

	// 2. Switching a plain workspace on the legacy worker to a root-task template fails with 422 worker_outdated.
	plainWS := e.workspace(alice, plainTpl, map[string]any{"name": "plain-legacy", "worker_id": legacyID})
	plainID := plainWS["id"].(string)
	refusedUpdate := e.PATCH("/v1/workspaces/"+plainID, alice, map[string]any{"template_id": rootTpl})
	expect(t, refusedUpdate.status, http.StatusUnprocessableEntity, refusedUpdate.body)
	expect(t, refusedUpdate.get("code").(string), "worker_outdated")

	// 3. When plainTpl publishes a new revision with a root task, restart succeeds on e.local
	// while restart and stop+start on the legacy worker fail with 422 worker_outdated.
	plainLocalID := e.workspace(alice, plainTpl, map[string]any{"name": "plain-local", "worker_id": e.local.String()})["id"].(string)
	expect(t, e.PUT("/v1/templates/"+plainTpl+"/draft", root, map[string]any{"source": `name: plain-tpl
image: nginx
health: ""
resources: {cpu: 500m, memory: 512Mi, storage: 1Gi}
tasks:
  - name: sys-upgrade
    root: true
    init: mkdir -p /etc/idekube
`}).status, http.StatusOK)
	expect(t, e.POST("/v1/templates/"+plainTpl+"/revisions/2/submit", root, nil).status, http.StatusOK)
	expect(t, e.POST("/v1/templates/"+plainTpl+"/revisions/2/approve", root, map[string]any{}).status, http.StatusOK)
	refusedRestart := e.POST("/v1/workspaces/batch", alice, map[string]any{
		"ids": []string{plainLocalID, plainID}, "action": "restart",
	})
	expect(t, refusedRestart.status, http.StatusOK, refusedRestart.body)
	expect(t, refusedRestart.get("succeeded", 0).(string), plainLocalID)
	expect(t, refusedRestart.get("failed", plainID, "code").(string), "worker_outdated")
	expect(t, e.POST("/v1/workspaces/"+plainID+"/stop", alice, nil).status, http.StatusOK)
	refusedStart := e.POST("/v1/workspaces/"+plainID+"/start", alice, nil)
	expect(t, refusedStart.status, http.StatusUnprocessableEntity, refusedStart.body)
	expect(t, refusedStart.get("code").(string), "worker_outdated")

	// 4. Creating on a worker that advertises task.root.v1 succeeds and propagates Root/RootTasks.
	ws := e.workspace(alice, rootTpl, map[string]any{"name": "root-ok", "worker_id": e.local.String()})
	wsID := ws["id"].(string)
	e.reconcile()
	spec := e.driver.workspace(wsID)
	if spec == nil || !spec.RootTasks {
		t.Fatalf("reconciled WorkspaceSpec.RootTasks = %v, want true", spec)
	}
	cfg := e.sidecar(e.local, wsID)
	if len(cfg.Tasks) != 2 || !cfg.Tasks[0].Root || cfg.Tasks[0].Name != "sys-setup" || cfg.Tasks[1].Root {
		t.Fatalf("SidecarConfig.Tasks = %+v", cfg.Tasks)
	}
}
