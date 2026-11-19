// Package agent runs in a worker's cluster. It dials the control plane, keeps
// the link up, and carries out what the control plane asks of the cluster.
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/worker"
	"github.com/idekube-project/idekube-platform/backend/worker/gateway"
	"github.com/idekube-project/idekube-platform/backend/worker/link"
)

const (
	helloTimeout  = 30 * time.Second
	inventoryEach = time.Minute
	// Whether the cluster enforces network policies is tried this often,
	// and sooner again when a check could not tell.
	networkCheckEach = time.Hour
	networkRetryEach = 5 * time.Minute
	sweepEach        = 10 * time.Minute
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
	// Watch reports objects that change, until ctx ends.
	Watch(ctx context.Context, changed func(*workerv1.Changed)) error
	// Known lists every workspace and volume the cluster has objects for.
	Known(ctx context.Context) (*workerv1.Changed, error)
	Inventory(ctx context.Context) (*workerv1.Inventory, error)
	// CheckNetwork tries whether the cluster enforces network policies.
	CheckNetwork(ctx context.Context) *workerv1.NetworkPolicyCheck
	// Routes are the running workspaces as the gateway serves them.
	Routes() ([]gateway.Route, error)
}

type Options struct {
	// Base URL of the control plane, e.g. https://idekube.example.org.
	URL     string
	Token   string
	Domain  string
	Scheme  string
	Version string
	HTTP    *http.Client
	Cluster Cluster
	// Serves the worker's workspaces; none in tests.
	Gateway *gateway.Gateway
	// Told of what goes over the link; nil in tests.
	Observe link.Observer
	Log     *slog.Logger
}

type Agent struct {
	Options
	// Closed once the first settings arrived; commands wait for it.
	configured chan struct{}
	configure  sync.Once
	// Signalled when the gateway's routes may have changed.
	reroute     chan struct{}
	revisions   *revisions
	mu          sync.Mutex
	changed     map[string]map[string]bool
	conn        *link.Conn
	externalURL string
	// Claims of volumes the control plane no longer has, at the last sweep.
	orphans atomic.Int64
	// The last check of network policies, reported with the inventory, at
	// once when checked is signalled.
	network atomic.Pointer[workerv1.NetworkPolicyCheck]
	checked chan struct{}
}

func New(o Options) *Agent {
	return &Agent{Options: o, configured: make(chan struct{}), reroute: make(chan struct{}, 1), checked: make(chan struct{}, 1), revisions: newRevisions(),
		changed: map[string]map[string]bool{"workspaces": {}, "volumes": {}}}
}

// OrphanClaims is how many claims of volumes the control plane no longer
// has were found by the last sweep.
func (a *Agent) OrphanClaims() int64 {
	return a.orphans.Load()
}

// Connected reports whether the link to the control plane is up.
func (a *Agent) Connected() bool {
	return a.link() != nil
}

func (a *Agent) link() *link.Conn {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.conn
}

// Run keeps a link to the control plane until ctx ends.
func (a *Agent) Run(ctx context.Context) {
	go a.watch(ctx)
	go a.checkNetwork(ctx)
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

// note remembers objects that changed until they are sent.
func (a *Agent) note(c *workerv1.Changed) {
	a.signal()
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, id := range c.Workspaces {
		a.changed["workspaces"][id] = true
	}
	for _, id := range c.Volumes {
		a.changed["volumes"][id] = true
	}
}

func (a *Agent) drain() *workerv1.Changed {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := &workerv1.Changed{}
	for id := range a.changed["workspaces"] {
		out.Workspaces = append(out.Workspaces, id)
	}
	for id := range a.changed["volumes"] {
		out.Volumes = append(out.Volumes, id)
	}
	a.changed["workspaces"], a.changed["volumes"] = map[string]bool{}, map[string]bool{}
	return out
}

func (a *Agent) signal() {
	select {
	case a.reroute <- struct{}{}:
	default:
	}
}

func (a *Agent) attach(conn *link.Conn) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.conn = conn
}

