package git

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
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
	}, maxRepositories)
	if len(problems) != 1 || problems[0].Path != "1.dir" {
		t.Fatalf("got %+v, want single problem at 1.dir", problems)
	}
	if problems := checked([]Clone{{URL: "https://x/a.git", Dir: "../escape"}}, maxRepositories); len(problems) != 1 || problems[0].Path != "0.dir" {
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
		if problems := checked([]Clone{{URL: "https://github.com/org/app.git", Dir: dir}}, maxRepositories); len(problems) != 0 {
			t.Errorf("checked(%q) = %+v, want valid", dir, problems)
		}
	}

	// Relative "data/app" and absolute "/data/app" have distinct step names and may coexist.
	if problems := checked([]Clone{
		{URL: "https://github.com/org/a.git", Dir: "data/app"},
		{URL: "https://github.com/org/b.git", Dir: "/data/app"},
	}, maxRepositories); len(problems) != 0 {
		t.Errorf("relative and absolute paths should not collide: %+v", problems)
	}
	// Two absolute paths targeting the exact same mount directory must collide.
	if problems := checked([]Clone{
		{URL: "https://github.com/org/a.git", Dir: "/mnt/data/app"},
		{URL: "https://github.com/org/b.git", Dir: "/mnt/data/app"},
	}, maxRepositories); len(problems) != 1 || problems[0].Path != "1.dir" {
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
		if problems := checked([]Clone{{URL: "https://github.com/org/app.git", Dir: dir}}, maxRepositories); len(problems) == 0 {
			t.Errorf("checked(%q) succeeded, want rejection", dir)
		}
	}
}

func TestForgeOAuthScopesIncludeWriteAndIdentity(t *testing.T) {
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
	if err := validateUserRepositories(spec, six, "repositories"); err != nil {
		t.Fatalf("6 user + 2 template should pass: %v", err)
	}

	// Exceeding combined limit (2 template + 7 user = 9) fails.
	seven := append(six, Clone{URL: "https://x/r6.git"})
	if err := validateUserRepositories(spec, seven, "repositories"); err == nil {
		t.Fatal("7 user + 2 template should fail maxRepositories")
	}

	// Colliding with a template repo target directory fails.
	if err := validateUserRepositories(spec, []Clone{{URL: "https://y/starter.git"}}, "repositories"); err == nil {
		t.Fatal("colliding with template default dir should fail")
	}
	if err := validateUserRepositories(spec, []Clone{{URL: "https://y/other.git", Dir: "guides"}}, "repositories"); err == nil {
		t.Fatal("colliding with template explicit dir should fail")
	}

	// Clearing all user repos always succeeds.
	if err := validateUserRepositories(spec, nil, "repositories"); err != nil {
		t.Fatalf("clearing user repos failed: %v", err)
	}
}

func TestHostOf(t *testing.T) {
	for raw, want := range map[string]string{
		"https://GitHub.com/org/repo": "https://github.com",
		"http://git.local:3000/a":     "http://git.local:3000",
	} {
		got, err := hostOf(raw)
		if err != nil || got != want {
			t.Errorf("hostOf(%q) = (%q, %v), want (%q, nil)", raw, got, err, want)
		}
	}
	for _, bad := range []string{"", "ftp://git.example.org", "https://user:pass@git.example.org", "not-a-url"} {
		if got, err := hostOf(bad); err == nil {
			t.Errorf("hostOf(%q) = %q, want error", bad, got)
		}
	}
}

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
	for _, name := range []string{"migrations/00001_git.sql", "migrations/00002_git_identity.sql"} {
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
	cfg := fmt.Sprintf("git:\n  providers:\n    - name: forge\n      kind: gitea\n      base_url: %s\n      client_id: id\n      client_secret: secret\n", forgeSrv.URL)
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
	cfg := fmt.Sprintf("platform:\n  external_url: https://idekube.test\ngit:\n  providers:\n    - name: forge\n      kind: gitea\n      base_url: %s\n      client_id: id\n      client_secret: secret\n", forgeSrv.URL)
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
	})
	if err != nil {
		t.Fatalf("save account: %v", err)
	}

	g := &Git{d: &module.Deps{Pool: pool, Settings: st, Signer: signer}}
	creds, name, email, err := g.credentials(t.Context(), pool, userID)
	if err != nil {
		t.Fatalf("credentials: %v", err)
	}
	if !strings.Contains(creds, ":fresh-tok@") {
		t.Fatalf("expected on-demand refreshed token in credentials, got %q", creds)
	}
	// AuthorName from git account wins; empty AuthorEmail falls back to IDEKube user email.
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
	}); err != nil {
		t.Fatalf("save bob account: %v", err)
	}
	_, bobName, bobEmail, err := g.credentials(t.Context(), pool, userNoEmail)
	if err != nil {
		t.Fatalf("bob credentials: %v", err)
	}
	if bobName != "bob" || bobEmail != "bob-gh@users.noreply.github.com" {
		t.Fatalf("bob identity = (%q, %q), want (bob, bob-gh@users.noreply.github.com)", bobName, bobEmail)
	}
}
