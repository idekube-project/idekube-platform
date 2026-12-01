package worker

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"time"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
)

// Feature is something an agent does besides applying its kinds, at a
// version: the agents of a release list theirs when they connect, and what
// needs one goes only to an agent that lists it. A feature that changes past
// what the other end can ignore takes its next version; an agent lists the
// earlier ones too for as long as it still does them, so that features
// change one at a time, and never the protocol for them.
type Feature struct {
	Name    string
	Version uint32
}

func (f Feature) String() string { return f.Name + ".v" + strconv.FormatUint(uint64(f.Version), 10) }

var featureForm = regexp.MustCompile(`^([a-z][a-z0-9_]*(?:\.[a-z][a-z0-9_]*)*)\.v([1-9][0-9]{0,8})$`)

// ParseFeature reads a feature as an agent lists it, e.g. gang.v1.
func ParseFeature(listed string) (Feature, error) {
	m := featureForm.FindStringSubmatch(listed)
	if m == nil {
		return Feature{}, fmt.Errorf("%q is not a feature and its version, e.g. gang.v1", listed)
	}
	version, _ := strconv.ParseUint(m[2], 10, 32)
	return Feature{Name: m[1], Version: uint32(version)}, nil
}

// ParseFeatures reads the features an agent lists.
func ParseFeatures(listed []string) ([]Feature, error) {
	features := make([]Feature, len(listed))
	for i, each := range listed {
		feature, err := ParseFeature(each)
		if err != nil {
			return nil, err
		}
		features[i] = feature
	}
	return features, nil
}

// FeatureNames lists features as an agent does.
func FeatureNames(features []Feature) []string {
	names := make([]string, len(features))
	for i, f := range features {
		names[i] = f.String()
	}
	return names
}

// Routine is what a feature has a worker's leading agent do on its own:
// whenever the cluster's objects change and every Every besides, never in
// maintenance. It runs again whatever it did before, so it is idempotent.
type Routine struct {
	// Of which feature it is, for what it logs.
	Name  string
	Every time.Duration
	Do    func(ctx context.Context) error
}

var (
	// Gang lets the pods of a gang go only once all of them exist.
	Gang = Feature{"gang", 1}
	// ReadOnlyMounts mounts a volume read-only.
	ReadOnlyMounts = Feature{"mount.read_only", 1}
	// SharedVolumes claims a volume that several workspaces mount at once.
	SharedVolumes = Feature{"volume.shared", 1}
	// ExistingVolumes reports a volume that holds data and whose claim is
	// gone as absent, rather than claim it again empty.
	ExistingVolumes = Feature{"volume.existing", 1}
	// Usage tells what the worker's workspaces use, every minute. No
	// release does yet: the contract has its frame, so that the one that
	// does changes neither it nor what the others send.
	Usage = Feature{"usage", 1}
	// VolumeClones fills a new volume with a copy of another of the worker.
	VolumeClones = Feature{"volume.clone", 1}
	// VolumeTransfers moves a volume's contents to and from the object
	// store. No release does yet, as with Usage.
	VolumeTransfers = Feature{"volume.transfer", 1}
	// Bandwidth limits what a workspace's pod sends and receives.
	Bandwidth = Feature{"bandwidth", 1}
	// StrictIdle reports workspace-only traffic and active workspace connections
	// from the gateway so teams can enforce strict interactive idle timeouts.
	StrictIdle = Feature{"strict_idle", 1}
	// MultiAccelerator runs a workspace with devices of more than one class.
	MultiAccelerator = Feature{"multi_accelerator", 1}
	// SidecarMTLS authenticates the agent and workspace sidecar mutually over
	// TLS on SidecarAgentPort, moving /agent/v1 off the plain HTTP listener.
	SidecarMTLS = Feature{"sidecar.mtls", 1}
	// TaskRoot runs template tasks marked root: true with a scrubbed environment,
	// synchronous pre-supervisord init, and symlink-safe root task state.
	TaskRoot = Feature{"task.root", 1}
	// ExternalVolumes adopts pre-existing cluster PVCs without mutating or deleting them.
	ExternalVolumes = Feature{"volume.external", 1}
	// ExternalVolumeWatch observes registered external PVCs read-only via watch
	// events and snapshots without mutating, labeling, or deleting them.
	ExternalVolumeWatch = Feature{"volume.external_watch", 1}
	// AcceleratorSlices supports AcceleratorClass extra_resources, scheduler_name,
	// pod annotations, and shared physical extended-resource inventory accounting.
	AcceleratorSlices = Feature{"accelerator.slices", 1}
	// MountSubPath mounts a relative subdirectory of a volume in both workspace and sidecar containers.
	MountSubPath = Feature{"mount.sub_path", 1}
	// Meter reports unsampled monotonic per-workspace meter checkpoints for billing.
	Meter = Feature{"meter", 1}
)

