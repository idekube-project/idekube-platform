// Package agent runs in a worker's cluster. It dials the control plane, keeps
// the link up, and carries out what the control plane asks of the cluster.
package agent

import (
	"bytes"
	"context"
	crand "crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/prometheus/client_golang/prometheus"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/worker"
	"github.com/idekube-project/idekube-platform/backend/worker/gateway"
	"github.com/idekube-project/idekube-platform/backend/worker/link"
)

const (
	helloTimeout  = 30 * time.Second
	inventoryEach = time.Minute
	// An inventory that did not change is sent again this often, which tells
	// it is still so: the control plane holds one this old against nothing.
	inventoryAgain = 10 * time.Minute
	// Whether the cluster enforces network policies is tried this often,
	// and sooner again when a check could not tell.
	networkCheckEach = time.Hour
	networkRetryEach = 5 * time.Minute
	// How often the leading agent checks running mTLS sidecar Secrets for
	// approaching expiry or CA bundle drift.
	sidecarTLSEach = time.Hour
	// How often the leading agent tells what workspaces use, how long a
	// single scrape may take, and how many of each it tells in a frame.
	usageEach    = time.Minute
	usageTimeout = 45 * time.Second
	usagePage    = 1000
	// How often the agent tells the control plane all the cluster holds.
	snapshotEach = 10 * time.Minute
	// Resources per page of a snapshot.
	snapshotPage = 2000
	// Follower connect snapshots are staggered across a jittered window so
	// multi-replica reconnect storms do not flood the control plane simultaneously.
	defaultFollowerSnapshotMin = 5 * time.Second
	defaultFollowerSnapshotMax = 20 * time.Second
	// How long a resource is an orphan, over two snapshots at least, before
	// what it left behind is removed: a row the control plane is still
	// creating, or one it lost to a mistake soon undone, is spared.
	orphanGrace = 10 * time.Minute
	// What the agent logged is sent this often.
	logsEach = 10 * time.Second
	// Changes are sent in batches, this often at most.
	flushEach  = 250 * time.Millisecond
	minBackoff = time.Second
	maxBackoff = 30 * time.Second
)

// Cluster is the worker's side of the contract: a driver, and what the agent
// reports about the cluster.
type Cluster interface {
	worker.Driver
	// Configure applies the settings the control plane sent.
	Configure(cfg worker.Config)
	// Watch reports the resources whose objects change, until ctx ends; with
	// none, that the cluster's objects are known.
	Watch(ctx context.Context, changed func(...*workerv1.Object)) error
	// Identify tells which worker it serves, as the control plane said.
	Identify(worker string)
	// Lead tells, until ctx ends, whether this agent leads its worker's
	// agents in the cluster; it stands while eligible says it may, and steps
	// down when it no longer may.
	Lead(ctx context.Context, identity string, eligible func() bool, leading func(bool))
	// Rollout and RollOut read and change the release the agents' own
	// Deployment runs; worker.ErrNoSelfUpgrade where their chart forbids it.
	Rollout(ctx context.Context) (worker.Rollout, error)
	RollOut(ctx context.Context, image string) error
	// Recall and Remember keep what the agent saw of the control plane
	// across its restarts.
	Recall(ctx context.Context) (worker.Memory, error)
	Remember(ctx context.Context, m worker.Memory) error
	// Statuses are what the cluster holds of each resource of this worker.
	Statuses() ([]*workerv1.ObjectStatus, error)
	// Strangers count the objects agents of other workers, or of another
	// release of this one, made, by worker.
	Strangers(ctx context.Context) (map[string]uint32, error)
	Inventory(ctx context.Context) (*workerv1.Inventory, error)
	// Kinds are the kinds of resources it applies.
	Kinds() []string
	// Features are what it does besides, each at the versions it does.
	Features() []worker.Feature
	// CheckNetwork tries whether the cluster enforces network policies.
	CheckNetwork(ctx context.Context) *workerv1.NetworkPolicyCheck
	// Routes are the running workspaces as the gateway serves them.
	Routes() ([]gateway.Route, error)
	// Sidecars are the sidecars of running workspaces that run.
	Sidecars() ([]worker.SidecarTarget, error)
	// Routines are what its features have the leading agent do on its own.
	Routines() []worker.Routine
	// Usage samples what the workspaces use now: feature usage.
	Usage(ctx context.Context) (*workerv1.Usage, error)
	// TransferDigest is the transfer a volume is moved by and the digest of
	// its job's token: feature volume.transfer.
	TransferDigest(volume string) (transfer, digest string)
	// WatchExternalVolumes sets the worker's registered external PVCs observed
	// strictly read-only: feature volume.external_watch.
	WatchExternalVolumes(volumes []worker.ExternalVolume)
}

type Options struct {
	// Base URL of the control plane, e.g. https://idekube.example.org.
	URL      string
	Insecure bool
	Token    string
	// Where the token is read from at every dial, when it is not given:
	// a mounted Secret, which follows a rotation without a restart.
	TokenFile string
	Domain    string
	Scheme    string
	Version   string
	// Which agent this is among the worker's, e.g. its pod's UID.
	Instance string
	// Where the worker's agents tell their standing, as host:port; the host
	// resolves to each of them. Empty for an agent alone.
	Peers string
	// How long the agent goes on serving once told to stop: what Envoy, in
	// its pod, still serves needs its checks and its link meanwhile.
	Drain   time.Duration
	HTTP    *http.Client
	Cluster Cluster
	// Serves the worker's workspaces; none in tests.
	Gateway *gateway.Gateway
	// Told of what goes over the link; nil in tests.
	Observe link.Observer
	// What the agent logs, sent to the control plane; nil sends nothing.
	Journal *Journal
	// Enables /debug/pprof/* endpoints on the ops HTTP listener.
	PprofEnabled bool
	// Concurrent workers configuring workspace sidecars; 0 defaults to 48,
	// clamped to [1, 512].
	SidecarPushers int
	// Optional Prometheus registerer for bounded agent metrics; nil in tests.
	Metrics prometheus.Registerer
	Log     *slog.Logger
}

