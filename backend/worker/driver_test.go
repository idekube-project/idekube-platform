package worker

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
)

type driver struct{ name string }

func (d driver) Apply(context.Context, *workerv1.Apply) (*workerv1.Observation, error) {
	return &workerv1.Observation{Message: d.name}, nil
}

func (d driver) Delete(context.Context, *workerv1.Object) (*workerv1.Observation, error) {
	return &workerv1.Observation{Message: d.name}, nil
}

// by is the agent that applies what the driver is given.
func by(t *testing.T, d Driver, err error, apply *workerv1.Apply) string {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	seen, err := d.Apply(context.Background(), apply)
	if err != nil {
		t.Fatal(err)
	}
	return seen.Message
}

var plain = &workerv1.Apply{Spec: &workerv1.Apply_Workspace{Workspace: &workerv1.WorkspaceSpec{}}}

// A resource goes to an agent of its worker that applies its kind; with
// none, the worker is unreachable, or its agents too old for it.
func TestAResourceGoesToAnAgentThatAppliesItsKind(t *testing.T) {
	r := NewRegistry()
	one, other := uuid.New(), uuid.New()
	if _, err := r.Get(one, Workspace); !errors.Is(err, ErrUnreachable) {
		t.Fatalf("got %v", err)
	}
	r.Attach(one, "older", driver{"older"}, []string{Workspace}, nil)
	detach := r.Attach(one, "newer", driver{"newer"}, []string{Workspace, Volume}, nil)
	r.Attach(other, "other", driver{"other"}, []string{Volume}, nil)
	for range 4 {
		got, err := r.Get(one, Volume)
		if by(t, got, err, plain) != "newer" {
			t.Fatal("a volume went to an agent that applies none")
		}
	}
	detach()
	if _, err := r.Get(one, Volume); !errors.Is(err, ErrOutdated) {
		t.Fatalf("got %v", err)
	}
	got, err := r.Get(one, Workspace)
	if by(t, got, err, plain) != "older" {
		t.Fatal("the agent left is not given its kind")
	}
}

