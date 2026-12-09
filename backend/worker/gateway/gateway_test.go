package gateway

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"golang.org/x/time/rate"

	clusterv3 "github.com/envoyproxy/go-control-plane/envoy/config/cluster/v3"
	routev3 "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	extauthzv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/ext_authz/v3"
	authv3 "github.com/envoyproxy/go-control-plane/envoy/service/auth/v3"
	"github.com/envoyproxy/go-control-plane/pkg/resource/v3"
	"google.golang.org/grpc/codes"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
)

var running = Route{
	ID: "abc", Host: "abc.ws.example.org", Address: "10.0.0.7", Ready: true, Port: 80, AccessToken: "t0ken",
	PublicPaths: []string{"/ssh/", "/pub"},
}

func TestARunningWorkspaceIsRoutedWithItsToken(t *testing.T) {
	starting := Route{ID: "def", Host: "def.ws.example.org", Address: "10.0.0.8", Port: 80}
	snapshot, err := Snapshot([]Route{starting, running}, "https://idekube.example.org")
	if err != nil {
		t.Fatal(err)
	}
	again, _ := Snapshot([]Route{running, starting}, "https://idekube.example.org")
	if snapshot.GetVersion(resource.RouteType) != again.GetVersion(resource.RouteType) {
		t.Error("the same routes in another order are another snapshot")
	}
	clusters := snapshot.GetResources(resource.ClusterType)
	if len(clusters) != 2 || clusters[ClusterName("abc")].(*clusterv3.Cluster) == nil || clusters[SidecarCluster("abc")] == nil {
		t.Fatalf("got clusters %v", clusters)
	}
	config := snapshot.GetResources(resource.RouteType)[RouteConfig].(*routev3.RouteConfiguration)
	if !config.IgnorePortInHostMatching {
		t.Error("RouteConfiguration must set IgnorePortInHostMatching so non-default ports preserve :authority")
	}
	if len(config.VirtualHosts) != 2 || config.VirtualHosts[1].Domains[0] != "*" {
		t.Fatalf("only the running workspace has a host, then the fallback: %v", config.VirtualHosts)
	}
	host := config.VirtualHosts[0]
	if host.RequestHeadersToAdd[0].Header.Value != "t0ken" {
		t.Error("the access token is not added")
	}
	if !slices.Contains(host.RequestHeadersToRemove, TokenHeader) || !slices.Contains(host.RequestHeadersToRemove, SidecarTokenHeader) {
		t.Errorf("virtual host must remove internal token headers, got %v", host.RequestHeadersToRemove)
	}
	var public []string
	for _, route := range host.Routes {
		if prefix := route.Match.GetPathSeparatedPrefix(); prefix != "" {
			cfg := route.TypedPerFilterConfig[extAuthz]
			if cfg == nil {
				t.Errorf("%s is public but missing ext_authz per-route config", prefix)
				continue
			}
			var perRoute extauthzv3.ExtAuthzPerRoute
			if err := cfg.UnmarshalTo(&perRoute); err != nil {
				t.Fatalf("unmarshal ext_authz per-route config on %s: %v", prefix, err)
			}
			if perRoute.GetDisabled() {
				t.Errorf("%s disables ext_authz instead of scrubbing cookies/headers", prefix)
			}
			if perRoute.GetCheckSettings().GetContextExtensions()[publicContextKey] != "true" {
				t.Errorf("%s missing public context extension: %+v", prefix, &perRoute)
			}
			public = append(public, prefix)
		}
	}
	// Whole segments only: /pub does not open /public.
	if strings.Join(public, ",") != "/ssh,/pub" {
		t.Errorf("got public prefixes %v", public)
	}
	// CORS must remain scoped strictly to the /.idekube/ sidecar route so
	// Envoy's pre-ext_authz CORS filter never intercepts OPTIONS preflights on
	// workspace app routes, public paths, or elsewhere 404 fallback.
	if config.TypedPerFilterConfig[corsFilter] != nil {
		t.Error("RouteConfiguration must not set global CORS policy")
	}
	// The sidecar first, which the platform's pages may call.
	if host.Routes[0].Match.GetPrefix() != "/.idekube/" || host.Routes[0].TypedPerFilterConfig[corsFilter] == nil {
		t.Errorf("got %v", host.Routes[0])
	}
	last := host.Routes[len(host.Routes)-1]
	if last.Match.GetPrefix() != "/" || last.TypedPerFilterConfig[extAuthz] != nil {
		t.Error("everything else is authorized")
	}
}

func check(host, path string, headers map[string]string) *authv3.CheckRequest {
	if headers == nil {
		headers = map[string]string{}
	}
	return &authv3.CheckRequest{Attributes: &authv3.AttributeContext{Request: &authv3.AttributeContext_Request{
		Http: &authv3.AttributeContext_HttpRequest{Host: host, Path: path, Headers: headers},
	}}}
}

type answer struct {
	asked     atomic.Int32
	allowed   bool
	err       error
	setCookie string
	expires   time.Time
}

func (a *answer) ask(_ context.Context, in *workerv1.Authorize) (*workerv1.Authorized, error) {
	a.asked.Add(1)
	if a.err != nil {
		return nil, a.err
	}
	out := &workerv1.Authorized{Allowed: a.allowed && (in.Ticket == "good" || in.Session == "good")}
	if out.Allowed && in.Ticket != "" {
		out.SetCookie = a.setCookie
	}
	if out.Allowed && !a.expires.IsZero() {
		out.ExpiresAt = a.expires.UnixMilli()
	}
	return out, nil
}

func authorizer(a *answer) *Authorizer {
	authz := NewAuthorizer(a.ask, 1, prometheus.NewRegistry())
	authz.Serve("ws.example.org", "https", "https://idekube.example.org/", []Route{running})
	return authz
}

