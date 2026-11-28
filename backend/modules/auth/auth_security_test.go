package auth

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/bus"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/events"
	"github.com/idekube-project/idekube-platform/backend/core/guard"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/notice"
	"github.com/idekube-project/idekube-platform/backend/core/platform"
	"github.com/idekube-project/idekube-platform/backend/core/security"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
	"github.com/idekube-project/idekube-platform/backend/modules/job"
)

func TestSettingsValidateProviders(t *testing.T) {
	t.Parallel()
	valid := Settings{
		Providers: []Provider{
			{Name: "oidc", ClientID: "id", ClientSecret: "sec", Issuer: "https://idp.example.org"},
			{
				Name: "oauth", ClientID: "id2", ClientSecret: "sec2",
				AuthorizationURL: "https://idp.example.org/auth",
				TokenURL:         "https://idp.example.org/token",
				UserinfoURL:      "https://idp.example.org/userinfo",
			},
		},
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid settings rejected: %v", err)
	}

	cases := []struct {
		name string
		s    Settings
	}{
		{"duplicate name", Settings{Providers: []Provider{
			{Name: "dup", Issuer: "https://a.example.org"},
			{Name: "dup", Issuer: "https://b.example.org"},
		}}},
		{"missing issuer and endpoints", Settings{Providers: []Provider{
			{Name: "empty", AuthorizationURL: "https://a.example.org/auth"},
		}}},
		{"bad scheme", Settings{Providers: []Provider{
			{Name: "bad", Issuer: "javascript:alert(1)"},
		}}},
		{"missing host", Settings{Providers: []Provider{
			{Name: "nohost", Issuer: "https:///path"},
		}}},
	}
	for _, tc := range cases {
		if err := tc.s.Validate(); err == nil {
			t.Errorf("%s: expected validation error", tc.name)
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

	// Matching issuer (even with trailing slash) succeeds.
	body = `{"issuer":"` + srv.URL + `/","authorization_endpoint":"` + srv.URL + `/a","token_endpoint":"` + srv.URL + `/t","userinfo_endpoint":"` + srv.URL + `/u"}`
	authURL, tokURL, uiURL, err := a.endpoints(t.Context(), Provider{Name: "p", Issuer: srv.URL})
	if err != nil || authURL != srv.URL+"/a" || tokURL != srv.URL+"/t" || uiURL != srv.URL+"/u" {
		t.Fatalf("endpoints = (%q, %q, %q, %v)", authURL, tokURL, uiURL, err)
	}

	// Oversized JSON (> 1 MiB) is truncated and rejected.
	body = `{"issuer":"` + srv.URL + `","pad":"` + strings.Repeat("a", oidcMaxJSONBody+1024) + `"}`
	var out map[string]any
	if err := a.getJSON(t.Context(), srv.URL, "", &out); err == nil {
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

func TestPasswordResetDualWriteAndJobRedaction(t *testing.T) {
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
	legacyToken, ok := parsedEvent.Detail["token"].(string)
	if !ok || legacyToken == "" {
		t.Fatalf("missing rolling-upgrade dual-write token in payload: %s", string(jobPayload))
	}
	told, err := a.resetNotice().Tell(ctx, pool, parsedEvent)
	if err != nil {
		t.Fatalf("resetNotice.Tell: %v", err)
	}
	plainToken, ok := strings.CutPrefix(told.Link, "/reset-password#")
	if !ok || plainToken == "" || plainToken != legacyToken {
		t.Fatalf("unsealed link %q does not match dual-write token %q", told.Link, legacyToken)
	}

	// Verify GET /v1/jobs redacts BOTH token and token_sealed.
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
	if redactedDetail["token"] != "[REDACTED]" || redactedDetail["token_sealed"] != "[REDACTED]" {
		t.Fatalf("GET /v1/jobs did not redact both keys: %+v", redactedDetail)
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

	// Verify OIDC state rejects provider mismatch even before hitting upstream.
	state := security.Token(16)
	raw, _ := json.Marshal(pending{Provider: "provider-a", Verifier: "v", Browser: "b"})
	if err := b.Client.Do(t.Context(), b.Client.B().Set().Key(b.Key("oidc", "state", state)).Value(string(raw)).Ex(time.Minute).Build()).Error(); err != nil {
		t.Fatal(err)
	}
	if _, _, err := a.authenticate(t.Context(), nil, Provider{Name: "provider-b"}, "code", state, "b"); err == nil || !strings.Contains(err.Error(), "another provider") {
		t.Fatalf("expected provider mismatch error, got %v", err)
	}
}