// What needs a feature goes to an agent that has it at that version; an
// agent lists every version of a feature it still does.
func TestWhatNeedsAFeatureGoesToAnAgentThatHasIt(t *testing.T) {
	r := NewRegistry()
	one := uuid.New()
	r.Attach(one, "older", driver{"older"}, []string{Workspace}, nil)
	gang := &workerv1.Apply{Spec: &workerv1.Apply_Workspace{Workspace: &workerv1.WorkspaceSpec{Gang: &workerv1.Gang{Name: "c", Size: 2}}}}
	d, err := r.Get(one, Workspace)
	if err != nil {
		t.Fatal(err)
	}
	_, err = d.Apply(context.Background(), gang)
	var refused interface {
		Permanent() bool
		Public() (string, string)
	}
	if !errors.Is(err, ErrOutdated) || !errors.As(err, &refused) || !refused.Permanent() {
		t.Fatalf("got %v, want a permanent refusal", err)
	}
	if code, _ := refused.Public(); code != "worker_outdated" {
		t.Fatalf("code %q", code)
	}
	if by(t, d, nil, plain) != "older" {
		t.Fatal("what every agent does needs no feature")
	}

	// So does what the contract holds for a feature no agent has yet.
	moving := &workerv1.Apply{Spec: &workerv1.Apply_Volume{Volume: &workerv1.VolumeSpec{Transfer: &workerv1.Transfer{Id: "t"}}}}
	if got := Needs(moving); len(got) != 1 || got[0] != VolumeTransfers {
		t.Fatalf("a transfer needs %v", got)
	}

	single := &workerv1.Apply{Spec: &workerv1.Apply_Workspace{Workspace: &workerv1.WorkspaceSpec{
		Accelerator: &workerv1.Accelerator{Class: "t4", Count: 1},
	}}}
	if got := Needs(single); len(got) != 0 {
		t.Fatalf("single accelerator needs %v, want none", got)
	}
	multi := &workerv1.Apply{Spec: &workerv1.Apply_Workspace{Workspace: &workerv1.WorkspaceSpec{
		Accelerators: []*workerv1.Accelerator{{Class: "a100", Count: 1}, {Class: "t4", Count: 1}},
	}}}
	if got := Needs(multi); len(got) != 1 || got[0] != MultiAccelerator {
		t.Fatalf("multi accelerator needs %v, want [%s]", got, MultiAccelerator)
	}
	mtls := &workerv1.Apply{Spec: &workerv1.Apply_Workspace{Workspace: &workerv1.WorkspaceSpec{
		SidecarTls: &workerv1.SidecarTLS{CaCert: "ca", Cert: "cert", Key: "key"},
	}}}
	if got := Needs(mtls); len(got) != 1 || got[0] != SidecarMTLS {
		t.Fatalf("sidecar tls needs %v, want [%s]", got, SidecarMTLS)
	}
	rootTasks := &workerv1.Apply{Spec: &workerv1.Apply_Workspace{Workspace: &workerv1.WorkspaceSpec{
		RootTasks: true,
	}}}
	if got := Needs(rootTasks); len(got) != 1 || got[0] != TaskRoot {
		t.Fatalf("root tasks needs %v, want [%s]", got, TaskRoot)
	}
	if _, err := d.Apply(context.Background(), rootTasks); !errors.Is(err, ErrOutdated) {
		t.Fatalf("older agent accepted root_tasks: %v, want ErrOutdated", err)
	}
	extVol := &workerv1.Apply{Spec: &workerv1.Apply_Volume{Volume: &workerv1.VolumeSpec{
		Id: "v1", ExternalClaim: "pvc-assets",
	}}}
	if got := Needs(extVol); len(got) != 1 || got[0] != ExternalVolumes {
		t.Fatalf("external volume needs %v, want [%s]", got, ExternalVolumes)
	}
	cloneExt := &workerv1.Apply{Spec: &workerv1.Apply_Volume{Volume: &workerv1.VolumeSpec{
		Id: "v2", CloneOf: "v1", CloneOfClaim: "pvc-assets",
	}}}
	if got := Needs(cloneExt); len(got) != 2 || got[0] != VolumeClones || got[1] != ExternalVolumes {
		t.Fatalf("clone of external volume needs %v, want [%s %s]", got, VolumeClones, ExternalVolumes)
	}
	extMount := &workerv1.Apply{Spec: &workerv1.Apply_Workspace{Workspace: &workerv1.WorkspaceSpec{
		Mounts: []*workerv1.Mount{{VolumeId: "v1", Path: "/data", ClaimName: "pvc-assets"}},
	}}}
	if got := Needs(extMount); len(got) != 1 || got[0] != ExternalVolumes {
		t.Fatalf("external workspace mount needs %v, want [%s]", got, ExternalVolumes)
	}
	subPathMount := &workerv1.Apply{Spec: &workerv1.Apply_Workspace{Workspace: &workerv1.WorkspaceSpec{
		Mounts: []*workerv1.Mount{{VolumeId: "v1", Path: "/data", SubPath: "cs101/lab1/stu42"}},
	}}}
	if got := Needs(subPathMount); len(got) != 1 || got[0] != MountSubPath {
		t.Fatalf("sub_path workspace mount needs %v, want [%s]", got, MountSubPath)
	}
	if _, err := d.Apply(context.Background(), subPathMount); !errors.Is(err, ErrOutdated) {
		t.Fatalf("older agent accepted mount sub_path: %v, want ErrOutdated", err)
	}
	plainMount := &workerv1.Apply{Spec: &workerv1.Apply_Workspace{Workspace: &workerv1.WorkspaceSpec{
		Mounts: []*workerv1.Mount{{VolumeId: "v1", Path: "/data"}},
	}}}
	if got := Needs(plainMount); len(got) != 0 {
		t.Fatalf("plain workspace mount needs %v, want none", got)
	}
	if r.HasFeature(one, Workspace, SidecarMTLS) {
		t.Fatal("HasFeature reported true when no agent lists SidecarMTLS")
	}

	next := Feature{Gang.Name, Gang.Version + 1}
	r.Attach(one, "newer", driver{"newer"}, []string{Workspace}, []Feature{Gang, next, SidecarMTLS, TaskRoot, MountSubPath})
	if by(t, d, nil, rootTasks) != "newer" {
		t.Fatal("root tasks did not route to agent advertising TaskRoot")
	}
	if by(t, d, nil, subPathMount) != "newer" {
		t.Fatal("sub_path mount did not route to agent advertising MountSubPath")
	}
	if !r.HasFeature(one, Workspace, SidecarMTLS) {
		t.Fatal("HasFeature reported false when active agent lists SidecarMTLS")
	}
	for range 4 {
		if by(t, d, nil, gang) != "newer" {
			t.Fatal("a gang went to an agent that has none")
		}
	}
	if _, err := r.pick(one, Workspace, []Feature{next}); err != nil {
		t.Fatalf("an agent that lists both versions does the next one: %v", err)
	}
	if _, err := r.pick(one, Workspace, []Feature{{Gang.Name, Gang.Version + 2}}); !errors.Is(err, ErrOutdated) {
		t.Fatalf("got %v for a version no agent lists", err)
	}
}

