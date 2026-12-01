package guard

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/valkey-io/valkey-go/valkeylimiter"

	"github.com/idekube-project/idekube-platform/backend/core/bus"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
)

func TestTheClientIsTheFirstAddressNotOfATrustedProxy(t *testing.T) {
	cfg := Section.Defaults()
	cfg.TrustedProxies = []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "127.0.0.0/8", "fc00::/7", "::1/128"}
	cfg.TrustedProxyHops = 0
	for name, c := range map[string]struct {
		peer, forwarded, source, header, headerName, headerValue, want string
	}{
		"direct":                {peer: "203.0.113.7:4000", want: "203.0.113.7"},
		"a direct client lies":  {peer: "203.0.113.7:4000", forwarded: "1.1.1.1", want: "203.0.113.7"},
		"through the ingress":   {peer: "10.0.0.5:4000", forwarded: "203.0.113.7", want: "203.0.113.7"},
		"spoofed on the left":   {peer: "10.0.0.5:4000", forwarded: "1.1.1.1, 203.0.113.7", want: "203.0.113.7"},
		"two proxies":           {peer: "10.0.0.5:4000", forwarded: "203.0.113.7, 192.168.1.2", want: "203.0.113.7"},
		"only proxies":          {peer: "10.0.0.5:4000", forwarded: "192.168.1.2", want: "192.168.1.2"},
		"cloudflare preset":     {peer: "10.0.0.5:4000", forwarded: "198.51.100.1", source: "cf_connecting_ip", headerName: "CF-Connecting-IP", headerValue: "203.0.113.7", want: "203.0.113.7"},
		"x-real-ip preset":      {peer: "10.0.0.5:4000", forwarded: "198.51.100.1", source: "x_real_ip", headerName: "X-Real-IP", headerValue: "203.0.113.8", want: "203.0.113.8"},
		"true-client-ip preset": {peer: "10.0.0.5:4000", forwarded: "198.51.100.1", source: "true_client_ip", headerName: "True-Client-IP", headerValue: "203.0.113.9", want: "203.0.113.9"},
		"custom header":         {peer: "10.0.0.5:4000", forwarded: "198.51.100.1", source: "custom", header: "Fly-Client-IP", headerName: "Fly-Client-IP", headerValue: "203.0.113.10", want: "203.0.113.10"},
		"a header not believed": {peer: "203.0.113.9:4000", source: "cf_connecting_ip", headerName: "CF-Connecting-IP", headerValue: "1.1.1.1", want: "203.0.113.9"},
		"malformed xff alone":   {peer: "10.0.0.5:4000", forwarded: "not-an-ip", want: "10.0.0.5"},
		"malformed xff middle":  {peer: "10.0.0.5:4000", forwarded: "203.0.113.7, bogus-hop, 192.168.1.2", want: "192.168.1.2"},
		"malformed header":      {peer: "10.0.0.5:4000", forwarded: "203.0.113.7", source: "cf_connecting_ip", headerName: "CF-Connecting-IP", headerValue: "evil-not-ip", want: "203.0.113.7"},
	} {
		t.Run(name, func(t *testing.T) {
			s := cfg
			if c.source != "" {
				s.ClientIPSource = c.source
			}
			s.ClientIPHeader = c.header
			r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/meta", nil)
			r.RemoteAddr = c.peer
			if c.forwarded != "" {
				r.Header.Set("X-Forwarded-For", c.forwarded)
			}
			if c.headerName != "" {
				r.Header.Set(c.headerName, c.headerValue)
			}
			if got := clientIP(r, s); got != c.want {
				t.Errorf("got %s, want %s", got, c.want)
			}
		})
	}
}

