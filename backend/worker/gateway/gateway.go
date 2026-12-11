package gateway

import (
	"bufio"
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	routev3 "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	authv3 "github.com/envoyproxy/go-control-plane/envoy/service/auth/v3"
	discoveryv3 "github.com/envoyproxy/go-control-plane/envoy/service/discovery/v3"
	"github.com/envoyproxy/go-control-plane/pkg/cache/types"
	"github.com/envoyproxy/go-control-plane/pkg/cache/v3"
	xdslog "github.com/envoyproxy/go-control-plane/pkg/log"
	"github.com/envoyproxy/go-control-plane/pkg/resource/v3"
	"github.com/envoyproxy/go-control-plane/pkg/server/v3"
	"github.com/prometheus/client_golang/prometheus"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/anypb"

	"github.com/idekube-project/idekube-platform/backend/worker"
)

const (
	// Where Envoy reaches the agent and the agent reaches Envoy's admin
	// interface: only inside their pod.
	Listen    = "127.0.0.1:18000"
	AdminURL  = "http://127.0.0.1:9901"
	statsEach = 30 * time.Second
	// Adaptive xDS debounce windows: flush quickly after quiet single changes,
	// and coalesce continuous startup churn up to CoalesceMax.
	CoalesceQuiet = 250 * time.Millisecond
	CoalesceMax   = 2 * time.Second
	maxInFlight   = 4096
)

// Coalesce calls flush on resync and on triggers. An idle trigger (no applied
// flush within quiet) flushes immediately so single workspace transitions reach
// Envoy without debounce latency; no-op flushes (returning false) do not arm
// cooldown. Triggers arriving within quiet after an applied flush coalesce
// until quiet elapses or maxWait passes under continuous churn.
func Coalesce(ctx context.Context, trigger <-chan struct{}, resync <-chan time.Time, quiet, maxWait time.Duration, flush func() bool) {
	var lastApplied time.Time
	run := func() {
		if flush() {
			lastApplied = time.Now()
		}
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-resync:
			run()
			continue
		case <-trigger:
		}
		if lastApplied.IsZero() || time.Since(lastApplied) >= quiet {
			run()
			continue
		}
		quietTimer := time.NewTimer(quiet)
		maxTimer := time.NewTimer(maxWait)
		coalescing := true
		for coalescing {
			select {
			case <-ctx.Done():
				quietTimer.Stop()
				maxTimer.Stop()
				return
			case <-trigger:
				if !quietTimer.Stop() {
					select {
					case <-quietTimer.C:
					default:
					}
				}
				quietTimer.Reset(quiet)
			case <-quietTimer.C:
				coalescing = false
			case <-maxTimer.C:
				coalescing = false
			case <-resync:
				coalescing = false
			}
		}
		quietTimer.Stop()
		maxTimer.Stop()
		run()
	}
}

var adminClient = &http.Client{Timeout: 5 * time.Second}

type xdsFlightKey struct {
	streamID int64
	typeURL  string
	nonce    string
}

type xdsMetrics struct {
	pushes                *prometheus.CounterVec
	nacks                 *prometheus.CounterVec
	pushDuration          *prometheus.HistogramVec
	snapshotBuildDuration prometheus.Histogram
	version               prometheus.Gauge
	resources             *prometheus.GaugeVec

	mu       sync.Mutex
	inFlight map[xdsFlightKey]time.Time
}

