package agent

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/worker"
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
	p.removed = append(p.removed, o.Kind+"/"+o.Id)
	return worker.Seen(workerv1.Phase_PHASE_PENDING, ""), nil
}

// What a workspace without a row left behind is removed only once it was an
// orphan for a while, over two snapshots at least; a volume's claim never.
func TestAnOrphanIsRemovedOnlyAfterItsGrace(t *testing.T) {
	cluster := &pruned{}
	a := New(Options{Cluster: cluster, Log: slog.Default()})
	a.leading.Store(true)
	orphans := []*workerv1.Object{worker.Ref(worker.Workspace, "w"), worker.Ref(worker.Volume, "v")}
	if err := a.prune(t.Context(), orphans); err != nil || len(cluster.removed) != 0 {
		t.Fatalf("removed %v at once, %v", cluster.removed, err)
	}
	if a.OrphanClaims() != 1 {
		t.Errorf("counted %d orphan claims", a.OrphanClaims())
	}
	a.strays[ref{worker.Workspace, "w"}] = time.Now().Add(-orphanGrace)
	a.strays[ref{worker.Volume, "v"}] = time.Now().Add(-orphanGrace)
	if err := a.prune(t.Context(), orphans); err != nil || !slices.Equal(cluster.removed, []string{"workspace/w"}) {
		t.Fatalf("removed %v, %v", cluster.removed, err)
	}
	// A row that turned up meanwhile ends the wait.
	if err := a.prune(t.Context(), nil); err != nil || len(a.strays) != 0 {
		t.Fatalf("still waiting on %v", a.strays)
	}
}

type remembering struct {
	Cluster
	kept worker.Memory
}

func (r *remembering) Routines() []worker.Routine { return nil }

func (r *remembering) Strangers(context.Context) (map[string]uint32, error) { return nil, nil }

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
	if err := a.resume(t.Context(), 8); err != nil || a.Held() != "" || cluster.kept.Epoch != 8 {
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

type rolling struct {
	remembering
	rollout worker.Rollout
	rolled  []string
}

func (r *rolling) Rollout(context.Context) (worker.Rollout, error) { return r.rollout, nil }
func (r *rolling) RollOut(_ context.Context, image string) error {
	r.rolled = append(r.rolled, image)
	r.rollout = worker.Rollout{Image: image}
	return nil
}

// The leading agent rolls the agents out to the control plane's release
// when the settings say so, keeps what it does first, and rolls back a
// rollout that gave up, never trying its image again.
func TestAgentsFollowTheControlPlanesRelease(t *testing.T) {
	cluster := &rolling{rollout: worker.Rollout{Image: "ghcr.io/x/agent:v1", Done: true}}
	a := New(Options{Cluster: cluster, Log: slog.Default()})
	a.leading.Store(true)
	a.release = "v2"
	if err := a.upgrade(t.Context()); err != nil || len(cluster.rolled) != 0 {
		t.Fatalf("rolled %v without being asked, %v", cluster.rolled, err)
	}
	a.settings.Agent.AutoUpgrade = true
	if err := a.upgrade(t.Context()); err != nil || !slices.Equal(cluster.rolled, []string{"ghcr.io/x/agent:v2"}) ||
		cluster.kept.UpgradeFrom != "ghcr.io/x/agent:v1" {
		t.Fatalf("rolled %v, kept %+v, %v", cluster.rolled, cluster.kept, err)
	}
	// The new agents never become available: back to the release before.
	cluster.rollout.Failed = true
	if err := a.upgrade(t.Context()); err != nil || cluster.rollout.Image != "ghcr.io/x/agent:v1" ||
		cluster.kept.FailedImage != "ghcr.io/x/agent:v2" || cluster.kept.UpgradeFrom != "" {
		t.Fatalf("rolled %v, kept %+v, %v", cluster.rolled, cluster.kept, err)
	}
	cluster.rollout.Done = true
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
