package agent

import (
	"bytes"
	"container/heap"
	"container/list"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"google.golang.org/protobuf/encoding/protojson"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/worker"
	"github.com/idekube-project/idekube-platform/backend/worker/gateway"
)

type sidecarDialKey struct{}

type sidecarDialTarget struct {
	addr       string
	serverName string
}

// sidecarTLSState holds the worker CA bundle and short-lived client certificate
// delivered by Configure for authenticating to workspace sidecars over mTLS.
type sidecarTLSState struct {
	mu      sync.RWMutex
	caRaw   string
	certRaw string
	keyRaw  string
	caPool  *x509.CertPool
	cert    *tls.Certificate
}

func (s *sidecarTLSState) update(cfg *workerv1.SidecarAgentTLS) (bool, error) {
	if cfg == nil || cfg.CaCert == "" || cfg.Cert == "" || cfg.Key == "" {
		return false, nil
	}
	s.mu.RLock()
	same := cfg.CaCert == s.caRaw && cfg.Cert == s.certRaw && cfg.Key == s.keyRaw
	s.mu.RUnlock()
	if same {
		return false, nil
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM([]byte(cfg.CaCert)) {
		return false, errors.New("parsing worker CA bundle for sidecar mTLS")
	}
	cert, err := tls.X509KeyPair([]byte(cfg.Cert), []byte(cfg.Key))
	if err != nil {
		return false, fmt.Errorf("parsing agent client certificate for sidecar mTLS: %w", err)
	}
	s.mu.Lock()
	s.caRaw, s.certRaw, s.keyRaw = cfg.CaCert, cfg.Cert, cfg.Key
	s.caPool, s.cert = pool, &cert
	s.mu.Unlock()
	return true, nil
}

func (s *sidecarTLSState) caBundle() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.caRaw
}

func (s *sidecarTLSState) config(serverName string) (*tls.Config, error) {
	s.mu.RLock()
	pool, cert := s.caPool, s.cert
	s.mu.RUnlock()
	if pool == nil || cert == nil {
		return nil, errors.New("agent has no mTLS credentials for sidecars")
	}
	return &tls.Config{
		MinVersion:   tls.VersionTLS12,
		RootCAs:      pool,
		Certificates: []tls.Certificate{*cert},
		ServerName:   serverName,
	}, nil
}

func newSidecarHTTPClient(pushers int) *http.Client {
	dialer := &net.Dialer{Timeout: 3 * time.Second, KeepAlive: 30 * time.Second}
	return &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			DialContext:           dialer.DialContext,
			MaxIdleConns:          max(128, pushers*2),
			MaxIdleConnsPerHost:   4,
			IdleConnTimeout:       30 * time.Second,
			ResponseHeaderTimeout: sidecarCallTimeout,
		},
	}
}

func newSidecarMTLSClient(state *sidecarTLSState, pushers int) *http.Client {
	dialer := &net.Dialer{Timeout: 3 * time.Second, KeepAlive: 30 * time.Second}
	transport := &http.Transport{
		DialTLSContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			target, _ := ctx.Value(sidecarDialKey{}).(sidecarDialTarget)
			if target.addr == "" || target.serverName == "" {
				return nil, errors.New("missing sidecar TLS dial target")
			}
			tlsCfg, err := state.config(target.serverName)
			if err != nil {
				return nil, err
			}
			conn, err := dialer.DialContext(ctx, network, target.addr)
			if err != nil {
				return nil, err
			}
			tlsConn := tls.Client(conn, tlsCfg)
			if err := tlsConn.HandshakeContext(ctx); err != nil {
				_ = conn.Close()
				return nil, err
			}
			return tlsConn, nil
		},
		// Connections are pooled by synthetic (podIP, workspace ServerName) URL
		// host so keep-alive reuses mTLS sessions for GET /revision + PUT /config
		// while recycled pod IPs or different workspaces never share a socket.
		MaxIdleConns:          max(256, pushers*4),
		MaxIdleConnsPerHost:   2,
		IdleConnTimeout:       30 * time.Second,
		TLSHandshakeTimeout:   3 * time.Second,
		ResponseHeaderTimeout: sidecarCallTimeout,
	}
	return &http.Client{Timeout: pushTimeout, Transport: transport}
}

// sidecarPoolHost constructs a synthetic URL hostname incorporating both the
// target IP and workspace ServerName so http.Transport pools connections strictly
// per (workspace, podIP) pair.
func sidecarPoolHost(workspace, ip string) string {
	return "ip-" + hex.EncodeToString([]byte(ip)) + "." + worker.SidecarServerName(workspace)
}

const (
	// Concurrent workers configuring sidecars without a batch barrier.
	defaultSidecarPushers = 48
	minSidecarPushers     = 1
	maxSidecarPushers     = 512
	pushEach              = time.Minute
	// Maximum distinct workspace IDs queued for O(1) incremental lookup before
	// falling back to a coalesced full namespace sweep.
	maxDirtySidecars = 512
	// Coalescing window for back-to-back full sidecar sweeps (peer-ring churn,
	// leadership transitions, dirty-set overflows) when O(1) lookup is available.
	fullSweepDebounce  = 150 * time.Millisecond
	bgProbeTimeout     = 3 * time.Second
	sidecarCallTimeout = 5 * time.Second
	pushTimeout        = 10 * time.Second
	pushRetryMin       = 2 * time.Second
	pushRetryMax       = 15 * time.Second

	priorityStarting = "starting"
	prioritySteady   = "steady"
)