func newXDSMetrics(registry prometheus.Registerer) *xdsMetrics {
	m := &xdsMetrics{
		pushes: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "idekube_gateway_xds_pushes_total",
			Help: "xDS responses pushed by the gateway to Envoy, by resource type",
		}, []string{"type"}),
		nacks: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "idekube_gateway_xds_nacks_total",
			Help: "xDS NACK responses received from Envoy, by resource type",
		}, []string{"type"}),
		pushDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "idekube_gateway_xds_push_duration_seconds",
			Help:    "Duration from pushing an xDS response to receiving Envoy's ACK or NACK, by resource type",
			Buckets: prometheus.DefBuckets,
		}, []string{"type"}),
		snapshotBuildDuration: prometheus.NewHistogram(prometheus.HistogramOpts{
			Name:    "idekube_gateway_xds_snapshot_build_duration_seconds",
			Help:    "Duration spent computing and applying incremental xDS cluster and route updates",
			Buckets: prometheus.DefBuckets,
		}),
		version: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "idekube_gateway_xds_version",
			Help: "Monotonically increasing gateway xDS configuration version applied by Serve",
		}),
		resources: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "idekube_gateway_xds_resources",
			Help: "Active xDS resources held by the gateway, by type (cds clusters, rds virtual hosts)",
		}, []string{"type"}),
		inFlight: map[xdsFlightKey]time.Time{},
	}
	if registry != nil {
		registry.MustRegister(
			m.pushes,
			m.nacks,
			m.pushDuration,
			m.snapshotBuildDuration,
			m.version,
			m.resources,
		)
	}
	return m
}

func xdsTypeLabel(typeURL string) string {
	switch typeURL {
	case resource.ClusterType:
		return "cds"
	case resource.RouteType:
		return "rds"
	default:
		return "other"
	}
}

func (m *xdsMetrics) recordPush(streamID int64, typeURL, nonce string) {
	typ := xdsTypeLabel(typeURL)
	m.pushes.WithLabelValues(typ).Inc()
	if nonce == "" {
		return
	}
	m.mu.Lock()
	if len(m.inFlight) >= maxInFlight {
		clear(m.inFlight)
	}
	m.inFlight[xdsFlightKey{streamID: streamID, typeURL: typeURL, nonce: nonce}] = time.Now()
	m.mu.Unlock()
}

func (m *xdsMetrics) recordAckOrNack(streamID int64, typeURL, nonce string, isNack bool) {
	typ := xdsTypeLabel(typeURL)
	if nonce != "" {
		key := xdsFlightKey{streamID: streamID, typeURL: typeURL, nonce: nonce}
		m.mu.Lock()
		sentAt, ok := m.inFlight[key]
		if ok {
			delete(m.inFlight, key)
		}
		m.mu.Unlock()
		if ok {
			m.pushDuration.WithLabelValues(typ).Observe(time.Since(sentAt).Seconds())
		}
	}
	if isNack {
		m.nacks.WithLabelValues(typ).Inc()
	}
}

func (m *xdsMetrics) dropStream(streamID int64) {
	m.mu.Lock()
	for k := range m.inFlight {
		if k.streamID == streamID {
			delete(m.inFlight, k)
		}
	}
	m.mu.Unlock()
}

// xdsSyncState tracks what has actually been committed to Envoy's CDS and RDS
// caches so a partial failure between steps never corrupts the diff baseline.
type xdsSyncState struct {
	initialized     bool
	lastVersion     string
	lastRDSVersion  string
	lastDomain      string
	lastScheme      string
	lastPlatform    string
	cachedCORS      *anypb.Any
	lastRDSCount    int
	versionSeq      uint64
	appliedClusters map[string]clusterTarget
	appliedVHosts   map[string]cachedVHost
}

// Gateway serves Envoy its configuration and its authorization decisions.
type Gateway struct {
	Authorizer *Authorizer
	clusters   *cache.LinearCache
	routes     *cache.LinearCache
	cache      *cache.MuxCache
	metrics    *xdsMetrics
	log        *slog.Logger
	// Whether xDS and ext_authz are served, for Envoy to have them.
	serving atomic.Bool
	// Last applied incremental xDS state, updated atomically per completed step
	// so retries always diff against true Envoy cache state.
	mu  sync.Mutex
	xds xdsSyncState
}

// Serving tells whether Envoy is served its configuration and checks.
func (g *Gateway) Serving() bool { return g.serving.Load() }

// Version reports how many distinct xDS snapshots Serve has applied.
func (g *Gateway) Version() uint64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.xds.versionSeq
}

