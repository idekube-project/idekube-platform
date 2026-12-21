package auth

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/audit"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/bus"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/events"
	"github.com/idekube-project/idekube-platform/backend/core/guard"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/notice"
	"github.com/idekube-project/idekube-platform/backend/core/outbound"
	"github.com/idekube-project/idekube-platform/backend/core/platform"
	"github.com/idekube-project/idekube-platform/backend/core/security"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
	authstore "github.com/idekube-project/idekube-platform/backend/modules/auth/store"
	"github.com/idekube-project/idekube-platform/backend/modules/job"
	"github.com/idekube-project/idekube-platform/backend/modules/user"
	userstore "github.com/idekube-project/idekube-platform/backend/modules/user/store"
)

func TestSettingsValidateProviders(t *testing.T) {
	t.Parallel()
	base := Section.Defaults()
	valid := base
	valid.Providers = []Provider{
		{Name: "oidc", ClientID: "id", ClientSecret: "sec", Issuer: "https://idp.example.org"},
		{
			Name: "oauth", ClientID: "id2", ClientSecret: "sec2",
			AuthorizationURL: "https://idp.example.org/auth",
			TokenURL:         "https://idp.example.org/token",
			UserinfoURL:      "https://idp.example.org/userinfo",
		},
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid settings rejected: %v", err)
	}

	withProviders := func(p []Provider) Settings {
		s := base
		s.Providers = p
		return s
	}

	cases := []struct {
		name string
		s    Settings
	}{
		{"duplicate name", withProviders([]Provider{
			{Name: "dup", Issuer: "https://a.example.org"},
			{Name: "dup", Issuer: "https://b.example.org"},
		})},
		{"missing issuer and endpoints", withProviders([]Provider{
			{Name: "empty", AuthorizationURL: "https://a.example.org/auth"},
		})},
		{"bad scheme", withProviders([]Provider{
			{Name: "bad", Issuer: "javascript:alert(1)"},
		})},
		{"missing host", withProviders([]Provider{
			{Name: "nohost", Issuer: "https:///path"},
		})},
	}
	for _, tc := range cases {
		if err := tc.s.Validate(); err == nil {
			t.Errorf("%s: expected validation error", tc.name)
		}
	}
}

func TestSettingsValidateTTLs(t *testing.T) {
	t.Parallel()
	valid := Settings{AccessTokenTTLS: minAccessTokenTTLS, RefreshTokenTTLS: minRefreshTokenTTLS}
	if err := valid.Validate(); err != nil {
		t.Fatalf("boundary TTLs rejected: %v", err)
	}
	cases := []struct {
		name string
		s    Settings
	}{
		{"zero access TTL", Settings{AccessTokenTTLS: 0, RefreshTokenTTLS: 3600}},
		{"access TTL below minimum", Settings{AccessTokenTTLS: 59, RefreshTokenTTLS: 3600}},
		{"zero refresh TTL", Settings{AccessTokenTTLS: 900, RefreshTokenTTLS: 0}},
		{"refresh TTL below minimum", Settings{AccessTokenTTLS: 60, RefreshTokenTTLS: 299}},
		{"refresh shorter than access", Settings{AccessTokenTTLS: 600, RefreshTokenTTLS: 300}},
	}
	for _, tc := range cases {
		if err := tc.s.Validate(); err == nil {
			t.Errorf("%s: expected TTL validation error", tc.name)
		}
	}
}