// Baseline is what the agents of the release before features were listed
// do: one that lists none is taken to do these.
var Baseline = []Feature{Gang, ReadOnlyMounts, SharedVolumes}

// What of a resource asks for a feature. Whoever adds to the contract
// something an agent must do says here which feature it is.
var asks = []struct {
	feature Feature
	asked   func(*workerv1.Apply) bool
}{
	{Gang, func(a *workerv1.Apply) bool { return a.GetWorkspace().GetGang() != nil }},
	{ReadOnlyMounts, func(a *workerv1.Apply) bool {
		return slices.ContainsFunc(a.GetWorkspace().GetMounts(), (*workerv1.Mount).GetReadOnly)
	}},
	{SharedVolumes, func(a *workerv1.Apply) bool { return a.GetVolume().GetShared() }},
	{ExistingVolumes, func(a *workerv1.Apply) bool { return a.GetVolume().GetExisting() }},
	{VolumeTransfers, func(a *workerv1.Apply) bool { return a.GetVolume().GetTransfer() != nil }},
	{VolumeClones, func(a *workerv1.Apply) bool { return a.GetVolume().GetCloneOf() != "" }},
	{Bandwidth, func(a *workerv1.Apply) bool { return a.GetWorkspace().GetBandwidthMbps() > 0 }},
	{MultiAccelerator, func(a *workerv1.Apply) bool { return len(a.GetWorkspace().GetAccelerators()) > 0 }},
	{SidecarMTLS, func(a *workerv1.Apply) bool { return a.GetWorkspace().GetSidecarTls() != nil }},
	{TaskRoot, func(a *workerv1.Apply) bool { return a.GetWorkspace().GetRootTasks() }},
	{ExternalVolumes, func(a *workerv1.Apply) bool {
		if v := a.GetVolume(); v != nil && (v.GetExternalClaim() != "" || v.GetCloneOfClaim() != "") {
			return true
		}
		return slices.ContainsFunc(a.GetWorkspace().GetMounts(), func(m *workerv1.Mount) bool {
			return m.GetClaimName() != ""
		})
	}},
	{MountSubPath, func(a *workerv1.Apply) bool {
		return slices.ContainsFunc(a.GetWorkspace().GetMounts(), func(m *workerv1.Mount) bool {
			return m.GetSubPath() != ""
		})
	}},
}

// Needs are the features an agent must have to apply a resource.
func Needs(apply *workerv1.Apply) []Feature {
	var needs []Feature
	for _, ask := range asks {
		if ask.asked(apply) {
			needs = append(needs, ask.feature)
		}
	}
	return needs
}

// NeedsFor returns Needs(apply) plus any config-dependent features such as
// AcceleratorSlices when a running workspace requests a sliced accelerator class.
func NeedsFor(apply *workerv1.Apply, cfg Config) []Feature {
	needs := Needs(apply)
	ws := apply.GetWorkspace()
	if ws == nil || !ws.GetRunning() {
		return needs
	}
	var classNames []string
	if len(ws.GetAccelerators()) > 0 {
		for _, a := range ws.GetAccelerators() {
			if a != nil && a.GetCount() > 0 {
				classNames = append(classNames, a.GetClass())
			}
		}
	} else if a := ws.GetAccelerator(); a != nil && a.GetCount() > 0 {
		classNames = append(classNames, a.GetClass())
	}
	if cfg.NeedsSliceFeature(classNames) && !slices.Contains(needs, AcceleratorSlices) {
		needs = append(needs, AcceleratorSlices)
	}
	return needs
}