type Agent struct {
	Options
	// Closed once the first settings arrived; commands wait for it.
	configured chan struct{}
	configure  sync.Once
	// Signalled when the gateway's routes may have changed, when sidecars
	// may have to be configured, and each routine when it may have work.
	reroute        chan struct{}
	residecar      chan struct{}
	recheckTLS     chan struct{}
	recheckNetwork chan struct{}
	reconfigured   chan struct{}
	syncExt        chan struct{}
	routines       []routine
	// What each workspace's sidecar was configured with; under mu.
	pushed          map[string]configured
	sidecarDirty    sidecarDirty
	sidecarHTTP     *http.Client
	sidecarTLS      *sidecarTLSState
	sidecarMTLSHTTP *http.Client
	sidecarMetrics  *sidecarMetrics
	// Drawn when the agent starts, told with each hello.
	boot        string
	revisions   *revisions
	mu          sync.Mutex
	changed     map[ref]bool
	conn        *link.Conn
	externalURL string
	// Claims of volumes the control plane no longer has, at the last snapshot.
	orphans atomic.Int64
	// Resources the control plane had no row for, since when.
	strays map[ref]time.Time
	// What it saw of the control plane, as it keeps it; under mu.
	memory worker.Memory
	// When it last told the control plane all its cluster holds; under mu.
	synced time.Time
	// Whether it started remembering no control plane; under mu.
	fresh bool
	// Per-link reporting, snapshot negotiation, and external-volume sync state; under mu.
	told    reportState
	snap    snapshotState
	extSync extSync
	// The worker's settings and the control plane's release, as last said;
	// under mu.
	settings   worker.Config
	lastConfig []byte
	release    string
	// Whether it leads the worker's agents in the cluster: the leader alone
	// removes orphans, checks the network, reports the inventory, checks
	// sidecar TLS renewals and runs self-upgrades. Sidecar configuration pushes
	// are sharded across active agents via Rendezvous hashing.
	leading atomic.Bool
	// Explicit operational mode (Normal, Draining, ManualHold, SafetyHold),
	// updated atomically alongside memory so concurrent loops never observe a
	// split state during ManualHold <-> Draining transitions.
	opMode atomic.Int32
	// A sample of what workspaces use is being taken.
	sampling atomic.Bool
	// The last check of network policies, reported with the inventory, at
	// once when checked is signalled.
	network atomic.Pointer[workerv1.NetworkPolicyCheck]
	checked chan struct{}
	// Signalled when what the agent tells of itself changed.
	health       chan struct{}
	becameLeader chan struct{}
	standing     standing
	deps         depsCache
	meterSeq     atomic.Uint64
	// Optional test overrides for follower snapshot stagger bounds, steady probe
	// timeout, and full-sweep coalescing window.
	followerSnapshotMin   time.Duration
	followerSnapshotMax   time.Duration
	sidecarBgProbeTimeout time.Duration
	sidecarFullDebounce   time.Duration
	// Asks the peers in tests.
	askPeers func() bool
}

func New(o Options) *Agent {
	o.SidecarPushers = clampSidecarPushers(o.SidecarPushers)
	tlsState := &sidecarTLSState{}
	a := &Agent{Options: o, configured: make(chan struct{}), reroute: make(chan struct{}, 1), checked: make(chan struct{}, 1), health: make(chan struct{}, 1), becameLeader: make(chan struct{}, 1), revisions: newRevisions(),
		changed: map[ref]bool{}, boot: crand.Text(), strays: map[ref]time.Time{},
		residecar: make(chan struct{}, 1), recheckTLS: make(chan struct{}, 1), recheckNetwork: make(chan struct{}, 1), reconfigured: make(chan struct{}, 1),
		syncExt:         make(chan struct{}, 1),
		pushed:          map[string]configured{},
		sidecarDirty:    sidecarDirty{ids: map[string]struct{}{}},
		sidecarHTTP:     newSidecarHTTPClient(o.SidecarPushers),
		sidecarTLS:      tlsState,
		sidecarMTLSHTTP: newSidecarMTLSClient(tlsState, o.SidecarPushers),
		sidecarMetrics:  newSidecarMetrics(o.Metrics)}
	for _, r := range o.Cluster.Routines() {
		a.routines = append(a.routines, routine{Routine: r, wake: make(chan struct{}, 1)})
	}
	if w, ok := o.Cluster.(interface{ OnSidecarPeersChanged(func()) }); ok {
		w.OnSidecarPeersChanged(a.signalSidecars)
	}
	return a
}

// Ready tells whether the agent serves workspaces: it is not leaving, it has
// completed at least one control-plane handshake, it knows the cluster's
// objects and the gateway is served. After the initial handshake, losing the
// link only fails Ready when another agent holds one, so a control-plane
// restart keeps existing workspaces serving cached sessions while a single
// disconnected agent leaves the active gateway and sidecar sharding ring
// immediately. Cluster-wide worker draining keeps Ready true so volume-archival
// transfer jobs can still reach the agent Service on :8081.
func (a *Agent) Ready() error {
	if a.standing.left() {
		return errors.New("the agent is leaving")
	}
	if !a.standing.hasLinked() {
		return errors.New("waiting for initial control plane connection")
	}
	if !a.standing.connected() && a.hasLinkedPeer() {
		return errors.New("disconnected (another agent holds the active connection)")
	}
	if w, ok := a.Cluster.(interface{ Watched() bool }); ok {
		if !w.Watched() {
			return errors.New("cluster state is still syncing")
		}
	} else if _, err := a.Cluster.Routes(); err != nil {
		return errors.New("cluster state is still syncing")
	}
	if a.Gateway != nil && !a.Gateway.Serving() {
		return errors.New("workspace routing is not ready yet")
	}
	return nil
}

// OrphanClaims is how many claims of volumes the control plane no longer
// has were found by the last snapshot.
func (a *Agent) OrphanClaims() int64 {
	return a.orphans.Load()
}

// Leading reports whether the agent leads the worker's agents in its cluster.
func (a *Agent) Leading() bool {
	return a.leading.Load()
}

// Connected reports whether the link to the control plane is up.
func (a *Agent) Connected() bool {
	return a.link() != nil && a.standing.connected()
}

func (a *Agent) link() *link.Conn {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.conn
}

// agentMode is the explicit operational mode of an agent.
type agentMode int32

const (
	modeNormal agentMode = iota
	modeDraining
	modeManualHold
	modeSafetyHold
)

func (m agentMode) allowsCommands() bool    { return m == modeNormal || m == modeDraining }
func (m agentMode) allowsBackground() bool  { return m == modeNormal }
func (m agentMode) allowsSidecarPush() bool { return m == modeNormal }

func computeAgentMode(m worker.Memory, draining bool) agentMode {
	switch m.EffectiveHoldKind() {
	case worker.HoldSafetyFence:
		return modeSafetyHold
	case worker.HoldManual:
		return modeManualHold
	default:
		if draining {
			return modeDraining
		}
		return modeNormal
	}
}

func (a *Agent) mode() agentMode { return agentMode(a.opMode.Load()) }

type extSyncState uint8

const (
	extPending extSyncState = iota
	extSynced
	extStale
	extUnsupported
)

type extSync struct {
	conn        *link.Conn
	state       extSyncState
	version     string
	wantVersion string
}

type digestMode uint8

const (
	digestUnknown digestMode = iota
	digestSupported
	digestUnsupported
)

// reportState is what an agent last told over a link of how it fares and,
// leading, of its cluster's nodes.
type reportState struct {
	conn        *link.Conn
	health      *workerv1.Health
	inventory   *workerv1.Inventory
	inventoryAt time.Time
}

// snapshotState tracks per-link snapshot completion and brief-digest support,
// separated from reportState so report() never clobbers snapshot state.
type snapshotState struct {
	conn        *link.Conn
	snapshotted bool
	digest      digestMode
}