func TestOIDCErrorRedirect(t *testing.T) {
	t.Parallel()
	ui := "https://idekube.example.org"
	cases := []struct {
		name string
		flow pending
		code string
		want string
	}{
		{
			name: "sign-in failure goes to login",
			flow: pending{Next: "/workspaces"},
			code: "oidc_filtered",
			want: ui + "/login?error=oidc_filtered",
		},
		{
			name: "identity link failure returns to profile security tab",
			flow: pending{Link: "user-1", Next: "/profile"},
			code: "oidc_identity_taken",
			want: ui + "/profile?error=oidc_identity_taken&tab=security",
		},
		{
			name: "sso reauth failure returns to flow.Next preserving query",
			flow: pending{Confirm: &confirming{User: "u", Session: "s"}, Next: "/profile?tab=developer"},
			code: "reauth_mismatch",
			want: ui + "/profile?error=reauth_mismatch&tab=developer",
		},
		{
			name: "sso reauth blocks open redirect in flow.Next",
			flow: pending{Confirm: &confirming{User: "u", Session: "s"}, Next: "//evil.example/phish"},
			code: "reauth_mismatch",
			want: ui + "/?error=reauth_mismatch",
		},
	}
	for _, tc := range cases {
		if got := errorRedirect(ui, tc.flow, tc.code); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestOIDCDiscoveryChecksIssuerAndBoundsBody(t *testing.T) {
	var body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	a := &Auth{HTTP: srv.Client()}

	// Missing issuer must fail.
	body = `{"authorization_endpoint":"` + srv.URL + `/a","token_endpoint":"` + srv.URL + `/t","userinfo_endpoint":"` + srv.URL + `/u"}`
	if _, _, _, err := a.endpoints(t.Context(), Provider{Name: "p", Issuer: srv.URL}); err == nil {
		t.Fatal("expected error when discovery issuer is empty")
	}

	// Mismatched issuer must fail.
	body = `{"issuer":"https://evil.example.org","authorization_endpoint":"` + srv.URL + `/a","token_endpoint":"` + srv.URL + `/t","userinfo_endpoint":"` + srv.URL + `/u"}`
	if _, _, _, err := a.endpoints(t.Context(), Provider{Name: "p", Issuer: srv.URL}); err == nil {
		t.Fatal("expected error when discovery issuer mismatches")
	}

	// Bad discovered URL scheme must fail.
	body = `{"issuer":"` + srv.URL + `","authorization_endpoint":"javascript:alert(1)","token_endpoint":"` + srv.URL + `/t","userinfo_endpoint":"` + srv.URL + `/u"}`
	if _, _, _, err := a.endpoints(t.Context(), Provider{Name: "p", Issuer: srv.URL}); err == nil {
		t.Fatal("expected error when discovered authorization_endpoint is non-http(s)")
	}

	body = `{"issuer":"` + srv.URL + `","authorization_endpoint":"` + srv.URL + `/a","token_endpoint":"https://other.example/t","userinfo_endpoint":"` + srv.URL + `/u"}`
	if _, _, _, err := a.endpoints(t.Context(), Provider{Name: "p", Issuer: srv.URL}); err == nil {
		t.Fatal("discovery cannot repoint the client secret")
	}
	if _, _, _, err := a.endpoints(t.Context(), Provider{Name: "p", Issuer: srv.URL, TokenURL: "https://other.example/t"}); err != nil {
		t.Fatal(err)
	}

	// Matching issuer (even with trailing slash) succeeds.
	body = `{"issuer":"` + srv.URL + `/","authorization_endpoint":"` + srv.URL + `/a","token_endpoint":"` + srv.URL + `/t","userinfo_endpoint":"` + srv.URL + `/u"}`
	authURL, tokURL, uiURL, err := a.endpoints(t.Context(), Provider{Name: "p", Issuer: srv.URL})
	if err != nil || authURL != srv.URL+"/a" || tokURL != srv.URL+"/t" || uiURL != srv.URL+"/u" {
		t.Fatalf("endpoints = (%q, %q, %q, %v)", authURL, tokURL, uiURL, err)
	}

	// Oversized JSON (> 1 MiB) is truncated and rejected.
	body = `{"issuer":"` + srv.URL + `","pad":"` + strings.Repeat("a", oidcMaxJSONBody+1024) + `"}`
	var out map[string]any
	if err := getJSON(t.Context(), a.HTTP, srv.URL, "", &out); err == nil {
		t.Fatal("expected error decoding >1 MiB JSON response")
	}
}

func TestPasswordResetNoticeUnsealsToken(t *testing.T) {
	signer := security.NewSigner("reset-secret")
	a := &Auth{d: &module.Deps{Signer: signer}}
	sealed := base64.RawURLEncoding.EncodeToString(signer.Seal([]byte("super-secret-reset-token")))

	told, err := a.resetNotice().Tell(t.Context(), nil, events.Event{
		ID:   "auth.password_reset:1",
		Type: resetKind,
		Detail: map[string]any{
			"address":      "alice@example.org",
			"token_sealed": sealed,
			"locale":       "en",
			"username":     "alice",
		},
	})
	if err != nil {
		t.Fatalf("resetNotice.Tell: %v", err)
	}
	if told == nil || told.Link != "/reset-password#super-secret-reset-token" || len(told.Addresses) != 1 || told.Addresses[0] != "alice@example.org" {
		t.Fatalf("unexpected notice: %+v", told)
	}

	// Dual-write event prefers token_sealed over plaintext token.
	toldBoth, err := a.resetNotice().Tell(t.Context(), nil, events.Event{
		ID:   "auth.password_reset:2",
		Type: resetKind,
		Detail: map[string]any{
			"address":      "alice@example.org",
			"token_sealed": sealed,
			"token":        "legacy-ignored",
			"locale":       "en",
			"username":     "alice",
		},
	})
	if err != nil || toldBoth == nil || toldBoth.Link != "/reset-password#super-secret-reset-token" {
		t.Fatalf("dual-write Tell = (%+v, %v), want token_sealed preferred", toldBoth, err)
	}

	// Rolling-upgrade legacy plaintext fallback still works.
	toldLegacy, err := a.resetNotice().Tell(t.Context(), nil, events.Event{
		ID:   "auth.password_reset:3",
		Type: resetKind,
		Detail: map[string]any{
			"address":  "alice@example.org",
			"token":    "legacy-reset-token",
			"locale":   "en",
			"username": "alice",
		},
	})
	if err != nil || toldLegacy == nil || toldLegacy.Link != "/reset-password#legacy-reset-token" {
		t.Fatalf("legacy Tell = (%+v, %v), want fallback token", toldLegacy, err)
	}
}

func TestPasswordResetSealedOnlyAndJobRedaction(t *testing.T) {
	if testing.Short() {
		t.Skip("extended test")
	}
	baseURL := cmp.Or(os.Getenv("IDEKUBE_TEST_DATABASE_URL"), "postgresql://idekube:idekube@127.0.0.1:5432/idekube_test")
	admin, err := db.Open(t.Context(), baseURL)
	if err != nil {
		t.Skipf("postgres unavailable: %v", err)
	}
	if err := admin.Ping(t.Context()); err != nil {
		admin.Close()
		t.Skipf("postgres unavailable: %v", err)
	}
	valkeyURL := cmp.Or(os.Getenv("IDEKUBE_TEST_VALKEY_URL"), "valkey://127.0.0.1:6379/15")
	b, err := bus.Open(valkeyURL, "test-auth-reset-"+strings.ReplaceAll(uuid.NewString(), "-", ""))
	if err != nil {
		admin.Close()
		t.Skipf("valkey unavailable: %v", err)
	}
	if err := b.Client.Do(t.Context(), b.Client.B().Ping().Build()).Error(); err != nil {
		b.Close()
		admin.Close()
		t.Skipf("valkey unavailable: %v", err)
	}
	t.Cleanup(b.Close)

	schemaName := "auth_reset_test_" + strings.ReplaceAll(uuid.NewString()[:12], "-", "")
	if _, err := admin.Exec(t.Context(), "CREATE SCHEMA "+schemaName); err != nil {
		admin.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+schemaName+" CASCADE")
		admin.Close()
	})
	parsed, err := url.Parse(baseURL)
	if err != nil {
		t.Fatal(err)
	}
	q := parsed.Query()
	q.Set("search_path", schemaName)
	parsed.RawQuery = q.Encode()
	pool, err := db.Open(t.Context(), parsed.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)

	ctx := t.Context()
	if _, err := pool.Exec(ctx, `
		CREATE TABLE users (
			id uuid DEFAULT gen_random_uuid() PRIMARY KEY,
			username varchar(64) NOT NULL,
			email varchar(254),
			display_name varchar(128) NOT NULL DEFAULT '',
			password_hash text,
			status varchar(16) NOT NULL DEFAULT 'active',
			last_login_at timestamptz,
			created_at timestamptz NOT NULL DEFAULT now(),
			updated_at timestamptz NOT NULL DEFAULT now(),
			totp_secret bytea,
			locale varchar(16) NOT NULL DEFAULT 'en',
			tags text[] NOT NULL DEFAULT '{}',
			note text NOT NULL DEFAULT '',
			credentials_version bigint NOT NULL DEFAULT 1,
			source varchar(32) NOT NULL DEFAULT 'local',
			avatar_version int NOT NULL DEFAULT 0
		);
		CREATE TABLE password_reset_tokens (
			digest bytea PRIMARY KEY,
			user_id uuid NOT NULL,
			credentials_version bigint NOT NULL,
			created_at timestamptz NOT NULL DEFAULT now(),
			expires_at timestamptz NOT NULL
		);
		CREATE TABLE settings (
			name varchar(64) PRIMARY KEY,
			value jsonb DEFAULT '{}' NOT NULL,
			updated_at timestamptz DEFAULT now() NOT NULL
		);
		CREATE TABLE events (
			id varchar(256) PRIMARY KEY,
			type varchar(128) NOT NULL,
			published_at timestamptz DEFAULT now() NOT NULL
		);
		CREATE TABLE jobs (
			id bigint GENERATED BY DEFAULT AS IDENTITY PRIMARY KEY,
			kind varchar(64) NOT NULL,
			payload jsonb DEFAULT '{}' NOT NULL,
			key varchar(256),
			status varchar(16) DEFAULT 'queued' NOT NULL,
			attempts integer DEFAULT 0 NOT NULL,
			max_attempts integer NOT NULL,
			priority smallint DEFAULT 0 NOT NULL,
			run_at timestamptz DEFAULT now() NOT NULL,
			lease_until timestamptz,
			worker varchar(128) DEFAULT '' NOT NULL,
			error text DEFAULT '' NOT NULL,
			result jsonb,
			created_by uuid,
			created_by_name varchar(128) DEFAULT 'system' NOT NULL,
			created_at timestamptz DEFAULT now() NOT NULL,
			started_at timestamptz,
			finished_at timestamptz,
			updated_at timestamptz DEFAULT now() NOT NULL
		);
		CREATE UNIQUE INDEX uq_jobs_key_queued ON jobs (key) WHERE (status = 'queued');
	`); err != nil {
		t.Fatalf("setup schema: %v", err)
	}

	st := settings.NewStore(pool, "")
	for _, sec := range []settings.Entry{Section, platform.Section, guard.Section, jobs.Section} {
		if err := st.Register(sec); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.In(ctx, pool, func(tx *db.Tx) error {
		_, err := st.Update(ctx, tx, platform.Section.Name(), settings.Doc{"external_url": "https://idekube.example.org"})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.Reload(ctx); err != nil {
		t.Fatal(err)
	}

	signer := security.NewSigner("test-reset-secret-key-32-bytes!!!!")
	runner := jobs.New(pool, st, nil, "test")
	ev := events.New(runner)
	if err := ev.Declare("auth", nil, []string{resetKind}); err != nil {
		t.Fatal(err)
	}
	runner.Register(ev.Subscribe("notice", events.Handler{
		On:  resetKind,
		Run: func(context.Context, events.Event) error { return nil },
	}))
	noticesReg := &notice.Registry{}
	noticesReg.Delivered(func(context.Context, notice.Kind, events.Event, notice.Notice) error { return nil }, func(string) bool { return true })

	var userID uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO users (username, email, source, status) VALUES ('alice', 'alice@example.org', 'local', 'active') RETURNING id`).Scan(&userID); err != nil {
		t.Fatal(err)
	}

	a := &Auth{d: &module.Deps{
		Pool:     pool,
		Bus:      b,
		Settings: st,
		Events:   ev,
		Jobs:     runner,
		Notices:  noticesReg,
		Signer:   signer,
	}}
	if err := db.In(ctx, pool, func(tx *db.Tx) error {
		return a.forgot(ctx, tx, Forgotten{Login: "alice"})
	}); err != nil {
		t.Fatalf("forgot: %v", err)
	}

	var jobPayload []byte
	if err := pool.QueryRow(ctx, `SELECT payload FROM jobs WHERE kind = 'notice.on.auth.password_reset' ORDER BY id DESC LIMIT 1`).Scan(&jobPayload); err != nil {
		t.Fatalf("read reset job payload: %v", err)
	}
	var parsedEvent events.Event
	if err := json.Unmarshal(jobPayload, &parsedEvent); err != nil {
		t.Fatal(err)
	}
	sealedB64, ok := parsedEvent.Detail["token_sealed"].(string)
	if !ok || sealedB64 == "" {
		t.Fatalf("missing token_sealed in payload: %s", string(jobPayload))
	}
	if _, hasPlain := parsedEvent.Detail["token"]; hasPlain {
		t.Fatalf("jobs.payload must not store plaintext token: %s", string(jobPayload))
	}
	told, err := a.resetNotice().Tell(ctx, pool, parsedEvent)
	if err != nil {
		t.Fatalf("resetNotice.Tell: %v", err)
	}
	plainToken, ok := strings.CutPrefix(told.Link, "/reset-password#")
	if !ok || plainToken == "" {
		t.Fatalf("unexpected unsealed link %q", told.Link)
	}
	if strings.Contains(string(jobPayload), plainToken) {
		t.Fatalf("jobs.payload leaked plaintext reset token")
	}

	// Verify GET /v1/jobs redacts token_sealed.
	jobAPI := api.New(pool, st, apierr.NewErrors(), "test")
	adminPrincipal := authz.NewPrincipal(userID, "alice", []string{"job_reader"}, map[string][]string{"job_reader": {job.Read}})
	jobAPI.Authenticate(func(context.Context, db.DBTX, string) (*authz.Principal, error) {
		return adminPrincipal, nil
	})
	job.New(&module.Deps{Pool: pool, Jobs: runner}).Module().Routes(jobAPI)
	req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/v1/jobs?kind=notice.on.auth.password_reset", nil)
	req.Header.Set("Authorization", "Bearer test")
	rec := httptest.NewRecorder()
	jobAPI.Mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /v1/jobs = %d: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), plainToken) || strings.Contains(rec.Body.String(), sealedB64) {
		t.Fatalf("GET /v1/jobs leaked reset token material: %s", rec.Body.String())
	}
	var jobPage struct {
		Items []struct {
			Payload map[string]any `json:"payload"`
		} `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &jobPage); err != nil || len(jobPage.Items) == 0 {
		t.Fatalf("unmarshal GET /v1/jobs (%v): %s", err, rec.Body.String())
	}
	redactedDetail := jobPage.Items[0].Payload["detail"].(map[string]any)
	if redactedDetail["token_sealed"] != "[REDACTED]" {
		t.Fatalf("GET /v1/jobs did not redact token_sealed: %+v", redactedDetail)
	}
}

func TestMFATicketLuaPreventsResurrectionAndEnforcesBudget(t *testing.T) {
	valkeyURL := cmp.Or(os.Getenv("IDEKUBE_TEST_VALKEY_URL"), "valkey://127.0.0.1:6379/15")
	b, err := bus.Open(valkeyURL, "test-auth-"+strings.ReplaceAll(uuid.NewString(), "-", ""))
	if err != nil {
		t.Skipf("valkey unavailable: %v", err)
	}
	if err := b.Client.Do(t.Context(), b.Client.B().Ping().Build()).Error(); err != nil {
		b.Close()
		t.Skipf("valkey unavailable: %v", err)
	}
	t.Cleanup(b.Close)

	a := &Auth{d: &module.Deps{Bus: b}}
	missingKey := a.challengeKey("does-not-exist")

	// Calling mfaAttempt and mfaSetWebAuthn on a missing/expired key must NOT recreate it.
	if _, err := mfaAttempt.Exec(t.Context(), b.Client, []string{missingKey}, []string{"5"}).ToString(); err == nil {
		t.Fatal("expected error on missing MFA ticket")
	}
	if ok, err := mfaSetWebAuthn.Exec(t.Context(), b.Client, []string{missingKey}, []string{`{}`}).AsInt64(); err != nil || ok != 0 {
		t.Fatalf("mfaSetWebAuthn on missing key = (%d, %v), want (0, nil)", ok, err)
	}
	exists, err := b.Client.Do(t.Context(), b.Client.B().Exists().Key(missingKey).Build()).AsInt64()
	if err != nil || exists != 0 {
		t.Fatalf("expired ticket was resurrected: exists=%d err=%v", exists, err)
	}

	// A zombie key with TTL = -1 must be rejected and deleted.
	zombieKey := a.challengeKey("zombie")
	if err := b.Client.Do(t.Context(), b.Client.B().Hset().Key(zombieKey).FieldValue().FieldValue("user", uuid.NewString()).Build()).Error(); err != nil {
		t.Fatal(err)
	}
	if _, err := mfaAttempt.Exec(t.Context(), b.Client, []string{zombieKey}, []string{"5"}).ToString(); err == nil {
		t.Fatal("expected zombie key without TTL to be rejected")
	}
	exists, _ = b.Client.Do(t.Context(), b.Client.B().Exists().Key(zombieKey).Build()).AsInt64()
	if exists != 0 {
		t.Fatal("zombie key was not deleted")
	}

	// A live expiring ticket allows maxAttempts tries and preserves its TTL.
	liveKey := a.challengeKey("live")
	uid := uuid.NewString()
	for _, r := range b.Client.DoMulti(t.Context(),
		b.Client.B().Hset().Key(liveKey).FieldValue().FieldValue("user", uid).FieldValue("attempts", "0").Build(),
		b.Client.B().Expire().Key(liveKey).Seconds(int64((2 * time.Minute).Seconds())).Build(),
	) {
		if r.Error() != nil {
			t.Fatal(r.Error())
		}
	}
	if ok, err := mfaSetWebAuthn.Exec(t.Context(), b.Client, []string{liveKey}, []string{`{"ok":true}`}).AsInt64(); err != nil || ok != 1 {
		t.Fatalf("mfaSetWebAuthn live = (%d, %v), want (1, nil)", ok, err)
	}
	for range maxAttempts {
		got, err := mfaAttempt.Exec(t.Context(), b.Client, []string{liveKey}, []string{"5"}).ToString()
		if err != nil || got != uid {
			t.Fatalf("mfaAttempt live = (%q, %v), want (%q, nil)", got, err, uid)
		}
	}
	if _, err := mfaAttempt.Exec(t.Context(), b.Client, []string{liveKey}, []string{"5"}).ToString(); err == nil {
		t.Fatal("6th attempt should fail and delete key")
	}

	key := a.enrollKey("webauthn", uuid.New())
	tx := db.Begin(nil)
	a.consumeEnrollment(tx, key, "consumed")
	if err := b.Client.Do(t.Context(), b.Client.B().Set().Key(key).Value("newer").Ex(time.Minute).Build()).Error(); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got, err := b.Client.Do(t.Context(), b.Client.B().Get().Key(key).Build()).ToString(); err != nil || got != "newer" {
		t.Fatalf("old commit removed newer enrollment: %q, %v", got, err)
	}
	tx = db.Begin(nil)
	a.consumeEnrollment(tx, key, "newer")
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n, err := b.Client.Do(t.Context(), b.Client.B().Exists().Key(key).Build()).AsInt64(); err != nil || n != 0 {
		t.Fatalf("consumed challenge still present: %d, %v", n, err)
	}

	// Verify OIDC state rejects provider mismatch even before hitting upstream.
	state := security.Token(16)
	raw, _ := json.Marshal(pending{Provider: "provider-a", Verifier: "v", Browser: "b"})
	if err := b.Client.Do(t.Context(), b.Client.B().Set().Key(b.Key("oidc", "state", state)).Value(string(raw)).Ex(time.Minute).Build()).Error(); err != nil {
		t.Fatal(err)
	}
	if _, err := a.takeFlow(t.Context(), Provider{Name: "provider-b"}, state, "b"); err == nil || !strings.Contains(err.Error(), "another provider") {
		t.Fatalf("expected provider mismatch error, got %v", err)
	}
}

func TestOIDCPrivateNetworksRequireProviderOptIn(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"sub":"alice"}`))
	}))
	defer srv.Close()
	a := New(&module.Deps{}, nil)
	if _, _, _, err := a.endpoints(t.Context(), Provider{Issuer: srv.URL}); !errors.Is(err, outbound.ErrNotPublic) {
		t.Fatalf("private discovery endpoint: %v", err)
	}
	var info map[string]any
	if err := getJSON(t.Context(), a.providerClient(Provider{AllowPrivateNetworks: true}), srv.URL, "", &info); err != nil {
		t.Fatal(err)
	}
	if err := getJSON(t.Context(), a.providerClient(Provider{}), srv.URL, "dummy", &info); !errors.Is(err, outbound.ErrNotPublic) {
		t.Fatalf("private connection reused across provider policies: %v", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("%d requests reached a private service", calls.Load())
	}
}

func TestAuthHTTPDisablesRedirects(t *testing.T) {
	t.Parallel()
	var reachedTarget atomic.Bool
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		reachedTarget.Store(true)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"issuer":"x"}`))
	}))
	defer target.Close()

	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusFound)
	}))
	defer redirector.Close()

	a := New(&module.Deps{Passwords: security.NewPasswords(security.DefaultArgon2)}, nil)
	var out map[string]any
	if err := getJSON(t.Context(), a.providerClient(Provider{AllowPrivateNetworks: true}), redirector.URL, "secret-bearer", &out); err == nil {
		t.Fatal("expected Auth.HTTP to reject 302 redirect instead of following it")
	}
	if reachedTarget.Load() {
		t.Fatal("Auth.HTTP followed redirect to target server")
	}
}

