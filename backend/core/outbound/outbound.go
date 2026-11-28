// Package outbound provides SSRF-safe outbound HTTP dialers, transports,
// redirect policies, and URL validators.
//
// By default, connections to any RFC 6890 non-public IP address are refused in
// net.Dialer.Control after DNS resolution, defeating both literal private-IP
// targets and DNS rebinding. Callers targeting explicitly administrator-approved
// private-network endpoints may opt in with Options.AllowPrivate.
package outbound

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"
)

const (
	// DefaultTimeout is the default total HTTP request timeout for NewClient.
	DefaultTimeout = 30 * time.Second
	// DefaultDialTimeout is the default TCP dial timeout for Dialer and NewTransport.
	DefaultDialTimeout = 10 * time.Second
	// DefaultResponseHeaderTimeout is the default response header timeout for NewTransport.
	DefaultResponseHeaderTimeout = 30 * time.Second
	// DefaultMaxRedirects is the default maximum redirect chain length when FollowRedirects is enabled.
	DefaultMaxRedirects = 10
	// lookupTimeout caps DNS lookups during URL/redirect pre-validation when ctx has no shorter deadline.
	lookupTimeout = 10 * time.Second
)

var (
	// ErrNotPublic is returned when a target resolves to a non-public IP address.
	ErrNotPublic = errors.New("host is not a public address")
	// ErrInvalidScheme is returned when an outbound URL uses a scheme other than http or https.
	ErrInvalidScheme = errors.New("URL must use http or https")
	// ErrTooManyRedirects is returned when a redirect chain exceeds the configured limit.
	ErrTooManyRedirects = errors.New("stopped after too many redirects")
)

// nonPublicPrefixes lists RFC 6890 / IANA special-purpose IPv4 and IPv6
// ranges that must never be reached by public-only outbound connections.
var nonPublicPrefixes = []netip.Prefix{
	// IPv4 special-purpose ranges (RFC 6890 / IANA IPv4 Special-Purpose Registry).
	netip.MustParsePrefix("0.0.0.0/8"),       // "This host on this network" (RFC 1122)
	netip.MustParsePrefix("10.0.0.0/8"),      // Private-Use (RFC 1918)
	netip.MustParsePrefix("100.64.0.0/10"),   // Shared Address Space / CGNAT (RFC 6598)
	netip.MustParsePrefix("127.0.0.0/8"),     // Loopback (RFC 1122)
	netip.MustParsePrefix("169.254.0.0/16"),  // Link-Local / Cloud Metadata (RFC 3927)
	netip.MustParsePrefix("172.16.0.0/12"),   // Private-Use (RFC 1918)
	netip.MustParsePrefix("192.0.0.0/24"),    // IETF Protocol Assignments (RFC 6890)
	netip.MustParsePrefix("192.0.2.0/24"),    // Documentation TEST-NET-1 (RFC 5737)
	netip.MustParsePrefix("192.88.99.0/24"),  // 6to4 Relay Anycast (RFC 3068 / RFC 7526)
	netip.MustParsePrefix("192.168.0.0/16"),  // Private-Use (RFC 1918)
	netip.MustParsePrefix("198.18.0.0/15"),   // Benchmarking (RFC 2544)
	netip.MustParsePrefix("198.51.100.0/24"), // Documentation TEST-NET-2 (RFC 5737)
	netip.MustParsePrefix("203.0.113.0/24"),  // Documentation TEST-NET-3 (RFC 5737)
	netip.MustParsePrefix("224.0.0.0/4"),     // Multicast (RFC 5771)
	netip.MustParsePrefix("240.0.0.0/4"),     // Reserved for Future Use & Broadcast (RFC 1112)

	// IPv6 special-purpose ranges (RFC 6890 / IANA IPv6 Special-Purpose Registry).
	netip.MustParsePrefix("::/96"),           // Unspecified, Loopback, deprecated IPv4-compatible
	netip.MustParsePrefix("::ffff:0:0:0/96"), // IPv4-translated (RFC 2765)
	netip.MustParsePrefix("64:ff9b::/96"),    // IPv4-IPv6 Translation (RFC 6052)
	netip.MustParsePrefix("64:ff9b:1::/48"),  // IPv4-IPv6 Translation Local-Use (RFC 8215)
	netip.MustParsePrefix("100::/64"),        // Discard-Only (RFC 6666)
	netip.MustParsePrefix("2001::/23"),       // IETF Protocol Assignments (Teredo, Benchmarking, ORCHID)
	netip.MustParsePrefix("2001:db8::/32"),   // Documentation (RFC 3849)
	netip.MustParsePrefix("2002::/16"),       // 6to4 (RFC 3056)
	netip.MustParsePrefix("fc00::/7"),        // Unique-Local (RFC 4193)
	netip.MustParsePrefix("fe80::/10"),       // Link-Local (RFC 4291)
	netip.MustParsePrefix("fec0::/10"),       // Deprecated Site-Local (RFC 3879)
	netip.MustParsePrefix("ff00::/8"),        // Multicast (RFC 4291)
}