func outcome(t *testing.T, response *authv3.CheckResponse) (int, string) {
	t.Helper()
	if response.Status.Code == int32(codes.OK) {
		return 200, ""
	}
	denied := response.GetDeniedResponse()
	location := ""
	for _, h := range denied.Headers {
		if h.Header.Key == "location" {
			location = h.Header.Value
		}
	}
	return int(denied.Status.Code), location
}

func TestRequestsAreSentToSignInOrRefused(t *testing.T) {
	a := &answer{allowed: true}
	authz := authorizer(a)
	ctx := t.Context()
	html := map[string]string{"accept": "text/html,*/*"}

	got := func(host, path string, headers map[string]string) (int, string) {
		response, err := authz.Check(ctx, check(host, path, headers))
		if err != nil {
			t.Fatal(err)
		}
		return outcome(t, response)
	}
	if code, _ := got("abc.elsewhere.org", "/", html); code != 404 {
		t.Errorf("a host of another domain: got %d", code)
	}
	if code, location := got("zzz.ws.example.org:443", "/coder/?a=b", html); code != 302 ||
		location != "https://idekube.example.org/workspaces/zzz/open?rd=%2Fcoder%2F%3Fa%3Db" {
		t.Errorf("a workspace that does not run: got %d %s", code, location)
	}
	if code, location := got("abc.ws.example.org", "/coder/?folder=/x", html); code != 302 ||
		location != "https://idekube.example.org/workspaces/abc/open?rd=%2Fcoder%2F%3Ffolder%3D%2Fx" {
		t.Errorf("a page without credentials signs in: got %d %s", code, location)
	}
	if code, _ := got("abc.ws.example.org", "/api", nil); code != 401 {
		t.Errorf("anything else is refused: got %d", code)
	}
	if a.asked.Load() != 0 {
		t.Error("the control plane was asked without credentials")
	}
}

func TestAnyCredentialAdmitsAndDecisionsAreCached(t *testing.T) {
	a := &answer{allowed: true, setCookie: "idekube_ws=s; Path=/"}
	authz := authorizer(a)
	ctx := t.Context()
	// A ticket exchange redirects to the stripped path with Set-Cookie rather
	// than forwarding ?idekube_ticket= upstream.
	response, err := authz.Check(ctx, check("abc.ws.example.org", "/?idekube_ticket=good",
		map[string]string{"cookie": "idekube_ws=stale", TokenHeader: "x"}))
	if err != nil {
		t.Fatal(err)
	}
	code, loc := outcome(t, response)
	if code != 302 || loc != "/" {
		t.Fatalf("ticket exchange got code=%d location=%q, want 302 /", code, loc)
	}
	var setCookie, cacheControl string
	for _, h := range response.GetDeniedResponse().GetHeaders() {
		switch h.GetHeader().GetKey() {
		case "set-cookie":
			setCookie = h.GetHeader().GetValue()
		case "cache-control":
			cacheControl = h.GetHeader().GetValue()
		}
	}
	if setCookie != "idekube_ws=s; Path=/" || cacheControl != "no-store" {
		t.Fatalf("ticket exchange headers: set-cookie=%q cache-control=%q", setCookie, cacheControl)
	}
	for range 3 {
		response, _ = authz.Check(ctx, check("abc.ws.example.org", "/x", map[string]string{"cookie": "idekube_ws=good"}))
		if code, _ := outcome(t, response); code != 200 {
			t.Fatalf("got %d", code)
		}
		if !slices.Contains(response.GetOkResponse().GetHeadersToRemove(), TokenHeader) ||
			!slices.Contains(response.GetOkResponse().GetHeadersToRemove(), SidecarTokenHeader) {
			t.Fatalf("ok response missing internal header removals: %+v", response.GetOkResponse())
		}
	}
	if a.asked.Load() != 2 {
		t.Errorf("asked %d times, want once per credential", a.asked.Load())
	}
}

func TestTheControlPlaneOutOfReachDeniesWithoutRemembering(t *testing.T) {
	a := &answer{err: errors.New("down")}
	authz := authorizer(a)
	request := check("abc.ws.example.org", "/", map[string]string{"cookie": "idekube_ws=good"})
	response, _ := authz.Check(t.Context(), request)
	if code, _ := outcome(t, response); code != 503 {
		t.Fatalf("got %d", code)
	}
	a.err, a.allowed = nil, true
	response, _ = authz.Check(t.Context(), request)
	if code, _ := outcome(t, response); code != 200 {
		t.Fatalf("got %d once it is back", code)
	}

	// Out of reach again, e.g. as it is upgraded: what it allowed a moment
	// ago stands for a while, past its usual minute, but no longer.
	a.err = errors.New("down")
	age := func(by time.Duration) {
		for i := range authzShards {
			s := &authz.decided[i]
			s.mu.Lock()
			for key, d := range s.entries {
				d.until, d.stale = d.until.Add(-by), d.stale.Add(-by)
				s.entries[key] = d
			}
			s.mu.Unlock()
		}
	}
	age(2 * allowedFor)
	response, _ = authz.Check(t.Context(), request)
	if code, _ := outcome(t, response); code != 200 {
		t.Fatalf("got %d for a session allowed a moment ago", code)
	}
	age(staleFor)
	response, _ = authz.Check(t.Context(), request)
	if code, _ := outcome(t, response); code != 503 {
		t.Fatalf("got %d for a session allowed long ago", code)
	}
}

func TestNoDecisionOutlivesItsCredential(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	a := &answer{allowed: true, expires: now.Add(time.Second)}
	authz := authorizer(a)
	authz.now = func() time.Time { return now }
	request := check("abc.ws.example.org", "/", map[string]string{"cookie": "idekube_ws=good"})
	if response, _ := authz.Check(t.Context(), request); response.GetOkResponse() == nil {
		t.Fatalf("got %v", response)
	}
	// Once the session expired, neither a remembered decision nor, with the
	// control plane out of reach, a stale one admits it.
	now = now.Add(2 * time.Second)
	a.err = errors.New("down")
	response, _ := authz.Check(t.Context(), request)
	if code, _ := outcome(t, response); code != 503 {
		t.Fatalf("got %d for an expired session", code)
	}
	if a.asked.Load() != 2 {
		t.Errorf("asked %d times, want again once the credential expired", a.asked.Load())
	}
}

