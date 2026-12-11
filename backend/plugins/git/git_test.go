package git

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/platform"
	"github.com/idekube-project/idekube-platform/backend/core/schema"
	"github.com/idekube-project/idekube-platform/backend/core/security"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
	"github.com/idekube-project/idekube-platform/backend/plugins/git/store"
)

func TestCloneValidationRejectsInvalidURLAndDuplicateDirs(t *testing.T) {
	if violations := schema.Validate[[]Clone]([]any{map[string]any{"url": "ftp://x/a.git"}}); len(violations) != 1 || strings.Join(violations[0].Path, ".") != "0.url" {
		t.Fatalf("got %+v, want single violation at 0.url", violations)
	}
	problems := checked([]Clone{
		{URL: "https://x/a.git"},
		{URL: "https://y/a.git"},
	}, maxRepositories, false)
	if len(problems) != 1 || problems[0].Path != "1.dir" {
		t.Fatalf("got %+v, want single problem at 1.dir", problems)
	}
	if problems := checked([]Clone{{URL: "https://x/a.git", Dir: "../escape"}}, maxRepositories, false); len(problems) != 1 || problems[0].Path != "0.dir" {
		t.Fatalf("got %+v, want traversal problem at 0.dir", problems)
	}
}

func TestCloneDirValidationAllowsRelativeAndMountPathsAndBlocksUnsafe(t *testing.T) {
	valid := []string{
		"",
		"my-repo",
		"projects/my-repo",
		"a/b/c.repo_1",
		"/data/my-repo",
		"/mnt/data/my-repo",
		"/mnt/data/team/app",
		"/workspace/app",
		"/home/idekube/projects/app",
	}
	for _, dir := range valid {
		raw := map[string]any{"url": "https://github.com/org/app.git"}
		if dir != "" {
			raw["dir"] = dir
		}
		if violations := schema.Validate[[]Clone]([]any{raw}); len(violations) != 0 {
			t.Errorf("schema.Validate(%q) = %+v, want valid", dir, violations)
		}
		if problems := checked([]Clone{{URL: "https://github.com/org/app.git", Dir: dir}}, maxRepositories, false); len(problems) != 0 {
			t.Errorf("checked(%q) = %+v, want valid", dir, problems)
		}
	}

	// Relative "data/app" and absolute "/data/app" have distinct step names and may coexist.
	if problems := checked([]Clone{
		{URL: "https://github.com/org/a.git", Dir: "data/app"},
		{URL: "https://github.com/org/b.git", Dir: "/data/app"},
	}, maxRepositories, false); len(problems) != 0 {
		t.Errorf("relative and absolute paths should not collide: %+v", problems)
	}
	// Two absolute paths targeting the exact same mount directory must collide.
	if problems := checked([]Clone{
		{URL: "https://github.com/org/a.git", Dir: "/mnt/data/app"},
		{URL: "https://github.com/org/b.git", Dir: "/mnt/data/app"},
	}, maxRepositories, false); len(problems) != 1 || problems[0].Path != "1.dir" {
		t.Errorf("duplicate absolute dir got %+v, want collision at 1.dir", problems)
	}

	invalid := []string{
		".",
		"..",
		"../escape",
		"projects/../escape",
		"/mnt/data/../etc/passwd",
		"/data/.",
		"/",
		"/data",
		"/mnt",
		"/home",
		"/home/idekube",
		"/etc/repo",
		"/etc/cron.d/pwn",
		"/run/idekube/evil",
		"/var/lib/repo",
		"/usr/local/bin/repo",
		"/bin/repo",
		"/sbin/repo",
		"/lib/repo",
		"/lib64/repo",
		"/proc/self/repo",
		"/sys/fs/repo",
		"/dev/shm/repo",
		"/boot/repo",
		"/root/repo",
		"/tmp/repo",
		"/lost+found/repo",
		"/data/app/",
		"//data/app",
		"/data//app",
		"repo;rm -rf /",
		"$(id)",
		"`id`",
		"/data/my repo",
		"/data/a|b",
	}
	for _, dir := range invalid {
		if problems := checked([]Clone{{URL: "https://github.com/org/app.git", Dir: dir}}, maxRepositories, false); len(problems) == 0 {
			t.Errorf("checked(%q) succeeded, want rejection", dir)
		}
	}
}

