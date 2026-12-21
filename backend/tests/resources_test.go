package tests

import (
	"encoding/json"
	"math"
	"net/http"
	"slices"
	"strings"
	"testing"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/modules/team"
	"github.com/idekube-project/idekube-platform/backend/worker"
)

// tiers offers two device classes, a cheap and a dear one.
func (e *env) tiers() {
	e.t.Helper()
	cfg := worker.DefaultConfig()
	cfg.Accelerators = []worker.AcceleratorClass{
		{Name: "t4", Title: "T4", Resource: "nvidia.com/gpu", NodeSelector: map[string]string{}, Tolerations: []worker.Toleration{}},
		{Name: "a100", Title: "A100", Resource: "nvidia.com/gpu", NodeSelector: map[string]string{}, Tolerations: []worker.Toleration{}},
	}
	e.configure("worker", cfg)
}

const tieredTemplate = `name: tiers
image: nginx
health: ""
home: ""
resources:
  cpu: 1
  memory: 1Gi
  shm: 256Mi
  accelerator: {classes: [t4, a100], count: 1}
`

func TestWorkspaces_DevicesChargedAndCappedByTier(t *testing.T) {
	e := setup(t)
	e.tiers()
	e.billing(team.Billing{Prices: team.Prices{GPU: 1, Accelerators: map[string]float64{"a100": 10}}})
	root, alice := e.admin(), e.alice()
	personal := e.personal(alice)
	quota := map[string]any{
		"workspaces": 5, "cpu_m": 8000, "memory_mb": 8192, "storage_mb": 8192, "gpu": 3,
		"accelerators": map[string]any{"a100": 1},
	}
	expect(t, e.PATCH("/v1/teams/"+personal, root, map[string]any{"quota": quota}).status, http.StatusOK)
	tiers := e.publish(root, tieredTemplate, "public")

	cheap := e.workspace(alice, tiers, nil)
	expect(t, cheap["accelerator"].(string), "t4")
	dear := e.workspace(alice, tiers, map[string]any{"accelerator": "a100"})
	expect(t, dear["accelerator"].(string), "a100")
	refused := e.POST("/v1/workspaces", alice, map[string]any{"name": "more", "template_id": tiers, "accelerator": "a100"})
	expect(t, refused.get("code").(string), "quota_exceeded.gpu:a100")
	unoffered := e.POST("/v1/workspaces", alice, map[string]any{"name": "tpu", "template_id": tiers, "accelerator": "tpu"})
	expect(t, unoffered.status, http.StatusUnprocessableEntity)

	usage := e.GET("/v1/teams/"+personal, alice).get("usage", "used")
	expect(t, num(dig(usage, "gpu")), 2)
	expect(t, num(dig(usage, "accelerators", "a100")), 1)

	e.reconcile()
	expect(t, e.driver.workspace(dear["id"].(string)).Accelerator.GetClass(), "a100")
	e.meter()
	entry := e.GET("/v1/teams/"+personal+"/ledger", alice).get("items", 0)
	// A quarter of an hour of one device of each tier, plus a vCPU and a GiB twice over.
	expect(t, dig(entry, "detail", "gpu:a100").(json.Number).String(), "2.5")
	expect(t, dig(entry, "detail", "gpu:t4").(json.Number).String(), "0.25")
	if dig(entry, "detail", "gpu") != nil {
		t.Error("devices are charged by class only")
	}
	prices := e.GET("/v1/meta", nil).get("team", "prices")
	expect(t, dig(prices, "gpu:a100").(json.Number).String(), "10")
}

func TestWorkspaces_RunningWorkspaceChangesDevicesAndSharedMemory(t *testing.T) {
	extended(t)
	e := setup(t)
	e.tiers()
	root, alice := e.admin(), e.alice()
	quota := map[string]any{"workspaces": 5, "cpu_m": 8000, "memory_mb": 8192, "storage_mb": 8192, "gpu": 1}
	expect(t, e.PATCH("/v1/teams/"+e.personal(alice), root, map[string]any{"quota": quota}).status, http.StatusOK)
	ws := e.workspace(alice, e.publish(root, tieredTemplate, "public"), nil)
	id := ws["id"].(string)
	expect(t, num(ws["shm_mb"]), 256)
	path := "/v1/workspaces/" + id

	expect(t, e.PATCH(path, alice, map[string]any{"shm_mb": 2048}).status, http.StatusUnprocessableEntity)
	switched := e.PATCH(path, alice, map[string]any{"accelerator": "a100", "shm_mb": 512})
	expect(t, switched.status, http.StatusOK, switched.body)
	expect(t, switched.get("phase").(string), "starting")
	e.reconcile()
	spec := e.driver.workspace(id)
	if spec.Accelerator.GetClass() != "a100" || spec.ShmMb != 512 {
		t.Fatalf("got %v", spec)
	}
	expect(t, e.PATCH(path, alice, map[string]any{"accelerator": "tpu"}).status, http.StatusUnprocessableEntity)
	none := e.PATCH(path, alice, map[string]any{"gpu": 0})
	expect(t, none.get("accelerator").(string), "")
	e.reconcile()
	if e.driver.workspace(id).Accelerator != nil {
		t.Error("no devices, no class")
	}
}

func TestWorkspaces_VolumesComeInClassesOffered(t *testing.T) {
	extended(t)
	e := setup(t)
	cfg := worker.DefaultConfig()
	cfg.VolumeClasses = append(cfg.VolumeClasses, worker.VolumeClass{Name: "archive", StorageClass: "hdd"})
	e.configure("worker", cfg)
	alice := e.alice()

	plain := e.POST("/v1/volumes", alice, map[string]any{"name": "data", "size_mb": 1024})
	expect(t, plain.get("class").(string), "standard")
	expect(t, e.POST("/v1/volumes", alice, map[string]any{"name": "x", "size_mb": 1024, "class": "gold"}).get("code").(string),
		"worker_unoffered")
	local := e.GET("/v1/workers/locations", alice).get(0, "id")
	cold := e.POST("/v1/volumes", alice, map[string]any{"name": "cold", "size_mb": 1024, "class": "archive", "worker_id": local})
	expect(t, cold.status, http.StatusCreated, cold.body)
	coldID := cold.get("id").(string)
	expect(t, e.PATCH("/v1/volumes/"+coldID, alice, map[string]any{"size_mb": 2048}).get("code").(string), "volume_fixed_size")
	e.reconcile()
	expect(t, e.driver.volume(coldID).GetClass(), "archive")
	meta := e.GET("/v1/meta", nil)
	expect(t, meta.get("worker", "volume_classes", 1, "name").(string), "archive")
	expect(t, meta.get("worker", "volume_classes", 1, "expandable").(bool), false)
}

func TestWorkspaces_MountsVolumesFromStart(t *testing.T) {
	extended(t)
	e := setup(t)
	alice := e.alice()
	data := e.POST("/v1/volumes", alice, map[string]any{"name": "data", "size_mb": 512}).get("id").(string)
	template := e.template()

	clash := e.POST("/v1/workspaces", alice, map[string]any{
		"name": "dev", "template_id": template,
		"volumes": []any{map[string]any{"volume_id": data, "mount_path": "/home/idekube"}},
	})
	expect(t, clash.get("code").(string), "mount_path_taken")

	ws := e.workspace(alice, template, map[string]any{
		"volumes": []any{map[string]any{"volume_id": data, "mount_path": "/data"}},
	})
	id := ws["id"].(string)
	e.reconcile()
	paths := map[string]bool{}
	for _, mount := range e.driver.workspace(id).Mounts {
		paths[mount.Path] = true
	}
	if !paths["/data"] || !paths["/home/idekube"] {
		t.Fatalf("mounted %v", paths)
	}

	// Volumes of a running workspace are marked as used.
	e.exec("UPDATE volumes SET last_used_at = now() - interval '30 days'")
	e.run("workspace.mark_volumes_used")
	recent := e.GET("/v1/volumes/"+data, alice).get("last_used_at").(string)
	e.POST("/v1/workspaces/"+id+"/stop", alice, nil)
	e.exec("UPDATE volumes SET last_used_at = now() - interval '30 days'")
	e.run("workspace.mark_volumes_used")
	if stale := e.GET("/v1/volumes/"+data, alice).get("last_used_at").(string); stale >= recent {
		t.Errorf("a stopped workspace does not use its volumes: %s, then %s", recent, stale)
	}
}

func TestWorkspaces_StoppedWorkspaceFollowsTemplateTiers(t *testing.T) {
	extended(t)
	e := setup(t)
	e.tiers()
	root, alice := e.admin(), e.alice()
	quota := map[string]any{"workspaces": 5, "cpu_m": 8000, "memory_mb": 8192, "storage_mb": 8192, "gpu": 1}
	expect(t, e.PATCH("/v1/teams/"+e.personal(alice), root, map[string]any{"quota": quota}).status, http.StatusOK)
	id := e.publish(root, tieredTemplate, "public")
	ws := e.workspace(alice, id, map[string]any{"start": false})
	expect(t, ws["accelerator"].(string), "t4")
	expect(t, ws["desired"].(string), "stopped")

	// The next revision offers only the dear tier.
	base := "/v1/templates/" + id
	drafted := e.PUT(base+"/draft", root, map[string]any{"source": strings.Replace(tieredTemplate, "[t4, a100]", "[a100]", 1)})
	expect(t, drafted.status, http.StatusOK, drafted.body)
	expect(t, e.POST(base+"/revisions/2/submit", root, nil).status, http.StatusOK)
	approved := e.POST(base+"/revisions/2/approve", root, nil)
	expect(t, approved.status, http.StatusOK, approved.body)
	path := "/v1/workspaces/" + ws["id"].(string)
	refused := e.POST(path+"/start", alice, nil)
	expect(t, refused.status, http.StatusUnprocessableEntity, refused.body)
	switched := e.PATCH(path, alice, map[string]any{"accelerator": "a100"})
	expect(t, switched.status, http.StatusOK, switched.body)
	expect(t, num(switched.get("template_revision")), 2)
	expect(t, e.POST(path+"/start", alice, nil).status, http.StatusOK)
}