func clampSidecarPushers(n int) int {
	if n <= 0 {
		return defaultSidecarPushers
	}
	return min(max(n, minSidecarPushers), maxSidecarPushers)
}

// sidecarBgLimit caps concurrent steady-state background pushes so at least
// 25% (minimum 4 slots, or at least 1 when pushers > 1) stay strictly reserved
// for starting workspace pods.
func sidecarBgLimit(pushers int) int {
	return max(pushers-max(pushers/4, 4), 1)
}

func sidecarPriority(starting bool) string {
	if starting {
		return priorityStarting
	}
	return prioritySteady
}

type sidecarMetrics struct {
	pushes     *prometheus.CounterVec
	queueDepth *prometheus.GaugeVec
	shardPeers prometheus.Gauge
}

func newSidecarMetrics(registry prometheus.Registerer) *sidecarMetrics {
	m := &sidecarMetrics{
		pushes: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "idekube_agent_sidecar_pushes_total",
			Help: "Sidecar configuration pushes and revision probes executed by the agent, by priority and result",
		}, []string{"priority", "result"}),
		queueDepth: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "idekube_agent_sidecar_queue_depth",
			Help: "Pending workspace sidecars queued for push on the agent, by priority",
		}, []string{"priority"}),
		shardPeers: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "idekube_agent_sidecar_shard_peers",
			Help: "Active sharding-capable worker agent peers participating in the sidecar Rendezvous hash ring",
		}),
	}
	for _, p := range []string{priorityStarting, prioritySteady} {
		m.queueDepth.WithLabelValues(p).Set(0)
		m.pushes.WithLabelValues(p, "ok")
		m.pushes.WithLabelValues(p, "error")
	}
	m.shardPeers.Set(0)
	if registry != nil {
		registry.MustRegister(m.pushes, m.queueDepth, m.shardPeers)
	}
	return m
}

func (m *sidecarMetrics) recordPush(starting bool, err error) {
	if m == nil {
		return
	}
	result := "ok"
	if err != nil {
		result = "error"
	}
	m.pushes.WithLabelValues(sidecarPriority(starting), result).Inc()
}

func (m *sidecarMetrics) setQueueDepth(starting, steady int) {
	if m == nil {
		return
	}
	m.queueDepth.WithLabelValues(priorityStarting).Set(float64(starting))
	m.queueDepth.WithLabelValues(prioritySteady).Set(float64(steady))
}

func (m *sidecarMetrics) setShardPeers(n int) {
	if m == nil {
		return
	}
	m.shardPeers.Set(float64(n))
}

// revisions are the current revisions of what sidecars serve, as the
// control plane last said.
type revisions struct {
	mu    sync.RWMutex
	known map[string]int64
}

func newRevisions() *revisions {
	return &revisions{known: map[string]int64{}}
}

// update replaces what the control plane said (every running workspace of the
// worker; one it no longer names is forgotten) and returns the workspace IDs
// whose revision changed or disappeared, or overflow=true when more than
// maxDirtySidecars IDs differ.
func (r *revisions) update(latest map[string]int64) (changed []string, overflow bool) {
	r.mu.Lock()
	prev := r.known
	r.known = latest
	r.mu.Unlock()

	if len(prev) == 0 && len(latest) > maxDirtySidecars {
		return nil, true
	}
	if len(latest) == 0 && len(prev) > maxDirtySidecars {
		return nil, true
	}
	for id, rev := range latest {
		if old, ok := prev[id]; !ok || old != rev {
			if len(changed) >= maxDirtySidecars {
				return nil, true
			}
			changed = append(changed, id)
		}
	}
	for id := range prev {
		if _, ok := latest[id]; !ok {
			if len(changed) >= maxDirtySidecars {
				return nil, true
			}
			changed = append(changed, id)
		}
	}
	return changed, false
}

func (r *revisions) of(id string) int64 {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.known[id]
}

// sidecarDirty coalesces workspace IDs needing O(1) sidecar reconciliation and
// full-sweep requests onto the single buffered residecar wakeup channel.
// enqueued counts tracked sends into ch so concurrent wakes already drained by
// the previous pass never masquerade as raw direct test sends to a.residecar.
type sidecarDirty struct {
	mu       sync.Mutex
	full     bool
	ids      map[string]struct{}
	enqueued int
}

func (d *sidecarDirty) notifyLocked(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
		d.enqueued++
	default:
	}
}

func (d *sidecarDirty) markFull(ch chan struct{}) {
	d.mu.Lock()
	d.full = true
	clear(d.ids)
	d.notifyLocked(ch)
	d.mu.Unlock()
}