func TestDefaultTrustedProxiesRejectsPrivatePeersAndEnforcesHopCount(t *testing.T) {
	defaults := Section.Defaults()

	// By default, RFC1918 and IPv6 ULA peers are NOT trusted as proxies.
	for _, peer := range []string{"10.0.0.5:4000", "172.16.0.5:4000", "192.168.1.5:4000", "[fd00::5]:4000"} {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/meta", nil)
		r.RemoteAddr = peer
		r.Header.Set("X-Forwarded-For", "1.2.3.4")
		r.Header.Set("CF-Connecting-IP", "1.2.3.4")
		want := peer[:len(peer)-5]
		if peer[0] == '[' {
			want = "fd00::5"
		}
		if got := clientIP(r, defaults); got != want {
			t.Errorf("default trusted_proxies trusted private peer %s: got %s, want %s", peer, got, want)
		}
	}

	// Default trusts loopback for 1 hop only.
	r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/meta", nil)
	r.RemoteAddr = "127.0.0.1:4000"
	r.Header.Set("X-Forwarded-For", "1.2.3.4, 127.0.0.2")
	if got := clientIP(r, defaults); got != "127.0.0.2" {
		t.Fatalf("loopback 1-hop got %s, want 127.0.0.2", got)
	}

	// Intranet/VPN client (10.50.1.23) behind ingress (10.244.0.5) spoofing XFF:
	// with TrustedProxyHops=1, walking stops after unwrapping the ingress peer.
	intranet := defaults
	intranet.TrustedProxies = []string{"10.0.0.0/8"}
	intranet.TrustedProxyHops = 1
	r = httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/meta", nil)
	r.RemoteAddr = "10.244.0.5:4000"
	r.Header.Set("X-Forwarded-For", "1.2.3.4, 10.50.1.23")
	if got := clientIP(r, intranet); got != "10.50.1.23" {
		t.Fatalf("intranet client behind 1 proxy got %s, want 10.50.1.23 (forged XFF must not be followed)", got)
	}

	// Two-proxy hop count unwraps two trusted hops and stops before spoofed left entry.
	twoHop := intranet
	twoHop.TrustedProxies = []string{"10.0.0.0/8", "192.168.1.0/24"}
	twoHop.TrustedProxyHops = 2
	r = httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/meta", nil)
	r.RemoteAddr = "10.244.0.5:4000"
	r.Header.Set("X-Forwarded-For", "1.2.3.4, 10.50.1.23, 192.168.1.2")
	if got := clientIP(r, twoHop); got != "10.50.1.23" {
		t.Fatalf("2-hop got %s, want 10.50.1.23", got)
	}

	// If a public client arrives through 1 proxy with TrustedProxyHops=2, walking still
	// stops at the untrusted public IP rather than trusting a spoofed left hop.
	r = httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/meta", nil)
	r.RemoteAddr = "10.244.0.5:4000"
	r.Header.Set("X-Forwarded-For", "1.2.3.4, 203.0.113.7")
	if got := clientIP(r, twoHop); got != "203.0.113.7" {
		t.Fatalf("public client with 2-hop budget got %s, want 203.0.113.7", got)
	}
}

func TestSettingsCatchWhatTheSchemaCannot(t *testing.T) {
	s := Section.Defaults()
	s.TrustedProxies = []string{"10.0.0.0"}
	if s.Validate() == nil {
		t.Error("an address is not a network")
	}
	s = Section.Defaults()
	s.TrustedProxyHops = -1
	if s.Validate() == nil {
		t.Error("negative trusted_proxy_hops must be rejected")
	}
	s = Section.Defaults()
	s.TrustedProxyHops = 11
	if s.Validate() == nil {
		t.Error("trusted_proxy_hops > 10 must be rejected")
	}
	s = Section.Defaults()
	s.Captcha.Provider = "turnstile"
	s.Captcha.Mode = "failures"
	if s.Validate() == nil {
		t.Error("a challenge needs its keys")
	}
	s = Section.Defaults()
	s.ClientIPSource = "custom"
	if s.Validate() == nil {
		t.Error("custom client IP source requires a header name")
	}
	s = Section.Defaults()
	s.ClientIPSource = "custom"
	s.ClientIPHeader = "X-Forwarded-For"
	if s.Validate() == nil {
		t.Error("custom client IP header must reject X-Forwarded-For")
	}
	s = Section.Defaults()
	s.ClientIPSource = "custom"
	s.ClientIPHeader = "Bad Header"
	if s.Validate() == nil {
		t.Error("custom client IP header must reject invalid characters")
	}
	s = Section.Defaults()
	s.ClientIPSource = "custom"
	s.ClientIPHeader = "Fly-Client-IP"
	if err := s.Validate(); err != nil {
		t.Errorf("valid custom header rejected: %v", err)
	}
}

