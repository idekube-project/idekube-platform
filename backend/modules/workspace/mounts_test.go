package workspace

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/idekube-project/idekube-platform/backend/modules/storage"
)

func TestWorkspaceUpdateMountsFieldSemantics(t *testing.T) {
	t.Parallel()

	var omitted WorkspaceUpdate
	if err := json.Unmarshal([]byte(`{"name":"dev"}`), &omitted); err != nil {
		t.Fatal(err)
	}
	if omitted.Mounts != nil {
		t.Fatalf("omitted mounts = %v, want nil", omitted.Mounts)
	}
	if slices.Contains(omitted.fields(), "mounts") {
		t.Fatalf("fields() included mounts when omitted: %v", omitted.fields())
	}

	var explicitNull WorkspaceUpdate
	if err := json.Unmarshal([]byte(`{"name":"dev","mounts":null}`), &explicitNull); err != nil {
		t.Fatal(err)
	}
	if explicitNull.Mounts != nil {
		t.Fatalf("null mounts = %v, want nil", explicitNull.Mounts)
	}

	var cleared WorkspaceUpdate
	if err := json.Unmarshal([]byte(`{"mounts":[]}`), &cleared); err != nil {
		t.Fatal(err)
	}
	if cleared.Mounts == nil || len(*cleared.Mounts) != 0 {
		t.Fatalf("empty mounts = %v, want non-nil empty slice", cleared.Mounts)
	}
	if !slices.Equal(cleared.fields(), []string{"mounts"}) {
		t.Fatalf("fields() = %v, want [mounts]", cleared.fields())
	}

	var withMounts WorkspaceUpdate
	if err := json.Unmarshal([]byte(`{"name":"dev","mounts":[{"volume_id":"vol1","mount_path":"/data","sub_path":"sub/a","read_only":true}]}`), &withMounts); err != nil {
		t.Fatal(err)
	}
	want := []storage.Mount{{VolumeID: "vol1", MountPath: "/data", SubPath: "sub/a", ReadOnly: true}}
	if withMounts.Mounts == nil || !slices.Equal(*withMounts.Mounts, want) {
		t.Fatalf("mounts = %+v, want %+v", withMounts.Mounts, want)
	}
	if !slices.Equal(withMounts.fields(), []string{"mounts", "name"}) {
		t.Fatalf("fields() = %v, want [mounts name]", withMounts.fields())
	}
}
