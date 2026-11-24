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
)

var adminClient = &http.Client{Timeout: 5 * time.Second}

// Gateway serves Envoy its configuration and its authorization decisions.
type Gateway struct {
	Authorizer *Authorizer
	cache      cache.SnapshotCache
	log        *slog.Logger
	// Whether xDS and ext_authz are served, for Envoy to have them.
	serving atomic.Bool
	// Last applied route snapshot version and domain, to skip identical rebuilds.
	mu          sync.Mutex
	lastVersion string
	lastDomain  string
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

// Serve sets the routes Envoy serves, and the domain and platform they belong to.
func (g *Gateway) Serve(ctx context.Context, domain, externalURL string, routes []Route) error {
	sorted := slices.Clone(routes)
	slices.SortFunc(sorted, func(a, b Route) int { return strings.Compare(a.ID, b.ID) })
	version := snapshotVersion(sorted, externalURL)

	g.mu.Lock()
	defer g.mu.Unlock()
	if version == g.lastVersion {
		if domain != g.lastDomain {
			g.Authorizer.Serve(domain, externalURL, sorted)
			g.lastDomain = domain
		}
		return nil
	}
	g.Authorizer.Serve(domain, externalURL, sorted)
	snapshot, err := buildSnapshot(sorted, version, externalURL)
	if err != nil {
		return err
	}
	if err := g.cache.SetSnapshot(ctx, Node, snapshot); err != nil {
		return err
	}
	g.lastVersion, g.lastDomain = version, domain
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

// Count reports, every half a minute, how many bytes Envoy passed to and from
// each workspace since the last report.
func (g *Gateway) Count(ctx context.Context, report func(map[string]uint64)) {
	var m meter
	ticker := time.NewTicker(statsEach)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		totals, err := traffic(ctx)
		if err != nil {
			g.log.Warn("reading the gateway's statistics failed", "error", err)
			continue
		}
		if delta := m.read(totals); len(delta) > 0 {
			report(delta)
		}
	}
}

// meter turns Envoy's running totals into what passed since the reading
// before. The first reading only sets where counting starts: Envoy's totals
// go back to its own start, which may be long before the agent's.
type meter struct{ last map[string]uint64 }

func (m *meter) read(totals map[string]uint64) map[string]uint64 {
	last := m.last
	m.last = totals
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
	return delta
}

// traffic reads the bytes received and sent on every workspace's upstream.
func traffic(ctx context.Context) (map[string]uint64, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet,
		AdminURL+`/stats?filter=^cluster\.(ws|side)-[a-z0-9]+\.upstream_cx_(rx|tx)_bytes_total$`, nil)
	if err != nil {
		return nil, err
	}
	response, err := adminClient.Do(request)
	if err != nil {
		return nil, err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("envoy answered %s", response.Status)
	}
	return parseStats(bufio.NewScanner(response.Body))
}

func parseStats(lines *bufio.Scanner) (map[string]uint64, error) {
	totals := map[string]uint64{}
	for lines.Scan() {
		name, value, ok := strings.Cut(lines.Text(), ": ")
		if !ok {
			continue
		}
		cluster, _, _ := strings.Cut(strings.TrimPrefix(name, "cluster."), ".")
		_, id, ok := strings.Cut(cluster, "-")
		n, err := strconv.ParseUint(strings.TrimSpace(value), 10, 64)
		if !ok || err != nil {
			continue
		}
		totals[id] += n
	}
	return totals, lines.Err()
}
