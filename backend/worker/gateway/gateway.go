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

	authv3 "github.com/envoyproxy/go-control-plane/envoy/service/auth/v3"
	discoveryv3 "github.com/envoyproxy/go-control-plane/envoy/service/discovery/v3"
	"github.com/envoyproxy/go-control-plane/pkg/cache/v3"
	"github.com/envoyproxy/go-control-plane/pkg/server/v3"
	"github.com/prometheus/client_golang/prometheus"
	"google.golang.org/grpc"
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
	CoalesceMax   = time.Second
)

// Coalesce calls flush on resync and after debounced bursts on trigger, waiting
// up to quiet after the latest trigger and never longer than maxWait under
// continuous churn.
func Coalesce(ctx context.Context, trigger <-chan struct{}, resync <-chan time.Time, quiet, maxWait time.Duration, flush func()) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-resync:
			flush()
			continue
		case <-trigger:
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
		flush()
	}
}

var adminClient = &http.Client{Timeout: 5 * time.Second}

// Gateway serves Envoy its configuration and its authorization decisions.
type Gateway struct {
	Authorizer *Authorizer
	cache      cache.SnapshotCache
	log        *slog.Logger
	// Whether xDS and ext_authz are served, for Envoy to have them.
	serving atomic.Bool
	// Last applied route snapshot version, domain and scheme, to skip identical rebuilds.
	mu          sync.Mutex
	lastVersion string
	lastDomain  string
	lastScheme  string
}

// Serving tells whether Envoy is served its configuration and checks.
func (g *Gateway) Serving() bool { return g.serving.Load() }

func New(ask Asker, trustedHops int, registry prometheus.Registerer, log *slog.Logger) *Gateway {
	return &Gateway{
		Authorizer: NewAuthorizer(ask, trustedHops, registry),
		cache:      cache.NewSnapshotCache(true, cache.IDHash{}, nil),
		log:        log,
	}
}

// Serve sets the routes Envoy serves, and the domain, scheme and platform they belong to.
func (g *Gateway) Serve(ctx context.Context, domain, scheme, externalURL string, routes []Route) error {
	sorted := slices.Clone(routes)
	slices.SortFunc(sorted, func(a, b Route) int { return strings.Compare(a.ID, b.ID) })
	version := snapshotVersion(sorted, externalURL)

	g.mu.Lock()
	defer g.mu.Unlock()
	if version == g.lastVersion {
		if domain != g.lastDomain || scheme != g.lastScheme {
			g.Authorizer.Serve(domain, scheme, externalURL, sorted)
			g.lastDomain, g.lastScheme = domain, scheme
		}
		return nil
	}
	g.Authorizer.Serve(domain, scheme, externalURL, sorted)
	snapshot, err := buildSnapshot(sorted, version, externalURL)
	if err != nil {
		return err
	}
	if err := g.cache.SetSnapshot(ctx, Node, snapshot); err != nil {
		return err
	}
	g.lastVersion, g.lastDomain, g.lastScheme = version, domain, scheme
	return nil
}

// Run serves xDS and ext_authz on Listen until ctx ends.
func (g *Gateway) Run(ctx context.Context) error {
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", Listen)
	if err != nil {
		return err
	}
	grpcServer := grpc.NewServer()
	discoveryv3.RegisterAggregatedDiscoveryServiceServer(grpcServer, server.NewServer(ctx, g.cache, nil))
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
