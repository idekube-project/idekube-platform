// Package gateway configures the Envoy that runs next to an agent: one
// virtual host per running workspace, whose requests are authorized by the
// agent before they reach the workspace.
package gateway

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/idekube-project/idekube-platform/backend/worker"

	clusterv3 "github.com/envoyproxy/go-control-plane/envoy/config/cluster/v3"
	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	endpointv3 "github.com/envoyproxy/go-control-plane/envoy/config/endpoint/v3"
	routev3 "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	corsv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/cors/v3"
	extauthzv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/ext_authz/v3"
	upstreamhttpv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/upstreams/http/v3"
	matcherv3 "github.com/envoyproxy/go-control-plane/envoy/type/matcher/v3"
	"github.com/envoyproxy/go-control-plane/pkg/cache/types"
	"github.com/envoyproxy/go-control-plane/pkg/cache/v3"
	"github.com/envoyproxy/go-control-plane/pkg/resource/v3"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/durationpb"
)

const (
	// RouteConfig is the route configuration the bootstrap's listener asks for.
	RouteConfig = "workspaces"
	// Node is the node name the bootstrap gives Envoy.
	Node = "gateway"
	// AccessHeader carries a workspace's access token to the workspace.
	AccessHeader = "x-idekube-container-access-token"
	// SidecarTokenHeader is never forwarded to workspace containers.
	SidecarTokenHeader = "x-idekube-sidecar-token"
	extAuthz           = "envoy.filters.http.ext_authz"
	publicContextKey   = "public"
	// Upstream connections close when idle this long, so that what is
	// counted as traffic is traffic.
	upstreamIdle = time.Minute
)

// Route is a running workspace as the gateway serves it.
type Route struct {
	ID   string `json:"id"`
	Host string `json:"host"`
	// IP of its pod, which serves once it is ready; a workspace whose pod is
	// not ready has no route.
	Address     string   `json:"address"`
	Ready       bool     `json:"ready"`
	Port        uint32   `json:"port"`
	AccessToken string   `json:"access_token"`
	PublicPaths []string `json:"public_paths"`
}

// ClusterName names the upstream of a workspace in Envoy, and in its statistics.
func ClusterName(id string) string { return "ws-" + id }

// SidecarCluster names the upstream of a workspace's sidecar.
func SidecarCluster(id string) string { return "side-" + id }

const (
	// The prefix of a workspace's host its sidecar serves.
	sidecarPrefix = "/.idekube/"
	corsFilter    = "envoy.filters.http.cors"
)

// Snapshot is the configuration Envoy serves routes with. Its version is
// the hash of the routes and of where the platform is, so that the same
// routes are the same snapshot. The platform's pages may call the sidecars.
func Snapshot(routes []Route, platform string) (*cache.Snapshot, error) {
	sorted := slices.Clone(routes)
	slices.SortFunc(sorted, func(a, b Route) int { return strings.Compare(a.ID, b.ID) })
	return buildSnapshot(sorted, snapshotVersion(sorted, platform), platform)
}

func snapshotVersion(sorted []Route, platform string) string {
	h := sha256.New()
	write := func(s string) {
		var n [8]byte
		binary.BigEndian.PutUint64(n[:], uint64(len(s)))
		h.Write(n[:])
		h.Write([]byte(s))
	}
	write(platform)
	for _, r := range sorted {
		write(r.ID)
		write(r.Host)
		write(r.Address)
		var meta [5]byte
		if r.Ready {
			meta[0] = 1
		}
		binary.BigEndian.PutUint32(meta[1:], r.Port)
		h.Write(meta[:])
		write(r.AccessToken)
		var np [8]byte
		binary.BigEndian.PutUint64(np[:], uint64(len(r.PublicPaths)))
		h.Write(np[:])
		for _, p := range r.PublicPaths {
			write(p)
		}
	}
	var sum [sha256.Size]byte
	h.Sum(sum[:0])
	return hex.EncodeToString(sum[:8])
}

func rdsVersion(sorted []Route, platform string) string {
	h := sha256.New()
	write := func(s string) {
		var n [8]byte
		binary.BigEndian.PutUint64(n[:], uint64(len(s)))
		h.Write(n[:])
		h.Write([]byte(s))
	}
	write(platform)
	for _, r := range sorted {
		if !r.Ready || r.Host == "" {
			continue
		}
		write(r.ID)
		write(r.Host)
		write(r.AccessToken)
		var np [8]byte
		binary.BigEndian.PutUint64(np[:], uint64(len(r.PublicPaths)))
		h.Write(np[:])
		for _, p := range r.PublicPaths {
			write(p)
		}
	}
	var sum [sha256.Size]byte
	h.Sum(sum[:0])
	return hex.EncodeToString(sum[:8])
}