func TestLegacySecuritySettingsMigrate(t *testing.T) {
	raw := []byte(`{
		"client_ip_header": "CF-Connecting-IP",
		"turnstile": {"mode": "always", "site_key": "site-1", "secret_key": "sec-1"}
	}`)
	s := Section.Defaults()
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatalf("unmarshal legacy settings: %v", err)
	}
	if s.ClientIPSource != "cf_connecting_ip" || s.ClientIPHeader != "" {
		t.Fatalf("client IP migration got source=%q header=%q", s.ClientIPSource, s.ClientIPHeader)
	}
	if s.Captcha.Provider != "turnstile" || s.Captcha.Mode != "always" ||
		s.Captcha.Turnstile.SiteKey != "site-1" || s.Captcha.Turnstile.SecretKey != "sec-1" {
		t.Fatalf("captcha migration got %+v", s.Captcha)
	}

	rawCustom := []byte(`{"client_ip_header": "Fly-Client-IP", "turnstile": {"mode": "off"}}`)
	s2 := Section.Defaults()
	if err := json.Unmarshal(rawCustom, &s2); err != nil {
		t.Fatalf("unmarshal legacy custom header: %v", err)
	}
	if s2.ClientIPSource != "custom" || s2.ClientIPHeader != "Fly-Client-IP" {
		t.Fatalf("custom header migration got source=%q header=%q", s2.ClientIPSource, s2.ClientIPHeader)
	}
	if s2.Captcha.Provider != "off" || s2.Captcha.EffectiveMode() != "off" {
		t.Fatalf("legacy off mode got %+v", s2.Captcha)
	}
}

func TestChallengeDispatchesToRegisteredProvider(t *testing.T) {
	store := settings.NewStore(nil, "")
	sec := settings.New(Section.Name(), Section.Title(), func() Settings {
		s := Section.Defaults()
		s.Captcha = Captcha{Provider: "custom", Mode: "always"}
		return s
	})
	if err := store.Register(sec); err != nil {
		t.Fatal(err)
	}
	g, err := New(nil, store)
	if err != nil {
		t.Fatal(err)
	}
	var gotToken, gotAddr, gotAction string
	g.RegisterCaptcha("custom", CaptchaVerifierFunc(func(_ context.Context, _ Captcha, token, address, action string) error {
		gotToken, gotAddr, gotAction = token, address, action
		return nil
	}))
	if err := g.Challenge(t.Context(), "tok", "203.0.113.1", "login"); err != nil {
		t.Fatalf("Challenge failed: %v", err)
	}
	if gotToken != "tok" || gotAddr != "203.0.113.1" || gotAction != "login" {
		t.Fatalf("verifier received (%q, %q, %q)", gotToken, gotAddr, gotAction)
	}
}

func TestClientIPCachesTrustedPrefixes(t *testing.T) {
	store := settings.NewStore(nil, "")
	if err := store.Register(Section); err != nil {
		t.Fatal(err)
	}
	g, err := New(nil, store)
	if err != nil {
		t.Fatal(err)
	}

	r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/meta", nil)
	r.RemoteAddr = "127.0.0.1:4000"
	r.Header.Add("X-Forwarded-For", "198.51.100.1, 203.0.113.7")

	if got := g.ClientIP(r); got != "203.0.113.7" {
		t.Fatalf("got %s, want 203.0.113.7", got)
	}
	first := g.trusted.Load()
	if first == nil {
		t.Fatal("expected trusted cache to be populated")
	}
	if got := g.ClientIP(r); got != "203.0.113.7" {
		t.Fatalf("got %s, want 203.0.113.7", got)
	}
	if second := g.trusted.Load(); second != first {
		t.Fatal("expected trusted prefix cache pointer to be reused when TrustedProxies is unchanged")
	}

	updated := g.trustedPrefixes([]string{"192.0.2.0/24"})
	if len(updated) != 1 || updated[0].String() != "192.0.2.0/24" {
		t.Fatalf("unexpected compiled prefixes: %v", updated)
	}
	third := g.trusted.Load()
	if third == first {
		t.Fatal("expected trusted prefix cache to invalidate when TrustedProxies changes")
	}
	if got := g.trustedPrefixes([]string{"192.0.2.0/24"}); len(got) != 1 || g.trusted.Load() != third {
		t.Fatal("expected updated trusted prefix cache to be reused")
	}

	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			if i%2 == 0 {
				_ = g.trustedPrefixes(Section.Defaults().TrustedProxies)
			} else {
				_ = g.trustedPrefixes([]string{"10.0.0.0/8"})
			}
			_ = g.ClientIP(r)
		})
	}
	wg.Wait()
}

