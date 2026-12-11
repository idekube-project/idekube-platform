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
	"sync/atomic"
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
	missesPerSecond        = 20
	missBurst              = 60
	maxMissEntries         = 20000
	maxDecidedEntries      = 50000
	authzShards            = 64
	maxDecidedPerShard     = maxDecidedEntries / authzShards
	maxMissEntriesPerShard = maxMissEntries / authzShards
	askTimeout             = 10 * time.Second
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

type decisionState uint8

const (
	decisionExpired decisionState = iota
	decisionFreshAllowed
	decisionStaleAllowed
	decisionFreshDenied
)

type decision struct {
	authorized *workerv1.Authorized
	until      time.Time
	// Until when it still stands when the control plane does not answer.
	stale time.Time
}

func (d decision) state(now time.Time) decisionState {
	if d.authorized == nil {
		return decisionExpired
	}
	if d.authorized.Allowed {
		if !now.After(d.until) {
			return decisionFreshAllowed
		}
		if now.Before(d.stale) {
			return decisionStaleAllowed
		}
		return decisionExpired
	}
	if !now.After(d.until) {
		return decisionFreshDenied
	}
	return decisionExpired
}

type authzState struct {
	domain         string
	scheme         string
	externalURL    string
	externalScheme string
	externalHost   string
	running        map[string]bool
}

type decisionShard struct {
	mu      sync.RWMutex
	entries map[decisionKey]decision
}

type missShard struct {
	mu        sync.RWMutex
	entries   map[string]*rate.Limiter
	lastPrune time.Time
}

func fnvShard(s string) uint32 {
	var h uint32 = 2166136261
	for i := range len(s) {
		h ^= uint32(s[i])
		h *= 16777619
	}
	return h & (authzShards - 1)
}

// Authorizer answers Envoy's ext_authz checks for the workspaces of a worker.
type Authorizer struct {
	authv3.UnimplementedAuthorizationServer
	ask Asker
	// Proxies between the client and Envoy that set X-Forwarded-For.
	trustedHops int
	// Immutable routing/config snapshot swapped atomically by Serve so
	// concurrent ext_authz checks never block on route updates.
	state    atomic.Pointer[authzState]
	decided  [authzShards]decisionShard
	misses   [authzShards]missShard
	flight   singleflight.Group
	outcomes *prometheus.CounterVec
	now      func() time.Time
}

func NewAuthorizer(ask Asker, trustedHops int, registry prometheus.Registerer) *Authorizer {
	outcomes := prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "idekube_gateway_checks_total",
		Help: "Requests the gateway asked about, by outcome and whether a remembered decision answered",
	}, []string{"outcome", "cached"})
	if registry != nil {
		registry.MustRegister(outcomes)
	}
	a := &Authorizer{
		ask: ask, trustedHops: trustedHops, outcomes: outcomes,
		now: time.Now,
	}
	a.state.Store(&authzState{running: map[string]bool{}})
	for i := range authzShards {
		a.decided[i].entries = map[decisionKey]decision{}
		a.misses[i].entries = map[string]*rate.Limiter{}
	}
	return a
}

// Serve sets what the gateway serves: the worker's domain and scheme, where
// the platform is, and the workspaces that run.
func (a *Authorizer) Serve(domain, scheme, externalURL string, routes []Route) {
	running := make(map[string]bool, len(routes))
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
	a.state.Store(&authzState{
		domain:         domain,
		scheme:         firstScheme(scheme),
		externalURL:    external,
		externalScheme: externalScheme,
		externalHost:   externalHost,
		running:        running,
	})
}

// Forget drops expired decisions and idle limiters one shard at a time so
// periodic cleanup never stalls concurrent ext_authz checks globally.
func (a *Authorizer) Forget(now time.Time) {
	for i := range authzShards {
		ds := &a.decided[i]
		ds.mu.Lock()
		for key, d := range ds.entries {
			if d.state(now) == decisionExpired {
				delete(ds.entries, key)
			}
		}
		ds.mu.Unlock()

		ms := &a.misses[i]
		ms.mu.Lock()
		for address, limiter := range ms.entries {
			if limiter.TokensAt(now) >= missBurst {
				delete(ms.entries, address)
			}
		}
		ms.mu.Unlock()
	}
}

func (a *Authorizer) decidedCount() int {
	total := 0
	for i := range authzShards {
		ds := &a.decided[i]
		ds.mu.RLock()
		total += len(ds.entries)
		ds.mu.RUnlock()
	}
	return total
}

func (a *Authorizer) missCount() int {
	total := 0
	for i := range authzShards {
		ms := &a.misses[i]
		ms.mu.RLock()
		total += len(ms.entries)
		ms.mu.RUnlock()
	}
	return total
}

