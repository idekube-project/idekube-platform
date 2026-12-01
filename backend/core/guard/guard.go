// Package guard defends the API against floods and guessing: it tells the
// client's address behind proxies, limits request rates per address and per
// credential, slows password and code guessing per account and per address,
// and checks human verification challenges (e.g. Cloudflare Turnstile).
// Counters live in Valkey, so every replica enforces the same limits.
package guard

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/valkey-io/valkey-go"
	"github.com/valkey-io/valkey-go/valkeylimiter"

	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/bus"
	"github.com/idekube-project/idekube-platform/backend/core/logging"
	"github.com/idekube-project/idekube-platform/backend/core/outbound"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
)

// TurnstileConfig holds Cloudflare Turnstile credentials.
type TurnstileConfig struct {
	SiteKey   string          `json:"site_key" doc:"Public site key from the Cloudflare Turnstile dashboard."`
	SecretKey settings.Secret `json:"secret_key" doc:"Secret key used by the server to verify Turnstile responses."`
}

// Captcha configures human verification challenges across supported providers.
type Captcha struct {
	Provider  string          `json:"provider" enum:"off,turnstile" doc:"Human verification provider; off disables challenges."`
	Mode      string          `json:"mode" enum:"failures,always" when:"provider=turnstile" doc:"When sign-in asks for a challenge: after failed attempts, or always."`
	Turnstile TurnstileConfig `json:"turnstile" when:"provider=turnstile" doc:"Cloudflare Turnstile keys."`
}

// Active reports whether a human verification provider is enabled.
func (c Captcha) Active() bool { return c.Provider != "" && c.Provider != "off" }

// EffectiveMode returns "off" when no provider is active, otherwise "failures" or "always".
func (c Captcha) EffectiveMode() string {
	if !c.Active() {
		return "off"
	}
	if c.Mode == "" {
		return "failures"
	}
	return c.Mode
}

// SiteKey returns the public site key for the active provider.
func (c Captcha) SiteKey() string {
	switch c.Provider {
	case "turnstile":
		return c.Turnstile.SiteKey
	default:
		return ""
	}
}

type Settings struct {
	ClientIPSource   string   `json:"client_ip_source" enum:"x_forwarded_for,cf_connecting_ip,x_real_ip,true_client_ip,custom" doc:"How the client's IP address is read when a request arrives through a trusted proxy."`
	ClientIPHeader   string   `json:"client_ip_header" when:"client_ip_source=custom" pattern:"^([A-Za-z0-9-]+)?$" patternDescription:"an HTTP header name such as X-Client-IP" doc:"Custom HTTP header set by the outermost proxy (do not use X-Forwarded-For here). Set it only if nothing can reach the ingress around that proxy."`
	TrustedProxies   []string `json:"trusted_proxies" doc:"Networks (CIDR) of the proxies in front of the API; client address headers are trusted only when the peer belongs to one."`
	TrustedProxyHops int      `json:"trusted_proxy_hops" minimum:"0" maximum:"10" doc:"Maximum number of trusted proxy hops to unwrap from X-Forwarded-For (0 follows all consecutive trusted proxies; 1 trusts only the immediate proxy peer)."`
	// Request rates, per minute; 0 does not limit.
	AddressRequests             int `json:"address_requests_per_minute" advanced:"true" minimum:"0" doc:"Requests one client address may make per minute; many people may share an address. 0 does not limit."`
	CredentialRequests          int `json:"credential_requests_per_minute" advanced:"true" minimum:"0" doc:"Requests one token may make per minute. 0 does not limit."`
	DelegatedCredentialRequests int `json:"delegated_credential_requests_per_minute" advanced:"true" minimum:"0" doc:"Requests one delegated service token (e.g. an LMS backend) may make per minute; 0 falls back to credential_requests_per_minute."`
	// Guessing: failed passwords and codes within FailureWindowS.
	AccountFailures int     `json:"account_failures" minimum:"1" doc:"Failed passwords or codes for one account before it needs a challenge, or with human verification off waits."`
	AddressFailures int     `json:"address_failures" minimum:"1" doc:"Failed passwords or codes from one address before it waits."`
	FailureWindowS  int     `json:"failure_window_s" unit:"seconds" advanced:"true" minimum:"60" doc:"Failures count for this long; afterwards one more attempt is allowed every window divided by the limit."`
	Captcha         Captcha `json:"captcha" doc:"Human verification challenge for password sign-in, password reset, and device sign-in."`
}