func TestTicketNeverCachedOrCoalescedAndStripsSafely(t *testing.T) {
	// Control plane consumes a single-use ticket once; replay is denied.
	var consumed atomic.Bool
	var calls atomic.Int32
	gate := make(chan struct{})
	var entered sync.WaitGroup
	entered.Add(2)
	authz := NewAuthorizer(func(_ context.Context, in *workerv1.Authorize) (*workerv1.Authorized, error) {
		n := calls.Add(1)
		if n <= 2 {
			entered.Done()
			<-gate
		}
		if in.Ticket == "once" && consumed.CompareAndSwap(false, true) {
			return &workerv1.Authorized{Allowed: true, SetCookie: "idekube_ws=minted; Path=/; HttpOnly"}, nil
		}
		return &workerv1.Authorized{Allowed: false}, nil
	}, 1, prometheus.NewRegistry())
	authz.Serve("ws.example.org", "https", "https://idekube.example.org/", []Route{running})

	// Two concurrent requests carrying the same single-use ticket must NOT be
	// coalesced by singleflight: only one may succeed and mint a cookie.
	req := check("abc.ws.example.org", "/coder?folder=%2Fx&idekube_ticket=once&tab=1", nil)
	results := make([]*authv3.CheckResponse, 2)
	var wg sync.WaitGroup
	for i := range 2 {
		wg.Go(func() {
			results[i], _ = authz.Check(t.Context(), req)
		})
	}
	entered.Wait()
	close(gate)
	wg.Wait()

	if calls.Load() != 2 {
		t.Fatalf("concurrent ticket requests coalesced: control plane called %d times, want 2", calls.Load())
	}
	redirects, denied := 0, 0
	for _, r := range results {
		code, loc := outcome(t, r)
		switch code {
		case 302:
			redirects++
			if loc != "/coder?folder=%2Fx&tab=1" {
				t.Fatalf("stripped redirect location = %q, want /coder?folder=%%2Fx&tab=1", loc)
			}
		case 401:
			denied++
		default:
			t.Fatalf("unexpected status %d for concurrent single-use ticket", code)
		}
	}
	if redirects != 1 || denied != 1 {
		t.Fatalf("concurrent single-use ticket got redirects=%d denied=%d, want 1 and 1", redirects, denied)
	}

	// Ticket must NOT have been cached in a.decided (neither allowed nor denied).
	if cachedLen := authz.decidedCount(); cachedLen != 0 {
		t.Fatalf("ticket decision was cached in a.decided (%d entries)", cachedLen)
	}

	// Even when the control plane later goes unreachable, no stale cache may
	// ever redeem a previously seen ticket.
	var replayCalls atomic.Int32
	down := false
	authz2 := NewAuthorizer(func(_ context.Context, in *workerv1.Authorize) (*workerv1.Authorized, error) {
		replayCalls.Add(1)
		if down {
			return nil, errors.New("unreachable")
		}
		return &workerv1.Authorized{Allowed: in.Ticket == "t1", SetCookie: "idekube_ws=s; Path=/"}, nil
	}, 1, prometheus.NewRegistry())
	authz2.Serve("ws.example.org", "https", "https://idekube.example.org/", []Route{running})

	r1, _ := authz2.Check(t.Context(), check("abc.ws.example.org", "/?idekube_ticket=t1", nil))
	if code, loc := outcome(t, r1); code != 302 || loc != "/" {
		t.Fatalf("first ticket exchange got %d %q", code, loc)
	}
	down = true
	r2, _ := authz2.Check(t.Context(), check("abc.ws.example.org", "/?idekube_ticket=t1", nil))
	if code, _ := outcome(t, r2); code != 503 {
		t.Fatalf("replayed ticket while control plane down got %d, want 503 (never stale-cached)", code)
	}
	if replayCalls.Load() != 2 {
		t.Fatalf("replay calls = %d, want 2", replayCalls.Load())
	}

	// Open-redirect paths must be normalized to same-origin "/".
	for _, evil := range []string{
		"//evil.example/?idekube_ticket=t1",
		"//evil.example/?a=1",
		"/\\evil.example/?idekube_ticket=t1",
		"/ok\r\nX-Injected: 1?idekube_ticket=t1",
	} {
		if got := stripTicket(evil); got != "/" {
			t.Errorf("stripTicket(%q) = %q, want /", evil, got)
		}
	}
	// Queries without a ticket are kept verbatim unless they carry CRLF, while
	// percent-encoded ticket keys are still stripped.
	if got := stripTicket("/coder/?folder=/x#top"); got != "/coder/?folder=/x" {
		t.Errorf("stripTicket verbatim query = %q, want /coder/?folder=/x", got)
	}
	if got := stripTicket("/coder/?idekube%5Fticket=once&a=1"); got != "/coder/?a=1" {
		t.Errorf("stripTicket encoded ticket key = %q, want /coder/?a=1", got)
	}
	if got := stripTicket("/coder/?a=1\r\nX-Injected: 1"); strings.ContainsAny(got, "\r\n") {
		t.Errorf("stripTicket preserved CRLF in query: %q", got)
	}
}

