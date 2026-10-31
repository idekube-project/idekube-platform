package mockidp_test

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/idekube-project/idekube-platform/internal/testsupport/mockhttp"
	"github.com/idekube-project/idekube-platform/internal/testsupport/mockidp"
)

const (
	clientID    = "platform"
	secret      = "client-secret"
	redirectURI = "https://console.example.test/auth/callback"
	allScopes   = "openid email profile groups"
)

type rp struct {
	t   *testing.T
	idp *mockidp.Provider
}

func newRP(t *testing.T, config mockidp.Config) *rp {
	t.Helper()
	idp := mockidp.New(t, config)
	idp.RegisterClient(mockidp.Client{ID: clientID, Secret: secret, RedirectURIs: []string{redirectURI}})
	return &rp{t: t, idp: idp}
}

func (c *rp) get(target string, out any) int {
	c.t.Helper()
	resp, err := c.idp.HTTPClient().Get(target)
	if err != nil {
		c.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if out != nil {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			c.t.Fatalf("GET %s: decode: %v", target, err)
		}
	}
	return resp.StatusCode
}

func (c *rp) discovery() map[string]any {
	c.t.Helper()
	var doc map[string]any
	if status := c.get(c.idp.DiscoveryURL(), &doc); status != http.StatusOK {
		c.t.Fatalf("discovery: HTTP %d", status)
	}
	return doc
}

// authorize returns the query of the redirect back to the client.
func (c *rp) authorize(params url.Values) url.Values {
	c.t.Helper()
	client := c.idp.HTTPClient()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Get(c.discovery()["authorization_endpoint"].(string) + "?" + params.Encode())
	if err != nil {
		c.t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		c.t.Fatalf("authorize: HTTP %d, want 302", resp.StatusCode)
	}
	location, err := url.Parse(resp.Header.Get("Location"))
	if err != nil || !strings.HasPrefix(location.String(), redirectURI) {
		c.t.Fatalf("authorize redirected to %q, want %s", resp.Header.Get("Location"), redirectURI)
	}
	return location.Query()
}

func (c *rp) code(scope, verifier string) string {
	c.t.Helper()
	query := c.authorize(authParams(scope, mockhttp.PKCEChallenge(verifier)))
	if query.Get("code") == "" || query.Get("state") != "state-1" {
		c.t.Fatalf("authorization response %v lacks the code or the state", query)
	}
	return query.Get("code")
}

func (c *rp) exchange(form url.Values, basic bool) (int, map[string]any) {
	c.t.Helper()
	form.Set("grant_type", "authorization_code")
	form.Set("redirect_uri", redirectURI)
	req, err := http.NewRequest(http.MethodPost, c.discovery()["token_endpoint"].(string), strings.NewReader(form.Encode()))
	if err != nil {
		c.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if basic {
		req.SetBasicAuth(clientID, secret)
	}
	resp, err := c.idp.HTTPClient().Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var body map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&body)
	return resp.StatusCode, body
}

func (c *rp) jwks() []map[string]string {
	c.t.Helper()
	var set struct {
		Keys []map[string]string `json:"keys"`
	}
	if status := c.get(c.discovery()["jwks_uri"].(string), &set); status != http.StatusOK {
		c.t.Fatalf("jwks: HTTP %d", status)
	}
	return set.Keys
}

func authParams(scope, challenge string) url.Values {
	return url.Values{
		"response_type": {"code"}, "client_id": {clientID}, "redirect_uri": {redirectURI}, "scope": {scope},
		"state": {"state-1"}, "nonce": {"nonce-1"}, "code_challenge": {challenge}, "code_challenge_method": {"S256"},
	}
}