func (d *sidecarDirty) markOne(ch chan struct{}, id string) {
	if id == "" {
		return
	}
	d.mu.Lock()
	if !d.full {
		if d.ids == nil {
			d.ids = map[string]struct{}{}
		}
		if _, exists := d.ids[id]; !exists {
			if len(d.ids) >= maxDirtySidecars {
				d.full = true
				clear(d.ids)
			} else {
				d.ids[id] = struct{}{}
			}
		}
	}
	d.notifyLocked(ch)
	d.mu.Unlock()
}

func (d *sidecarDirty) markMany(ch chan struct{}, ids []string) {
	if len(ids) == 0 {
		return
	}
	d.mu.Lock()
	added := d.full
	if !d.full {
		if d.ids == nil {
			d.ids = map[string]struct{}{}
		}
		for _, id := range ids {
			if id == "" {
				continue
			}
			added = true
			if _, exists := d.ids[id]; exists {
				continue
			}
			if len(d.ids) >= maxDirtySidecars {
				d.full = true
				clear(d.ids)
				break
			}
			d.ids[id] = struct{}{}
		}
	}
	if added {
		d.notifyLocked(ch)
	}
	d.mu.Unlock()
}

func (d *sidecarDirty) drain() (dirty []string, full bool, tracked bool) {
	d.mu.Lock()
	if d.enqueued > 0 {
		d.enqueued--
		tracked = true
	}
	full = d.full
	d.full = false
	if !full && len(d.ids) > 0 {
		dirty = make([]string, 0, len(d.ids))
		for id := range d.ids {
			dirty = append(dirty, id)
		}
		clear(d.ids)
	} else if full {
		clear(d.ids)
	}
	d.mu.Unlock()
	return dirty, full, tracked
}

func (d *sidecarDirty) clearPending() {
	d.mu.Lock()
	d.full = false
	clear(d.ids)
	d.mu.Unlock()
}

// Sidecars serves what workspaces ask of the agent. Their sidecars ask
// nothing: the agent configures them.
func (a *Agent) Sidecars() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/sidecar/blobs", a.sidecarBlob)
	mux.HandleFunc("GET /v1/transfers/{volume}/{object}", a.transferTarget)
	return mux
}

// transferTarget answers the job of a volume's transfer with where an
// object of it goes, in the body, as sidecarBlob does. The job holds the
// token whose digest its volume's claim holds.
func (a *Agent) transferTarget(w http.ResponseWriter, r *http.Request) {
	volume := r.PathValue("volume")
	token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	transfer, digest := a.Cluster.TransferDigest(volume)
	sum := sha256.Sum256([]byte(token))
	if token == "" || transfer == "" || transfer != r.URL.Query().Get("transfer") ||
		subtle.ConstantTimeCompare([]byte(hex.EncodeToString(sum[:])), []byte(digest)) != 1 {
		http.Error(w, "not the job of this transfer", http.StatusForbidden)
		return
	}
	conn := a.link()
	if conn == nil {
		http.Error(w, "the control plane is unreachable", http.StatusBadGateway)
		return
	}
	reply, err := conn.Call(r.Context(), &workerv1.Frame{Body: &workerv1.Frame_TransferTarget{TransferTarget: &workerv1.TransferTarget{
		Volume: volume, Transfer: transfer, Object: r.PathValue("object"),
	}}})
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", "text/plain")
	_, _ = w.Write([]byte(reply.GetBlobUrl().GetUrl()))
}

// sidecarBlob answers with where a workspace reads a blob it fetches. The
// URL comes in the body rather than as a redirect, which would carry the
// workspace's token to the object store.
func (a *Agent) sidecarBlob(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("workspace")
	token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !a.isSidecarOf(id, token, r.RemoteAddr) {
		http.Error(w, "not a pod of this workspace", http.StatusForbidden)
		return
	}
	conn := a.link()
	if conn == nil {
		http.Error(w, "the control plane is unreachable", http.StatusBadGateway)
		return
	}
	reply, err := conn.Call(r.Context(), &workerv1.Frame{Body: &workerv1.Frame_Blob{Blob: &workerv1.Blob{
		Workspace: id, AccessToken: token, Blob: r.URL.Query().Get("blob"),
	}}})
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", "text/plain")
	_, _ = w.Write([]byte(reply.GetBlobUrl().GetUrl()))
}

// isSidecarOf tells whether a request comes from the pod of a workspace with
// that workspace's token; a token that leaked is of no use elsewhere.
func (a *Agent) isSidecarOf(id, token, remote string) bool {
	host, _, err := net.SplitHostPort(remote)
	if err != nil || id == "" || token == "" {
		return false
	}
	if lookup, ok := a.Cluster.(interface {
		Route(id string) (gateway.Route, bool, error)
	}); ok {
		route, found, err := lookup.Route(id)
		return err == nil && found && route.Address == host && subtle.ConstantTimeCompare([]byte(route.AccessToken), []byte(token)) == 1
	}
	routes, err := a.Cluster.Routes()
	if err != nil {
		return false
	}
	for _, route := range routes {
		if route.ID == id {
			return route.Address == host && subtle.ConstantTimeCompare([]byte(route.AccessToken), []byte(token)) == 1
		}
	}
	return false
}

// configured is what the agent configured a sidecar with: the container
// and the revision it holds.
type configured struct {
	container string
	revision  int64
}

