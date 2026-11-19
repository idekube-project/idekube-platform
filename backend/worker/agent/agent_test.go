package agent

import (
	"testing"

	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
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
