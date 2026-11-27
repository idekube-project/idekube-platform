package agent

import (
	"bytes"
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
	"strings"
	"sync"
	"time"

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

func newSidecarHTTPClient() *http.Client {
	dialer := &net.Dialer{Timeout: 3 * time.Second, KeepAlive: 30 * time.Second}
	return &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			DialContext:           dialer.DialContext,
			MaxIdleConns:          128,
			MaxIdleConnsPerHost:   4,
			IdleConnTimeout:       30 * time.Second,
			ResponseHeaderTimeout: sidecarCallTimeout,
		},
	}
}

func newSidecarMTLSClient(state *sidecarTLSState) *http.Client {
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
		MaxIdleConns:          256,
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
	pushers            = 48
	pushEach           = time.Minute
	sidecarCallTimeout = 5 * time.Second
	pushTimeout        = 10 * time.Second
	pushRetryMin       = 2 * time.Second
	pushRetryMax       = 15 * time.Second
)

// revisions are the current revisions of what sidecars serve, as the
// control plane last said.
type revisions struct {
	mu    sync.Mutex
	known map[string]int64
}

func newRevisions() *revisions {
	return &revisions{known: map[string]int64{}}
}

// update takes what the control plane said, which is every running
// workspace of the worker: one it no longer names is forgotten.
func (r *revisions) update(latest map[string]int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.known = latest
}

func (r *revisions) of(id string) int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.known[id]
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
		if !a.leading.Load() || a.Held() != "" || a.draining.Load() {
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

// sidecarQueue schedules per-workspace sidecar pushes across a fixed pool of
// concurrent workers without a batch barrier, so one slow or unreachable pod
// never delays newly starting workspaces.
type sidecarQueue struct {
	mu       sync.Mutex
	active   map[string]worker.SidecarTarget
	pending  map[string]worker.SidecarTarget
	inFlight map[string]bool
	retry    map[string]pushBackoff
	wake     chan struct{}
}

func newSidecarQueue() *sidecarQueue {
	return &sidecarQueue{
		active:   map[string]worker.SidecarTarget{},
		pending:  map[string]worker.SidecarTarget{},
		inFlight: map[string]bool{},
		retry:    map[string]pushBackoff{},
		wake:     make(chan struct{}, pushers),
	}
}

func (q *sidecarQueue) notify(n int) {
	for range min(n, pushers) {
		select {
		case q.wake <- struct{}{}:
		default:
			return
		}
	}
}

func (q *sidecarQueue) enqueue(targets []worker.SidecarTarget, needsPush func(worker.SidecarTarget) bool) {
	q.mu.Lock()
	running := make(map[string]worker.SidecarTarget, len(targets))
	added := 0
	for _, target := range targets {
		running[target.Workspace] = target
		if !needsPush(target) {
			delete(q.pending, target.Workspace)
			delete(q.retry, target.Workspace)
			continue
		}
		if prev, ok := q.pending[target.Workspace]; !ok || prev.Container != target.Container || prev.Address != target.Address || prev.AgentAddress != target.AgentAddress {
			// A fresh container or address resets any prior failure backoff.
			if prev.Container != "" && prev.Container != target.Container {
				delete(q.retry, target.Workspace)
			}
			q.pending[target.Workspace] = target
			added++
		}
	}
	for id := range q.pending {
		if _, ok := running[id]; !ok {
			delete(q.pending, id)
		}
	}
	for id := range q.retry {
		if _, ok := running[id]; !ok {
			delete(q.retry, id)
		}
	}
	q.active = running
	ready := len(q.pending)
	q.mu.Unlock()
	if added > 0 || ready > 0 {
		q.notify(max(added, ready))
	}
}

func (q *sidecarQueue) pop(now time.Time) (target worker.SidecarTarget, wait time.Duration, ok bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for id, candidate := range q.pending {
		if q.inFlight[id] {
			continue
		}
		if b, backed := q.retry[id]; backed && now.Before(b.next) {
			rem := b.next.Sub(now)
			if wait == 0 || rem < wait {
				wait = rem
			}
			continue
		}
		delete(q.pending, id)
		q.inFlight[id] = true
		return candidate, 0, true
	}
	return worker.SidecarTarget{}, wait, false
}

func (q *sidecarQueue) done(target worker.SidecarTarget, err error, now time.Time) {
	q.mu.Lock()
	delete(q.inFlight, target.Workspace)
	wake := 0
	if err == nil {
		delete(q.retry, target.Workspace)
		if _, again := q.pending[target.Workspace]; again {
			wake = 1
		}
	} else if cur, stillRunning := q.active[target.Workspace]; stillRunning {
		b := q.retry[target.Workspace]
		b.attempts++
		delay := min(pushRetryMin<<min(b.attempts-1, 4), pushRetryMax)
		b.next = now.Add(delay)
		q.retry[target.Workspace] = b
		if _, already := q.pending[target.Workspace]; !already {
			q.pending[target.Workspace] = cur
		}
		wake = 1
	}
	q.mu.Unlock()
	if wake > 0 {
		q.notify(wake)
	}
}

// pushToSidecars configures the sidecars of running workspaces as the
// control plane says, whenever one starts or what it serves changes, and
// every minute besides. A sidecar is asked what it holds before it is sent
// anything, so that a restarted agent sends only what changed.
func (a *Agent) pushToSidecars(ctx context.Context) {
	q := newSidecarQueue()
	var workers sync.WaitGroup
	for range pushers {
		workers.Go(func() {
			for {
				if ctx.Err() != nil {
					return
				}
				target, wait, ok := q.pop(time.Now())
				if ok {
					if !a.leading.Load() {
						q.done(target, nil, time.Now())
						continue
					}
					err := a.pushTo(ctx, target)
					if err != nil && ctx.Err() == nil {
						a.Log.Warn("configuring a sidecar failed", "workspace", target.Workspace, "error", err)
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
	defer workers.Wait()

	tick := time.NewTicker(pushEach)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-a.residecar:
		case <-tick.C:
		}
		if !a.leading.Load() {
			continue
		}
		targets, err := a.Cluster.Sidecars()
		if err != nil {
			continue
		}
		running := make(map[string]bool, len(targets))
		for _, target := range targets {
			running[target.Workspace] = true
		}
		q.enqueue(targets, func(target worker.SidecarTarget) bool {
			a.mu.Lock()
			done, ok := a.pushed[target.Workspace]
			a.mu.Unlock()
			return !ok || done.container != target.Container || done.revision < max(a.revisions.of(target.Workspace), 1)
		})
		a.mu.Lock()
		for id := range a.pushed {
			if !running[id] {
				delete(a.pushed, id)
			}
		}
		a.mu.Unlock()
	}
}

// pushTo configures one sidecar, unless it holds what the control plane
// says already. In maintenance, a sidecar that holds anything keeps it: the
// state the control plane would send may be a restored database's.
func (a *Agent) pushTo(ctx context.Context, target worker.SidecarTarget) error {
	ctx, cancel := context.WithTimeout(ctx, pushTimeout)
	defer cancel()
	held, err := a.sidecarCall(ctx, target, http.MethodGet, "/revision", nil)
	if err != nil {
		return err
	}
	if held > 0 && (held >= a.revisions.of(target.Workspace) || a.Held() != "") {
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
	held, err = a.sidecarCall(ctx, target, http.MethodPut, "/config", raw)
	if err != nil {
		return err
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
	callCtx, cancel := context.WithTimeout(ctx, sidecarCallTimeout)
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