type clusterTarget struct {
	address string
	port    uint32
}

type vhostKey struct {
	host        string
	accessToken string
	publicPaths string
	platform    string
}

type cachedVHost struct {
	key  vhostKey
	host *routev3.VirtualHost
}

var elsewhereVirtualHost = &routev3.VirtualHost{
	Name: "elsewhere", Domains: []string{"*"},
	Routes: []*routev3.Route{{
		Match: &routev3.RouteMatch{PathSpecifier: &routev3.RouteMatch_Prefix{Prefix: "/"}},
		Action: &routev3.Route_DirectResponse{DirectResponse: &routev3.DirectResponseAction{
			Status: 404,
		}},
	}},
}

func vhostKeyFor(r Route, platform string) vhostKey {
	return vhostKey{
		host:        r.Host,
		accessToken: r.AccessToken,
		publicPaths: strings.Join(r.PublicPaths, "\x00"),
		platform:    platform,
	}
}

func buildRouteConfig(routes []Route, platform string, cors *anypb.Any, prev map[string]cachedVHost) (*routev3.RouteConfiguration, map[string]cachedVHost, error) {
	if cors == nil {
		var err error
		cors, err = corsPolicy(platform)
		if err != nil {
			return nil, nil, err
		}
	}
	config := &routev3.RouteConfiguration{
		Name:                     RouteConfig,
		IgnorePortInHostMatching: true,
		VirtualHosts:             make([]*routev3.VirtualHost, 0, len(routes)+1),
	}
	next := make(map[string]cachedVHost, len(routes))
	for _, r := range routes {
		if !r.Ready || r.Host == "" {
			continue
		}
		key := vhostKeyFor(r, platform)
		var vh *routev3.VirtualHost
		if cached, ok := prev[r.ID]; ok && cached.key == key {
			vh = cached.host
		} else {
			vh = virtualHost(r, cors)
		}
		next[r.ID] = cachedVHost{key: key, host: vh}
		config.VirtualHosts = append(config.VirtualHosts, vh)
	}
	// Anything else, e.g. a workspace that is not running, is answered by
	// the authorization filter, which redirects to the platform.
	config.VirtualHosts = append(config.VirtualHosts, elsewhereVirtualHost)
	return config, next, nil
}

func buildSnapshot(routes []Route, version, platform string) (*cache.Snapshot, error) {
	config, _, err := buildRouteConfig(routes, platform, nil, nil)
	if err != nil {
		return nil, err
	}
	var clusters []types.Resource
	for _, r := range routes {
		if !r.Ready || r.Host == "" {
			continue
		}
		for _, upstream := range []struct {
			name string
			port uint32
		}{{ClusterName(r.ID), r.Port}, {SidecarCluster(r.ID), worker.SidecarPort}} {
			c, err := cluster(upstream.name, r.Address, upstream.port)
			if err != nil {
				return nil, err
			}
			clusters = append(clusters, c)
		}
	}
	return cache.NewSnapshot(version, map[resource.Type][]types.Resource{
		resource.ClusterType: clusters,
		resource.RouteType:   {config},
	})
}

func corsPolicy(origin string) (*anypb.Any, error) {
	return anypb.New(&corsv3.CorsPolicy{
		AllowOriginStringMatch: []*matcherv3.StringMatcher{{
			MatchPattern: &matcherv3.StringMatcher_Exact{Exact: strings.TrimRight(origin, "/")},
		}},
		AllowMethods:  "GET, PUT, POST, DELETE",
		AllowHeaders:  "content-type, " + TokenHeader,
		ExposeHeaders: "content-disposition",
		MaxAge:        "600",
	})
}

var upstreamHTTPOptions = func() *anypb.Any {
	raw, err := anypb.New(&upstreamhttpv3.HttpProtocolOptions{
		CommonHttpProtocolOptions: &corev3.HttpProtocolOptions{IdleTimeout: durationpb.New(upstreamIdle)},
		UpstreamProtocolOptions: &upstreamhttpv3.HttpProtocolOptions_ExplicitHttpConfig_{
			ExplicitHttpConfig: &upstreamhttpv3.HttpProtocolOptions_ExplicitHttpConfig{
				ProtocolConfig: &upstreamhttpv3.HttpProtocolOptions_ExplicitHttpConfig_HttpProtocolOptions{},
			},
		},
	})
	if err != nil {
		panic(err)
	}
	return raw
}()

