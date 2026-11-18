package tests

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/idekube-project/idekube-platform/backend/modules/team"
	workers "github.com/idekube-project/idekube-platform/backend/modules/worker"
	"github.com/idekube-project/idekube-platform/backend/worker"
)

// tiers offers two device classes, a cheap and a dear one.
func (e *env) tiers() {
	e.t.Helper()
	cfg := worker.DefaultConfig()
	cfg.Accelerators = []worker.AcceleratorClass{
		{Name: "t4", Title: "T4", Resource: "nvidia.com/gpu"},
		{Name: "a100", Title: "A100", Resource: "nvidia.com/gpu"},
	}
	workers.Defaults.Set(cfg)
	e.t.Cleanup(func() { workers.Defaults.Set(worker.DefaultConfig()) })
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

func TestDevicesAreChargedAndCappedByTier(t *testing.T) {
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
	prices := e.GET("/v1/meta", nil).get("prices")
	expect(t, dig(prices, "gpu:a100").(json.Number).String(), "10")
}

func TestARunningWorkspaceChangesItsDevicesAndSharedMemory(t *testing.T) {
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

func TestVolumesComeInClassesOffered(t *testing.T) {
	e := setup(t)
	cfg := worker.DefaultConfig()
	cfg.VolumeClasses = append(cfg.VolumeClasses, worker.VolumeClass{Name: "archive", StorageClass: "hdd"})
	workers.Defaults.Set(cfg)
	t.Cleanup(func() { workers.Defaults.Set(worker.DefaultConfig()) })
	alice := e.alice()

	plain := e.POST("/v1/volumes", alice, map[string]any{"name": "data", "size_mb": 1024})
	expect(t, plain.get("class").(string), "standard")
	expect(t, e.POST("/v1/volumes", alice, map[string]any{"name": "x", "size_mb": 1024, "class": "gold"}).get("code").(string),
		"worker_unoffered")
	cold := e.POST("/v1/volumes", alice, map[string]any{"name": "cold", "size_mb": 1024, "class": "archive"})
	expect(t, cold.status, http.StatusCreated, cold.body)
	coldID := cold.get("id").(string)
	expect(t, e.PATCH("/v1/volumes/"+coldID, alice, map[string]any{"size_mb": 2048}).get("code").(string), "volume_fixed_size")
	e.reconcile()
	expect(t, e.driver.volume(coldID).GetClass(), "archive")
	meta := e.GET("/v1/meta", nil)
	expect(t, meta.get("volume_classes", 1, "name").(string), "archive")
	expect(t, meta.get("volume_classes", 1, "expandable").(bool), false)
}

func TestAWorkspaceMountsVolumesFromTheStart(t *testing.T) {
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

func TestAStoppedWorkspaceFollowsTheTiersItsTemplateNowOffers(t *testing.T) {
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