func New(ask Asker, trustedHops int, registry prometheus.Registerer, log *slog.Logger) *Gateway {
	xlog := xdslog.LoggerFuncs{
		WarnFunc: func(format string, args ...any) {
			if log != nil {
				log.Warn(fmt.Sprintf(format, args...))
			}
		},
		ErrorFunc: func(format string, args ...any) {
			if log != nil {
				log.Error(fmt.Sprintf(format, args...))
			}
		},
	}
	clusters := cache.NewLinearCache(resource.ClusterType, cache.WithLogger(xlog))
	routes := cache.NewLinearCache(resource.RouteType, cache.WithLogger(xlog))
	mux := &cache.MuxCache{
		Classify:      func(req *cache.Request) string { return req.GetTypeUrl() },
		ClassifyDelta: func(req *cache.DeltaRequest) string { return req.GetTypeUrl() },
		Caches: map[string]cache.Cache{
			resource.ClusterType: clusters,
			resource.RouteType:   routes,
		},
	}
	return &Gateway{
		Authorizer: NewAuthorizer(ask, trustedHops, registry),
		clusters:   clusters,
		routes:     routes,
		cache:      mux,
		metrics:    newXDSMetrics(registry),
		log:        log,
		xds: xdsSyncState{
			appliedClusters: map[string]clusterTarget{},
			appliedVHosts:   map[string]cachedVHost{},
		},
	}
}

func (g *Gateway) callbacks() server.Callbacks {
	return server.CallbackFuncs{
		StreamClosedFunc: func(streamID int64, _ *corev3.Node) {
			g.metrics.dropStream(streamID)
		},
		DeltaStreamClosedFunc: func(streamID int64, _ *corev3.Node) {
			g.metrics.dropStream(streamID)
		},
		StreamRequestFunc: func(streamID int64, req *discoveryv3.DiscoveryRequest) error {
			isNack := req.GetErrorDetail() != nil
			g.metrics.recordAckOrNack(streamID, req.GetTypeUrl(), req.GetResponseNonce(), isNack)
			if isNack && g.log != nil {
				g.log.Warn("envoy NACKed xDS update", "type", xdsTypeLabel(req.GetTypeUrl()), "error", req.GetErrorDetail().GetMessage())
			}
			return nil
		},
		StreamResponseFunc: func(_ context.Context, streamID int64, _ *discoveryv3.DiscoveryRequest, resp *discoveryv3.DiscoveryResponse) {
			g.metrics.recordPush(streamID, resp.GetTypeUrl(), resp.GetNonce())
		},
		StreamDeltaRequestFunc: func(streamID int64, req *discoveryv3.DeltaDiscoveryRequest) error {
			isNack := req.GetErrorDetail() != nil
			g.metrics.recordAckOrNack(streamID, req.GetTypeUrl(), req.GetResponseNonce(), isNack)
			if isNack && g.log != nil {
				g.log.Warn("envoy NACKed delta xDS update", "type", xdsTypeLabel(req.GetTypeUrl()), "error", req.GetErrorDetail().GetMessage())
			}
			return nil
		},
		StreamDeltaResponseFunc: func(streamID int64, _ *discoveryv3.DeltaDiscoveryRequest, resp *discoveryv3.DeltaDiscoveryResponse) {
			g.metrics.recordPush(streamID, resp.GetTypeUrl(), resp.GetNonce())
		},
	}
}