// NoRedirect is an http.Client.CheckRedirect policy that never follows redirects.
func NoRedirect(*http.Request, []*http.Request) error {
	return http.ErrUseLastResponse
}

// IsPublicAddr reports whether ip is a globally routable public unicast IP
// address outside all RFC 6890 non-public ranges. IPv4-mapped IPv6 addresses
// are unmapped before checking; zoned addresses are rejected.
func IsPublicAddr(ip netip.Addr) bool {
	if !ip.IsValid() || ip.Zone() != "" {
		return false
	}
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return false
	}
	for _, prefix := range nonPublicPrefixes {
		if prefix.Contains(ip) {
			return false
		}
	}
	return true
}

// CheckAddress verifies that a host:port address string (as passed to
// net.Dialer.Control) refers to a public IP address, returning ErrNotPublic
// otherwise.
func CheckAddress(address string) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return err
	}
	if !IsPublicAddr(ip) {
		return ErrNotPublic
	}
	return nil
}

// PublicOnlyControl is a net.Dialer.Control callback that refuses connections
// to any non-public IP address after DNS resolution.
func PublicOnlyControl(_, address string, _ syscall.RawConn) error {
	return CheckAddress(address)
}

// SameOrigin reports whether a and b have the same scheme, host, and effective port.
func SameOrigin(a, b *url.URL) bool {
	if a == nil || b == nil {
		return false
	}
	if !strings.EqualFold(a.Scheme, b.Scheme) {
		return false
	}
	if !strings.EqualFold(a.Hostname(), b.Hostname()) {
		return false
	}
	return effectivePort(a) == effectivePort(b)
}

func effectivePort(u *url.URL) string {
	if port := u.Port(); port != "" {
		return port
	}
	switch strings.ToLower(u.Scheme) {
	case "http":
		return "80"
	case "https":
		return "443"
	default:
		return ""
	}
}

// CheckHost validates that host is a public IP literal or resolves exclusively
// to public IP addresses.
func CheckHost(ctx context.Context, host string) error {
	return checkHostWith(ctx, host, net.DefaultResolver.LookupNetIP)
}

type lookupIPFunc func(ctx context.Context, network, host string) ([]netip.Addr, error)

func checkHostWith(ctx context.Context, host string, lookup lookupIPFunc) error {
	host = strings.TrimSpace(host)
	if host == "" {
		return ErrNotPublic
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		if !IsPublicAddr(ip) {
			return ErrNotPublic
		}
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	lookupCtx, cancel := withBoundedTimeout(ctx, lookupTimeout)
	defer cancel()
	addrs, err := lookup(lookupCtx, "ip", host)
	if err != nil {
		return err
	}
	if len(addrs) == 0 {
		return ErrNotPublic
	}
	for _, ip := range addrs {
		if !IsPublicAddr(ip) {
			return ErrNotPublic
		}
	}
	return nil
}

func withBoundedTimeout(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) <= d {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, d)
}

// ValidateURL parses raw and verifies it is an http(s) URL with a non-empty host.
// When allowPrivate is false, it also validates that literal IPs and resolved
// DNS records are all public addresses.
func ValidateURL(ctx context.Context, raw string, allowPrivate bool) (*url.URL, error) {
	return validateURLWith(ctx, raw, allowPrivate, net.DefaultResolver.LookupNetIP)
}

func validateURLWith(ctx context.Context, raw string, allowPrivate bool, lookup lookupIPFunc) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return nil, fmt.Errorf("invalid URL: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if (scheme != "http" && scheme != "https") || u.Hostname() == "" {
		return nil, ErrInvalidScheme
	}
	if !allowPrivate {
		if err := checkHostWith(ctx, u.Hostname(), lookup); err != nil {
			return nil, err
		}
	}
	return u, nil
}