func TestPublicPathsScrubCookiesHeadersAndNeverLeakTickets(t *testing.T) {
	a := &answer{allowed: true, setCookie: "idekube_ws=fresh; Path=/"}
	authz := authorizer(a)

	publicCheck := func(path string, headers map[string]string) *authv3.CheckRequest {
		req := check("abc.ws.example.org", path, headers)
		req.Attributes.ContextExtensions = map[string]string{publicContextKey: "true"}
		return req
	}

	// Mixed cookies on public SSH path: idekube_ws, idekube_session, x-idekube-token,
	// and x-idekube-sidecar-token are stripped; workspace app cookies survive.
	resp, err := authz.Check(t.Context(), publicCheck("/_ssh", map[string]string{
		"cookie":           "app=1; idekube_ws=secret-ws; idekube_session=secret-cp; theme=dark",
		TokenHeader:        "tok",
		SidecarTokenHeader: "side-tok",
	}))
	if err != nil || resp.Status.Code != int32(codes.OK) {
		t.Fatalf("public /_ssh check got %v, %v", resp, err)
	}
	if a.asked.Load() != 0 {
		t.Fatalf("public route without ticket should not call control plane (asked=%d)", a.asked.Load())
	}
	okResp := resp.GetOkResponse()
	var gotCookie string
	for _, h := range okResp.GetHeaders() {
		if h.GetHeader().GetKey() == "cookie" {
			gotCookie = h.GetHeader().GetValue()
		}
	}
	if gotCookie != "app=1; theme=dark" {
		t.Fatalf("public rewritten cookie = %q, want %q", gotCookie, "app=1; theme=dark")
	}
	for _, hdr := range []string{TokenHeader, SidecarTokenHeader} {
		if !slices.Contains(okResp.GetHeadersToRemove(), hdr) {
			t.Fatalf("public route did not remove header %q: %v", hdr, okResp.GetHeadersToRemove())
		}
	}

	// Only IDEKube cookies on public path: Cookie header removed entirely.
	resp, err = authz.Check(t.Context(), publicCheck("/pub/page", map[string]string{
		"cookie": "idekube_ws=secret-ws; idekube_session=secret-cp",
	}))
	if err != nil || resp.Status.Code != int32(codes.OK) {
		t.Fatalf("public only-idekube-cookie check got %v, %v", resp, err)
	}
	if !slices.Contains(resp.GetOkResponse().GetHeadersToRemove(), "cookie") {
		t.Fatalf("public route kept Cookie header when only IDEKube cookies existed: %+v", resp.GetOkResponse())
	}

	// Ticket on public path is never forwarded upstream: valid ticket exchanges
	// via 302 + Set-Cookie; invalid ticket still redirects to stripped path.
	resp, err = authz.Check(t.Context(), publicCheck("/pub/page?foo=1&idekube_ticket=good", nil))
	if err != nil {
		t.Fatal(err)
	}
	if code, loc := outcome(t, resp); code != 302 || loc != "/pub/page?foo=1" {
		t.Fatalf("public valid ticket got %d %q, want 302 /pub/page?foo=1", code, loc)
	}
	resp, err = authz.Check(t.Context(), publicCheck("/pub/page?foo=1&idekube_ticket=bad", nil))
	if err != nil {
		t.Fatal(err)
	}
	if code, loc := outcome(t, resp); code != 302 || loc != "/pub/page?foo=1" {
		t.Fatalf("public invalid ticket got %d %q, want 302 /pub/page?foo=1", code, loc)
	}

	// Sidecar prefix /.idekube/ is never bypassed even if public context is set.
	resp, err = authz.Check(t.Context(), publicCheck("/.idekube/api/files", nil))
	if err != nil {
		t.Fatal(err)
	}
	if code, _ := outcome(t, resp); code != 401 {
		t.Fatalf("sidecar route with public context got %d, want 401", code)
	}
}

func TestGuessesFromOneAddressAreHeldBack(t *testing.T) {
	a := &answer{}
	authz := authorizer(a)
	held := 0
	for i := range missBurst + 10 {
		// ingress-nginx saw 203.0.113.9 and Envoy saw ingress-nginx.
		headers := map[string]string{"cookie": "idekube_ws=guess" + string(rune('a'+i%26)) + strings.Repeat("x", i),
			"x-forwarded-for": "198.51.100.1, 203.0.113.9, 10.0.0.2"}
		response, _ := authz.Check(t.Context(), check("abc.ws.example.org", "/", headers))
		if code, _ := outcome(t, response); code == 429 {
			held++
		}
	}
	if held == 0 || int(a.asked.Load()) > missBurst+1 {
		t.Errorf("held back %d, asked %d", held, a.asked.Load())
	}
	if client("198.51.100.1, 203.0.113.9, 10.0.0.2", 1) != "203.0.113.9" || client("10.0.0.2", 1) != "10.0.0.2" {
		t.Error("the client is the address the first trusted proxy saw")
	}
}

func TestStatisticsAddUpPerWorkspace(t *testing.T) {
	stats := "cluster.ws-abc.upstream_cx_rx_bytes_total: 100\ncluster.ws-abc.upstream_cx_tx_bytes_total: 50\n" +
		"cluster.ws-abc.upstream_cx_active: 2\ncluster.side-abc.upstream_cx_active: 5\n" +
		"cluster.ws-def.upstream_cx_rx_bytes_total: 7\ncluster.ws-def.upstream_cx_active: 0\n" +
		"cluster.side-abc.upstream_cx_tx_bytes_total: 50\ncluster.agent.upstream_cx_rx_bytes_total: 9\n"
	snap, err := parseStats(bufio.NewScanner(strings.NewReader(stats)))
	if err != nil {
		t.Fatal(err)
	}
	if snap.bytes["abc"] != 200 || snap.bytes["def"] != 7 || len(snap.bytes) != 2 {
		t.Fatalf("total bytes: got %v", snap.bytes)
	}
	// Sidecar bytes stay out of wsBytes, and sidecar connections stay out of activeConnections.
	if snap.wsBytes["abc"] != 150 || snap.wsBytes["def"] != 7 || len(snap.wsBytes) != 2 {
		t.Fatalf("workspace bytes: got %v", snap.wsBytes)
	}
	if snap.activeConnections["abc"] != 2 || snap.activeConnections["def"] != 0 || len(snap.activeConnections) != 2 {
		t.Fatalf("active connections: got %v", snap.activeConnections)
	}
}

