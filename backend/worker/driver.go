// Package worker is the boundary between the control plane and the clusters
// workspaces run on. The contract is the protobuf in proto/; an agent in each
// worker turns it into cluster objects.
package worker

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/idekube-project/idekube-platform/backend/core/text"

	"github.com/google/uuid"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
)

// The kinds of resources a worker holds objects for.
const (
	Workspace = "workspace"
	Volume    = "volume"
)

// KindOf is the kind of resource an apply is for.
func KindOf(apply *workerv1.Apply) string {
	switch apply.GetSpec().(type) {
	case *workerv1.Apply_Workspace:
		return Workspace
	case *workerv1.Apply_Volume:
		return Volume
	}
	return ""
}

// MemberHost is how the other members of a gang reach a member, by name
// within the namespace the worker runs workspaces in.
func MemberHost(workspace string) string {
	return "ws-" + workspace + "-0.ws-" + workspace
}

// Ref names a resource of kind.
func Ref(kind, id string) *workerv1.Object { return &workerv1.Object{Kind: kind, Id: id} }

// Driver makes one worker's cluster match the given specs.
//
// Every method is idempotent and returns what it observes after acting, so
// the caller converges by calling again until the observation is the one it
// wants. Apply never returns ABSENT; Delete returns ABSENT once nothing is
// left. A stopped workspace keeps nothing in the cluster but its volumes.
type Driver interface {
	Apply(ctx context.Context, apply *workerv1.Apply) (*workerv1.Observation, error)
	Delete(ctx context.Context, object *workerv1.Object) (*workerv1.Observation, error)
}

// ErrUnreachable is returned for a worker no agent of which is connected to
// this replica.
var ErrUnreachable error = unreachable{}

type unreachable struct{}

func (unreachable) Error() string { return "the worker is not connected to this replica" }
func (unreachable) Public() (code, message string) {
	return "worker_unreachable", "the compute service is temporarily unreachable; it will be retried automatically"
}

// ErrOutdated is returned for a kind of resource no agent of the worker
// connected to this replica applies.
var ErrOutdated error = outdated{}

// outdated is what a resource asks that no agent of its worker here does;
// empty for its kind.
type outdated struct{ lacks string }

func (o outdated) Error() string {
	if o.lacks == "" {
		return "no agent of the worker applies resources of this kind"
	}
	return "no agent of the worker has " + o.lacks
}
func (outdated) Permanent() bool      { return true }
func (outdated) Is(target error) bool { _, ok := target.(outdated); return ok }
func (outdated) Public() (code, message string) {
	return "worker_outdated", "this compute environment needs an update to support this feature; contact an administrator"
}

type agentState uint8

const (
	agentActive agentState = iota
	agentLeaving
	agentHeld
)

type attached struct {
	worker   uuid.UUID
	instance string
	driver   Driver
	kinds    []string
	features []Feature
	// The agent holds its cluster as it is: it is sent nothing.
	held bool
	// The agent is stopping: it is sent nothing another agent can take.
	leaving bool
}

func (a *attached) state() agentState {
	switch {
	case a.held:
		return agentHeld
	case a.leaving:
		return agentLeaving
	default:
		return agentActive
	}
}

// ErrMaintenance is returned for a worker whose agents here all hold their
// cluster as it is; its rows are tried again once it is resumed.
var ErrMaintenance error = maintenance{}

type maintenance struct{}

func (maintenance) Error() string { return "the worker is in maintenance" }
func (maintenance) Public() (code, message string) {
	return "worker_maintenance", "the compute environment is undergoing maintenance; it will be retried automatically once resumed"
}

// Registry holds the drivers of the workers this replica reaches, one per
// connected agent. A worker may have several agents; any of them will do.
type Registry struct {
	mu       sync.Mutex
	drivers  []*attached
	next     int
	onAttach []func()
}

func NewRegistry() *Registry {
	return &Registry{}
}