func TestWorkspaces_SharedVolumeMountedBySeveralWorkspaces(t *testing.T) {
	e := setup(t)
	cfg := worker.DefaultConfig()
	cfg.VolumeClasses = append(cfg.VolumeClasses, worker.VolumeClass{Name: "nfs", StorageClass: "nfs", Shared: true})
	e.configure("worker", cfg)
	alice, bob, template := e.alice(), e.user("bob"), e.template()
	one := e.workspace(alice, template, map[string]any{"start": false})["id"].(string)
	two := e.workspace(alice, template, map[string]any{"start": false})["id"].(string)
	shared := e.POST("/v1/volumes", alice, map[string]any{"name": "datasets", "size_mb": 1024, "class": "nfs"})
	expect(t, shared.get("shared").(bool), true)
	plain := e.POST("/v1/volumes", alice, map[string]any{"name": "scratch", "size_mb": 1024}).get("id").(string)
	mount := func(ws string, mounts ...map[string]any) response {
		home := e.GET("/v1/volumes?workspace_id="+ws, alice).get("items")
		for _, v := range home.([]any) {
			if v := v.(map[string]any); v["auto_delete"] == true {
				mounts = append(mounts, map[string]any{"volume_id": v["id"], "mount_path": "/home/idekube"})
			}
		}
		return e.PUT("/v1/workspaces/"+ws+"/mounts", alice, map[string]any{"mounts": mounts})
	}
	data := map[string]any{"volume_id": shared.get("id"), "mount_path": "/data", "read_only": true}
	expect(t, mount(one, data).status, http.StatusOK)
	expect(t, mount(two, data).status, http.StatusOK)
	expect(t, len(e.GET("/v1/volumes/"+shared.get("id").(string), alice).get("mounts").([]any)), 2)

	// A volume that is not shared is mounted once, whoever asks.
	expect(t, mount(one, data, map[string]any{"volume_id": plain, "mount_path": "/scratch"}).status, http.StatusOK)
	twice := mount(two, data, map[string]any{"volume_id": plain, "mount_path": "/scratch"})
	expect(t, twice.get("code").(string), "volume_attached", twice.body)
	// Nor does a workspace mount another team's volume.
	theirs := e.POST("/v1/volumes", bob, map[string]any{"name": "theirs", "size_mb": 512}).get("id").(string)
	expect(t, mount(one, map[string]any{"volume_id": theirs, "mount_path": "/x"}).status, http.StatusNotFound)

	e.reconcile()
	expect(t, e.driver.volume(shared.get("id").(string)).GetShared(), true)

	// Deleting a workspace leaves what another one still mounts, and the
	// volume made with it unless someone else mounts it.
	expect(t, e.DELETE("/v1/workspaces/"+one, alice).status, http.StatusNoContent)
	e.reconcile()
	expect(t, len(e.GET("/v1/volumes/"+shared.get("id").(string), alice).get("mounts").([]any)), 1)
	expect(t, len(e.GET("/v1/volumes/"+plain, alice).get("mounts").([]any)), 0)
}

// A volume that is not shared, taken from a workspace whose pod may still
// use it, waits for the workspace to run or stop without it before another
// workspace mounts it.
func TestWorkspaces_VolumeTakenFromWorkspaceWaitsForPod(t *testing.T) {
	e := setup(t)
	alice, template := e.alice(), e.template()
	one := e.workspace(alice, template, nil)["id"].(string)
	two := e.workspace(alice, template, map[string]any{"start": false})["id"].(string)
	plain := e.POST("/v1/volumes", alice, map[string]any{"name": "scratch", "size_mb": 1024}).get("id").(string)
	mount := func(ws string, mounts ...map[string]any) response {
		home := e.GET("/v1/volumes?workspace_id="+ws, alice).get("items")
		for _, v := range home.([]any) {
			if v := v.(map[string]any); v["auto_delete"] == true {
				mounts = append(mounts, map[string]any{"volume_id": v["id"], "mount_path": "/home/idekube"})
			}
		}
		return e.PUT("/v1/workspaces/"+ws+"/mounts", alice, map[string]any{"mounts": mounts})
	}
	scratch := map[string]any{"volume_id": plain, "mount_path": "/scratch"}
	expect(t, mount(one, scratch).status, http.StatusOK)
	e.reconcile()
	expect(t, e.GET("/v1/workspaces/"+one, alice).get("phase").(string), "running")

	expect(t, mount(one).status, http.StatusOK)
	early := mount(two, scratch)
	expect(t, early.get("code"), "volume_releasing", early.body)
	// The workspace it was taken from mounting it again is no wait.
	expect(t, mount(one, scratch).status, http.StatusOK)
	expect(t, mount(one).status, http.StatusOK)
	e.reconcile()
	expect(t, mount(two, scratch).status, http.StatusOK)

	// From a stopped workspace too, once it was seen stopped without it.
	expect(t, mount(two).status, http.StatusOK)
	expect(t, mount(one, scratch).get("code"), "volume_releasing")
	e.reconcile()
	expect(t, mount(one, scratch).status, http.StatusOK)
}

func TestWorkspaces_VolumeGoesWhereFirstWorkspaceRuns(t *testing.T) {
	e := setup(t)
	alice, template := e.alice(), e.template()
	volume := e.POST("/v1/volumes", alice, map[string]any{"name": "later", "size_mb": 1024})
	expect(t, volume.status, http.StatusCreated, volume.body)
	id := volume.get("id").(string)
	expect(t, volume.get("phase").(string), "unbound")
	expect(t, volume.get("worker_id"), nil)
	e.reconcile()
	if e.driver.volume(id) != nil {
		t.Fatal("a volume on no worker has a claim")
	}
	// It counts against the quota at once, and is charged for once it has a worker.
	expect(t, num(e.GET("/v1/teams/"+e.personal(alice), alice).get("usage", "used", "storage_mb")) >= 1024, true)
	// It grows freely: no claim holds it to a class's size yet.
	expect(t, e.PATCH("/v1/volumes/"+id, alice, map[string]any{"size_mb": 2048}).status, http.StatusOK)

	ws := e.workspace(alice, template, map[string]any{
		"volumes": []any{map[string]any{"volume_id": id, "mount_path": "/data"}},
	})
	e.reconcile()
	bound := e.GET("/v1/volumes/"+id, alice)
	expect(t, bound.get("worker_id").(string), ws["worker"].(map[string]any)["id"].(string))
	expect(t, bound.get("phase").(string), "ready")
	expect(t, e.driver.volume(id).GetSizeMb(), uint64(2048))

	// One that never got a worker is gone at once.
	other := e.POST("/v1/volumes", alice, map[string]any{"name": "never", "size_mb": 64}).get("id").(string)
	expect(t, e.DELETE("/v1/volumes/"+other, alice).status, http.StatusNoContent)
	expect(t, e.GET("/v1/volumes/"+other, alice).status, http.StatusNotFound)
}

func TestWorkspaces_AmountsPastStorageRefused(t *testing.T) {
	extended(t)
	e := setup(t)
	alice := e.alice()
	template := e.template()
	expect(t, e.POST("/v1/volumes", alice, map[string]any{"name": "data", "size_mb": 64}).status, http.StatusCreated)

	for name, body := range map[string]map[string]any{
		"cpu":     {"name": "w", "template_id": template, "cpu_m": int64(1) << 31},
		"devices": {"name": "w", "template_id": template, "gpu": int64(1)<<32 + 1},
		"home":    {"name": "w", "template_id": template, "storage_mb": int64(math.MaxInt64)},
	} {
		r := e.POST("/v1/workspaces", alice, body)
		expect(t, r.status, http.StatusUnprocessableEntity, name, r.body)
	}
	huge := e.POST("/v1/volumes", alice, map[string]any{"name": "huge", "size_mb": int64(math.MaxInt64)})
	expect(t, huge.status, http.StatusUnprocessableEntity, huge.body)
	expect(t, e.GET("/v1/teams/"+e.personal(alice), alice).status, http.StatusOK)
}

// A template that names no device class lets its workspaces have devices of
// any class their worker offers, and none unless they ask.
func TestWorkspaces_TemplateNamingNoDevicesLetsChooseAnyOffered(t *testing.T) {
	extended(t)
	e := setup(t)
	e.tiers()
	root, alice := e.admin(), e.alice()
	expect(t, e.PATCH("/v1/teams/"+e.personal(alice), root, map[string]any{"quota": map[string]any{
		"workspaces": 5, "cpu_m": 16000, "memory_mb": 16384, "storage_mb": 8192, "gpu": 4,
	}}).status, http.StatusOK)
	plain := e.publish(root, "name: plain\nimage: nginx\nhealth: \"\"\nhome: \"\"\n", "public")

	none := e.workspace(alice, plain, nil)
	expect(t, num(none["gpu"]), 0)
	expect(t, none["accelerator"].(string), "")
	two := e.workspace(alice, plain, map[string]any{"gpu": 2, "accelerator": "a100"})
	expect(t, two["accelerator"].(string), "a100")
	unnamed := e.POST("/v1/workspaces", alice, map[string]any{"name": "any", "template_id": plain, "gpu": 1})
	expect(t, unnamed.status, http.StatusUnprocessableEntity, unnamed.body)
	unoffered := e.POST("/v1/workspaces", alice, map[string]any{"name": "tpu", "template_id": plain, "gpu": 1, "accelerator": "tpu"})
	expect(t, unoffered.get("code").(string), "worker_unoffered")
}