var clientIPSourceHeaders = map[string]string{
	"cf_connecting_ip": "CF-Connecting-IP",
	"x_real_ip":        "X-Real-IP",
	"true_client_ip":   "True-Client-IP",
}

func validHeaderName(name string) bool {
	if name == "" {
		return false
	}
	for i := range len(name) {
		c := name[i]
		if (c < 'A' || c > 'Z') && (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' {
			return false
		}
	}
	return true
}

// NormalizeDoc migrates legacy security settings (top-level turnstile and bare
// client_ip_header) into the current schema before unmasking or decoding.
func (Settings) NormalizeDoc(doc settings.Doc) settings.Doc {
	if doc == nil {
		return nil
	}
	out := maps.Clone(doc)
	if raw, ok := out["turnstile"]; ok {
		if _, hasCaptcha := out["captcha"]; !hasCaptcha {
			if legacy, ok := raw.(settings.Doc); ok {
				mode, _ := legacy["mode"].(string)
				siteKey, _ := legacy["site_key"].(string)
				secretKey, _ := legacy["secret_key"].(string)
				provider, effectiveMode := "off", "failures"
				if mode == "failures" || mode == "always" {
					provider, effectiveMode = "turnstile", mode
				}
				out["captcha"] = settings.Doc{
					"provider": provider,
					"mode":     effectiveMode,
					"turnstile": settings.Doc{
						"site_key":   siteKey,
						"secret_key": secretKey,
					},
				}
			}
		}
		delete(out, "turnstile")
	}
	if raw, ok := out["client_ip_header"]; ok {
		if _, hasSource := out["client_ip_source"]; !hasSource {
			if header, ok := raw.(string); ok {
				trimmed := strings.TrimSpace(header)
				switch strings.ToLower(trimmed) {
				case "", "x-forwarded-for":
					out["client_ip_source"] = "x_forwarded_for"
					out["client_ip_header"] = ""
				case "cf-connecting-ip":
					out["client_ip_source"] = "cf_connecting_ip"
					out["client_ip_header"] = ""
				case "x-real-ip":
					out["client_ip_source"] = "x_real_ip"
					out["client_ip_header"] = ""
				case "true-client-ip":
					out["client_ip_source"] = "true_client_ip"
					out["client_ip_header"] = ""
				default:
					out["client_ip_source"] = "custom"
					out["client_ip_header"] = trimmed
				}
			}
		}
	}
	return out
}

// UnmarshalJSON migrates legacy turnstile and client_ip_header JSON configs on load.
func (s *Settings) UnmarshalJSON(data []byte) error {
	var doc settings.Doc
	if err := json.Unmarshal(data, &doc); err != nil {
		return err
	}
	if doc == nil {
		return nil
	}
	normalized, err := json.Marshal(Settings{}.NormalizeDoc(doc))
	if err != nil {
		return err
	}
	type plain Settings
	return json.Unmarshal(normalized, (*plain)(s))
}