// What a workspace passed since the agent started counts; what Envoy had
// counted before, e.g. while the agent restarted, does not. Active connection
// gauges are reported immediately.
func TestTrafficCountsFromTheFirstReading(t *testing.T) {
	var m meter
	first := m.read(statsSnapshot{
		bytes:             map[string]uint64{"a": 1 << 30},
		wsBytes:           map[string]uint64{"a": 1 << 29},
		activeConnections: map[string]uint32{"a": 1, "b": 0},
	})
	if first.Bytes != nil || first.WorkspaceBytes != nil {
		t.Fatalf("the first reading counted bytes: %+v", first)
	}
	if first.ActiveConnections["a"] != 1 || first.ActiveConnections["b"] != 0 {
		t.Fatalf("the first reading dropped active connections: %+v", first.ActiveConnections)
	}
	got := m.read(statsSnapshot{
		bytes:             map[string]uint64{"a": 1<<30 + 500, "b": 300},
		wsBytes:           map[string]uint64{"a": 1<<29 + 100, "b": 300},
		activeConnections: map[string]uint32{"a": 0, "b": 2},
	})
	if got.Bytes["a"] != 500 || got.Bytes["b"] != 300 || got.WorkspaceBytes["a"] != 100 || got.WorkspaceBytes["b"] != 300 {
		t.Fatalf("got %+v", got)
	}
	if got.ActiveConnections["a"] != 0 || got.ActiveConnections["b"] != 2 {
		t.Fatalf("got connections %+v", got.ActiveConnections)
	}
	// A recreated cluster starts again from nothing.
	recreated := m.read(statsSnapshot{
		bytes:   map[string]uint64{"a": 200, "b": 300},
		wsBytes: map[string]uint64{"a": 50, "b": 300},
	})
	if recreated.Bytes["a"] != 200 || recreated.Bytes["b"] != 0 || recreated.WorkspaceBytes["a"] != 50 || recreated.WorkspaceBytes["b"] != 0 {
		t.Fatalf("got %+v", recreated)
	}
}

// A page of another workspace, of the same site to the browser, cannot use
// a user's cookie to reach a workspace's sidecar or open a WebSocket to it;
// the workspace's own pages and the platform's can.
func TestRequestsFromOtherSitesAreRefused(t *testing.T) {
	authz := authorizer(&answer{allowed: true})
	got := func(path string, headers map[string]string) int {
		t.Helper()
		headers["cookie"] = "idekube_ws=good"
		response, err := authz.Check(t.Context(), check("abc.ws.example.org", path, headers))
		if err != nil {
			t.Fatal(err)
		}
		code, _ := outcome(t, response)
		return code
	}
	for _, c := range []struct {
		path    string
		headers map[string]string
		want    int
	}{
		{"/.idekube/api/files", map[string]string{"origin": "https://other.ws.example.org"}, 403},
		{"/socket", map[string]string{"origin": "https://other.ws.example.org", "upgrade": "websocket"}, 403},
		{"/socket", map[string]string{"origin": "null", "upgrade": "websocket"}, 403},
		{"/socket", map[string]string{"origin": "https://abc.ws.example.org", "upgrade": "websocket"}, 200},
		{"/.idekube/api/files", map[string]string{"origin": "https://idekube.example.org"}, 200},
		{"/page", map[string]string{"origin": "https://other.ws.example.org"}, 200},
		{"/.idekube/api/files", map[string]string{}, 200},
	} {
		if code := got(c.path, c.headers); code != c.want {
			t.Errorf("%s %v: got %d, want %d", c.path, c.headers, code, c.want)
		}
	}
}

func TestServeSkipsUnchangedSnapshots(t *testing.T) {
	g := New((&answer{allowed: true}).ask, 1, prometheus.NewRegistry(), slog.Default())
	ctx := t.Context()
	other := Route{ID: "def", Host: "def.ws.example.org", Address: "10.0.0.8", Ready: true, Port: 80, AccessToken: "t2"}

	if err := g.Serve(ctx, "ws.example.org", "https", "https://idekube.example.org", []Route{running, other}); err != nil {
		t.Fatal(err)
	}
	firstSeq := g.versionSeq
	firstRoute := g.routes.GetResources()[RouteConfig]
	// Identical routes in another order skip rebuilding and updating caches.
	if err := g.Serve(ctx, "ws.example.org", "https", "https://idekube.example.org", []Route{other, running}); err != nil {
		t.Fatal(err)
	}
	if g.versionSeq != firstSeq || g.routes.GetResources()[RouteConfig] != firstRoute {
		t.Fatal("Serve rebuilt snapshot for identical routes")
	}
	// Changing only domain updates Authorizer without rebuilding Envoy snapshot.
	if err := g.Serve(ctx, "new.example.org", "https", "https://idekube.example.org", []Route{running, other}); err != nil {
		t.Fatal(err)
	}
	if g.versionSeq != firstSeq || g.routes.GetResources()[RouteConfig] != firstRoute {
		t.Fatal("Serve rebuilt Envoy snapshot when only domain changed")
	}
	// Changing only scheme updates Authorizer without rebuilding Envoy snapshot.
	if err := g.Serve(ctx, "new.example.org", "http", "https://idekube.example.org", []Route{running, other}); err != nil {
		t.Fatal(err)
	}
	if g.versionSeq != firstSeq || g.routes.GetResources()[RouteConfig] != firstRoute {
		t.Fatal("Serve rebuilt Envoy snapshot when only scheme changed")
	}
	if gotScheme := g.Authorizer.state.Load().scheme; gotScheme != "http" {
		t.Fatalf("Authorizer scheme = %q, want http", gotScheme)
	}
	// Changing only a pod Address updates CDS clusters while skipping RDS rebuild.
	changedIP := other
	changedIP.Address = "10.0.0.9"
	if err := g.Serve(ctx, "new.example.org", "http", "https://idekube.example.org", []Route{running, changedIP}); err != nil {
		t.Fatal(err)
	}
	if g.versionSeq == firstSeq {
		t.Fatal("Serve did not advance versionSeq after pod address changed")
	}
	if g.routes.GetResources()[RouteConfig] != firstRoute {
		t.Fatal("Serve unnecessarily rebuilt RDS RouteConfiguration when only pod Address changed")
	}
	// Changing an RDS-visible field (AccessToken) rebuilds RouteConfiguration.
	changedToken := changedIP
	changedToken.AccessToken = "t3"
	if err := g.Serve(ctx, "new.example.org", "http", "https://idekube.example.org", []Route{running, changedToken}); err != nil {
		t.Fatal(err)
	}
	if g.routes.GetResources()[RouteConfig] == firstRoute {
		t.Fatal("Serve did not rebuild RDS RouteConfiguration after AccessToken changed")
	}
	// Non-ready route churn (e.g. a starting pod receiving an IP before passing
	// readiness) does not affect Envoy clusters, routes, or Authorizer.running.
	starting := Route{ID: "pending", Host: "pending.ws.example.org", Address: "", Ready: false, Port: 80, AccessToken: "t0"}
	if err := g.Serve(ctx, "new.example.org", "http", "https://idekube.example.org", []Route{running, changedToken, starting}); err != nil {
		t.Fatal(err)
	}
	afterToken := g.Version()
	starting.Address = "10.0.0.10"
	if err := g.Serve(ctx, "new.example.org", "http", "https://idekube.example.org", []Route{running, changedToken, starting}); err != nil {
		t.Fatal(err)
	}
	if g.Version() != afterToken {
		t.Fatalf("Serve bumped Version from %d to %d for a non-ready route IP update", afterToken, g.Version())
	}
}