// verify checks a compact JWS against a JWKS with the standard library and returns its header and claims.
func verify(t *testing.T, token string, keys []map[string]string) (map[string]any, map[string]any) {
	t.Helper()
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("token has %d parts, want 3", len(parts))
	}
	var header, claims map[string]any
	decodeSegment(t, parts[0], &header)
	decodeSegment(t, parts[1], &claims)
	signature := b64(t, parts[2])
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	i := slices.IndexFunc(keys, func(k map[string]string) bool { return k["kid"] == header["kid"] })
	if i < 0 {
		t.Fatalf("no JWK with kid %v", header["kid"])
	}
	key := keys[i]
	if key["alg"] != header["alg"] {
		t.Fatalf("JWK alg %s, token alg %v", key["alg"], header["alg"])
	}
	switch key["kty"] {
	case "RSA":
		pub := &rsa.PublicKey{N: new(big.Int).SetBytes(b64(t, key["n"])), E: int(new(big.Int).SetBytes(b64(t, key["e"])).Int64())}
		if err := rsa.VerifyPKCS1v15(pub, crypto.SHA256, digest[:], signature); err != nil {
			t.Fatalf("RS256 signature: %v", err)
		}
	case "EC":
		pub, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), slices.Concat([]byte{4}, b64(t, key["x"]), b64(t, key["y"])))
		if err != nil {
			t.Fatal(err)
		}
		if len(signature) != 64 {
			t.Fatalf("ES256 signature has %d bytes, want 64", len(signature))
		}
		r, s := new(big.Int).SetBytes(signature[:32]), new(big.Int).SetBytes(signature[32:])
		if !ecdsa.Verify(pub, digest[:], r, s) {
			t.Fatal("ES256 signature does not verify")
		}
	default:
		t.Fatalf("unexpected kty %q", key["kty"])
	}
	return header, claims
}

func decodeSegment(t *testing.T, segment string, out any) {
	t.Helper()
	if err := json.Unmarshal(b64(t, segment), out); err != nil {
		t.Fatal(err)
	}
}

func b64(t *testing.T, s string) []byte {
	t.Helper()
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		t.Fatalf("base64url %q: %v", s, err)
	}
	return b
}

func TestDiscoveryDocument(t *testing.T) {
	c := newRP(t, mockidp.Config{})
	doc := c.discovery()
	if doc["issuer"] != c.idp.Issuer() {
		t.Errorf("issuer = %v, want %s", doc["issuer"], c.idp.Issuer())
	}
	for _, field := range []string{"authorization_endpoint", "token_endpoint", "userinfo_endpoint", "jwks_uri", "end_session_endpoint"} {
		if endpoint, _ := doc[field].(string); !strings.HasPrefix(endpoint, c.idp.Issuer()+"/") {
			t.Errorf("%s = %v, want a URL under the issuer", field, doc[field])
		}
	}
	contains := func(field, want string) {
		values, _ := doc[field].([]any)
		if !slices.Contains(values, any(want)) {
			t.Errorf("%s = %v, want it to contain %s", field, doc[field], want)
		}
	}
	contains("response_types_supported", "code")
	contains("subject_types_supported", "public")
	contains("id_token_signing_alg_values_supported", "RS256")
	contains("code_challenge_methods_supported", "S256")
	contains("scopes_supported", "openid")
	if keys := c.jwks(); len(keys) != 1 || keys[0]["kid"] != c.idp.SigningKeyID() || keys[0]["use"] != "sig" {
		t.Errorf("jwks = %v, want the signing key", keys)
	}

	public := mockidp.New(t, mockidp.Config{ServerConfig: mockhttp.ServerConfig{PublicURL: "https://idp.example.test/"}})
	if public.Issuer() != "https://idp.example.test" {
		t.Errorf("issuer with a public URL = %s", public.Issuer())
	}
}

