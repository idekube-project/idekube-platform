package agent

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/worker"
	"github.com/idekube-project/idekube-platform/backend/worker/gateway"
	"github.com/idekube-project/idekube-platform/backend/worker/link"
)

// A command holding a field this release does not know, however deep, is
// told apart: applying the rest could leave out what keeps a workspace safe.
func TestAFieldThisReleaseDoesNotKnowIsFound(t *testing.T) {
	spec := &workerv1.WorkspaceSpec{Id: "abc", Network: &workerv1.NetworkPolicy{}}
	command := &workerv1.Command{Body: &workerv1.Command_Apply{Apply: &workerv1.Apply{
		Spec: &workerv1.Apply_Workspace{Workspace: spec},
	}}}
	if unknown(command) {
		t.Fatal("a command this release reads in full was refused")
	}
	// A newer release added field 999 to the network policy.
	raw, err := proto.Marshal(spec.Network)
	if err != nil {
		t.Fatal(err)
	}
	raw = protowire.AppendVarint(protowire.AppendTag(raw, 999, protowire.VarintType), 1)
	newer := &workerv1.NetworkPolicy{}
	if err := proto.Unmarshal(raw, newer); err != nil {
		t.Fatal(err)
	}
	spec.Network = newer
	if !unknown(command) {
		t.Fatal("a field of a newer release went unnoticed")
	}
}

type pruned struct {
	Cluster
	removed []string
}

func (p *pruned) Routines() []worker.Routine { return nil }

func (p *pruned) Strangers(context.Context) (map[string]uint32, error) { return nil, nil }

func (p *pruned) Delete(_ context.Context, o *workerv1.Object) (*workerv1.Observation, error) {
	key := o.Kind + "/" + o.Id
	prior := slices.Contains(p.removed, key)
	p.removed = append(p.removed, key)
	// First delete of a workspace simulates scale-to-zero (pending); second finishes teardown.
	if o.Kind == worker.Workspace && !prior {
		return worker.Seen(workerv1.Phase_PHASE_PENDING, ""), nil
	}
	return worker.Seen(workerv1.Phase_PHASE_ABSENT, ""), nil
}

// What an unrecognized workspace or volume left behind is removed only once
// it was an orphan for a while, over two snapshots at least, waiting until
// orphan workspaces finish terminating before deleting orphan PVCs.
func TestAnOrphanIsRemovedOnlyAfterItsGrace(t *testing.T) {
	cluster := &pruned{}
	a := New(Options{Cluster: cluster, Log: slog.Default()})
	a.leading.Store(true)
	// Put volume before workspace in input to verify workspace is still deleted first.
	orphans := []*workerv1.Object{worker.Ref(worker.Volume, "v"), worker.Ref(worker.Workspace, "w")}
	if err := a.prune(t.Context(), orphans); err != nil || len(cluster.removed) != 0 {
		t.Fatalf("removed %v at once, %v", cluster.removed, err)
	}
	if a.OrphanClaims() != 1 {
		t.Errorf("counted %d orphan claims", a.OrphanClaims())
	}
	a.strays[ref{worker.Workspace, "w"}] = time.Now().Add(-orphanGrace)
	a.strays[ref{worker.Volume, "v"}] = time.Now().Add(-orphanGrace)
	// First due pass scales workspace to zero (pending) and holds off on deleting the PVC.
	if err := a.prune(t.Context(), orphans); err != nil || !slices.Equal(cluster.removed, []string{"workspace/w"}) {
		t.Fatalf("first due pass removed %v, %v", cluster.removed, err)
	}
	// Second due pass finishes workspace teardown (absent), then removes the PVC.
	if err := a.prune(t.Context(), orphans); err != nil || !slices.Equal(cluster.removed, []string{"workspace/w", "workspace/w", "volume/v"}) {
		t.Fatalf("second due pass removed %v, %v", cluster.removed, err)
	}
	// A row that turned up meanwhile ends the wait.
	if err := a.prune(t.Context(), nil); err != nil || len(a.strays) != 0 {
		t.Fatalf("still waiting on %v", a.strays)
	}
}

func TestAnOrphanIsNeverRemovedInMaintenanceOrDraining(t *testing.T) {
	cluster := &pruned{}
	a := New(Options{Cluster: cluster, Log: slog.Default()})
	a.leading.Store(true)
	orphans := []*workerv1.Object{worker.Ref(worker.Workspace, "w"), worker.Ref(worker.Volume, "v")}
	a.strays[ref{worker.Workspace, "w"}] = time.Now().Add(-2 * orphanGrace)
	a.strays[ref{worker.Volume, "v"}] = time.Now().Add(-2 * orphanGrace)

	a.mu.Lock()
	a.memory.Maintenance = worker.ManualMaintenance
	a.memory.HoldKind = worker.HoldManual
	a.opMode.Store(int32(modeManualHold))
	a.mu.Unlock()
	if err := a.prune(t.Context(), orphans); err != nil || len(cluster.removed) != 0 {
		t.Fatalf("pruned while held in maintenance: %v, %v", cluster.removed, err)
	}

	a.mu.Lock()
	a.memory.Maintenance = ""
	a.opMode.Store(int32(modeDraining))
	a.mu.Unlock()
	if err := a.prune(t.Context(), orphans); err != nil || len(cluster.removed) != 0 {
		t.Fatalf("pruned while draining: %v, %v", cluster.removed, err)
	}
}

type foreignRejectCluster struct {
	pruned
	foreign map[string]bool
}

func (f *foreignRejectCluster) Delete(ctx context.Context, o *workerv1.Object) (*workerv1.Observation, error) {
	if f.foreign[o.Kind+"/"+o.Id] {
		return nil, worker.ErrForeignObject
	}
	return f.pruned.Delete(ctx, o)
}