type fakeLimiter struct {
	allow func(ctx context.Context, id string, opts ...valkeylimiter.RateLimitOption) (valkeylimiter.Result, error)
}

func (f *fakeLimiter) Check(context.Context, string, ...valkeylimiter.RateLimitOption) (valkeylimiter.Result, error) {
	return valkeylimiter.Result{Allowed: true}, nil
}

func (f *fakeLimiter) Allow(ctx context.Context, id string, opts ...valkeylimiter.RateLimitOption) (valkeylimiter.Result, error) {
	return f.allow(ctx, id, opts...)
}

func (f *fakeLimiter) AllowN(context.Context, string, int64, ...valkeylimiter.RateLimitOption) (valkeylimiter.Result, error) {
	return valkeylimiter.Result{Allowed: true}, nil
}

func (f *fakeLimiter) AllowAtMost(context.Context, string, int64, ...valkeylimiter.RateLimitOption) (valkeylimiter.Result, error) {
	return valkeylimiter.Result{Allowed: true}, nil
}

func (f *fakeLimiter) Reset(context.Context, string, ...valkeylimiter.RateLimitOption) error {
	return nil
}

func (f *fakeLimiter) Limit() int { return 1 }
func (f *fakeLimiter) Close()     {}

func TestLimitChecksAddressAndTokenWithTimeout(t *testing.T) {
	store := settings.NewStore(nil, "")
	if err := store.Register(Section); err != nil {
		t.Fatal(err)
	}
	g, err := New(nil, store)
	if err != nil {
		t.Fatal(err)
	}

	var seen []string
	var hasDeadline bool
	g.limiter = &fakeLimiter{
		allow: func(ctx context.Context, id string, _ ...valkeylimiter.RateLimitOption) (valkeylimiter.Result, error) {
			_, hasDeadline = ctx.Deadline()
			seen = append(seen, id)
			return valkeylimiter.Result{Allowed: true}, nil
		},
	}

	r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/workspaces", nil)
	r.Header.Set("Authorization", "Bearer secret-token")
	if apiErr := g.Limit(r, "203.0.113.7"); apiErr != nil {
		t.Fatalf("unexpected error: %v", apiErr)
	}
	if !hasDeadline {
		t.Error("expected 50ms timeout deadline on limiter context")
	}
	if len(seen) != 2 || seen[0] != "address:203.0.113.7" || seen[1] != "token:"+digest("secret-token") {
		t.Fatalf("unexpected limiter keys: %v", seen)
	}

	// Denying address must short-circuit before charging token bucket.
	seen = nil
	g.limiter = &fakeLimiter{
		allow: func(_ context.Context, id string, _ ...valkeylimiter.RateLimitOption) (valkeylimiter.Result, error) {
			seen = append(seen, id)
			return valkeylimiter.Result{Allowed: false, RetryAfter: 5 * time.Second}, nil
		},
	}
	if apiErr := g.Limit(r, "203.0.113.7"); apiErr == nil || apiErr.RetryAfter != 5 {
		t.Fatalf("got %v, want 429 with RetryAfter=5", apiErr)
	}
	if len(seen) != 1 || seen[0] != "address:203.0.113.7" {
		t.Fatalf("expected short-circuit on address denial, saw %v", seen)
	}

	// Exempt path skips limiter entirely.
	seen = nil
	exemptReq := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/healthz", nil)
	if apiErr := g.Limit(exemptReq, "203.0.113.7"); apiErr != nil {
		t.Fatalf("unexpected error on exempt path: %v", apiErr)
	}
	if len(seen) != 0 {
		t.Fatalf("expected no limiter calls on exempt path, saw %v", seen)
	}

	// Limiter errors fail open and increment unavailable metric.
	beforeUnavail := testutil.ToFloat64(RateLimited.WithLabelValues(ScopeAddress, ReasonUnavailable))
	g.limiter = &fakeLimiter{
		allow: func(context.Context, string, ...valkeylimiter.RateLimitOption) (valkeylimiter.Result, error) {
			return valkeylimiter.Result{}, errors.New("valkey down")
		},
	}
	if apiErr := g.Limit(r, "203.0.113.7"); apiErr != nil {
		t.Fatalf("expected fail-open on limiter error, got %v", apiErr)
	}
	if got := testutil.ToFloat64(RateLimited.WithLabelValues(ScopeAddress, ReasonUnavailable)); got != beforeUnavail+1 {
		t.Fatalf("unavailable counter = %v, want %v", got, beforeUnavail+1)
	}
}