func TestCookieAndTicketParsing(t *testing.T) {
	if got := cookie("a=1; idekube_ws=tok==; b=2", "idekube_ws"); got != "tok==" {
		t.Errorf("cookie with = padding: got %q", got)
	}
	if got := cookie(`other=x; idekube_ws="quoted"`, "idekube_ws"); got != "quoted" {
		t.Errorf("quoted cookie: got %q", got)
	}
	if got := cookie("", "idekube_ws"); got != "" {
		t.Errorf("empty cookie: got %q", got)
	}
	if got := ticket("/coder/?foo=bar"); got != "" {
		t.Errorf("path without ticket: got %q", got)
	}
	if got := ticket("/coder/?foo=1&idekube_ticket=abc%20def"); got != "abc def" {
		t.Errorf("path with ticket: got %q", got)
	}
}

func TestMissLimiterCapsMemoryUnderSpoofedIPs(t *testing.T) {
	authz := authorizer(&answer{})
	now := time.Now()
	targetShard := authz.missShard(missKey("203.0.113.1", "w1"))
	targetShard.mu.Lock()
	for i := range maxMissEntriesPerShard {
		l := rate.NewLimiter(missesPerSecond, missBurst)
		l.AllowN(now, 1)
		targetShard.entries[missKey(fmt.Sprintf("10.0.%d.%d", i/256, i%256), "w1")] = l
	}
	targetShard.mu.Unlock()

	if authz.allowMiss("203.0.113.1", "w1", now) {
		t.Fatal("new address was admitted while miss shard was full of active entries")
	}
	if authz.missCount() > maxMissEntries {
		t.Fatalf("misses grew past cap: %d", authz.missCount())
	}
	// Once existing entries refill to idle, new addresses reclaim space cleanly.
	later := now.Add(10 * time.Second)
	if !authz.allowMiss("203.0.113.1", "w1", later) {
		t.Fatal("new address was not admitted after idle entries could be evicted")
	}
}

func TestAllowStripsSessionCookiesAndPreservesWorkspaceCookies(t *testing.T) {
	a := &answer{allowed: true}
	authz := authorizer(a)

	// Mixed cookies: strip idekube_ws and idekube_session, keep workspace app cookies.
	req := check("abc.ws.example.org", "/app", map[string]string{
		"cookie": "app=1; idekube_ws=good; idekube_session=secret; theme=dark",
	})
	resp, err := authz.Check(t.Context(), req)
	if err != nil || resp.Status.Code != int32(codes.OK) {
		t.Fatalf("got %v, %v", resp, err)
	}
	okResp := resp.GetOkResponse()
	var gotCookie string
	for _, h := range okResp.GetHeaders() {
		if h.GetHeader().GetKey() == "cookie" {
			gotCookie = h.GetHeader().GetValue()
		}
	}
	if gotCookie != "app=1; theme=dark" {
		t.Fatalf("rewritten cookie = %q, want %q", gotCookie, "app=1; theme=dark")
	}
	for _, rem := range okResp.GetHeadersToRemove() {
		if rem == "cookie" {
			t.Fatal("cookie header removed despite non-idekube cookies remaining")
		}
	}

	// Only idekube_ws cookie: remove Cookie header completely so upstream sees nothing.
	onlySession := check("abc.ws.example.org", "/app", map[string]string{
		"cookie": "idekube_ws=good",
	})
	resp, err = authz.Check(t.Context(), onlySession)
	if err != nil || resp.Status.Code != int32(codes.OK) {
		t.Fatalf("onlySession got %v, %v", resp, err)
	}
	removedCookie := false
	for _, rem := range resp.GetOkResponse().GetHeadersToRemove() {
		if rem == "cookie" {
			removedCookie = true
		}
	}
	if !removedCookie {
		t.Fatalf("cookie header not in HeadersToRemove: %+v", resp.GetOkResponse())
	}
}