// Attach makes driver, of the agent instance, reach worker for resources of
// kinds, with the features the agent has, until detach is called. It
// replaces an earlier driver of the same instance, whose link has not yet
// been noticed dead.
func (r *Registry) Attach(worker uuid.UUID, instance string, driver Driver, kinds []string, features []Feature) (detach func()) {
	detach, hold := r.AttachHeld(worker, instance, driver, kinds, features)
	hold(false)
	return detach
}

// AttachHeld registers an agent before its initial snapshot. The returned
// hold function controls only this link, even if the instance reconnects.
func (r *Registry) AttachHeld(worker uuid.UUID, instance string, driver Driver, kinds []string, features []Feature) (detach func(), hold func(bool)) {
	entry := &attached{worker: worker, instance: instance, driver: driver, kinds: kinds, features: features, held: true}
	r.mu.Lock()
	r.drivers = slices.DeleteFunc(r.drivers, func(a *attached) bool { return a.worker == worker && a.instance == instance })
	r.drivers = append(r.drivers, entry)
	r.mu.Unlock()
	return func() {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.drivers = slices.DeleteFunc(r.drivers, func(a *attached) bool { return a == entry })
		}, func(held bool) {
			r.hold(worker, instance, entry, held)
		}
}

// Hold records whether the agent instance of worker holds its cluster as it
// is: while it does, its worker's rows are not claimed here.
func (r *Registry) Hold(worker uuid.UUID, instance string, held bool) {
	r.hold(worker, instance, nil, held)
}

func (r *Registry) hold(worker uuid.UUID, instance string, link *attached, held bool) {
	r.mu.Lock()
	var callbacks []func()
	for _, a := range r.drivers {
		if a.worker == worker && a.instance == instance && (link == nil || link == a) {
			if a.held && !held {
				callbacks = slices.Clone(r.onAttach)
			}
			a.held = held
			break
		}
	}
	r.mu.Unlock()
	for _, callback := range callbacks {
		callback()
	}
}

// Leave records whether the agent instance of worker is stopping.
func (r *Registry) Leave(worker uuid.UUID, instance string, leaving bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, a := range r.drivers {
		if a.worker == worker && a.instance == instance {
			a.leaving = leaving
		}
	}
}

// OnAttach calls f whenever a driver attaches, or one is resumed, e.g. to look for work now
// that more of it can be done here.
func (r *Registry) OnAttach(f func()) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.onAttach = append(r.onAttach, f)
}

// Get returns a driver of worker for resources of kind. What it is given
// goes to one of the worker's agents that applies the kind and has the
// features it needs, taking turns between those that are not stopping.
func (r *Registry) Get(worker uuid.UUID, kind string) (Driver, error) {
	return r.GetRequiring(worker, kind)
}

// GetRequiring returns a driver of worker for resources of kind whose Apply
// commands are routed exclusively to agents listing every required feature
// in addition to those implied by the command payload.
func (r *Registry) GetRequiring(worker uuid.UUID, kind string, features ...Feature) (Driver, error) {
	if _, err := r.pick(worker, kind, features); err != nil {
		return nil, err
	}
	return reached{r: r, worker: worker, kind: kind, features: slices.Clone(features)}, nil
}

type reached struct {
	r        *Registry
	worker   uuid.UUID
	kind     string
	features []Feature
}

func (d reached) Apply(ctx context.Context, apply *workerv1.Apply) (*workerv1.Observation, error) {
	needs := Needs(apply)
	if len(d.features) > 0 {
		merged := slices.Clone(d.features)
		for _, f := range needs {
			if !slices.Contains(merged, f) {
				merged = append(merged, f)
			}
		}
		needs = merged
	}
	driver, err := d.r.pick(d.worker, d.kind, needs)
	if err != nil {
		return nil, err
	}
	return driver.Apply(ctx, apply)
}

func (d reached) Delete(ctx context.Context, object *workerv1.Object) (*workerv1.Observation, error) {
	driver, err := d.r.pick(d.worker, d.kind, nil)
	if err != nil {
		return nil, err
	}
	return driver.Delete(ctx, object)
}

