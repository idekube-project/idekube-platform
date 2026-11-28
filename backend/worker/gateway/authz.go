package gateway

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	authv3 "github.com/envoyproxy/go-control-plane/envoy/service/auth/v3"
	typev3 "github.com/envoyproxy/go-control-plane/envoy/type/v3"
	"github.com/prometheus/client_golang/prometheus"
	"golang.org/x/sync/singleflight"
	"golang.org/x/time/rate"
	"google.golang.org/genproto/googleapis/rpc/status"
	"google.golang.org/grpc/codes"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/worker"
)

const (
	// TokenHeader carries a workspace token from the platform's UI; it is
	// removed before the request reaches the workspace.
	TokenHeader = "x-idekube-token"
	// How long a decision stands: revoking access takes up to this long.
	allowedFor = time.Minute
	deniedFor  = 10 * time.Second
	// While the control plane does not answer, e.g. as it is upgraded, an
	// allowed decision stands this long still: what was let in a moment ago
	// is not cut off, and nothing new is let in.
	staleFor = 15 * time.Minute
	// Each decision the control plane makes costs it a query; a client
	// repeatedly presenting unseen credentials for one workspace is held back.
	// Bucketed by (clientIP, workspaceID) so many users behind one NAT opening
	// distinct workspaces do not interfere with one another.
	missesPerSecond   = 20
	missBurst         = 60
	maxMissEntries    = 20000
	maxDecidedEntries = 50000
	askTimeout        = 10 * time.Second
)

// decisionKey is a fixed-size SHA-256 digest of (workspace, ticket, session, token)
// so oversized credentials cannot bloat the authz cache.
type decisionKey [sha256.Size]byte

func decisionHash(in *workerv1.Authorize) decisionKey {
	h := sha256.New()
	var n [8]byte
	for _, s := range []string{in.Workspace, in.Ticket, in.Session, in.Token} {
		binary.BigEndian.PutUint64(n[:], uint64(len(s)))
		h.Write(n[:])
		h.Write([]byte(s))
	}
	var sum decisionKey
	h.Sum(sum[:0])
	return sum
}

// Asker asks the control plane whether a request may pass. It fails when the
// control plane cannot be reached.
type Asker func(ctx context.Context, in *workerv1.Authorize) (*workerv1.Authorized, error)

type decision struct {
	authorized *workerv1.Authorized
	until      time.Time
	// Until when it still stands when the control plane does not answer.
	stale time.Time
}

// Authorizer answers Envoy's ext_authz checks for the workspaces of a worker.
type Authorizer struct {
	authv3.UnimplementedAuthorizationServer
	ask Asker
	// Proxies between the client and Envoy that set X-Forwarded-For.
	trustedHops    int
	mu             sync.RWMutex
	domain         string
	scheme         string
	externalURL    string
	externalScheme string
	externalHost   string
	running        map[string]bool
	decided        map[decisionKey]decision
	misses         map[string]*rate.Limiter
	lastMissPrune  time.Time
	flight         singleflight.Group
	outcomes       *prometheus.CounterVec
	now            func() time.Time
}

func NewAuthorizer(ask Asker, trustedHops int, registry prometheus.Registerer) *Authorizer {
	outcomes := prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "idekube_gateway_checks_total",
		Help: "Requests the gateway asked about, by outcome and whether a remembered decision answered",
	}, []string{"outcome", "cached"})
	registry.MustRegister(outcomes)
	return &Authorizer{
		ask: ask, trustedHops: trustedHops, running: map[string]bool{},
		decided: map[decisionKey]decision{}, misses: map[string]*rate.Limiter{}, outcomes: outcomes,
		now: time.Now,
	}
}

// Serve sets what the gateway serves: the worker's domain and scheme, where
// the platform is, and the workspaces that run.
func (a *Authorizer) Serve(domain, scheme, externalURL string, routes []Route) {
	running := map[string]bool{}
	for _, r := range routes {
		if r.Ready {
			running[r.ID] = true
		}
	}
	external := strings.TrimRight(externalURL, "/")
	var externalScheme, externalHost string
	if u, err := url.Parse(external); err == nil {
		externalScheme, externalHost = strings.ToLower(u.Scheme), u.Host
	}
	workspaceScheme := firstScheme(scheme)
	a.mu.Lock()
	defer a.mu.Unlock()
	a.domain, a.scheme, a.externalURL, a.externalScheme, a.externalHost, a.running = domain, workspaceScheme, external, externalScheme, externalHost, running
}