func TestForeignBlocksCrossWorkspaceStateChangingMethodsAndSchemeDowngrades(t *testing.T) {
	a := &answer{allowed: true}
	authz := authorizer(a)
	reqWith := func(method, path, origin string) *authv3.CheckRequest {
		r := check("abc.ws.example.org", path, map[string]string{
			"cookie": "idekube_ws=good",
			"origin": origin,
		})
		r.Attributes.Request.Http.Method = method
		return r
	}

	// Cross-workspace state-changing methods on ANY workspace route must be blocked (403).
	for _, method := range []string{"POST", "PUT", "PATCH", "DELETE"} {
		resp, err := authz.Check(t.Context(), reqWith(method, "/api/run", "https://evil.ws.example.org"))
		if err != nil || resp.Status.Code != int32(codes.PermissionDenied) {
			t.Errorf("%s cross-workspace origin got status %v, err %v; want PermissionDenied", method, resp.Status.Code, err)
		}
	}
	// Scheme downgrade on same host must be blocked.
	resp, err := authz.Check(t.Context(), reqWith("POST", "/api/run", "http://abc.ws.example.org"))
	if err != nil || resp.Status.Code != int32(codes.PermissionDenied) {
		t.Errorf("scheme-downgraded origin got %v, %v; want PermissionDenied", resp.Status.Code, err)
	}
	// Same scheme + host POST is allowed.
	resp, err = authz.Check(t.Context(), reqWith("POST", "/api/run", "https://abc.ws.example.org"))
	if err != nil || resp.Status.Code != int32(codes.OK) {
		t.Errorf("same-origin POST got %v, %v; want OK", resp.Status.Code, err)
	}
	// Cross-origin GET on non-sidecar workspace route remains allowed.
	resp, err = authz.Check(t.Context(), reqWith("GET", "/index.html", "https://other.ws.example.org"))
	if err != nil || resp.Status.Code != int32(codes.OK) {
		t.Errorf("cross-origin GET got %v, %v; want OK", resp.Status.Code, err)
	}
}

func TestForeignHandlesNonDefaultPortsAndLBTerminatedTLS(t *testing.T) {
	doCheck := func(t *testing.T, authz *Authorizer, method, reqScheme, host, path string, headers map[string]string) int {
		t.Helper()
		hdrs := map[string]string{"cookie": "idekube_ws=good"}
		maps.Copy(hdrs, headers)
		req := check(host, path, hdrs)
		req.Attributes.Request.Http.Method = method
		req.Attributes.Request.Http.Scheme = reqScheme
		resp, err := authz.Check(t.Context(), req)
		if err != nil {
			t.Fatal(err)
		}
		code, _ := outcome(t, resp)
		return code
	}

	t.Run("non-default ports and canonical default port", func(t *testing.T) {
		authz := authorizer(&answer{allowed: true})
		cases := []struct {
			name    string
			method  string
			host    string
			path    string
			headers map[string]string
			want    int
		}{
			{"same non-default port POST", "POST", "abc.ws.example.org:8443", "/api/run", map[string]string{"origin": "https://abc.ws.example.org:8443"}, 200},
			{"same non-default port WebSocket", "GET", "abc.ws.example.org:8443", "/ws", map[string]string{"origin": "https://abc.ws.example.org:8443", "upgrade": "websocket"}, 200},
			{"same non-default port sidecar", "GET", "abc.ws.example.org:8443", "/.idekube/api/files", map[string]string{"origin": "https://abc.ws.example.org:8443"}, 200},
			{"cross-port rejected", "POST", "abc.ws.example.org:8443", "/api/run", map[string]string{"origin": "https://abc.ws.example.org:9999"}, 403},
			{"default vs non-default port rejected", "POST", "abc.ws.example.org:8443", "/api/run", map[string]string{"origin": "https://abc.ws.example.org"}, 403},
			{"cross-workspace on same non-default port rejected", "POST", "abc.ws.example.org:8443", "/api/run", map[string]string{"origin": "https://other.ws.example.org:8443"}, 403},
			{"host :443 matches bare https origin", "POST", "abc.ws.example.org:443", "/api/run", map[string]string{"origin": "https://abc.ws.example.org"}, 200},
			{"bare host matches :443 https origin", "POST", "abc.ws.example.org", "/api/run", map[string]string{"origin": "https://abc.ws.example.org:443"}, 200},
		}
		for _, tc := range cases {
			if got := doCheck(t, authz, tc.method, "https", tc.host, tc.path, tc.headers); got != tc.want {
				t.Errorf("%s: got %d, want %d", tc.name, got, tc.want)
			}
		}
	})

	t.Run("LB-terminated TLS with trustedHops=0 and plaintext Envoy", func(t *testing.T) {
		authz := NewAuthorizer((&answer{allowed: true}).ask, 0, prometheus.NewRegistry())
		authz.Serve("ws.example.org", "https", "https://idekube.example.org", []Route{running})

		// Envoy overwrites x-forwarded-proto and :scheme to http when trustedHops=0.
		if got := doCheck(t, authz, "POST", "http", "abc.ws.example.org", "/api/run", map[string]string{
			"x-forwarded-proto": "http", "origin": "https://abc.ws.example.org",
		}); got != 200 {
			t.Errorf("LB-terminated TLS https POST got %d, want 200", got)
		}
		if got := doCheck(t, authz, "GET", "http", "abc.ws.example.org", "/ws", map[string]string{
			"x-forwarded-proto": "http", "origin": "https://abc.ws.example.org", "upgrade": "websocket",
		}); got != 200 {
			t.Errorf("LB-terminated TLS https WebSocket got %d, want 200", got)
		}
		if got := doCheck(t, authz, "POST", "http", "abc.ws.example.org", "/api/run", map[string]string{
			"x-forwarded-proto": "http", "origin": "http://abc.ws.example.org",
		}); got != 403 {
			t.Errorf("LB-terminated TLS http scheme downgrade got %d, want 403", got)
		}
		if got := doCheck(t, authz, "POST", "http", "abc.ws.example.org", "/api/run", map[string]string{
			"x-forwarded-proto": "http", "origin": "https://other.ws.example.org",
		}); got != 403 {
			t.Errorf("LB-terminated TLS cross-workspace got %d, want 403", got)
		}
		if got := doCheck(t, authz, "GET", "http", "abc.ws.example.org", "/.idekube/api/files", map[string]string{
			"x-forwarded-proto": "http", "origin": "https://idekube.example.org",
		}); got != 200 {
			t.Errorf("LB-terminated TLS platform origin to sidecar got %d, want 200", got)
		}
	})

	t.Run("plain HTTP workspace scheme", func(t *testing.T) {
		authz := NewAuthorizer((&answer{allowed: true}).ask, 0, prometheus.NewRegistry())
		authz.Serve("ws.example.org", "http", "http://idekube.local", []Route{running})

		if got := doCheck(t, authz, "POST", "http", "abc.ws.example.org", "/api/run", map[string]string{
			"x-forwarded-proto": "http", "origin": "http://abc.ws.example.org",
		}); got != 200 {
			t.Errorf("plain http POST got %d, want 200", got)
		}
		if got := doCheck(t, authz, "POST", "http", "abc.ws.example.org:8080", "/api/run", map[string]string{
			"x-forwarded-proto": "http", "origin": "http://abc.ws.example.org:8080",
		}); got != 200 {
			t.Errorf("plain http non-default port POST got %d, want 200", got)
		}
		if got := doCheck(t, authz, "POST", "http", "abc.ws.example.org", "/api/run", map[string]string{
			"x-forwarded-proto": "http", "origin": "https://abc.ws.example.org",
		}); got != 403 {
			t.Errorf("plain http scheme mismatch got %d, want 403", got)
		}
		// An observed HTTPS request still upgrades expectedScheme to https and blocks downgrade.
		if got := doCheck(t, authz, "POST", "http", "abc.ws.example.org", "/api/run", map[string]string{
			"x-forwarded-proto": "https", "origin": "https://abc.ws.example.org",
		}); got != 200 {
			t.Errorf("observed https over http scheme got %d, want 200", got)
		}
		if got := doCheck(t, authz, "POST", "http", "abc.ws.example.org", "/api/run", map[string]string{
			"x-forwarded-proto": "https", "origin": "http://abc.ws.example.org",
		}); got != 403 {
			t.Errorf("observed https downgrade over http scheme got %d, want 403", got)
		}
	})
}