// A volume several workspaces may mount is shared with its team or another
// its sharer is in, read-only or read-write; members there mount it as
// shared, and lose it when it no longer is.
func TestWorkspaces_VolumeSharedWithTeam(t *testing.T) {
	e := setup(t)
	cfg := worker.DefaultConfig()
	cfg.VolumeClasses = append(cfg.VolumeClasses, worker.VolumeClass{Name: "nfs", StorageClass: "nfs", Shared: true})
	e.configure("worker", cfg)
	alice, bob, carol, template := e.alice(), e.user("bob"), e.user("carol"), e.template()
	lab := e.team(alice, "lab", map[string]string{"bob": "member", "carol": "viewer"})
	data := e.POST("/v1/volumes", alice, map[string]any{"name": "datasets", "size_mb": 1024, "class": "nfs"}).get("id").(string)
	plain := e.POST("/v1/volumes", alice, map[string]any{"name": "scratch", "size_mb": 1024}).get("id").(string)
	ws := e.workspace(bob, template, map[string]any{"team_id": lab, "start": false})["id"].(string)
	mount := func(mounts ...map[string]any) response {
		return e.PUT("/v1/workspaces/"+ws+"/mounts", bob, map[string]any{"mounts": mounts})
	}
	at := func(readOnly bool) map[string]any {
		return map[string]any{"volume_id": data, "mount_path": "/data", "read_only": readOnly}
	}

	// Not shared, alice's personal volume is nobody else's.
	expect(t, mount(at(true)).status, http.StatusNotFound)
	expect(t, e.GET("/v1/volumes/"+data, bob).status, http.StatusNotFound)
	expect(t, e.PUT("/v1/volumes/"+plain+"/shares/"+lab, alice, map[string]any{"access": "ro"}).get("code").(string), "volume_not_shareable")
	expect(t, e.PUT("/v1/volumes/"+data+"/shares/"+lab, bob, map[string]any{"access": "rw"}).status, http.StatusNotFound)
	shared := e.PUT("/v1/volumes/"+data+"/shares/"+lab, alice, map[string]any{"access": "ro"})
	expect(t, shared.status, http.StatusOK, shared.body)
	expect(t, shared.get("shares", 0, "access").(string), "ro")

	// Members of the team see it and mount it, read-only as shared; viewers do not mount.
	expect(t, num(e.GET("/v1/volumes?shared_with="+lab, bob).get("total")), 1)
	expect(t, e.GET("/v1/volumes/"+data, carol).status, http.StatusOK)
	expect(t, mount(at(false)).get("code").(string), "volume_shared_read_only")
	expect(t, mount(at(true)).status, http.StatusOK)
	expect(t, e.PUT("/v1/workspaces/"+ws+"/mounts", carol, map[string]any{"mounts": []any{at(true)}}).status, http.StatusForbidden)
	expect(t, e.PATCH("/v1/volumes/"+data, bob, map[string]any{"size_mb": 2048}).status, http.StatusNotFound)

	// A volume of the team its administrator mounts read-only for a member
	// stays read-only: the member may not write what they could not mount.
	labs := e.POST("/v1/volumes", alice, map[string]any{"name": "results", "size_mb": 512, "team_id": lab, "class": "nfs"})
	expect(t, labs.status, http.StatusCreated, labs.body)
	results := func(readOnly bool) map[string]any {
		return map[string]any{"volume_id": labs.get("id"), "mount_path": "/results", "read_only": readOnly}
	}
	given := e.PUT("/v1/workspaces/"+ws+"/mounts", alice, map[string]any{"mounts": []any{at(true), results(true)}})
	expect(t, given.status, http.StatusOK, given.body)
	expect(t, mount(at(true), results(false)).status, http.StatusForbidden)
	expect(t, mount(at(true)).status, http.StatusOK)

	// Read-write, it is mounted so; unshared, it is taken away and the workspace restarts.
	expect(t, e.PUT("/v1/volumes/"+data+"/shares/"+lab, alice, map[string]any{"access": "rw"}).status, http.StatusOK)
	expect(t, mount(at(false)).status, http.StatusOK)
	expect(t, e.POST("/v1/workspaces/"+ws+"/start", bob, nil).status, http.StatusOK)
	e.reconcile()
	e.bucket()
	expect(t, e.DELETE("/v1/volumes/"+data+"/shares/"+lab, alice).status, http.StatusNoContent)
	// An old generation can still be observed before the unshare event runs.
	e.exec("UPDATE workspaces SET reconcile_at = now() WHERE id = $1", ws)
	e.reconcile()
	archive := func() response { return e.POST("/v1/volumes/"+data+"/archive", alice, nil) }
	expect(t, archive().get("code"), any("volume_in_use"))
	e.work()
	expect(t, archive().get("code"), any("volume_in_use"))
	expect(t, len(e.GET("/v1/volumes/"+data, alice).get("mounts").([]any)), 0)
	expect(t, e.GET("/v1/workspaces/"+ws, bob).get("phase").(string), "starting")
	expect(t, e.GET("/v1/volumes/"+data, bob).status, http.StatusNotFound)
	e.reconcile()
	expect(t, archive().status, http.StatusOK)
}

// A volume is cloned into a team of the cloner's: a new volume on its
// worker, filled from it before it is ready, from one the cloner sees,
// their team's or one shared with it.
func TestWorkspaces_LegacyCloneWriters(t *testing.T) {
	e := setup(t)
	alice := e.alice()
	source := e.POST("/v1/volumes", alice, map[string]any{"name": "data", "size_mb": 1024}).get("id").(string)
	e.workspace(alice, e.template(), map[string]any{"volumes": []any{map[string]any{"volume_id": source, "mount_path": "/data"}}})
	e.reconcile()
	e.exec(`INSERT INTO volumes (id, team_id, created_by, name, size_mb, class, worker_id, phase, clone_of)
		SELECT 'legacy-copy', team_id, created_by, 'copy', size_mb, class, worker_id, 'pending', id FROM volumes WHERE id = $1`, source)
	e.driver.volumeSeen = &workerv1.Observation{Phase: workerv1.Phase_PHASE_PENDING}
	e.reconcile()
	expect(t, e.driver.volume("legacy-copy").GetCloneOf(), source)
	e.exec("UPDATE volumes SET bound_at = now() WHERE id = 'legacy-copy' AND bound_at IS NULL")
	var pending bool
	e.scan(&pending, "SELECT clone_pending FROM volumes WHERE id = 'legacy-copy'")
	expect(t, pending, false)
	e.exec("UPDATE volumes SET bound_at = NULL, generation = generation + 1 WHERE id = 'legacy-copy'")
	e.reconcile()
	expect(t, e.driver.volume("legacy-copy").GetCloneOf(), "")
	var provenance string
	e.scan(&provenance, "SELECT clone_of FROM volumes WHERE id = 'legacy-copy'")
	expect(t, provenance, source)
}

func TestWorkspaces_VolumeClonedFromOneClonerSees(t *testing.T) {
	e := setup(t)
	cfg := worker.DefaultConfig()
	cfg.VolumeClasses = append(cfg.VolumeClasses, worker.VolumeClass{Name: "nfs", StorageClass: "nfs", Shared: true})
	e.configure("worker", cfg)
	alice, bob, carol, template := e.alice(), e.user("bob"), e.user("carol"), e.template()
	lab := e.team(alice, "lab", map[string]string{"bob": "member"})
	data := e.POST("/v1/volumes", alice, map[string]any{"name": "datasets", "size_mb": 1024, "class": "nfs"}).get("id").(string)
	clone := func(h headers, body map[string]any) response { return e.POST("/v1/volumes/"+data+"/clone", h, body) }

	expect(t, clone(alice, map[string]any{"name": "copy"}).get("code").(string), "volume_empty")
	e.workspace(alice, template, map[string]any{"volumes": []any{map[string]any{"volume_id": data, "mount_path": "/data"}}})
	e.reconcile()
	expect(t, e.GET("/v1/volumes/"+data, alice).get("phase").(string), "ready")

	expect(t, clone(bob, map[string]any{"name": "mine", "team_id": lab}).status, http.StatusNotFound)
	expect(t, e.PUT("/v1/volumes/"+data+"/shares/"+lab, alice, map[string]any{"access": "ro"}).status, http.StatusOK)
	expect(t, clone(bob, map[string]any{"name": "small", "size_mb": 512}).get("code").(string), "volume_too_small")
	expect(t, clone(carol, map[string]any{"name": "theirs"}).status, http.StatusNotFound)
	made := clone(bob, map[string]any{"name": "mine", "team_id": lab, "size_mb": 2048})
	expect(t, made.status, http.StatusCreated, made.body)
	id := made.get("id").(string)
	expect(t, made.get("team_name").(string), "lab")
	expect(t, made.get("class").(string), "nfs")
	expect(t, made.get("worker_id").(string), e.GET("/v1/volumes/"+data, alice).get("worker_id").(string))

	// Filled before it is ready, it is then a volume like any other.
	e.driver.volumeSeen = &workerv1.Observation{Phase: workerv1.Phase_PHASE_PENDING, Message: "copying from volume " + data}
	e.reconcile()
	expect(t, e.driver.volume(id).GetCloneOf(), data)
	expect(t, e.GET("/v1/volumes/"+id, bob).get("phase").(string), "pending")
	e.driver.volumeSeen = nil
	e.exec("UPDATE volumes SET reconcile_at = now() WHERE id = $1", id)
	e.reconcile()
	expect(t, e.GET("/v1/volumes/"+id, bob).get("phase").(string), "ready")
	e.exec("UPDATE volumes SET reconcile_at = now(), generation = generation + 1 WHERE id = $1", id)
	e.reconcile()
	expect(t, e.driver.volume(id).GetCloneOf(), "")
	expect(t, num(e.GET("/v1/teams/"+lab, bob).get("usage", "used", "storage_mb")), 2048)

	// Unshared private volumes in a shared team are hidden from other members and cannot be cloned by read-only roles.
	priv := e.POST("/v1/volumes", alice, map[string]any{"name": "alice-private", "team_id": lab, "size_mb": 1024}).get("id").(string)
	e.workspace(alice, template, map[string]any{"team_id": lab, "volumes": []any{map[string]any{"volume_id": priv, "mount_path": "/priv"}}})
	e.reconcile()
	expect(t, e.POST("/v1/volumes/"+priv+"/clone", bob, map[string]any{"name": "exfil"}).status, http.StatusNotFound)
	e.POST("/v1/users", e.admin(), map[string]any{"username": "mon", "password": "mon-password", "roles": []string{"user", "monitor"}})
	mon := e.login("mon", "mon-password")
	expect(t, e.POST("/v1/volumes/"+priv+"/clone", mon, map[string]any{"name": "exfil-mon"}).status, http.StatusForbidden)
}

