package agent

import (
	"context"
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
