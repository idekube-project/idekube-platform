package outbound

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"testing"
)

func TestIsPublicAddrBlocksRFC6890Ranges(t *testing.T) {
	blocked := []string{
		// IPv4 RFC 6890 non-public ranges
		"0.0.0.0",
		"0.0.0.1",
		"10.0.0.1",
		"100.64.0.1",
		"100.127.255.254",
		"127.0.0.1",
		"127.255.255.254",
		"169.254.169.254",
		"172.16.0.1",
		"172.31.255.254",
		"192.0.0.1",
		"192.0.2.1",
		"192.88.99.1",
		"192.168.1.1",
		"198.18.0.1",
		"198.19.255.254",
		"198.51.100.1",
		"203.0.113.1",
		"224.0.0.1",
		"239.255.255.250",
		"240.0.0.1",
		"255.255.255.255",

		// IPv4-mapped IPv6 addresses
		"::ffff:127.0.0.1",
		"::ffff:169.254.169.254",
		"::ffff:10.0.0.1",
		"::ffff:240.0.0.1",

		// IPv6 RFC 6890 non-public ranges
		"::",
		"::1",
		"::127.0.0.1",
		"::10.0.0.1",
		"::ffff:0:127.0.0.1",
		"64:ff9b::169.254.169.254",
		"64:ff9b::8.8.8.8",
		"64:ff9b:1::1",
		"64:ff9b:1:ffff::1",
		"100::1",
		"100::ffff",
		"2001::1",
		"2001:2::1",
		"2001:10::1",
		"2001:db8::1",
		"2002::1",
		"2002:7f00:0001::1",
		"fc00::1",
		"fd12:3456:789a::1",
		"fe80::1",
		"fe80::1%eth0",
		"fec0::1",
		"ff02::1",
	}
	for _, raw := range blocked {
		ip := netip.MustParseAddr(raw)
		if IsPublicAddr(ip) {
			t.Errorf("IsPublicAddr(%q) = true, want false", raw)
		}
	}
	if IsPublicAddr(netip.Addr{}) {
		t.Error("IsPublicAddr(invalid) = true, want false")
	}

	allowed := []string{
		"1.1.1.1",
		"8.8.8.8",
		"93.184.216.34",
		"100.63.255.254",
		"100.128.0.1",
		"172.15.255.254",
		"172.32.0.1",
		"192.167.255.254",
		"192.169.0.1",
		"223.255.255.254",
		"::ffff:8.8.8.8",
		"2001:4860:4860::8888",
		"2606:4700:4700::1111",
		"2a00:1450:4001:800::200e",
	}
	for _, raw := range allowed {
		ip := netip.MustParseAddr(raw)
		if !IsPublicAddr(ip) {
			t.Errorf("IsPublicAddr(%q) = false, want true", raw)
		}
	}
}

func TestPublicOnlyControlBlocksLoopbackAndPrivate(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	// Default client blocks loopback/private targets in Dialer.Control.
	client := NewClient(Options{})
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Do(req)
	if resp != nil {
		_ = resp.Body.Close()
	}
	if !errors.Is(err, ErrNotPublic) {
		t.Fatalf("expected ErrNotPublic dialing loopback, got %v", err)
	}

	// Explicit AllowPrivate opt-in succeeds against the same server.
	privClient := NewClient(Options{AllowPrivate: true})
	req2, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp2, err := privClient.Do(req2)
	if err != nil {
		t.Fatalf("AllowPrivate client failed: %v", err)
	}
	_ = resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp2.StatusCode)
	}
}