func TestWorkspaces_ResizeCannotSkipAPendingClone(t *testing.T) {
	e := setup(t)
	alice := e.alice()
	id := e.POST("/v1/volumes", alice, map[string]any{
		"name": "source", "size_mb": 256, "worker_id": e.local.String(),
	}).get("id").(string)
	e.reconcile()
	clone := e.POST("/v1/volumes/"+id+"/clone", alice, map[string]any{"name": "copy"})
	expect(t, clone.status, http.StatusCreated, clone.body)
	copyID := clone.get("id").(string)
	path := "/v1/volumes/" + copyID
	expect(t, clone.get("resizable"), any(false))
	expect(t, e.PATCH(path, alice, map[string]any{"size_mb": 512}).get("code"), any("volume_not_ready"))

	e.exec("UPDATE volumes SET size_mb = 512 WHERE id = $1", copyID)
	e.driver.volumeSeen = &workerv1.Observation{Phase: workerv1.Phase_PHASE_FAILED, CapacityMb: 256}
	e.reconcile()
	after := e.GET(path, alice)
	expect(t, after.get("phase"), any("pending"))
	expect(t, num(after.get("size_mb")), 256)
	e.driver.volumeSeen = nil
	e.exec("UPDATE volumes SET reconcile_at = now() WHERE id = $1", copyID)
	e.reconcile()
	expect(t, e.driver.volume(copyID).GetCloneOf(), id)
	expect(t, e.GET(path, alice).get("resizable"), any(true))
}

func TestWorkspaces_DeletingVolumeOwnerDetachesOtherTeams(t *testing.T) {
	e := setup(t)
	cfg := worker.DefaultConfig()
	cfg.VolumeClasses = append(cfg.VolumeClasses, worker.VolumeClass{Name: "nfs", StorageClass: "nfs", Shared: true})
	e.configure("worker", cfg)
	alice, bob := e.alice(), e.user("bob")
	owner := e.team(alice, "owner", nil)
	consumer := e.team(alice, "consumer", map[string]string{"bob": "member"})
	id := e.POST("/v1/volumes", alice, map[string]any{
		"name": "data", "size_mb": 256, "worker_id": e.local.String(), "class": "nfs", "team_id": owner,
	}).get("id").(string)
	expect(t, e.PUT("/v1/volumes/"+id+"/shares/"+consumer, alice, map[string]any{"access": "rw"}).status, http.StatusOK)
	ws := e.workspace(bob, e.template(), map[string]any{
		"team_id": consumer, "volumes": []any{map[string]any{"volume_id": id, "mount_path": "/data"}},
	})["id"].(string)
	e.reconcile()
	expect(t, len(e.driver.workspace(ws).Mounts), 2)
	expect(t, e.DELETE("/v1/teams/"+owner, alice).status, http.StatusNoContent)
	var mounts int
	e.scan(&mounts, "SELECT count(*) FROM volume_mounts WHERE volume_id = $1", id)
	expect(t, mounts, 0)
	e.work()
	expect(t, e.GET("/v1/workspaces/"+ws, bob).get("phase"), any("starting"))
	e.reconcile()
	expect(t, len(e.driver.workspace(ws).Mounts), 1)
	e.run("team.collect_deleted")
	expect(t, e.GET("/v1/teams/"+owner, alice).status, http.StatusNotFound)
}

func TestWorkspaces_SharedVolumeCloneRequiresMembershipAboveViewer(t *testing.T) {
	e := setup(t)
	alice, bob := e.alice(), e.user("bob")
	team := e.team(alice, "lab", map[string]string{"bob": "viewer"})
	id := e.POST("/v1/volumes", alice, map[string]any{
		"name": "demo", "size_mb": 256, "worker_id": e.local.String(),
	}).get("id").(string)
	e.reconcile()
	path := "/v1/volumes/" + id
	expect(t, e.PUT(path+"/shares/"+team, alice, map[string]any{"access": "clone"}).status, http.StatusOK)
	expect(t, e.GET(path, bob).status, http.StatusOK)
	expect(t, e.POST(path+"/clone", bob, map[string]any{"name": "copy"}).status, http.StatusForbidden)
	bobID := e.GET("/v1/users/me", bob).get("id").(string)
	expect(t, e.PATCH("/v1/teams/"+team+"/members/"+bobID, alice, map[string]any{"role": "member"}).status, http.StatusNoContent)
	expect(t, e.POST(path+"/clone", bob, map[string]any{"name": "copy"}).status, http.StatusCreated)
}

func TestWorkspaces_MountMetadataRequiresCurrentMembership(t *testing.T) {
	e := setup(t)
	alice, bob := e.alice(), e.user("bob")
	team := e.team(alice, "lab", map[string]string{"bob": "member"})
	ws := e.workspace(bob, e.template(), map[string]any{"team_id": team})["id"].(string)
	path := "/v1/volumes?workspace_id=" + ws
	expect(t, num(e.GET(path, bob).get("total")), 1)
	bobID := e.GET("/v1/users/me", bob).get("id").(string)
	expect(t, e.DELETE("/v1/teams/"+team+"/members/"+bobID, alice).status, http.StatusNoContent)
	hidden := e.GET(path, bob)
	expect(t, num(hidden.get("total")), 0)
	expect(t, len(hidden.get("items").([]any)), 0)
	expect(t, num(e.GET(path, alice).get("total")), 1)
}

