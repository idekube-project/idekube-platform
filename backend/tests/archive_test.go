package tests

import (
	"bytes"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/worker"
)

func TestWorkspaces_StartSerializesWithArchiveAndRelease(t *testing.T) {
	e := setup(t)
	e.bucket()
	cfg := worker.DefaultConfig()
	cfg.VolumeClasses = append(cfg.VolumeClasses, worker.VolumeClass{Name: "nfs", StorageClass: "nfs", Shared: true})
	e.configure("worker", cfg)
	alice, bob := e.alice(), e.user("bob")
	team := e.team(alice, "lab", map[string]string{"bob": "member"})
	id := e.POST("/v1/volumes", alice, map[string]any{
		"name": "shared", "size_mb": 256, "worker_id": e.local.String(), "class": "nfs",
	}).get("id").(string)
	expect(t, e.PUT("/v1/volumes/"+id+"/shares/"+team, alice, map[string]any{"access": "rw"}).status, http.StatusOK)
	ws := e.workspace(bob, e.template(), map[string]any{
		"team_id": team, "start": false, "volumes": []any{map[string]any{"volume_id": id, "mount_path": "/data"}},
	})["id"].(string)
	e.reconcile()

	tx, err := e.app.Deps.Pool.Begin(e.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(e.ctx) }()
	if _, err := tx.Exec(e.ctx, `UPDATE volumes SET phase='archiving', archive='out', transfer_id=$2 WHERE id=$1`, id, uuid.New()); err != nil {
		t.Fatal(err)
	}
	start := func() response { return e.POST("/v1/workspaces/"+ws+"/start", bob, nil) }
	status := make(chan response, 1)
	go func() { status <- start() }()
	e.eventually("workspace start is waiting for the shared volume", func() bool {
		var waiting bool
		e.scan(&waiting, "SELECT EXISTS(SELECT 1 FROM pg_stat_activity WHERE $1 = ANY(pg_blocking_pids(pid)))", tx.Conn().PgConn().PID())
		return waiting
	})
	if err := tx.Commit(e.ctx); err != nil {
		t.Fatal(err)
	}
	expect(t, (<-status).get("code"), any("volume_archived"))
	expect(t, e.POST("/v1/volumes/"+id+"/archive/cancel", alice, nil).status, http.StatusOK)
	e.reconcile()
	expect(t, start().status, http.StatusOK)
	e.reconcile()
	expect(t, e.PUT("/v1/workspaces/"+ws+"/mounts", bob, map[string]any{"mounts": []any{}}).status, http.StatusOK)
	expect(t, e.POST("/v1/volumes/"+id+"/archive", alice, nil).get("code"), any("volume_in_use"))
	e.reconcile()
	expect(t, e.POST("/v1/volumes/"+id+"/archive", alice, nil).status, http.StatusOK)
}

func TestWorkspaces_ExclusiveSourceWaitsForClone(t *testing.T) {
	e := setup(t)
	alice := e.alice()
	ws := e.workspace(alice, e.template(), map[string]any{"start": false})["id"].(string)
	e.reconcile()
	id := e.homeOf(alice, ws)
	clone := e.POST("/v1/volumes/"+id+"/clone", alice, map[string]any{"name": "snapshot"})
	expect(t, clone.status, http.StatusCreated, clone.body)
	expect(t, e.POST("/v1/workspaces/"+ws+"/start", alice, nil).get("code"), any("volume_clone_busy"))
	e.reconcile()
	expect(t, e.POST("/v1/workspaces/"+ws+"/start", alice, nil).status, http.StatusOK)
}