// Serve sets the routes Envoy serves, and the domain, scheme and platform they belong to.
func (g *Gateway) Serve(_ context.Context, domain, scheme, externalURL string, routes []Route) error {
	sorted := slices.Clone(routes)
	slices.SortFunc(sorted, func(a, b Route) int { return strings.Compare(a.ID, b.ID) })
	version := snapshotVersion(sorted, externalURL)

	g.mu.Lock()
	defer g.mu.Unlock()
	if g.xds.initialized && version == g.xds.lastVersion {
		if domain != g.xds.lastDomain || scheme != g.xds.lastScheme {
			g.Authorizer.Serve(domain, scheme, externalURL, sorted)
			g.xds.lastDomain, g.xds.lastScheme = domain, scheme
		}
		return nil
	}
	started := time.Now()
	g.Authorizer.Serve(domain, scheme, externalURL, sorted)

	desiredClusters := make(map[string]clusterTarget, len(sorted)*2)
	toUpdate := map[string]types.Resource{}
	toUpdateTargets := map[string]clusterTarget{}
	for _, r := range sorted {
		if !r.Ready || r.Host == "" {
			continue
		}
		for _, upstream := range []struct {
			name string
			port uint32
		}{{ClusterName(r.ID), r.Port}, {SidecarCluster(r.ID), worker.SidecarPort}} {
			target := clusterTarget{address: r.Address, port: upstream.port}
			desiredClusters[upstream.name] = target
			if prev, ok := g.xds.appliedClusters[upstream.name]; !ok || prev != target {
				c, err := cluster(upstream.name, r.Address, upstream.port)
				if err != nil {
					return err
				}
				toUpdate[upstream.name] = c
				toUpdateTargets[upstream.name] = target
			}
		}
	}
	var toDelete []string
	for name := range g.xds.appliedClusters {
		if _, ok := desiredClusters[name]; !ok {
			toDelete = append(toDelete, name)
		}
	}

	rdsVer := rdsVersion(sorted, externalURL)
	rdsChanged := !g.xds.initialized || rdsVer != g.xds.lastRDSVersion
	var (
		routeCfg   *routev3.RouteConfiguration
		nextVHosts map[string]cachedVHost
	)
	if rdsChanged {
		cors := g.xds.cachedCORS
		if cors == nil || externalURL != g.xds.lastPlatform {
			var err error
			cors, err = corsPolicy(externalURL)
			if err != nil {
				return err
			}
			g.xds.cachedCORS = cors
			g.xds.lastPlatform = externalURL
		}
		var err error
		routeCfg, nextVHosts, err = buildRouteConfig(sorted, externalURL, cors, g.xds.appliedVHosts)
		if err != nil {
			return err
		}
	}

	// Step 1: Add/update clusters before pushing RDS so newly routed workspaces
	// already have Envoy upstreams. Commit appliedClusters immediately on success.
	if len(toUpdate) > 0 {
		if err := g.clusters.UpdateResources(toUpdate, nil); err != nil {
			return err
		}
		for name, target := range toUpdateTargets {
			g.xds.appliedClusters[name] = target
		}
	}
	// Step 2: Push RDS routes and commit RDS baseline immediately on success.
	if rdsChanged {
		if err := g.routes.UpdateResource(RouteConfig, routeCfg); err != nil {
			return err
		}
		g.xds.appliedVHosts = nextVHosts
		g.xds.lastRDSVersion = rdsVer
		g.xds.lastRDSCount = len(routeCfg.VirtualHosts)
	}
	// Step 3: Delete removed clusters after RDS drops them.
	if len(toDelete) > 0 {
		if err := g.clusters.UpdateResources(nil, toDelete); err != nil {
			return err
		}
		for _, name := range toDelete {
			delete(g.xds.appliedClusters, name)
		}
	}

	g.xds.initialized = true
	g.xds.lastVersion, g.xds.lastDomain, g.xds.lastScheme = version, domain, scheme
	g.xds.versionSeq++

	g.metrics.snapshotBuildDuration.Observe(time.Since(started).Seconds())
	g.metrics.version.Set(float64(g.xds.versionSeq))
	g.metrics.resources.WithLabelValues("cds").Set(float64(g.clusters.NumResources()))
	g.metrics.resources.WithLabelValues("rds").Set(float64(g.xds.lastRDSCount))
	return nil
}

// Run serves xDS and ext_authz on Listen until ctx ends.
func (g *Gateway) Run(ctx context.Context) error {
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", Listen)
	if err != nil {
		return err
	}
	grpcServer := grpc.NewServer()
	discoveryv3.RegisterAggregatedDiscoveryServiceServer(grpcServer, server.NewServer(ctx, g.cache, g.callbacks()))
	authv3.RegisterAuthorizationServer(grpcServer, g.Authorizer)
	g.serving.Store(true)
	defer g.serving.Store(false)
	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				grpcServer.GracefulStop()
				return
			case now := <-ticker.C:
				g.Authorizer.Forget(now)
			}
		}
	}()
	return grpcServer.Serve(listener)
}

