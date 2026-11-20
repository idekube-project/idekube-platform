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