func TestWorkspaces_ArchiveQuotaIncludesConcurrentUploads(t *testing.T) {
	e := setup(t)
	root, alice := e.admin(), e.alice()
	e.bucket()
	team := e.personal(alice)
	set := func(limit int) {
		t.Helper()
		resp := e.PATCH("/v1/teams/"+team, root, map[string]any{"quota": map[string]any{"archive_mb": limit}})
		expect(t, resp.status, http.StatusOK, resp.body)
		expect(t, num(e.GET("/v1/teams/"+team, alice).get("usage", "quota", "archive_mb")), int64(limit))
	}
	var ids []string
	for _, name := range []string{"one", "two"} {
		id := e.POST("/v1/volumes", alice, map[string]any{
			"name": name, "size_mb": 128, "worker_id": e.local.String(),
		}).get("id").(string)
		ids = append(ids, id)
	}
	e.reconcile()
	archive := func(id string) response { return e.POST("/v1/volumes/"+id+"/archive", alice, nil) }
	set(0)
	expect(t, archive(ids[0]).get("code"), any("quota_exceeded.archive_mb"))
	set(128)
	attempts := make(chan response, len(ids))
	for _, id := range ids {
		go func() { attempts <- archive(id) }()
	}
	var accepted, denied int
	for range ids {
		r := <-attempts
		switch r.status {
		case http.StatusOK:
			accepted++
		case http.StatusUnprocessableEntity:
			expect(t, r.get("code"), any("quota_exceeded.archive_mb"))
			denied++
		default:
			t.Fatalf("archive request failed: %d %v", r.status, r.body)
		}
	}
	expect(t, accepted, 1)
	expect(t, denied, 1)
	expect(t, num(e.GET("/v1/teams/"+team, alice).get("usage", "used", "archive_mb")), 128)
}

func (e *env) putArchiveFiles(id string, objects map[string]string) {
	e.t.Helper()
	var transfer uuid.UUID
	e.scan(&transfer, "SELECT transfer_id FROM volumes WHERE id = $1", id)
	for name, data := range objects {
		if err := e.app.Deps.Objects.Put(e.ctx, "archives/"+id+"/"+transfer.String()+"/"+name, strings.NewReader(data)); err != nil {
			e.t.Fatal(err)
		}
	}
}

func (e *env) putArchive(id string) {
	e.putArchiveFiles(id, map[string]string{"manifest": `{"parts":1,"bytes":4}`, "part-00000": "data"})
}

func TestWorkspaces_ArchiveVerificationRetainsTheOnlyCopy(t *testing.T) {
	e := setup(t)
	e.bucket()
	alice := e.alice()
	for _, tc := range []struct {
		name    string
		objects map[string]string
	}{
		{"missing", map[string]string{"part-00000": "a"}},
		{"empty", map[string]string{"manifest": `{"parts":0,"bytes":0}`}},
		{"missing-part", map[string]string{"manifest": `{"parts":2,"bytes":2}`, "part-00000": "aa"}},
		{"gap", map[string]string{"manifest": `{"parts":1,"bytes":1}`, "part-00001": "a"}},
		{"size", map[string]string{"manifest": `{"parts":1,"bytes":2}`, "part-00000": "a"}},
		{"trailing", map[string]string{"manifest": `{"parts":1,"bytes":1}{}`, "part-00000": "a"}},
		{"oversize", map[string]string{"manifest": strings.Repeat(" ", 1<<16+1), "part-00000": "a"}},
	} {
		id := e.POST("/v1/volumes", alice, map[string]any{
			"name": tc.name, "size_mb": 128, "worker_id": e.local.String(),
		}).get("id").(string)
		e.reconcile()
		path := "/v1/volumes/" + id
		expect(t, e.POST(path+"/archive", alice, nil).status, http.StatusOK)
		e.putArchiveFiles(id, tc.objects)
		e.reconcile()
		result := e.GET(path, alice)
		expect(t, result.get("phase"), any("failed"), tc.name)
		expect(t, result.get("archive"), any("out"))
		expect(t, len(e.driver.volumeDeletes()), 0)
		expect(t, e.POST(path+"/archive/cancel", alice, nil).status, http.StatusOK)
		e.reconcile()
		expect(t, e.GET(path, alice).get("phase"), any("ready"))
	}
}