func (a *Agent) session(ctx context.Context) error {
	// A replica that accepted the connection while it shut down may never answer.
	handshake, cancel := context.WithTimeout(ctx, helloTimeout)
	ws, response, err := websocket.Dial(handshake, strings.TrimRight(a.URL, "/")+"/v1/workers/connect", &websocket.DialOptions{
		HTTPClient: a.HTTP,
		HTTPHeader: http.Header{"Authorization": {"Bearer " + a.Token}},
	})
	cancel()
	if err != nil {
		if response != nil {
			return fmt.Errorf("%w (HTTP %d)", err, response.StatusCode)
		}
		return err
	}
	conn := link.New(ctx, ws, a.handle, a.Observe, a.Log)
	ended := make(chan error, 1)
	go func() { ended <- conn.Run() }()
	defer conn.Close(websocket.StatusNormalClosure, "")

	hello, cancel := context.WithTimeout(ctx, helloTimeout)
	reply, err := conn.Call(hello, &workerv1.Frame{Body: &workerv1.Frame_Hello{Hello: &workerv1.Hello{
		Version: a.Version, Protocol: link.Protocol, Domain: a.Domain, Scheme: a.Scheme,
	}}})
	cancel()
	if err != nil {
		return fmt.Errorf("hello: %w", err)
	}
	configure := reply.GetConfigure()
	if configure == nil {
		return errors.New("hello was not answered with settings")
	}
	if err := a.apply(configure); err != nil {
		return err
	}
	a.Log.Info("connected to the control plane", "worker", configure.Worker)
	a.attach(conn)
	defer a.attach(nil)

	// Whatever changed while the link was down is looked at again.
	a.drain()
	listing, cancel := context.WithTimeout(ctx, link.CommandTimeout)
	known, err := a.Cluster.Known(listing)
	cancel()
	if err != nil {
		return err
	}
	if err := conn.Notify(ctx, &workerv1.Frame{Body: &workerv1.Frame_Changed{Changed: known}}); err != nil {
		return err
	}
	a.report(ctx, conn)

	flush := time.NewTicker(flushEach)
	inventory := time.NewTicker(inventoryEach)
	sweep := time.NewTicker(sweepEach)
	defer flush.Stop()
	defer inventory.Stop()
	defer sweep.Stop()
	for {
		select {
		case err := <-ended:
			return err
		case <-flush.C:
			if changed := a.drain(); len(changed.Workspaces)+len(changed.Volumes) > 0 {
				if err := conn.Notify(ctx, &workerv1.Frame{Body: &workerv1.Frame_Changed{Changed: changed}}); err != nil {
					a.note(changed)
				}
			}
		case <-inventory.C:
			a.report(ctx, conn)
		case <-a.checked:
			a.report(ctx, conn)
		case <-sweep.C:
			if err := a.sweep(ctx, conn); err != nil {
				a.Log.Warn("sweeping failed", "error", err)
			}
		}
	}
}

func (a *Agent) apply(configure *workerv1.Configure) error {
	cfg := worker.DefaultConfig()
	if err := json.Unmarshal(configure.Config, &cfg); err != nil {
		return fmt.Errorf("settings: %w", err)
	}
	a.Cluster.Configure(cfg)
	a.mu.Lock()
	a.externalURL = configure.ExternalUrl
	a.mu.Unlock()
	a.configure.Do(func() { close(a.configured) })
	a.signal()
	return nil
}

func (a *Agent) report(ctx context.Context, conn *link.Conn) {
	ctx, cancel := context.WithTimeout(ctx, link.CommandTimeout)
	defer cancel()
	inventory, err := a.Cluster.Inventory(ctx)
	if err == nil {
		inventory.NetworkPolicies, inventory.ReportedAt = a.network.Load(), time.Now().UnixNano()
		err = conn.Notify(ctx, &workerv1.Frame{Body: &workerv1.Frame_Inventory{Inventory: inventory}})
	}
	if err != nil {
		a.Log.Warn("reporting the inventory failed", "error", err)
	}
}

// checkNetwork checks whether network policies are enforced once the
// settings arrive, which name the image it runs, and then periodically.
func (a *Agent) checkNetwork(ctx context.Context) {
	select {
	case <-ctx.Done():
		return
	case <-a.configured:
	}
	for {
		check := a.Cluster.CheckNetwork(ctx)
		a.network.Store(check)
		a.Log.Info("checked network policies", "state", check.State, "message", check.Message)
		select {
		case a.checked <- struct{}{}:
		default:
		}
		next := networkCheckEach
		if check.State == worker.NetworkUnknown {
			next = networkRetryEach
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(next):
		}
	}
}