// Forget drops expired decisions and idle limiters; call it now and then.
func (a *Authorizer) Forget(now time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for key, d := range a.decided {
		if now.After(d.until) && now.After(d.stale) {
			delete(a.decided, key)
		}
	}
	for address, limiter := range a.misses {
		if limiter.TokensAt(now) >= missBurst {
			delete(a.misses, address)
		}
	}
}

func (a *Authorizer) Check(ctx context.Context, req *authv3.CheckRequest) (*authv3.CheckResponse, error) {
	response, outcome, cached := a.check(ctx, req)
	a.outcomes.WithLabelValues(outcome, strconv.FormatBool(cached)).Inc()
	return response, nil
}

// check answers a request, and says why: the outcome and whether a
// remembered decision answered it.
func (a *Authorizer) check(ctx context.Context, req *authv3.CheckRequest) (*authv3.CheckResponse, string, bool) {
	request := req.GetAttributes().GetRequest().GetHttp()
	headers := request.GetHeaders()
	rawHost := strings.ToLower(request.GetHost())
	host, _, _ := strings.Cut(rawHost, ":")
	a.mu.RLock()
	domain, workspaceScheme, external, externalScheme, externalHost := a.domain, a.scheme, a.externalURL, a.externalScheme, a.externalHost
	id, ok := strings.CutSuffix(host, "."+domain)
	running := a.running[id]
	a.mu.RUnlock()
	if !ok || domain == "" || id == "" || strings.Contains(id, ".") {
		return deny(http.StatusNotFound, nil), "unknown_host", false
	}
	signin := external + "/workspaces/" + id + "/open?rd=" + url.QueryEscape(request.GetPath())
	if !running {
		// The platform shows why, and offers to start it.
		return deny(http.StatusFound, location(signin)), "not_running", false
	}
	method := request.GetMethod()
	if method == "" {
		method = headers[":method"]
	}
	if foreign(method, request.GetScheme(), headers, request.GetPath(), rawHost, workspaceScheme, externalScheme, externalHost) {
		return deny(http.StatusForbidden, nil), "foreign_origin", false
	}
	rawCookie := headers["cookie"]
	in := &workerv1.Authorize{
		Workspace: id, Ticket: ticket(request.GetPath()), Session: cookie(rawCookie, worker.SessionCookie),
		Token: headers[TokenHeader],
	}
	if in.Ticket == "" && in.Session == "" && in.Token == "" {
		return refuse(headers, signin), "no_credential", false
	}
	key := decisionHash(in)
	now := a.now()
	a.mu.RLock()
	known, ok := a.decided[key]
	a.mu.RUnlock()
	cached := ok && !now.After(known.until)
	if !cached {
		if !a.allowMiss(client(headers["x-forwarded-for"], a.trustedHops), id, now) {
			return deny(http.StatusTooManyRequests, nil), "limited", false
		}
		authorized, answered := a.decide(ctx, string(key[:]), in)
		switch {
		case !answered && ok && known.authorized.Allowed && now.Before(known.stale):
			return a.allow(in, known, rawCookie), "stale", true
		case !answered:
			// Unanswered, which is not remembered: the next request asks again.
			return deny(http.StatusServiceUnavailable, nil), "unavailable", false
		}
		known = decision{authorized: authorized, until: now.Add(deniedFor)}
		if authorized.Allowed {
			known.until, known.stale = now.Add(allowedFor), now.Add(staleFor)
			// What the credential no longer admits, no remembered decision does.
			if authorized.ExpiresAt != 0 {
				expires := time.UnixMilli(authorized.ExpiresAt)
				known.until, known.stale = earliest(known.until, expires), earliest(known.stale, expires)
			}
		}
		a.storeDecision(key, known, now)
	}
	if !known.authorized.Allowed {
		return refuse(headers, signin), "denied", cached
	}
	return a.allow(in, known, rawCookie), "allowed", cached
}