func TestWorkspaces_VolumeArchivedAndRestored(t *testing.T) {
	e := setup(t)
	alice := e.alice()
	personal := e.personal(alice)
	created := e.POST("/v1/volumes", alice, map[string]any{"name": "datasets", "size_mb": 2048})
	expect(t, created.status, http.StatusCreated, created.body)
	id := created.get("id").(string)
	e.reconcile()
	expect(t, e.POST("/v1/volumes/"+id+"/archive", alice, nil).get("code"), any("object_storage_unset"))
	e.bucket()

	// Mounted by a workspace that runs, it stays.
	ws := e.workspace(alice, e.template(), map[string]any{"volumes": []any{map[string]any{"volume_id": id, "mount_path": "/data"}}})["id"].(string)
	e.reconcile()
	expect(t, e.POST("/v1/volumes/"+id+"/archive", alice, nil).get("code"), any("volume_in_use"))
	e.POST("/v1/workspaces/"+ws+"/stop", alice, nil)
	e.reconcile()

	asked := e.POST("/v1/volumes/"+id+"/archive", alice, nil)
	expect(t, asked.status, http.StatusOK, asked.body)
	expect(t, asked.get("phase"), any("archiving"))
	// The agent's job is under way, and puts a part where it is told.
	e.driver.volumeSeen = &workerv1.Observation{Phase: workerv1.Phase_PHASE_PENDING, Message: "archiving"}
	e.reconcile()
	expect(t, e.GET("/v1/volumes/"+id, alice).get("phase"), any("archiving"))
	var transfer uuid.UUID
	e.scan(&transfer, "SELECT transfer_id FROM volumes WHERE id = $1", id)
	_, err := e.fleet.Ask(e.ctx, e.local, &workerv1.TransferTarget{Volume: id, Transfer: transfer.String(), Object: "../other"})
	expect(t, err != nil, true)
	reply, err := e.fleet.Ask(e.ctx, e.local, &workerv1.TransferTarget{Volume: id, Transfer: transfer.String(), Object: "part-00000"})
	if err != nil {
		t.Fatal(err)
	}
	put, _ := http.NewRequestWithContext(e.ctx, http.MethodPut, reply.(*workerv1.BlobURL).Url, bytes.NewReader(bytes.Repeat([]byte("x"), 3<<20)))
	response, err := http.DefaultClient.Do(put)
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	expect(t, response.StatusCode, http.StatusOK)

	e.putArchiveFiles(id, map[string]string{"manifest": `{"parts":1,"bytes":3145728}`})

	// Done, its claim goes and it holds what its archive does.
	e.driver.volumeSeen = nil
	e.exec("UPDATE volumes SET reconcile_at = now() WHERE id = $1", id)
	e.reconcile()
	archived := e.GET("/v1/volumes/"+id, alice)
	expect(t, archived.get("phase"), any("archived"), archived.body)
	expect(t, num(archived.get("archived_mb")), 3)
	used := e.GET("/v1/teams/"+personal, alice).get("usage", "used")
	expect(t, num(used.(map[string]any)["archive_mb"]), 3)
	e.work()
	expect(t, e.GET("/v1/notifications", alice).get("items", 0, "kind"), any("storage.volume_archived"))
	_, err = e.fleet.Ask(e.ctx, e.local, &workerv1.TransferTarget{Volume: id, Transfer: transfer.String(), Object: "part-00000"})
	expect(t, err != nil, true)
	// A workspace that mounts it does not start until it is restored.
	start := e.POST("/v1/workspaces/"+ws+"/start", alice, nil)
	expect(t, start.get("code"), any("volume_archived"), start.body)

	restoring := e.POST("/v1/volumes/"+id+"/restore", alice, nil)
	expect(t, restoring.get("phase"), any("restoring"), restoring.body)
	e.driver.volumeSeen = &workerv1.Observation{Phase: workerv1.Phase_PHASE_PENDING}
	e.reconcile()
	reading, err := e.fleet.Ask(e.ctx, e.local, &workerv1.TransferTarget{Volume: id, Transfer: transfer.String(), Object: "part-00000"})
	if err != nil {
		t.Fatal(err)
	}
	expect(t, strings.Contains(reading.(*workerv1.BlobURL).Url, "X-Amz-Signature"), true)
	e.driver.volumeSeen = nil
	e.exec("UPDATE volumes SET reconcile_at = now() WHERE id = $1", id)
	e.reconcile()
	restored := e.GET("/v1/volumes/"+id, alice)
	expect(t, restored.get("phase"), any("ready"), restored.body)
	expect(t, restored.get("archived_mb"), nil)
	e.work()
	size, err := e.app.Deps.Objects.Size(e.ctx, "archives/"+id+"/")
	if err != nil {
		t.Fatal(err)
	}
	expect(t, size, int64(0))
	expect(t, e.POST("/v1/workspaces/"+ws+"/start", alice, nil).status, http.StatusOK)
}

