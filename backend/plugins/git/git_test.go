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
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/module"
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

	migration, err := migrations.ReadFile("migrations/00001_git.sql")
	if err != nil {
		t.Fatalf("read migration: %v", err)
	}
	up, _, _ := strings.Cut(string(migration), "-- +goose Down")
	up = strings.TrimPrefix(up, "-- +goose Up")
	if _, err := pool.Exec(t.Context(), `
		CREATE OR REPLACE FUNCTION touch_updated_at() RETURNS trigger AS $$
		BEGIN NEW.updated_at = now(); RETURN NEW; END;
		$$ LANGUAGE plpgsql;
		CREATE TABLE settings (
			name varchar(64) PRIMARY KEY,
			value jsonb NOT NULL DEFAULT '{}',
			updated_at timestamptz NOT NULL DEFAULT now()
		);
		CREATE TABLE users (id uuid PRIMARY KEY);
		CREATE TABLE workspaces (id varchar(16) PRIMARY KEY);
	`+up); err != nil {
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