// checkSidecarTLS periodically (and whenever Configure delivers a new worker
// CA bundle) inspects running mTLS sidecar Secrets on the leading agent and
// reports any with mismatched CA bundles or approaching expiry as Changed so
// the control plane renews them in place without restarting pods.
func (a *Agent) checkSidecarTLS(ctx context.Context) {
	tick := time.NewTicker(sidecarTLSEach)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-a.recheckTLS:
		case <-tick.C:
		}
		if !a.leading.Load() || !a.mode().allowsBackground() {
			continue
		}
		a.syncSidecarTLS(time.Now())
	}
}

func (a *Agent) syncSidecarTLS(now time.Time) {
	caBundle := a.sidecarTLS.caBundle()
	if caBundle == "" {
		return
	}
	checker, ok := a.Cluster.(interface {
		StaleSidecarTLS(wantCABundle string, now time.Time, renewBefore time.Duration) ([]string, error)
	})
	if !ok {
		return
	}
	stale, err := checker.StaleSidecarTLS(caBundle, now, worker.SidecarCertRenewBefore)
	if err != nil {
		a.Log.Warn("checking sidecar TLS certificates failed", "error", err)
		return
	}
	if len(stale) == 0 {
		return
	}
	objs := make([]*workerv1.Object, len(stale))
	for i, id := range stale {
		objs[i] = worker.Ref(worker.Workspace, id)
	}
	a.note(objs...)
}

type pushBackoff struct {
	attempts int
	next     time.Time
}

type pushLane uint8

const (
	laneStarting pushLane = iota
	laneSteady
)

type entryState uint8

const (
	entryIdle             entryState = iota // active workspace, up-to-date (not queued, not in flight)
	entryQueued                             // queued waiting for a pusher slot
	entryInFlight                           // currently being pushed by a worker
	entryInFlightRequeued                   // being pushed, and updated target queued to re-run on done()
)

type sidecarEntry struct {
	state        entryState
	active       bool
	target       worker.SidecarTarget
	inFlightLane pushLane
	retry        pushBackoff
	ready        *list.Element
	retryIndex   int
}

type retryHeap []*sidecarEntry

func (h retryHeap) Len() int           { return len(h) }
func (h retryHeap) Less(i, j int) bool { return h[i].retry.next.Before(h[j].retry.next) }
func (h retryHeap) Swap(i, j int) {
	h[i], h[j] = h[j], h[i]
	h[i].retryIndex, h[j].retryIndex = i, j
}
func (h *retryHeap) Push(x any) {
	e := x.(*sidecarEntry)
	e.retryIndex = len(*h)
	*h = append(*h, e)
}
func (h *retryHeap) Pop() any {
	items := *h
	last := len(items) - 1
	e := items[last]
	items[last] = nil
	*h = items[:last]
	return e
}

type pushQueue struct {
	ready    list.List
	delayed  retryHeap
	requeued int
}

func (p *pushQueue) depth() int {
	return p.ready.Len() + len(p.delayed) + p.requeued
}

func (e *sidecarEntry) sameEndpoint(target worker.SidecarTarget) bool {
	return e.target.Container == target.Container && e.target.Address == target.Address && e.target.AgentAddress == target.AgentAddress
}

func (e *sidecarEntry) lane() pushLane {
	if e.target.Starting {
		return laneStarting
	}
	return laneSteady
}

// sidecarQueue schedules per-workspace sidecar pushes across a fixed pool of
// concurrent workers without a batch barrier. Starting pods are always popped
// before steady-state background probes and have reserved worker slots so slow
// or unreachable steady pods cannot starve newly starting workspaces.
type sidecarQueue struct {
	mu         sync.Mutex
	pushers    int
	bgLimit    int
	bgInFlight int
	entries    map[string]*sidecarEntry
	lanes      [2]pushQueue
	wake       chan struct{}
	metrics    *sidecarMetrics
}

func newSidecarQueue(pushers int, metrics *sidecarMetrics) *sidecarQueue {
	pushers = clampSidecarPushers(pushers)
	q := &sidecarQueue{
		pushers: pushers,
		bgLimit: sidecarBgLimit(pushers),
		entries: map[string]*sidecarEntry{},
		wake:    make(chan struct{}, pushers),
		metrics: metrics,
	}
	q.recordDepthLocked()
	return q
}

func (q *sidecarQueue) recordDepthLocked() {
	q.metrics.setQueueDepth(q.lanes[laneStarting].depth(), q.lanes[laneSteady].depth())
}

func (q *sidecarQueue) wakeCountLocked() int {
	high, low := &q.lanes[laneStarting], &q.lanes[laneSteady]
	availBg := max(q.bgLimit-q.bgInFlight, 0)
	return high.ready.Len() + len(high.delayed) + min(low.ready.Len()+len(low.delayed), availBg)
}

func (q *sidecarQueue) notify(n int) {
	for range min(n, q.pushers) {
		select {
		case q.wake <- struct{}{}:
		default:
			return
		}
	}
}

