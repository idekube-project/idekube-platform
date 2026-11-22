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
	set := e.PATCH("/v1/settings/git", admin, map[string]any{"providers": []map[string]any{{
		"name": "forge", "kind": "gitea", "title": "Forge", "base_url": f.URL, "client_id": "id", "client_secret": "secret",
	}}})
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

func TestAnAccountIsConnectedThroughItsProvider(t *testing.T) {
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

func TestCredentialsReachOnlyTheCreatorsPersonalWorkspaces(t *testing.T) {
	e := setup(t)
	f := e.forge()
	e.gitting(f)
	alice := e.alice()
	e.connect(alice)
	added := e.POST("/v1/git/accounts", alice, map[string]any{"url": "https://git.example.org/", "username": "al", "token": "p@ss"})
	expect(t, added.status, http.StatusCreated, added.body)
	template := e.publish(e.admin(), gitTemplate, "public")
	repos := map[string]any{"extensions": map[string]any{"git": map[string]any{
		"repositories": []map[string]any{{"url": f.URL + "/alice-git/project.git", "dir": "work/project"}},
	}}}
	mine := e.workspace(alice, template, repos)
	expect(t, dig(mine, "extensions", "git", "repositories", 0, "dir").(string), "work/project")
	cfg := e.sidecar(e.local, mine["id"].(string))
	expect(t, len(cfg.Provision), 2)
	expect(t, cfg.Provision[0].Dir, "starter")
	expect(t, cfg.Provision[0].GetGit().Ref, "v1")
	expect(t, cfg.Provision[1].Dir, "work/project")
	host := strings.TrimPrefix(f.URL, "http://")
	expect(t, cfg.GitCredentials, "http://alice-git:t1@"+host+"\nhttps://al:p%40ss@git.example.org\n")

	// In a team's workspace, which others may open, nobody's credentials go.
	course := e.team(alice, "course", nil)
	shared := e.workspace(alice, template, map[string]any{"team_id": course})
	cfg = e.sidecar(e.local, shared["id"].(string))
	expect(t, len(cfg.Provision), 1)
	expect(t, cfg.GitCredentials, "")

	// Nor in someone else's personal team, where its creator may put it:
	// there it is theirs to open.
	admin := e.admin()
	expect(t, e.POST("/v1/git/accounts", admin, map[string]any{"url": "https://git.example.org/", "username": "root", "token": "r00t"}).status,
		http.StatusCreated)
	expect(t, e.PUT("/v1/users/me/variables/ROOT_TOKEN", admin, map[string]any{"value": "r00t"}).status, http.StatusOK)
	given := e.workspace(admin, template, map[string]any{"team_id": e.personal(alice)})
	cfg = e.sidecar(e.local, given["id"].(string))
	expect(t, cfg.GitCredentials, "")
	expect(t, cfg.Env["ROOT_TOKEN"], "")
	ownCfg := e.sidecar(e.local, e.workspace(admin, template, nil)["id"].(string))
	expect(t, ownCfg.GitCredentials, "https://root:r00t@git.example.org\n")
	expect(t, ownCfg.Env["ROOT_TOKEN"], "r00t")

	// Removing an account takes it away at once.
	before := e.sidecar(e.local, mine["id"].(string)).Revision
	expect(t, e.DELETE("/v1/git/accounts/"+added.get("id").(string), alice).status, http.StatusNoContent)
	after := e.sidecar(e.local, mine["id"].(string))
	expect(t, after.Revision > before, true)
	expect(t, after.GitCredentials, "http://alice-git:t1@"+host+"\n")

	bad := e.POST("/v1/workspaces", alice, map[string]any{"name": "x", "template_id": template, "extensions": map[string]any{
		"git": map[string]any{"repositories": []map[string]any{{"url": "https://x/a.git", "dir": "../up"}}},
	}})
	expect(t, bad.status, http.StatusUnprocessableEntity, bad.body)
}

func TestATokenIsRefreshedOnceBeforeItRunsOut(t *testing.T) {
	e := setup(t)
	f := e.forge()
	e.gitting(f)
	alice := e.alice()
	e.connect(alice)
	id := e.workspace(alice, e.template(), nil)["id"].(string)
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
	expect(t, strings.Contains(cfg.GitCredentials, ":t2@"), true, cfg.GitCredentials)
	expect(t, cfg.Revision > before, true)
}

func TestATemplateNamesRepositoriesItCanClone(t *testing.T) {
	e := setup(t)
	e.turn("git", true)
	alice := e.alice()
	check := func(source string) []any {
		return e.POST("/v1/template-language/check", alice, map[string]any{"source": source}).get("problems").([]any)
	}
	problems := check("name: x\nimage: nginx\ngit:\n  - {url: ftp://x/a.git}\n")
	expect(t, len(problems), 1, problems)
	expect(t, dig(problems, 0, "path").(string), "git.0.url")
	problems = check("name: x\nimage: nginx\ngit:\n  - {url: https://x/a.git}\n  - {url: https://y/a.git}\n")
	expect(t, dig(problems, 0, "path").(string), "git.1.dir", problems)
}
