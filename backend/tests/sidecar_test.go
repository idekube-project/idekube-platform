package tests

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/encoding/protojson"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/worker/gateway"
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

// accessToken is what the workspace's sidecar presents.
func (e *env) accessToken(id string) string {
	e.t.Helper()
	var token string
	if err := e.app.Deps.Pool.QueryRow(e.ctx, "SELECT access_token FROM workspaces WHERE id = $1", id).Scan(&token); err != nil {
		e.t.Fatal(err)
	}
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

func TestASidecarFollowsWhatChangesWhileItsWorkspaceRuns(t *testing.T) {
	e := setup(t)
	root, alice := e.admin(), e.alice()
	remote := e.enroll("remote", "ws.example.org")
	template := e.publish(root, tasksTemplate, "public")
	id := e.workspace(alice, template, nil)["id"].(string)
	e.reconcile()
	token := e.accessToken(id)
	remote.route(gateway.Route{ID: id, Address: "127.0.0.1", AccessToken: token})
	agent := httptest.NewServer(remote.agent.Sidecars())
	defer agent.Close()

	fetch := func(after string, token string) (*workerv1.SidecarConfig, int) {
		t.Helper()
		query := url.Values{"workspace": {id}}
		if after != "" {
			query.Set("after", after)
		}
		request, _ := http.NewRequestWithContext(e.ctx, http.MethodGet, agent.URL+"/v1/sidecar/config?"+query.Encode(), nil)
		request.Header.Set("Authorization", "Bearer "+token)
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = response.Body.Close() }()
		raw, _ := io.ReadAll(response.Body)
		cfg := &workerv1.SidecarConfig{}
		if response.StatusCode == http.StatusOK {
			if err := protojson.Unmarshal(raw, cfg); err != nil {
				t.Fatal(err)
			}
		}
		return cfg, response.StatusCode
	}
	if _, status := fetch("", "forged"); status != http.StatusForbidden {
		t.Fatalf("a forged token got %d", status)
	}
	first, status := fetch("", token)
	expect(t, status, http.StatusOK)
	expect(t, len(first.Tasks), 2)
	expect(t, first.Tasks[0].Init, "pip install -r requirements.txt")
	expect(t, len(first.Env)+len(first.AuthorizedKeys), 0)

	// A sidecar waiting for a change gets it as soon as its agent hears of it.
	waited := make(chan *workerv1.SidecarConfig, 1)
	go func() {
		cfg, _ := fetch(strconv.FormatInt(first.Revision, 10), token)
		waited <- cfg
	}()
	time.Sleep(100 * time.Millisecond)
	expect(t, e.PUT("/v1/users/me/variables/HF_TOKEN", alice, map[string]any{"value": "hf_123"}).status, http.StatusOK)
	select {
	case cfg := <-waited:
		expect(t, cfg.Env["HF_TOKEN"], "hf_123")
		if cfg.Revision <= first.Revision {
			t.Errorf("revision %d after %d", cfg.Revision, first.Revision)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("the change did not reach the sidecar")
	}

	// The workspace's own variables win over its creator's.
	own := e.PUT("/v1/workspaces/"+id+"/variables/HF_TOKEN", alice, map[string]any{"value": "hf_own"})
	expect(t, own.status, http.StatusOK, own.body)
	key := "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl"
	expect(t, e.POST("/v1/users/me/ssh-keys", alice, map[string]any{"public_key": key}).status, http.StatusCreated)
	cfg := e.sidecar(mustUUID(t, remote.id), id)
	expect(t, cfg.Env["HF_TOKEN"], "hf_own")
	expect(t, cfg.AuthorizedKeys, key+"\n")

	// Only the workspace's worker may ask, with its token.
	if _, err := ask[*workerv1.SidecarConfig](e, e.ctx, e.local, &workerv1.Sidecar{Workspace: id, AccessToken: token}); err == nil {
		t.Error("another worker was answered")
	}
	// A restart draws a new token: the old one no longer works anywhere.
	e.POST("/v1/workspaces/"+id+"/stop", alice, nil)
	e.POST("/v1/workspaces/"+id+"/start", alice, nil)
	if _, err := ask[*workerv1.SidecarConfig](e, context.Background(), mustUUID(t, remote.id), &workerv1.Sidecar{
		Workspace: id, AccessToken: token,
	}); err == nil {
		t.Error("the token of an earlier start was accepted")
	}
}

// A disabled account's keys and variables leave the sidecars of its
// workspaces at once, and come back with the account.
func TestADisabledCreatorHandsItsWorkspacesNothing(t *testing.T) {
	e := setup(t)
	root, alice := e.admin(), e.alice()
	key := "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl"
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

func TestVariablesAreCheckedAndKeptToTheirOwners(t *testing.T) {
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
func TestAnOwnersVariablesAreBoundedInAll(t *testing.T) {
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