func TestLimitPipelinedValkeyShortCircuitDelegatedAndMetrics(t *testing.T) {
	valkeyURL := cmp.Or(os.Getenv("IDEKUBE_TEST_VALKEY_URL"), "valkey://127.0.0.1:6379/15")
	b, err := bus.Open(valkeyURL, "test-guard-"+strings.ReplaceAll(uuid.NewString(), "-", ""))
	if err != nil {
		t.Skipf("valkey unavailable: %v", err)
	}
	if err := b.Client.Do(t.Context(), b.Client.B().Ping().Build()).Error(); err != nil {
		b.Close()
		t.Skipf("valkey unavailable: %v", err)
	}
	t.Cleanup(b.Close)

	st := settings.NewStore(nil, "")
	sec := settings.New(Section.Name(), Section.Title(), func() Settings {
		s := Section.Defaults()
		s.AddressRequests = 3
		s.CredentialRequests = 2
		s.DelegatedCredentialRequests = 5
		return s
	})
	if err := st.Register(sec); err != nil {
		t.Fatal(err)
	}
	g, err := New(b, st)
	if err != nil {
		t.Fatal(err)
	}
	g.SetDelegatedCheck(func(token string) bool { return token == "idk_delegated_svc" })

	// 1. Ordinary token hits CredentialRequests=2 on 3rd request without burning AddressRequests.
	beforeCred := testutil.ToFloat64(RateLimited.WithLabelValues(ScopeCredential, ReasonRateLimit))
	reqPlain := func() *http.Request {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/workspaces", nil)
		r.Header.Set("Authorization", "Bearer idk_ordinary_tok")
		// Attempt to spoof delegated header with a non-delegated token.
		r.Header.Set("X-Idekube-Subject", "spoofed-user")
		return r
	}
	if err := g.Limit(reqPlain(), "198.51.100.10"); err != nil {
		t.Fatalf("req 1 denied: %v", err)
	}
	if err := g.Limit(reqPlain(), "198.51.100.10"); err != nil {
		t.Fatalf("req 2 denied: %v", err)
	}
	if err := g.Limit(reqPlain(), "198.51.100.10"); err == nil || err.Status != http.StatusTooManyRequests {
		t.Fatalf("req 3 should hit credential limit 2, got %v", err)
	}
	if got := testutil.ToFloat64(RateLimited.WithLabelValues(ScopeCredential, ReasonRateLimit)); got != beforeCred+1 {
		t.Fatalf("credential rate_limit metric = %v, want %v", got, beforeCred+1)
	}

	// 2. Because the denied 3rd call did NOT burn the address bucket, another token from the same IP still has 1 slot left (2+1=3), then 4th hits address limit.
	beforeAddr := testutil.ToFloat64(RateLimited.WithLabelValues(ScopeAddress, ReasonRateLimit))
	reqOther := func() *http.Request {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/workspaces", nil)
		r.Header.Set("Authorization", "Bearer idk_other_tok")
		return r
	}
	if err := g.Limit(reqOther(), "198.51.100.10"); err != nil {
		t.Fatalf("other token req 1 should pass address budget 3: %v", err)
	}
	if err := g.Limit(reqOther(), "198.51.100.10"); err == nil || err.Status != http.StatusTooManyRequests {
		t.Fatalf("other token req 2 should hit address limit 3, got %v", err)
	}
	if got := testutil.ToFloat64(RateLimited.WithLabelValues(ScopeAddress, ReasonRateLimit)); got != beforeAddr+1 {
		t.Fatalf("address rate_limit metric = %v, want %v", got, beforeAddr+1)
	}

	// 3. Verified delegated service token gets DelegatedCredentialRequests=5 on both credential and address buckets.
	reqSvc := func() *http.Request {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/workspaces", nil)
		r.Header.Set("Authorization", "Bearer idk_delegated_svc")
		return r
	}
	for i := range 5 {
		if err := g.Limit(reqSvc(), "198.51.100.20"); err != nil {
			t.Fatalf("delegated req %d denied: %v", i+1, err)
		}
	}
	if err := g.Limit(reqSvc(), "198.51.100.20"); err == nil || err.Status != http.StatusTooManyRequests {
		t.Fatalf("delegated req 6 should hit limit 5, got %v", err)
	}
}