type authTestEnv struct {
	pool   interface{ Close() }
	dbPool *module.Deps
	bus    *bus.Bus
}

func openAuthEnv(t *testing.T, prefix string) *authTestEnv {
	t.Helper()
	baseURL := cmp.Or(os.Getenv("IDEKUBE_TEST_DATABASE_URL"), "postgresql://idekube:idekube@127.0.0.1:5432/idekube_test")
	admin, err := db.Open(t.Context(), baseURL)
	if err != nil {
		t.Skipf("postgres unavailable: %v", err)
	}
	if err := admin.Ping(t.Context()); err != nil {
		admin.Close()
		t.Skipf("postgres unavailable: %v", err)
	}
	valkeyURL := cmp.Or(os.Getenv("IDEKUBE_TEST_VALKEY_URL"), "valkey://127.0.0.1:6379/15")
	b, err := bus.Open(valkeyURL, "test-"+prefix+"-"+strings.ReplaceAll(uuid.NewString(), "-", ""))
	if err != nil {
		admin.Close()
		t.Skipf("valkey unavailable: %v", err)
	}
	if err := b.Client.Do(t.Context(), b.Client.B().Ping().Build()).Error(); err != nil {
		b.Close()
		admin.Close()
		t.Skipf("valkey unavailable: %v", err)
	}
	t.Cleanup(b.Close)

	schemaName := prefix + "_" + strings.ReplaceAll(uuid.NewString()[:12], "-", "")
	if _, err := admin.Exec(t.Context(), "CREATE SCHEMA "+schemaName); err != nil {
		admin.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+schemaName+" CASCADE")
		admin.Close()
	})
	parsed, err := url.Parse(baseURL)
	if err != nil {
		t.Fatal(err)
	}
	q := parsed.Query()
	q.Set("search_path", schemaName)
	parsed.RawQuery = q.Encode()
	pool, err := db.Open(t.Context(), parsed.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)

	if _, err := pool.Exec(t.Context(), `
		CREATE TABLE users (
			id uuid DEFAULT gen_random_uuid() PRIMARY KEY,
			username varchar(64) NOT NULL,
			email varchar(254),
			display_name varchar(128) NOT NULL DEFAULT '',
			password_hash text,
			status varchar(16) NOT NULL DEFAULT 'active',
			last_login_at timestamptz,
			created_at timestamptz NOT NULL DEFAULT now(),
			updated_at timestamptz NOT NULL DEFAULT now(),
			totp_secret bytea,
			locale varchar(16) NOT NULL DEFAULT 'en',
			tags text[] NOT NULL DEFAULT '{}',
			note text NOT NULL DEFAULT '',
			credentials_version bigint NOT NULL DEFAULT 0,
			source varchar(32) NOT NULL DEFAULT 'local',
			avatar_version int NOT NULL DEFAULT 0
		);
		CREATE TABLE roles (
			name varchar(64) PRIMARY KEY,
			description text NOT NULL DEFAULT '',
			permissions text[] NOT NULL DEFAULT '{}',
			builtin boolean NOT NULL DEFAULT false,
			updated_at timestamptz NOT NULL DEFAULT now()
		);
		CREATE TABLE user_roles (
			user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			role varchar(64) NOT NULL REFERENCES roles(name) ON DELETE CASCADE,
			PRIMARY KEY (user_id, role)
		);
		CREATE TABLE password_reset_tokens (
			digest bytea PRIMARY KEY,
			user_id uuid NOT NULL,
			credentials_version bigint NOT NULL,
			created_at timestamptz NOT NULL DEFAULT now(),
			expires_at timestamptz NOT NULL
		);
		CREATE TABLE settings (
			name varchar(64) PRIMARY KEY,
			value jsonb DEFAULT '{}' NOT NULL,
			updated_at timestamptz DEFAULT now() NOT NULL
		);
		CREATE TABLE events (
			id varchar(256) PRIMARY KEY,
			type varchar(128) NOT NULL,
			published_at timestamptz DEFAULT now() NOT NULL
		);
		CREATE TABLE audit_logs (
			id bigint GENERATED BY DEFAULT AS IDENTITY PRIMARY KEY,
			at timestamptz NOT NULL DEFAULT now(),
			actor_id uuid,
			actor_name varchar(128) NOT NULL DEFAULT '',
			impersonator_id uuid,
			impersonator_name varchar(128) NOT NULL DEFAULT '',
			action varchar(128) NOT NULL,
			target varchar(256) NOT NULL DEFAULT '',
			detail jsonb NOT NULL DEFAULT '{}',
			ip text NOT NULL DEFAULT '',
			request_id text NOT NULL DEFAULT '',
			trace_id text NOT NULL DEFAULT '',
			team_id uuid,
			actor_client_id text NOT NULL DEFAULT '',
			end_user_subject text NOT NULL DEFAULT ''
		);
		CREATE TABLE jobs (
			id bigint GENERATED BY DEFAULT AS IDENTITY PRIMARY KEY,
			kind varchar(64) NOT NULL,
			payload jsonb DEFAULT '{}' NOT NULL,
			key varchar(256),
			status varchar(16) DEFAULT 'queued' NOT NULL,
			attempts integer DEFAULT 0 NOT NULL,
			max_attempts integer NOT NULL,
			priority smallint DEFAULT 0 NOT NULL,
			run_at timestamptz DEFAULT now() NOT NULL,
			lease_until timestamptz,
			worker varchar(128) DEFAULT '' NOT NULL,
			error text DEFAULT '' NOT NULL,
			result jsonb,
			created_by uuid,
			created_by_name varchar(128) DEFAULT 'system' NOT NULL,
			created_at timestamptz DEFAULT now() NOT NULL,
			started_at timestamptz,
			finished_at timestamptz,
			updated_at timestamptz DEFAULT now() NOT NULL
		);
		CREATE UNIQUE INDEX uq_jobs_key_queued ON jobs (key) WHERE (status = 'queued');
	`); err != nil {
		t.Fatalf("setup auth test schema: %v", err)
	}

	st := settings.NewStore(pool, "")
	for _, sec := range []settings.Entry{Section, platform.Section, guard.Section, jobs.Section} {
		if err := st.Register(sec); err != nil {
			t.Fatal(err)
		}
	}
	signer := security.NewSigner("new-key-32-bytes-secret-material!", "old-key-32-bytes-secret-material!")
	runner := jobs.New(pool, st, nil, "test")
	ev := events.New(runner)
	if err := ev.Declare("auth", []string{"user.password_reset"}, []string{resetKind}); err != nil {
		t.Fatal(err)
	}
	g, err := guard.New(b, st)
	if err != nil {
		t.Fatal(err)
	}
	deps := &module.Deps{
		Pool:      pool,
		Bus:       b,
		Settings:  st,
		Events:    ev,
		Audit:     audit.New(ev),
		Jobs:      runner,
		Guard:     g,
		Signer:    signer,
		Passwords: security.NewPasswords(security.Argon2{Time: 1, MemoryKiB: 8 * 1024, Threads: 1}),
	}
	return &authTestEnv{pool: pool, dbPool: deps, bus: b}
}

