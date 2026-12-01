package gateway

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	routev3 "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	discoveryv3 "github.com/envoyproxy/go-control-plane/envoy/service/discovery/v3"
	"github.com/envoyproxy/go-control-plane/pkg/cache/v3"
	"github.com/envoyproxy/go-control-plane/pkg/resource/v3"
	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
	rpcstatus "google.golang.org/genproto/googleapis/rpc/status"
	"google.golang.org/grpc/codes"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
)

type testDeltaSub struct {
	returned   map[string]string
	subscribed map[string]struct{}
	wildcard   bool
}

func (s testDeltaSub) ReturnedResources() map[string]string     { return s.returned }
func (s testDeltaSub) SubscribedResources() map[string]struct{} { return s.subscribed }
func (s testDeltaSub) IsWildcard() bool                         { return s.wildcard }

func TestLinearCacheDeltaCDSAndRouteReuse(t *testing.T) {
	t.Parallel()
	reg := prometheus.NewRegistry()
	g := New((&answer{allowed: true}).ask, 1, reg, slog.New(slog.DiscardHandler))
	ctx := t.Context()

	routes := make([]Route, 0, 50)
	for i := range 50 {
		id := fmt.Sprintf("ws%03d", i)
		routes = append(routes, Route{
			ID: id, Host: id + ".ws.example.org", Address: fmt.Sprintf("10.1.0.%d", i+1),
			Ready: true, Port: 8080, AccessToken: "tok-" + id,
		})
	}
	if err := g.Serve(ctx, "ws.example.org", "https", "https://idekube.example.org", routes); err != nil {
		t.Fatal(err)
	}

	// Open initial wildcard Delta CDS watch and capture every cluster version.
	cdsInitialReq := &cache.DeltaRequest{TypeUrl: resource.ClusterType}
	ch1 := make(chan cache.DeltaResponse, 1)
	cancel1, err := g.cache.CreateDeltaWatch(cdsInitialReq, testDeltaSub{wildcard: true, returned: map[string]string{}}, ch1)
	if err != nil {
		t.Fatalf("CreateDeltaWatch initial: %v", err)
	}
	if cancel1 != nil {
		defer cancel1()
	}
	resp1 := <-ch1
	initialResp, err := resp1.GetDeltaDiscoveryResponse()
	if err != nil {
		t.Fatal(err)
	}
	if len(initialResp.Resources) != 100 {
		t.Fatalf("initial CDS resources = %d, want 100 (50 workspaces * 2)", len(initialResp.Resources))
	}
	knownVersions := maps.Clone(resp1.GetReturnedResources())

	// Capture VirtualHost & CORS pointers before updating a single workspace.
	beforeRC := g.routes.GetResources()[RouteConfig].(*routev3.RouteConfiguration)
	if beforeRC.TypedPerFilterConfig[corsFilter] != nil {
		t.Fatal("RouteConfiguration must not set global CORS policy")
	}
	untouchedVHBefore := beforeRC.VirtualHosts[0] // ws000
	sharedCORS := untouchedVHBefore.Routes[0].TypedPerFilterConfig[corsFilter]
	if sharedCORS == nil {
		t.Fatal("sidecar route missing scoped CORS policy")
	}
	if beforeRC.VirtualHosts[1].Routes[0].TypedPerFilterConfig[corsFilter] != sharedCORS {
		t.Fatal("sidecar routes must reuse the single pre-marshaled CorsPolicy pointer")
	}
	if lastRoute := untouchedVHBefore.Routes[len(untouchedVHBefore.Routes)-1]; lastRoute.TypedPerFilterConfig[corsFilter] != nil {
		t.Fatal("non-sidecar workspace route must not carry CORS policy")
	}

	// Watch for delta CDS updates with knownVersions (ACKing prior nonce so the
	// watch parks cleanly until the next Serve update).
	cdsAckReq := &cache.DeltaRequest{TypeUrl: resource.ClusterType, ResponseNonce: "nonce-1"}
	ch2 := make(chan cache.DeltaResponse, 1)
	cancel2, err := g.cache.CreateDeltaWatch(cdsAckReq, testDeltaSub{wildcard: true, returned: knownVersions}, ch2)
	if err != nil {
		t.Fatalf("CreateDeltaWatch delta: %v", err)
	}
	if cancel2 != nil {
		defer cancel2()
	}

	// Mutate ONLY ws005's pod IP: LinearCache must push ONLY ws-ws005 and side-ws005,
	// AND skip rebuilding RDS RouteConfiguration altogether!
	routes2 := slices.Clone(routes)
	routes2[5].Address = "10.9.9.9"
	if err := g.Serve(ctx, "ws.example.org", "https", "https://idekube.example.org", routes2); err != nil {
		t.Fatal(err)
	}

	select {
	case resp2 := <-ch2:
		delta, err := resp2.GetDeltaDiscoveryResponse()
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, r := range delta.Resources {
			names = append(names, r.Name)
		}
		slices.Sort(names)
		want := []string{SidecarCluster("ws005"), ClusterName("ws005")}
		if !slices.Equal(names, want) {
			t.Fatalf("delta CDS pushed %v, want ONLY %v (no O(N) re-push)", names, want)
		}
		if len(delta.RemovedResources) != 0 {
			t.Fatalf("unexpected removed clusters: %v", delta.RemovedResources)
		}
		knownVersions = maps.Clone(resp2.GetReturnedResources())
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for delta CDS push")
	}

	// Pod IP-only change must keep the exact same RDS RouteConfiguration pointer.
	if afterIPRC := g.routes.GetResources()[RouteConfig].(*routev3.RouteConfiguration); afterIPRC != beforeRC {
		t.Error("RDS RouteConfiguration was unnecessarily rebuilt on Pod IP-only update")
	}

	// Changing an RDS field (ws005 AccessToken) rebuilds RDS while reusing unchanged
	// VirtualHost pointers and keeping CORS scoped to sidecar routes.
	routes2Token := slices.Clone(routes2)
	routes2Token[5].AccessToken = "tok-rotated"
	if err := g.Serve(ctx, "ws.example.org", "https", "https://idekube.example.org", routes2Token); err != nil {
		t.Fatal(err)
	}
	afterRC := g.routes.GetResources()[RouteConfig].(*routev3.RouteConfiguration)
	if afterRC == beforeRC {
		t.Error("RDS RouteConfiguration was not rebuilt when AccessToken changed")
	}
	if afterRC.VirtualHosts[0] != untouchedVHBefore {
		t.Error("unchanged VirtualHost ws000 was rebuilt instead of reused")
	}
	if afterRC.VirtualHosts[5].Routes[0].TypedPerFilterConfig[corsFilter] != sharedCORS {
		t.Error("rebuilt VirtualHost did not reuse pre-marshaled CorsPolicy pointer")
	}

	// Changing externalURL invalidates cached VirtualHosts and updates CORS origin.
	if err := g.Serve(ctx, "ws.example.org", "https", "https://other.example.org", routes2Token); err != nil {
		t.Fatal(err)
	}
	afterPlatformRC := g.routes.GetResources()[RouteConfig].(*routev3.RouteConfiguration)
	if afterPlatformRC.VirtualHosts[0] == untouchedVHBefore {
		t.Error("VirtualHost ws000 was stale after externalURL/platform origin changed")
	}
	if afterPlatformRC.VirtualHosts[0].Routes[0].TypedPerFilterConfig[corsFilter] == sharedCORS {
		t.Error("CorsPolicy was not refreshed when externalURL changed")
	}

	// Removing ws005 must remove ONLY ws-ws005 and side-ws005 from CDS.
	cdsAckReq2 := &cache.DeltaRequest{TypeUrl: resource.ClusterType, ResponseNonce: "nonce-2"}
	ch3 := make(chan cache.DeltaResponse, 1)
	cancel3, err := g.cache.CreateDeltaWatch(cdsAckReq2, testDeltaSub{wildcard: true, returned: knownVersions}, ch3)
	if err != nil {
		t.Fatalf("CreateDeltaWatch delete: %v", err)
	}
	if cancel3 != nil {
		defer cancel3()
	}
	routes3 := append(slices.Clone(routes2Token[:5]), routes2Token[6:]...)
	if err := g.Serve(ctx, "ws.example.org", "https", "https://other.example.org", routes3); err != nil {
		t.Fatal(err)
	}
	select {
	case resp3 := <-ch3:
		delta, err := resp3.GetDeltaDiscoveryResponse()
		if err != nil {
			t.Fatal(err)
		}
		removed := slices.Clone(delta.RemovedResources)
		slices.Sort(removed)
		wantRemoved := []string{SidecarCluster("ws005"), ClusterName("ws005")}
		if !slices.Equal(removed, wantRemoved) || len(delta.Resources) != 0 {
			t.Fatalf("delete delta got updated=%d removed=%v, want 0 and %v", len(delta.Resources), removed, wantRemoved)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for delete delta CDS push")
	}
}

func TestXDSCallbacksEmitPrometheusMetrics(t *testing.T) {
	t.Parallel()
	reg := prometheus.NewRegistry()
	g := New((&answer{allowed: true}).ask, 1, reg, slog.New(slog.DiscardHandler))

	if err := g.Serve(t.Context(), "ws.example.org", "https", "https://idekube.example.org", []Route{running}); err != nil {
		t.Fatal(err)
	}

	cb := g.callbacks()
	cb.OnStreamDeltaResponse(7, nil, &discoveryv3.DeltaDiscoveryResponse{
		TypeUrl: resource.ClusterType,
		Nonce:   "n-cds-1",
	})
	_ = cb.OnStreamDeltaRequest(7, &discoveryv3.DeltaDiscoveryRequest{
		TypeUrl:       resource.ClusterType,
		ResponseNonce: "n-cds-1",
	})
	cb.OnStreamDeltaResponse(7, nil, &discoveryv3.DeltaDiscoveryResponse{
		TypeUrl: resource.RouteType,
		Nonce:   "n-rds-1",
	})
	_ = cb.OnStreamDeltaRequest(7, &discoveryv3.DeltaDiscoveryRequest{
		TypeUrl:       resource.RouteType,
		ResponseNonce: "n-rds-1",
		ErrorDetail:   &rpcstatus.Status{Code: int32(codes.InvalidArgument), Message: "bad route"},
	})
	cb.OnStreamDeltaResponse(7, nil, &discoveryv3.DeltaDiscoveryResponse{
		TypeUrl: resource.ClusterType,
		Nonce:   "n-orphan",
	})
	cb.OnDeltaStreamClosed(7, &corev3.Node{Id: Node})

	g.metrics.mu.Lock()
	remainingInFlight := len(g.metrics.inFlight)
	g.metrics.mu.Unlock()
	if remainingInFlight != 0 {
		t.Fatalf("inFlight map not cleaned on stream close: %d entries left", remainingInFlight)
	}

	families, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]*dto.MetricFamily{}
	for _, f := range families {
		byName[f.GetName()] = f
	}
	required := []string{
		"idekube_gateway_xds_pushes_total",
		"idekube_gateway_xds_nacks_total",
		"idekube_gateway_xds_push_duration_seconds",
		"idekube_gateway_xds_snapshot_build_duration_seconds",
		"idekube_gateway_xds_version",
		"idekube_gateway_xds_resources",
	}
	for _, name := range required {
		if byName[name] == nil {
			t.Errorf("missing expected Prometheus metric %q", name)
		}
	}
	if v := byName["idekube_gateway_xds_version"].GetMetric()[0].GetGauge().GetValue(); v != 1 {
		t.Errorf("idekube_gateway_xds_version = %v, want 1", v)
	}
	if cnt := byName["idekube_gateway_xds_snapshot_build_duration_seconds"].GetMetric()[0].GetHistogram().GetSampleCount(); cnt != 1 {
		t.Errorf("snapshot build duration sample count = %d, want 1", cnt)
	}
	findLabel := func(name, val string) *dto.Metric {
		for _, m := range byName[name].GetMetric() {
			for _, lp := range m.GetLabel() {
				if lp.GetName() == "type" && lp.GetValue() == val {
					return m
				}
			}
		}
		return nil
	}
	if m := findLabel("idekube_gateway_xds_pushes_total", "cds"); m == nil || m.GetCounter().GetValue() != 2 {
		t.Errorf("cds pushes_total = %v, want 2", m)
	}
	if m := findLabel("idekube_gateway_xds_nacks_total", "rds"); m == nil || m.GetCounter().GetValue() != 1 {
		t.Errorf("rds nacks_total = %v, want 1", m)
	}
	if m := findLabel("idekube_gateway_xds_push_duration_seconds", "cds"); m == nil || m.GetHistogram().GetSampleCount() != 1 {
		t.Errorf("cds push_duration samples = %v, want 1", m)
	}
	if m := findLabel("idekube_gateway_xds_resources", "cds"); m == nil || m.GetGauge().GetValue() != 2 {
		t.Errorf("cds resources = %v, want 2", m)
	}
	if m := findLabel("idekube_gateway_xds_resources", "rds"); m == nil || m.GetGauge().GetValue() != 2 {
		t.Errorf("rds resources = %v, want 2 (1 workspace + elsewhere)", m)
	}
}