func (r *Registry) pick(worker uuid.UUID, kind string, needs []Feature) (Driver, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var drivers, leaving []Driver
	reached, held, lacks := false, false, ""
	for _, a := range r.drivers {
		if a.worker != worker {
			continue
		}
		reached = true
		switch a.state() {
		case agentHeld:
			held = true
		case agentLeaving:
			if !slices.Contains(a.kinds, kind) {
				continue
			}
			if missing := slices.IndexFunc(needs, func(f Feature) bool { return !slices.Contains(a.features, f) }); missing >= 0 {
				lacks = needs[missing].String()
				continue
			}
			leaving = append(leaving, a.driver)
		case agentActive:
			if !slices.Contains(a.kinds, kind) {
				continue
			}
			if missing := slices.IndexFunc(needs, func(f Feature) bool { return !slices.Contains(a.features, f) }); missing >= 0 {
				lacks = needs[missing].String()
				continue
			}
			drivers = append(drivers, a.driver)
		}
	}
	if len(drivers) == 0 {
		drivers = leaving
	}
	switch {
	case !reached:
		return nil, ErrUnreachable
	case len(drivers) == 0 && held:
		return nil, ErrMaintenance
	case len(drivers) == 0:
		return nil, outdated{lacks: lacks}
	}
	r.next++
	return drivers[r.next%len(drivers)], nil
}

// Held lists the workers whose resources of kind an agent connected to this
// replica applies. A worker reached only by agents that do not know the kind
// is left to a replica that holds one that does.
func (r *Registry) Held(kind string) []uuid.UUID {
	r.mu.Lock()
	defer r.mu.Unlock()
	held := []uuid.UUID{}
	for _, a := range r.drivers {
		if a.state() != agentHeld && slices.Contains(a.kinds, kind) && !slices.Contains(held, a.worker) {
			held = append(held, a.worker)
		}
	}
	return held
}

// HasFeature reports whether any active agent of worker connected to this
// replica applies kind and lists feature.
func (r *Registry) HasFeature(worker uuid.UUID, kind string, feature Feature) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, a := range r.drivers {
		if a.worker == worker && a.state() != agentHeld && slices.Contains(a.kinds, kind) && slices.Contains(a.features, feature) {
			return true
		}
	}
	return false
}

// SidecarTarget is the sidecar of a running workspace, once it runs, as its
// agent configures it: over mTLS at AgentAddress when MTLS is true, or over
// plain HTTP at Address for pre-upgrade pods, always with Token. AccessToken
// proves to the control plane which workspace it is. Container changes when
// the sidecar restarts, and has to be configured again only if it lost what
// it had. Starting is true while the workspace pod is not yet ready, so
// initial sidecar configuration takes priority over steady-state probes.
type SidecarTarget struct {
	Workspace    string
	Address      string
	AgentAddress string
	MTLS         bool
	Token        string
	AccessToken  string
	Container    string
	Starting     bool
}

// SidecarLookup is an optional interface implemented by clusters that can look
// up a single workspace's running sidecar target in O(1) without scanning every
// workspace in the namespace.
type SidecarLookup interface {
	Sidecar(workspaceID string) (SidecarTarget, bool, error)
}

// ErrNoSelfUpgrade is returned by an agent its chart did not allow to
// upgrade itself.
var ErrNoSelfUpgrade = errors.New("the worker's chart does not let its agents upgrade themselves")

// RolloutStatus is the mutually exclusive state of the agents' own Deployment rollout.
type RolloutStatus uint8

const (
	RolloutProgressing RolloutStatus = iota
	RolloutComplete
	RolloutFailed
)

// Rollout is how the agents' own Deployment fares.
type Rollout struct {
	// The image the Deployment runs the agent of.
	Image  string
	Status RolloutStatus
}

// HoldKind classifies why an agent holds its cluster as it is.
type HoldKind string

const (
	HoldNone        HoldKind = ""
	HoldManual      HoldKind = "manual"
	HoldSafetyFence HoldKind = "safety"
)

// UpgradePhase is the explicit lifecycle phase of an agent self-upgrade.
type UpgradePhase string