// sweep removes the objects of workspaces the control plane no longer has.
func (a *Agent) sweep(ctx context.Context, conn *link.Conn) error {
	ctx, cancel := context.WithTimeout(ctx, 2*link.CommandTimeout)
	defer cancel()
	known, err := a.Cluster.Known(ctx)
	if err != nil {
		return err
	}
	reply, err := conn.Call(ctx, &workerv1.Frame{Body: &workerv1.Frame_Sweep{Sweep: &workerv1.Sweep{
		Workspaces: known.Workspaces, Volumes: known.Volumes,
	}}})
	if err != nil {
		return err
	}
	orphans := reply.GetSweep().GetVolumes()
	a.orphans.Store(int64(len(orphans)))
	if len(orphans) > 0 {
		a.Log.Warn("claims of volumes the control plane no longer has are kept; remove them once their data is safe",
			"volumes", orphans)
	}
	for _, id := range reply.GetSweep().GetWorkspaces() {
		a.Log.Info("removing the objects of a workspace the control plane no longer has", "workspace", id)
		if _, err := a.Cluster.DeleteWorkspace(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

func (a *Agent) handle(ctx context.Context, in *workerv1.Frame) (*workerv1.Frame, error) {
	switch body := in.Body.(type) {
	case *workerv1.Frame_Configure:
		return nil, a.apply(body.Configure)
	case *workerv1.Frame_Revisions:
		a.revisions.update(body.Revisions.Workspaces)
		return nil, nil
	case *workerv1.Frame_Command:
		select {
		case <-a.configured:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		// The control plane gives up after this long; so does the cluster call.
		ctx, cancel := context.WithTimeout(ctx, link.CommandTimeout)
		defer cancel()
		seen, err := a.command(ctx, body.Command)
		if err != nil {
			return nil, err
		}
		return &workerv1.Frame{Body: &workerv1.Frame_Observation{Observation: seen}}, nil
	}
	return nil, link.Unsupported(in)
}

func (a *Agent) command(ctx context.Context, c *workerv1.Command) (*workerv1.Observation, error) {
	switch body := c.Body.(type) {
	case *workerv1.Command_ApplyWorkspace:
		return a.Cluster.ApplyWorkspace(ctx, body.ApplyWorkspace)
	case *workerv1.Command_DeleteWorkspace:
		return a.Cluster.DeleteWorkspace(ctx, body.DeleteWorkspace)
	case *workerv1.Command_ApplyVolume:
		return a.Cluster.ApplyVolume(ctx, body.ApplyVolume)
	case *workerv1.Command_DeleteVolume:
		return a.Cluster.DeleteVolume(ctx, body.DeleteVolume)
	}
	return nil, fmt.Errorf("%w command %T", link.ErrUnsupported, c.Body)
}

// serve runs the gateway's control plane and keeps its routes up to date.
func (a *Agent) serve(ctx context.Context) {
	go func() {
		if err := a.Gateway.Run(ctx); err != nil && ctx.Err() == nil {
			a.Log.Error("serving the gateway failed", "error", err)
		}
	}()
	go a.Gateway.Count(ctx, a.active)
	resync := time.NewTicker(inventoryEach)
	defer resync.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-a.reroute:
		case <-resync.C:
		}
		routes, err := a.Cluster.Routes()
		if err != nil {
			continue
		}
		a.mu.Lock()
		external := a.externalURL
		a.mu.Unlock()
		if err := a.Gateway.Serve(ctx, a.Domain, external, routes); err != nil {
			a.Log.Error("configuring the gateway failed", "error", err)
		}
		// Changes come in bursts, e.g. the objects of one workspace starting.
		select {
		case <-ctx.Done():
		case <-time.After(flushEach):
		}
	}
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

// active tells the control plane which workspaces saw traffic; what happens
// while the link is down is not reported.
func (a *Agent) active(bytes map[string]uint64) {
	conn := a.link()
	if conn == nil {
		return
	}
	notice := &workerv1.Frame{Body: &workerv1.Frame_Activity{Activity: &workerv1.Activity{Bytes: bytes}}}
	if err := conn.Notify(conn.Context(), notice); err != nil {
		a.Log.Warn("reporting activity failed", "error", err)
	}
}