func (a *Authorizer) storeDecision(key decisionKey, known decision, now time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, exists := a.decided[key]; !exists && len(a.decided) >= maxDecidedEntries {
		for k, d := range a.decided {
			if now.After(d.until) && now.After(d.stale) {
				delete(a.decided, k)
			}
		}
		target := maxDecidedEntries - maxDecidedEntries/10
		if len(a.decided) >= maxDecidedEntries {
			for k, d := range a.decided {
				if !d.authorized.GetAllowed() {
					delete(a.decided, k)
					if len(a.decided) <= target {
						break
					}
				}
			}
		}
		if len(a.decided) >= maxDecidedEntries {
			for k := range a.decided {
				delete(a.decided, k)
				if len(a.decided) <= target {
					break
				}
			}
		}
	}
	a.decided[key] = known
}

// allow lets a request through, setting the session cookie a ticket traded for
// and stripping IDEKube session cookies from the upstream Cookie header so
// malicious code inside the workspace cannot steal a visitor's session JWT.
func (a *Authorizer) allow(in *workerv1.Authorize, known decision, rawCookie string) *authv3.CheckResponse {
	remove := []string{TokenHeader}
	var setHeaders []*corev3.HeaderValueOption
	if cleaned, stripped := stripCookies(rawCookie, worker.SessionCookie, "idekube_session"); stripped {
		if cleaned == "" {
			remove = append(remove, "cookie")
		} else {
			setHeaders = append(setHeaders, &corev3.HeaderValueOption{
				Header:       &corev3.HeaderValue{Key: "cookie", Value: cleaned},
				AppendAction: corev3.HeaderValueOption_OVERWRITE_IF_EXISTS_OR_ADD,
			})
		}
	}
	ok200 := &authv3.OkHttpResponse{
		HeadersToRemove: remove,
		Headers:         setHeaders,
	}
	if c := known.authorized.SetCookie; c != "" && in.Ticket != "" {
		ok200.ResponseHeadersToAdd = []*corev3.HeaderValueOption{{
			Header:       &corev3.HeaderValue{Key: "set-cookie", Value: c},
			AppendAction: corev3.HeaderValueOption_APPEND_IF_EXISTS_OR_ADD,
		}}
	}
	return &authv3.CheckResponse{
		Status:       &status.Status{Code: int32(codes.OK)},
		HttpResponse: &authv3.CheckResponse_OkResponse{OkResponse: ok200},
	}
}

func stripCookies(header string, drop ...string) (string, bool) {
	if header == "" {
		return "", false
	}
	var kept []string
	stripped := false
	for part := range strings.SplitSeq(header, ";") {
		trimmed := strings.TrimSpace(part)
		if trimmed == "" {
			continue
		}
		k, _, ok := strings.Cut(trimmed, "=")
		if ok && slices.Contains(drop, strings.TrimSpace(k)) {
			stripped = true
			continue
		}
		kept = append(kept, trimmed)
	}
	if !stripped {
		return header, false
	}
	return strings.Join(kept, "; "), true
}

func isStateChanging(method string) bool {
	switch strings.ToUpper(method) {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	}
	return false
}

// foreign tells a request a page of another site made in a user's browser,
// which carries the user's cookie for the workspace: every workspace is a
// host of one domain, and so of one site to the browser. Sidecar routes,
// WebSocket upgrades, and state-changing HTTP methods on any workspace route
// require a matching scheme+host Origin (the workspace itself or the platform);
// a request without an Origin is not a cross-origin browser request.
func foreign(method, reqScheme string, headers map[string]string, path, rawHost, workspaceScheme, externalScheme, externalHost string) bool {
	origin := headers["origin"]
	if origin == "" {
		return false
	}
	if !strings.HasPrefix(path, sidecarPrefix) && headers["upgrade"] == "" && !isStateChanging(method) {
		return false
	}
	from, err := url.Parse(origin)
	if err != nil || from.Host == "" {
		return true
	}
	fromScheme := strings.ToLower(from.Scheme)
	if fromScheme != "http" && fromScheme != "https" {
		return true
	}
	observedScheme := firstScheme(headers["x-forwarded-proto"], reqScheme, headers[":scheme"])
	expectedScheme := firstScheme(workspaceScheme, observedScheme, externalScheme)
	if observedScheme == "https" {
		expectedScheme = "https"
	}
	sameWorkspace := (expectedScheme == "" || fromScheme == expectedScheme) &&
		canonicalHostPort(fromScheme, from.Host) == canonicalHostPort(expectedScheme, rawHost)
	samePlatform := externalHost != "" &&
		(externalScheme == "" || fromScheme == externalScheme) &&
		canonicalHostPort(fromScheme, from.Host) == canonicalHostPort(externalScheme, externalHost)
	return !sameWorkspace && !samePlatform
}