// unqueueLocked and queueLocked keep only dispatchable entries in the lane
// indexes. A push that arrives in flight counts toward depth but waits for done.
func (q *sidecarQueue) unqueueLocked(e *sidecarEntry) {
	p := &q.lanes[e.lane()]
	switch e.state {
	case entryQueued:
		if e.ready != nil {
			p.ready.Remove(e.ready)
			e.ready = nil
		} else {
			heap.Remove(&p.delayed, e.retryIndex)
		}
		e.state = entryIdle
	case entryInFlightRequeued:
		p.requeued--
		e.state = entryInFlight
	}
}

func (q *sidecarQueue) queueLocked(e *sidecarEntry) {
	p := &q.lanes[e.lane()]
	if e.state == entryInFlight {
		p.requeued++
		e.state = entryInFlightRequeued
		return
	}
	e.state = entryQueued
	if e.retry.next.IsZero() {
		e.ready = p.ready.PushBack(e)
	} else {
		heap.Push(&p.delayed, e)
	}
}

func (q *sidecarQueue) upsertLocked(target worker.SidecarTarget, needsPush bool) {
	e := q.entries[target.Workspace]
	if e == nil {
		e = &sidecarEntry{}
		q.entries[target.Workspace] = e
	}
	changed := !e.sameEndpoint(target)
	if needsPush && !changed && e.target.Starting == target.Starting && (e.state == entryQueued || e.state == entryInFlightRequeued) {
		e.target = target
		return
	}
	q.unqueueLocked(e)
	e.active = true
	e.target = target
	if !needsPush || changed {
		e.retry = pushBackoff{}
	}
	if needsPush {
		q.queueLocked(e)
	}
}

func (q *sidecarQueue) removeLocked(id string) {
	e := q.entries[id]
	if e == nil {
		return
	}
	q.unqueueLocked(e)
	e.active = false
	e.retry = pushBackoff{}
	if e.state != entryInFlight {
		delete(q.entries, id)
	}
}

func (q *sidecarQueue) enqueue(targets []worker.SidecarTarget, needsPush func(worker.SidecarTarget) bool) {
	q.mu.Lock()
	running := make(map[string]struct{}, len(targets))
	for _, target := range targets {
		running[target.Workspace] = struct{}{}
		q.upsertLocked(target, needsPush(target))
	}
	for id := range q.entries {
		if _, ok := running[id]; !ok {
			q.removeLocked(id)
		}
	}
	q.recordDepthLocked()
	want := q.wakeCountLocked()
	q.mu.Unlock()
	if want > 0 {
		q.notify(want)
	}
}

func (q *sidecarQueue) applyDelta(upserts []worker.SidecarTarget, removes []string, needsPush func(worker.SidecarTarget) bool) {
	q.mu.Lock()
	for _, target := range upserts {
		q.upsertLocked(target, needsPush(target))
	}
	for _, id := range removes {
		q.removeLocked(id)
	}
	q.recordDepthLocked()
	want := q.wakeCountLocked()
	q.mu.Unlock()
	if want > 0 {
		q.notify(want)
	}
}

func (q *sidecarQueue) clear() {
	q.mu.Lock()
	for id := range q.entries {
		q.removeLocked(id)
	}
	q.recordDepthLocked()
	q.mu.Unlock()
}

func (q *sidecarQueue) pop(now time.Time) (target worker.SidecarTarget, wait time.Duration, ok bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if target, wait, ok = q.popLaneLocked(laneStarting, now); ok {
		q.recordDepthLocked()
		return target, 0, true
	}
	if q.bgInFlight < q.bgLimit {
		var lowWait time.Duration
		if target, lowWait, ok = q.popLaneLocked(laneSteady, now); ok {
			q.bgInFlight++
			q.recordDepthLocked()
			return target, 0, true
		}
		if lowWait > 0 && (wait == 0 || lowWait < wait) {
			wait = lowWait
		}
	}
	return worker.SidecarTarget{}, wait, false
}

func (q *sidecarQueue) popLaneLocked(lane pushLane, now time.Time) (target worker.SidecarTarget, wait time.Duration, ok bool) {
	p := &q.lanes[lane]
	var e *sidecarEntry
	if len(p.delayed) > 0 && !now.Before(p.delayed[0].retry.next) {
		e = p.delayed[0]
	} else if first := p.ready.Front(); first != nil {
		e = first.Value.(*sidecarEntry)
	} else {
		if len(p.delayed) > 0 {
			wait = p.delayed[0].retry.next.Sub(now)
		}
		return worker.SidecarTarget{}, wait, false
	}
	q.unqueueLocked(e)
	e.state = entryInFlight
	e.inFlightLane = lane
	return e.target, 0, true
}

func (q *sidecarQueue) done(target worker.SidecarTarget, err error, now time.Time) {
	q.mu.Lock()
	e := q.entries[target.Workspace]
	if e != nil && (e.state == entryInFlight || e.state == entryInFlightRequeued) {
		if e.inFlightLane == laneSteady {
			q.bgInFlight--
		}
		requeued := e.state == entryInFlightRequeued
		q.unqueueLocked(e)
		e.state = entryIdle
		if !e.active {
			delete(q.entries, target.Workspace)
		} else {
			if err != nil && e.sameEndpoint(target) {
				e.retry.attempts++
				delay := min(pushRetryMin<<min(e.retry.attempts-1, 4), pushRetryMax)
				e.retry.next = now.Add(delay)
			} else {
				e.retry = pushBackoff{}
			}
			if err != nil || requeued {
				q.queueLocked(e)
			}
		}
	}
	q.recordDepthLocked()
	want := q.wakeCountLocked()
	q.mu.Unlock()
	if want > 0 {
		q.notify(want)
	}
}