func TestWorkspaces_TeamVolumePrivateAndSharedModes(t *testing.T) {
	e := setup(t)
	cfg := worker.DefaultConfig()
	cfg.VolumeClasses = append(cfg.VolumeClasses, worker.VolumeClass{Name: "nfs", StorageClass: "nfs", Shared: true})
	e.configure("worker", cfg)
	alice, bob, dave, template := e.alice(), e.user("bob"), e.user("dave"), e.template()
	lab := e.team(alice, "lab", map[string]string{"bob": "member", "dave": "admin"})

	// Volumes created in a team are private to the creator and team admins by default.
	rwo := e.POST("/v1/volumes", alice, map[string]any{"name": "rwo-data", "team_id": lab, "size_mb": 1024}).get("id").(string)
	rwx := e.POST("/v1/volumes", alice, map[string]any{"name": "rwx-data", "team_id": lab, "size_mb": 1024, "class": "nfs"}).get("id").(string)

	expect(t, num(e.GET("/v1/volumes?team_id="+lab, alice).get("total")), 2)
	expect(t, num(e.GET("/v1/volumes?team_id="+lab, dave).get("total")), 2)
	expect(t, num(e.GET("/v1/volumes?team_id="+lab, bob).get("total")), 0)
	expect(t, e.GET("/v1/volumes/"+rwo, bob).status, http.StatusNotFound)
	expect(t, e.GET("/v1/volumes/"+rwo, dave).status, http.StatusOK)

	// RWO volumes cannot be shared ro/rw, only clone.
	expect(t, e.PUT("/v1/volumes/"+rwo+"/shares/"+lab, alice, map[string]any{"access": "ro"}).get("code"), any("volume_not_shareable"))
	expect(t, e.PUT("/v1/volumes/"+rwo+"/shares/"+lab, alice, map[string]any{"access": "rw"}).get("code"), any("volume_not_shareable"))
	expect(t, e.PUT("/v1/volumes/"+rwo+"/shares/"+lab, alice, map[string]any{"access": "clone"}).status, http.StatusOK)
	expect(t, num(e.GET("/v1/volumes?team_id="+lab, bob).get("total")), 1)
	expect(t, num(e.GET("/v1/volumes?shared_with="+lab, bob).get("total")), 1)

	// Alice mounts both on a running workspace so they become ready.
	aliceWS := e.workspace(alice, template, map[string]any{
		"team_id": lab,
		"volumes": []any{
			map[string]any{"volume_id": rwo, "mount_path": "/rwo"},
			map[string]any{"volume_id": rwx, "mount_path": "/rwx"},
		},
	})["id"].(string)
	e.reconcile()

	// Mount-by-clone of a busy RWO volume is rejected until the running workspace stops.
	busy := e.POST("/v1/workspaces", bob, map[string]any{
		"name": "bob-busy", "template_id": template, "team_id": lab,
		"volumes": []any{map[string]any{"volume_id": rwo, "mount_path": "/data"}},
	})
	expect(t, busy.get("code"), any("volume_clone_busy"), busy.body)

	expect(t, e.POST("/v1/workspaces/"+aliceWS+"/stop", alice, nil).status, http.StatusOK)
	e.reconcile()

	// Mount-by-clone creates a private auto-deleted clone and waits until it is ready.
	bobWS := e.workspace(bob, template, map[string]any{
		"team_id": lab,
		"volumes": []any{map[string]any{"volume_id": rwo, "mount_path": "/data"}},
	})["id"].(string)
	mounts := e.GET("/v1/volumes?workspace_id="+bobWS, bob).get("items").([]any)
	var clonedID string
	for _, item := range mounts {
		vol := item.(map[string]any)
		for _, m := range vol["mounts"].([]any) {
			if m.(map[string]any)["mount_path"] == "/data" {
				clonedID = vol["id"].(string)
				expect(t, vol["auto_delete"], any(true))
			}
		}
	}
	if clonedID == "" || clonedID == rwo {
		t.Fatalf("expected a new cloned volume mounted at /data, got %q", clonedID)
	}

	// While the clone is still copying (pending), the workspace waits without starting the pod.
	e.driver.volumeSeen = &workerv1.Observation{Phase: workerv1.Phase_PHASE_PENDING, Message: "copying"}
	e.reconcile()
	expect(t, e.GET("/v1/workspaces/"+bobWS, bob).get("phase"), any("starting"))
	if e.driver.workspace(bobWS) != nil {
		t.Fatalf("workspace pod should wait for cloning volume to become ready")
	}
	e.driver.volumeSeen = nil
	e.exec("UPDATE volumes SET reconcile_at = now() WHERE id = $1", clonedID)
	e.reconcile()
	expect(t, e.GET("/v1/volumes/"+clonedID, bob).get("phase"), any("ready"))
	e.exec("UPDATE workspaces SET reconcile_at = now() WHERE id = $1", bobWS)
	e.reconcile()
	expect(t, e.GET("/v1/workspaces/"+bobWS, bob).get("phase"), any("running"))

	// Same-team RWX share: bob mounts rw, downgrade to ro affects only bob (not alice), unshare removes only bob's mount.
	expect(t, e.PUT("/v1/volumes/"+rwx+"/shares/"+lab, alice, map[string]any{"access": "rw"}).status, http.StatusOK)
	expect(t, e.PUT("/v1/workspaces/"+bobWS+"/mounts", bob, map[string]any{
		"mounts": []any{
			map[string]any{"volume_id": clonedID, "mount_path": "/data"},
			map[string]any{"volume_id": rwx, "mount_path": "/shared"},
		},
	}).status, http.StatusOK)
	expect(t, e.PUT("/v1/volumes/"+rwx+"/shares/"+lab, alice, map[string]any{"access": "ro"}).status, http.StatusOK)
	for _, raw := range e.GET("/v1/volumes/"+rwx, alice).get("mounts").([]any) {
		m := raw.(map[string]any)
		switch m["workspace_id"] {
		case aliceWS:
			expect(t, m["read_only"], any(false))
		case bobWS:
			expect(t, m["read_only"], any(true))
		}
	}
	expect(t, e.DELETE("/v1/volumes/"+rwx+"/shares/"+lab, alice).status, http.StatusNoContent)
	remaining := e.GET("/v1/volumes/"+rwx, alice).get("mounts").([]any)
	expect(t, len(remaining), 1)
	expect(t, remaining[0].(map[string]any)["workspace_id"], any(aliceWS))
}

// Where workspaces are limited, each sends and receives at most what the
// platform says unless it asks for less, and a team's running workspaces at
// most its quota together; the worker is told the limit.
func TestWorkspaces_BandwidthLimitedAndCountedAgainstQuota(t *testing.T) {
	extended(t)
	e := setup(t)
	root, alice, template := e.admin(), e.alice(), e.template()
	expect(t, e.PATCH("/v1/settings/workspaces", root, map[string]any{"bandwidth_mbps": 100}).status, http.StatusOK)
	quota := map[string]any{"workspaces": 5, "cpu_m": 16000, "memory_mb": 16384, "storage_mb": 8192, "bandwidth_mbps": 150}
	expect(t, e.PATCH("/v1/teams/"+e.personal(alice), root, map[string]any{"quota": quota}).status, http.StatusOK)

	first := e.workspace(alice, template, nil)
	expect(t, num(first["bandwidth_mbps"]), 100)
	e.reconcile()
	expect(t, e.driver.workspace(first["id"].(string)).GetBandwidthMbps(), uint32(100))

	unlimited := e.POST("/v1/workspaces", alice, map[string]any{"name": "free", "template_id": template, "bandwidth_mbps": 0})
	expect(t, unlimited.status, http.StatusUnprocessableEntity, unlimited.body)
	over := e.POST("/v1/workspaces", alice, map[string]any{"name": "more", "template_id": template})
	expect(t, over.get("code"), "quota_exceeded.bandwidth_mbps", over.body)
	less := e.POST("/v1/workspaces", alice, map[string]any{"name": "less", "template_id": template, "bandwidth_mbps": 50})
	expect(t, less.status, http.StatusCreated, less.body)
	expect(t, num(e.GET("/v1/teams/"+e.personal(alice), alice).get("usage", "used", "bandwidth_mbps")), 150)
}