// Run keeps a link to the control plane until ctx ends; it then leaves,
// and serves for Drain longer.
func (a *Agent) Run(stop context.Context) {
	ctx, end := context.WithCancel(context.WithoutCancel(stop))
	defer end()
	go func() {
		select {
		case <-ctx.Done():
			return
		case <-stop.Done():
		}
		a.Leave()
		select {
		case <-ctx.Done():
		case <-time.After(a.Drain):
		}
		end()
	}()
	for ctx.Err() == nil {
		memory, err := a.Cluster.Recall(ctx)
		if err == nil {
			a.mu.Lock()
			a.memory, a.fresh = memory, memory.Installation == ""
			a.mu.Unlock()
			break
		}
		// Without it, a database gone back would go unnoticed.
		a.Log.Error("reading what the agent kept failed", "error", err)
		select {
		case <-ctx.Done():
		case <-time.After(maxBackoff):
		}
	}
	if reason := a.Held(); reason != "" {
		a.Log.Warn("the worker is in maintenance: the cluster is held as it is", "reason", reason)
	}
	var led sync.WaitGroup
	// Waited for, so that a lease it held is handed back before the agent exits.
	defer led.Wait()
	led.Go(func() {
		a.Cluster.Lead(ctx, a.Instance, a.eligible, func(leading bool) {
			if a.leading.Swap(leading) != leading {
				if leading {
					if _, err := a.refreshMemory(ctx); err != nil && ctx.Err() == nil {
						a.Log.Warn("reloading shared agent memory on leadership failed", "error", err)
					}
					select {
					case a.becameLeader <- struct{}{}:
					default:
					}
					a.signalNetworkCheck()
				}
				a.Log.Info("leading the worker's agents in the cluster", "leading", leading)
				a.signal()
				a.tell()
			}
		})
	})
	go a.watch(ctx)
	go a.checkNetwork(ctx)
	go a.pushToSidecars(ctx)
	go a.checkSidecarTLS(ctx)
	for _, r := range a.routines {
		go a.repeat(ctx, r)
	}
	go a.followRelease(ctx)
	if a.Gateway != nil {
		go a.serve(ctx)
	}
	backoff := minBackoff
	for ctx.Err() == nil {
		began := time.Now()
		err := a.session(ctx)
		if ctx.Err() != nil {
			return
		}
		if time.Since(began) > maxBackoff {
			backoff = minBackoff
		}
		a.Log.Warn("the link to the control plane ended", "error", err, "retry_in", backoff)
		select {
		case <-ctx.Done():
		case <-time.After(backoff + rand.N(backoff/2)):
		}
		backoff = min(2*backoff, maxBackoff)
	}
}

func (a *Agent) watch(ctx context.Context) {
	for ctx.Err() == nil {
		err := a.Cluster.Watch(ctx, a.note)
		if ctx.Err() == nil {
			a.Log.Error("watching the cluster failed", "error", err)
			select {
			case <-ctx.Done():
			case <-time.After(maxBackoff):
			}
		}
	}
}

// ref names a resource, as a map key.
type ref struct{ kind, id string }

// note remembers resources whose objects changed until they are sent.
func (a *Agent) note(objects ...*workerv1.Object) {
	if len(objects) == 0 {
		a.signal()
		return
	}
	if len(objects) == 1 {
		o := objects[0]
		if o.Kind == worker.Workspace {
			a.signalRoutesAndRoutines()
			if o.Id != "" {
				a.markDirtySidecar(o.Id)
			}
		}
		a.mu.Lock()
		a.changed[ref{o.Kind, o.Id}] = true
		a.mu.Unlock()
		return
	}
	var workspaces []string
	hasWorkspace := false
	for _, o := range objects {
		if o.Kind == worker.Workspace {
			hasWorkspace = true
			if o.Id != "" {
				workspaces = append(workspaces, o.Id)
			}
		}
	}
	if hasWorkspace {
		a.signalRoutesAndRoutines()
		if len(workspaces) > 0 {
			a.markDirtySidecars(workspaces...)
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, o := range objects {
		a.changed[ref{o.Kind, o.Id}] = true
	}
}

func (a *Agent) drain() []*workerv1.Object {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []*workerv1.Object
	for o := range a.changed {
		out = append(out, worker.Ref(o.kind, o.id))
	}
	clear(a.changed)
	return out
}

// tell has the control plane told how the agent fares.
func (a *Agent) tell() {
	select {
	case a.health <- struct{}{}:
	default:
	}
}

func (a *Agent) signal() {
	a.signalRoutesAndRoutines()
	a.signalSidecars()
}

func (a *Agent) signalNetworkCheck() {
	if a.recheckNetwork == nil {
		return
	}
	select {
	case a.recheckNetwork <- struct{}{}:
	default:
	}
}

func (a *Agent) signalRoutesAndRoutines() {
	select {
	case a.reroute <- struct{}{}:
	default:
	}
	for _, r := range a.routines {
		select {
		case r.wake <- struct{}{}:
		default:
		}
	}
}

// signalSidecars requests a full sidecar sweep, avoiding unnecessary gateway
// xDS route rebuilds when only sidecar membership or revisions change.
func (a *Agent) signalSidecars() {
	a.sidecarDirty.markFull(a.residecar)
}

func (a *Agent) markDirtySidecar(id string) {
	a.sidecarDirty.markOne(a.residecar, id)
}

func (a *Agent) markDirtySidecars(ids ...string) {
	a.sidecarDirty.markMany(a.residecar, ids)
}

// token is the worker's token as it is now.
func (a *Agent) token() string {
	if a.TokenFile == "" {
		return a.Token
	}
	raw, err := os.ReadFile(a.TokenFile)
	if err != nil {
		a.Log.Error("reading the worker's token failed", "error", err)
		return a.Token
	}
	return strings.TrimSpace(string(raw))
}

func (a *Agent) attach(conn *link.Conn) {
	a.mu.Lock()
	a.conn = conn
	a.standing.link(conn != nil)
	a.mu.Unlock()
	a.signalSidecars()
}

// ControlPlaneURL accepts HTTP and WebSocket origins with an optional base
// path. Plaintext requires an explicit development opt-in.
func ControlPlaneURL(raw string, insecure bool) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || u.ForceQuery || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("expected a control plane URL without credentials, query or fragment")
	}
	switch u.Scheme {
	case "https", "wss":
	case "http", "ws":
		if !insecure {
			return "", errors.New("the worker link requires https or wss unless IDEKUBE_INSECURE is set for development")
		}
	default:
		return "", errors.New("unsupported control plane URL scheme")
	}
	return strings.TrimRight(u.String(), "/"), nil
}