type sidecarPeerSource interface {
	SidecarPeers() ([]string, bool)
}

// sidecarOwner picks the deterministic Rendezvous (HRW) owner of workspaceID
// among peers using sha256(peerID + "\x00" + workspaceID). Returns "" when
// peers is empty. Comparing the raw digest with a peerID tie-break makes
// ownership invariant to peer slice ordering and bounds rebalance churn to
// ~1/M when membership changes.
func sidecarOwner(workspaceID string, peers []string) string {
	var (
		bestPeer string
		bestHash [sha256.Size]byte
		hasBest  bool
		stack    [128]byte
		buf      = stack[:0]
	)
	for _, peer := range peers {
		if peer == "" {
			continue
		}
		buf = buf[:0]
		buf = append(buf, peer...)
		buf = append(buf, 0)
		buf = append(buf, workspaceID...)
		sum := sha256.Sum256(buf)
		if !hasBest {
			bestPeer, bestHash, hasBest = peer, sum, true
			continue
		}
		cmp := bytes.Compare(sum[:], bestHash[:])
		if cmp > 0 || (cmp == 0 && peer > bestPeer) {
			bestPeer, bestHash = peer, sum
		}
	}
	return bestPeer
}

type ownershipMode uint8

const (
	ownershipInactive ownershipMode = iota
	ownershipAll
	ownershipSharded
)

type sidecarOwnership struct {
	mode       ownershipMode
	shardPeers int
	peers      []string
}

func (o sidecarOwnership) active() bool { return o.mode != ownershipInactive }

func sameOwnership(a, b sidecarOwnership) bool {
	return a.mode == b.mode && slices.Equal(a.peers, b.peers)
}

func (o sidecarOwnership) owns(workspaceID, selfID string) bool {
	switch o.mode {
	case ownershipAll:
		return true
	case ownershipSharded:
		return sidecarOwner(workspaceID, o.peers) == selfID
	default:
		return false
	}
}

// sidecarOwnership resolves whether this agent actively pushes sidecars and
// which Rendezvous peer ring it participates in. When multi-replica peer
// discovery is active, only online ready sharding-capable peers join the ring;
// pre-upgrade pods lacking the sharding annotation are excluded so upgraded
// leaders cover 100% until all replicas roll over. Standalone agents, missing
// RBAC, or empty peer rings fall back cleanly to leader-only pushing.
func (a *Agent) sidecarOwnership() sidecarOwnership {
	if !a.mode().allowsSidecarPush() || a.standing.left() {
		return sidecarOwnership{mode: ownershipInactive}
	}
	if a.Peers != "" {
		if src, ok := a.Cluster.(sidecarPeerSource); ok {
			if peers, synced := src.SidecarPeers(); synced {
				if a.link() == nil {
					return sidecarOwnership{mode: ownershipInactive}
				}
				if len(peers) == 0 {
					if a.leading.Load() {
						return sidecarOwnership{mode: ownershipAll, shardPeers: 1}
					}
					return sidecarOwnership{mode: ownershipInactive}
				}
				if !slices.Contains(peers, a.Instance) {
					return sidecarOwnership{mode: ownershipInactive}
				}
				if len(peers) == 1 {
					return sidecarOwnership{mode: ownershipAll, shardPeers: 1, peers: peers}
				}
				return sidecarOwnership{
					mode:       ownershipSharded,
					shardPeers: len(peers),
					peers:      peers,
				}
			}
		}
	}
	if !a.leading.Load() {
		return sidecarOwnership{mode: ownershipInactive}
	}
	return sidecarOwnership{mode: ownershipAll, shardPeers: 1}
}

func (a *Agent) clearPushed() {
	a.mu.Lock()
	clear(a.pushed)
	a.mu.Unlock()
}

func (a *Agent) needsSidecarPush(target worker.SidecarTarget) bool {
	a.mu.Lock()
	done, ok := a.pushed[target.Workspace]
	a.mu.Unlock()
	return !ok || done.container != target.Container || done.revision < max(a.revisions.of(target.Workspace), 1)
}

type syncerState uint8

const (
	syncerInactive syncerState = iota
	syncerReady
	syncerDebouncingFull
)

type sidecarSyncer struct {
	agent     *Agent
	q         *sidecarQueue
	lookup    worker.SidecarLookup
	canLookup bool
	debounce  time.Duration
	state     syncerState
	lastOwn   sidecarOwnership
	lastFull  time.Time
}

func newSidecarSyncer(a *Agent, q *sidecarQueue) *sidecarSyncer {
	lookup, canLookup := a.Cluster.(worker.SidecarLookup)
	debounce := a.sidecarFullDebounce
	if debounce == 0 {
		debounce = fullSweepDebounce
	}
	return &sidecarSyncer{
		agent:     a,
		q:         q,
		lookup:    lookup,
		canLookup: canLookup,
		debounce:  debounce,
		state:     syncerInactive,
	}
}

