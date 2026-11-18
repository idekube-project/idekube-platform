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
	"time"

	"github.com/coder/websocket"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/worker"
	"github.com/idekube-project/idekube-platform/backend/worker/link"
)

const (
	helloTimeout  = 30 * time.Second
	inventoryEach = time.Minute
	sweepEach     = 10 * time.Minute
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
	Log     *slog.Logger
}

type Agent struct {
	Options
	// Closed once the first settings arrived; commands wait for it.
	configured chan struct{}
	configure  sync.Once
	mu         sync.Mutex
	changed    map[string]map[string]bool
	connected  bool
}

func New(o Options) *Agent {
	return &Agent{Options: o, configured: make(chan struct{}),
		changed: map[string]map[string]bool{"workspaces": {}, "volumes": {}}}
}

// Connected reports whether the link to the control plane is up.
func (a *Agent) Connected() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.connected
}

// Run keeps a link to the control plane until ctx ends.
func (a *Agent) Run(ctx context.Context) {
	go a.watch(ctx)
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

func (a *Agent) setConnected(up bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.connected = up
}

func (a *Agent) session(ctx context.Context) error {
	ws, response, err := websocket.Dial(ctx, strings.TrimRight(a.URL, "/")+"/v1/workers/connect", &websocket.DialOptions{
		HTTPClient: a.HTTP,
		HTTPHeader: http.Header{"Authorization": {"Bearer " + a.Token}},
	})
	if err != nil {
		if response != nil {
			return fmt.Errorf("%w (HTTP %d)", err, response.StatusCode)
		}
		return err
	}
	conn := link.New(ctx, ws, a.handle, a.Log)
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
	a.setConnected(true)
	defer a.setConnected(false)

	// Whatever changed while the link was down is looked at again.
	a.drain()
	known, err := a.Cluster.Known(ctx)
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
	a.configure.Do(func() { close(a.configured) })
	return nil
}

func (a *Agent) report(ctx context.Context, conn *link.Conn) {
	inventory, err := a.Cluster.Inventory(ctx)
	if err == nil {
		err = conn.Notify(ctx, &workerv1.Frame{Body: &workerv1.Frame_Inventory{Inventory: inventory}})
	}
	if err != nil {
		a.Log.Warn("reporting the inventory failed", "error", err)
	}
}

// sweep removes the objects of workspaces the control plane no longer has.
func (a *Agent) sweep(ctx context.Context, conn *link.Conn) error {
	known, err := a.Cluster.Known(ctx)
	if err != nil {
		return err
	}
	reply, err := conn.Call(ctx, &workerv1.Frame{Body: &workerv1.Frame_Sweep{Sweep: &workerv1.Sweep{
		Workspaces: known.Workspaces,
	}}})
	if err != nil {
		return err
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
	case *workerv1.Frame_Command:
		select {
		case <-a.configured:
		case <-ctx.Done():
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
	return nil, fmt.Errorf("unsupported command %T", c.Body)
}