func (s Settings) Validate() error {
	for _, network := range s.TrustedProxies {
		if _, err := netip.ParsePrefix(network); err != nil {
			return fmt.Errorf("trusted_proxies: %q is not a network such as 10.0.0.0/8", network)
		}
	}
	if s.TrustedProxyHops < 0 || s.TrustedProxyHops > 10 {
		return errors.New("trusted_proxy_hops: must be between 0 and 10")
	}
	if s.ClientIPSource == "custom" {
		hdr := strings.TrimSpace(s.ClientIPHeader)
		if hdr == "" {
			return errors.New("client_ip_header: header name is required when client_ip_source is custom")
		}
		if !validHeaderName(hdr) {
			return fmt.Errorf("client_ip_header: %q is not a valid HTTP header name", hdr)
		}
		if strings.EqualFold(hdr, "X-Forwarded-For") {
			return errors.New("client_ip_header: select x_forwarded_for as client_ip_source instead of setting X-Forwarded-For")
		}
	}
	if s.Captcha.Active() {
		if s.Captcha.Mode != "failures" && s.Captcha.Mode != "always" {
			return fmt.Errorf("captcha.mode: must be failures or always, got %q", s.Captcha.Mode)
		}
		switch s.Captcha.Provider {
		case "turnstile":
			if s.Captcha.Turnstile.SiteKey == "" || s.Captcha.Turnstile.SecretKey == "" {
				return errors.New("captcha.turnstile: a site key and a secret key are needed when Cloudflare Turnstile is enabled")
			}
		default:
			return fmt.Errorf("captcha.provider: unknown provider %q", s.Captcha.Provider)
		}
	}
	return nil
}

var Section = settings.New("security", "Security", func() Settings {
	return Settings{
		ClientIPSource: "x_forwarded_for",
		// Fail closed: trust only loopback by default; deployments behind an ingress
		// explicitly configure its proxy CIDR(s) and hop count.
		TrustedProxies:              []string{"127.0.0.0/8", "::1/128"},
		TrustedProxyHops:            1,
		AddressRequests:             6000,
		CredentialRequests:          1200,
		DelegatedCredentialRequests: 6000,
		AccountFailures:             5, AddressFailures: 30, FailureWindowS: 900,
		Captcha: Captcha{Provider: "off", Mode: "failures"},
	}
})

type trustedCache struct {
	raw      []string
	prefixes []netip.Prefix
}

func parsePrefixes(raw []string) []netip.Prefix {
	trusted := make([]netip.Prefix, 0, len(raw))
	for _, network := range raw {
		if prefix, err := netip.ParsePrefix(network); err == nil {
			trusted = append(trusted, prefix)
		}
	}
	return trusted
}

func (g *Guard) trustedPrefixes(raw []string) []netip.Prefix {
	if c := g.trusted.Load(); c != nil && slices.Equal(c.raw, raw) {
		return c.prefixes
	}
	prefixes := parsePrefixes(raw)
	g.trusted.Store(&trustedCache{
		raw:      slices.Clone(raw),
		prefixes: prefixes,
	})
	return prefixes
}

// ClientIP is the address of the client that sent r: the first address not
// of a trusted proxy, walking back from the peer through X-Forwarded-For.
func (g *Guard) ClientIP(r *http.Request) string {
	cfg := Section.Of(g.store)
	return clientIPWith(r, cfg, g.trustedPrefixes(cfg.TrustedProxies))
}

func clientIP(r *http.Request, cfg Settings) string {
	return clientIPWith(r, cfg, parsePrefixes(cfg.TrustedProxies))
}

func parseValidIP(raw string) (netip.Addr, bool) {
	ip, err := netip.ParseAddr(strings.TrimSpace(raw))
	if err != nil {
		return netip.Addr{}, false
	}
	return ip.Unmap(), true
}

func isTrustedIP(ip netip.Addr, trusted []netip.Prefix) bool {
	for _, prefix := range trusted {
		if prefix.Contains(ip) {
			return true
		}
	}
	return false
}

func effectiveClientIPHeader(cfg Settings) string {
	switch cfg.ClientIPSource {
	case "", "x_forwarded_for":
		return ""
	case "custom":
		return strings.TrimSpace(cfg.ClientIPHeader)
	default:
		return clientIPSourceHeaders[cfg.ClientIPSource]
	}
}