func TestForgeOAuthScopesIncludeWriteReadOnlyAndIdentity(t *testing.T) {
	want := map[string][]string{
		"github": {"repo", "read:user", "user:email"},
		"gitlab": {"read_user", "read_api", "read_repository", "write_repository"},
		"gitea":  {"write:repository", "read:user"},
	}
	for kind, scopes := range want {
		f, ok := forges[kind]
		if !ok {
			t.Fatalf("missing forge %q", kind)
		}
		for _, s := range scopes {
			if !slices.Contains(f.scopes, s) {
				t.Errorf("forge %q scopes %v missing %q", kind, f.scopes, s)
			}
		}
		u := oauth(Provider{Name: kind, Kind: kind, BaseURL: "https://git.example.test", ClientID: "cid"}, "https://app.test/v1/git/callback").AuthCodeURL("state")
		parsed, err := url.Parse(u)
		if err != nil {
			t.Fatal(err)
		}
		got := strings.Fields(parsed.Query().Get("scope"))
		for _, s := range scopes {
			if !slices.Contains(got, s) {
				t.Errorf("forge %q authorize URL scopes %v missing %q", kind, got, s)
			}
		}
	}

	// Read-only OAuth scopes omit write grants on GitLab and Gitea; GitHub has none.
	if len(forges["github"].roScopes) != 0 {
		t.Errorf("github roScopes = %v, want empty", forges["github"].roScopes)
	}
	glRO := oauthForScope(Provider{Name: "gl", Kind: "gitlab", BaseURL: "https://gitlab.example.test", ClientID: "cid"}, "https://app.test/v1/git/callback", ModeRO)
	if slices.Contains(glRO.Scopes, "write_repository") || !slices.Contains(glRO.Scopes, "read_repository") {
		t.Errorf("gitlab RO scopes = %v", glRO.Scopes)
	}
	gtRO := oauthForScope(Provider{Name: "gt", Kind: "gitea", BaseURL: "https://gitea.example.test", ClientID: "cid"}, "https://app.test/v1/git/callback", ModeRO)
	if slices.Contains(gtRO.Scopes, "write:repository") || !slices.Contains(gtRO.Scopes, "read:repository") {
		t.Errorf("gitea RO scopes = %v", gtRO.Scopes)
	}
}