func (a *Authorizer) decisionShard(key decisionKey) *decisionShard {
	return &a.decided[key[0]&(authzShards-1)]
}

func (a *Authorizer) missShard(bucket string) *missShard {
	return &a.misses[fnvShard(bucket)]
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
	st := a.state.Load()
	domain, workspaceScheme, external, externalScheme, externalHost := st.domain, st.scheme, st.externalURL, st.externalScheme, st.externalHost
	id, ok := strings.CutSuffix(host, "."+domain)
	running := st.running[id]
	if !ok || domain == "" || id == "" || strings.Contains(id, ".") {
		return deny(http.StatusNotFound, nil), "unknown_host", false
	}
	rawPath := request.GetPath()
	cleanPath := stripTicket(rawPath)
	signin := external + "/workspaces/" + id + "/open?rd=" + url.QueryEscape(cleanPath)
	if !running {
		// The platform shows why, and offers to start it.
		return deny(http.StatusFound, location(signin)), "not_running", false
	}
	method := request.GetMethod()
	if method == "" {
		method = headers[":method"]
	}
	rawCookie := headers["cookie"]
	tok := ticket(rawPath)
	isPublic := req.GetAttributes().GetContextExtensions()[publicContextKey] == "true" && !strings.HasPrefix(rawPath, sidecarPrefix)
	if isPublic {
		if tok == "" {
			return scrubResponse(rawCookie), "public", false
		}
		// Never forward ?idekube_ticket= to a public workspace path. Exchange it
		// on GET/HEAD so opening a workspace rooted at a public path still mints
		// the session cookie for /.idekube/, then redirect to the clean URL.
		upper := strings.ToUpper(method)
		if (upper == "" || upper == http.MethodGet || upper == http.MethodHead) &&
			a.allowMiss(client(headers["x-forwarded-for"], a.trustedHops), id, a.now()) {
			in := &workerv1.Authorize{Workspace: id, Ticket: tok}
			if authorized, answered := a.askDirect(ctx, in); answered && authorized.Allowed {
				return ticketRedirect(cleanPath, authorized.SetCookie), "allowed", false
			}
		}
		return ticketRedirect(cleanPath, ""), "public", false
	}
	if foreign(method, request.GetScheme(), headers, rawPath, rawHost, workspaceScheme, externalScheme, externalHost) {
		return deny(http.StatusForbidden, nil), "foreign_origin", false
	}
	in := &workerv1.Authorize{
		Workspace: id, Ticket: tok, Session: cookie(rawCookie, worker.SessionCookie),
		Token: headers[TokenHeader],
	}
	if in.Ticket == "" && in.Session == "" && in.Token == "" {
		return refuse(headers, signin), "no_credential", false
	}
	now := a.now()
	if in.Ticket != "" {
		// Tickets are single-use: never read from or write to a.decided, never
		// coalesce via singleflight, and never forward ?idekube_ticket= upstream.
		if !a.allowMiss(client(headers["x-forwarded-for"], a.trustedHops), id, now) {
			return deny(http.StatusTooManyRequests, nil), "limited", false
		}
		authorized, answered := a.askDirect(ctx, in)
		if !answered {
			return deny(http.StatusServiceUnavailable, nil), "unavailable", false
		}
		if !authorized.Allowed {
			return refuse(headers, signin), "denied", false
		}
		return ticketRedirect(cleanPath, authorized.SetCookie), "allowed", false
	}
	key := decisionHash(in)
	shard := a.decisionShard(key)
	shard.mu.RLock()
	known, ok := shard.entries[key]
	shard.mu.RUnlock()
	state := decisionExpired
	if ok {
		state = known.state(now)
	}
	switch state {
	case decisionFreshAllowed:
		return scrubResponse(rawCookie), "allowed", true
	case decisionFreshDenied:
		return refuse(headers, signin), "denied", true
	case decisionStaleAllowed, decisionExpired:
	}
	if !a.allowMiss(client(headers["x-forwarded-for"], a.trustedHops), id, now) {
		return deny(http.StatusTooManyRequests, nil), "limited", false
	}
	authorized, answered := a.decide(ctx, string(key[:]), in)
	if !answered {
		if state == decisionStaleAllowed {
			return scrubResponse(rawCookie), "stale", true
		}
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
	if !known.authorized.Allowed {
		return refuse(headers, signin), "denied", false
	}
	return scrubResponse(rawCookie), "allowed", false
}

func (a *Authorizer) storeDecision(key decisionKey, known decision, now time.Time) {
	shard := a.decisionShard(key)
	shard.mu.Lock()
	defer shard.mu.Unlock()
	if _, exists := shard.entries[key]; !exists && len(shard.entries) >= maxDecidedPerShard {
		for k, d := range shard.entries {
			if d.state(now) == decisionExpired {
				delete(shard.entries, k)
			}
		}
		target := maxDecidedPerShard - max(1, maxDecidedPerShard/10)
		if len(shard.entries) >= maxDecidedPerShard {
			for k, d := range shard.entries {
				if !d.authorized.GetAllowed() {
					delete(shard.entries, k)
					if len(shard.entries) <= target {
						break
					}
				}
			}
		}
		if len(shard.entries) >= maxDecidedPerShard {
			for k := range shard.entries {
				delete(shard.entries, k)
				if len(shard.entries) <= target {
					break
				}
			}
		}
	}
	shard.entries[key] = known
}

// scrubResponse lets a request through while stripping IDEKube session cookies
// and internal token headers so malicious code inside the workspace cannot
// steal a visitor's session JWT or forge internal headers.
func scrubResponse(rawCookie string) *authv3.CheckResponse {
	remove := []string{TokenHeader, SidecarTokenHeader}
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
	return &authv3.CheckResponse{
		Status: &status.Status{Code: int32(codes.OK)},
		HttpResponse: &authv3.CheckResponse_OkResponse{OkResponse: &authv3.OkHttpResponse{
			HeadersToRemove: remove,
			Headers:         setHeaders,
		}},
	}
}

// ticketRedirect sets any exchanged session cookie and redirects the browser
// to the clean same-origin path without forwarding ?idekube_ticket= upstream.
func ticketRedirect(target, setCookie string) *authv3.CheckResponse {
	headers := []*corev3.HeaderValueOption{
		{Header: &corev3.HeaderValue{Key: "location", Value: target}},
		{Header: &corev3.HeaderValue{Key: "cache-control", Value: "no-store"}},
	}
	if setCookie != "" {
		headers = append(headers, &corev3.HeaderValueOption{
			Header:       &corev3.HeaderValue{Key: "set-cookie", Value: setCookie},
			AppendAction: corev3.HeaderValueOption_APPEND_IF_EXISTS_OR_ADD,
		})
	}
	return deny(http.StatusFound, headers)
}

// stripTicket removes all idekube_ticket query parameters and normalizes the
// path to a safe same-origin relative path so Location cannot open-redirect.
func stripTicket(rawPath string) string {
	clean, _, _ := strings.Cut(rawPath, "#")
	pathPart, query, _ := strings.Cut(clean, "?")
	if !strings.HasPrefix(pathPart, "/") || strings.HasPrefix(pathPart, "//") || strings.HasPrefix(pathPart, "/\\") ||
		strings.ContainsAny(pathPart, "\r\n") {
		return "/"
	}
	if query == "" {
		return pathPart
	}
	values, err := url.ParseQuery(query)
	if err == nil && !values.Has(worker.TicketParam) && !strings.ContainsAny(query, "\r\n") {
		return pathPart + "?" + query
	}
	values.Del(worker.TicketParam)
	if encoded := values.Encode(); encoded != "" {
		return pathPart + "?" + encoded
	}
	return pathPart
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

// askDirect asks the control plane without singleflight coalescing, used for
// single-use tickets so concurrent requests cannot share one redemption.
func (a *Authorizer) askDirect(ctx context.Context, in *workerv1.Authorize) (*workerv1.Authorized, bool) {
	ctx, cancel := context.WithTimeout(ctx, askTimeout)
	defer cancel()
	authorized, err := a.ask(ctx, in)
	return authorized, err == nil && authorized != nil
}

func missKey(address, workspace string) string {
	return address + "\x00" + workspace
}

func (a *Authorizer) allowMiss(address, workspace string, now time.Time) bool {
	bucket := missKey(address, workspace)
	shard := a.missShard(bucket)
	shard.mu.RLock()
	limiter, ok := shard.entries[bucket]
	shard.mu.RUnlock()
	if ok {
		return limiter.AllowN(now, 1)
	}
	shard.mu.Lock()
	defer shard.mu.Unlock()
	if limiter, ok := shard.entries[bucket]; ok {
		return limiter.AllowN(now, 1)
	}
	if len(shard.entries) >= maxMissEntriesPerShard {
		if now.Sub(shard.lastPrune) >= time.Second {
			shard.lastPrune = now
			for addr, l := range shard.entries {
				if l.TokensAt(now) >= missBurst {
					delete(shard.entries, addr)
				}
			}
		}
		if len(shard.entries) >= maxMissEntriesPerShard {
			return false
		}
	}
	limiter = rate.NewLimiter(missesPerSecond, missBurst)
	shard.entries[bucket] = limiter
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