func clientIPWith(r *http.Request, cfg Settings, trusted []netip.Prefix) string {
	peer, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		peer = r.RemoteAddr
	}
	peerIP, ok := parseValidIP(peer)
	if !ok {
		return peer
	}
	if !isTrustedIP(peerIP, trusted) {
		return peerIP.String()
	}
	if header := effectiveClientIPHeader(cfg); header != "" {
		if ip, ok := parseValidIP(r.Header.Get(header)); ok {
			return ip.String()
		}
	}
	values := r.Header.Values("X-Forwarded-For")
	client := peerIP
	hops := 0
	moreHops := func() bool {
		return cfg.TrustedProxyHops <= 0 || hops < cfg.TrustedProxyHops
	}
	for i := len(values) - 1; i >= 0 && isTrustedIP(client, trusted) && moreHops(); i-- {
		rest := values[i]
		for rest != "" && isTrustedIP(client, trusted) && moreHops() {
			var part string
			if comma := strings.LastIndexByte(rest, ','); comma >= 0 {
				part, rest = rest[comma+1:], rest[:comma]
			} else {
				part, rest = rest, ""
			}
			hop := strings.TrimSpace(part)
			if hop == "" {
				continue
			}
			ip, ok := parseValidIP(hop)
			if !ok {
				// Stop walking on malformed hops so arbitrary strings never
				// enter Valkey rate-limit keys or audit logs.
				return client.String()
			}
			client = ip
			hops++
		}
	}
	return client.String()
}

// CaptchaVerifier checks a solved human-verification response for one provider.
type CaptchaVerifier interface {
	Verify(ctx context.Context, cfg Captcha, token, address, action string) error
}

// CaptchaVerifierFunc adapts a function to CaptchaVerifier.
type CaptchaVerifierFunc func(ctx context.Context, cfg Captcha, token, address, action string) error

func (f CaptchaVerifierFunc) Verify(ctx context.Context, cfg Captcha, token, address, action string) error {
	return f(ctx, cfg, token, address, action)
}

const (
	ScopeAddress    = "address"
	ScopeCredential = "credential"

	ReasonRateLimit   = "rate_limit"
	ReasonUnavailable = "unavailable"
)

// RateLimited counts admission rate-limit denials and fail-open bypasses by
// bounded enum labels: scope in {address, credential}, reason in {rate_limit, unavailable}.
var RateLimited = prometheus.NewCounterVec(prometheus.CounterOpts{
	Name: "idekube_admission_rate_limited_total",
	Help: "Admission rate-limiter decisions by scope and reason.",
}, []string{"scope", "reason"})

// Metrics lists the Prometheus collectors owned by guard.
var Metrics = []prometheus.Collector{RateLimited}

func recordRateLimit(scope, reason string) {
	RateLimited.WithLabelValues(scope, reason).Inc()
}

// limitGCRA evaluates 1 or 2 GCRA rate-limit buckets atomically in a single
// Valkey round-trip. Denial of any key short-circuits without charging any bucket.
//
// KEYS: [key1] or [key1, key2]
// ARGV: [window_ms, rate1, (rate2)]
// Returns: {allowed (1|0), denied_idx (0|1|2), retry_after_ms}
var limitGCRA = valkey.NewLuaScript(`
local t = redis.call('TIME')
local now_ms = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
local window_ms = tonumber(ARGV[1])
local new_tats = {}
for i = 1, #KEYS do
  local rate = tonumber(ARGV[i + 1])
  local emission = window_ms / rate
  local tat = tonumber(redis.call('GET', KEYS[i])) or now_ms
  if tat < now_ms then
    tat = now_ms
  end
  local new_tat = tat + emission
  local allow_at = new_tat - window_ms
  if allow_at > now_ms then
    return {0, i, math.max(1, math.ceil(allow_at - now_ms))}
  end
  new_tats[i] = new_tat
end
for i = 1, #KEYS do
  local ttl_ms = math.max(1, math.ceil(new_tats[i] - now_ms))
  redis.call('PSETEX', KEYS[i], ttl_ms, string.format('%.3f', new_tats[i]))
end
return {1, 0, 0}
`)