func TestFeaturesAreNamedWithTheirVersion(t *testing.T) {
	for _, listed := range []string{"gang.v1", "mount.read_only.v12"} {
		f, err := ParseFeature(listed)
		if err != nil || f.String() != listed {
			t.Fatalf("%s: got %v, %v", listed, f, err)
		}
	}
	for _, listed := range []string{"gang", "gang.v0", "gang.1", "Gang.v1", ".v1", "gang.v1.", "gang.v01"} {
		if _, err := ParseFeature(listed); err == nil {
			t.Fatalf("%q was read as a feature", listed)
		}
	}
	for _, ask := range asks {
		if _, err := ParseFeature(ask.feature.String()); err != nil {
			t.Fatal(err)
		}
	}
	if f, err := ParseFeature(AcceleratorSlices.String()); err != nil || f != AcceleratorSlices {
		t.Fatalf("AcceleratorSlices failed ParseFeature: %v, %v", f, err)
	}
}

func TestAcceleratorSlicesFeatureNeedsAndRouting(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Accelerators = []AcceleratorClass{
		{Name: "nvidia", Resource: "nvidia.com/gpu"},
		{
			Name:           "ascend-910b3-1-4",
			Resource:       "huawei.com/Ascend910B3",
			ExtraResources: map[string]int64{"huawei.com/Ascend910B3-memory": 16000},
		},
	}

	plainRun := &workerv1.Apply{Spec: &workerv1.Apply_Workspace{Workspace: &workerv1.WorkspaceSpec{
		Running: true, Accelerator: &workerv1.Accelerator{Class: "nvidia", Count: 1},
	}}}
	if got := NeedsFor(plainRun, cfg); len(got) != 0 {
		t.Fatalf("plain accelerator NeedsFor = %v, want empty", got)
	}

	slicedStopped := &workerv1.Apply{Spec: &workerv1.Apply_Workspace{Workspace: &workerv1.WorkspaceSpec{
		Running: false, Accelerator: &workerv1.Accelerator{Class: "ascend-910b3-1-4", Count: 1},
	}}}
	if got := NeedsFor(slicedStopped, cfg); len(got) != 0 {
		t.Fatalf("stopped sliced workspace NeedsFor = %v, want empty", got)
	}

	slicedRun := &workerv1.Apply{Spec: &workerv1.Apply_Workspace{Workspace: &workerv1.WorkspaceSpec{
		Running: true, Accelerator: &workerv1.Accelerator{Class: "ascend-910b3-1-4", Count: 1},
	}}}
	if got := NeedsFor(slicedRun, cfg); len(got) != 1 || got[0] != AcceleratorSlices {
		t.Fatalf("running sliced workspace NeedsFor = %v, want [%s]", got, AcceleratorSlices)
	}

	r := NewRegistry()
	wID := uuid.New()
	r.Attach(wID, "old-agent", driver{"old-agent"}, []string{Workspace}, Baseline)
	if _, err := r.GetRequiring(wID, Workspace, AcceleratorSlices); !errors.Is(err, ErrOutdated) {
		t.Fatalf("old agent without AcceleratorSlices: got %v, want ErrOutdated", err)
	}

	// During a rolling upgrade with both old and new agents connected, commands
	// requiring AcceleratorSlices must route exclusively to the upgraded agent.
	r.Attach(wID, "new-agent", driver{"new-agent"}, []string{Workspace}, append(Baseline, AcceleratorSlices))
	d, err := r.GetRequiring(wID, Workspace, AcceleratorSlices)
	if err != nil {
		t.Fatalf("GetRequiring with upgraded agent failed: %v", err)
	}
	for range 6 {
		if got := by(t, d, nil, slicedRun); got != "new-agent" {
			t.Fatalf("sliced apply routed to %q, want new-agent", got)
		}
	}
}