func TestPruneSkipsForeignWorkerObjectsWithoutBlockingOwnCleanup(t *testing.T) {
	cluster := &foreignRejectCluster{
		foreign: map[string]bool{"workspace/other-ws": true, "volume/other-vol": true},
	}
	a := New(Options{Cluster: cluster, Log: slog.New(slog.DiscardHandler)})
	a.leading.Store(true)
	orphans := []*workerv1.Object{
		worker.Ref(worker.Workspace, "other-ws"),
		worker.Ref(worker.Volume, "other-vol"),
		worker.Ref(worker.Volume, "own-vol"),
	}
	for _, o := range orphans {
		a.strays[ref{o.Kind, o.Id}] = time.Now().Add(-2 * orphanGrace)
	}
	if err := a.prune(t.Context(), orphans); err != nil {
		t.Fatalf("prune failed on foreign object: %v", err)
	}
	if !slices.Equal(cluster.removed, []string{"volume/own-vol"}) {
		t.Fatalf("removed = %v, want only [volume/own-vol]", cluster.removed)
	}
}

func TestDrainingReleasesManualMaintenanceButPreservesSafetyHold(t *testing.T) {
	cluster := &remembering{}
	a := New(Options{Cluster: cluster, Log: slog.Default()})
	told := func(epoch uint64, maintenance, draining bool) {
		t.Helper()
		if err := a.assess(t.Context(), &workerv1.Configure{
			Installation: "i1", WorkerId: "w1", Epoch: epoch, Maintenance: maintenance, Draining: draining,
		}); err != nil {
			t.Fatal(err)
		}
	}
	told(10, false, false)
	told(11, true, false)
	if a.Held() != worker.ManualMaintenance || a.mode() != modeManualHold {
		t.Fatalf("expected manual maintenance hold, got held=%q mode=%v", a.Held(), a.mode())
	}
	// Draining from manual maintenance releases the command hold.
	told(11, false, true)
	if a.Held() != "" || a.mode() != modeDraining {
		t.Fatalf("draining did not release manual maintenance: held=%q mode=%v", a.Held(), a.mode())
	}
	// Finishing drain returns to manual maintenance.
	told(12, true, false)
	if a.Held() != worker.ManualMaintenance || a.mode() != modeManualHold {
		t.Fatalf("post-drain did not return to manual maintenance: held=%q mode=%v", a.Held(), a.mode())
	}
	// Safety hold (epoch rollback) must never be released by draining.
	if err := a.resume(t.Context(), 12, ""); err != nil {
		t.Fatal(err)
	}
	told(5, false, false)
	if a.Held() == "" || a.mode() != modeSafetyHold {
		t.Fatal("epoch rollback did not trigger safety hold")
	}
	told(13, false, true)
	if a.Held() == "" || a.mode() != modeSafetyHold {
		t.Fatalf("draining bypassed safety hold: held=%q mode=%v", a.Held(), a.mode())
	}
}

type remembering struct {
	Cluster
	kept worker.Memory
}

func (r *remembering) Routines() []worker.Routine { return nil }

func (r *remembering) Strangers(context.Context) (map[string]uint32, error) { return nil, nil }

func (r *remembering) Recall(context.Context) (worker.Memory, error) { return r.kept, nil }

func (r *remembering) Remember(_ context.Context, m worker.Memory) error { r.kept = m; return nil }

// What the agent keeps decides whether it trusts the control plane: an
// epoch lower than one it saw holds the cluster as it is, whatever comes
// after, until a resume; another installation or worker starts afresh.
func TestAnEpochGoneBackHoldsTheClusterUntilAResume(t *testing.T) {
	cluster := &remembering{}
	a := New(Options{Cluster: cluster, Log: slog.Default()})
	told := func(installation, worker string, epoch uint64, maintenance bool) {
		t.Helper()
		if err := a.assess(t.Context(), &workerv1.Configure{
			Installation: installation, WorkerId: worker, Epoch: epoch, Maintenance: maintenance,
		}); err != nil {
			t.Fatal(err)
		}
	}
	told("i1", "w1", 10, false)
	told("i1", "w1", 12, false)
	if a.Held() != "" || cluster.kept.Epoch != 12 {
		t.Fatalf("held %q at epoch %d", a.Held(), cluster.kept.Epoch)
	}
	told("i1", "w1", 7, false)
	if a.Held() == "" || cluster.kept.Maintenance == "" {
		t.Fatal("an epoch gone back was trusted")
	}
	// The restored database catches up with the epoch: the hold stays.
	told("i1", "w1", 13, false)
	if a.Held() == "" || cluster.kept.Epoch != 12 {
		t.Fatalf("held %q at epoch %d", a.Held(), cluster.kept.Epoch)
	}
	if err := a.resume(t.Context(), 8, ""); err != nil || a.Held() != "" || cluster.kept.Epoch != 8 {
		t.Fatalf("held %q at epoch %d after a resume, %v", a.Held(), cluster.kept.Epoch, err)
	}
	told("i1", "w1", 9, true)
	if a.Held() == "" {
		t.Fatal("a worker put in maintenance was not held")
	}
	told("i2", "w2", 1, false)
	if a.Held() != "" || cluster.kept.Installation != "i2" {
		t.Fatalf("another installation was not started afresh: %+v", cluster.kept)
	}
}