func TestNoRedirectDefaultAndCrossOriginCredentialStripping(t *testing.T) {
	var targetAuth, targetCookie, targetReferer string
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetAuth = r.Header.Get("Authorization")
		targetCookie = r.Header.Get("Cookie")
		targetReferer = r.Header.Get("Referer")
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()

	var sameOriginAuth, sameOriginCookie string
	var origin *httptest.Server
	origin = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/to-other":
			http.Redirect(w, r, target.URL+"/final", http.StatusFound)
		case "/to-same":
			http.Redirect(w, r, origin.URL+"/same-final", http.StatusFound)
		case "/same-final":
			sameOriginAuth = r.Header.Get("Authorization")
			sameOriginCookie = r.Header.Get("Cookie")
			w.WriteHeader(http.StatusOK)
		case "/bounce-start":
			http.Redirect(w, r, target.URL+"/bounce-back", http.StatusFound)
		case "/bounce-end":
			sameOriginAuth = r.Header.Get("Authorization")
			sameOriginCookie = r.Header.Get("Cookie")
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer origin.Close()

	// 1. Default client does not follow redirects.
	noRedir := NewClient(Options{AllowPrivate: true})
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, origin.URL+"/to-other", nil)
	resp, err := noRedir.Do(req)
	if err != nil {
		t.Fatalf("noRedirect request failed: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("status = %d, want 302", resp.StatusCode)
	}

	// 2. FollowRedirects strips credentials on cross-origin redirect.
	follow := NewClient(Options{AllowPrivate: true, FollowRedirects: true})
	req, _ = http.NewRequestWithContext(t.Context(), http.MethodGet, origin.URL+"/to-other", nil)
	req.Header.Set("Authorization", "Bearer top-secret")
	req.Header.Set("Cookie", "session=abc")
	req.Header.Set("Referer", origin.URL+"/secret-page")
	resp, err = follow.Do(req)
	if err != nil {
		t.Fatalf("cross-origin redirect failed: %v", err)
	}
	_ = resp.Body.Close()
	if targetAuth != "" || targetCookie != "" || targetReferer != "" {
		t.Fatalf("credentials leaked cross-origin: auth=%q cookie=%q referer=%q", targetAuth, targetCookie, targetReferer)
	}

	// 3. Same-origin redirect preserves credentials.
	req, _ = http.NewRequestWithContext(t.Context(), http.MethodGet, origin.URL+"/to-same", nil)
	req.Header.Set("Authorization", "Bearer same-secret")
	req.Header.Set("Cookie", "session=same")
	resp, err = follow.Do(req)
	if err != nil {
		t.Fatalf("same-origin redirect failed: %v", err)
	}
	_ = resp.Body.Close()
	if sameOriginAuth != "Bearer same-secret" || sameOriginCookie != "session=same" {
		t.Fatalf("same-origin credentials lost: auth=%q cookie=%q", sameOriginAuth, sameOriginCookie)
	}

	// 4. Bounce redirect A -> B -> A must NOT restore credentials on return to A.
	bouncer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Redirect(w, &http.Request{}, origin.URL+"/bounce-end", http.StatusFound)
	}))
	defer bouncer.Close()
	sameOriginAuth, sameOriginCookie = "", ""
	originBounce := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, bouncer.URL, http.StatusFound)
	}))
	defer originBounce.Close()
	req, _ = http.NewRequestWithContext(t.Context(), http.MethodGet, originBounce.URL, nil)
	req.Header.Set("Authorization", "Bearer bounce-secret")
	req.Header.Set("Cookie", "session=bounce")
	resp, err = follow.Do(req)
	if err != nil {
		t.Fatalf("bounce redirect failed: %v", err)
	}
	_ = resp.Body.Close()
	if sameOriginAuth != "" || sameOriginCookie != "" {
		t.Fatalf("credentials leaked across A->B->A bounce: auth=%q cookie=%q", sameOriginAuth, sameOriginCookie)
	}
}