// Guard holds the counters; without Valkey it limits nothing.
type Guard struct {
	bus              *bus.Bus
	limiter          valkeylimiter.RateLimiterClient
	store            *settings.Store
	trusted          atomic.Pointer[trustedCache]
	delegatedCheck   atomic.Pointer[func(token string) bool]
	captchaProviders map[string]CaptchaVerifier
	// Where Turnstile tokens are verified; replaced in tests.
	TurnstileURL string
	HTTP         *http.Client
	log          *slog.Logger
}

func New(b *bus.Bus, store *settings.Store) (*Guard, error) {
	g := &Guard{
		bus:          b,
		store:        store,
		TurnstileURL: "https://challenges.cloudflare.com/turnstile/v0/siteverify",
		HTTP:         &http.Client{Timeout: 10 * time.Second, CheckRedirect: outbound.NoRedirect},
		log:          logging.For("guard"),
	}
	g.captchaProviders = map[string]CaptchaVerifier{
		"turnstile": CaptchaVerifierFunc(g.verifyTurnstile),
	}
	if b == nil {
		return g, nil
	}
	limiter, err := valkeylimiter.NewRateLimiter(valkeylimiter.RateLimiterOption{
		ClientBuilder: func(valkey.ClientOption) (valkey.Client, error) { return b.Client, nil },
		KeyPrefix:     b.Key("limit"),
		Limit:         1, Window: time.Minute,
		Algorithm: valkeylimiter.AlgorithmGCRA,
	})
	g.limiter = limiter
	return g, err
}

// SetDelegatedCheck registers a lock-free/cached predicate reporting whether a
// bearer token belongs to a verified delegated service client eligible for
// DelegatedCredentialRequests. Never call the database inside fn.
func (g *Guard) SetDelegatedCheck(fn func(token string) bool) {
	if fn == nil {
		g.delegatedCheck.Store(nil)
		return
	}
	g.delegatedCheck.Store(&fn)
}

// RegisterCaptcha registers a human-verification provider verifier; called at setup only.
func (g *Guard) RegisterCaptcha(provider string, verifier CaptchaVerifier) {
	if g.captchaProviders == nil {
		g.captchaProviders = map[string]CaptchaVerifier{}
	}
	g.captchaProviders[provider] = verifier
}

func digest(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:12])
}

func tooMany(code, message string, retry time.Duration) *apierr.Error {
	err := apierr.New(http.StatusTooManyRequests, code, "%s", message)
	err.RetryAfter = max(1, int(retry.Round(time.Second).Seconds()))
	return err
}

// Exempt are paths outside the API: probes and metrics.
func exempt(path string) bool {
	return !strings.HasPrefix(path, "/v1/")
}

