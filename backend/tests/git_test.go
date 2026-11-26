package tests

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

// forge is a Git host in the manner of Gitea: OAuth, a user and a list of
// repositories. A refresh token works once.
type forge struct {
	*httptest.Server
	refreshes atomic.Int32
	mu        sync.Mutex
	spent     map[string]bool
}

func (e *env) forge() *forge {
	e.t.Helper()
	f := &forge{spent: map[string]bool{}}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /login/oauth/access_token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Form.Get("grant_type") == "authorization_code" && r.Form.Get("code") == "good":
			_, _ = w.Write([]byte(`{"access_token":"t1","refresh_token":"r1","token_type":"bearer","expires_in":3600}`))
		case r.Form.Get("grant_type") == "refresh_token":
			f.refreshes.Add(1)
			f.mu.Lock()
			spent := f.spent[r.Form.Get("refresh_token")]
			f.spent[r.Form.Get("refresh_token")] = true
			f.mu.Unlock()
			if spent {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
				return
			}
			_, _ = w.Write([]byte(`{"access_token":"t2","refresh_token":"r2","token_type":"bearer","expires_in":3600}`))
		default:
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
		}
	})
	mux.HandleFunc("GET /api/v1/user", func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer t") {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"login":"alice-git"}`))
	})
	mux.HandleFunc("GET /api/v1/user/repos", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode([]map[string]any{
			{"full_name": "alice-git/project", "clone_url": f.URL + "/alice-git/project.git", "default_branch": "main", "private": true},
			{"full_name": "alice-git/notes", "clone_url": f.URL + "/alice-git/notes.git", "default_branch": "trunk", "private": false},
		})
	})
	f.Server = httptest.NewServer(mux)
	e.t.Cleanup(f.Close)
	return f
}

// gitting turns the Git plugin on with the forge as its provider.
func (e *env) gitting(f *forge) {
	e.t.Helper()
	admin := e.admin()
	expect(e.t, e.turn("git", true).status, http.StatusOK)
	e.PATCH("/v1/settings/platform", admin, map[string]any{"external_url": "https://idekube.example.org"})
	set := e.PATCH("/v1/settings/git", admin, map[string]any{
		"allow_insecure_http": true,
		"providers": []map[string]any{{
			"name": "forge", "kind": "gitea", "title": "Forge", "base_url": f.URL, "client_id": "id", "client_secret": "secret",
		}},
	})
	expect(e.t, set.status, http.StatusOK, set.body)
}

// connect has someone connect their account on the forge, as the browser would.
func (e *env) connect(h headers) string {
	e.t.Helper()
	started := e.POST("/v1/git/providers/forge/connect", h, nil)
	expect(e.t, started.status, http.StatusOK, started.body)
	sent, err := url.Parse(started.get("url").(string))
	if err != nil {
		e.t.Fatal(err)
	}
	back := e.GET("/v1/git/callback?state="+url.QueryEscape(sent.Query().Get("state"))+"&code=good", browser(started))
	expect(e.t, back.status, http.StatusFound)
	return back.header.Get("Location")
}

