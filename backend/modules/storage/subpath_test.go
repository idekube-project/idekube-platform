package storage

import (
	"net/http"
	"strings"
	"testing"

	"github.com/idekube-project/idekube-platform/backend/core/objectstore"
)

func TestRemountSubPathValidationAndConstraints(t *testing.T) {
	v := newTestVolumes(t, objectstore.Settings{}, ArchiveSettings{})

	badSubPaths := []string{
		"/",
		"/etc",
		"a/",
		".",
		"..",
		"../sibling",
		"a/../b",
		"a/./b",
		"a//b",
		`a\b`,
		"a,ro",
		"a b",
		" a",
		"a\tb",
		"a\nb",
		"a\x00b",
		strings.Repeat("a", 513),
	}
	for _, bad := range badSubPaths {
		_, _, err := v.Remount(t.Context(), nil, Mounter{Workspace: "ws-1"}, []Mount{
			{VolumeID: "vol-1", MountPath: "/data", SubPath: bad},
		})
		assertAPIError(t, err, http.StatusUnprocessableEntity, "invalid")
	}

	// Duplicate mount_path returns 409 mount_path_taken even with distinct sub_paths.
	_, _, err := v.Remount(t.Context(), nil, Mounter{Workspace: "ws-1"}, []Mount{
		{VolumeID: "vol-1", MountPath: "/data", SubPath: "a"},
		{VolumeID: "vol-1", MountPath: "/data", SubPath: "b"},
	})
	assertAPIError(t, err, http.StatusConflict, "mount_path_taken")

	// Module constraints map pk_volume_mounts (which replaced uq_volume_mounts_workspace_id_mount_path)
	// to 409 mount_path_taken.
	constraints := v.Module().Constraints
	apiErr, ok := constraints["pk_volume_mounts"]
	if !ok || apiErr.Status != http.StatusConflict || apiErr.Code != "mount_path_taken" {
		t.Fatalf("constraint pk_volume_mounts = %v, want 409 mount_path_taken", apiErr)
	}
	if _, stale := constraints["uq_volume_mounts_workspace_id_mount_path"]; stale {
		t.Fatal("stale constraint uq_volume_mounts_workspace_id_mount_path should not be declared")
	}
}