func (a *Agent) session(ctx context.Context) error {
	base, err := ControlPlaneURL(a.URL, a.Insecure)
	if err != nil {
		return err
	}
	var client http.Client
	if a.HTTP != nil {
		client = *a.HTTP
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	// A replica that accepted the connection while it shut down may never answer.
	handshake, cancel := context.WithTimeout(ctx, helloTimeout)
	ws, response, err := websocket.Dial(handshake, base+"/v1/workers/connect", &websocket.DialOptions{
		HTTPClient:      &client,
		HTTPHeader:      http.Header{"Authorization": {"Bearer " + a.token()}},
		CompressionMode: link.Compression,
	})
	cancel()
	if err != nil {
		if response != nil {
			return fmt.Errorf("%w (HTTP %d)", err, response.StatusCode)
		}
		return err
	}
	// No command of this link runs before its settings were applied: until
	// then the agent does not know whether the control plane's state went
	// back, which holds the cluster as it is.
	ready := make(chan struct{})
	conn := link.New(ctx, ws, a.handle(ready), a.Observe, a.Log)
	ended := make(chan error, 1)
	go func() { ended <- conn.Run() }()
	defer conn.Close(websocket.StatusNormalClosure, "")

	a.mu.Lock()
	// Until a snapshot reached the control plane: a link may drop before.
	fresh := a.fresh && a.synced.IsZero()
	a.mu.Unlock()
	hello, cancel := context.WithTimeout(ctx, helloTimeout)
	reply, err := conn.Call(hello, &workerv1.Frame{Body: &workerv1.Frame_Hello{Hello: &workerv1.Hello{
		Version: a.Version, Protocol: link.Protocol, Domain: a.Domain, Scheme: a.Scheme, Kinds: a.Cluster.Kinds(), Features: worker.FeatureNames(a.Cluster.Features()),
		Instance: a.Instance, Boot: a.boot, Fresh: fresh,
	}}})
	cancel()
	if err != nil {
		return fmt.Errorf("hello: %w", err)
	}
	configure := reply.GetConfigure()
	if configure == nil {
		return errors.New("hello was not answered with settings")
	}
	if err := a.apply(ctx, configure); err != nil {
		return err
	}
	// Reset per-session link states BEFORE close(ready) so notices arriving
	// immediately after handshake cannot race with session initialization.
	a.mu.Lock()
	a.told = reportState{conn: conn}
	a.snap = snapshotState{conn: conn}
	a.extSync = extSync{conn: conn, state: extPending}
	held, heldRestoreID, heldEpoch := a.memory.Maintenance, a.memory.RestoreID, a.memory.Epoch
	a.mu.Unlock()
	close(ready)
	a.Log.Info("connected to the control plane", "worker", configure.Worker)
	a.attach(conn)
	defer a.attach(nil)
	if err := conn.Notify(&workerv1.Frame{Body: &workerv1.Frame_Maintenance{Maintenance: &workerv1.Maintenance{
		Reason: held, RestoreId: heldRestoreID, Epoch: heldEpoch,
	}}}); err != nil {
		return err
	}

	// Sync registered external PVCs before the initial snapshot so read-only
	// external statuses are accurate from the very first Diff.
	if slices.Contains(a.Cluster.Features(), worker.ExternalVolumeWatch) {
		if err := a.syncExternalVolumes(ctx, conn); err != nil {
			return fmt.Errorf("external volumes: %w", err)
		}
	}

	// Stagger non-leader connect snapshots across a jittered window so
	// multi-replica reconnects do not flood the control plane with simultaneous
	// 25k-object snapshots while still initializing per-session state cleanly.
	if !a.leading.Load() {
		if delay := a.followerSnapshotDelay(); delay > 0 {
			a.report(ctx, conn)
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case err := <-ended:
				timer.Stop()
				return err
			case <-a.becameLeader:
				timer.Stop()
			case <-timer.C:
			}
		}
	}

	// What changed while the link was down is in the snapshot, which the
	// control plane compares with its rows.
	a.drain()
	if err := a.snapshot(ctx, conn, false); err != nil {
		return fmt.Errorf("snapshot: %w", err)
	}
	a.report(ctx, conn)
	a.sendLogs(conn)

	flush := time.NewTicker(flushEach)
	logs := time.NewTicker(logsEach)
	defer logs.Stop()
	inventory := time.NewTicker(inventoryEach)
	snapshot := time.NewTicker(snapshotEach)
	usage := time.NewTicker(usageEach)
	defer usage.Stop()
	defer flush.Stop()
	defer inventory.Stop()
	defer snapshot.Stop()
	extRetry := time.NewTimer(0)
	extRetry.Stop()
	defer extRetry.Stop()
	extBackoff := minBackoff
	runExtSync := func() {
		if !slices.Contains(a.Cluster.Features(), worker.ExternalVolumeWatch) {
			return
		}
		if err := a.syncExternalVolumes(ctx, conn); err != nil {
			a.Log.Warn("syncing registered external volumes failed", "error", err, "retry_in", extBackoff)
			extRetry.Reset(extBackoff)
			extBackoff = min(2*extBackoff, maxBackoff)
			return
		}
		extRetry.Stop()
		extBackoff = minBackoff
	}
	for {
		select {
		case err := <-ended:
			return err
		case <-logs.C:
			a.sendLogs(conn)
		case <-flush.C:
			if changed := a.drain(); len(changed) > 0 {
				if err := conn.Notify(&workerv1.Frame{Body: &workerv1.Frame_Changed{Changed: &workerv1.Changed{Objects: changed}}}); err != nil {
					a.note(changed...)
				}
			}
		case <-inventory.C:
			a.report(ctx, conn)
		case <-usage.C:
			// Asking every node may take a while: the session goes on meanwhile.
			if a.sampling.CompareAndSwap(false, true) {
				go func() {
					defer a.sampling.Store(false)
					a.sendUsage(ctx, conn)
				}()
			}
		case <-a.checked:
			a.report(ctx, conn)
		case <-a.health:
			a.report(ctx, conn)
		case <-a.syncExt:
			runExtSync()
		case <-extRetry.C:
			runExtSync()
		case <-a.reconfigured:
			if !a.leading.Load() {
				continue
			}
			if err := a.snapshot(ctx, conn, false); err != nil {
				a.Log.Warn("telling what the cluster holds failed", "error", err)
			}
		case <-snapshot.C:
			if !a.leading.Load() {
				continue
			}
			if err := a.snapshot(ctx, conn, true); err != nil {
				a.Log.Warn("telling what the cluster holds failed", "error", err)
			}
		}
	}
}

func (a *Agent) apply(ctx context.Context, configure *workerv1.Configure) error {
	if err := a.assess(ctx, configure); err != nil {
		return err
	}
	cfg := worker.DefaultConfig()
	if err := json.Unmarshal(configure.Config, &cfg); err != nil {
		return fmt.Errorf("settings: %w", err)
	}
	if changed, err := a.sidecarTLS.update(configure.SidecarTls); err != nil {
		return fmt.Errorf("sidecar tls: %w", err)
	} else if changed {
		if tr, ok := a.sidecarMTLSHTTP.Transport.(*http.Transport); ok {
			tr.CloseIdleConnections()
		}
		select {
		case a.recheckTLS <- struct{}{}:
		default:
		}
	}
	a.Cluster.Configure(cfg)
	a.Cluster.Identify(configure.WorkerId)
	a.mu.Lock()
	configChanged := a.lastConfig != nil && !bytes.Equal(a.lastConfig, configure.Config)
	sidecarChanged := a.lastConfig != nil && a.settings.Sidecar.Image != cfg.Sidecar.Image
	a.lastConfig = bytes.Clone(configure.Config)
	a.settings, a.release = cfg, configure.Version
	a.externalURL = configure.ExternalUrl
	a.mu.Unlock()
	a.configure.Do(func() { close(a.configured) })
	a.signal()
	if sidecarChanged {
		a.signalNetworkCheck()
	}
	if configChanged && a.reconfigured != nil {
		select {
		case a.reconfigured <- struct{}{}:
		default:
		}
	}
	return nil
}

func (a *Agent) followerSnapshotDelay() time.Duration {
	lo, hi := a.followerSnapshotMin, a.followerSnapshotMax
	if lo == 0 && hi == 0 {
		if a.Peers == "" {
			return 0
		}
		lo, hi = defaultFollowerSnapshotMin, defaultFollowerSnapshotMax
	}
	if hi <= lo {
		return lo
	}
	return lo + rand.N(hi-lo)
}