func firstScheme(candidates ...string) string {
	for _, c := range candidates {
		c, _, _ = strings.Cut(c, ",")
		c = strings.ToLower(strings.TrimSpace(c))
		if c == "http" || c == "https" {
			return c
		}
	}
	return ""
}

func canonicalHostPort(scheme, rawHost string) string {
	h := strings.ToLower(strings.TrimSpace(rawHost))
	host, port, err := net.SplitHostPort(h)
	if err != nil {
		return h
	}
	if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") || port == "" {
		return host
	}
	return net.JoinHostPort(host, port)
}

// decide asks the control plane, once for every request waiting on the same
// credentials; it fails when the control plane does not answer.
func (a *Authorizer) decide(ctx context.Context, key string, in *workerv1.Authorize) (*workerv1.Authorized, bool) {
	asked, err, _ := a.flight.Do(key, func() (any, error) {
		ctx, cancel := context.WithTimeout(ctx, askTimeout)
		defer cancel()
		return a.ask(ctx, in)
	})
	authorized, _ := asked.(*workerv1.Authorized)
	return authorized, err == nil && authorized != nil
}

func missKey(address, workspace string) string {
	return address + "\x00" + workspace
}

func (a *Authorizer) allowMiss(address, workspace string, now time.Time) bool {
	bucket := missKey(address, workspace)
	a.mu.RLock()
	limiter, ok := a.misses[bucket]
	a.mu.RUnlock()
	if ok {
		return limiter.AllowN(now, 1)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if limiter, ok := a.misses[bucket]; ok {
		return limiter.AllowN(now, 1)
	}
	if len(a.misses) >= maxMissEntries {
		if now.Sub(a.lastMissPrune) >= time.Second {
			a.lastMissPrune = now
			for addr, l := range a.misses {
				if l.TokensAt(now) >= missBurst {
					delete(a.misses, addr)
				}
			}
		}
		if len(a.misses) >= maxMissEntries {
			return false
		}
	}
	limiter = rate.NewLimiter(missesPerSecond, missBurst)
	a.misses[bucket] = limiter
	return limiter.AllowN(now, 1)
}

// refuse sends a browser to sign in, and answers anything else with 401.
func refuse(headers map[string]string, signin string) *authv3.CheckResponse {
	if strings.Contains(headers["accept"], "text/html") {
		return deny(http.StatusFound, location(signin))
	}
	return deny(http.StatusUnauthorized, nil)
}

func location(to string) []*corev3.HeaderValueOption {
	return []*corev3.HeaderValueOption{{Header: &corev3.HeaderValue{Key: "location", Value: to}}}
}

func deny(code int, headers []*corev3.HeaderValueOption) *authv3.CheckResponse {
	return &authv3.CheckResponse{
		Status: &status.Status{Code: int32(codes.PermissionDenied)},
		HttpResponse: &authv3.CheckResponse_DeniedResponse{DeniedResponse: &authv3.DeniedHttpResponse{
			Status: &typev3.HttpStatus{Code: typev3.StatusCode(code)}, Headers: headers,
		}},
	}
}

func ticket(path string) string {
	_, query, ok := strings.Cut(path, "?")
	if !ok || !strings.Contains(query, worker.TicketParam) {
		return ""
	}
	values, _ := url.ParseQuery(query)
	return values.Get(worker.TicketParam)
}

func cookie(header, name string) string {
	for part := range strings.SplitSeq(header, ";") {
		k, v, ok := strings.Cut(part, "=")
		if !ok || strings.TrimSpace(k) != name {
			continue
		}
		v = strings.TrimSpace(v)
		if len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"' {
			v = v[1 : len(v)-1]
		}
		return v
	}
	return ""
}

// client is the address of whoever sent the request: Envoy appended the
// address it was connected from to X-Forwarded-For, and the trusted proxies
// before it each appended theirs.
func client(forwarded string, trustedHops int) string {
	hops := strings.Split(forwarded, ",")
	return strings.TrimSpace(hops[max(0, len(hops)-1-trustedHops)])
}

func earliest(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}