func TestPlugins_GitAccountConnectedThroughProvider(t *testing.T) {
	extended(t)
	e := setup(t)
	f := e.forge()
	e.gitting(f)
	alice := e.alice()
	expect(t, e.GET("/v1/meta", nil).get("git", "providers", 0, "title").(string), "Forge")

	expect(t, e.connect(alice), "https://idekube.example.org/profile?tab=git&connected=forge")
	accounts := e.GET("/v1/git/accounts", alice)
	expect(t, accounts.get(0, "login").(string), "alice-git")
	expect(t, accounts.get(0, "host").(string), f.URL)
	found := e.GET("/v1/git/repositories?account="+accounts.get(0, "id").(string)+"&q=proj", alice)
	expect(t, found.status, http.StatusOK, found.body)
	expect(t, len(found.body.([]any)), 1)
	expect(t, found.get(0, "name").(string), "alice-git/project")

	// A state is spent once.
	started := e.POST("/v1/git/providers/forge/connect", alice, nil)
	sent, _ := url.Parse(started.get("url").(string))
	state := url.QueryEscape(sent.Query().Get("state"))
	expect(t, e.GET("/v1/git/callback?state="+state+"&code=good", browser(started)).status, http.StatusFound)
	again := e.GET("/v1/git/callback?state="+state+"&code=good", browser(started))
	expect(t, again.header.Get("Location"), "https://idekube.example.org/profile?tab=git&git_error=connection_expired")
	// Nor does one finish in a browser other than the one that started it,
	// e.g. one sent a link to it: whoever opened it would connect their
	// account to the one who started it.
	started = e.POST("/v1/git/providers/forge/connect", alice, nil)
	sent, _ = url.Parse(started.get("url").(string))
	elsewhere := e.GET("/v1/git/callback?state="+url.QueryEscape(sent.Query().Get("state"))+"&code=good", nil)
	expect(t, elsewhere.header.Get("Location"), "https://idekube.example.org/profile?tab=git&git_error=connection_expired")
	refused := e.GET("/v1/git/callback?state=forged&code=good", nil)
	expect(t, strings.Contains(refused.header.Get("Location"), "git_error="), true)
	// Nobody else sees it.
	bob := e.POST("/v1/users", e.admin(), map[string]any{"username": "bob", "password": "bob-password"})
	expect(t, bob.status, http.StatusCreated)
	expect(t, len(e.GET("/v1/git/accounts", e.login("bob", "bob-password")).body.([]any)), 0)
}

const gitTemplate = `name: with repositories
image: ghcr.io/idekube-project/idekube-container-coder:latest
resources: {cpu: 1, memory: 1Gi, storage: 1Gi}
git:
  - {url: "https://git.example.org/course/starter.git", ref: v1}
`