func TestCheckRedirectValidatesHopIPSchemeAndLimit(t *testing.T) {
	fakeLookup := func(_ context.Context, _, host string) ([]netip.Addr, error) {
		switch host {
		case "public.example":
			return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
		case "rebind.example":
			return []netip.Addr{netip.MustParseAddr("93.184.216.34"), netip.MustParseAddr("169.254.169.254")}, nil
		case "internal.example":
			return []netip.Addr{netip.MustParseAddr("10.0.0.5")}, nil
		default:
			return nil, errors.New("nxdomain")
		}
	}
	check := checkRedirectWith(Options{FollowRedirects: true, MaxRedirects: 2}, fakeLookup)
	prev, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://public.example/start", nil)

	// Redirect to non-http scheme rejected.
	fileReq, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "file:///etc/passwd", nil)
	if err := check(fileReq, []*http.Request{prev}); !errors.Is(err, ErrInvalidScheme) {
		t.Fatalf("file scheme err = %v, want ErrInvalidScheme", err)
	}

	// Redirect to metadata IP literal rejected.
	metaReq, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://169.254.169.254/latest/meta-data/", nil)
	if err := check(metaReq, []*http.Request{prev}); !errors.Is(err, ErrNotPublic) {
		t.Fatalf("metadata IP err = %v, want ErrNotPublic", err)
	}

	// Redirect to hostname with any private/metadata A record rejected.
	rebindReq, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://rebind.example/file", nil)
	if err := check(rebindReq, []*http.Request{prev}); !errors.Is(err, ErrNotPublic) {
		t.Fatalf("rebind host err = %v, want ErrNotPublic", err)
	}

	// Redirect to public hostname succeeds and strips cross-origin credentials.
	pubReq, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://public.example:8443/next", nil)
	pubReq.Header.Set("Authorization", "Bearer secret")
	pubReq.Header.Set("Proxy-Authorization", "Basic abc")
	pubReq.Header.Set("Cookie", "k=v")
	if err := check(pubReq, []*http.Request{prev}); err != nil {
		t.Fatalf("public hop failed: %v", err)
	}
	if pubReq.Header.Get("Authorization") != "" || pubReq.Header.Get("Proxy-Authorization") != "" || pubReq.Header.Get("Cookie") != "" {
		t.Fatal("expected credentials stripped on port change (cross-origin)")
	}

	// Exceeding MaxRedirects fails.
	if err := check(pubReq, []*http.Request{prev, prev}); !errors.Is(err, ErrTooManyRedirects) {
		t.Fatalf("max redirects err = %v, want ErrTooManyRedirects", err)
	}

	// Public transport never inherits environment proxies.
	if tr := NewTransport(Options{}); tr.Proxy != nil {
		t.Fatal("public transport must have nil Proxy")
	}
	if tr := NewTransport(Options{AllowPrivate: true}); tr.Proxy == nil {
		t.Fatal("private transport should default Proxy to ProxyFromEnvironment")
	}
}

func TestValidateURLAndSameOrigin(t *testing.T) {
	fakeLookup := func(_ context.Context, _, host string) ([]netip.Addr, error) {
		if host == "canvas.example.edu" {
			return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
		}
		return []netip.Addr{netip.MustParseAddr("192.168.1.50")}, nil
	}
	if _, err := validateURLWith(t.Context(), "https://canvas.example.edu/jwks", false, fakeLookup); err != nil {
		t.Fatalf("valid public URL failed: %v", err)
	}
	if _, err := validateURLWith(t.Context(), "https://internal.corp/jwks", false, fakeLookup); !errors.Is(err, ErrNotPublic) {
		t.Fatalf("private host err = %v, want ErrNotPublic", err)
	}
	if _, err := validateURLWith(t.Context(), "https://internal.corp/jwks", true, fakeLookup); err != nil {
		t.Fatalf("private host with AllowPrivate failed: %v", err)
	}
	if _, err := validateURLWith(t.Context(), "javascript:alert(1)", true, fakeLookup); !errors.Is(err, ErrInvalidScheme) {
		t.Fatalf("non-http scheme err = %v, want ErrInvalidScheme", err)
	}

	mustURL := func(raw string) *url.URL {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	if !SameOrigin(mustURL("https://example.com/a"), mustURL("HTTPS://EXAMPLE.COM:443/b")) {
		t.Error("expected default https port and case-insensitive host to be same origin")
	}
	if !SameOrigin(mustURL("http://example.com:80/a"), mustURL("http://example.com/b")) {
		t.Error("expected default http port to be same origin")
	}
	if SameOrigin(mustURL("https://example.com/a"), mustURL("http://example.com/a")) {
		t.Error("scheme downgrade must not be same origin")
	}
	if SameOrigin(mustURL("https://example.com/a"), mustURL("https://sub.example.com/a")) {
		t.Error("subdomain must not be same origin")
	}
	if SameOrigin(mustURL("https://example.com:443/a"), mustURL("https://example.com:8443/a")) {
		t.Error("different ports must not be same origin")
	}
}