// Options configures an SSRF-safe outbound dialer, transport, redirect policy, or client.
type Options struct {
	// AllowPrivate permits connections to non-public / private IP addresses
	// for explicitly administrator-approved self-hosted endpoints.
	// When false (default), all RFC 6890 non-public IP ranges are blocked in
	// net.Dialer.Control and during redirect validation.
	AllowPrivate bool
	// FollowRedirects enables following up to MaxRedirects HTTP redirects with
	// per-hop scheme and IP validation and cross-origin credential stripping.
	// When false (default), NoRedirect is used.
	FollowRedirects bool
	// MaxRedirects caps redirect hops when FollowRedirects is true.
	// Values <= 0 use DefaultMaxRedirects (10).
	MaxRedirects int
	// Timeout sets http.Client.Timeout. Zero uses DefaultTimeout (30s);
	// a negative value disables the total client timeout (for large streams).
	Timeout time.Duration
	// DialTimeout sets net.Dialer.Timeout. Values <= 0 use DefaultDialTimeout (10s).
	DialTimeout time.Duration
	// ResponseHeaderTimeout sets http.Transport.ResponseHeaderTimeout.
	// Zero uses DefaultResponseHeaderTimeout (30s); negative disables it.
	ResponseHeaderTimeout time.Duration
	// Proxy overrides http.Transport.Proxy. Ignored (forced to nil) when
	// AllowPrivate is false so an environment proxy cannot bypass Dialer.Control.
	// When AllowPrivate is true and Proxy is nil, http.ProxyFromEnvironment is used.
	Proxy func(*http.Request) (*url.URL, error)
}

// Dialer returns a *net.Dialer enforcing opts (PublicOnlyControl unless opts.AllowPrivate).
func Dialer(opts Options) *net.Dialer {
	dialTimeout := opts.DialTimeout
	if dialTimeout <= 0 {
		dialTimeout = DefaultDialTimeout
	}
	d := &net.Dialer{
		Timeout:   dialTimeout,
		KeepAlive: 30 * time.Second,
	}
	if !opts.AllowPrivate {
		d.Control = PublicOnlyControl
	}
	return d
}

// NewTransport returns an *http.Transport with safe pooling, timeouts, and
// Dialer.Control enforcing opts.
func NewTransport(opts Options) *http.Transport {
	respHeaderTimeout := opts.ResponseHeaderTimeout
	if respHeaderTimeout == 0 {
		respHeaderTimeout = DefaultResponseHeaderTimeout
	} else if respHeaderTimeout < 0 {
		respHeaderTimeout = 0
	}
	var proxy func(*http.Request) (*url.URL, error)
	if opts.AllowPrivate {
		proxy = opts.Proxy
		if proxy == nil {
			proxy = http.ProxyFromEnvironment
		}
	}
	return &http.Transport{
		Proxy:                 proxy,
		DialContext:           Dialer(opts).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		MaxIdleConnsPerHost:   16,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: respHeaderTimeout,
		ExpectContinueTimeout: time.Second,
	}
}

// CheckRedirect returns an http.Client.CheckRedirect function enforcing opts.
// When opts.FollowRedirects is false, it returns NoRedirect.
// When opts.FollowRedirects is true, it bounds redirect hops, validates each
// hop's scheme and destination IP (unless opts.AllowPrivate), and strips
// Authorization, Proxy-Authorization, Cookie, and Referer headers whenever any
// hop crosses an origin boundary.
func CheckRedirect(opts Options) func(req *http.Request, via []*http.Request) error {
	return checkRedirectWith(opts, net.DefaultResolver.LookupNetIP)
}

func checkRedirectWith(opts Options, lookup lookupIPFunc) func(req *http.Request, via []*http.Request) error {
	if !opts.FollowRedirects {
		return NoRedirect
	}
	maxRedirects := opts.MaxRedirects
	if maxRedirects <= 0 {
		maxRedirects = DefaultMaxRedirects
	}
	return func(req *http.Request, via []*http.Request) error {
		if len(via) >= maxRedirects {
			return ErrTooManyRedirects
		}
		scheme := strings.ToLower(req.URL.Scheme)
		if (scheme != "http" && scheme != "https") || req.URL.Hostname() == "" {
			return ErrInvalidScheme
		}
		// Strip credentials and Referer whenever any hop in the chain left the origin,
		// preventing both direct cross-origin leaks and A -> B -> A bounce leaks.
		sameOriginChain := true
		for _, prev := range via {
			if !SameOrigin(prev.URL, req.URL) {
				sameOriginChain = false
				break
			}
		}
		if !sameOriginChain {
			req.Header.Del("Authorization")
			req.Header.Del("Proxy-Authorization")
			req.Header.Del("Cookie")
			req.Header.Del("Referer")
		}
		if !opts.AllowPrivate {
			if err := checkHostWith(req.Context(), req.URL.Hostname(), lookup); err != nil {
				return err
			}
		}
		return nil
	}
}

// NewClient returns an *http.Client configured with NewTransport(opts),
// CheckRedirect(opts), and Timeout.
func NewClient(opts Options) *http.Client {
	timeout := opts.Timeout
	if timeout == 0 {
		timeout = DefaultTimeout
	} else if timeout < 0 {
		timeout = 0
	}
	return &http.Client{
		Timeout:       timeout,
		Transport:     NewTransport(opts),
		CheckRedirect: CheckRedirect(opts),
	}
}