func TestRestoreFenceHoldsWithinSameEpochAndAcrossRepeatedRestores(t *testing.T) {
	cluster := &remembering{}
	a := New(Options{Cluster: cluster, Log: slog.New(slog.DiscardHandler)})
	told := func(epoch uint64, restoreID string, maintenance, draining bool) {
		t.Helper()
		if err := a.assess(t.Context(), &workerv1.Configure{
			Installation: "i1", WorkerId: "w1", Epoch: epoch, RestoreId: restoreID,
			Maintenance: maintenance, Draining: draining,
		}); err != nil {
			t.Fatal(err)
		}
	}

	// Pre-upgrade agent memory with empty RestoreID adopts the first fence cleanly.
	cluster.kept = worker.Memory{Installation: "i1", Worker: "w1", Epoch: 10}
	told(10, "r0", false, false)
	if a.Held() != "" || cluster.kept.RestoreID != "r0" {
		t.Fatalf("pre-upgrade adopt: held=%q kept=%+v", a.Held(), cluster.kept)
	}

	// Database restored within the SAME epoch window (epoch == 10): fence rotated r0 -> r1.
	told(10, "r1", false, false)
	if a.Held() == "" || a.Held() == worker.ManualMaintenance {
		t.Fatalf("same-epoch restore fence did not trigger safety hold: held=%q", a.Held())
	}
	if cluster.kept.RestoreID != "r0" {
		t.Fatalf("restore hold overwrote remembered restore_id: %+v", cluster.kept)
	}

	// Epoch advancing or attempting to drain must never clear the restore fence hold.
	told(15, "r1", false, true)
	if a.Held() == "" || a.mode() != modeSafetyHold {
		t.Fatalf("epoch advance / drain bypassed restore fence hold: held=%q mode=%v", a.Held(), a.mode())
	}

	// Admin resumes worker: agent adopts r1 and leaves maintenance.
	if err := a.resume(t.Context(), 16, "r1"); err != nil {
		t.Fatal(err)
	}
	if a.Held() != "" || cluster.kept.RestoreID != "r1" || cluster.kept.Epoch != 16 {
		t.Fatalf("after resume: held=%q kept=%+v", a.Held(), cluster.kept)
	}

	// Even if worker was in manual maintenance when restored again (r1 -> r2),
	// hold upgrades to a safety hold that drain cannot bypass.
	told(16, "r1", true, false)
	if a.Held() != worker.ManualMaintenance {
		t.Fatalf("expected manual maintenance, got %q", a.Held())
	}
	told(16, "r2", true, false)
	if a.Held() == "" || a.Held() == worker.ManualMaintenance {
		t.Fatalf("restore during manual maintenance did not upgrade to safety hold: %q", a.Held())
	}
	told(17, "r2", false, true)
	if a.Held() == "" || a.mode() != modeSafetyHold {
		t.Fatalf("drain bypassed upgraded restore fence hold: held=%q mode=%v", a.Held(), a.mode())
	}
}

type rolling struct {
	remembering
	rollout worker.Rollout
	rolled  []string
}

func (r *rolling) Rollout(context.Context) (worker.Rollout, error) { return r.rollout, nil }
func (r *rolling) RollOut(_ context.Context, image string) error {
	r.rolled = append(r.rolled, image)
	r.rollout = worker.Rollout{Image: image, Status: worker.RolloutProgressing}
	return nil
}

// The leading agent rolls the agents out to the control plane's release
// when the settings say so, keeps what it does first, and rolls back a
// rollout that gave up, never trying its image again.
func TestAgentsFollowTheControlPlanesRelease(t *testing.T) {
	cluster := &rolling{rollout: worker.Rollout{Image: "ghcr.io/x/agent:v1", Status: worker.RolloutComplete}}
	a := New(Options{Cluster: cluster, Log: slog.Default()})
	a.leading.Store(true)
	a.release = "v2"
	if err := a.upgrade(t.Context()); err != nil || len(cluster.rolled) != 0 {
		t.Fatalf("rolled %v without being asked, %v", cluster.rolled, err)
	}
	a.settings.Agent.AutoUpgrade = true
	if err := a.upgrade(t.Context()); err != nil || !slices.Equal(cluster.rolled, []string{"ghcr.io/x/agent:v2"}) ||
		cluster.kept.UpgradeFrom != "ghcr.io/x/agent:v1" || cluster.kept.UpgradePhase != worker.UpgradeRollingOut {
		t.Fatalf("rolled %v, kept %+v, %v", cluster.rolled, cluster.kept, err)
	}
	// The new agents never become available: back to the release before, staying in UpgradeRollingBack until complete.
	cluster.rollout.Status = worker.RolloutFailed
	if err := a.upgrade(t.Context()); err != nil || cluster.rollout.Image != "ghcr.io/x/agent:v1" ||
		cluster.kept.FailedImage != "ghcr.io/x/agent:v2" || cluster.kept.UpgradePhase != worker.UpgradeRollingBack {
		t.Fatalf("rolled %v, kept %+v, %v", cluster.rolled, cluster.kept, err)
	}
	// Once rollback completes, UpgradeRollingBack transitions cleanly to UpgradeIdle and never retries failed v2.
	cluster.rollout.Status = worker.RolloutComplete
	if err := a.upgrade(t.Context()); err != nil || cluster.kept.UpgradeFrom != "" || cluster.kept.UpgradePhase != worker.UpgradeIdle || len(cluster.rolled) != 2 {
		t.Fatalf("rollback completion: rolled=%v kept=%+v err=%v", cluster.rolled, cluster.kept, err)
	}
	if err := a.upgrade(t.Context()); err != nil || len(cluster.rolled) != 2 {
		t.Fatalf("tried a failed image again: %v, %v", cluster.rolled, err)
	}
	if retag("registry.local:5000/agent@sha256:abc", "v2") != "" || retag("registry.local:5000/agent", "v2") != "registry.local:5000/agent:v2" {
		t.Error("an image was retagged wrong")
	}
}