func TestAuthorizationCodeFlow(t *testing.T) {
	for _, algorithm := range []mockidp.Algorithm{mockidp.RS256, mockidp.ES256} {
		t.Run(string(algorithm), func(t *testing.T) {
			c := newRP(t, mockidp.Config{Algorithm: algorithm})
			unverified := false
			c.idp.SetUser(mockidp.User{
				Subject: "alice-sub", Email: "alice@example.test", EmailVerified: &unverified, Name: "Alice",
				PreferredUsername: "alice", Groups: []string{"dev", "ops"}, Claims: map[string]any{"tenant": "t1", "sub": "spoofed"},
			})
			verifier := mockhttp.NewPKCEVerifier()
			status, body := c.exchange(url.Values{"code": {c.code(allScopes, verifier)}, "code_verifier": {verifier}}, true)
			if status != http.StatusOK || body["token_type"] != "Bearer" || body["access_token"] == "" {
				t.Fatalf("token response HTTP %d %v", status, body)
			}
			if expiresIn, _ := body["expires_in"].(float64); expiresIn <= 0 {
				t.Errorf("expires_in = %v, want positive", body["expires_in"])
			}
			header, claims := verify(t, body["id_token"].(string), c.jwks())
			if header["alg"] != string(algorithm) || header["kid"] != c.idp.SigningKeyID() {
				t.Errorf("header = %v", header)
			}
			want := map[string]any{
				"iss": c.idp.Issuer(), "aud": clientID, "sub": "alice-sub", "nonce": "nonce-1", "email": "alice@example.test",
				"email_verified": false, "name": "Alice", "preferred_username": "alice", "tenant": "t1",
			}
			for name, value := range want {
				if claims[name] != value {
					t.Errorf("claim %s = %v, want %v", name, claims[name], value)
				}
			}
			if groups, _ := claims["groups"].([]any); !slices.Equal(groups, []any{"dev", "ops"}) {
				t.Errorf("groups = %v", claims["groups"])
			}
			if exp, iat := claims["exp"].(float64), claims["iat"].(float64); exp <= iat {
				t.Errorf("exp %v is not after iat %v", exp, iat)
			}

			var info map[string]any
			req, _ := http.NewRequest(http.MethodGet, c.discovery()["userinfo_endpoint"].(string), nil)
			req.Header.Set("Authorization", "Bearer "+body["access_token"].(string))
			resp, err := c.idp.HTTPClient().Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = resp.Body.Close() }()
			if err := json.NewDecoder(resp.Body).Decode(&info); err != nil || resp.StatusCode != http.StatusOK {
				t.Fatalf("userinfo: HTTP %d %v", resp.StatusCode, err)
			}
			if info["sub"] != "alice-sub" || info["email"] != "alice@example.test" || info["email_verified"] != false {
				t.Errorf("userinfo = %v", info)
			}
		})
	}
}

func TestPKCE(t *testing.T) {
	c := newRP(t, mockidp.Config{})
	verifier := mockhttp.NewPKCEVerifier()
	for _, tc := range []struct {
		name     string
		verifier string
		want     int
	}{
		{"wrong verifier", mockhttp.NewPKCEVerifier(), http.StatusBadRequest},
		{"no verifier", "", http.StatusBadRequest},
		{"too short", verifier[:42], http.StatusBadRequest},
		{"matching verifier", verifier, http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, body := c.exchange(url.Values{"code": {c.code(allScopes, verifier)}, "code_verifier": {tc.verifier}}, true)
			if status != tc.want || (tc.want != http.StatusOK && body["error"] != "invalid_grant") {
				t.Errorf("HTTP %d %v, want %d", status, body, tc.want)
			}
		})
	}
	t.Run("code is single use", func(t *testing.T) {
		code := c.code(allScopes, verifier)
		form := url.Values{"code": {code}, "code_verifier": {verifier}}
		if status, _ := c.exchange(form, true); status != http.StatusOK {
			t.Fatalf("first exchange: HTTP %d", status)
		}
		if status, body := c.exchange(form, true); status != http.StatusBadRequest || body["error"] != "invalid_grant" {
			t.Errorf("second exchange: HTTP %d %v, want invalid_grant", status, body)
		}
	})
	t.Run("challenge required", func(t *testing.T) {
		params := authParams(allScopes, "")
		params.Del("code_challenge")
		if query := c.authorize(params); query.Get("error") != "invalid_request" || query.Get("code") != "" {
			t.Errorf("authorization response %v, want invalid_request", query)
		}
		lax := newRP(t, mockidp.Config{AllowNoPKCE: true})
		if query := lax.authorize(params); query.Get("code") == "" {
			t.Errorf("AllowNoPKCE: authorization response %v, want a code", query)
		}
	})
}