const (
	UpgradeIdle        UpgradePhase = ""
	UpgradeRollingOut  UpgradePhase = "rolling_out"
	UpgradeRollingBack UpgradePhase = "rolling_back"
)

// ErrMemoryConflict is returned by Remember when another agent updated the
// shared memory ConfigMap since Recall.
var ErrMemoryConflict = errors.New("agent memory changed concurrently")

// ErrForeignObject is returned when a driver refuses to modify or delete a
// cluster object explicitly labeled as belonging to another worker.
var ErrForeignObject = errors.New("cluster object belongs to another worker")

// Memory is what an agent keeps of the control plane across its restarts:
// the installation and worker it serves, the highest epoch it saw of the
// installation, and why it holds its cluster as it is, if it does.
type Memory struct {
	Installation string `json:"installation"`
	Worker       string `json:"worker"`
	Epoch        uint64 `json:"epoch"`
	// Durable fence rotated on every database restore so an agent detects a
	// rollback even within the same periodic epoch window.
	RestoreID   string   `json:"restore_id,omitempty"`
	Maintenance string   `json:"maintenance,omitempty"`
	HoldKind    HoldKind `json:"hold_kind,omitempty"`
	// An image the agents failed to roll out to, which they do not try again.
	FailedImage string `json:"failed_image,omitempty"`
	// What they ran before the rollout under way, to roll back to.
	UpgradeFrom   string       `json:"upgrade_from,omitempty"`
	UpgradeTarget string       `json:"upgrade_target,omitempty"`
	UpgradePhase  UpgradePhase `json:"upgrade_phase,omitempty"`
	// Cluster optimistic-concurrency token (e.g. ConfigMap resourceVersion),
	// excluded from the stored JSON payload.
	Version string `json:"-"`
}

// EffectiveHoldKind returns HoldKind, falling back to classifying legacy
// ConfigMaps written before hold_kind existed.
func (m Memory) EffectiveHoldKind() HoldKind {
	if m.Maintenance == "" {
		return HoldNone
	}
	if m.HoldKind != HoldNone {
		return m.HoldKind
	}
	if m.Maintenance == ManualMaintenance {
		return HoldManual
	}
	return HoldSafetyFence
}

// EffectiveUpgradePhase returns UpgradePhase, falling back to inferring
// UpgradeRollingOut for legacy ConfigMaps written with UpgradeFrom only.
func (m Memory) EffectiveUpgradePhase() UpgradePhase {
	if m.UpgradePhase != UpgradeIdle {
		return m.UpgradePhase
	}
	if m.UpgradeFrom != "" {
		return UpgradeRollingOut
	}
	return UpgradeIdle
}

// ExternalVolume is an adopted external PVC an agent observes read-only for
// its worker.
type ExternalVolume struct {
	ID     string
	Claim  string
	Shared bool
}

// Seen is an observation; the message is capped to what a row can hold.
func Seen(phase workerv1.Phase, message string) *workerv1.Observation {
	return &workerv1.Observation{Phase: phase, Message: text.Clip(message, 500)}
}

// Digest is a snapshot in brief: a hash of each resource's kind, id,
// generation and phase (plus capacity and external flag when set, preserving
// compatibility with pre-upgrade agents), whatever order they are in.
func Digest(statuses []*workerv1.ObjectStatus) []byte {
	lines := make([]string, len(statuses))
	for i, s := range statuses {
		if s.GetCapacityMb() != 0 || s.GetExternal() {
			lines[i] = fmt.Sprintf("%s/%s/%d/%d/%d/%t",
				s.GetObject().GetKind(), s.GetObject().GetId(), s.GetGeneration(), s.GetPhase(), s.GetCapacityMb(), s.GetExternal())
		} else {
			lines[i] = fmt.Sprintf("%s/%s/%d/%d", s.GetObject().GetKind(), s.GetObject().GetId(), s.GetGeneration(), s.GetPhase())
		}
	}
	slices.Sort(lines)
	sum := sha256.Sum256([]byte(strings.Join(lines, "\n")))
	return sum[:]
}