// A feature's routine runs when the cluster's objects change, on the agent
// that leads, and never while the cluster is held as it is; one that panics
// is tried again at its next turn.
func TestARoutineRunsOnTheLeaderOutOfMaintenance(t *testing.T) {
	a := New(Options{Cluster: &pruned{}, Log: slog.Default()})
	ran := make(chan struct{}, 8)
	r := routine{wake: make(chan struct{}, 1), Routine: worker.Routine{Name: "probe", Every: time.Hour, Do: func(context.Context) error {
		ran <- struct{}{}
		panic("as a routine might")
	}}}
	a.routines = []routine{r}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go a.repeat(ctx, r)
	runs := func() bool {
		a.signal()
		select {
		case <-ran:
			return true
		case <-time.After(100 * time.Millisecond):
			return false
		}
	}
	if runs() {
		t.Fatal("it ran on an agent that does not lead")
	}
	a.leading.Store(true)
	if !runs() || !runs() {
		t.Fatal("it did not run on the leader, again after it panicked")
	}
	a.mu.Lock()
	a.memory.Maintenance = "held"
	a.memory.HoldKind = worker.HoldSafetyFence
	a.opMode.Store(int32(modeSafetyHold))
	a.mu.Unlock()
	if runs() {
		t.Fatal("it ran in maintenance")
	}
}

// A link's commands wait for its own settings, though the agent applied a
// previous link's: until then it does not know whether the control plane's
// state went back.
func TestALinksCommandsWaitForItsSettings(t *testing.T) {
	cluster := &pruned{}
	a := New(Options{Cluster: cluster, Log: slog.Default()})
	a.configure.Do(func() { close(a.configured) })
	ready := make(chan struct{})
	handle := a.handle(ready)
	command := &workerv1.Frame{Body: &workerv1.Frame_Command{Command: &workerv1.Command{
		Body: &workerv1.Command_Delete{Delete: worker.Ref(worker.Workspace, "w")},
	}}}
	early, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if _, err := handle(early, command); !errors.Is(err, context.DeadlineExceeded) || len(cluster.removed) != 0 {
		t.Fatalf("ran before the link was ready: %v, removed %v", err, cluster.removed)
	}
	close(ready)
	if _, err := handle(t.Context(), command); err != nil || len(cluster.removed) != 1 {
		t.Fatalf("did not run once ready: %v, removed %v", err, cluster.removed)
	}
}

type watchedCluster struct {
	Cluster
	watched     bool
	route       gateway.Route
	found       bool
	routesCalls int
	routeCalls  int
	usageCtxErr error
	hasDeadline bool
}

func (w *watchedCluster) Routines() []worker.Routine { return nil }
func (w *watchedCluster) Features() []worker.Feature { return []worker.Feature{worker.Usage} }
func (w *watchedCluster) Watched() bool              { return w.watched }
func (w *watchedCluster) Routes() ([]gateway.Route, error) {
	w.routesCalls++
	return nil, nil
}
func (w *watchedCluster) Route(string) (gateway.Route, bool, error) {
	w.routeCalls++
	return w.route, w.found, nil
}
func (w *watchedCluster) Usage(ctx context.Context) (*workerv1.Usage, error) {
	deadline, ok := ctx.Deadline()
	w.hasDeadline = ok && time.Until(deadline) <= usageTimeout
	return nil, errors.New("stop")
}

func TestReadyAndSidecarLookupAvoidFullRouteScans(t *testing.T) {
	cluster := &watchedCluster{
		route: gateway.Route{ID: "ws1", Address: "10.0.0.4", AccessToken: "secret"},
		found: true,
	}
	a := New(Options{Cluster: cluster, Log: slog.Default()})
	if err := a.Ready(); err == nil {
		t.Fatal("Ready succeeded before informers synced")
	}
	cluster.watched = true
	if err := a.Ready(); err == nil {
		t.Fatal("Ready succeeded before first control-plane handshake")
	}
	a.standing.link(true)
	if err := a.Ready(); err != nil {
		t.Fatalf("Ready failed after informers synced and initial handshake: %v", err)
	}
	// A transient control-plane disconnect after the initial handshake keeps
	// the pod ready so workspaces remain reachable through the gateway.
	a.standing.link(false)
	if err := a.Ready(); err != nil {
		t.Fatalf("Ready failed on transient control-plane disconnect after handshake: %v", err)
	}
	if !a.isSidecarOf("ws1", "secret", "10.0.0.4:54321") {
		t.Fatal("matching sidecar request was rejected")
	}
	if a.isSidecarOf("ws1", "wrong", "10.0.0.4:54321") || a.isSidecarOf("ws1", "secret", "10.0.0.9:54321") {
		t.Fatal("mismatched sidecar request was accepted")
	}
	if cluster.routesCalls != 0 || cluster.routeCalls != 3 {
		t.Fatalf("routesCalls=%d routeCalls=%d, want 0 and 3", cluster.routesCalls, cluster.routeCalls)
	}
}

func TestSendUsageAppliesScrapeTimeout(t *testing.T) {
	cluster := &watchedCluster{}
	a := New(Options{Cluster: cluster, Log: slog.Default()})
	a.leading.Store(true)
	a.sendUsage(t.Context(), nil)
	if !cluster.hasDeadline {
		t.Fatal("Cluster.Usage was called without a bounded timeout")
	}
}

func TestNoteSignalsOnlyOnWorkspaceOrInitialSync(t *testing.T) {
	a := New(Options{Cluster: &pruned{}, Log: slog.Default()})
	a.note(worker.Ref(worker.Volume, "v1"))
	select {
	case <-a.reroute:
		t.Fatal("volume change woke reroute")
	default:
	}
	a.note(worker.Ref(worker.Workspace, "w1"))
	select {
	case <-a.reroute:
	default:
		t.Fatal("workspace change did not wake reroute")
	}
	a.note()
	select {
	case <-a.reroute:
	default:
		t.Fatal("initial sync did not wake reroute")
	}
}

type conflictingMemoryCluster struct {
	rolling
	conflictsLeft int
	rememberCalls int
}