func cluster(name, address string, port uint32) (*clusterv3.Cluster, error) {
	return &clusterv3.Cluster{
		Name:                 name,
		ClusterDiscoveryType: &clusterv3.Cluster_Type{Type: clusterv3.Cluster_STATIC},
		ConnectTimeout:       durationpb.New(5 * time.Second),
		TypedExtensionProtocolOptions: map[string]*anypb.Any{
			"envoy.extensions.upstreams.http.v3.HttpProtocolOptions": upstreamHTTPOptions,
		},
		LoadAssignment: &endpointv3.ClusterLoadAssignment{
			ClusterName: name,
			Endpoints: []*endpointv3.LocalityLbEndpoints{{LbEndpoints: []*endpointv3.LbEndpoint{{
				HostIdentifier: &endpointv3.LbEndpoint_Endpoint{Endpoint: &endpointv3.Endpoint{
					Address: &corev3.Address{Address: &corev3.Address_SocketAddress{SocketAddress: &corev3.SocketAddress{
						Address: address, PortSpecifier: &corev3.SocketAddress_PortValue{PortValue: port},
					}}},
				}},
			}}}},
		},
	}, nil
}

func virtualHost(r Route, cors *anypb.Any) *routev3.VirtualHost {
	to := func(cluster string) *routev3.Route_Route {
		return &routev3.Route_Route{Route: &routev3.RouteAction{
			ClusterSpecifier: &routev3.RouteAction_Cluster{Cluster: cluster},
			// Long-lived: editors and terminals hold their connections open.
			Timeout: durationpb.New(0),
		}}
	}
	action := func() *routev3.Route_Route { return to(ClusterName(r.ID)) }
	routes := []*routev3.Route{{
		Name:                 r.ID + "-sidecar",
		Match:                &routev3.RouteMatch{PathSpecifier: &routev3.RouteMatch_Prefix{Prefix: sidecarPrefix}},
		Action:               to(SidecarCluster(r.ID)),
		TypedPerFilterConfig: map[string]*anypb.Any{corsFilter: cors},
	}}
	for _, path := range publicPaths(r.PublicPaths) {
		match := &routev3.RouteMatch{PathSpecifier: &routev3.RouteMatch_PathSeparatedPrefix{PathSeparatedPrefix: path}}
		if path == "/" {
			match = &routev3.RouteMatch{PathSpecifier: &routev3.RouteMatch_Prefix{Prefix: "/"}}
		}
		routes = append(routes, &routev3.Route{
			Name:                 fmt.Sprintf("%s-public-%d", r.ID, len(routes)),
			Match:                match,
			Action:               action(),
			TypedPerFilterConfig: map[string]*anypb.Any{extAuthz: publicRoute},
		})
	}
	routes = append(routes, &routev3.Route{
		Name:   r.ID,
		Match:  &routev3.RouteMatch{PathSpecifier: &routev3.RouteMatch_Prefix{Prefix: "/"}},
		Action: action(),
	})
	return &routev3.VirtualHost{
		Name:    r.ID,
		Domains: []string{r.Host},
		Routes:  routes,
		RequestHeadersToAdd: []*corev3.HeaderValueOption{{
			Header:       &corev3.HeaderValue{Key: AccessHeader, Value: r.AccessToken},
			AppendAction: corev3.HeaderValueOption_OVERWRITE_IF_EXISTS_OR_ADD,
		}},
		RequestHeadersToRemove: []string{TokenHeader, SidecarTokenHeader},
	}
}

// publicPaths are the prefixes served without authorization, matched by
// whole path segments: /pub covers /pub and /pub/x, not /public.
func publicPaths(paths []string) []string {
	var out []string
	for _, path := range paths {
		path = "/" + strings.Trim(path, "/")
		if !slices.Contains(out, path) {
			out = append(out, path)
		}
	}
	slices.Sort(out)
	// The longest first, so that it wins over a prefix of it.
	slices.Reverse(out)
	return out
}

// publicRoute keeps ext_authz enabled on public workspace paths so the
// authorizer always scrubs platform/workspace cookies, internal token headers,
// and one-time ticket parameters before forwarding upstream.
var publicRoute = func() *anypb.Any {
	raw, err := anypb.New(&extauthzv3.ExtAuthzPerRoute{
		Override: &extauthzv3.ExtAuthzPerRoute_CheckSettings{
			CheckSettings: &extauthzv3.CheckSettings{
				ContextExtensions: map[string]string{publicContextKey: "true"},
			},
		},
	})
	if err != nil {
		panic(err)
	}
	return raw
}()
