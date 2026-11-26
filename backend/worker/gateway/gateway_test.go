package gateway

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"golang.org/x/time/rate"

	clusterv3 "github.com/envoyproxy/go-control-plane/envoy/config/cluster/v3"
	routev3 "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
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
	if len(config.VirtualHosts) != 2 || config.VirtualHosts[1].Domains[0] != "*" {
		t.Fatalf("only the running workspace has a host, then the fallback: %v", config.VirtualHosts)
	}
	host := config.VirtualHosts[0]
	if host.RequestHeadersToAdd[0].Header.Value != "t0ken" {
		t.Error("the access token is not added")
	}
	var public []string
	for _, route := range host.Routes {
		if prefix := route.Match.GetPathSeparatedPrefix(); prefix != "" {
			if route.TypedPerFilterConfig[extAuthz] == nil {
				t.Errorf("%s is public but authorized", prefix)
			}
			public = append(public, prefix)
		}
	}
	// Whole segments only: /pub does not open /public.
	if strings.Join(public, ",") != "/ssh,/pub" {
		t.Errorf("got public prefixes %v", public)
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
	authz.Serve("ws.example.org", "https://idekube.example.org/", []Route{running})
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
	if code, _ := got("abc.ws.example.org", "/coder/", html); code != 302 {
		t.Errorf("a page without credentials signs in: got %d", code)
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
	response, err := authz.Check(ctx, check("abc.ws.example.org", "/?idekube_ticket=good",
		map[string]string{"cookie": "idekube_ws=stale", TokenHeader: "x"}))
	if err != nil {
		t.Fatal(err)
	}
	ok := response.GetOkResponse()
	if ok == nil || ok.ResponseHeadersToAdd[0].Header.Value != "idekube_ws=s; Path=/" || ok.HeadersToRemove[0] != TokenHeader {
		t.Fatalf("got %v", response)
	}
	for range 3 {
		response, _ = authz.Check(ctx, check("abc.ws.example.org", "/x", map[string]string{"cookie": "idekube_ws=good"}))
		if code, _ := outcome(t, response); code != 200 {
			t.Fatalf("got %d", code)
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
		authz.mu.Lock()
		for key, d := range authz.decided {
			d.until, d.stale = d.until.Add(-by), d.stale.Add(-by)
			authz.decided[key] = d
		}
		authz.mu.Unlock()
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
	a := &answer{allowed: true, setCookie: "idekube_ws=s; Path=/", expires: now.Add(time.Second)}
	authz := authorizer(a)
	authz.now = func() time.Time { return now }
	request := check("abc.ws.example.org", "/?idekube_ticket=good", nil)
	if response, _ := authz.Check(t.Context(), request); response.GetOkResponse() == nil {
		t.Fatalf("got %v", response)
	}
	// Once the ticket expired, neither a remembered decision nor, with the
	// control plane out of reach, a stale one trades it for a session.
	now = now.Add(2 * time.Second)
	a.err = errors.New("down")
	response, _ := authz.Check(t.Context(), request)
	if code, _ := outcome(t, response); code != 503 {
		t.Fatalf("got %d for an expired ticket", code)
	}
	if a.asked.Load() != 2 {
		t.Errorf("asked %d times, want again once the credential expired", a.asked.Load())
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

	if err := g.Serve(ctx, "ws.example.org", "https://idekube.example.org", []Route{running, other}); err != nil {
		t.Fatal(err)
	}
	first, err := g.cache.GetSnapshot(Node)
	if err != nil {
		t.Fatal(err)
	}
	// Identical routes in another order skip rebuilding and SetSnapshot.
	if err := g.Serve(ctx, "ws.example.org", "https://idekube.example.org", []Route{other, running}); err != nil {
		t.Fatal(err)
	}
	second, _ := g.cache.GetSnapshot(Node)
	if first != second {
		t.Fatal("Serve rebuilt snapshot for identical routes")
	}
	// Changing only domain updates Authorizer without rebuilding Envoy snapshot.
	if err := g.Serve(ctx, "new.example.org", "https://idekube.example.org", []Route{running, other}); err != nil {
		t.Fatal(err)
	}
	third, _ := g.cache.GetSnapshot(Node)
	if first != third {
		t.Fatal("Serve rebuilt Envoy snapshot when only domain changed")
	}
	// Changing a route rebuilds the snapshot.
	changed := other
	changed.Address = "10.0.0.9"
	if err := g.Serve(ctx, "new.example.org", "https://idekube.example.org", []Route{running, changed}); err != nil {
		t.Fatal(err)
	}
	fourth, _ := g.cache.GetSnapshot(Node)
	if fourth == first || fourth.GetVersion(resource.RouteType) == first.GetVersion(resource.RouteType) {
		t.Fatal("Serve did not rebuild snapshot after route changed")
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
	authz.mu.Lock()
	for i := range maxMissEntries {
		l := rate.NewLimiter(missesPerSecond, missBurst)
		l.AllowN(now, 1)
		authz.misses[fmt.Sprintf("10.0.%d.%d", i/256, i%256)] = l
	}
	authz.mu.Unlock()

	if authz.allowMiss("203.0.113.1", now) {
		t.Fatal("new address was admitted while miss map was full of active entries")
	}
	if len(authz.misses) > maxMissEntries {
		t.Fatalf("misses grew past cap: %d", len(authz.misses))
	}
	// Once existing entries refill to idle, new addresses reclaim space cleanly.
	later := now.Add(10 * time.Second)
	if !authz.allowMiss("203.0.113.2", later) {
		t.Fatal("new address was not admitted after idle entries could be evicted")
	}
}