func (c *conflictingMemoryCluster) Remember(ctx context.Context, m worker.Memory) error {
	c.rememberCalls++
	if c.conflictsLeft > 0 {
		c.conflictsLeft--
		return worker.ErrMemoryConflict
	}
	return c.rolling.Remember(ctx, m)
}

func TestStandbyBecomingLeaderRecallsUpgradeFromAndRetriesCASConflict(t *testing.T) {
	// Leader A started an upgrade from v1 -> v2 and persisted UpgradeFrom in shared ConfigMap.
	shared := &conflictingMemoryCluster{
		rolling: rolling{
			remembering: remembering{kept: worker.Memory{
				Installation: "i1", Worker: "w1", Epoch: 3, UpgradeFrom: "ghcr.io/x/agent:v1", Version: "10",
			}},
			rollout: worker.Rollout{Image: "ghcr.io/x/agent:v2", Status: worker.RolloutFailed},
		},
		conflictsLeft: 2,
	}
	// Standby B starts with empty in-memory a.memory and takes over leadership.
	b := New(Options{Cluster: shared, Log: slog.New(slog.DiscardHandler)})
	b.leading.Store(true)
	b.release = "v2"
	b.settings.Agent.AutoUpgrade = true

	if err := b.upgrade(t.Context()); err != nil {
		t.Fatalf("standby B upgrade rollback failed: %v", err)
	}
	if !slices.Equal(shared.rolled, []string{"ghcr.io/x/agent:v1"}) {
		t.Fatalf("standby B did not roll back to UpgradeFrom: rolled=%v", shared.rolled)
	}
	if shared.kept.FailedImage != "ghcr.io/x/agent:v2" || shared.kept.UpgradePhase != worker.UpgradeRollingBack {
		t.Fatalf("kept memory during rollback = %+v, want FailedImage=v2 and UpgradeRollingBack", shared.kept)
	}
	shared.rollout.Status = worker.RolloutComplete
	if err := b.upgrade(t.Context()); err != nil {
		t.Fatalf("standby B rollback finish failed: %v", err)
	}
	if shared.kept.FailedImage != "ghcr.io/x/agent:v2" || shared.kept.UpgradeFrom != "" || shared.kept.UpgradePhase != worker.UpgradeIdle {
		t.Fatalf("kept memory = %+v, want FailedImage=v2 and empty UpgradeFrom", shared.kept)
	}
	if shared.rememberCalls != 4 {
		t.Fatalf("Remember calls = %d, want 4 (2 CAS conflicts + 1 persist FailedImage/RollingBack before RollOut + 1 clear UpgradeFrom on completion)", shared.rememberCalls)
	}
}

type orderCheckCluster struct {
	rolling
	events         []string
	failAfterRoll  bool
	rollOutErr     error
	seenFailedWhen string
}

func (o *orderCheckCluster) Remember(ctx context.Context, m worker.Memory) error {
	if o.failAfterRoll && len(o.rolled) > 0 {
		o.events = append(o.events, "remember-post-rollout-crash")
		return errors.New("simulated crash before clearing UpgradeFrom")
	}
	o.events = append(o.events, "remember:failed="+m.FailedImage+",from="+m.UpgradeFrom)
	return o.rolling.Remember(ctx, m)
}

func (o *orderCheckCluster) RollOut(ctx context.Context, image string) error {
	o.seenFailedWhen = o.kept.FailedImage
	o.events = append(o.events, "rollout:"+image)
	if o.rollOutErr != nil {
		return o.rollOutErr
	}
	return o.rolling.RollOut(ctx, image)
}