func TestShardedAuthorizerConcurrentRaceStress(t *testing.T) {
	t.Parallel()
	var asks atomic.Int64
	authz := NewAuthorizer(func(_ context.Context, in *workerv1.Authorize) (*workerv1.Authorized, error) {
		asks.Add(1)
		return &workerv1.Authorized{
			Allowed:   in.Session == "good" || in.Ticket == "good",
			ExpiresAt: time.Now().Add(time.Hour).UnixMilli(),
		}, nil
	}, 1, prometheus.NewRegistry())

	makeRoutes := func(n int) []Route {
		out := make([]Route, 0, n)
		for i := range n {
			id := fmt.Sprintf("w%d", i)
			out = append(out, Route{ID: id, Host: id + ".ws.example.org", Address: "10.0.0.1", Ready: true, Port: 80})
		}
		return out
	}
	routesA := makeRoutes(200)
	routesB := makeRoutes(250)
	authz.Serve("ws.example.org", "https", "https://idekube.example.org", routesA)

	ctx, cancel := context.WithTimeout(t.Context(), 400*time.Millisecond)
	defer cancel()

	var wg sync.WaitGroup
	// Concurrent ext_authz checks across many workspaces and sessions.
	for worker := range 12 {
		wg.Go(func() {
			i := 0
			for ctx.Err() == nil {
				ws := fmt.Sprintf("w%d", (worker*17+i)%200)
				session := "good"
				if i%5 == 0 {
					session = fmt.Sprintf("bad-%d-%d", worker, i)
				}
				req := check(ws+".ws.example.org", "/app", map[string]string{
					"cookie":          "idekube_ws=" + session,
					"x-forwarded-for": fmt.Sprintf("198.51.100.%d", (worker*13+i)%250),
				})
				resp, err := authz.Check(ctx, req)
				if err != nil || resp == nil {
					t.Errorf("Check failed: resp=%v err=%v", resp, err)
					return
				}
				i++
			}
		})
	}
	// Concurrent Serve() route swaps.
	wg.Go(func() {
		toggle := false
		for ctx.Err() == nil {
			if toggle {
				authz.Serve("ws.example.org", "https", "https://idekube.example.org", routesA)
			} else {
				authz.Serve("ws.example.org", "https", "https://idekube.example.org", routesB)
			}
			toggle = !toggle
			time.Sleep(2 * time.Millisecond)
		}
	})
	// Concurrent Forget() sweeps across all 64 shards.
	wg.Go(func() {
		for ctx.Err() == nil {
			authz.Forget(time.Now().Add(time.Hour))
			time.Sleep(5 * time.Millisecond)
		}
	})
	wg.Wait()
	if asks.Load() == 0 {
		t.Fatal("expected concurrent authorizer checks to run")
	}
}