// Traffic is one observation from Envoy: total bytes (workspace + sidecar),
// workspace-only bytes (excluding sidecar), and open workspace connections.
type Traffic struct {
	Bytes             map[string]uint64
	WorkspaceBytes    map[string]uint64
	ActiveConnections map[string]uint32
}

// Count reports, every half a minute, the traffic and open connections Envoy
// saw for each workspace since the last report.
func (g *Gateway) Count(ctx context.Context, report func(Traffic)) {
	var m meter
	ticker := time.NewTicker(statsEach)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		snapshot, err := traffic(ctx)
		if err != nil {
			g.log.Warn("reading the gateway's statistics failed", "error", err)
			continue
		}
		if sample := m.read(snapshot); len(sample.Bytes) > 0 || len(sample.WorkspaceBytes) > 0 || len(sample.ActiveConnections) > 0 {
			report(sample)
		}
	}
}

type statsSnapshot struct {
	bytes             map[string]uint64
	wsBytes           map[string]uint64
	activeConnections map[string]uint32
}

// meter turns Envoy's running totals into what passed since the reading
// before. The first reading only sets where byte counting starts: Envoy's
// totals go back to its own start, which may be long before the agent's.
// Active connection gauges are always reported immediately.
type meter struct {
	lastBytes map[string]uint64
	lastWs    map[string]uint64
}

func (m *meter) read(s statsSnapshot) Traffic {
	out := Traffic{ActiveConnections: s.activeConnections}
	out.Bytes = diffTotals(&m.lastBytes, s.bytes)
	out.WorkspaceBytes = diffTotals(&m.lastWs, s.wsBytes)
	return out
}

func diffTotals(prev *map[string]uint64, totals map[string]uint64) map[string]uint64 {
	last := *prev
	*prev = totals
	if last == nil {
		return nil
	}
	delta := map[string]uint64{}
	for id, total := range totals {
		switch {
		case total > last[id]:
			delta[id] = total - last[id]
		case total < last[id]:
			// A counter that went down belongs to a recreated cluster.
			delta[id] = total
		}
	}
	if len(delta) == 0 {
		return nil
	}
	return delta
}

// traffic reads the bytes received and sent on every workspace's upstream,
// separating workspace traffic from sidecar traffic, and the active upstream
// connections to each workspace.
func traffic(ctx context.Context) (statsSnapshot, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet,
		AdminURL+`/stats?filter=^cluster\.(ws|side)-[a-z0-9]+\.upstream_cx_((rx|tx)_bytes_total|active)$`, nil)
	if err != nil {
		return statsSnapshot{}, err
	}
	response, err := adminClient.Do(request)
	if err != nil {
		return statsSnapshot{}, err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return statsSnapshot{}, fmt.Errorf("envoy answered %s", response.Status)
	}
	return parseStats(bufio.NewScanner(response.Body))
}

func parseStats(lines *bufio.Scanner) (statsSnapshot, error) {
	out := statsSnapshot{
		bytes:             map[string]uint64{},
		wsBytes:           map[string]uint64{},
		activeConnections: map[string]uint32{},
	}
	for lines.Scan() {
		name, value, ok := strings.Cut(lines.Text(), ": ")
		if !ok {
			continue
		}
		rest, ok := strings.CutPrefix(name, "cluster.")
		if !ok {
			continue
		}
		cluster, metric, ok := strings.Cut(rest, ".")
		if !ok {
			continue
		}
		kind, id, ok := strings.Cut(cluster, "-")
		if !ok || id == "" || (kind != "ws" && kind != "side") {
			continue
		}
		n, err := strconv.ParseUint(strings.TrimSpace(value), 10, 64)
		if err != nil {
			continue
		}
		switch metric {
		case "upstream_cx_rx_bytes_total", "upstream_cx_tx_bytes_total":
			out.bytes[id] += n
			if kind == "ws" {
				out.wsBytes[id] += n
			}
		case "upstream_cx_active":
			if kind == "ws" {
				out.activeConnections[id] = uint32(min(n, uint64(^uint32(0))))
			}
		}
	}
	return out, lines.Err()
}