func TestPasswordResetTokenTransactionalConsumeRollbackAndConcurrency(t *testing.T) {
	if testing.Short() {
		t.Skip("extended test")
	}
	env := openAuthEnv(t, "auth_tx_reset")
	ctx := t.Context()
	deps := env.dbPool
	users := user.New(deps)
	a := New(deps, users)

	var userID uuid.UUID
	if err := deps.Pool.QueryRow(ctx, `INSERT INTO users (username, email, source, status, credentials_version) VALUES ('alice', 'alice@example.org', 'local', 'active', 0) RETURNING id`).Scan(&userID); err != nil {
		t.Fatal(err)
	}

	// 1. Rollback after reset preserves the token so a retry succeeds.
	token1 := security.Token(32)
	if err := authstore.New(deps.Pool).CreatePasswordResetToken(ctx, authstore.CreatePasswordResetTokenParams{
		Digest:             security.Digest(token1),
		UserID:             userID,
		CredentialsVersion: 0,
		ExpiresAt:          time.Now().UTC().Add(time.Hour),
	}); err != nil {
		t.Fatal(err)
	}

	tx := db.Begin(deps.Pool)
	if err := a.reset(ctx, tx, PasswordReset{Token: token1, Password: "first-attempt-password"}); err != nil {
		tx.Rollback(ctx)
		t.Fatalf("reset before rollback: %v", err)
	}
	// Simulate commit failure / rollback.
	tx.Rollback(ctx)

	// Token MUST still be intact and usable on retry.
	if err := db.In(ctx, deps.Pool, func(tx *db.Tx) error {
		return a.reset(ctx, tx, PasswordReset{Token: token1, Password: "second-attempt-password"})
	}); err != nil {
		t.Fatalf("retry reset after rollback failed: %v", err)
	}

	// Token is now permanently consumed.
	if err := db.In(ctx, deps.Pool, func(tx *db.Tx) error {
		return a.reset(ctx, tx, PasswordReset{Token: token1, Password: "third-attempt-password"})
	}); err == nil {
		t.Fatal("expected consumed reset token to be rejected")
	}

	// 2. Concurrent resets racing on the same token: exactly one succeeds.
	var curVer int64
	if err := deps.Pool.QueryRow(ctx, `SELECT credentials_version FROM users WHERE id = $1`, userID).Scan(&curVer); err != nil {
		t.Fatal(err)
	}
	token2 := security.Token(32)
	if err := authstore.New(deps.Pool).CreatePasswordResetToken(ctx, authstore.CreatePasswordResetTokenParams{
		Digest:             security.Digest(token2),
		UserID:             userID,
		CredentialsVersion: curVer,
		ExpiresAt:          time.Now().UTC().Add(time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	var wins, failures atomic.Int32
	var wg sync.WaitGroup
	for i := range 4 {
		wg.Go(func() {
			err := db.In(ctx, deps.Pool, func(tx *db.Tx) error {
				return a.reset(ctx, tx, PasswordReset{Token: token2, Password: "concurrent-pass-" + string(rune('a'+i))})
			})
			if err == nil {
				wins.Add(1)
			} else {
				failures.Add(1)
			}
		})
	}
	wg.Wait()
	if wins.Load() != 1 || failures.Load() != 3 {
		t.Fatalf("concurrent reset outcomes: wins=%d failures=%d, want 1 and 3", wins.Load(), failures.Load())
	}

	// 3. Rolling-upgrade Valkey fallback does NOT burn token before commit.
	if err := deps.Pool.QueryRow(ctx, `SELECT credentials_version FROM users WHERE id = $1`, userID).Scan(&curVer); err != nil {
		t.Fatal(err)
	}
	legacyTok := security.Token(32)
	raw, _ := json.Marshal(resetting{User: userID, Version: curVer})
	if err := deps.Bus.Client.Do(ctx, deps.Bus.Client.B().Set().Key(a.resetKey(legacyTok)).Value(string(raw)).Ex(time.Minute).Build()).Error(); err != nil {
		t.Fatal(err)
	}
	txLegacy := db.Begin(deps.Pool)
	if err := a.reset(ctx, txLegacy, PasswordReset{Token: legacyTok, Password: "legacy-rollback-pass"}); err != nil {
		txLegacy.Rollback(ctx)
		t.Fatalf("legacy reset before rollback: %v", err)
	}
	txLegacy.Rollback(ctx)
	if err := db.In(ctx, deps.Pool, func(tx *db.Tx) error {
		return a.reset(ctx, tx, PasswordReset{Token: legacyTok, Password: "legacy-committed-pass"})
	}); err != nil {
		t.Fatalf("legacy retry after rollback failed: %v", err)
	}
	exists, _ := deps.Bus.Client.Do(ctx, deps.Bus.Client.B().Exists().Key(a.resetKey(legacyTok)).Build()).AsInt64()
	if exists != 0 {
		t.Fatal("legacy Valkey reset token was not deleted after commit")
	}

	// 4. Expired tokens are rejected and pruned.
	expiredTok := security.Token(32)
	if err := authstore.New(deps.Pool).CreatePasswordResetToken(ctx, authstore.CreatePasswordResetTokenParams{
		Digest:             security.Digest(expiredTok),
		UserID:             userID,
		CredentialsVersion: curVer + 1,
		ExpiresAt:          time.Now().UTC().Add(-time.Minute),
	}); err != nil {
		t.Fatal(err)
	}
	pruned, err := authstore.New(deps.Pool).PrunePasswordResetTokens(ctx)
	if err != nil || pruned != 1 {
		t.Fatalf("PrunePasswordResetTokens = (%d, %v), want (1, nil)", pruned, err)
	}
}

func TestAuthResealTOTPCASPreventsRevokedResurrectionAndOverwrites(t *testing.T) {
	if testing.Short() {
		t.Skip("extended test")
	}
	env := openAuthEnv(t, "auth_reseal_cas")
	ctx := t.Context()
	deps := env.dbPool
	oldSigner := security.NewSigner("old-key-32-bytes-secret-material!")
	newSigner := deps.Signer // current=new-key, previous=old-key
	a := New(deps, user.New(deps))

	oldSecretA := oldSigner.Seal([]byte("TOTP-USER-A-OLD"))
	oldSecretB := oldSigner.Seal([]byte("TOTP-USER-B-OLD"))
	oldSecretC := oldSigner.Seal([]byte("TOTP-USER-C-OLD"))
	oldSecretD := oldSigner.Seal([]byte("TOTP-USER-D-OLD"))
	freshSecretC := newSigner.Seal([]byte("TOTP-USER-C-NEW-FRESH"))
	staleReplacementD := oldSigner.Seal([]byte("TOTP-USER-D-NEW-STALE"))

	var idA, idB, idC, idD uuid.UUID
	for _, row := range []struct {
		id     *uuid.UUID
		name   string
		secret []byte
	}{
		{&idA, "alice", oldSecretA},
		{&idB, "bob", oldSecretB},
		{&idC, "carol", oldSecretC},
		{&idD, "dave", oldSecretD},
	} {
		if err := deps.Pool.QueryRow(ctx, `INSERT INTO users (username, totp_secret) VALUES ($1, $2) RETURNING id`, row.name, row.secret).Scan(row.id); err != nil {
			t.Fatal(err)
		}
	}

	// Simulate concurrent writes landing right after ListUsersWithTOTP snapshot:
	// - bob revokes TOTP (NULL) while reseal holds oldSecretB -> must NOT resurrect!
	// - carol rotates to freshSecretC -> must NOT overwrite with oldSecretC!
	// - dave rotates on an un-upgraded replica to staleReplacementD -> CAS 0 rows, reload & reseal NEW secret!
	// Verify CAS query directly first, then run full a.reseal.
	if _, err := deps.Pool.Exec(ctx, `UPDATE users SET totp_secret = NULL WHERE id = $1`, idB); err != nil {
		t.Fatal(err)
	}
	if _, err := deps.Pool.Exec(ctx, `UPDATE users SET totp_secret = $2 WHERE id = $1`, idC, freshSecretC); err != nil {
		t.Fatal(err)
	}
	if _, err := deps.Pool.Exec(ctx, `UPDATE users SET totp_secret = $2 WHERE id = $1`, idD, staleReplacementD); err != nil {
		t.Fatal(err)
	}

	// Direct CAS race: attempting ResealTOTP with stale oldSecretB/C/D must update 0 rows!
	for name, tc := range map[string]struct {
		id  uuid.UUID
		old []byte
	}{
		"revoked bob":   {idB, oldSecretB},
		"rotated carol": {idC, oldSecretC},
		"rotated dave":  {idD, oldSecretD},
	} {
		n, err := userstore.New(deps.Pool).ResealTOTP(ctx, userstore.ResealTOTPParams{
			ID:        tc.id,
			OldSealed: tc.old,
			NewSealed: newSigner.Seal([]byte("STALE-OVERWRITE")),
		})
		if err != nil || n != 0 {
			t.Fatalf("CAS %s updated %d rows (err=%v), want 0", name, n, err)
		}
	}

	// Now hold a row lock on bob/carol/dave in another tx, start reseal after ListUsersWithTOTP,
	// commit concurrent changes, and verify reseal handles every race cleanly!
	txLock := db.Begin(deps.Pool)
	if _, err := txLock.Exec(ctx, `UPDATE users SET totp_secret = $2 WHERE id = $1`, idA, oldSecretA); err != nil {
		txLock.Rollback(ctx)
		t.Fatal(err)
	}
	// Reset bob, carol, dave to old secrets first so reseal's ListUsersWithTOTP sees all 4 old secrets,
	// then update bob/carol/dave inside txLock so reseal's CAS blocks on txLock and sees 0 rows on commit!
	txLock.Rollback(ctx)

	for _, u := range []struct {
		id  uuid.UUID
		sec []byte
	}{{idB, oldSecretB}, {idC, oldSecretC}, {idD, oldSecretD}} {
		if _, err := deps.Pool.Exec(ctx, `UPDATE users SET totp_secret = $2 WHERE id = $1`, u.id, u.sec); err != nil {
			t.Fatal(err)
		}
	}

	// Lock row idA (first in ORDER BY id? Sort UUIDs to guarantee lock on the FIRST row reseal updates).
	// Instead, lock ALL three (idB, idC, idD) with uncommitted concurrent changes BEFORE reseal starts:
	// In READ COMMITTED, reseal's ListUsersWithTOTP sees committed oldSecretB/C/D, then its CAS UPDATE
	// blocks on txRace until txRace commits, then re-evaluates WHERE totp_secret IS NOT DISTINCT FROM old -> 0 rows!
	txRace := db.Begin(deps.Pool)
	if _, err := txRace.Exec(ctx, `UPDATE users SET totp_secret = NULL WHERE id = $1`, idB); err != nil {
		txRace.Rollback(ctx)
		t.Fatal(err)
	}
	if _, err := txRace.Exec(ctx, `UPDATE users SET totp_secret = $2 WHERE id = $1`, idC, freshSecretC); err != nil {
		txRace.Rollback(ctx)
		t.Fatal(err)
	}
	if _, err := txRace.Exec(ctx, `UPDATE users SET totp_secret = $2 WHERE id = $1`, idD, staleReplacementD); err != nil {
		txRace.Rollback(ctx)
		t.Fatal(err)
	}

	done := make(chan struct{})
	var resealed int
	var resealErr error
	go func() {
		defer close(done)
		resealErr = db.In(ctx, deps.Pool, func(tx *db.Tx) error {
			var err error
			resealed, err = a.reseal(ctx, tx)
			return err
		})
	}()
	// Give reseal time to snapshot old rows and hit the row lock on txRace, then commit txRace.
	time.Sleep(80 * time.Millisecond)
	if err := txRace.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	<-done
	if resealErr != nil {
		t.Fatalf("reseal failed: %v", resealErr)
	}
	// Only alice (idA) and dave (idD, reloaded stale replacement) should have been resealed.
	if resealed != 2 {
		t.Fatalf("resealed count = %d, want 2 (alice + reloaded stale dave)", resealed)
	}

	gotA, err := userstore.New(deps.Pool).GetUserTOTP(ctx, idA)
	if err != nil || newSigner.Stale(gotA) {
		t.Fatalf("alice TOTP not resealed: stale=%v err=%v", newSigner.Stale(gotA), err)
	}
	if plain, err := newSigner.Open(gotA); err != nil || string(plain) != "TOTP-USER-A-OLD" {
		t.Fatalf("alice TOTP plaintext = (%q, %v)", string(plain), err)
	}

	gotB, err := userstore.New(deps.Pool).GetUserTOTP(ctx, idB)
	if err != nil || len(gotB) != 0 {
		t.Fatalf("bob revoked TOTP was resurrected: len=%d err=%v", len(gotB), err)
	}

	gotC, err := userstore.New(deps.Pool).GetUserTOTP(ctx, idC)
	if err != nil || newSigner.Stale(gotC) {
		t.Fatalf("carol TOTP stale=%v err=%v", newSigner.Stale(gotC), err)
	}
	if plain, err := newSigner.Open(gotC); err != nil || string(plain) != "TOTP-USER-C-NEW-FRESH" {
		t.Fatalf("carol rotated TOTP was overwritten: got %q (%v)", string(plain), err)
	}

	gotD, err := userstore.New(deps.Pool).GetUserTOTP(ctx, idD)
	if err != nil || newSigner.Stale(gotD) {
		t.Fatalf("dave reloaded stale TOTP not resealed: stale=%v err=%v", newSigner.Stale(gotD), err)
	}
	if plain, err := newSigner.Open(gotD); err != nil || string(plain) != "TOTP-USER-D-NEW-STALE" {
		t.Fatalf("dave TOTP plaintext = (%q, %v), want TOTP-USER-D-NEW-STALE", string(plain), err)
	}
}

func TestMayImpersonateVerifiesParentSessionVersionAndPermissions(t *testing.T) {
	if testing.Short() {
		t.Skip("extended test")
	}
	env := openAuthEnv(t, "auth_imp_check")
	ctx := t.Context()
	deps := env.dbPool
	users := user.New(deps)
	a := New(deps, users)

	var adminID, aliceID uuid.UUID
	for _, stmt := range []struct {
		sql  string
		args []any
		dest *uuid.UUID
	}{
		{`INSERT INTO roles (name, builtin, permissions) VALUES ('user', true, '{}'), ('imp', false, ARRAY['user:impersonate', 'user:read'])`, nil, nil},
		{`INSERT INTO users (username, status, credentials_version) VALUES ('impadmin', 'active', 2) RETURNING id`, nil, &adminID},
		{`INSERT INTO users (username, status, credentials_version) VALUES ('alice', 'active', 1) RETURNING id`, nil, &aliceID},
	} {
		if stmt.dest != nil {
			if err := deps.Pool.QueryRow(ctx, stmt.sql, stmt.args...).Scan(stmt.dest); err != nil {
				t.Fatal(err)
			}
		} else if _, err := deps.Pool.Exec(ctx, stmt.sql, stmt.args...); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := deps.Pool.Exec(ctx, `INSERT INTO user_roles (user_id, role) VALUES ($1, 'imp'), ($2, 'user')`, adminID, aliceID); err != nil {
		t.Fatal(err)
	}

	_, parentSID, err := users.Sessions().Issue(ctx, adminID, 2, "", "password", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	ver := int64(2)
	by := &security.Actor{
		Subject:            adminID.String(),
		Username:           "impadmin",
		Until:              time.Now().Add(time.Hour).Unix(),
		Session:            parentSID,
		CredentialsVersion: &ver,
	}

	// Valid impersonator passes.
	if err := db.In(ctx, deps.Pool, func(tx *db.Tx) error {
		return a.mayImpersonate(ctx, tx, by, aliceID)
	}); err != nil {
		t.Fatalf("valid mayImpersonate failed: %v", err)
	}

	// Impersonator password bump (credentials_version 2 -> 3) fails even while parent session is kept.
	if _, err := deps.Pool.Exec(ctx, `UPDATE users SET credentials_version = 3 WHERE id = $1`, adminID); err != nil {
		t.Fatal(err)
	}
	if err := users.Sessions().Keep(ctx, adminID, parentSID, 3); err != nil {
		t.Fatal(err)
	}
	if err := db.In(ctx, deps.Pool, func(tx *db.Tx) error {
		return a.mayImpersonate(ctx, tx, by, aliceID)
	}); err == nil {
		t.Fatal("expected mayImpersonate to fail after impersonator credentials_version bump")
	}

	// Restore version to 2 and bump parent session back, then revoke parent session -> fails!
	if _, err := deps.Pool.Exec(ctx, `UPDATE users SET credentials_version = 2 WHERE id = $1`, adminID); err != nil {
		t.Fatal(err)
	}
	_, parentSID2, err := users.Sessions().Issue(ctx, adminID, 2, "", "password", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	by.Session = parentSID2
	if err := db.In(ctx, deps.Pool, func(tx *db.Tx) error {
		return a.mayImpersonate(ctx, tx, by, aliceID)
	}); err != nil {
		t.Fatalf("restored mayImpersonate failed: %v", err)
	}
	if _, err := users.Sessions().Revoke(ctx, adminID, parentSID2); err != nil {
		t.Fatal(err)
	}
	if err := db.In(ctx, deps.Pool, func(tx *db.Tx) error {
		return a.mayImpersonate(ctx, tx, by, aliceID)
	}); err == nil {
		t.Fatal("expected mayImpersonate to fail after impersonator parent session was revoked")
	}
}