func TestUpgradeRollbackPersistsFailedImageBeforeRollOutAndSurvivesCrash(t *testing.T) {
	t.Run("crash after RollOut before rollback finishes never retries bad image", func(t *testing.T) {
		cluster := &orderCheckCluster{
			rolling: rolling{
				remembering: remembering{kept: worker.Memory{
					Installation: "i1", Worker: "w1", Epoch: 5, UpgradeFrom: "ghcr.io/x/agent:v1",
				}},
				rollout: worker.Rollout{Image: "ghcr.io/x/agent:v2", Status: worker.RolloutFailed},
			},
			failAfterRoll: true,
		}
		leader1 := New(Options{Cluster: cluster, Log: slog.New(slog.DiscardHandler)})
		leader1.leading.Store(true)
		leader1.release = "v2"
		leader1.settings.Agent.AutoUpgrade = true

		// Leader 1 persists FailedImage+UpgradeRollingBack, triggers RollOut(v1), and stops while rollback progresses.
		if err := leader1.upgrade(t.Context()); err != nil {
			t.Fatalf("unexpected rollback initiation error: %v", err)
		}
		if cluster.seenFailedWhen != "ghcr.io/x/agent:v2" {
			t.Fatalf("FailedImage at RollOut time = %q, want ghcr.io/x/agent:v2 (must persist BEFORE RollOut)", cluster.seenFailedWhen)
		}
		if cluster.kept.FailedImage != "ghcr.io/x/agent:v2" || cluster.kept.UpgradeFrom != "ghcr.io/x/agent:v1" || cluster.kept.UpgradePhase != worker.UpgradeRollingBack {
			t.Fatalf("during rollback: kept=%+v", cluster.kept)
		}

		// Deployment finishes rolling back to v1; Leader 2 takes over.
		cluster.failAfterRoll = false
		cluster.rollout = worker.Rollout{Image: "ghcr.io/x/agent:v1", Status: worker.RolloutComplete}
		leader2 := New(Options{Cluster: cluster, Log: slog.New(slog.DiscardHandler)})
		leader2.leading.Store(true)
		leader2.release = "v2"
		leader2.settings.Agent.AutoUpgrade = true

		if err := leader2.upgrade(t.Context()); err != nil {
			t.Fatalf("leader 2 cleanup failed: %v", err)
		}
		if cluster.kept.FailedImage != "ghcr.io/x/agent:v2" || cluster.kept.UpgradeFrom != "" || cluster.kept.UpgradePhase != worker.UpgradeIdle {
			t.Fatalf("after leader 2 cleanup: kept=%+v", cluster.kept)
		}
		// Subsequent upgrade tick must NOT re-attempt broken v2.
		if err := leader2.upgrade(t.Context()); err != nil {
			t.Fatalf("subsequent upgrade tick failed: %v", err)
		}
		if !slices.Equal(cluster.rolled, []string{"ghcr.io/x/agent:v1"}) {
			t.Fatalf("leader 2 retried failed image: rolled=%v", cluster.rolled)
		}
	})

	t.Run("transient RollOut error keeps UpgradeFrom and retries rollback without losing FailedImage", func(t *testing.T) {
		cluster := &orderCheckCluster{
			rolling: rolling{
				remembering: remembering{kept: worker.Memory{
					Installation: "i1", Worker: "w1", Epoch: 5, UpgradeFrom: "ghcr.io/x/agent:v1",
				}},
				rollout: worker.Rollout{Image: "ghcr.io/x/agent:v2", Status: worker.RolloutFailed},
			},
			rollOutErr: errors.New("apiserver timeout"),
		}
		a := New(Options{Cluster: cluster, Log: slog.New(slog.DiscardHandler)})
		a.leading.Store(true)
		a.release = "v2"
		a.settings.Agent.AutoUpgrade = true

		if err := a.upgrade(t.Context()); err == nil {
			t.Fatal("expected RollOut error")
		}
		if cluster.kept.FailedImage != "ghcr.io/x/agent:v2" || cluster.kept.UpgradeFrom != "ghcr.io/x/agent:v1" || cluster.kept.UpgradePhase != worker.UpgradeRollingBack {
			t.Fatalf("after failed RollOut: kept=%+v", cluster.kept)
		}
		cluster.rollOutErr = nil
		if err := a.upgrade(t.Context()); err != nil {
			t.Fatalf("retry rollback failed: %v", err)
		}
		if cluster.rollout.Image != "ghcr.io/x/agent:v1" || cluster.kept.FailedImage != "ghcr.io/x/agent:v2" || cluster.kept.UpgradePhase != worker.UpgradeRollingBack {
			t.Fatalf("after retry rollback: rollout=%+v kept=%+v", cluster.rollout, cluster.kept)
		}
		cluster.rollout.Status = worker.RolloutComplete
		if err := a.upgrade(t.Context()); err != nil {
			t.Fatalf("complete rollback failed: %v", err)
		}
		if cluster.kept.UpgradeFrom != "" || cluster.kept.UpgradePhase != worker.UpgradeIdle {
			t.Fatalf("after complete rollback: kept=%+v", cluster.kept)
		}
	})
}

type extSyncCluster struct {
	remembering
	mu      sync.Mutex
	watched [][]worker.ExternalVolume
}

func (c *extSyncCluster) Features() []worker.Feature {
	return []worker.Feature{worker.ExternalVolumes, worker.ExternalVolumeWatch}
}

func (c *extSyncCluster) WatchExternalVolumes(volumes []worker.ExternalVolume) {
	c.mu.Lock()
	c.watched = append(c.watched, slices.Clone(volumes))
	c.mu.Unlock()
}

func (c *extSyncCluster) latest() []worker.ExternalVolume {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.watched) == 0 {
		return nil
	}
	return c.watched[len(c.watched)-1]
}

func linkPair(t *testing.T, serve, client link.Handler) (*link.Conn, *link.Conn) {
	t.Helper()
	accepted := make(chan *link.Conn, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		c := link.New(context.Background(), ws, serve, nil, slog.New(slog.DiscardHandler))
		go func() { _ = c.Run() }()
		accepted <- c
	}))
	t.Cleanup(server.Close)
	ws, upgraded, err := websocket.Dial(t.Context(), "ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if upgraded.Body != nil {
		_ = upgraded.Body.Close()
	}
	dialed := link.New(context.Background(), ws, client, nil, slog.New(slog.DiscardHandler))
	go func() { _ = dialed.Run() }()
	far := <-accepted
	t.Cleanup(func() {
		dialed.Close(websocket.StatusNormalClosure, "")
		far.Close(websocket.StatusNormalClosure, "")
	})
	return far, dialed
}

func TestWorkerLinkRequiresSecureOriginAndRejectsRedirects(t *testing.T) {
	for _, raw := range []string{"ws://local", "HTTP://local", "file://local", "//local", "https://user@host", "https://host/?token=invalid"} {
		if _, err := ControlPlaneURL(raw, false); err == nil {
			t.Errorf("accepted %q", raw)
		}
	}
	if base, err := ControlPlaneURL("WSS://host/prefix/", false); err != nil || base != "wss://host/prefix" {
		t.Fatalf("normalized base = %q, %v", base, err)
	}
	var forwarded atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		forwarded.Add(1)
		w.WriteHeader(http.StatusForbidden)
	}))
	defer target.Close()
	secure := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	defer secure.Close()
	a := New(Options{Cluster: &extSyncCluster{}, URL: secure.URL, HTTP: secure.Client(), Token: "test", Log: slog.New(slog.DiscardHandler)})
	if err := a.session(t.Context()); err == nil || !strings.Contains(err.Error(), "307") {
		t.Fatalf("redirect = %v", err)
	}
	a.URL = target.URL
	if err := a.session(t.Context()); err == nil {
		t.Fatal("accepted plaintext")
	}
	if forwarded.Load() != 0 {
		t.Fatal("the plaintext host received a worker request")
	}
}

