package link

import (
	"context"
	"errors"
	"testing"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
)

func TestAnAgentIsSentOnlyWhatItsProtocolKnows(t *testing.T) {
	newer := []*workerv1.Apply{
		{Spec: &workerv1.Apply_Workspace{Workspace: &workerv1.WorkspaceSpec{Gang: &workerv1.Gang{Name: "c", Size: 2}}}},
		{Spec: &workerv1.Apply_Workspace{Workspace: &workerv1.WorkspaceSpec{
			Mounts: []*workerv1.Mount{{VolumeId: "a"}, {VolumeId: "b", ReadOnly: true}},
		}}},
		{Spec: &workerv1.Apply_Volume{Volume: &workerv1.VolumeSpec{Shared: true}}},
	}
	for _, apply := range newer {
		// No link: a refused command never reaches one.
		_, err := Driver{Protocol: 3}.Apply(context.Background(), apply)
		var remote RemoteError
		if !errors.As(err, &remote) || !remote.Permanent() {
			t.Fatalf("%v: got %v, want a permanent refusal", apply, err)
		}
		if code, _ := remote.Public(); code != "worker_outdated" {
			t.Fatalf("code %q", code)
		}
	}
	plain := &workerv1.Apply{Spec: &workerv1.Apply_Workspace{Workspace: &workerv1.WorkspaceSpec{Mounts: []*workerv1.Mount{{VolumeId: "a"}}}}}
	if needs(plain) != Oldest {
		t.Fatal("what every agent knows needs no newer protocol")
	}
}