// Limit refuses a request over the rate of its address or of its token. A
// limiter that cannot be reached limits nothing: it must not take the API down.
func (g *Guard) Limit(r *http.Request, client string) *apierr.Error {
	if (g.limiter == nil && (g.bus == nil || g.bus.Client == nil)) || exempt(r.URL.Path) {
		return nil
	}
	cfg := Section.Of(g.store)
	token, hasToken := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	hasToken = hasToken && token != ""
	isDelegated := false
	if hasToken {
		if fn := g.delegatedCheck.Load(); fn != nil && (*fn)(token) {
			isDelegated = true
		}
	}
	var checks [2]struct {
		scope string
		key   string
		rate  int
	}
	n := 0
	if cfg.AddressRequests > 0 {
		addrRate := cfg.AddressRequests
		if isDelegated && cfg.DelegatedCredentialRequests > addrRate {
			addrRate = cfg.DelegatedCredentialRequests
		}
		checks[n].scope = ScopeAddress
		checks[n].key = "address:" + client
		checks[n].rate = addrRate
		n++
	}
	if hasToken {
		credRate := cfg.CredentialRequests
		if isDelegated && cfg.DelegatedCredentialRequests > 0 {
			credRate = max(credRate, cfg.DelegatedCredentialRequests)
		}
		if credRate > 0 {
			checks[n].scope = ScopeCredential
			checks[n].key = "token:" + digest(token)
			checks[n].rate = credRate
			n++
		}
	}
	if n == 0 {
		return nil
	}
	// A limiter slower than this is as good as away.
	ctx, cancel := context.WithTimeout(r.Context(), 50*time.Millisecond)
	defer cancel()
	if g.bus != nil && g.bus.Client != nil {
		keys := make([]string, n)
		args := make([]string, 1+n)
		args[0] = strconv.FormatInt(time.Minute.Milliseconds(), 10)
		for i := range n {
			keys[i] = g.bus.Key("limit", "gcra", checks[i].key)
			args[i+1] = strconv.Itoa(checks[i].rate)
		}
		vals, err := limitGCRA.Exec(ctx, g.bus.Client, keys, args).AsIntSlice()
		if err != nil || len(vals) < 3 {
			recordRateLimit(checks[0].scope, ReasonUnavailable)
			g.log.ErrorContext(r.Context(), "rate limiter unavailable", "error", err)
			return nil
		}
		if vals[0] == 0 {
			idx := int(vals[1]) - 1
			scope := checks[0].scope
			if idx >= 0 && idx < n {
				scope = checks[idx].scope
			}
			recordRateLimit(scope, ReasonRateLimit)
			return tooMany("too_many_requests", "too many requests; slow down", time.Duration(vals[2])*time.Millisecond)
		}
		return nil
	}
	for i := range n {
		result, err := g.limiter.Allow(ctx, checks[i].key, valkeylimiter.WithCustomRateLimit(checks[i].rate, time.Minute),
			valkeylimiter.WithAlgorithm(valkeylimiter.AlgorithmGCRA))
		if err != nil {
			recordRateLimit(checks[i].scope, ReasonUnavailable)
			g.log.ErrorContext(r.Context(), "rate limiter unavailable", "error", err)
			return nil
		}
		if !result.Allowed {
			recordRateLimit(checks[i].scope, ReasonRateLimit)
			return tooMany("too_many_requests", "too many requests; slow down", result.RetryAfter)
		}
	}
	return nil
}

// Attempts guards the passwords and codes of an account being guessed from
// an address.
type Attempts struct {
	g       *Guard
	account string
	address string
}

// Attempt names who is guessing; account is the username.
func (g *Guard) Attempt(account, address string) Attempts {
	return Attempts{g: g, account: "account:" + digest(strings.ToLower(account)), address: "failures:" + address}
}

func (a Attempts) options() (account, address, algorithm valkeylimiter.RateLimitOption) {
	cfg := Section.Of(a.g.store)
	window := time.Duration(cfg.FailureWindowS) * time.Second
	return valkeylimiter.WithCustomRateLimit(cfg.AccountFailures, window),
		valkeylimiter.WithCustomRateLimit(cfg.AddressFailures, window),
		valkeylimiter.WithAlgorithm(valkeylimiter.AlgorithmGCRA)
}

// Verdict is whether a guess may go ahead.
type Verdict struct {
	// The account has guessed too often: it may go ahead only after a
	// challenge, or once Wait has passed.
	Busy bool
	Wait time.Duration
}

// Take reserves one guess for the account before it is checked, so that
// concurrent guesses cannot all slip under the limit; a success gives the
// account its guesses back. An address that failed too often must wait.
func (a Attempts) Take(ctx context.Context) (Verdict, error) {
	if a.g.limiter == nil {
		return Verdict{}, nil
	}
	account, address, algorithm := a.options()
	byAddress, err := a.g.limiter.Check(ctx, a.address, address, algorithm)
	if err != nil {
		return Verdict{}, err
	}
	if !byAddress.Allowed {
		return Verdict{}, tooMany("too_many_attempts", "too many failed attempts from this address", byAddress.RetryAfter)
	}
	byAccount, err := a.g.limiter.Allow(ctx, a.account, account, algorithm)
	return Verdict{Busy: !byAccount.Allowed, Wait: byAccount.RetryAfter}, err
}