func TestSyncExternalVolumesPaginatedAndUnsupported(t *testing.T) {
	t.Run("paginated fetch, version change retry, and notice dedup", func(t *testing.T) {
		cluster := &extSyncCluster{}
		a := New(Options{Cluster: cluster, Log: slog.New(slog.DiscardHandler)})
		ready := make(chan struct{})
		close(ready)

		var mu sync.Mutex
		calls := 0
		version := "v1"
		flipOnSecondPage := true
		pages := map[string]map[string]*workerv1.ExternalVolumesPage{
			"v1": {
				"": {
					Volumes:    []*workerv1.ExternalVolume{{Id: "ext1", Claim: "pvc-a", Shared: true}},
					NextCursor: "ext1",
					Version:    "v1",
				},
			},
			"v2": {
				"": {
					Volumes:    []*workerv1.ExternalVolume{{Id: "ext1", Claim: "pvc-a", Shared: true}},
					NextCursor: "ext1",
					Version:    "v2",
				},
				"ext1": {
					Volumes:    []*workerv1.ExternalVolume{{Id: "ext2", Claim: "pvc-b", Shared: false}},
					NextCursor: "",
					Version:    "v2",
				},
			},
			"": {
				"": {Volumes: nil, NextCursor: "", Version: ""},
			},
		}

		_, clientConn := linkPair(t, func(_ context.Context, in *workerv1.Frame) (*workerv1.Frame, error) {
			req := in.GetListExternalVolumes()
			if req == nil {
				return nil, link.Unsupported(in)
			}
			mu.Lock()
			calls++
			// Simulate concurrent change between page 0 (v1) and page 1 -> forces retry on v2.
			if flipOnSecondPage && req.Cursor == "ext1" && version == "v1" {
				flipOnSecondPage = false
				version = "v2"
			}
			page := pages[version][req.Cursor]
			mu.Unlock()
			return &workerv1.Frame{Body: &workerv1.Frame_ExternalVolumesPage{ExternalVolumesPage: page}}, nil
		}, a.handle(ready))

		if err := a.syncExternalVolumes(t.Context(), clientConn); err != nil {
			t.Fatal(err)
		}
		want := []worker.ExternalVolume{
			{ID: "ext1", Claim: "pvc-a", Shared: true},
			{ID: "ext2", Claim: "pvc-b", Shared: false},
		}
		if got := cluster.latest(); !slices.Equal(got, want) {
			t.Fatalf("watched = %+v, want %+v", got, want)
		}

		// Notice with the same version ("v2") must not trigger any additional RPCs.
		mu.Lock()
		beforeCalls := calls
		mu.Unlock()
		if _, err := a.answer(t.Context(), ready, &workerv1.Frame{
			Body: &workerv1.Frame_ExternalVolumesNotice{ExternalVolumesNotice: &workerv1.ExternalVolumesNotice{Version: "v2"}},
		}); err != nil {
			t.Fatal(err)
		}
		if err := a.syncExternalVolumes(t.Context(), clientConn); err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		afterDedupCalls := calls
		mu.Unlock()
		if afterDedupCalls != beforeCalls {
			t.Fatalf("same-version notice triggered %d extra RPCs", afterDedupCalls-beforeCalls)
		}

		// Notice with empty version drops all watched external volumes.
		mu.Lock()
		version = ""
		mu.Unlock()
		if _, err := a.answer(t.Context(), ready, &workerv1.Frame{
			Body: &workerv1.Frame_ExternalVolumesNotice{ExternalVolumesNotice: &workerv1.ExternalVolumesNotice{Version: ""}},
		}); err != nil {
			t.Fatal(err)
		}
		if err := a.syncExternalVolumes(t.Context(), clientConn); err != nil {
			t.Fatal(err)
		}
		if got := cluster.latest(); len(got) != 0 {
			t.Fatalf("watched after clear = %+v, want empty", got)
		}
	})

	t.Run("notice during initial fetch supersedes its last page, even for an empty list", func(t *testing.T) {
		cluster := &extSyncCluster{}
		a := New(Options{Cluster: cluster, Log: slog.New(slog.DiscardHandler)})
		ready := make(chan struct{})
		close(ready)
		var calls atomic.Int32
		_, conn := linkPair(t, func(ctx context.Context, _ *workerv1.Frame) (*workerv1.Frame, error) {
			page := &workerv1.ExternalVolumesPage{}
			if calls.Add(1) == 1 {
				page.Version = "v1"
				page.Volumes = []*workerv1.ExternalVolume{{Id: "removed", Claim: "old-pvc"}}
				if _, err := a.answer(ctx, ready, &workerv1.Frame{Body: &workerv1.Frame_ExternalVolumesNotice{
					ExternalVolumesNotice: &workerv1.ExternalVolumesNotice{Version: ""},
				}}); err != nil {
					return nil, err
				}
			}
			return &workerv1.Frame{Body: &workerv1.Frame_ExternalVolumesPage{ExternalVolumesPage: page}}, nil
		}, a.handle(ready))
		for range 2 {
			if err := a.syncExternalVolumes(t.Context(), conn); err != nil {
				t.Fatal(err)
			}
		}
		if calls.Load() != 2 || len(cluster.watched) != 1 || len(cluster.latest()) != 0 {
			t.Fatalf("requests = %d, installed watches = %v", calls.Load(), cluster.watched)
		}
	})

	t.Run("older control plane returning UNSUPPORTED degrades gracefully", func(t *testing.T) {
		cluster := &extSyncCluster{}
		a := New(Options{Cluster: cluster, Log: slog.New(slog.DiscardHandler)})
		ready := make(chan struct{})
		close(ready)

		var calls int
		_, clientConn := linkPair(t, func(_ context.Context, in *workerv1.Frame) (*workerv1.Frame, error) {
			calls++
			return nil, link.Unsupported(in)
		}, a.handle(ready))

		if err := a.syncExternalVolumes(t.Context(), clientConn); err != nil {
			t.Fatalf("expected nil on UNSUPPORTED control plane, got %v", err)
		}
		if err := a.syncExternalVolumes(t.Context(), clientConn); err != nil {
			t.Fatalf("second call after UNSUPPORTED failed: %v", err)
		}
		if calls != 1 {
			t.Fatalf("calls = %d, want 1 (should memoize unsupported for the session)", calls)
		}
	})
}

