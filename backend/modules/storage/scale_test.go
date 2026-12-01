package storage

import (
	"testing"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/modules/storage/store"
)

func TestVersionOnAndStorageBreakdown(t *testing.T) {
	pool, _ := setupStorageLockDB(t)
	ctx := t.Context()

	userID, teamID, workerID := uuid.New(), uuid.New(), uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO users (id, username) VALUES ($1, 'alice')`, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO teams (id, name) VALUES ($1, 'lab')`, teamID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO workers (id, name, seen_at) VALUES ($1, 'w1', now())`, workerID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO workspaces (id, team_id, created_by, name, worker_id)
		VALUES ('ws-1', $1, $2, 'dev', $3)
	`, teamID, userID, workerID); err != nil {
		t.Fatal(err)
	}

	q := store.New(pool)
	if v, err := q.VersionOn(ctx, store.VersionOnParams{WorkerID: workerID}); err != nil || v != "" {
		t.Fatalf("empty VersionOn = (%q, %v), want (\"\", nil)", v, err)
	}
	if v, err := q.ExternalVolumesVersionOn(ctx, workerID); err != nil || v != "" {
		t.Fatalf("empty ExternalVolumesVersionOn = (%q, %v), want (\"\", nil)", v, err)
	}

	// Insert mounted (1024 MiB), unmounted (2048 MiB), archived (4096 MiB nominal / 512 MiB archived), and external (8192 MiB) volumes.
	if _, err := pool.Exec(ctx, `
		INSERT INTO volumes (id, team_id, created_by, name, size_mb, class, worker_id, phase)
		VALUES
			('v-mounted', $1, $2, 'mounted', 1024, 'fast', $3, 'ready'),
			('v-unmount', $1, $2, 'unmounted', 2048, 'fast', $3, 'ready')
	`, teamID, userID, workerID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO volumes (id, team_id, created_by, name, size_mb, archived_mb, archive, transfer_id, class, worker_id, phase)
		VALUES ('v-arch', $1, $2, 'archived', 4096, 512, 'archived', $4, 'fast', $3, 'archived')
	`, teamID, userID, workerID, uuid.New()); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO volumes (id, team_id, created_by, name, size_mb, class, worker_id, phase, external_claim)
		VALUES ('v-ext', $1, $2, 'external', 8192, 'fast', $3, 'ready', 'pvc-shared')
	`, teamID, userID, workerID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO volume_mounts (workspace_id, volume_id, mount_path, shared)
		VALUES ('ws-1', 'v-mounted', '/home', false)
	`); err != nil {
		t.Fatal(err)
	}

	// StorageBreakdown distinguishes mounted vs unmounted vs archived and excludes external volumes.
	bd, err := StorageBreakdown(ctx, pool, teamID)
	if err != nil {
		t.Fatalf("StorageBreakdown: %v", err)
	}
	if bd.NominalMB != 3072 || bd.MountedMB != 1024 || bd.UnmountedMB != 2048 || bd.ArchivedMB != 512 {
		t.Fatalf("StorageBreakdown = %+v, want nominal=3072 mounted=1024 unmounted=2048 archived=512", bd)
	}

	wb, err := WorkerStorageBreakdown(ctx, pool)
	if err != nil {
		t.Fatalf("WorkerStorageBreakdown: %v", err)
	}
	if len(wb) != 1 {
		t.Fatalf("WorkerStorageBreakdown len = %d, want 1", len(wb))
	}
	if wb[0].WorkerID != workerID || wb[0].Class != "fast" || wb[0].TotalVolumes != 2 ||
		wb[0].MountedVolumes != 1 || wb[0].UnmountedVolumes != 1 ||
		wb[0].NominalMB != 3072 || wb[0].MountedMB != 1024 || wb[0].UnmountedMB != 2048 {
		t.Fatalf("WorkerStorageBreakdown[0] = %+v, unexpected counts/sizes", wb[0])
	}

	// VersionOn & ExternalVolumesVersionOn are deterministic and sensitive to mutations.
	v1, err := q.VersionOn(ctx, store.VersionOnParams{WorkerID: workerID, IncludeExternal: false})
	if err != nil || v1 == "" {
		t.Fatalf("VersionOn(exclude external) = (%q, %v)", v1, err)
	}
	vExt, err := q.VersionOn(ctx, store.VersionOnParams{WorkerID: workerID, IncludeExternal: true})
	if err != nil || vExt == "" || vExt == v1 {
		t.Fatalf("VersionOn(include external) = %q should differ from %q (err=%v)", vExt, v1, err)
	}
	ev1, err := q.ExternalVolumesVersionOn(ctx, workerID)
	if err != nil || ev1 == "" {
		t.Fatalf("ExternalVolumesVersionOn = (%q, %v)", ev1, err)
	}
	if _, err := pool.Exec(ctx, `UPDATE volumes SET generation = generation + 1 WHERE id = 'v-mounted'`); err != nil {
		t.Fatal(err)
	}
	v2, err := q.VersionOn(ctx, store.VersionOnParams{WorkerID: workerID, IncludeExternal: false})
	if err != nil || v2 == v1 {
		t.Fatalf("VersionOn did not change after generation bump: %q vs %q", v1, v2)
	}
}