func TestWorkspaces_ExternalVolumeAdoption(t *testing.T) {
	e := setup(t)
	root, alice, bob, template := e.admin(), e.alice(), e.user("bob"), e.template()
	lab := e.team(alice, "lab", map[string]string{"bob": "member"})
	localWorker := e.local.String()

	// Give the team a tight 2 GiB storage quota to prove a 20 TiB external PVC is exempt.
	expect(t, e.PATCH("/v1/teams/"+lab, root, map[string]any{
		"quota": map[string]any{"workspaces": 5, "cpu_m": 16000, "memory_mb": 16384, "storage_mb": 2048},
	}).status, http.StatusOK)

	// Regular users and team admins without storage:manage cannot adopt external PVCs.
	forbid := e.POST("/v1/volumes", alice, map[string]any{
		"name": "forbidden", "team_id": lab, "worker_id": localWorker, "external_claim": "pvc-assets",
	})
	expect(t, forbid.status, http.StatusForbidden, forbid.body)

	// Validation: missing worker_id or reserved "vol-" prefix fails with 422 invalid.
	noWorker := e.POST("/v1/volumes", root, map[string]any{
		"name": "noworker", "team_id": lab, "external_claim": "pvc-assets",
	})
	expect(t, noWorker.status, http.StatusUnprocessableEntity, noWorker.body)
	reserved := e.POST("/v1/volumes", root, map[string]any{
		"name": "reserved", "team_id": lab, "worker_id": localWorker, "external_claim": "vol-abc1234567",
	})
	expect(t, reserved.status, http.StatusUnprocessableEntity, reserved.body)

	// Admin adopts a 20 TiB shared external PVC without specifying size_mb.
	const twentyTiB = uint64(20 * 1024 * 1024)
	e.driver.volumeSeen = &workerv1.Observation{Phase: workerv1.Phase_PHASE_READY, CapacityMb: twentyTiB}
	created := e.POST("/v1/volumes", root, map[string]any{
		"name": "course-assets", "team_id": lab, "worker_id": localWorker,
		"external_claim": "pvc-assets", "shared": true,
	})
	expect(t, created.status, http.StatusCreated, created.body)
	extID := created.get("id").(string)
	expect(t, created.get("external"), any(true))
	expect(t, created.get("external_claim"), any("pvc-assets"))
	expect(t, created.get("shared"), any(true))
	expect(t, num(created.get("size_mb")), 0)

	// Duplicate adoption of the same (worker_id, external_claim) returns 409 volume_external_claim_taken.
	dup := e.POST("/v1/volumes", root, map[string]any{
		"name": "dup", "team_id": lab, "worker_id": localWorker, "external_claim": "pvc-assets",
	})
	expect(t, dup.status, http.StatusConflict, dup.body)
	expect(t, dup.get("code"), any("volume_external_claim_taken"), dup.body)

	e.reconcile()
	e.driver.volumeSeen = nil
	expect(t, e.driver.volume(extID).GetExternalClaim(), "pvc-assets")
	expect(t, e.GET("/v1/volumes/"+extID, root).get("phase"), any("ready"))
	expect(t, num(e.GET("/v1/volumes/"+extID, root).get("capacity_mb")), int64(twentyTiB))

	// Quota usage remains 0 despite adopting a 20 TiB external PVC.
	expect(t, num(e.GET("/v1/teams/"+lab, alice).get("usage", "used", "storage_mb")), 0)

	// Non-admin team members see external=true, but external_claim is redacted.
	expect(t, e.PUT("/v1/volumes/"+extID+"/shares/"+lab, root, map[string]any{"access": "ro"}).status, http.StatusOK)
	aliceView := e.GET("/v1/volumes/"+extID, alice)
	expect(t, aliceView.status, http.StatusOK, aliceView.body)
	expect(t, aliceView.get("external"), any(true))
	if _, leaked := aliceView.body.(map[string]any)["external_claim"]; leaked {
		t.Fatalf("external_claim leaked to non-admin caller: %v", aliceView.body)
	}
	bobList := e.GET("/v1/volumes?team_id="+lab, bob)
	expect(t, bobList.status, http.StatusOK, bobList.body)
	if _, leaked := bobList.get("items", 0).(map[string]any)["external_claim"]; leaked {
		t.Fatalf("external_claim leaked in list to regular member: %v", bobList.body)
	}

	// Incompatible operations (resize, archive, recreate) return 409 volume_external; rename works.
	expect(t, e.PATCH("/v1/volumes/"+extID, root, map[string]any{"size_mb": 2048}).get("code"), any("volume_external"))
	expect(t, e.POST("/v1/volumes/"+extID+"/archive", root, nil).get("code"), any("volume_external"))
	expect(t, e.POST("/v1/volumes/"+extID+"/recreate", root, nil).get("code"), any("volume_external"))
	expect(t, e.PATCH("/v1/volumes/"+extID, root, map[string]any{"name": "shared-assets"}).status, http.StatusOK)

	// Mounting into a workspace populates Mount.ClaimName = "pvc-assets".
	ws := e.workspace(bob, template, map[string]any{
		"team_id": lab,
		"volumes": []any{map[string]any{"volume_id": extID, "mount_path": "/assets", "read_only": true}},
	})
	wsID := ws["id"].(string)
	e.reconcile()
	wsSpec := e.driver.workspace(wsID)
	var foundMount *workerv1.Mount
	for _, m := range wsSpec.GetMounts() {
		if m.GetVolumeId() == extID {
			foundMount = m
		}
	}
	if foundMount == nil || foundMount.GetClaimName() != "pvc-assets" || !foundMount.GetReadOnly() {
		t.Fatalf("workspace external mount = %+v, want ClaimName=pvc-assets ReadOnly=true", foundMount)
	}

	// Cloning from an external volume works and passes CloneOfClaim to the driver.
	// Use a 512 MiB external volume so cloning fits in the team's 1 GiB quota.
	e.driver.volumeSeen = &workerv1.Observation{Phase: workerv1.Phase_PHASE_READY, CapacityMb: 512}
	smallExt := e.POST("/v1/volumes", root, map[string]any{
		"name": "tpl-vol", "team_id": lab, "worker_id": localWorker,
		"external_claim": "pvc-template", "shared": true,
	}).get("id").(string)
	e.reconcile()
	e.driver.volumeSeen = nil
	cloned := e.POST("/v1/volumes/"+smallExt+"/clone", root, map[string]any{"name": "tpl-copy", "team_id": lab})
	expect(t, cloned.status, http.StatusCreated, cloned.body)
	cloneID := cloned.get("id").(string)
	expect(t, cloned.get("external"), any(false))
	expect(t, num(cloned.get("size_mb")), 512)
	e.reconcile()
	if got := e.driver.volume(cloneID); got.GetCloneOf() != smallExt || got.GetCloneOfClaim() != "pvc-template" {
		t.Fatalf("clone VolumeSpec = %+v, want CloneOf=%s CloneOfClaim=pvc-template", got, smallExt)
	}

	// Deleting an external volume removes the DB row immediately with ZERO driver.Delete calls.
	expect(t, e.DELETE("/v1/volumes/"+smallExt, root).status, http.StatusNoContent)
	e.reconcile()
	expect(t, e.GET("/v1/volumes/"+smallExt, root).status, http.StatusNotFound)
	if slices.Contains(e.driver.volumeDeletes(), smallExt) {
		t.Fatalf("driver.DeleteVolume was called on external volume %s!", smallExt)
	}

	// Team deletion (storage.release) also removes an adopted external volume row with ZERO driver.Delete calls.
	tmpTeam := e.team(alice, "disposable", nil)
	tmpExt := e.POST("/v1/volumes", root, map[string]any{
		"name": "team-ext", "team_id": tmpTeam, "worker_id": localWorker,
		"external_claim": "pvc-disposable-ext", "shared": true,
	})
	expect(t, tmpExt.status, http.StatusCreated, tmpExt.body)
	tmpExtID := tmpExt.get("id").(string)
	e.reconcile()
	expect(t, e.DELETE("/v1/teams/"+tmpTeam, alice).status, http.StatusNoContent)
	e.reconcile()
	expect(t, e.GET("/v1/volumes/"+tmpExtID, root).status, http.StatusNotFound)
	if slices.Contains(e.driver.volumeDeletes(), tmpExtID) {
		t.Fatalf("driver.DeleteVolume was called on external volume %s during team release!", tmpExtID)
	}
}