func TestIdentityResolvesProviderNameAndEmail(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v3/user":
			_, _ = w.Write([]byte(`{"login":"octocat","name":"Octo Cat\r\n[core]","email":null}`))
		case "/api/v3/user/emails":
			_, _ = w.Write([]byte(`[{"email":"other@example.org","primary":false,"verified":true},{"email":"octo@example.org","primary":true,"verified":true}]`))
		case "/api/v4/user":
			_, _ = w.Write([]byte(`{"username":"labuser","name":"Lab User","email":"lab@example.org"}`))
		case "/api/v1/user":
			_, _ = w.Write([]byte(`{"login":"giteauser","full_name":"Gitea User","email":"gitea@example.org"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	gh, err := identity(t.Context(), Provider{Name: "gh", Kind: "github", BaseURL: srv.URL}, "tok")
	if err != nil {
		t.Fatalf("github identity: %v", err)
	}
	if gh.Login != "octocat" || gh.Name != "Octo Cat[core]" || gh.Email != "octo@example.org" {
		t.Errorf("github identity = %+v", gh)
	}

	gl, err := identity(t.Context(), Provider{Name: "gl", Kind: "gitlab", BaseURL: srv.URL}, "tok")
	if err != nil {
		t.Fatalf("gitlab identity: %v", err)
	}
	if gl.Login != "labuser" || gl.Name != "Lab User" || gl.Email != "lab@example.org" {
		t.Errorf("gitlab identity = %+v", gl)
	}

	gt, err := identity(t.Context(), Provider{Name: "gt", Kind: "gitea", BaseURL: srv.URL}, "tok")
	if err != nil {
		t.Fatalf("gitea identity: %v", err)
	}
	if gt.Login != "giteauser" || gt.Name != "Gitea User" || gt.Email != "gitea@example.org" {
		t.Errorf("gitea identity = %+v", gt)
	}
}

func TestValidateUserRepositoriesCountsTemplateAndRejectsCollisions(t *testing.T) {
	spec := json.RawMessage(`{"git":[{"url":"https://x/starter.git"},{"url":"https://x/docs.git","dir":"guides"}]}`)

	// Within combined limit (2 template + 6 user = 8) passes.
	six := make([]Clone, 6)
	for i := range six {
		six[i] = Clone{URL: fmt.Sprintf("https://x/r%d.git", i)}
	}
	if err := validateUserRepositories(spec, six, "repositories", false); err != nil {
		t.Fatalf("6 user + 2 template should pass: %v", err)
	}

	// Exceeding combined limit (2 template + 7 user = 9) fails.
	seven := append(six, Clone{URL: "https://x/r6.git"})
	if err := validateUserRepositories(spec, seven, "repositories", false); err == nil {
		t.Fatal("7 user + 2 template should fail maxRepositories")
	}

	// Colliding with a template repo target directory fails.
	if err := validateUserRepositories(spec, []Clone{{URL: "https://y/starter.git"}}, "repositories", false); err == nil {
		t.Fatal("colliding with template default dir should fail")
	}
	if err := validateUserRepositories(spec, []Clone{{URL: "https://y/other.git", Dir: "guides"}}, "repositories", false); err == nil {
		t.Fatal("colliding with template explicit dir should fail")
	}

	// Userinfo in URL is unconditionally rejected with git_url_userinfo.
	for _, allowHTTP := range []bool{false, true} {
		err := validateUserRepositories(spec, []Clone{{URL: "https://alice:secret@git.example.org/org/repo.git"}}, "repositories", allowHTTP)
		if err == nil || !strings.Contains(err.Error(), "credentials") {
			t.Fatalf("userinfo allowHTTP=%v: got %v", allowHTTP, err)
		}
		if ae, ok := errors.AsType[*apierr.Error](err); !ok || ae.Code != "git_url_userinfo" {
			t.Fatalf("userinfo allowHTTP=%v: got %T %v, want git_url_userinfo", allowHTTP, err, err)
		}
	}

	// Plain http:// is rejected by default with git_insecure_url and allowed when enabled.
	if err := validateUserRepositories(spec, []Clone{{URL: "http://git.local/org/repo.git"}}, "repositories", false); err == nil {
		t.Fatal("http:// should fail when allowHTTP=false")
	} else if ae, ok := errors.AsType[*apierr.Error](err); !ok || ae.Code != "git_insecure_url" {
		t.Fatalf("http:// error = %T %v, want git_insecure_url", err, err)
	}
	if err := validateUserRepositories(spec, []Clone{{URL: "http://git.local/org/repo.git", Mode: ModeRO, Shallow: true}}, "repositories", true); err != nil {
		t.Fatalf("http:// with allowHTTP=true failed: %v", err)
	}

	// Clearing all user repos always succeeds.
	if err := validateUserRepositories(spec, nil, "repositories", false); err != nil {
		t.Fatalf("clearing user repos failed: %v", err)
	}
}

func TestHostOfAndSettingsURLPolicy(t *testing.T) {
	got, err := hostOf("https://GitHub.com:443/org/repo", false)
	if err != nil || got != "https://github.com" {
		t.Errorf("hostOf https = (%q, %v), want (https://github.com, nil)", got, err)
	}
	if _, err := hostOf("http://git.local:3000/a", false); err == nil {
		t.Error("hostOf http with allowHTTP=false succeeded, want error")
	}
	got, err = hostOf("http://git.local:3000/a", true)
	if err != nil || got != "http://git.local:3000" {
		t.Errorf("hostOf http with allowHTTP=true = (%q, %v)", got, err)
	}
	for _, bad := range []string{"", "ftp://git.example.org", "https://:443/org/repo.git", "https://user:pass@git.example.org", "http://user@git.local:3000", "not-a-url"} {
		if got, err := hostOf(bad, true); err == nil {
			t.Errorf("hostOf(%q, true) = %q, want error", bad, got)
		}
	}
	if err := (Settings{Providers: []Provider{{Name: "g", Kind: "gitea", BaseURL: "http://git.local:3000"}}}).Validate(); err == nil {
		t.Error("Settings.Validate allowed http provider when AllowInsecureHTTP is false")
	}
	if err := (Settings{AllowInsecureHTTP: true, Providers: []Provider{{Name: "g", Kind: "gitea", BaseURL: "http://git.local:3000"}}}).Validate(); err != nil {
		t.Errorf("Settings.Validate rejected http provider when AllowInsecureHTTP is true: %v", err)
	}
	if err := (Settings{AllowInsecureHTTP: true, Providers: []Provider{{Name: "g", Kind: "gitea", BaseURL: "https://u:p@git.local"}}}).Validate(); err == nil {
		t.Error("Settings.Validate allowed userinfo in provider BaseURL")
	}
}

func TestRevokeTokenGitHubGitLabAndGitea(t *testing.T) {
	t.Run("github", func(t *testing.T) {
		var status atomicStatus
		status.set(http.StatusNoContent)
		var gotMethod, gotPath, gotAuth, gotAccept, gotAPIVer, gotToken string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotMethod, gotPath = r.Method, r.URL.Path
			gotAuth = r.Header.Get("Authorization")
			gotAccept = r.Header.Get("Accept")
			gotAPIVer = r.Header.Get("X-GitHub-Api-Version")
			raw, _ := io.ReadAll(r.Body)
			var body map[string]string
			_ = json.Unmarshal(raw, &body)
			gotToken = body["access_token"]
			w.WriteHeader(status.get())
		}))
		defer srv.Close()

		p := Provider{Name: "gh", Kind: "github", BaseURL: srv.URL, ClientID: "cid", ClientSecret: "csec"}
		revoked, note, err := revokeToken(t.Context(), p, "gho_secret", "")
		if err != nil || !revoked || note != "" {
			t.Fatalf("github 204: revoked=%v note=%q err=%v", revoked, note, err)
		}
		wantAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte("cid:csec"))
		if gotMethod != http.MethodDelete || gotPath != "/api/v3/applications/cid/grant" ||
			gotAuth != wantAuth || gotAccept != "application/vnd.github+json" ||
			gotAPIVer != "2022-11-28" || gotToken != "gho_secret" {
			t.Fatalf("unexpected github request: %s %s auth=%q accept=%q ver=%q tok=%q",
				gotMethod, gotPath, gotAuth, gotAccept, gotAPIVer, gotToken)
		}

		// 404 (already revoked upstream) still succeeds.
		status.set(http.StatusNotFound)
		if revoked, _, err := revokeToken(t.Context(), p, "gho_secret", ""); err != nil || !revoked {
			t.Fatalf("github 404: revoked=%v err=%v", revoked, err)
		}

		// 500 fails closed.
		status.set(http.StatusInternalServerError)
		if revoked, _, err := revokeToken(t.Context(), p, "gho_secret", ""); err == nil || revoked {
			t.Fatalf("github 500: revoked=%v err=%v, want error", revoked, err)
		}
	})

	t.Run("gitlab", func(t *testing.T) {
		var mu sync.Mutex
		var order []string
		var failOn string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost || r.URL.Path != "/oauth/revoke" {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_ = r.ParseForm()
			if r.Form.Get("client_id") != "cid" || r.Form.Get("client_secret") != "csec" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			hint := r.Form.Get("token_type_hint")
			tok := r.Form.Get("token")
			mu.Lock()
			order = append(order, hint+":"+tok)
			shouldFail := failOn == hint
			mu.Unlock()
			if shouldFail {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()

		p := Provider{Name: "gl", Kind: "gitlab", BaseURL: srv.URL, ClientID: "cid", ClientSecret: "csec"}
		revoked, note, err := revokeToken(t.Context(), p, "gl-access", "gl-refresh")
		if err != nil || !revoked || note != "" {
			t.Fatalf("gitlab revoke: revoked=%v note=%q err=%v", revoked, note, err)
		}
		if !slices.Equal(order, []string{"refresh_token:gl-refresh", "access_token:gl-access"}) {
			t.Fatalf("gitlab revoke order = %v, want refresh_token first then access_token", order)
		}

		// Failure on refresh_token aborts fail-closed.
		mu.Lock()
		order = nil
		failOn = "refresh_token"
		mu.Unlock()
		if revoked, _, err := revokeToken(t.Context(), p, "gl-access", "gl-refresh"); err == nil || revoked {
			t.Fatalf("gitlab refresh failure: revoked=%v err=%v, want error", revoked, err)
		}
	})

	t.Run("gitea", func(t *testing.T) {
		p := Provider{Name: "gt", Kind: "gitea", BaseURL: "https://gitea.example.test", ClientID: "cid", ClientSecret: "csec"}
		revoked, note, err := revokeToken(t.Context(), p, "tok", "ref")
		if err != nil || revoked || note != "gitea_no_revoke" {
			t.Fatalf("gitea revoke: revoked=%v note=%q err=%v", revoked, note, err)
		}
	})
}

type atomicStatus struct {
	mu   sync.Mutex
	code int
}

func (a *atomicStatus) set(c int) { a.mu.Lock(); a.code = c; a.mu.Unlock() }
func (a *atomicStatus) get() int  { a.mu.Lock(); defer a.mu.Unlock(); return a.code }

func TestRepositoriesFiltersAndBounds(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		items := make([]map[string]any, 60)
		for i := range items {
			name := fmt.Sprintf("alice/repo-%02d", i)
			if i == 5 {
				name = "alice/Special-Project"
			}
			items[i] = map[string]any{
				"full_name":      name,
				"clone_url":      "https://forge.test/" + name + ".git",
				"default_branch": "main",
				"private":        i%2 == 0,
			}
		}
		_ = json.NewEncoder(w).Encode(items)
	}))
	defer srv.Close()

	p := Provider{Name: "forge", Kind: "gitea", BaseURL: srv.URL}
	allRepos, err := repositories(t.Context(), p, "tok", "")
	if err != nil {
		t.Fatalf("repositories: %v", err)
	}
	if len(allRepos) != 50 {
		t.Fatalf("len(allRepos) = %d, want 50", len(allRepos))
	}

	filtered, err := repositories(t.Context(), p, "tok", "special")
	if err != nil {
		t.Fatalf("repositories filtered: %v", err)
	}
	if len(filtered) != 1 || filtered[0].Name != "alice/Special-Project" {
		t.Fatalf("filtered = %+v, want alice/Special-Project", filtered)
	}

	if _, err := repositories(t.Context(), p, "bad", ""); err == nil {
		t.Fatal("expected error for unauthorized token")
	}
}

func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	baseURL := cmp.Or(os.Getenv("IDEKUBE_TEST_DATABASE_URL"), "postgresql://idekube:idekube@127.0.0.1:5432/idekube_test")
	adminPool, err := pgxpool.New(t.Context(), baseURL)
	if err != nil {
		t.Skipf("postgres unavailable: %v", err)
	}
	if err := adminPool.Ping(t.Context()); err != nil {
		adminPool.Close()
		t.Skipf("postgres unavailable: %v", err)
	}
	schema := "test_git_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if _, err := adminPool.Exec(t.Context(), "CREATE SCHEMA "+schema); err != nil {
		adminPool.Close()
		t.Fatalf("create schema: %v", err)
	}
	t.Cleanup(func() {
		_, _ = adminPool.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+schema+" CASCADE")
		adminPool.Close()
	})

	u, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("parse db url: %v", err)
	}
	q := u.Query()
	q.Set("search_path", schema)
	q.Set("pool_max_conns", "1")
	u.RawQuery = q.Encode()

	pool, err := db.Open(t.Context(), u.String())
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	t.Cleanup(pool.Close)

	var migSQL strings.Builder
	for _, name := range []string{"migrations/00001_git.sql", "migrations/00002_git_identity.sql", "migrations/00003_repo_modes.sql", "migrations/00004_refresh_retry.sql", "migrations/00005_account_state_machine.sql"} {
		migration, err := migrations.ReadFile(name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		up, _, _ := strings.Cut(string(migration), "-- +goose Down")
		up = strings.TrimPrefix(up, "-- +goose Up")
		migSQL.WriteString(up)
		migSQL.WriteByte('\n')
	}
	if _, err := pool.Exec(t.Context(), `
		CREATE OR REPLACE FUNCTION touch_updated_at() RETURNS trigger AS $$
		BEGIN NEW.updated_at = now(); RETURN NEW; END;
		$$ LANGUAGE plpgsql;
		CREATE TABLE settings (
			name varchar(64) PRIMARY KEY,
			value jsonb NOT NULL DEFAULT '{}',
			updated_at timestamptz NOT NULL DEFAULT now()
		);
		CREATE TABLE users (
			id uuid PRIMARY KEY,
			username varchar(64) NOT NULL DEFAULT '',
			display_name varchar(128) NOT NULL DEFAULT '',
			email varchar(254)
		);
		CREATE TABLE workspaces (id varchar(16) PRIMARY KEY);
	`+migSQL.String()); err != nil {
		t.Fatalf("apply schema: %v", err)
	}
	return pool
}

func TestListRepositoriesDoesNotHoldDBTransaction(t *testing.T) {
	if testing.Short() {
		t.Skip("extended test")
	}
	pool := testPool(t)
	signer := security.NewSigner("test-secret")
	userID := uuid.New()
	if _, err := pool.Exec(t.Context(), "INSERT INTO users (id) VALUES ($1)", userID); err != nil {
		t.Fatalf("insert user: %v", err)
	}

	var acquiredDuringHTTP int32
	var pingErrDuringHTTP error
	forgeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		acquiredDuringHTTP = pool.Stat().AcquiredConns()
		// With pool_max_conns=1, this would deadlock until context timeout if
		// list_git_repositories held r.Tx open across the external HTTP call.
		pingErrDuringHTTP = pool.Ping(r.Context())
		_ = json.NewEncoder(w).Encode([]map[string]any{
			{"full_name": "alice/demo", "clone_url": "https://forge.test/alice/demo.git", "default_branch": "main", "private": true},
		})
	}))
	defer forgeSrv.Close()

	cfgFile := t.TempDir() + "/settings.yaml"
	cfg := fmt.Sprintf("git:\n  allow_insecure_http: true\n  providers:\n    - name: forge\n      kind: gitea\n      base_url: %s\n      client_id: id\n      client_secret: secret\n", forgeSrv.URL)
	if err := os.WriteFile(cfgFile, []byte(cfg), 0o600); err != nil {
		t.Fatalf("write settings: %v", err)
	}
	st := settings.NewStore(pool, cfgFile)
	if err := st.Register(platform.Section); err != nil {
		t.Fatalf("register platform section: %v", err)
	}
	if err := st.Register(Section); err != nil {
		t.Fatalf("register section: %v", err)
	}
	if err := st.Reload(t.Context()); err != nil {
		t.Fatalf("reload settings: %v", err)
	}

	account, err := store.New(pool).SaveAccount(t.Context(), store.SaveAccountParams{
		UserID:      userID,
		Host:        forgeSrv.URL,
		Provider:    "forge",
		Login:       "alice",
		Username:    "alice",
		AccessToken: signer.Seal([]byte("secret-token")),
		Scope:       ModeRW,
	})
	if err != nil {
		t.Fatalf("save account: %v", err)
	}

	g := &Git{d: &module.Deps{Pool: pool, Settings: st, Signer: signer}}
	a := api.New(pool, st, apierr.NewErrors(), "test")
	a.Authenticate(func(_ context.Context, _ db.DBTX, _ string) (*authz.Principal, error) {
		return authz.NewPrincipal(userID, "alice", nil, nil), nil
	})
	g.routes(a)

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/git/repositories?account="+account.ID.String(), nil)
	req.Header.Set("Authorization", "Bearer test")
	rec := httptest.NewRecorder()
	a.Mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if acquiredDuringHTTP != 0 {
		t.Errorf("acquired PG connections during external HTTP call = %d, want 0", acquiredDuringHTTP)
	}
	if pingErrDuringHTTP != nil {
		t.Errorf("pool.Ping during external HTTP call failed: %v", pingErrDuringHTTP)
	}
	var repos []Repository
	if err := json.Unmarshal(rec.Body.Bytes(), &repos); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(repos) != 1 || repos[0].Name != "alice/demo" {
		t.Fatalf("repos = %+v, want alice/demo", repos)
	}
}

func TestCredentialsResolvesIdentityAndRefreshesExpiredTokens(t *testing.T) {
	if testing.Short() {
		t.Skip("extended test")
	}
	pool := testPool(t)
	signer := security.NewSigner("test-secret")
	userID := uuid.New()
	if _, err := pool.Exec(t.Context(),
		"INSERT INTO users (id, username, display_name, email) VALUES ($1, 'alice', 'Alice Local', 'alice@idekube.test')",
		userID); err != nil {
		t.Fatalf("insert user: %v", err)
	}

	forgeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/login/oauth/access_token" {
			_ = r.ParseForm()
			if r.Form.Get("refresh_token") != "r-keep" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			// Intentionally omit refresh_token to prove coalesce preserves the existing one.
			_, _ = w.Write([]byte(`{"access_token":"fresh-tok","token_type":"bearer","expires_in":3600}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer forgeSrv.Close()

	cfgFile := t.TempDir() + "/settings.yaml"
	cfg := fmt.Sprintf("platform:\n  external_url: https://idekube.test\ngit:\n  allow_insecure_http: true\n  providers:\n    - name: forge\n      kind: gitea\n      base_url: %s\n      client_id: id\n      client_secret: secret\n", forgeSrv.URL)
	if err := os.WriteFile(cfgFile, []byte(cfg), 0o600); err != nil {
		t.Fatalf("write settings: %v", err)
	}
	st := settings.NewStore(pool, cfgFile)
	if err := st.Register(platform.Section); err != nil {
		t.Fatalf("register platform section: %v", err)
	}
	if err := st.Register(Section); err != nil {
		t.Fatalf("register section: %v", err)
	}
	if err := st.Reload(t.Context()); err != nil {
		t.Fatalf("reload settings: %v", err)
	}

	past := time.Now().Add(-time.Minute)
	account, err := store.New(pool).SaveAccount(t.Context(), store.SaveAccountParams{
		UserID:       userID,
		Host:         forgeSrv.URL,
		Provider:     "forge",
		Login:        "alice-git",
		Username:     "alice-git",
		AccessToken:  signer.Seal([]byte("expired-tok")),
		RefreshToken: signer.Seal([]byte("r-keep")),
		ExpiresAt:    &past,
		AuthorName:   "Alice Git",
		AuthorEmail:  "",
		Scope:        ModeRW,
	})
	if err != nil {
		t.Fatalf("save account: %v", err)
	}
	// Save a second account on another host to prove unattached hosts are never injected.
	if _, err := store.New(pool).SaveAccount(t.Context(), store.SaveAccountParams{
		UserID:      userID,
		Host:        "https://other.example.org",
		Login:       "alice-other",
		Username:    "alice-other",
		AccessToken: signer.Seal([]byte("unrelated-secret")),
		Scope:       ModeRW,
	}); err != nil {
		t.Fatalf("save other account: %v", err)
	}

	g := &Git{d: &module.Deps{Pool: pool, Settings: st, Signer: signer}}

	// Zero repositories attached -> zero credentials, while identity still resolves.
	noCreds, name, email, err := g.repoCredentials(t.Context(), pool, userID, nil, true)
	if err != nil {
		t.Fatalf("repoCredentials(nil): %v", err)
	}
	if len(noCreds) != 0 {
		t.Fatalf("zero repos still returned %d credentials", len(noCreds))
	}
	if name != "Alice Git" || email != "alice@idekube.test" {
		t.Fatalf("identity = (%q, %q), want (Alice Git, alice@idekube.test)", name, email)
	}

	// Defense-in-depth: http:// repo gets ZERO credentials when allowHTTP=false.
	listed := []Clone{{URL: forgeSrv.URL + "/alice/app.git", Mode: ModeRO}}
	blockedCreds, _, _, err := g.repoCredentials(t.Context(), pool, userID, listed, false)
	if err != nil {
		t.Fatalf("repoCredentials(allowHTTP=false): %v", err)
	}
	if len(blockedCreds) != 0 {
		t.Fatalf("http repo got credentials when allowHTTP=false: %+v", blockedCreds)
	}

	// With allowHTTP=true, ONLY the attached repo receives its refreshed credential.
	creds, name, email, err := g.repoCredentials(t.Context(), pool, userID, listed, true)
	if err != nil {
		t.Fatalf("repoCredentials: %v", err)
	}
	if len(creds) != 1 || creds[0].Password != "fresh-tok" || creds[0].Path != "alice/app" || creds[0].Mode != ModeRO {
		t.Fatalf("creds = %+v, want single refreshed cred for alice/app (ro)", creds)
	}
	if name != "Alice Git" || email != "alice@idekube.test" {
		t.Fatalf("identity = (%q, %q), want (Alice Git, alice@idekube.test)", name, email)
	}
	// Refresh token must still be preserved in DB after provider omitted refresh_token.
	reloaded, err := store.New(pool).GetAccount(t.Context(), store.GetAccountParams{ID: account.ID, UserID: userID})
	if err != nil {
		t.Fatalf("reload account: %v", err)
	}
	if len(reloaded.RefreshToken) == 0 {
		t.Fatal("refresh_token was wiped when provider omitted refresh_token on renewal")
	}

	// Synthetic noreply email fallback when neither git account nor user has an email.
	userNoEmail := uuid.New()
	if _, err := pool.Exec(t.Context(), "INSERT INTO users (id, username) VALUES ($1, 'bob')", userNoEmail); err != nil {
		t.Fatalf("insert userNoEmail: %v", err)
	}
	if _, err := store.New(pool).SaveAccount(t.Context(), store.SaveAccountParams{
		UserID:      userNoEmail,
		Host:        "https://github.com",
		Login:       "bob-gh",
		Username:    "bob-gh",
		AccessToken: signer.Seal([]byte("ghp_123")),
		Scope:       ModeRW,
	}); err != nil {
		t.Fatalf("save bob account: %v", err)
	}
	_, bobName, bobEmail, err := g.repoCredentials(t.Context(), pool, userNoEmail, nil, false)
	if err != nil {
		t.Fatalf("bob repoCredentials: %v", err)
	}
	if bobName != "bob" || bobEmail != "bob-gh@users.noreply.github.com" {
		t.Fatalf("bob identity = (%q, %q), want (bob, bob-gh@users.noreply.github.com)", bobName, bobEmail)
	}
}

func TestDeleteAccountRevokesUpstreamOutsideDBTxAndSupportsForce(t *testing.T) {
	if testing.Short() {
		t.Skip("extended test")
	}
	pool := testPool(t)
	signer := security.NewSigner("test-secret")
	userID := uuid.New()
	if _, err := pool.Exec(t.Context(), "INSERT INTO users (id) VALUES ($1)", userID); err != nil {
		t.Fatalf("insert user: %v", err)
	}

	var status atomicStatus
	status.set(http.StatusInternalServerError)
	var acquiredDuringHTTP int32
	var pingErrDuringHTTP error
	ghSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		acquiredDuringHTTP = pool.Stat().AcquiredConns()
		// With pool_max_conns=1, this deadlocks if delete_git_account holds r.Tx open.
		pingErrDuringHTTP = pool.Ping(r.Context())
		w.WriteHeader(status.get())
	}))
	defer ghSrv.Close()

	cfgFile := t.TempDir() + "/settings.yaml"
	cfg := fmt.Sprintf("git:\n  allow_insecure_http: true\n  providers:\n    - name: gh\n      kind: github\n      base_url: %s\n      client_id: cid\n      client_secret: csec\n", ghSrv.URL)
	if err := os.WriteFile(cfgFile, []byte(cfg), 0o600); err != nil {
		t.Fatalf("write settings: %v", err)
	}
	st := settings.NewStore(pool, cfgFile)
	_ = st.Register(platform.Section)
	_ = st.Register(Section)
	if err := st.Reload(t.Context()); err != nil {
		t.Fatalf("reload settings: %v", err)
	}

	acct, err := store.New(pool).SaveAccount(t.Context(), store.SaveAccountParams{
		UserID:      userID,
		Host:        ghSrv.URL,
		Provider:    "gh",
		Login:       "alice",
		Username:    "alice",
		AccessToken: signer.Seal([]byte("gho_tok")),
		Scope:       ModeRW,
	})
	if err != nil {
		t.Fatalf("save account: %v", err)
	}

	g := &Git{d: &module.Deps{Pool: pool, Settings: st, Signer: signer}}
	a := api.New(pool, st, apierr.NewErrors(), "test")
	a.Authenticate(func(_ context.Context, _ db.DBTX, _ string) (*authz.Principal, error) {
		return authz.NewPrincipal(userID, "alice", nil, nil), nil
	})
	g.routes(a)

	doDelete := func(path string) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodDelete, path, nil)
		req.Header.Set("Authorization", "Bearer test")
		rec := httptest.NewRecorder()
		a.Mux.ServeHTTP(rec, req)
		return rec
	}

	// Upstream failure fails closed (502 git_revoke_failed) and leaves the account intact.
	rec := doDelete("/v1/git/accounts/" + acct.ID.String())
	if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "git_revoke_failed") {
		t.Fatalf("fail-closed delete = %d %s, want 502 git_revoke_failed", rec.Code, rec.Body.String())
	}
	if acquiredDuringHTTP != 0 || pingErrDuringHTTP != nil {
		t.Fatalf("DB conn held during upstream revoke: acquired=%d ping=%v", acquiredDuringHTTP, pingErrDuringHTTP)
	}
	if _, err := store.New(pool).GetAccount(t.Context(), store.GetAccountParams{ID: acct.ID, UserID: userID}); err != nil {
		t.Fatalf("account was removed despite upstream revocation failure: %v", err)
	}

	// ?force=true removes locally even when upstream revocation fails.
	rec = doDelete("/v1/git/accounts/" + acct.ID.String() + "?force=true")
	if rec.Code != http.StatusOK {
		t.Fatalf("forced delete = %d %s, want 200", rec.Code, rec.Body.String())
	}
	var out AccountDeletedOut
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.UpstreamRevoked || out.UpstreamNote != "forced_local" {
		t.Fatalf("forced out = %+v, want {false forced_local}", out)
	}

	// Re-add and verify clean upstream 204 revocation succeeds without force.
	acct2, err := store.New(pool).SaveAccount(t.Context(), store.SaveAccountParams{
		UserID:      userID,
		Host:        ghSrv.URL,
		Provider:    "gh",
		Login:       "alice",
		Username:    "alice",
		AccessToken: signer.Seal([]byte("gho_tok2")),
		Scope:       ModeRW,
	})
	if err != nil {
		t.Fatal(err)
	}
	status.set(http.StatusNoContent)
	rec = doDelete("/v1/git/accounts/" + acct2.ID.String())
	if rec.Code != http.StatusOK {
		t.Fatalf("clean delete = %d %s, want 200", rec.Code, rec.Body.String())
	}
	var cleanOut AccountDeletedOut
	if err := json.Unmarshal(rec.Body.Bytes(), &cleanOut); err != nil {
		t.Fatal(err)
	}
	if !cleanOut.UpstreamRevoked || cleanOut.UpstreamNote != "" {
		t.Fatalf("clean out = %+v, want {true \"\"}", cleanOut)
	}
}

