package git

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/platform"
	"github.com/idekube-project/idekube-platform/backend/core/security"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
	"github.com/idekube-project/idekube-platform/backend/plugins/git/store"
)

func TestForgeClientDisablesRedirects(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("redirect target must never receive Authorization header")
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusFound)
	}))
	defer srv.Close()

	if _, err := ask(t.Context(), srv.URL+"/api/v1/user", "secret-token"); err == nil {
		t.Fatal("expected redirect response to return an error instead of following")
	}
}

func TestGitRefreshInvalidGrantClearsTransientDefersAndReseal(t *testing.T) {
	if testing.Short() {
		t.Skip("extended test")
	}
	pool := testPool(t)
	signer1 := security.NewSigner("git-key-1")
	user1, user2 := uuid.New(), uuid.New()
	for _, id := range []uuid.UUID{user1, user2} {
		if _, err := pool.Exec(t.Context(), "INSERT INTO users (id) VALUES ($1)", id); err != nil {
			t.Fatal(err)
		}
	}

	forgeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		switch r.Form.Get("refresh_token") {
		case "revoked-refresh":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"invalid_grant","error_description":"token revoked"}`))
		case "flaky-refresh":
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer forgeSrv.Close()

	cfgFile := t.TempDir() + "/settings.yaml"
	cfg := fmt.Sprintf("platform:\n  external_url: https://idekube.test\ngit:\n  allow_insecure_http: true\n  providers:\n    - name: forge\n      kind: gitea\n      base_url: %s\n      client_id: id\n      client_secret: secret\n", forgeSrv.URL)
	if err := os.WriteFile(cfgFile, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	st := settings.NewStore(pool, cfgFile)
	_ = st.Register(platform.Section)
	_ = st.Register(Section)
	if err := st.Reload(t.Context()); err != nil {
		t.Fatal(err)
	}

	past := time.Now().Add(-time.Minute)
	acct1, err := store.New(pool).SaveAccount(t.Context(), store.SaveAccountParams{
		UserID: user1, Host: forgeSrv.URL, Provider: "forge", Login: "u1", Username: "u1",
		AccessToken: signer1.Seal([]byte("acc-1")), RefreshToken: signer1.Seal([]byte("revoked-refresh")),
		ExpiresAt: &past, Scope: ModeRW,
	})
	if err != nil {
		t.Fatal(err)
	}
	acct2, err := store.New(pool).SaveAccount(t.Context(), store.SaveAccountParams{
		UserID: user2, Host: forgeSrv.URL, Provider: "forge", Login: "u2", Username: "u2",
		AccessToken: signer1.Seal([]byte("acc-2")), RefreshToken: signer1.Seal([]byte("flaky-refresh")),
		ExpiresAt: &past, Scope: ModeRW,
	})
	if err != nil {
		t.Fatal(err)
	}

	g := &Git{d: &module.Deps{Pool: pool, Settings: st, Signer: signer1}}
	job := &jobs.Job{Kind: "git.refresh"}
	if err := g.refresh(t.Context(), job); err != nil {
		t.Fatalf("refresh: %v", err)
	}

	// Account 1 (invalid_grant) must have refresh_token cleared; Account 2 (503)
	// must keep refresh_token with refresh_retry_at set in the future.
	got1, err := store.New(pool).GetAccount(t.Context(), store.GetAccountParams{ID: acct1.ID, UserID: user1})
	if err != nil {
		t.Fatal(err)
	}
	if got1.RefreshToken != nil {
		t.Fatal("expected invalid_grant account to clear refresh_token")
	}
	got2, err := store.New(pool).GetAccount(t.Context(), store.GetAccountParams{ID: acct2.ID, UserID: user2})
	if err != nil {
		t.Fatal(err)
	}
	if got2.RefreshToken == nil || got2.RefreshRetryAt == nil || !got2.RefreshRetryAt.After(time.Now()) {
		t.Fatalf("expected transient failure to defer refresh_retry_at, got %+v", got2)
	}

	// Neither failing account may occupy the next Expiring() batch (no HoL starvation).
	expiring, err := store.New(pool).Expiring(t.Context(), refreshAhead.Seconds())
	if err != nil {
		t.Fatal(err)
	}
	if len(expiring) != 0 {
		t.Fatalf("expected 0 expiring accounts after clear/defer, got %v", expiring)
	}

	// Reseal re-encrypts both accounts under a rotated key.
	signer2 := security.NewSigner("git-key-2", "git-key-1")
	g2 := &Git{d: &module.Deps{Pool: pool, Settings: st, Signer: signer2}}
	var resealed int
	if err := db.In(t.Context(), pool, func(tx *db.Tx) error {
		var err error
		resealed, err = g2.reseal(t.Context(), tx)
		return err
	}); err != nil {
		t.Fatalf("reseal: %v", err)
	}
	if resealed != 2 {
		t.Fatalf("resealed = %d, want 2", resealed)
	}
	signer2Only := security.NewSigner("git-key-2")
	reloaded2, err := store.New(pool).GetAccount(t.Context(), store.GetAccountParams{ID: acct2.ID, UserID: user2})
	if err != nil {
		t.Fatal(err)
	}
	if plain, err := signer2Only.Open(reloaded2.AccessToken); err != nil || string(plain) != "acc-2" {
		t.Fatalf("resealed access token = (%q, %v)", string(plain), err)
	}
	if plain, err := signer2Only.Open(reloaded2.RefreshToken); err != nil || string(plain) != "flaky-refresh" {
		t.Fatalf("resealed refresh token = (%q, %v)", string(plain), err)
	}
}