func (s *sidecarSyncer) runFullSweep(own sidecarOwnership) bool {
	s.agent.sidecarDirty.clearPending()
	targets, err := s.agent.Cluster.Sidecars()
	if err != nil {
		return false
	}
	capHint := len(targets) / max(own.shardPeers, 1)
	owned := make([]worker.SidecarTarget, 0, capHint)
	ownedIDs := make(map[string]struct{}, capHint)
	for _, target := range targets {
		if own.owns(target.Workspace, s.agent.Instance) {
			owned = append(owned, target)
			ownedIDs[target.Workspace] = struct{}{}
		}
	}
	s.q.enqueue(owned, s.agent.needsSidecarPush)
	s.agent.mu.Lock()
	for id := range s.agent.pushed {
		if _, ok := ownedIDs[id]; !ok {
			delete(s.agent.pushed, id)
		}
	}
	s.agent.mu.Unlock()
	s.state = syncerReady
	s.lastOwn = own
	s.lastOwn.peers = slices.Clone(own.peers)
	s.lastFull = time.Now()
	return true
}

func (s *sidecarSyncer) runIncremental(own sidecarOwnership, dirty []string) {
	var (
		upserts []worker.SidecarTarget
		removes []string
	)
	for _, id := range dirty {
		if !own.owns(id, s.agent.Instance) {
			continue
		}
		target, found, err := s.lookup.Sidecar(id)
		if err != nil {
			continue
		}
		if found {
			upserts = append(upserts, target)
		} else {
			removes = append(removes, id)
		}
	}
	if len(upserts) > 0 || len(removes) > 0 {
		s.q.applyDelta(upserts, removes, s.agent.needsSidecarPush)
	}
	if len(removes) > 0 {
		s.agent.mu.Lock()
		for _, id := range removes {
			delete(s.agent.pushed, id)
		}
		s.agent.mu.Unlock()
	}
}

// pushToSidecars configures the sidecars of running workspaces owned by this
// agent (Rendezvous-sharded across active sharding-capable peers, or leader-only
// in standalone / fallback mode), whenever one starts, peer membership or what
// it serves changes, and every minute besides. A sidecar is asked what it holds
// before it is sent anything, so that a restarted agent sends only what changed.
func (a *Agent) pushToSidecars(ctx context.Context) {
	pushers := clampSidecarPushers(a.SidecarPushers)
	q := newSidecarQueue(pushers, a.sidecarMetrics)
	var workers sync.WaitGroup
	for range pushers {
		workers.Go(func() {
			for {
				if ctx.Err() != nil {
					return
				}
				target, wait, ok := q.pop(time.Now())
				if ok {
					if !a.sidecarOwnership().owns(target.Workspace, a.Instance) || !a.needsSidecarPush(target) {
						q.done(target, nil, time.Now())
						continue
					}
					err := a.pushTo(ctx, target)
					if ctx.Err() == nil {
						a.sidecarMetrics.recordPush(target.Starting, err)
					}
					if err != nil && ctx.Err() == nil {
						a.Log.Warn("configuring a sidecar failed", "workspace", target.Workspace, "error", err)
					}
					if err == nil && !a.sidecarOwnership().owns(target.Workspace, a.Instance) {
						a.mu.Lock()
						delete(a.pushed, target.Workspace)
						a.mu.Unlock()
					}
					q.done(target, err, time.Now())
					continue
				}
				if wait > 0 {
					timer := time.NewTimer(wait)
					select {
					case <-ctx.Done():
						timer.Stop()
						return
					case <-q.wake:
						timer.Stop()
					case <-timer.C:
					}
					continue
				}
				select {
				case <-ctx.Done():
					return
				case <-q.wake:
				}
			}
		})
	}
	defer func() {
		workers.Wait()
		q.clear()
		a.sidecarMetrics.setShardPeers(0)
	}()

	syncer := newSidecarSyncer(a, q)
	tick := time.NewTicker(pushEach)
	defer tick.Stop()
	fullTimer := time.NewTimer(0)
	fullTimer.Stop()
	defer fullTimer.Stop()

	for {
		var (
			full          bool
			fromFullTimer bool
			dirty         []string
		)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			full = true
		case <-fullTimer.C:
			full = true
			fromFullTimer = true
			if syncer.state == syncerDebouncingFull {
				syncer.state = syncerReady
			}
		case <-a.residecar:
			var tracked bool
			dirty, full, tracked = a.sidecarDirty.drain()
			if !full && len(dirty) == 0 {
				if tracked {
					continue
				}
				full = true
			}
		}

		own := a.sidecarOwnership()
		a.sidecarMetrics.setShardPeers(own.shardPeers)
		if !own.active() {
			syncer.state = syncerInactive
			fullTimer.Stop()
			syncer.lastOwn = sidecarOwnership{}
			a.sidecarDirty.clearPending()
			q.clear()
			a.clearPushed()
			continue
		}

		needFull := full || syncer.state == syncerInactive || !sameOwnership(syncer.lastOwn, own) || !syncer.canLookup
		if needFull {
			immediate := !syncer.canLookup || syncer.state == syncerInactive || fromFullTimer ||
				syncer.lastFull.IsZero() || syncer.debounce <= 0 || time.Since(syncer.lastFull) >= syncer.debounce
			if immediate {
				if syncer.runFullSweep(own) {
					fullTimer.Stop()
				}
				continue
			}
			if syncer.state != syncerDebouncingFull {
				syncer.state = syncerDebouncingFull
				fullTimer.Reset(syncer.debounce - time.Since(syncer.lastFull))
			}
		}
		if len(dirty) > 0 {
			syncer.runIncremental(own, dirty)
		}
	}
}