// Refuse is the error for a busy account that is not offered a challenge.
func (v Verdict) Refuse() error {
	return tooMany("too_many_attempts", "too many failed attempts for this account", v.Wait)
}

// Failed counts a wrong guess against the address; the account's was taken.
func (a Attempts) Failed(ctx context.Context) error {
	if a.g.limiter == nil {
		return nil
	}
	_, address, algorithm := a.options()
	_, err := a.g.limiter.Allow(ctx, a.address, address, algorithm)
	return err
}

// Succeeded gives the account its guesses back; the address keeps its failures.
func (a Attempts) Succeeded(ctx context.Context) error {
	if a.g.limiter == nil {
		return nil
	}
	return a.g.limiter.Reset(ctx, a.account)
}

// Guess makes one guess of an account's secret: it is refused while the
// account or the address has failed too often, a right guess gives the
// account its guesses back and a wrong one counts against the address.
func (g *Guard) Guess(ctx context.Context, account, address string, guess func() (bool, error)) (bool, error) {
	attempts := g.Attempt(account, address)
	verdict, err := attempts.Take(ctx)
	if err != nil {
		return false, err
	}
	if verdict.Busy {
		return false, verdict.Refuse()
	}
	right, err := guess()
	if err != nil {
		return false, err
	}
	if right {
		return true, attempts.Succeeded(ctx)
	}
	return false, attempts.Failed(ctx)
}

// Forgive forgets the failures of an account, e.g. when an administrator
// unblocks it.
func (g *Guard) Forgive(ctx context.Context, account string) error {
	return g.Attempt(account, "").Succeeded(ctx)
}

// Busy tells whether an account has failed often enough to wait or be challenged.
func (g *Guard) Busy(ctx context.Context, account string) (bool, error) {
	if g.limiter == nil {
		return false, nil
	}
	a := g.Attempt(account, "")
	limit, _, algorithm := a.options()
	result, err := g.limiter.Check(ctx, a.account, limit, algorithm)
	return err == nil && !result.Allowed, err
}

// Challenge checks a human-verification token solved for action using the
// configured provider. An unreachable verifier refuses the attempt: a
// challenge that cannot be checked was not passed.
func (g *Guard) Challenge(ctx context.Context, token, address, action string) error {
	if token == "" {
		return apierr.BadRequest("captcha_required", "solve the challenge first")
	}
	cfg := Section.Of(g.store).Captcha
	verifier, ok := g.captchaProviders[cfg.Provider]
	if !ok {
		g.log.WarnContext(ctx, "captcha provider unavailable", "provider", cfg.Provider)
		return apierr.New(http.StatusServiceUnavailable, "captcha_unavailable", "the challenge cannot be checked now; try again later")
	}
	return verifier.Verify(ctx, cfg, token, address, action)
}

func (g *Guard) verifyTurnstile(ctx context.Context, cfg Captcha, token, address, action string) error {
	form := url.Values{
		"secret":   {string(cfg.Turnstile.SecretKey)},
		"response": {token},
		"remoteip": {address},
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, g.TurnstileURL, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	unavailable := apierr.New(http.StatusServiceUnavailable, "captcha_unavailable", "the challenge cannot be checked now; try again later")
	response, err := g.HTTP.Do(request)
	if err != nil {
		g.log.WarnContext(ctx, "turnstile unreachable", "error", err)
		return unavailable
	}
	defer func() { _ = response.Body.Close() }()
	var outcome struct {
		Success bool     `json:"success"`
		Action  string   `json:"action"`
		Codes   []string `json:"error-codes"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 64<<10)).Decode(&outcome); err != nil || response.StatusCode != http.StatusOK {
		g.log.WarnContext(ctx, "turnstile answered unexpectedly", "status", response.StatusCode, "error", err)
		return unavailable
	}
	// Cloudflare's testing keys answer without an action.
	if !outcome.Success || outcome.Action != "" && outcome.Action != action {
		return apierr.BadRequest("captcha_invalid", "the challenge was not passed; solve it again")
	}
	return nil
}