func TestValidateClaimName(t *testing.T) {
	for _, valid := range []string{"pvc-assets", "a", "data.shared-1", strings.Repeat("a", 253)} {
		if err := ValidateClaimName(valid); err != nil {
			t.Errorf("ValidateClaimName(%q) unexpected error: %v", valid, err)
		}
	}
	for _, invalid := range []string{
		"", "vol-abc1234567", "vol-", "UpperCase", "-leading", "trailing-",
		".dot", "dot.", "a..b", "a.-b", "a-.b", "has space", "a/b", strings.Repeat("a", 254),
	} {
		if err := ValidateClaimName(invalid); err == nil {
			t.Errorf("ValidateClaimName(%q) accepted invalid claim name", invalid)
		}
	}
}

// A replica claims a worker's rows of a kind only while one of its agents
// here applies that kind.
func TestAWorkerIsHeldForTheKindsItsAgentsHereApply(t *testing.T) {
	r := NewRegistry()
	one, other := uuid.New(), uuid.New()
	r.Attach(one, "older", driver{"older"}, []string{Workspace}, nil)
	detach := r.Attach(one, "newer", driver{"newer"}, []string{Workspace, Volume}, nil)
	r.Attach(other, "other", driver{"other"}, []string{Volume}, nil)
	if got := r.Held(Workspace); len(got) != 1 || got[0] != one {
		t.Fatalf("workspaces held for %v", got)
	}
	if got := r.Held(Volume); len(got) != 2 {
		t.Fatalf("volumes held for %v", got)
	}
	detach()
	if got := r.Held(Volume); len(got) != 1 || got[0] != other {
		t.Fatalf("volumes held for %v once the newer agent left", got)
	}
}

// A newer driver of an agent instance replaces its older one at once,
// whose link may not yet be noticed dead.
func TestANewerDriverOfAnInstanceReplacesTheOlder(t *testing.T) {
	r := NewRegistry()
	one := uuid.New()
	detachStale := r.Attach(one, "agent-0", driver{"stale"}, []string{Workspace}, nil)
	r.Attach(one, "agent-0", driver{"fresh"}, []string{Workspace}, nil)
	for range 3 {
		got, err := r.Get(one, Workspace)
		if by(t, got, err, plain) != "fresh" {
			t.Fatal("the stale link is still given work")
		}
	}
	detachStale()
	got, err := r.Get(one, Workspace)
	if by(t, got, err, plain) != "fresh" {
		t.Fatal("the stale link's end detached the fresh one")
	}
}

func TestPendingAgentCannotBeReleasedByReplacedLink(t *testing.T) {
	r := NewRegistry()
	id := uuid.New()
	wakes := 0
	r.OnAttach(func() { wakes++ })
	detach, staleHold := r.AttachHeld(id, "agent", driver{"old"}, []string{Workspace}, nil)
	_, hold := r.AttachHeld(id, "agent", driver{"new"}, []string{Workspace}, nil)
	staleHold(false)
	detach()
	if len(r.Held(Workspace)) != 0 || wakes != 0 {
		t.Fatal("pending link made claimable before its own snapshot")
	}
	hold(false)
	if len(r.Held(Workspace)) != 1 || wakes != 1 {
		t.Fatal("validated link did not wake the worker")
	}
}