func TestWorkspaces_FailedRestoreCanReturnToArchive(t *testing.T) {
	e := setup(t)
	alice := e.alice()
	e.bucket()
	id := e.POST("/v1/volumes", alice, map[string]any{
		"name": "retry", "size_mb": 128, "worker_id": e.local.String(),
	}).get("id").(string)
	e.reconcile()
	path := "/v1/volumes/" + id
	expect(t, e.POST(path+"/archive", alice, nil).status, http.StatusOK)
	e.putArchive(id)
	e.reconcile()
	var original, current uuid.UUID
	e.scan(&original, "SELECT transfer_id FROM volumes WHERE id = $1", id)
	expect(t, e.POST(path+"/restore", alice, nil).status, http.StatusOK)
	expect(t, e.POST(path+"/archive/cancel", alice, nil).status, http.StatusConflict)
	e.driver.volumeSeen = &workerv1.Observation{Phase: workerv1.Phase_PHASE_FAILED}
	e.reconcile()
	expect(t, e.GET(path, alice).get("phase"), any("failed"))
	back := e.POST(path+"/archive/cancel", alice, nil)
	expect(t, back.status, http.StatusOK, back.body)
	expect(t, back.get("phase"), any("archiving"))
	expect(t, e.POST(path+"/restore", alice, nil).status, http.StatusConflict)
	e.driver.volumeSeen = nil
	e.reconcile()
	e.work()
	e.scan(&current, "SELECT transfer_id FROM volumes WHERE id = $1", id)
	expect(t, current, original)
	expect(t, e.GET(path, alice).get("phase"), any("archived"))
	if size, err := e.app.Deps.Objects.Size(e.ctx, "archives/"+id+"/"); err != nil || size == 0 {
		t.Fatalf("rollback lost the archive: size=%d, error=%v", size, err)
	}
	expect(t, e.POST(path+"/restore", alice, nil).status, http.StatusOK)
	e.reconcile()
	expect(t, e.GET(path, alice).get("phase"), any("ready"))
}

func TestWorkspaces_WorkerRemovalPreservesArchives(t *testing.T) {
	e := setup(t)
	root, alice := e.admin(), e.alice()
	e.bucket()
	template := e.template()
	for _, tc := range []struct {
		name   string
		force  bool
		status string
		phase  string
	}{
		{"archived", false, "archived", "archived"},
		{"home", true, "archived", "archived"},
		{"restore", true, "in", "failed"},
	} {
		remote := e.POST("/v1/workers", root, map[string]any{"name": tc.name}).get("worker", "id").(string)
		var id string
		if tc.force {
			ws := e.workspace(alice, template, map[string]any{"worker_id": remote, "start": false})["id"].(string)
			id = e.homeOf(alice, ws)
		} else {
			id = e.POST("/v1/volumes", alice, map[string]any{"name": tc.name, "worker_id": remote, "size_mb": 128}).get("id").(string)
		}
		transfer := uuid.New()
		e.exec("UPDATE volumes SET archive = $2, phase = $3, transfer_id = $4, archived_mb = 1 WHERE id = $1", id, tc.status, tc.phase, transfer)
		prefix := "archives/" + id + "/" + transfer.String() + "/"
		if err := e.app.Deps.Objects.Put(e.ctx, prefix+"manifest", strings.NewReader("keep")); err != nil {
			t.Fatal(err)
		}
		path := "/v1/workers/" + remote
		if tc.force {
			path += "?force=true"
		} else {
			expect(t, num(e.GET(path, root).get("volumes")), 0)
		}
		r := e.DELETE(path, root)
		expect(t, r.status, http.StatusNoContent, r.body)
		e.work()
		archived := e.GET("/v1/volumes/"+id, alice)
		expect(t, archived.get("phase"), any("archived"))
		expect(t, archived.get("worker_id"), nil)
		expect(t, archived.get("auto_delete"), any(false))
		expect(t, len(archived.get("mounts").([]any)), 0)
		if size, err := e.app.Deps.Objects.Size(e.ctx, prefix); err != nil || size != 4 {
			t.Fatalf("archive not preserved, size=%d err=%v", size, err)
		}
		restoring := e.POST("/v1/volumes/"+id+"/restore", alice, map[string]any{"worker_id": e.local.String()})
		expect(t, restoring.status, http.StatusOK, restoring.body)
	}
}

func TestWorkspaces_ArchivedVolumeDeletesWithoutWorker(t *testing.T) {
	e := setup(t)
	alice := e.alice()
	e.bucket()
	remote := e.POST("/v1/workers", e.admin(), map[string]any{"name": "offline"}).get("worker", "id").(string)
	id := e.POST("/v1/volumes", alice, map[string]any{"name": "data", "worker_id": remote, "size_mb": 128}).get("id").(string)
	e.exec("UPDATE volumes SET archive = 'archived', phase = 'archived', transfer_id = $2, archived_mb = 1 WHERE id = $1", id, uuid.New())
	expect(t, e.DELETE("/v1/volumes/"+id, alice).status, http.StatusNoContent)
	expect(t, e.GET("/v1/volumes/"+id, alice).status, http.StatusNotFound)
}