func TestPlugins_GitCredentialsReachOnlyCreatorsPersonalWorkspaces(t *testing.T) {
	e := setup(t)
	f := e.forge()
	e.gitting(f)
	alice := e.alice()
	e.connect(alice)
	added := e.POST("/v1/git/accounts", alice, map[string]any{"url": "https://git.example.org/", "username": "al", "token": "p@ss"})
	expect(t, added.status, http.StatusCreated, added.body)
	template := e.publish(e.admin(), gitTemplate, "public")
	repos := map[string]any{"extensions": map[string]any{"git": map[string]any{
		"repositories": []map[string]any{{"url": f.URL + "/alice-git/project.git", "dir": "work/project", "mode": "ro", "shallow": true}},
	}}}
	mine := e.workspace(alice, template, repos)
	expect(t, dig(mine, "extensions", "git", "repositories", 0, "dir").(string), "work/project")
	expect(t, dig(mine, "extensions", "git", "repositories", 0, "mode").(string), "ro")
	expect(t, dig(mine, "extensions", "git", "repositories", 0, "shallow").(bool), true)
	cfg := e.sidecar(e.local, mine["id"].(string))
	expect(t, len(cfg.Provision), 2)
	expect(t, cfg.Provision[0].Dir, "starter")
	expect(t, cfg.Provision[0].GetGit().Ref, "v1")
	expect(t, cfg.Provision[1].Dir, "work/project")
	expect(t, cfg.Provision[1].GetGit().Mode, "ro")
	expect(t, cfg.Provision[1].GetGit().Shallow, true)
	expect(t, cfg.GitCredentials, "")
	host := strings.TrimPrefix(f.URL, "http://")
	expect(t, len(cfg.GitRepoCredentials), 2)
	expect(t, cfg.GitRepoCredentials[0].Host, "git.example.org")
	expect(t, cfg.GitRepoCredentials[0].Path, "course/starter")
	expect(t, cfg.GitRepoCredentials[0].Username, "al")
	expect(t, cfg.GitRepoCredentials[0].Password, "p@ss")
	expect(t, cfg.GitRepoCredentials[1].Host, host)
	expect(t, cfg.GitRepoCredentials[1].Path, "alice-git/project")
	expect(t, cfg.GitRepoCredentials[1].Username, "alice-git")
	expect(t, cfg.GitRepoCredentials[1].Password, "t1")
	expect(t, cfg.GitRepoCredentials[1].Mode, "ro")

	// A workspace with zero repositories gets zero credentials even in the personal team.
	emptyWS := e.workspace(alice, e.template(), nil)
	emptyCfg := e.sidecar(e.local, emptyWS["id"].(string))
	expect(t, emptyCfg.GitCredentials, "")
	expect(t, len(emptyCfg.GitRepoCredentials), 0)

	// In a team's workspace, which others may open, nobody's credentials go.
	course := e.team(alice, "course", nil)
	shared := e.workspace(alice, template, map[string]any{"team_id": course})
	cfg = e.sidecar(e.local, shared["id"].(string))
	expect(t, len(cfg.Provision), 1)
	expect(t, cfg.GitCredentials, "")
	expect(t, len(cfg.GitRepoCredentials), 0)

	// Nor in someone else's personal team, where its creator may put it:
	// there it is theirs to open.
	admin := e.admin()
	expect(t, e.POST("/v1/git/accounts", admin, map[string]any{"url": "https://git.example.org/", "username": "root", "token": "r00t"}).status,
		http.StatusCreated)
	expect(t, e.PUT("/v1/users/me/variables/ROOT_TOKEN", admin, map[string]any{"value": "r00t"}).status, http.StatusOK)
	given := e.workspace(admin, template, map[string]any{"team_id": e.personal(alice)})
	cfg = e.sidecar(e.local, given["id"].(string))
	expect(t, cfg.GitCredentials, "")
	expect(t, len(cfg.GitRepoCredentials), 0)
	expect(t, cfg.Env["ROOT_TOKEN"], "")
	ownCfg := e.sidecar(e.local, e.workspace(admin, template, nil)["id"].(string))
	expect(t, len(ownCfg.GitRepoCredentials), 1)
	expect(t, ownCfg.GitRepoCredentials[0].Username, "root")
	expect(t, ownCfg.GitRepoCredentials[0].Password, "r00t")
	expect(t, ownCfg.GitRepoCredentials[0].Path, "course/starter")
	expect(t, ownCfg.Env["ROOT_TOKEN"], "r00t")

	// Removing an account takes it away at once.
	before := e.sidecar(e.local, mine["id"].(string)).Revision
	deleted := e.DELETE("/v1/git/accounts/"+added.get("id").(string), alice)
	expect(t, deleted.status, http.StatusOK, deleted.body)
	expect(t, deleted.get("upstream_revoked").(bool), false)
	expect(t, deleted.get("upstream_note").(string), "personal_token")
	after := e.sidecar(e.local, mine["id"].(string))
	expect(t, after.Revision > before, true)
	expect(t, len(after.GitRepoCredentials), 1)
	expect(t, after.GitRepoCredentials[0].Host, host)

	bad := e.POST("/v1/workspaces", alice, map[string]any{"name": "x", "template_id": template, "extensions": map[string]any{
		"git": map[string]any{"repositories": []map[string]any{{"url": "https://x/a.git", "dir": "../up"}}},
	}})
	expect(t, bad.status, http.StatusUnprocessableEntity, bad.body)

	// Embedded userinfo is always rejected with git_url_userinfo.
	badUserinfo := e.POST("/v1/workspaces", alice, map[string]any{"name": "u", "template_id": template, "extensions": map[string]any{
		"git": map[string]any{"repositories": []map[string]any{{"url": "https://user:pass@x/a.git"}}},
	}})
	expect(t, badUserinfo.status, http.StatusUnprocessableEntity, badUserinfo.body)
	expect(t, badUserinfo.get("code").(string), "git_url_userinfo")
}

