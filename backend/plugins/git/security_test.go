package git

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/oauth2"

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

func TestRefreshFailureUsesOnlyOAuthErrorCode(t *testing.T) {
	for body, want := range map[string]error{
		`{"error":"invalid_grant","error_description":"token"}`: errRefreshRejected,
		`{"error":"busy","error_description":"invalid_grant"}`:  errRefreshFailed,
		`private response body`:                                 errRefreshFailed,
	} {
		err := refreshFailure(&oauth2.RetrieveError{Body: []byte(body)})
		if !errors.Is(err, want) || err.Error() != want.Error() {
			t.Fatalf("unexpected error category: %v", err)
		}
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
			_, _ = w.Write([]byte(`{"error":"invalid_grant","error_description":"echo-revoked-refresh","error_uri":"https://example.com/echo"}`))
		case "flaky-refresh":
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte("echo-flaky-refresh"))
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
	creds, _, _, err := g.repoCredentials(t.Context(), pool, user1, []Clone{
		{URL: forgeSrv.URL + "/u1/one.git"}, {URL: forgeSrv.URL + "/u1/two.git"},
	}, true)
	if err != nil || len(creds) != 0 {
		t.Fatalf("rejected account provided %d credentials, err=%v", len(creds), err)
	}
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

	if got1.Status != string(StatusReauthRequired) || accountOut(got1).LastError != errRefreshRejected.Error() ||
		got2.Status != string(StatusActive) || accountOut(got2).LastError != errRefreshFailed.Error() {
		t.Fatal("unexpected account status or unsafe provider failure detail")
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

func TestRollingUpgradeGitAccounts(t *testing.T) {
	if testing.Short() {
		t.Skip("extended test")
	}
	pool := testPool(t)
	ctx, user := t.Context(), uuid.New()
	q := store.New(pool)
	if _, err := pool.Exec(ctx, "INSERT INTO users (id) VALUES ($1)", user); err != nil {
		t.Fatal(err)
	}
	legacySave := func(provider string) uuid.UUID {
		t.Helper()
		var id uuid.UUID
		err := pool.QueryRow(ctx, `INSERT INTO git_accounts (user_id, host, provider, login, username, access_token, refresh_token, expires_at)
			VALUES ($1, 'https://forge.test', $2, 'alice', 'alice', 'sealed', 'renew', now() - interval '1 minute')
			ON CONFLICT (user_id, host) DO UPDATE SET provider = excluded.provider, access_token = excluded.access_token,
			    refresh_token = excluded.refresh_token, expires_at = excluded.expires_at, refresh_retry_at = NULL RETURNING id`,
			user, provider).Scan(&id)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	id := legacySave("forge")
	get := func() store.GitAccount {
		t.Helper()
		a, err := q.GetAccount(ctx, store.GetAccountParams{ID: id, UserID: user})
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	legacyClaim := func(want int64) {
		t.Helper()
		tag, err := pool.Exec(ctx, `UPDATE git_accounts SET refresh_retry_at = now() + interval '30 seconds'
			WHERE id = $1 AND refresh_token IS NOT NULL AND expires_at < now()
			AND (refresh_retry_at IS NULL OR refresh_retry_at <= now())`, id)
		if err != nil || tag.RowsAffected() != want {
			t.Fatalf("old refresh claim: %d, %v, want %d", tag.RowsAffected(), err, want)
		}
	}
	if ids, err := q.Expiring(ctx, 0); err != nil || len(ids) != 1 || ids[0] != id || authKindOf(get()) != AuthOAuth {
		t.Fatalf("legacy account not eligible for renewal: %v, %v", ids, err)
	}
	claim := store.ClaimAccountForRefreshParams{ID: id, LeaseS: refreshLease.Seconds()}
	unlink := store.BeginRevokingAccountParams{ID: id, UserID: user, Status: string(StatusActive), LeaseS: revokeLease.Seconds()}
	legacyClaim(1)
	if get().RefreshLeaseUntil == nil {
		t.Fatal("legacy claim did not register the shared lease")
	}
	if _, err := q.ClaimAccountForRefresh(ctx, claim); !db.IsNotFound(err) {
		t.Fatalf("new refresh overlapped legacy claim: %v", err)
	}
	if _, err := q.BeginRevokingAccount(ctx, unlink); !db.IsNotFound(err) {
		t.Fatalf("unlink overlapped legacy claim: %v", err)
	}
	if _, err := pool.Exec(ctx, "UPDATE git_accounts SET refresh_retry_at = now() + interval '30 minutes' WHERE id = $1", id); err != nil {
		t.Fatal(err)
	}
	if _, err := q.BeginRevokingAccount(ctx, unlink); err != nil {
		t.Fatalf("legacy backoff blocked disconnect: %v", err)
	}
	legacySave("forge")
	legacyClaim(1)
	if _, err := pool.Exec(ctx, "UPDATE git_accounts SET refresh_token = NULL, refresh_retry_at = NULL WHERE id = $1", id); err != nil {
		t.Fatal(err)
	}
	if get().Status != string(StatusReauthRequired) {
		t.Fatal("legacy invalid_grant not reflected in lifecycle")
	}
	legacySave("forge")
	if _, err := q.ClaimAccountForRefresh(ctx, claim); err != nil {
		t.Fatal(err)
	}
	legacyClaim(0)
	legacySave("forge")
	a, err := q.BeginRevokingAccount(ctx, unlink)
	if err != nil {
		t.Fatal(err)
	}
	legacyClaim(0)
	if n, err := q.UpdateAccountSealed(ctx, store.UpdateAccountSealedParams{
		ID: id, AccessToken: []byte("rotated"), OldAccessToken: a.AccessToken, OldRefreshToken: a.RefreshToken,
	}); err != nil || n != 0 {
		t.Fatalf("reseal raced an active disconnect: n=%d err=%v", n, err)
	}
	if _, err := q.BeginRevokingAccount(ctx, unlink); !db.IsNotFound(err) {
		t.Fatal("claimed a live unlink")
	}
	if _, err := pool.Exec(ctx, `UPDATE git_accounts SET refresh_lease_until = now() - interval '1 second',
		refresh_retry_at = now() - interval '1 second' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	legacyClaim(0)
	unlink.Status = string(StatusRevoking)
	reclaimed, err := q.BeginRevokingAccount(ctx, unlink)
	if err != nil {
		t.Fatal(err)
	}
	if err := q.CancelRevokingAccount(ctx, store.CancelRevokingAccountParams{
		ID: id, UserID: user, Status: string(StatusActive), LeaseUntil: a.RefreshLeaseUntil,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := q.DeleteAccountIfTokensMatch(ctx, store.DeleteAccountIfTokensMatchParams{
		ID: id, UserID: user, LeaseUntil: a.RefreshLeaseUntil, AccessToken: a.AccessToken, RefreshToken: a.RefreshToken,
	}); !db.IsNotFound(err) {
		t.Fatal("old unlink could delete a newer claim")
	}
	if current := get(); current.Status != string(StatusRevoking) || !current.RefreshLeaseUntil.Equal(*reclaimed.RefreshLeaseUntil) {
		t.Fatal("old unlink could cancel a newer claim")
	}
	legacySave("")
	if pat := get(); authKindOf(pat) != AuthPAT || pat.Status != string(StatusActive) || pat.RefreshRetryAt != nil || pat.RefreshLeaseUntil != nil {
		t.Fatal("legacy PAT reconnect did not reset credential state")
	}
}

func testMultiConnPool(t *testing.T, maxConns int) *pgxpool.Pool {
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
	schema := "test_git_cas_" + strings.ReplaceAll(uuid.NewString(), "-", "")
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
	q.Set("pool_max_conns", fmt.Sprintf("%d", maxConns))
	u.RawQuery = q.Encode()

	pool, err := db.Open(t.Context(), u.String())
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	t.Cleanup(pool.Close)

	var migSQL strings.Builder
	names, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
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

func TestResealCASProtectsConcurrentRotationRevocationAndDeletion(t *testing.T) {
	if testing.Short() {
		t.Skip("extended test")
	}
	pool := testMultiConnPool(t, 4)
	signerOld := security.NewSigner("old-key")
	signerNew := security.NewSigner("new-key", "old-key")
	signerNewOnly := security.NewSigner("new-key")

	u1, u2, u3 := uuid.New(), uuid.New(), uuid.New()
	for _, id := range []uuid.UUID{u1, u2, u3} {
		if _, err := pool.Exec(t.Context(), "INSERT INTO users (id) VALUES ($1)", id); err != nil {
			t.Fatal(err)
		}
	}

	// acct1: concurrently rotated to fresh tokens under new-key during reseal.
	acct1, err := store.New(pool).SaveAccount(t.Context(), store.SaveAccountParams{
		UserID: u1, Host: "https://gh.example.test", Provider: "gh", Login: "u1", Username: "u1",
		AccessToken: signerOld.Seal([]byte("old-acc-1")), RefreshToken: signerOld.Seal([]byte("old-ref-1")), Scope: ModeRW,
	})
	if err != nil {
		t.Fatal(err)
	}
	// acct2: refresh_token concurrently cleared (NULL) while access_token stays stale under old-key.
	acct2, err := store.New(pool).SaveAccount(t.Context(), store.SaveAccountParams{
		UserID: u2, Host: "https://gh.example.test", Provider: "gh", Login: "u2", Username: "u2",
		AccessToken: signerOld.Seal([]byte("old-acc-2")), RefreshToken: signerOld.Seal([]byte("revoked-ref-2")), Scope: ModeRW,
	})
	if err != nil {
		t.Fatal(err)
	}
	// acct3: concurrently deleted during reseal.
	acct3, err := store.New(pool).SaveAccount(t.Context(), store.SaveAccountParams{
		UserID: u3, Host: "https://gh.example.test", Provider: "gh", Login: "u3", Username: "u3",
		AccessToken: signerOld.Seal([]byte("old-acc-3")), RefreshToken: signerOld.Seal([]byte("old-ref-3")), Scope: ModeRW,
	})
	if err != nil {
		t.Fatal(err)
	}

	g := &Git{d: &module.Deps{Pool: pool, Signer: signerNew}}

	// Hold FOR UPDATE locks on all three rows in txBlocker so g.reseal's
	// ListAccountsForReseal reads the old ciphertexts and then blocks on
	// UpdateAccountSealed until txBlocker mutates & commits!
	locked := make(chan struct{})
	release := make(chan struct{})
	blockerDone := make(chan error, 1)
	go func() {
		blockerDone <- db.In(t.Context(), pool, func(tx *db.Tx) error {
			if _, err := tx.Exec(t.Context(), "SELECT id FROM git_accounts ORDER BY id FOR UPDATE"); err != nil {
				return err
			}
			close(locked)
			<-release
			// 1. Rotate acct1 under new key.
			if err := store.New(tx).Refreshed(t.Context(), store.RefreshedParams{
				ID:           acct1.ID,
				AccessToken:  signerNew.Seal([]byte("fresh-acc-1")),
				RefreshToken: signerNew.Seal([]byte("fresh-ref-1")),
			}); err != nil {
				return err
			}
			// 2. Clear refresh_token on acct2 (invalid_grant) while access_token stays old-key sealed.
			if err := store.New(tx).ClearRefreshToken(t.Context(), store.ClearRefreshTokenParams{
				ID: acct2.ID, OldRefreshToken: acct2.RefreshToken,
			}); err != nil {
				return err
			}
			// 3. Delete acct3.
			_, err := store.New(tx).DeleteAccount(t.Context(), store.DeleteAccountParams{ID: acct3.ID, UserID: u3})
			return err
		})
	}()
	<-locked

	resealErr := make(chan error, 1)
	var resealed int
	go func() {
		resealErr <- db.In(t.Context(), pool, func(tx *db.Tx) error {
			var err error
			resealed, err = g.reseal(t.Context(), tx)
			return err
		})
	}()

	// Wait briefly so g.reseal completes ListAccountsForReseal and blocks on the first UPDATE.
	time.Sleep(100 * time.Millisecond)
	close(release)

	if err := <-blockerDone; err != nil {
		t.Fatalf("blocker tx: %v", err)
	}
	if err := <-resealErr; err != nil {
		t.Fatalf("reseal tx: %v", err)
	}

	// Only acct2 needed resealing after concurrent changes (acct1 was already
	// fresh under new-key, acct3 was deleted).
	if resealed != 1 {
		t.Fatalf("resealed = %d, want 1", resealed)
	}

	// acct1 must retain the newly rotated tokens (not clobbered by old-acc-1).
	got1, err := store.New(pool).GetAccount(t.Context(), store.GetAccountParams{ID: acct1.ID, UserID: u1})
	if err != nil {
		t.Fatal(err)
	}
	if p, err := signerNewOnly.Open(got1.AccessToken); err != nil || string(p) != "fresh-acc-1" {
		t.Fatalf("acct1 access_token = (%q, %v), want fresh-acc-1", p, err)
	}
	if p, err := signerNewOnly.Open(got1.RefreshToken); err != nil || string(p) != "fresh-ref-1" {
		t.Fatalf("acct1 refresh_token = (%q, %v), want fresh-ref-1", p, err)
	}

	// acct2 must have access_token resealed under new-key AND refresh_token kept NULL!
	got2, err := store.New(pool).GetAccount(t.Context(), store.GetAccountParams{ID: acct2.ID, UserID: u2})
	if err != nil {
		t.Fatal(err)
	}
	if p, err := signerNewOnly.Open(got2.AccessToken); err != nil || string(p) != "old-acc-2" {
		t.Fatalf("acct2 access_token = (%q, %v), want old-acc-2 resealed under new-key", p, err)
	}
	if got2.RefreshToken != nil {
		t.Fatal("acct2 revoked refresh_token was resurrected by Reseal!")
	}

	// acct3 must remain deleted.
	if _, err := store.New(pool).GetAccount(t.Context(), store.GetAccountParams{ID: acct3.ID, UserID: u3}); !db.IsNotFound(err) {
		t.Fatalf("acct3 should remain deleted, got err = %v", err)
	}
}

func TestRefreshAccountRunsHTTPOutsideDBTxPreventsDoubleSpendAndRespectsReconnect(t *testing.T) {
	if testing.Short() {
		t.Skip("extended test")
	}
	// pool_max_conns=1 mathematically proves ZERO DB connection or row lock is
	// held across the OAuth token refresh HTTP request.
	pool := testPool(t)
	signer := security.NewSigner("refresh-test-key")
	u1, u2 := uuid.New(), uuid.New()
	for _, id := range []uuid.UUID{u1, u2} {
		if _, err := pool.Exec(t.Context(), "INSERT INTO users (id) VALUES ($1)", id); err != nil {
			t.Fatal(err)
		}
	}

	var calls atomic.Int32
	var acquiredDuringHTTP int32
	var pingErrDuringHTTP error
	var concurrentDid bool
	var concurrentErr error
	var acct1ID, acct2ID uuid.UUID
	var g *Git

	forgeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		rt := r.Form.Get("refresh_token")
		switch rt {
		case "single-use-1":
			calls.Add(1)
			acquiredDuringHTTP = pool.Stat().AcquiredConns()
			pingErrDuringHTTP = pool.Ping(r.Context())
			// Attempt a concurrent refresh for the same account while HTTP is in flight.
			// Must observe the active lease and NOT hit the OAuth server a second time!
			_, concurrentDid, concurrentErr = g.refreshAccount(r.Context(), acct1ID, refreshAhead)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"access_token":"new-acc-1","refresh_token":"new-ref-1","token_type":"bearer","expires_in":3600}`))
		case "single-use-2":
			// Simulate user reconnecting the account with fresh tokens mid-HTTP.
			if _, err := store.New(pool).SaveAccount(r.Context(), store.SaveAccountParams{
				UserID: u2, Host: "http://" + r.Host, Provider: "forge", Login: "u2", Username: "u2",
				AccessToken: signer.Seal([]byte("reconnected-acc-2")), RefreshToken: signer.Seal([]byte("reconnected-ref-2")),
				Scope: ModeRW,
			}); err != nil {
				t.Errorf("concurrent SaveAccount failed: %v", err)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"access_token":"stale-refresh-acc-2","refresh_token":"stale-refresh-ref-2","token_type":"bearer","expires_in":3600}`))
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer forgeSrv.Close()

	cfgFile := t.TempDir() + "/settings.yaml"
	cfg := fmt.Sprintf("platform:\n  external_url: https://idekube.test\ngit:\n  allow_insecure_http: true\n  providers:\n    - name: forge\n      kind: gitea\n      base_url: %s\n      client_id: cid\n      client_secret: csec\n", forgeSrv.URL)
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
		UserID: u1, Host: forgeSrv.URL, Provider: "forge", Login: "u1", Username: "u1",
		AccessToken: signer.Seal([]byte("old-acc-1")), RefreshToken: signer.Seal([]byte("single-use-1")),
		ExpiresAt: &past, Scope: ModeRW,
	})
	if err != nil {
		t.Fatal(err)
	}
	acct1ID = acct1.ID
	acct2, err := store.New(pool).SaveAccount(t.Context(), store.SaveAccountParams{
		UserID: u2, Host: forgeSrv.URL, Provider: "forge", Login: "u2", Username: "u2",
		AccessToken: signer.Seal([]byte("old-acc-2")), RefreshToken: signer.Seal([]byte("single-use-2")),
		ExpiresAt: &past, Scope: ModeRW,
	})
	if err != nil {
		t.Fatal(err)
	}
	acct2ID = acct2.ID

	g = &Git{d: &module.Deps{Pool: pool, Settings: st, Signer: signer}}

	// Case 1: Refresh succeeds without holding DB conn/tx, and concurrent caller does not double-spend.
	updated, did, err := g.refreshAccount(t.Context(), acct1ID, refreshAhead)
	if err != nil || !did {
		t.Fatalf("refreshAccount acct1 = (did=%v, err=%v), want (true, nil)", did, err)
	}
	if acquiredDuringHTTP != 0 || pingErrDuringHTTP != nil {
		t.Fatalf("DB connection held during OAuth refresh HTTP call: acquired=%d ping=%v", acquiredDuringHTTP, pingErrDuringHTTP)
	}
	if calls.Load() != 1 || concurrentDid || concurrentErr != nil {
		t.Fatalf("concurrent refresh double-spent or errored: calls=%d concurrentDid=%v concurrentErr=%v", calls.Load(), concurrentDid, concurrentErr)
	}
	if p, err := signer.Open(updated.AccessToken); err != nil || string(p) != "new-acc-1" {
		t.Fatalf("updated access token = (%q, %v), want new-acc-1", p, err)
	}

	// Case 2: Concurrent reconnect mid-HTTP is not overwritten by stale refresh response.
	_, did2, err2 := g.refreshAccount(t.Context(), acct2ID, refreshAhead)
	if err2 != nil || did2 {
		t.Fatalf("refreshAccount acct2 during reconnect = (did=%v, err=%v), want (false, nil)", did2, err2)
	}
	got2, err := store.New(pool).GetAccount(t.Context(), store.GetAccountParams{ID: acct2ID, UserID: u2})
	if err != nil {
		t.Fatal(err)
	}
	if p, err := signer.Open(got2.AccessToken); err != nil || string(p) != "reconnected-acc-2" {
		t.Fatalf("reconnected access token overwritten: (%q, %v)", p, err)
	}
	if p, err := signer.Open(got2.RefreshToken); err != nil || string(p) != "reconnected-ref-2" {
		t.Fatalf("reconnected refresh token overwritten: (%q, %v)", p, err)
	}
}