func (a *Agent) sidecarProbeTimeout(starting bool) time.Duration {
	if starting {
		return sidecarCallTimeout
	}
	if a.sidecarBgProbeTimeout > 0 {
		return a.sidecarBgProbeTimeout
	}
	return bgProbeTimeout
}

// pushTo configures one sidecar, unless it holds what the control plane
// says already. In maintenance or draining, a sidecar keeps what it has: the
// state the control plane would send may be a restored database's.
func (a *Agent) pushTo(ctx context.Context, target worker.SidecarTarget) error {
	ctx, cancel := context.WithTimeout(ctx, pushTimeout)
	defer cancel()
	held, err := a.sidecarCallWithTimeout(ctx, target, http.MethodGet, "/revision", nil, a.sidecarProbeTimeout(target.Starting))
	if err != nil {
		return err
	}
	if !a.mode().allowsSidecarPush() {
		if held > 0 {
			a.remember(target, held)
		}
		return nil
	}
	if held > 0 && held >= a.revisions.of(target.Workspace) {
		a.remember(target, held)
		return nil
	}
	cfg, err := a.fetchSidecar(ctx, target.Workspace, target.AccessToken)
	if err != nil {
		return err
	}
	raw, err := protojson.Marshal(cfg)
	if err != nil {
		return err
	}
	held, err = a.sidecarCallWithTimeout(ctx, target, http.MethodPut, "/config", raw, sidecarCallTimeout)
	if err != nil {
		return err
	}
	want := max(cfg.Revision, 1)
	if held < want {
		return fmt.Errorf("sidecar revision %d did not advance to %d", held, want)
	}
	a.remember(target, held)
	return nil
}

func (a *Agent) remember(target worker.SidecarTarget, revision int64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.pushed[target.Workspace] = configured{container: target.Container, revision: revision}
}

// sidecarCall makes a request of a sidecar's agent API, answered with the
// revision it holds. Targets with MTLS connect over mTLS on AgentAddress with
// ServerName verification and keep-alive pooling keyed per (workspace, podIP);
// only pre-upgrade targets fall back to plain HTTP.
func (a *Agent) sidecarCall(ctx context.Context, target worker.SidecarTarget, method, path string, body []byte) (int64, error) {
	return a.sidecarCallWithTimeout(ctx, target, method, path, body, sidecarCallTimeout)
}

func (a *Agent) sidecarCallWithTimeout(ctx context.Context, target worker.SidecarTarget, method, path string, body []byte, timeout time.Duration) (int64, error) {
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	scheme, urlHost, reqHost, client := "http", target.Address, "", a.sidecarHTTP
	if target.MTLS {
		if target.AgentAddress == "" {
			return 0, errors.New("mTLS sidecar target has no agent address")
		}
		ip, port, err := net.SplitHostPort(target.AgentAddress)
		if err != nil {
			return 0, fmt.Errorf("invalid mTLS sidecar agent address %q: %w", target.AgentAddress, err)
		}
		serverName := worker.SidecarServerName(target.Workspace)
		scheme, urlHost, reqHost, client = "https", net.JoinHostPort(sidecarPoolHost(target.Workspace, ip), port), serverName, a.sidecarMTLSHTTP
		callCtx = context.WithValue(callCtx, sidecarDialKey{}, sidecarDialTarget{addr: target.AgentAddress, serverName: serverName})
	}
	request, err := http.NewRequestWithContext(callCtx, method, scheme+"://"+urlHost+"/agent/v1"+path, bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	if reqHost != "" {
		request.Host = reqHost
	}
	request.Header.Set("Authorization", "Bearer "+target.Token)
	response, err := client.Do(request)
	if err != nil {
		return 0, err
	}
	defer func() { _ = response.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(response.Body, 1<<16))
	if response.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("the sidecar answered %s: %s", response.Status, strings.TrimSpace(string(raw)))
	}
	var held struct {
		Revision int64 `json:"revision"`
	}
	return held.Revision, json.Unmarshal(raw, &held)
}

func (a *Agent) fetchSidecar(ctx context.Context, id, token string) (*workerv1.SidecarConfig, error) {
	conn := a.link()
	if conn == nil {
		return nil, errors.New("the control plane is unreachable")
	}
	reply, err := conn.Call(ctx, &workerv1.Frame{Body: &workerv1.Frame_Sidecar{Sidecar: &workerv1.Sidecar{
		Workspace: id, AccessToken: token,
	}}})
	if err != nil {
		return nil, err
	}
	cfg := reply.GetSidecarConfig()
	if cfg == nil {
		return nil, errors.New("the control plane answered without a configuration")
	}
	return cfg, nil
}