// sendUsage tells, as the leading agent of a worker that samples it, what
// its workspaces, their volumes and its nodes use, a page at a time, the
// last saying so. When feature meter.v1 is enabled, it also emits unsampled
// monotonic workspace meter checkpoints from the same kubelet scrape.
func (a *Agent) sendUsage(ctx context.Context, conn *link.Conn) {
	if !a.leading.Load() {
		return
	}
	features := a.Cluster.Features()
	wantUsage := slices.Contains(features, worker.Usage)
	wantMeter := slices.Contains(features, worker.Meter)
	if !wantUsage && !wantMeter {
		return
	}
	sampleCtx, cancel := context.WithTimeout(ctx, usageTimeout)
	defer cancel()
	var (
		usage  *workerv1.Usage
		meters []*workerv1.WorkspaceMeter
		err    error
	)
	if mc, ok := a.Cluster.(interface {
		UsageAndMeter(context.Context) (*workerv1.Usage, []*workerv1.WorkspaceMeter, error)
	}); ok {
		usage, meters, err = mc.UsageAndMeter(sampleCtx)
	} else if wantUsage {
		usage, err = a.Cluster.Usage(sampleCtx)
	}
	if err != nil {
		a.Log.Warn("sampling what workspaces use failed", "error", err)
		return
	}
	if wantUsage && usage != nil {
		for _, page := range usagePages(usage, usagePage) {
			if err := conn.Notify(&workerv1.Frame{Body: &workerv1.Frame_Usage{Usage: page}}); err != nil {
				a.Log.Warn("telling what workspaces use failed", "error", err)
				return
			}
		}
	}
	if wantMeter && len(meters) > 0 {
		at := time.Now().Unix()
		if usage != nil && usage.At != 0 {
			at = usage.At
		}
		seq := a.meterSeq.Add(1)
		for _, page := range meterPages(at, a.boot, seq, meters, usagePage) {
			if err := conn.Notify(&workerv1.Frame{Body: &workerv1.Frame_MeterReport{MeterReport: page}}); err != nil {
				a.Log.Warn("telling workspace meter checkpoints failed", "error", err)
				return
			}
		}
	}
}

// usagePages splits a sample into frames of at most n of each kind, every
// one of the same window; the last says so.
func usagePages(u *workerv1.Usage, n int) []*workerv1.Usage {
	var pages []*workerv1.Usage
	for i := 0; i == 0 || i < len(u.Workspaces) || i < len(u.Volumes) || i < len(u.Nodes) || i < len(u.StorageClasses); i += n {
		cut := func(l int) (int, int) { return min(i, l), min(i+n, l) }
		page := &workerv1.Usage{At: u.At, WindowS: u.WindowS}
		from, to := cut(len(u.Workspaces))
		page.Workspaces = u.Workspaces[from:to]
		from, to = cut(len(u.Volumes))
		page.Volumes = u.Volumes[from:to]
		from, to = cut(len(u.Nodes))
		page.Nodes = u.Nodes[from:to]
		from, to = cut(len(u.StorageClasses))
		page.StorageClasses = u.StorageClasses[from:to]
		pages = append(pages, page)
	}
	pages[len(pages)-1].Last = true
	return pages
}

func meterPages(at int64, boot string, seq uint64, meters []*workerv1.WorkspaceMeter, n int) []*workerv1.MeterReport {
	var pages []*workerv1.MeterReport
	for i := 0; i == 0 || i < len(meters); i += n {
		end := min(i+n, len(meters))
		pages = append(pages, &workerv1.MeterReport{
			At:         at,
			Boot:       boot,
			Sequence:   seq,
			Workspaces: meters[i:end],
		})
	}
	pages[len(pages)-1].Last = true
	return pages
}

func (a *Agent) report(ctx context.Context, conn *link.Conn) {
	ctx, cancel := context.WithTimeout(ctx, link.CommandTimeout)
	defer cancel()
	health := &workerv1.Health{Leading: a.leading.Load(), Leaving: a.standing.left()}
	if err := a.Ready(); err != nil {
		health.Unready = err.Error()
	}
	a.mu.Lock()
	if !a.synced.IsZero() {
		health.SyncedAt = a.synced.Unix()
	}
	a.mu.Unlock()
	a.mu.Lock()
	told := a.told
	if told.conn != conn {
		told = reportState{conn: conn}
	}
	a.mu.Unlock()
	// What the control plane keeps of either until it changes: each is sent
	// when it does, and once on every link.
	if told.health == nil || !proto.Equal(health, told.health) {
		if err := conn.Notify(&workerv1.Frame{Body: &workerv1.Frame_Health{Health: health}}); err != nil {
			a.Log.Warn("reporting how the agent fares failed", "error", err)
		} else {
			told.health = health
		}
	}
	defer func() {
		a.mu.Lock()
		if a.told.conn == nil || a.told.conn == conn {
			a.told = told
		}
		a.mu.Unlock()
	}()
	if !a.leading.Load() {
		return
	}
	inventory, err := a.Cluster.Inventory(ctx)
	if err == nil {
		inventory.NetworkPolicies = a.network.Load()
		// The same again goes only as often as tells that it is still so.
		if told.inventory != nil && proto.Equal(inventory, told.inventory) && time.Since(told.inventoryAt) < inventoryAgain {
			return
		}
		sent := proto.CloneOf(inventory)
		sent.ReportedAt = time.Now().UnixNano()
		if err = conn.Notify(&workerv1.Frame{Body: &workerv1.Frame_Inventory{Inventory: sent}}); err == nil {
			told.inventory, told.inventoryAt = inventory, time.Now()
		}
	}
	if err != nil {
		a.Log.Warn("reporting the inventory failed", "error", err)
	}
}