func TestClaimsFollowScopesAndPresence(t *testing.T) {
	c := newRP(t, mockidp.Config{})
	c.idp.SetUser(mockidp.User{Subject: "bob", Email: "bob@example.test", Name: "Bob"})
	for _, tc := range []struct {
		scope  string
		absent []string
	}{
		{allScopes, []string{"email_verified", "groups"}},
		{"openid", []string{"email", "email_verified", "name", "groups"}},
	} {
		verifier := mockhttp.NewPKCEVerifier()
		_, body := c.exchange(url.Values{"code": {c.code(tc.scope, verifier)}, "code_verifier": {verifier}}, true)
		_, claims := verify(t, body["id_token"].(string), c.jwks())
		for _, name := range tc.absent {
			if value, present := claims[name]; present {
				t.Errorf("scope %q: claim %s = %v, want it absent", tc.scope, name, value)
			}
		}
	}
}

func TestClientAuthentication(t *testing.T) {
	c := newRP(t, mockidp.Config{})
	c.idp.RegisterClient(mockidp.Client{ID: "cli", RedirectURIs: []string{redirectURI}})
	verifier := mockhttp.NewPKCEVerifier()

	form := url.Values{"code": {c.code(allScopes, verifier)}, "code_verifier": {verifier}, "client_id": {clientID}, "client_secret": {"wrong"}}
	if status, body := c.exchange(form, false); status != http.StatusUnauthorized || body["error"] != "invalid_client" {
		t.Errorf("wrong secret: HTTP %d %v, want invalid_client", status, body)
	}
	form = url.Values{"code": {c.code(allScopes, verifier)}, "code_verifier": {verifier}, "client_id": {clientID}, "client_secret": {secret}}
	if status, _ := c.exchange(form, false); status != http.StatusOK {
		t.Errorf("client_secret_post: HTTP %d", status)
	}
	params := authParams(allScopes, mockhttp.PKCEChallenge(verifier))
	params.Set("client_id", "cli")
	form = url.Values{"code": {c.authorize(params).Get("code")}, "code_verifier": {verifier}, "client_id": {"cli"}}
	if status, _ := c.exchange(form, false); status != http.StatusOK {
		t.Errorf("public client with PKCE: HTTP %d", status)
	}
}

func TestExpiry(t *testing.T) {
	var mu sync.Mutex
	now := time.Now()
	clock := func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	advance := func(d time.Duration) { mu.Lock(); defer mu.Unlock(); now = now.Add(d) }
	c := newRP(t, mockidp.Config{Clock: clock, CodeTTL: time.Minute, TokenTTL: time.Hour})
	verifier := mockhttp.NewPKCEVerifier()

	code := c.code(allScopes, verifier)
	advance(time.Minute)
	if status, body := c.exchange(url.Values{"code": {code}, "code_verifier": {verifier}}, true); body["error"] != "invalid_grant" {
		t.Errorf("expired code: HTTP %d %v, want invalid_grant", status, body)
	}
	_, body := c.exchange(url.Values{"code": {c.code(allScopes, verifier)}, "code_verifier": {verifier}}, true)
	advance(time.Hour)
	req, _ := http.NewRequest(http.MethodGet, c.discovery()["userinfo_endpoint"].(string), nil)
	req.Header.Set("Authorization", "Bearer "+body["access_token"].(string))
	resp, err := c.idp.HTTPClient().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized || !strings.Contains(resp.Header.Get("WWW-Authenticate"), "invalid_token") {
		t.Errorf("expired access token: HTTP %d %q", resp.StatusCode, resp.Header.Get("WWW-Authenticate"))
	}
}