func TestDecidedCacheCapAndCampusNATPerWorkspaceMissLimiter(t *testing.T) {
	authz := authorizer(&answer{})
	now := time.Now()

	// Decided cache stores hashed keys and never exceeds maxDecidedEntries.
	for i := range maxDecidedEntries + 500 {
		rawSecret := fmt.Sprintf("raw-session-token-%d", i)
		key := decisionHash(&workerv1.Authorize{Workspace: "w1", Session: rawSecret})
		authz.storeDecision(key, decision{authorized: &workerv1.Authorized{Allowed: true}, until: now.Add(time.Minute)}, now)
	}
	if gotLen := authz.decidedCount(); gotLen > maxDecidedEntries {
		t.Fatalf("decided cache exceeded cap: %d > %d", gotLen, maxDecidedEntries)
	}

	// 300 users behind one campus NAT IP opening 300 distinct workspaces never hit 429.
	for i := range 300 {
		ws := fmt.Sprintf("ws-%d", i)
		if !authz.allowMiss("198.51.100.10", ws, now) {
			t.Fatalf("campus NAT user %d for workspace %s hit 429", i, ws)
		}
	}
}

func TestCoalesceDebouncesBurstWithinMaxWait(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	trigger := make(chan struct{}, 1)
	var flushes atomic.Int32
	done := make(chan struct{})
	go func() {
		defer close(done)
		Coalesce(ctx, trigger, nil, 40*time.Millisecond, 120*time.Millisecond, func() bool {
			flushes.Add(1)
			return true
		})
	}()

	// Send continuous triggers faster than quiet (every 10ms for ~160ms):
	// the leading trigger flushes at once, and subsequent bursts coalesce within maxWait.
	for range 16 {
		select {
		case trigger <- struct{}{}:
		default:
		}
		time.Sleep(10 * time.Millisecond)
	}
	// Let quiet window expire for final tail flush.
	time.Sleep(80 * time.Millisecond)
	cancel()
	<-done

	got := flushes.Load()
	if got < 2 || got > 4 {
		t.Fatalf("coalesced flushes = %d for 16 rapid triggers, want between 2 and 4", got)
	}
}

func TestCoalesceFlushesIdleImmediatelyAndSkipsNoopCooldown(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	trigger := make(chan struct{}, 1)
	applied := make(chan time.Duration, 4)
	var returnChanged atomic.Bool
	var triggeredAt atomic.Int64
	done := make(chan struct{})
	go func() {
		defer close(done)
		Coalesce(ctx, trigger, nil, 250*time.Millisecond, time.Second, func() bool {
			changed := returnChanged.Load()
			if changed {
				applied <- time.Since(time.Unix(0, triggeredAt.Load()))
			}
			return changed
		})
	}()

	// A no-op trigger (e.g. non-ready pod IP update) runs immediately and must
	// not arm the 250ms cooldown window.
	returnChanged.Store(false)
	trigger <- struct{}{}
	time.Sleep(15 * time.Millisecond)

	// The workspace becoming Ready 15ms later must still flush immediately rather
	// than waiting 250ms behind the no-op event.
	returnChanged.Store(true)
	triggeredAt.Store(time.Now().UnixNano())
	trigger <- struct{}{}

	select {
	case delay := <-applied:
		if delay >= 100*time.Millisecond {
			t.Fatalf("idle ready transition waited %s, want immediate flush (<100ms)", delay)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for immediate flush")
	}

	cancel()
	<-done
}