func TestDeleteAccountRetriesAndRevokesConcurrentlyRotatedTokens(t *testing.T) {
	if testing.Short() {
		t.Skip("extended test")
	}
	pool := testPool(t)
	signer := security.NewSigner("test-secret")
	userID := uuid.New()
	if _, err := pool.Exec(t.Context(), "INSERT INTO users (id) VALUES ($1)", userID); err != nil {
		t.Fatalf("insert user: %v", err)
	}

	var acctID uuid.UUID
	var mu sync.Mutex
	var revokedTokens []string
	var maxAcquiredDuringHTTP int32
	rotated := false

	glSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/oauth/revoke" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = r.ParseForm()
		tok := r.Form.Get("token")
		hint := r.Form.Get("token_type_hint")
		acq := pool.Stat().AcquiredConns()
		mu.Lock()
		if acq > maxAcquiredDuringHTTP {
			maxAcquiredDuringHTTP = acq
		}
		revokedTokens = append(revokedTokens, hint+":"+tok)
		doRotate := !rotated && tok == "ref-1"
		if doRotate {
			rotated = true
		}
		mu.Unlock()
		if doRotate {
			// With pool_max_conns=1, this UPDATE proves zero DB connections are held
			// across the HTTP revocation call AND simulates a concurrent git.refresh
			// rotating the tokens mid-unlink.
			if err := store.New(pool).Refreshed(r.Context(), store.RefreshedParams{
				ID:           acctID,
				AccessToken:  signer.Seal([]byte("tok-2")),
				RefreshToken: signer.Seal([]byte("ref-2")),
			}); err != nil {
				t.Errorf("concurrent rotation failed: %v", err)
			}
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer glSrv.Close()

	cfgFile := t.TempDir() + "/settings.yaml"
	cfg := fmt.Sprintf("git:\n  allow_insecure_http: true\n  providers:\n    - name: gl\n      kind: gitlab\n      base_url: %s\n      client_id: cid\n      client_secret: csec\n", glSrv.URL)
	if err := os.WriteFile(cfgFile, []byte(cfg), 0o600); err != nil {
		t.Fatalf("write settings: %v", err)
	}
	st := settings.NewStore(pool, cfgFile)
	_ = st.Register(platform.Section)
	_ = st.Register(Section)
	if err := st.Reload(t.Context()); err != nil {
		t.Fatalf("reload settings: %v", err)
	}

	acct, err := store.New(pool).SaveAccount(t.Context(), store.SaveAccountParams{
		UserID:       userID,
		Host:         glSrv.URL,
		Provider:     "gl",
		Login:        "alice",
		Username:     "oauth2",
		AccessToken:  signer.Seal([]byte("tok-1")),
		RefreshToken: signer.Seal([]byte("ref-1")),
		Scope:        ModeRW,
	})
	if err != nil {
		t.Fatalf("save account: %v", err)
	}
	acctID = acct.ID

	g := &Git{d: &module.Deps{Pool: pool, Settings: st, Signer: signer}}
	a := api.New(pool, st, apierr.NewErrors(), "test")
	a.Authenticate(func(_ context.Context, _ db.DBTX, _ string) (*authz.Principal, error) {
		return authz.NewPrincipal(userID, "alice", nil, nil), nil
	})
	g.routes(a)

	req := httptest.NewRequestWithContext(t.Context(), http.MethodDelete, "/v1/git/accounts/"+acct.ID.String(), nil)
	req.Header.Set("Authorization", "Bearer test")
	rec := httptest.NewRecorder()
	a.Mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("delete status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var out AccountDeletedOut
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if !out.UpstreamRevoked || out.UpstreamNote != "" {
		t.Fatalf("out = %+v, want {true \"\"}", out)
	}
	if maxAcquiredDuringHTTP != 0 {
		t.Errorf("max PG connections held during HTTP revoke = %d, want 0", maxAcquiredDuringHTTP)
	}
	want := []string{"refresh_token:ref-1", "access_token:tok-1", "refresh_token:ref-2", "access_token:tok-2"}
	if !slices.Equal(revokedTokens, want) {
		t.Fatalf("revokedTokens = %v, want %v", revokedTokens, want)
	}
	if _, err := store.New(pool).GetAccount(t.Context(), store.GetAccountParams{ID: acct.ID, UserID: userID}); !db.IsNotFound(err) {
		t.Fatalf("account still exists after unlink: err=%v", err)
	}
}