func TestKeyRotation(t *testing.T) {
	c := newRP(t, mockidp.Config{})
	old := c.idp.SigningKeyID()
	current, err := c.idp.RotateKey()
	if err != nil {
		t.Fatal(err)
	}
	if current == old || c.idp.SigningKeyID() != current {
		t.Fatalf("signing key %s after rotating away from %s, want %s", c.idp.SigningKeyID(), old, current)
	}
	kids := func() []string {
		var ids []string
		for _, key := range c.jwks() {
			ids = append(ids, key["kid"])
		}
		slices.Sort(ids)
		return ids
	}
	want := []string{old, current}
	slices.Sort(want)
	if got := kids(); !slices.Equal(got, want) {
		t.Errorf("JWKS during rotation = %v, want %v", got, want)
	}
	verifier := mockhttp.NewPKCEVerifier()
	_, body := c.exchange(url.Values{"code": {c.code(allScopes, verifier)}, "code_verifier": {verifier}}, true)
	if header, _ := verify(t, body["id_token"].(string), c.jwks()); header["kid"] != current {
		t.Errorf("token kid = %v, want %s", header["kid"], current)
	}
	if err := c.idp.RetireKey(old); err != nil {
		t.Fatal(err)
	}
	if got := kids(); !slices.Equal(got, []string{current}) {
		t.Errorf("JWKS after retiring = %v, want [%s]", got, current)
	}
	if err := c.idp.RetireKey(current); err == nil {
		t.Error("retiring the signing key succeeded")
	}
	signed, err := c.idp.Sign(map[string]any{"iss": "elsewhere", "exp": 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, claims := verify(t, signed, c.jwks()); claims["iss"] != "elsewhere" {
		t.Errorf("Sign claims = %v", claims)
	}
}

func TestConsentAndClientErrors(t *testing.T) {
	c := newRP(t, mockidp.Config{})
	c.idp.SetConsent(func(req mockidp.AuthorizationRequest) mockidp.Consent {
		return mockidp.Consent{Error: "access_denied", ErrorDescription: "denied by " + req.Query.Get("login_hint")}
	})
	params := authParams(allScopes, mockhttp.PKCEChallenge(mockhttp.NewPKCEVerifier()))
	params.Set("login_hint", "carol")
	query := c.authorize(params)
	if query.Get("error") != "access_denied" || query.Get("error_description") != "denied by carol" || query.Get("state") != "state-1" {
		t.Errorf("denied authorization response = %v", query)
	}

	params.Set("redirect_uri", "https://attacker.example.test/cb")
	client := c.idp.HTTPClient()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Get(c.discovery()["authorization_endpoint"].(string) + "?" + params.Encode())
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest || resp.Header.Get("Location") != "" {
		t.Errorf("unregistered redirect_uri: HTTP %d Location %q, want 400 without a redirect", resp.StatusCode, resp.Header.Get("Location"))
	}
}

func TestFaultInjection(t *testing.T) {
	c := newRP(t, mockidp.Config{})
	verifier := mockhttp.NewPKCEVerifier()
	form := url.Values{"code": {c.code(allScopes, verifier)}, "code_verifier": {verifier}}
	c.idp.InjectFault(mockidp.EndpointToken, mockhttp.Fault{Status: http.StatusServiceUnavailable, Body: "maintenance", Times: 1})
	if status, _ := c.exchange(form, true); status != http.StatusServiceUnavailable {
		t.Errorf("first exchange: HTTP %d, want 503", status)
	}
	if status, _ := c.exchange(form, true); status != http.StatusOK {
		t.Errorf("exchange after the fault: HTTP %d, want 200", status)
	}
	if n := c.idp.Requests(mockidp.EndpointToken); n != 2 {
		t.Errorf("token endpoint requests = %d, want 2", n)
	}

	c.idp.InjectFault(mockidp.EndpointDiscovery, mockhttp.Fault{Delay: time.Hour})
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, c.idp.DiscoveryURL(), nil)
	if resp, err := c.idp.HTTPClient().Do(req); !errors.Is(err, context.DeadlineExceeded) {
		if err == nil {
			_ = resp.Body.Close()
		}
		t.Errorf("slow discovery: err = %v, want the client's deadline", err)
	}
	c.idp.ClearFaults()
	c.discovery()
}