type netcheckCluster struct {
	remembering
	mu      sync.Mutex
	results []*workerv1.NetworkPolicyCheck
	calls   chan string
	sidecar string
}

func (n *netcheckCluster) Configure(cfg worker.Config) {
	n.mu.Lock()
	n.sidecar = cfg.Sidecar.Image
	n.mu.Unlock()
}

func (n *netcheckCluster) Identify(string) {}

func (n *netcheckCluster) CheckNetwork(context.Context) *workerv1.NetworkPolicyCheck {
	n.mu.Lock()
	img := n.sidecar
	res := &workerv1.NetworkPolicyCheck{State: worker.NetworkEnforced, CheckedAt: time.Now().Unix()}
	if len(n.results) > 0 {
		res = n.results[0]
		n.results = n.results[1:]
	}
	n.mu.Unlock()
	n.calls <- img
	return res
}

// Network policy checks must run immediately once settings arrive and the agent
// leads (or leaves maintenance), and retry immediately when a failed check's
// sidecar image changes, instead of sleeping for the 5-minute retry interval.
func TestCheckNetworkRunsPromptlyOnLeadershipAndConfigChange(t *testing.T) {
	t.Run("configured before leadership wakes immediately on becoming leader and on sidecar change", func(t *testing.T) {
		cluster := &netcheckCluster{
			results: []*workerv1.NetworkPolicyCheck{
				{State: worker.NetworkUnknown, Message: "image pull failed"},
				{State: worker.NetworkEnforced},
			},
			calls: make(chan string, 4),
		}
		a := New(Options{Cluster: cluster, Log: slog.New(slog.DiscardHandler)})
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() {
			defer close(done)
			a.checkNetwork(ctx)
		}()
		t.Cleanup(func() {
			cancel()
			<-done
		})

		cfgBytes := func(img string) []byte {
			cfg := worker.DefaultConfig()
			cfg.Sidecar.Image = img
			raw, err := json.Marshal(cfg)
			if err != nil {
				t.Fatal(err)
			}
			return raw
		}

		// Settings arrive while the agent is not yet the leader.
		if err := a.apply(ctx, &workerv1.Configure{
			Installation: "i1", WorkerId: "w1", Epoch: 1, Config: cfgBytes("sidecar:broken"),
		}); err != nil {
			t.Fatal(err)
		}
		select {
		case got := <-cluster.calls:
			t.Fatalf("CheckNetwork ran before leadership with image %q", got)
		case <-time.After(30 * time.Millisecond):
		}

		// Becoming leader wakes checkNetwork immediately instead of waiting 5 minutes.
		a.leading.Store(true)
		a.signalNetworkCheck()
		select {
		case got := <-cluster.calls:
			if got != "sidecar:broken" {
				t.Fatalf("first CheckNetwork image = %q, want sidecar:broken", got)
			}
		case <-time.After(time.Second):
			t.Fatal("CheckNetwork did not run promptly after acquiring leadership")
		}
		select {
		case <-a.checked:
		case <-time.After(time.Second):
			t.Fatal("a.checked was not signalled after first check")
		}

		// Updating sidecar.image after an Unknown check triggers an immediate retry.
		if err := a.apply(ctx, &workerv1.Configure{
			Installation: "i1", WorkerId: "w1", Epoch: 1, Config: cfgBytes("sidecar:v0.1.0"),
		}); err != nil {
			t.Fatal(err)
		}
		select {
		case got := <-cluster.calls:
			if got != "sidecar:v0.1.0" {
				t.Fatalf("retry CheckNetwork image = %q, want sidecar:v0.1.0", got)
			}
		case <-time.After(time.Second):
			t.Fatal("CheckNetwork did not retry promptly after sidecar image changed")
		}
		select {
		case <-a.checked:
		case <-time.After(time.Second):
			t.Fatal("a.checked was not signalled after retry")
		}
		if got := a.network.Load(); got == nil || got.State != worker.NetworkEnforced {
			t.Fatalf("network check = %+v, want enforced", got)
		}
	})

	t.Run("leaving maintenance wakes checkNetwork immediately", func(t *testing.T) {
		cluster := &netcheckCluster{calls: make(chan string, 2)}
		a := New(Options{Cluster: cluster, Log: slog.New(slog.DiscardHandler)})
		a.leading.Store(true)
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() {
			defer close(done)
			a.checkNetwork(ctx)
		}()
		t.Cleanup(func() {
			cancel()
			<-done
		})

		cfg := worker.DefaultConfig()
		cfg.Sidecar.Image = "sidecar:v0.1.0"
		raw, err := json.Marshal(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if err := a.apply(ctx, &workerv1.Configure{
			Installation: "i1", WorkerId: "w1", Epoch: 1, Maintenance: true, Config: raw,
		}); err != nil {
			t.Fatal(err)
		}
		select {
		case got := <-cluster.calls:
			t.Fatalf("CheckNetwork ran during maintenance with image %q", got)
		case <-time.After(30 * time.Millisecond):
		}

		if err := a.resume(ctx, 2, ""); err != nil {
			t.Fatal(err)
		}
		select {
		case <-cluster.calls:
		case <-time.After(time.Second):
			t.Fatal("CheckNetwork did not run promptly after leaving maintenance")
		}
	})
}