// An agent that holds its cluster as it is is sent nothing: its worker's
// rows are not claimed here until it is resumed.
func TestAWorkerInMaintenanceIsSentNothing(t *testing.T) {
	r := NewRegistry()
	one := uuid.New()
	r.Attach(one, "agent-0", driver{"held"}, []string{Workspace}, nil)
	resumed := 0
	r.OnAttach(func() { resumed++ })
	r.Hold(one, "agent-0", true)
	if _, err := r.Get(one, Workspace); !errors.Is(err, ErrMaintenance) {
		t.Fatalf("got %v", err)
	}
	if got := r.Held(Workspace); len(got) != 0 {
		t.Fatalf("held %v", got)
	}
	r.Hold(one, "agent-0", false)
	if got := r.Held(Workspace); len(got) != 1 || resumed != 1 {
		t.Fatalf("held %v after a resume, woken %d times", got, resumed)
	}
}

// An agent that is stopping is sent nothing another agent of its worker can
// take, and what none other can still goes to it.
func TestAnAgentThatLeavesIsSentWhatNoOtherCanTake(t *testing.T) {
	r := NewRegistry()
	one := uuid.New()
	r.Attach(one, "old", driver{"old"}, []string{Workspace}, nil)
	r.Attach(one, "new", driver{"new"}, []string{Workspace}, nil)
	r.Leave(one, "old", true)
	for range 4 {
		d, err := r.Get(one, Workspace)
		if got := by(t, d, err, plain); got != "new" {
			t.Fatalf("sent to %s", got)
		}
	}
	r.Leave(one, "new", true)
	d, err := r.Get(one, Workspace)
	if got := by(t, d, err, plain); got == "" {
		t.Fatal("sent to none")
	}
}

func TestDigestBackwardCompatibilityAndExternalFields(t *testing.T) {
	// Legacy statuses (CapacityMb=0, External=false) must keep the exact
	// pre-upgrade SHA-256 format so brief digests from older agents match.
	legacy := []*workerv1.ObjectStatus{
		{Object: Ref(Volume, "v1"), Generation: 2, Phase: workerv1.Phase_PHASE_READY},
		{Object: Ref(Workspace, "w1"), Generation: 1, Phase: workerv1.Phase_PHASE_READY},
	}
	wantLegacy := sha256.Sum256([]byte("volume/v1/2/2\nworkspace/w1/1/2"))
	if got := Digest(legacy); !bytes.Equal(got, wantLegacy[:]) {
		t.Fatalf("legacy digest changed: got %x, want %x", got, wantLegacy)
	}

	// External statuses include CapacityMb and External so offline resizes and
	// external status transitions invalidate brief digests.
	ext10 := []*workerv1.ObjectStatus{
		{Object: Ref(Volume, "ext1"), Generation: 0, Phase: workerv1.Phase_PHASE_READY, CapacityMb: 10240, External: true},
	}
	ext20 := []*workerv1.ObjectStatus{
		{Object: Ref(Volume, "ext1"), Generation: 0, Phase: workerv1.Phase_PHASE_READY, CapacityMb: 20480, External: true},
	}
	if bytes.Equal(Digest(ext10), Digest(ext20)) {
		t.Fatal("Digest did not change when external volume capacity_mb changed")
	}
	extNonExternal := []*workerv1.ObjectStatus{
		{Object: Ref(Volume, "ext1"), Generation: 0, Phase: workerv1.Phase_PHASE_READY, CapacityMb: 10240, External: false},
	}
	if bytes.Equal(Digest(ext10), Digest(extNonExternal)) {
		t.Fatal("Digest did not distinguish External=true from External=false")
	}
}
