// Package guard defends the API against floods and guessing: it tells the
// client's address behind proxies, limits request rates per address and per
// credential, slows password and code guessing per account and per address,
// and checks Cloudflare Turnstile challenges. Counters live in Valkey, so
// every replica enforces the same limits.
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
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/valkey-io/valkey-go"
	"github.com/valkey-io/valkey-go/valkeylimiter"

	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/bus"
	"github.com/idekube-project/idekube-platform/backend/core/logging"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
)

type Turnstile struct {
	Mode      string          `json:"mode" enum:"off,failures,always" doc:"When password sign-in asks for a challenge: never, after failed attempts, or always."`
	SiteKey   string          `json:"site_key" when:"mode=failures|always"`
	SecretKey settings.Secret `json:"secret_key" when:"mode=failures|always"`
}

type Settings struct {
	TrustedProxies []string `json:"trusted_proxies" advanced:"true" doc:"Networks (CIDR) of the proxies in front of the API; X-Forwarded-For is followed through them to the client."`
	ClientIPHeader string   `json:"client_ip_header" advanced:"true" doc:"Header in which the outermost proxy puts the client's address, e.g. CF-Connecting-IP; empty follows X-Forwarded-For. Set it only if nothing can reach the ingress around that proxy."`
	// Request rates, per minute; 0 does not limit.
	AddressRequests    int `json:"address_requests_per_minute" advanced:"true" minimum:"0" doc:"Requests one client address may make per minute; many people may share an address. 0 does not limit."`
	CredentialRequests int `json:"credential_requests_per_minute" advanced:"true" minimum:"0" doc:"Requests one token may make per minute. 0 does not limit."`
	// Guessing: failed passwords and codes within FailureWindowS.
	AccountFailures int       `json:"account_failures" minimum:"1" doc:"Failed passwords or codes for one account before it needs a challenge, or with Turnstile off waits."`
	AddressFailures int       `json:"address_failures" minimum:"1" doc:"Failed passwords or codes from one address before it waits."`
	FailureWindowS  int       `json:"failure_window_s" unit:"seconds" advanced:"true" minimum:"60" doc:"Failures count for this long; afterwards one more attempt is allowed every window divided by the limit."`
	Turnstile       Turnstile `json:"turnstile"`
}

func (s Settings) Validate() error {
	for _, network := range s.TrustedProxies {
		if _, err := netip.ParsePrefix(network); err != nil {
			return fmt.Errorf("trusted_proxies: %q is not a network such as 10.0.0.0/8", network)
		}
	}
	if s.Turnstile.Mode != "off" && (s.Turnstile.SiteKey == "" || s.Turnstile.SecretKey == "") {
		return errors.New("turnstile: a site key and a secret key are needed unless mode is off")
	}
	return nil
}

var Section = settings.New("security", "Security", func() Settings {
	return Settings{
		// Clusters reach the API through private addresses.
		TrustedProxies:  []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "127.0.0.0/8", "fc00::/7", "::1/128"},
		AddressRequests: 3000, CredentialRequests: 600,
		AccountFailures: 5, AddressFailures: 30, FailureWindowS: 900,
		Turnstile: Turnstile{Mode: "off"},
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

func isTrustedAddr(addr string, trusted []netip.Prefix) bool {
	ip, err := netip.ParseAddr(strings.TrimSpace(addr))
	if err != nil {
		return false
	}
	ip = ip.Unmap()
	for _, prefix := range trusted {
		if prefix.Contains(ip) {
			return true
		}
	}
	return false
}

func clientIPWith(r *http.Request, cfg Settings, trusted []netip.Prefix) string {
	peer, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		peer = r.RemoteAddr
	}
	if !isTrustedAddr(peer, trusted) {
		return peer
	}
	if cfg.ClientIPHeader != "" {
		if client := strings.TrimSpace(r.Header.Get(cfg.ClientIPHeader)); client != "" {
			return client
		}
	}
	values := r.Header.Values("X-Forwarded-For")
	client := peer
	for i := len(values) - 1; i >= 0 && isTrustedAddr(client, trusted); i-- {
		rest := values[i]
		for rest != "" && isTrustedAddr(client, trusted) {
			var part string
			if comma := strings.LastIndexByte(rest, ','); comma >= 0 {
				part, rest = rest[comma+1:], rest[:comma]
			} else {
				part, rest = rest, ""
			}
			if hop := strings.TrimSpace(part); hop != "" {
				client = hop
			}
		}
	}
	return client
}

// Guard holds the counters; without Valkey it limits nothing.
type Guard struct {
	limiter valkeylimiter.RateLimiterClient
	store   *settings.Store
	trusted atomic.Pointer[trustedCache]
	// Where Turnstile tokens are verified; replaced in tests.
	TurnstileURL string
	HTTP         *http.Client
	log          *slog.Logger
}

func New(b *bus.Bus, store *settings.Store) (*Guard, error) {
	g := &Guard{
		store:        store,
		TurnstileURL: "https://challenges.cloudflare.com/turnstile/v0/siteverify",
		HTTP:         &http.Client{Timeout: 10 * time.Second},
		log:          logging.For("guard"),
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
	if g.limiter == nil || exempt(r.URL.Path) {
		return nil
	}
	cfg := Section.Of(g.store)
	var checks [2]struct {
		key  string
		rate int
	}
	n := 0
	if cfg.AddressRequests > 0 {
		checks[n].key = "address:" + client
		checks[n].rate = cfg.AddressRequests
		n++
	}
	if cfg.CredentialRequests > 0 {
		if token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok && token != "" {
			checks[n].key = "token:" + digest(token)
			checks[n].rate = cfg.CredentialRequests
			n++
		}
	}
	if n == 0 {
		return nil
	}
	// A limiter slower than this is as good as away.
	ctx, cancel := context.WithTimeout(r.Context(), 50*time.Millisecond)
	defer cancel()
	for i := range n {
		result, err := g.limiter.Allow(ctx, checks[i].key, valkeylimiter.WithCustomRateLimit(checks[i].rate, time.Minute),
			valkeylimiter.WithAlgorithm(valkeylimiter.AlgorithmGCRA))
		if err != nil {
			g.log.ErrorContext(r.Context(), "rate limiter unavailable", "error", err)
			return nil
		}
		if !result.Allowed {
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

// Challenge checks a Cloudflare Turnstile token solved for action. Turnstile
// being unreachable refuses the attempt: a challenge that cannot be checked
// was not passed.
func (g *Guard) Challenge(ctx context.Context, token, address, action string) error {
	if token == "" {
		return apierr.BadRequest("captcha_required", "solve the challenge first")
	}
	form := url.Values{
		"secret":   {string(Section.Of(g.store).Turnstile.SecretKey)},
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