// Per-workspace Mount.SubPath allows mounting multiple subdirectories of a
// shared RWX volume into one workspace while enforcing strict privilege checks
// so callers cannot alter sub_path to bypass authorization.
func TestWorkspaces_MountSubPathAndPrivilegeFence(t *testing.T) {
	e := setup(t)
	cfg := worker.DefaultConfig()
	cfg.VolumeClasses = append(cfg.VolumeClasses, worker.VolumeClass{Name: "nfs", StorageClass: "nfs", Shared: true})
	e.configure("worker", cfg)

	alice, bob, template := e.alice(), e.user("bob"), e.template()
	lab := e.team(alice, "lab", map[string]string{"bob": "member"})

	// Create a shared RWX volume, a non-shared RWO volume, and a clone-shared volume.
	sharedVol := e.POST("/v1/volumes", alice, map[string]any{
		"name": "course-rwx", "size_mb": 1024, "class": "nfs", "team_id": lab,
	})
	expect(t, sharedVol.status, http.StatusCreated, sharedVol.body)
	sharedID := sharedVol.get("id").(string)

	rwoVol := e.POST("/v1/volumes", alice, map[string]any{
		"name": "scratch-rwo", "size_mb": 512, "team_id": lab,
	})
	expect(t, rwoVol.status, http.StatusCreated, rwoVol.body)
	rwoID := rwoVol.get("id").(string)

	cloneSrc := e.POST("/v1/volumes", alice, map[string]any{
		"name": "starter-clone", "size_mb": 512, "class": "nfs", "team_id": lab, "worker_id": e.local.String(),
	})
	expect(t, cloneSrc.status, http.StatusCreated, cloneSrc.body)
	cloneSrcID := cloneSrc.get("id").(string)
	e.reconcile()
	expect(t, e.PUT("/v1/volumes/"+cloneSrcID+"/shares/"+lab, alice, map[string]any{"access": "clone"}).status, http.StatusOK)

	// 1. Same workspace mounts the same shared RWX volume at two distinct mount_paths
	// with different sub_paths on creation (even while the volume is initially unbound).
	teacherWS := e.workspace(alice, template, map[string]any{
		"name":    "teacher-review",
		"team_id": lab,
		"volumes": []any{
			map[string]any{"volume_id": sharedID, "mount_path": "/work/lab1", "sub_path": "cs101/lab1"},
			map[string]any{"volume_id": sharedID, "mount_path": "/work/shared", "sub_path": "cs101/shared", "read_only": true},
		},
	})
	teacherWSID := teacherWS["id"].(string)
	e.reconcile()

	// Volume detail lists both mounts with their sub_paths.
	volOut := e.GET("/v1/volumes/"+sharedID, alice)
	expect(t, volOut.status, http.StatusOK, volOut.body)
	volMounts := volOut.get("mounts").([]any)
	if len(volMounts) != 2 {
		t.Fatalf("expected 2 mounts on shared volume, got %d (%v)", len(volMounts), volOut.body)
	}
	subPathsByPath := map[string]string{}
	for _, raw := range volMounts {
		m := raw.(map[string]any)
		sp, _ := m["sub_path"].(string)
		subPathsByPath[m["mount_path"].(string)] = sp
	}
	if subPathsByPath["/work/lab1"] != "cs101/lab1" || subPathsByPath["/work/shared"] != "cs101/shared" {
		t.Fatalf("GET /v1/volumes mounts sub_paths = %v", subPathsByPath)
	}

	// Reconciled WorkspaceSpec carries both Mount.SubPath entries.
	spec := e.driver.workspace(teacherWSID)
	specSubPaths := map[string]string{}
	for _, m := range spec.GetMounts() {
		if m.GetVolumeId() == sharedID {
			specSubPaths[m.GetPath()] = m.GetSubPath()
		}
	}
	if specSubPaths["/work/lab1"] != "cs101/lab1" || specSubPaths["/work/shared"] != "cs101/shared" {
		t.Fatalf("driver WorkspaceSpec mounts = %v", specSubPaths)
	}

	// 2. Malicious sub_path, duplicate mount_path, duplicate RWO volume, and clone + sub_path are rejected.
	for _, bad := range []string{"/etc", "../sibling", "a/../b", `a\b`, "a,ro", "a b"} {
		resp := e.POST("/v1/workspaces", alice, map[string]any{
			"name": "bad-subpath", "template_id": template, "team_id": lab, "start": false,
			"volumes": []any{map[string]any{"volume_id": sharedID, "mount_path": "/data", "sub_path": bad}},
		})
		expect(t, resp.status, http.StatusUnprocessableEntity, resp.body)
	}
	dupPath := e.POST("/v1/workspaces", alice, map[string]any{
		"name": "dup-path", "template_id": template, "team_id": lab, "start": false,
		"volumes": []any{
			map[string]any{"volume_id": sharedID, "mount_path": "/data", "sub_path": "a"},
			map[string]any{"volume_id": sharedID, "mount_path": "/data", "sub_path": "b"},
		},
	})
	expect(t, dupPath.status, http.StatusConflict, dupPath.body)
	expect(t, dupPath.get("code"), any("mount_path_taken"), dupPath.body)

	dupRWO := e.POST("/v1/workspaces", alice, map[string]any{
		"name": "dup-rwo", "template_id": template, "team_id": lab, "start": false,
		"volumes": []any{
			map[string]any{"volume_id": rwoID, "mount_path": "/rwo1", "sub_path": "a"},
			map[string]any{"volume_id": rwoID, "mount_path": "/rwo2", "sub_path": "b"},
		},
	})
	expect(t, dupRWO.status, http.StatusUnprocessableEntity, dupRWO.body)

	cloneWithSub := e.POST("/v1/workspaces", bob, map[string]any{
		"name": "clone-sub", "template_id": template, "team_id": lab, "start": false,
		"volumes": []any{map[string]any{"volume_id": cloneSrcID, "mount_path": "/starter", "sub_path": "sub"}},
	})
	expect(t, cloneWithSub.status, http.StatusUnprocessableEntity, cloneWithSub.body)

	// 3. P0 Security Fence: admin mounts private shared volume with student-scoped sub_path
	// into student Bob's workspace (NOT shared with Bob). Bob MUST NOT be able to widen
	// sub_path to "" or another student's directory, nor escalate a sibling RO sub_path to RW.
	bobWS := e.workspace(bob, template, map[string]any{"name": "student-42", "team_id": lab, "start": false})
	bobWSID := bobWS["id"].(string)
	adminMount := e.PUT("/v1/workspaces/"+bobWSID+"/mounts", alice, map[string]any{
		"mounts": []any{
			map[string]any{"volume_id": sharedID, "mount_path": "/work", "sub_path": "cs101/lab1/stu42", "read_only": false},
			map[string]any{"volume_id": sharedID, "mount_path": "/ref", "sub_path": "cs101/shared", "read_only": true},
		},
	})
	expect(t, adminMount.status, http.StatusOK, adminMount.body)

	// Attempting to widen sub_path to "" (PVC root) or sibling "stu99" must fail with 403.
	escapeRoot := e.PUT("/v1/workspaces/"+bobWSID+"/mounts", bob, map[string]any{
		"mounts": []any{
			map[string]any{"volume_id": sharedID, "mount_path": "/work", "sub_path": "", "read_only": false},
		},
	})
	expect(t, escapeRoot.status, http.StatusForbidden, escapeRoot.body)

	escapeSibling := e.PUT("/v1/workspaces/"+bobWSID+"/mounts", bob, map[string]any{
		"mounts": []any{
			map[string]any{"volume_id": sharedID, "mount_path": "/work", "sub_path": "cs101/lab1/stu99", "read_only": false},
		},
	})
	expect(t, escapeSibling.status, http.StatusForbidden, escapeSibling.body)

	// Attempting to flip /ref (cs101/shared, read_only=true) to read_only=false while
	// holding /work (cs101/lab1/stu42, read_only=false) on the SAME volume must fail with 403.
	escalateRO := e.PUT("/v1/workspaces/"+bobWSID+"/mounts", bob, map[string]any{
		"mounts": []any{
			map[string]any{"volume_id": sharedID, "mount_path": "/work", "sub_path": "cs101/lab1/stu42", "read_only": false},
			map[string]any{"volume_id": sharedID, "mount_path": "/ref", "sub_path": "cs101/shared", "read_only": false},
		},
	})
	expect(t, escalateRO.status, http.StatusForbidden, escalateRO.body)

	// Keeping the exact same sub_path (or narrowing RW -> RO) while relocating mount_path is allowed.
	relocate := e.PUT("/v1/workspaces/"+bobWSID+"/mounts", bob, map[string]any{
		"mounts": []any{
			map[string]any{"volume_id": sharedID, "mount_path": "/lab", "sub_path": "cs101/lab1/stu42", "read_only": true},
			map[string]any{"volume_id": sharedID, "mount_path": "/ref", "sub_path": "cs101/shared", "read_only": true},
		},
	})
	expect(t, relocate.status, http.StatusOK, relocate.body)

	// 4. Editing sub_path and detaching ONE of two mounts on a running workspace both trigger restart.
	editSub := e.PUT("/v1/workspaces/"+teacherWSID+"/mounts", alice, map[string]any{
		"mounts": []any{
			map[string]any{"volume_id": sharedID, "mount_path": "/work/lab1", "sub_path": "cs101/lab2"},
			map[string]any{"volume_id": sharedID, "mount_path": "/work/shared", "sub_path": "cs101/shared", "read_only": true},
		},
	})
	expect(t, editSub.status, http.StatusOK, editSub.body)
	expect(t, e.GET("/v1/workspaces/"+teacherWSID, alice).get("phase"), any("starting"))
	e.reconcile()
	expect(t, e.GET("/v1/workspaces/"+teacherWSID, alice).get("phase"), any("running"))

	dropOne := e.PUT("/v1/workspaces/"+teacherWSID+"/mounts", alice, map[string]any{
		"mounts": []any{
			map[string]any{"volume_id": sharedID, "mount_path": "/work/lab1", "sub_path": "cs101/lab2"},
		},
	})
	expect(t, dropOne.status, http.StatusOK, dropOne.body)
	expect(t, e.GET("/v1/workspaces/"+teacherWSID, alice).get("phase"), any("starting"))
	e.reconcile()

	// 5. Deleting a workspace (Leave) cleans up all multi-row mounts for that workspace.
	expect(t, e.DELETE("/v1/workspaces/"+bobWSID, bob).status, http.StatusNoContent)
	expect(t, e.DELETE("/v1/workspaces/"+teacherWSID, alice).status, http.StatusNoContent)
	e.reconcile()
	expect(t, len(e.GET("/v1/volumes/"+sharedID, alice).get("mounts").([]any)), 0)
}