// checkNetwork checks whether network policies are enforced once the
// settings arrive and this agent leads, and then periodically.
func (a *Agent) checkNetwork(ctx context.Context) {
	select {
	case <-ctx.Done():
		return
	case <-a.configured:
	}
	for {
		// In maintenance or draining the cluster's background checks pause;
		// and one agent checks for all.
		for !a.mode().allowsBackground() || !a.leading.Load() {
			select {
			case <-ctx.Done():
				return
			case <-a.recheckNetwork:
			}
		}
		select {
		case <-a.recheckNetwork:
		default:
		}
		check := a.Cluster.CheckNetwork(ctx)
		a.network.Store(check)
		a.Log.Info("checked network policies", "state", check.State, "message", check.Message)
		select {
		case a.checked <- struct{}{}:
		default:
		}
		if check.State == worker.NetworkUnknown {
			timer := time.NewTimer(networkRetryEach)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-a.recheckNetwork:
				timer.Stop()
			case <-timer.C:
			}
			continue
		}
		timer := time.NewTimer(networkCheckEach)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

const maxExternalVolumePages = 1024

// syncExternalVolumes fetches the worker's registered external PVCs in bounded
// pages and updates the cluster's read-only watch mapping. An older control
// plane that does not serve ListExternalVolumes is ignored gracefully.
func (a *Agent) syncExternalVolumes(ctx context.Context, conn *link.Conn) error {
	a.mu.Lock()
	if a.extSync.conn != conn {
		a.extSync = extSync{conn: conn, state: extPending}
	}
	if a.extSync.state == extUnsupported || a.extSync.state == extSynced {
		a.mu.Unlock()
		return nil
	}
	a.mu.Unlock()

	for range 3 {
		var (
			cursor  string
			version string
			all     []worker.ExternalVolume
			changed bool
			done    bool
		)
		for page := range maxExternalVolumePages {
			call, cancel := context.WithTimeout(ctx, link.CommandTimeout)
			reply, err := conn.Call(call, &workerv1.Frame{Body: &workerv1.Frame_ListExternalVolumes{
				ListExternalVolumes: &workerv1.ListExternalVolumes{Cursor: cursor},
			}})
			cancel()
			if remote, ok := errors.AsType[link.RemoteError](err); ok && remote.Code == workerv1.ErrorCode_ERROR_CODE_UNSUPPORTED {
				a.mu.Lock()
				if a.extSync.conn == conn {
					a.extSync.state = extUnsupported
				}
				a.mu.Unlock()
				return nil
			}
			if err != nil {
				return err
			}
			res := reply.GetExternalVolumesPage()
			if res == nil {
				return errors.New("list external volumes was not answered with a page")
			}
			if page == 0 {
				version = res.Version
			} else if res.Version != version {
				changed = true
				break
			}
			for _, v := range res.Volumes {
				all = append(all, worker.ExternalVolume{ID: v.Id, Claim: v.Claim, Shared: v.Shared})
			}
			if res.NextCursor == "" {
				done = true
				break
			}
			if res.NextCursor <= cursor {
				return errors.New("external volume list cursor did not advance")
			}
			cursor = res.NextCursor
		}
		if changed {
			continue
		}
		if !done {
			return errors.New("external volume list exceeded page limit")
		}
		a.mu.Lock()
		if a.extSync.conn != conn {
			a.mu.Unlock()
			return nil
		}
		if a.extSync.state == extPending || a.extSync.wantVersion == version {
			a.extSync.version = version
			a.extSync.state = extSynced
			a.mu.Unlock()
			a.Cluster.WatchExternalVolumes(all)
			return nil
		}
		a.mu.Unlock()
	}
	select {
	case a.syncExt <- struct{}{}:
	default:
	}
	return nil
}

// snapshot tells the control plane, page by page, all the cluster holds;
// it answers with the resources it has no row for, whose leftovers are
// removed once they were orphans for a while. A brief one first asks
// whether anything changed on either side since the link's last whole
// one, and sends the whole only if so, or if the control plane does not
// know to answer.
func (a *Agent) snapshot(ctx context.Context, conn *link.Conn, brief bool) error {
	// An agent that just started links before its informers know the
	// cluster: it waits for them rather than for another link.
	statuses, err := a.Cluster.Statuses()
	wait := time.NewTicker(time.Second)
	defer wait.Stop()
	for err != nil && ctx.Err() == nil {
		select {
		case <-ctx.Done():
		case <-conn.Done():
			return link.ErrClosed
		case <-wait.C:
			statuses, err = a.Cluster.Statuses()
		}
	}
	if err != nil {
		return err
	}
	a.mu.Lock()
	brief = brief && a.snap.conn == conn && a.snap.snapshotted && a.snap.digest != digestUnsupported
	a.mu.Unlock()
	if brief {
		call, cancel := context.WithTimeout(ctx, link.CommandTimeout)
		reply, err := conn.Call(call, &workerv1.Frame{Body: &workerv1.Frame_Digest{Digest: &workerv1.Digest{
			Objects: uint32(len(statuses)), Hash: worker.Digest(statuses),
		}}})
		cancel()
		remote, answered := errors.AsType[link.RemoteError](err)
		switch {
		case answered && remote.Code == workerv1.ErrorCode_ERROR_CODE_UNSUPPORTED:
			a.mu.Lock()
			if a.snap.conn == conn {
				a.snap.digest = digestUnsupported
			}
			a.mu.Unlock()
		case err != nil:
			return err
		case reply.GetDigested().GetUnchanged():
			a.mu.Lock()
			if a.snap.conn == conn {
				a.snap.digest = digestSupported
			}
			a.synced = time.Now()
			a.mu.Unlock()
			return a.prune(ctx, reply.GetDigested().GetOrphans())
		default:
			a.mu.Lock()
			if a.snap.conn == conn {
				a.snap.digest = digestSupported
			}
			a.mu.Unlock()
		}
	}
	var orphans []*workerv1.Object
	for page := 0; page == 0 || page*snapshotPage < len(statuses); page++ {
		objects := statuses[min(page*snapshotPage, len(statuses)):min((page+1)*snapshotPage, len(statuses))]
		last := (page+1)*snapshotPage >= len(statuses)
		var strangers map[string]uint32
		if last {
			strangers, err = a.Cluster.Strangers(ctx)
			if err != nil {
				return err
			}
		}
		call, cancel := context.WithTimeout(ctx, link.CommandTimeout)
		reply, err := conn.Call(call, &workerv1.Frame{Body: &workerv1.Frame_Statuses{Statuses: &workerv1.Statuses{
			Objects: objects, Page: uint32(page), Last: last, Strangers: strangers,
		}}})
		cancel()
		if err != nil {
			return err
		}
		orphans = reply.GetOrphans().GetObjects()
	}
	a.mu.Lock()
	if a.snap.conn != conn {
		a.snap = snapshotState{conn: conn}
	}
	a.snap.snapshotted = true
	a.synced = time.Now()
	a.mu.Unlock()
	return a.prune(ctx, orphans)
}

// sendLogs sends what the agent logged since it last did; what cannot be
// sent waits for the next time.
func (a *Agent) sendLogs(conn *link.Conn) {
	if a.Journal == nil {
		return
	}
	logs := a.Journal.take()
	if logs == nil {
		return
	}
	if err := conn.Notify(&workerv1.Frame{Body: &workerv1.Frame_Logs{Logs: logs}}); err != nil {
		a.Journal.putBack(logs)
	}
}

// prune removes unrecognized workspaces and volumes the control plane has no
// row for, once they have been orphans for orphanGrace. Workspaces are deleted
// before volumes so pods terminate and PVC protection finalizers release.
// Never runs while held in maintenance or draining, and only on the leader.
func (a *Agent) prune(ctx context.Context, orphans []*workerv1.Object) error {
	if !a.mode().allowsBackground() || !a.leading.Load() {
		return nil
	}
	now := time.Now()
	strays := map[ref]time.Time{}
	var claims int64
	var dueWorkspaces, dueVolumes []*workerv1.Object
	for _, orphan := range orphans {
		key := ref{orphan.Kind, orphan.Id}
		since, ok := a.strays[key]
		if !ok {
			since = now
		}
		strays[key] = since
		if orphan.Kind == worker.Volume {
			claims++
		}
		if now.Sub(since) >= orphanGrace {
			if orphan.Kind == worker.Volume {
				dueVolumes = append(dueVolumes, orphan)
			} else {
				dueWorkspaces = append(dueWorkspaces, orphan)
			}
		}
	}
	a.strays = strays
	a.orphans.Store(claims)
	workspacesPending := false
	for _, orphan := range dueWorkspaces {
		a.Log.Info("removing the objects of a resource the control plane no longer has", "kind", orphan.Kind, "id", orphan.Id)
		removing, cancel := context.WithTimeout(ctx, link.CommandTimeout)
		seen, err := a.Cluster.Delete(removing, orphan)
		cancel()
		if errors.Is(err, worker.ErrForeignObject) {
			a.Log.Warn("refusing to prune workspace owned by another worker", "id", orphan.Id, "error", err)
			continue
		}
		if err != nil {
			return err
		}
		if seen.GetPhase() != workerv1.Phase_PHASE_ABSENT {
			workspacesPending = true
		}
	}
	// Wait until orphan workspaces finish terminating before deleting orphan PVCs.
	if workspacesPending {
		return nil
	}
	for _, orphan := range dueVolumes {
		a.Log.Info("removing the objects of a resource the control plane no longer has", "kind", orphan.Kind, "id", orphan.Id)
		removing, cancel := context.WithTimeout(ctx, link.CommandTimeout)
		_, err := a.Cluster.Delete(removing, orphan)
		cancel()
		if errors.Is(err, worker.ErrForeignObject) {
			a.Log.Warn("refusing to prune volume owned by another worker", "id", orphan.Id, "error", err)
			continue
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// Held is why the agent holds its cluster as it is, applying and removing
// nothing; empty when it does not.
func (a *Agent) Held() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.memory.Maintenance
}

const memoryCASRetries = 5

func sameMemory(a, b worker.Memory) bool {
	a.Version, b.Version = "", ""
	return a == b
}

func (a *Agent) refreshMemory(ctx context.Context) (worker.Memory, error) {
	m, err := a.Cluster.Recall(ctx)
	if err != nil {
		return worker.Memory{}, err
	}
	stored := m
	stored.Version = ""
	a.mu.Lock()
	a.memory = stored
	a.opMode.Store(int32(computeAgentMode(stored, a.mode() == modeDraining)))
	a.mu.Unlock()
	return m, nil
}

// updateMemory recalls the latest shared memory, computes the next state via
// mutate, and writes it with optimistic resourceVersion CAS, retrying on
// concurrent updates from peer agents.
func (a *Agent) updateMemory(ctx context.Context, mutate func(worker.Memory) worker.Memory) error {
	return a.updateMemoryMode(ctx, mutate, nil)
}

func (a *Agent) updateMemoryMode(ctx context.Context, mutate func(worker.Memory) worker.Memory, drainingOverride *bool) error {
	for range memoryCASRetries {
		before, err := a.Cluster.Recall(ctx)
		if err != nil {
			return fmt.Errorf("reading what the agent kept: %w", err)
		}
		next := mutate(before)
		next.Version = before.Version
		if sameMemory(before, next) {
			stored := before
			stored.Version = ""
			a.mu.Lock()
			prevMaint := a.memory.Maintenance
			prevMode := a.mode()
			draining := prevMode == modeDraining
			if drainingOverride != nil {
				draining = *drainingOverride
			}
			nextMode := computeAgentMode(stored, draining)
			a.memory = stored
			a.opMode.Store(int32(nextMode))
			conn := a.conn
			a.mu.Unlock()
			a.notifyModeChange(prevMode, nextMode)
			return a.notifyMaintenanceChange(conn, prevMaint, stored)
		}
		err = a.Cluster.Remember(ctx, next)
		if errors.Is(err, worker.ErrMemoryConflict) {
			continue
		}
		if err != nil {
			return fmt.Errorf("keeping what the agent saw: %w", err)
		}
		stored := next
		stored.Version = ""
		a.mu.Lock()
		prevMaint := a.memory.Maintenance
		prevMode := a.mode()
		draining := prevMode == modeDraining
		if drainingOverride != nil {
			draining = *drainingOverride
		}
		nextMode := computeAgentMode(stored, draining)
		a.memory = stored
		a.opMode.Store(int32(nextMode))
		conn := a.conn
		a.mu.Unlock()
		a.notifyModeChange(prevMode, nextMode)
		return a.notifyMaintenanceChange(conn, prevMaint, stored)
	}
	return fmt.Errorf("keeping what the agent saw: %w", worker.ErrMemoryConflict)
}

func (a *Agent) notifyModeChange(prevMode, nextMode agentMode) {
	if prevMode == nextMode {
		return
	}
	a.signalSidecars()
	if nextMode.allowsBackground() {
		a.signalNetworkCheck()
	}
}

func (a *Agent) notifyMaintenanceChange(conn *link.Conn, prevMaint string, next worker.Memory) error {
	if next.Maintenance == prevMaint {
		return nil
	}
	if next.Maintenance != "" {
		a.Log.Warn("the worker is in maintenance: the cluster is held as it is", "reason", next.Maintenance)
	} else {
		a.Log.Info("the worker was resumed", "epoch", next.Epoch)
		a.signalNetworkCheck()
	}
	a.signalSidecars()
	if conn == nil {
		return nil
	}
	return conn.Notify(&workerv1.Frame{Body: &workerv1.Frame_Maintenance{Maintenance: &workerv1.Maintenance{
		Reason: next.Maintenance, RestoreId: next.RestoreID, Epoch: next.Epoch,
	}}})
}

// assess compares what the control plane says of its state with what the
// agent saw before. A rotated restore fence or an epoch lower than one it saw
// means the control plane's database went back, e.g. was restored: the agent
// then holds its cluster as it is until an administrator resumes the worker,
// as the rows it would act on may be stale. Another installation or worker
// starts afresh. While an administrator drains a worker from manual
// maintenance, stop and archive commands are allowed while safety holds stay
// intact.
func (a *Agent) assess(ctx context.Context, configure *workerv1.Configure) error {
	draining := configure.Draining
	return a.updateMemoryMode(ctx, func(before worker.Memory) worker.Memory {
		next := before
		holdKind := before.EffectiveHoldKind()
		switch {
		case before.Installation != configure.Installation || before.Worker != configure.WorkerId:
			next = worker.Memory{
				Installation: configure.Installation,
				Worker:       configure.WorkerId,
				Epoch:        configure.Epoch,
				RestoreID:    configure.RestoreId,
			}
			holdKind = worker.HoldNone
		case before.RestoreID != "" && configure.RestoreId != "" && configure.RestoreId != before.RestoreID:
			if holdKind != worker.HoldSafetyFence {
				next.Maintenance = fmt.Sprintf("the control plane's database was restored (restore fence changed from %s to %s): "+
					"holding the cluster as it is", before.RestoreID, configure.RestoreId)
				next.HoldKind = worker.HoldSafetyFence
				holdKind = worker.HoldSafetyFence
			}
		case configure.Epoch < before.Epoch:
			if holdKind != worker.HoldSafetyFence {
				next.Maintenance = fmt.Sprintf("the control plane's state, of epoch %d, is older than this worker saw, of epoch %d: "+
					"its database may have been restored", configure.Epoch, before.Epoch)
				next.HoldKind = worker.HoldSafetyFence
				holdKind = worker.HoldSafetyFence
			}
		case configure.Draining && !configure.Maintenance && holdKind != worker.HoldSafetyFence:
			next.Maintenance = ""
			next.HoldKind = worker.HoldNone
			holdKind = worker.HoldNone
			next.Epoch = configure.Epoch
			if configure.RestoreId != "" {
				next.RestoreID = configure.RestoreId
			}
		case holdKind != worker.HoldNone:
			next.HoldKind = holdKind
		default:
			next.Epoch = configure.Epoch
			if configure.RestoreId != "" {
				next.RestoreID = configure.RestoreId
			}
		}
		if configure.Maintenance && holdKind == worker.HoldNone {
			next.Maintenance = worker.ManualMaintenance
			next.HoldKind = worker.HoldManual
		}
		return next
	}, &draining)
}

// resume leaves maintenance, as an administrator asked, and takes epoch and
// restoreID as the control plane's state from now on.
func (a *Agent) resume(ctx context.Context, epoch uint64, restoreID string) error {
	notDraining := false
	return a.updateMemoryMode(ctx, func(before worker.Memory) worker.Memory {
		next := before
		next.Maintenance, next.HoldKind, next.Epoch = "", worker.HoldNone, epoch
		if restoreID != "" {
			next.RestoreID = restoreID
		}
		return next
	}, &notDraining)
}

// handle answers what the control plane asks over a link, its commands
// once the link is ready.
func (a *Agent) handle(ready <-chan struct{}) link.Handler {
	return func(ctx context.Context, in *workerv1.Frame) (*workerv1.Frame, error) {
		return a.answer(ctx, ready, in)
	}
}

func (a *Agent) answer(ctx context.Context, ready <-chan struct{}, in *workerv1.Frame) (*workerv1.Frame, error) {
	if tp := in.GetTraceparent(); tp != "" && !trace.SpanContextFromContext(ctx).IsValid() {
		ctx = otel.GetTextMapPropagator().Extract(ctx, propagation.MapCarrier{"traceparent": tp})
	}
	switch body := in.Body.(type) {
	case *workerv1.Frame_Configure:
		return nil, a.apply(ctx, body.Configure)
	case *workerv1.Frame_Resume:
		return &workerv1.Frame{}, a.resume(ctx, body.Resume.Epoch, body.Resume.RestoreId)
	case *workerv1.Frame_Revisions:
		changed, overflow := a.revisions.update(body.Revisions.GetWorkspaces())
		switch {
		case overflow:
			a.signalSidecars()
		case len(changed) > 0:
			a.markDirtySidecars(changed...)
		}
		return nil, nil
	case *workerv1.Frame_ExternalVolumesNotice:
		a.mu.Lock()
		a.extSync.wantVersion = body.ExternalVolumesNotice.GetVersion()
		need := false
		if a.extSync.state != extUnsupported {
			if a.extSync.state == extPending || a.extSync.state == extSynced && a.extSync.wantVersion != a.extSync.version {
				a.extSync.state = extStale
			}
			need = a.extSync.state == extStale
		}
		a.mu.Unlock()
		if need {
			select {
			case a.syncExt <- struct{}{}:
			default:
			}
		}
		return nil, nil
	case *workerv1.Frame_Command:
		select {
		case <-ready:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		// The control plane gave up on it, or the lease it was sent under
		// may have passed: what it asks may already be overtaken.
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		seen, err := a.command(ctx, body.Command)
		if err != nil {
			return nil, err
		}
		return &workerv1.Frame{Body: &workerv1.Frame_Observation{Observation: seen}}, nil
	}
	return nil, link.Unsupported(in)
}

func (a *Agent) command(ctx context.Context, c *workerv1.Command) (*workerv1.Observation, error) {
	if reason := a.Held(); reason != "" {
		return nil, fmt.Errorf("%w: %s", link.ErrMaintenance, reason)
	}
	// A spec this release cannot read in full is not half applied: what it
	// leaves out may be what keeps the workspace safe, e.g. its network.
	if unknown(c) {
		return nil, fmt.Errorf("%w: the command holds fields this agent does not know", link.ErrUnsupported)
	}
	switch body := c.Body.(type) {
	case *workerv1.Command_Apply:
		return a.Cluster.Apply(ctx, body.Apply)
	case *workerv1.Command_Delete:
		return a.Cluster.Delete(ctx, body.Delete)
	}
	return nil, fmt.Errorf("%w command %T", link.ErrUnsupported, c.Body)
}

// unknown tells whether a message, or one within it, holds fields this
// release does not know.
func unknown(m proto.Message) bool {
	found := false
	var walk func(protoreflect.Message)
	walk = func(m protoreflect.Message) {
		if len(m.GetUnknown()) > 0 {
			found = true
			return
		}
		m.Range(func(field protoreflect.FieldDescriptor, value protoreflect.Value) bool {
			switch {
			case field.IsList() && field.Message() != nil:
				for i := range value.List().Len() {
					walk(value.List().Get(i).Message())
				}
			case field.IsMap() && field.MapValue().Message() != nil:
				value.Map().Range(func(_ protoreflect.MapKey, v protoreflect.Value) bool {
					walk(v.Message())
					return !found
				})
			case field.Message() != nil && !field.IsMap():
				walk(value.Message())
			}
			return !found
		})
	}
	walk(m.ProtoReflect())
	return found
}

// serve runs the gateway's control plane and keeps its routes up to date.
func (a *Agent) serve(ctx context.Context) {
	go func() {
		// Envoy has nothing to route by while the gateway is down: it is
		// started again until the agent stops.
		for wait := minBackoff; ctx.Err() == nil; wait = min(2*wait, maxBackoff) {
			if err := a.Gateway.Run(ctx); err != nil && ctx.Err() == nil {
				a.Log.Error("serving the gateway failed", "error", err, "again_in", wait)
			}
			select {
			case <-ctx.Done():
			case <-time.After(wait):
			}
		}
	}()
	go a.Gateway.Count(ctx, a.active)
	resync := time.NewTicker(inventoryEach)
	defer resync.Stop()
	gateway.Coalesce(ctx, a.reroute, resync.C, gateway.CoalesceQuiet, gateway.CoalesceMax, func() bool {
		routes, err := a.Cluster.Routes()
		if err != nil {
			return false
		}
		a.mu.Lock()
		external := a.externalURL
		a.mu.Unlock()
		before := a.Gateway.Version()
		if err := a.Gateway.Serve(ctx, a.Domain, a.Scheme, external, routes); err != nil {
			a.Log.Error("configuring the gateway failed", "error", err)
			return false
		}
		return a.Gateway.Version() != before
	})
}

// Authorize asks the control plane whether a request to a workspace may pass.
func (a *Agent) Authorize(ctx context.Context, in *workerv1.Authorize) (*workerv1.Authorized, error) {
	conn := a.link()
	if conn == nil {
		return nil, errors.New("the control plane is unreachable")
	}
	reply, err := conn.Call(ctx, &workerv1.Frame{Body: &workerv1.Frame_Authorize{Authorize: in}})
	if err != nil {
		return nil, err
	}
	authorized := reply.GetAuthorized()
	if authorized == nil {
		return nil, errors.New("authorize was not answered with a decision")
	}
	return authorized, nil
}

// active tells the control plane which workspaces saw traffic or open
// connections; what happens while the link is down is not reported.
func (a *Agent) active(t gateway.Traffic) {
	conn := a.link()
	if conn == nil {
		return
	}
	notice := &workerv1.Frame{Body: &workerv1.Frame_Activity{Activity: &workerv1.Activity{
		Bytes:             t.Bytes,
		WsBytes:           t.WorkspaceBytes,
		ActiveConnections: t.ActiveConnections,
	}}}
	if err := conn.Notify(notice); err != nil {
		a.Log.Warn("reporting activity failed", "error", err)
	}
}
