package guard

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/valkey-io/valkey-go/valkeylimiter"

	"github.com/idekube-project/idekube-platform/backend/core/settings"
)

func TestTheClientIsTheFirstAddressNotOfATrustedProxy(t *testing.T) {
	cfg := Section.Defaults()
	for name, c := range map[string]struct {
		peer, forwarded, header, headerValue, want string
	}{
		"direct":                {peer: "203.0.113.7:4000", want: "203.0.113.7"},
		"a direct client lies":  {peer: "203.0.113.7:4000", forwarded: "1.1.1.1", want: "203.0.113.7"},
		"through the ingress":   {peer: "10.0.0.5:4000", forwarded: "203.0.113.7", want: "203.0.113.7"},
		"spoofed on the left":   {peer: "10.0.0.5:4000", forwarded: "1.1.1.1, 203.0.113.7", want: "203.0.113.7"},
		"two proxies":           {peer: "10.0.0.5:4000", forwarded: "203.0.113.7, 192.168.1.2", want: "203.0.113.7"},
		"only proxies":          {peer: "10.0.0.5:4000", forwarded: "192.168.1.2", want: "192.168.1.2"},
		"the outermost proxy":   {peer: "10.0.0.5:4000", forwarded: "198.51.100.1", header: "CF-Connecting-IP", headerValue: "203.0.113.7", want: "203.0.113.7"},
		"a header not believed": {peer: "203.0.113.9:4000", header: "CF-Connecting-IP", headerValue: "1.1.1.1", want: "203.0.113.9"},
	} {
		t.Run(name, func(t *testing.T) {
			settings := cfg
			settings.ClientIPHeader = c.header
			r := httptest.NewRequestWithContext(t.Context(), "GET", "/v1/meta", nil)
			r.RemoteAddr = c.peer
			if c.forwarded != "" {
				r.Header.Set("X-Forwarded-For", c.forwarded)
			}
			if c.header != "" {
				r.Header.Set(c.header, c.headerValue)
			}
			if got := clientIP(r, settings); got != c.want {
				t.Errorf("got %s, want %s", got, c.want)
			}
		})
	}
}

func TestSettingsCatchWhatTheSchemaCannot(t *testing.T) {
	s := Section.Defaults()
	s.TrustedProxies = []string{"10.0.0.0"}
	if s.Validate() == nil {
		t.Error("an address is not a network")
	}
	s = Section.Defaults()
	s.Turnstile.Mode = "failures"
	if s.Validate() == nil {
		t.Error("a challenge needs its keys")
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
	r.RemoteAddr = "10.0.0.5:4000"
	r.Header.Add("X-Forwarded-For", "203.0.113.7, 192.168.1.2")
	r.Header.Add("X-Forwarded-For", "10.0.0.8")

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
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if i%2 == 0 {
				_ = g.trustedPrefixes(Section.Defaults().TrustedProxies)
			} else {
				_ = g.trustedPrefixes([]string{"10.0.0.0/8"})
			}
			_ = g.ClientIP(r)
		}(i)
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
}