func TestWorkspaces_VolumeUnusedForLongArchivedOnOwn(t *testing.T) {
	extended(t)
	e := setup(t)
	admin, alice := e.admin(), e.alice()
	e.bucket()
	id := e.POST("/v1/volumes", alice, map[string]any{"name": "old", "size_mb": 1024, "worker_id": e.local.String()}).get("id").(string)
	e.reconcile()
	e.exec("UPDATE volumes SET last_used_at = now() - interval '40 days' WHERE id = $1", id)
	e.run("storage.archive_idle")
	expect(t, e.GET("/v1/volumes/"+id, alice).get("phase"), any("ready"))
	expect(t, e.PATCH("/v1/settings/archive", admin, map[string]any{"after_days": 30}).status, http.StatusOK)
	e.run("storage.archive_idle")
	expect(t, e.GET("/v1/volumes/"+id, alice).get("phase"), any("archiving"))
	// One that fails to be archived is given up on, and stays as it was.
	cancelled := e.POST("/v1/volumes/"+id+"/archive/cancel", alice, nil)
	expect(t, cancelled.status, http.StatusOK, cancelled.body)
	e.reconcile()
	expect(t, e.GET("/v1/volumes/"+id, alice).get("phase"), any("ready"))
}

func TestWorkspaces_VolumeRestoredToAnotherWorkerAndArchivedFilter(t *testing.T) {
	e := setup(t)
	alice := e.alice()
	personal := e.personal(alice)
	e.bucket()
	remote := e.enroll("remote", "ws.example.org")

	id := e.POST("/v1/volumes", alice, map[string]any{
		"name": "movable", "size_mb": 1024, "worker_id": e.local.String(),
	}).get("id").(string)
	ws := e.workspace(alice, e.template(), map[string]any{
		"volumes": []any{map[string]any{"volume_id": id, "mount_path": "/data"}},
	})["id"].(string)
	e.reconcile()
	expect(t, e.POST("/v1/workspaces/"+ws+"/stop", alice, nil).status, http.StatusOK)
	e.reconcile()

	// Archive the volume on the local worker.
	expect(t, e.POST("/v1/volumes/"+id+"/archive", alice, nil).status, http.StatusOK)
	e.putArchive(id)
	e.reconcile()
	expect(t, e.GET("/v1/volumes/"+id, alice).get("phase"), any("archived"))

	// Archived volumes are hidden by default, shown with archived=only or archived=all,
	// and always included when filtering by workspace_id.
	active := e.GET("/v1/volumes?team_id="+personal, alice).get("items").([]any)
	for _, item := range active {
		if item.(map[string]any)["id"] == id {
			t.Fatalf("archived volume %s should be hidden from default list", id)
		}
	}
	onlyArchived := e.GET("/v1/volumes?team_id="+personal+"&archived=only", alice)
	expect(t, num(onlyArchived.get("total")), 1)
	expect(t, onlyArchived.get("items", 0, "id"), any(id))
	wsVols := e.GET("/v1/volumes?workspace_id="+ws, alice).get("items").([]any)
	var seenOnWS bool
	for _, item := range wsVols {
		if item.(map[string]any)["id"] == id {
			seenOnWS = true
		}
	}
	expect(t, seenOnWS, true)

	// Restore to the remote worker detaches mounts from the previous worker and updates worker_id.
	restoring := e.POST("/v1/volumes/"+id+"/restore", alice, map[string]any{"worker_id": remote.id})
	expect(t, restoring.status, http.StatusOK, restoring.body)
	expect(t, restoring.get("phase"), any("restoring"))
	expect(t, restoring.get("worker_id"), any(remote.id))
	expect(t, len(restoring.get("mounts").([]any)), 0)
	expect(t, restoring.get("capacity_mb"), nil)

	e.reconcile()
	restored := e.GET("/v1/volumes/"+id, alice)
	expect(t, restored.get("phase"), any("ready"), restored.body)
	expect(t, restored.get("worker_id"), any(remote.id))
}
