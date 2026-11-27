package auth

import (
	"cmp"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/bus"
	"github.com/idekube-project/idekube-platform/backend/core/events"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/security"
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
