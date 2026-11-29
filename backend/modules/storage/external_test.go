package storage

import (
	"net/http"
	"testing"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/objectstore"
	"github.com/idekube-project/idekube-platform/backend/modules/storage/store"
)

func testPrincipal(perms ...string) *authz.Principal {
	return authz.NewPrincipal(uuid.New(), "tester", []string{"custom"}, map[string][]string{"custom": perms})
}

func TestExternalVolumeCreateValidationAndAuth(t *testing.T) {
	v := newTestVolumes(t, objectstore.Settings{}, ArchiveSettings{})
	ctx := t.Context()
	teamID := uuid.New()
	workerID := api.Nullable[uuid.UUID]{Value: uuid.New(), Valid: true}

	regular := testPrincipal()
	manager := testPrincipal(Manage)

	// Non-manager cannot adopt external claims.
	_, err := v.create(ctx, nil, regular, teamID, VolumeCreate{
		Name: "assets", WorkerID: workerID, ExternalClaim: "pvc-assets",
	})
	assertAPIError(t, err, http.StatusForbidden, "forbidden")

	// Reserved "vol-" prefix and malformed PVC names are rejected.
	for _, bad := range []string{"vol-abc1234567", "BadUpper", "a..b", "-start", "end-"} {
		_, err := v.create(ctx, nil, manager, teamID, VolumeCreate{
			Name: "assets", WorkerID: workerID, ExternalClaim: bad,
		})
		assertAPIError(t, err, http.StatusUnprocessableEntity, "invalid")
	}

	// Missing worker_id is rejected when adopting an external PVC.
	_, err = v.create(ctx, nil, manager, teamID, VolumeCreate{
		Name: "assets", ExternalClaim: "pvc-assets",
	})
	assertAPIError(t, err, http.StatusUnprocessableEntity, "invalid")

	// Non-external volume rejects shared override and missing size_mb.
	_, err = v.create(ctx, nil, manager, teamID, VolumeCreate{
		Name: "normal", SizeMB: new(int64(1024)), Shared: new(true),
	})
	assertAPIError(t, err, http.StatusUnprocessableEntity, "invalid")
	_, err = v.create(ctx, nil, manager, teamID, VolumeCreate{
		Name: "normal",
	})
	assertAPIError(t, err, http.StatusUnprocessableEntity, "invalid")
}

func TestExternalVolumeInsertGuards(t *testing.T) {
	v := newTestVolumes(t, objectstore.Settings{}, ArchiveSettings{})
	ctx := t.Context()
	workerID := uuid.New()

	_, err := v.Insert(ctx, nil, NewVolume{
		Team: uuid.New(), Name: "bad", Worker: workerID, CloneOf: "src1", ExternalClaim: "pvc-assets",
	})
	assertAPIError(t, err, http.StatusUnprocessableEntity, "invalid")

	_, err = v.Insert(ctx, nil, NewVolume{
		Team: uuid.New(), Name: "bad", ExternalClaim: "pvc-assets",
	})
	assertAPIError(t, err, http.StatusUnprocessableEntity, "invalid")

	_, err = v.Insert(ctx, nil, NewVolume{
		Team: uuid.New(), Name: "bad", Worker: workerID, ExternalClaim: "vol-reserved",
	})
	assertAPIError(t, err, http.StatusUnprocessableEntity, "invalid")
}

func TestExternalVolumeIncompatibleOpsReturnConflict(t *testing.T) {
	v := newTestVolumes(t, objectstore.Settings{}, ArchiveSettings{})
	ctx := t.Context()
	actor := testPrincipal(Manage)
	ext := store.Volume{
		ID:            "ext0000001",
		Name:          "assets",
		SizeMB:        0,
		Phase:         "ready",
		ExternalClaim: "pvc-assets",
	}

	// Resizing an external volume fails with 409 volume_external.
	_, err := v.update(ctx, nil, actor, ext, VolumeUpdate{SizeMB: new(int64(2048))})
	assertAPIError(t, err, http.StatusConflict, "volume_external")

	// Archiving an external volume fails with 409 volume_external even without object storage.
	_, err = v.archive(ctx, nil, ext)
	assertAPIError(t, err, http.StatusConflict, "volume_external")

	// Recreating an external volume fails with 409 volume_external.
	extLost := ext
	extLost.Phase = "lost"
	_, err = v.recreate(ctx, nil, actor, extLost)
	assertAPIError(t, err, http.StatusConflict, "volume_external")
}