func TestPlugins_GitTokenRefreshedOnceBeforeExpiry(t *testing.T) {
	extended(t)
	e := setup(t)
	f := e.forge()
	e.gitting(f)
	alice := e.alice()
	e.connect(alice)
	id := e.workspace(alice, e.template(), map[string]any{"extensions": map[string]any{"git": map[string]any{
		"repositories": []map[string]any{{"url": f.URL + "/alice-git/project.git"}},
	}}})["id"].(string)
	before := e.sidecar(e.local, id).Revision
	e.run("git.refresh")
	expect(t, f.refreshes.Load(), int32(0))

	e.exec("UPDATE git_accounts SET expires_at = now() + interval '1 minute'")
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() { e.run("git.refresh") })
	}
	wg.Wait()
	expect(t, f.refreshes.Load(), int32(1))
	cfg := e.sidecar(e.local, id)
	expect(t, len(cfg.GitRepoCredentials), 1)
	expect(t, cfg.GitRepoCredentials[0].Password, "t2")
	expect(t, cfg.Revision > before, true)
}

func TestPlugins_GitRejectsPlainHTTPByDefault(t *testing.T) {
	e := setup(t)
	admin := e.admin()
	expect(t, e.turn("git", true).status, http.StatusOK)
	alice := e.alice()

	// Plain http:// PAT account is rejected by default with git_insecure_url.
	badPAT := e.POST("/v1/git/accounts", alice, map[string]any{"url": "http://git.local:3000", "username": "al", "token": "tok"})
	expect(t, badPAT.status, http.StatusUnprocessableEntity, badPAT.body)
	expect(t, badPAT.get("code").(string), "git_insecure_url")

	// Plain http:// repository on workspace creation is rejected by default with git_insecure_url.
	tpl := e.template()
	badWS := e.POST("/v1/workspaces", alice, map[string]any{"name": "h", "template_id": tpl, "extensions": map[string]any{
		"git": map[string]any{"repositories": []map[string]any{{"url": "http://git.local/org/repo.git"}}},
	}})
	expect(t, badWS.status, http.StatusUnprocessableEntity, badWS.body)
	expect(t, badWS.get("code").(string), "git_insecure_url")

	// Plain http:// provider in settings is rejected while allow_insecure_http is false.
	badSettings := e.PATCH("/v1/settings/git", admin, map[string]any{
		"providers": []map[string]any{{"name": "g", "kind": "gitea", "base_url": "http://git.local:3000", "client_id": "id", "client_secret": "s"}},
	})
	expect(t, badSettings.status, http.StatusUnprocessableEntity, badSettings.body)

	// Opting in allows plain http://.
	expect(t, e.PATCH("/v1/settings/git", admin, map[string]any{"allow_insecure_http": true}).status, http.StatusOK)
	okPAT := e.POST("/v1/git/accounts", alice, map[string]any{"url": "http://git.local:3000", "username": "al", "token": "tok"})
	expect(t, okPAT.status, http.StatusCreated, okPAT.body)

	// Publish a template with an http:// repo while opted in, create a workspace,
	// and also inject a legacy DB row with embedded userinfo.
	httpTpl := e.publish(admin, `name: http template
image: ghcr.io/idekube-project/idekube-container-coder:latest
resources: {cpu: 1, memory: 1Gi, storage: 1Gi}
git:
  - {url: "http://git.local:3000/org/app.git"}
`, "public")
	ws := e.workspace(alice, httpTpl, nil)
	e.exec(`INSERT INTO git_repositories (workspace_id, position, url, ref, dir, mode, shallow)
		VALUES ($1, 0, 'https://alice:leaked@git.example.org/org/secret.git', '', 'secret', 'rw', false)`, ws["id"].(string))

	// Turning allow_insecure_http back OFF blocks new workspaces created from the
	// http:// template even when extensions.git is omitted, AND filters both http://
	// and legacy userinfo rows out of sidecar provisioning and credentials.
	expect(t, e.PATCH("/v1/settings/git", admin, map[string]any{"allow_insecure_http": false}).status, http.StatusOK)
	blocked := e.POST("/v1/workspaces", alice, map[string]any{"name": "from-http-tpl", "template_id": httpTpl})
	expect(t, blocked.status, http.StatusUnprocessableEntity, blocked.body)
	expect(t, blocked.get("code").(string), "git_insecure_url")

	cfg := e.sidecar(e.local, ws["id"].(string))
	expect(t, len(cfg.Provision), 0)
	expect(t, len(cfg.GitRepoCredentials), 0)
}