// PATCH /v1/workspaces/{id} with mounts updates settings and volume mounts in a
// single transaction, triggering one converge/generation bump on success and
// rolling back all settings, SSH keys, volume bindings, and mounts on failure.
func TestWorkspaces_AtomicUpdateWithMounts(t *testing.T) {
	e := setup(t)
	cfg := worker.DefaultConfig()
	cfg.VolumeClasses = append(cfg.VolumeClasses, worker.VolumeClass{Name: "nfs", StorageClass: "nfs", Shared: true})
	e.configure("worker", cfg)

	root, alice, bob, tmpl := e.admin(), e.alice(), e.user("bob"), e.template()
	lab := e.team(alice, "lab", map[string]string{"bob": "member"})
	expect(t, e.PATCH("/v1/teams/"+lab, root, map[string]any{
		"quota": map[string]any{"workspaces": 5, "cpu_m": 4000, "memory_mb": 8192, "storage_mb": 102400},
	}).status, http.StatusOK)

	sharedVol := e.POST("/v1/volumes", alice, map[string]any{
		"name": "lab-shared", "size_mb": 1024, "class": "nfs", "team_id": lab,
	})
	expect(t, sharedVol.status, http.StatusCreated, sharedVol.body)
	sharedID := sharedVol.get("id").(string)

	unboundVol := e.POST("/v1/volumes", alice, map[string]any{
		"name": "lab-unbound", "size_mb": 512, "team_id": lab,
	})
	expect(t, unboundVol.status, http.StatusCreated, unboundVol.body)
	unboundID := unboundVol.get("id").(string)

	ws := e.workspace(alice, tmpl, map[string]any{"name": "dev-orig", "team_id": lab, "cpu_m": 1000})
	wsID := ws["id"].(string)
	e.reconcile()
	expect(t, e.GET("/v1/workspaces/"+wsID, alice).get("phase"), any("running"))

	vols := e.GET("/v1/volumes?workspace_id="+wsID+"&all=true", alice)
	expect(t, vols.status, http.StatusOK, vols.body)
	homeVol := vols.get("items", 0).(map[string]any)
	homeID := homeVol["id"].(string)
	homePath := homeVol["mounts"].([]any)[0].(map[string]any)["mount_path"].(string)

	// 1. Atomic success: settings + ssh_keys + mounts in one PATCH produce one generation bump and both audits.
	const sshKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl"
	var genBefore, cfgRevBefore int64
	e.scan(&genBefore, "SELECT generation FROM workspaces WHERE id = $1", wsID)
	e.scan(&cfgRevBefore, "SELECT config_revision FROM workspaces WHERE id = $1", wsID)

	initialMounts := []any{
		map[string]any{"volume_id": homeID, "mount_path": homePath},
		map[string]any{"volume_id": sharedID, "mount_path": "/data", "sub_path": "team/a", "read_only": true},
	}
	updated := e.PATCH("/v1/workspaces/"+wsID, alice, map[string]any{
		"name":     "dev-atomic",
		"cpu_m":    2000,
		"ssh_keys": []string{sshKey},
		"mounts":   initialMounts,
	})
	expect(t, updated.status, http.StatusOK, updated.body)
	expect(t, updated.get("name"), any("dev-atomic"))
	expect(t, num(updated.get("cpu_m")), 2000)
	expect(t, updated.get("phase"), any("starting"))
	expect(t, updated.get("ssh_keys", 0), any(sshKey))

	var genAfter, cfgRevAfter int64
	e.scan(&genAfter, "SELECT generation FROM workspaces WHERE id = $1", wsID)
	e.scan(&cfgRevAfter, "SELECT config_revision FROM workspaces WHERE id = $1", wsID)
	expect(t, genAfter, genBefore+1)
	if cfgRevAfter <= cfgRevBefore {
		t.Fatalf("expected config_revision > %d after ssh_keys change, got %d", cfgRevBefore, cfgRevAfter)
	}

	updateAudit := e.GET("/v1/audit?action=workspace.update", root)
	expect(t, updateAudit.status, http.StatusOK, updateAudit.body)
	fields := updateAudit.get("items", 0, "detail", "fields").([]any)
	if !slices.Contains(fields, any("mounts")) {
		t.Fatalf("workspace.update audit fields = %v, want mounts included", fields)
	}
	attachAudit := e.GET("/v1/audit?action=workspace.attach", root)
	expect(t, attachAudit.status, http.StatusOK, attachAudit.body)
	expect(t, attachAudit.get("items", 0, "detail", "volume"), any(sharedID))
	expect(t, attachAudit.get("items", 0, "detail", "sub_path"), any("team/a"))
	expect(t, attachAudit.get("items", 0, "detail", "read_only"), any(true))

	e.reconcile()
	expect(t, e.GET("/v1/workspaces/"+wsID, alice).get("phase"), any("running"))
	spec := e.driver.workspace(wsID)
	expect(t, int64(spec.GetCpuM()), 2000)
	foundData := false
	for _, m := range spec.GetMounts() {
		if m.GetVolumeId() == sharedID && m.GetPath() == "/data" && m.GetSubPath() == "team/a" && m.GetReadOnly() {
			foundData = true
		}
	}
	if !foundData {
		t.Fatalf("driver spec missing reconciled mount /data: %v", spec.GetMounts())
	}

	// 2. Sending unchanged mounts with a metadata-only PATCH does not restart a running workspace.
	var genSteady int64
	e.scan(&genSteady, "SELECT generation FROM workspaces WHERE id = $1", wsID)
	renamed := e.PATCH("/v1/workspaces/"+wsID, alice, map[string]any{
		"name":   "dev-renamed",
		"mounts": initialMounts,
	})
	expect(t, renamed.status, http.StatusOK, renamed.body)
	expect(t, renamed.get("phase"), any("running"))
	e.scan(&genAfter, "SELECT generation FROM workspaces WHERE id = $1", wsID)
	expect(t, genAfter, genSteady)

	// 3. Atomic rollback on mount conflict (409 mount_path_taken): name, cpu_m, ssh_keys, generation, and audit all roll back.
	e.scan(&genBefore, "SELECT generation FROM workspaces WHERE id = $1", wsID)
	e.scan(&cfgRevBefore, "SELECT config_revision FROM workspaces WHERE id = $1", wsID)
	auditBefore := e.audited()
	conflict := e.PATCH("/v1/workspaces/"+wsID, alice, map[string]any{
		"name":     "should-rollback",
		"cpu_m":    3000,
		"ssh_keys": []string{},
		"mounts": []any{
			map[string]any{"volume_id": homeID, "mount_path": "/dup"},
			map[string]any{"volume_id": sharedID, "mount_path": "/dup"},
		},
	})
	expect(t, conflict.status, http.StatusConflict, conflict.body)
	expect(t, conflict.get("code"), any("mount_path_taken"))
	afterConflict := e.GET("/v1/workspaces/"+wsID, alice)
	expect(t, afterConflict.get("name"), any("dev-renamed"))
	expect(t, num(afterConflict.get("cpu_m")), 2000)
	expect(t, len(afterConflict.get("ssh_keys").([]any)), 1)
	expect(t, afterConflict.get("phase"), any("running"))
	e.scan(&genAfter, "SELECT generation FROM workspaces WHERE id = $1", wsID)
	e.scan(&cfgRevAfter, "SELECT config_revision FROM workspaces WHERE id = $1", wsID)
	expect(t, genAfter, genBefore)
	expect(t, cfgRevAfter, cfgRevBefore)
	expect(t, e.audited(), auditBefore)

	// 4. Atomic rollback when Remount succeeds (binding an unbound volume) but quota admission fails (422).
	auditBefore = e.audited()
	overQuota := e.PATCH("/v1/workspaces/"+wsID, alice, map[string]any{
		"name":  "over-quota",
		"cpu_m": 9000,
		"mounts": append(slices.Clone(initialMounts),
			map[string]any{"volume_id": unboundID, "mount_path": "/scratch"}),
	})
	expect(t, overQuota.status, http.StatusUnprocessableEntity, overQuota.body)
	expect(t, overQuota.get("code"), any("quota_exceeded.cpu_m"))
	unboundAfter := e.GET("/v1/volumes/"+unboundID, alice)
	expect(t, unboundAfter.get("worker_id"), any(nil))
	expect(t, len(unboundAfter.get("mounts").([]any)), 0)
	afterQuota := e.GET("/v1/workspaces/"+wsID, alice)
	expect(t, afterQuota.get("name"), any("dev-renamed"))
	expect(t, num(afterQuota.get("cpu_m")), 2000)
	expect(t, e.audited(), auditBefore)

	// 5. Security fence (403): non-owner member cannot widen sub_path or flip RO -> RW via PATCH,
	// and accompanying name/cpu_m/ssh_keys changes roll back completely.
	bobWS := e.workspace(bob, tmpl, map[string]any{"name": "bob-orig", "team_id": lab, "cpu_m": 1000, "start": false})
	bobWSID := bobWS["id"].(string)
	expect(t, e.PUT("/v1/workspaces/"+bobWSID+"/mounts", alice, map[string]any{
		"mounts": []any{
			map[string]any{"volume_id": sharedID, "mount_path": "/work", "sub_path": "stu/bob", "read_only": true},
		},
	}).status, http.StatusOK)

	var bobGenBefore int64
	e.scan(&bobGenBefore, "SELECT generation FROM workspaces WHERE id = $1", bobWSID)
	auditBefore = e.audited()
	for _, attempt := range []map[string]any{
		{"volume_id": sharedID, "mount_path": "/work", "sub_path": "", "read_only": true},
		{"volume_id": sharedID, "mount_path": "/work", "sub_path": "stu/bob", "read_only": false},
	} {
		esc := e.PATCH("/v1/workspaces/"+bobWSID, bob, map[string]any{
			"name":     "bob-pwned",
			"cpu_m":    1500,
			"ssh_keys": []string{sshKey},
			"mounts":   []any{attempt},
		})
		expect(t, esc.status, http.StatusForbidden, esc.body)
	}
	bobAfter := e.GET("/v1/workspaces/"+bobWSID, bob)
	expect(t, bobAfter.get("name"), any("bob-orig"))
	expect(t, num(bobAfter.get("cpu_m")), 1000)
	expect(t, len(bobAfter.get("ssh_keys").([]any)), 0)
	var bobGenAfter int64
	e.scan(&bobGenAfter, "SELECT generation FROM workspaces WHERE id = $1", bobWSID)
	expect(t, bobGenAfter, bobGenBefore)
	expect(t, e.audited(), auditBefore)

	// 6. Atomic rollback when worker lacks mount.sub_path.v1 (422 worker_outdated):
	// Offers checks the new mount features together with settings and rolls back both.
	remote := e.enroll("atomic-old", "ws.atomic-old.example.org")
	remote.stop()
	downgraded := &fakeCluster{FakeDriver: fakeDriver(), features: slices.Clone(worker.Baseline)}
	_, stopDown := e.runAgent(remote.token, "atomic-old", "ws.atomic-old.example.org", downgraded)
	defer stopDown()
	e.eventually("downgraded agent drops mount.sub_path.v1", func() bool {
		return !e.fleet.Registry.HasFeature(mustUUID(t, remote.id), worker.Workspace, worker.MountSubPath)
	})
	oldVol := e.POST("/v1/volumes", alice, map[string]any{
		"name": "old-shared", "size_mb": 512, "class": "nfs", "team_id": lab, "worker_id": remote.id,
	})
	expect(t, oldVol.status, http.StatusCreated, oldVol.body)
	oldVolID := oldVol.get("id").(string)
	oldWS := e.workspace(alice, tmpl, map[string]any{
		"name": "old-orig", "team_id": lab, "cpu_m": 1000, "start": false, "worker_id": remote.id,
	})
	oldWSID := oldWS["id"].(string)
	var oldGenBefore int64
	e.scan(&oldGenBefore, "SELECT generation FROM workspaces WHERE id = $1", oldWSID)
	auditBefore = e.audited()
	outdated := e.PATCH("/v1/workspaces/"+oldWSID, alice, map[string]any{
		"name":  "old-changed",
		"cpu_m": 1500,
		"mounts": []any{
			map[string]any{"volume_id": oldVolID, "mount_path": "/sub", "sub_path": "course/a"},
		},
	})
	expect(t, outdated.status, http.StatusUnprocessableEntity, outdated.body)
	expect(t, outdated.get("code"), any("worker_outdated"))
	oldAfter := e.GET("/v1/workspaces/"+oldWSID, alice)
	expect(t, oldAfter.get("name"), any("old-orig"))
	expect(t, num(oldAfter.get("cpu_m")), 1000)
	expect(t, len(e.GET("/v1/volumes/"+oldVolID, alice).get("mounts").([]any)), 0)
	var oldGenAfter int64
	e.scan(&oldGenAfter, "SELECT generation FROM workspaces WHERE id = $1", oldWSID)
	expect(t, oldGenAfter, oldGenBefore)
	expect(t, e.audited(), auditBefore)
}
