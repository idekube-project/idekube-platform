package tests

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/worker"
	"github.com/idekube-project/idekube-platform/backend/worker/agent"
	"github.com/idekube-project/idekube-platform/backend/worker/gateway"
	"github.com/idekube-project/idekube-platform/backend/worker/link"
)

// fakeExternalPVC simulates a pre-existing unmanaged PVC in a fakeCluster.
type fakeExternalPVC struct {
	phase      workerv1.Phase
	capacityMB uint64
	shared     bool
	managed    bool
}

// fakeCluster is a worker's cluster behind a real agent and a real link.
type fakeCluster struct {
	// What it lists besides its kinds; nil lists what this release does.
	features []worker.Feature
	*FakeDriver
	mu       sync.Mutex
	memory   worker.Memory
	settings *worker.Config
	notify   func(...*workerv1.Object)
	routes   []gateway.Route
	sidecars []worker.SidecarTarget
	// What agents of other workers made, by worker.
	strangers map[string]uint32
	// What it reports of its nodes; nil for a roomy cluster.
	inventory *workerv1.Inventory
	// What its workspaces use, sampled.
	usage *workerv1.Usage
	// Registered external volumes synced from the control plane (claim -> entry).
	watchedExt map[string]worker.ExternalVolume
	// Simulated unmanaged external PVCs; when non-nil, external Apply/Statuses
	// evaluate strictly read-only against this map.
	extPVCs map[string]fakeExternalPVC
	// Incremented by Inventory(), which runs right after each initial snapshot completes.
	inventoryReports atomic.Int32
}

func (f *fakeCluster) Routines() []worker.Routine { return nil }

func (f *fakeCluster) TransferDigest(string) (string, string) { return "", "" }

func (f *fakeCluster) Usage(context.Context) (*workerv1.Usage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.usage == nil {
		return &workerv1.Usage{}, nil
	}
	return f.usage, nil
}

func (f *fakeCluster) Strangers(context.Context) (map[string]uint32, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.strangers, nil
}

func (f *fakeCluster) Sidecars() ([]worker.SidecarTarget, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.sidecars, nil
}

// sidecarRuns makes a workspace's sidecar known to the agent, as its
// informers would once it runs.
func (f *fakeCluster) sidecarRuns(target worker.SidecarTarget) {
	f.mu.Lock()
	f.sidecars = append(f.sidecars, target)
	notify := f.notify
	f.mu.Unlock()
	notify(worker.Ref(worker.Workspace, target.Workspace))
}

func (f *fakeCluster) Configure(cfg worker.Config) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.settings = &cfg
}

func (f *fakeCluster) config() *worker.Config {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.settings
}

func (f *fakeCluster) WatchExternalVolumes(volumes []worker.ExternalVolume) {
	f.mu.Lock()
	prev := f.watchedExt
	next := make(map[string]worker.ExternalVolume, len(volumes))
	for _, v := range volumes {
		next[v.Claim] = v
	}
	f.watchedExt = next
	notify := f.notify
	var present []*workerv1.Object
	if f.extPVCs != nil && notify != nil {
		for claim, entry := range next {
			if old, ok := prev[claim]; ok && old == entry {
				continue
			}
			if _, exists := f.extPVCs[claim]; exists {
				present = append(present, worker.Ref(worker.Volume, entry.ID))
			}
		}
	}
	f.mu.Unlock()
	if len(present) > 0 {
		notify(present...)
	}
}

func (f *fakeCluster) observeExternalLocked(claim string, shared, existing bool) *workerv1.Observation {
	pvc, ok := f.extPVCs[claim]
	if !ok {
		if existing {
			return worker.Seen(workerv1.Phase_PHASE_ABSENT, fmt.Sprintf("external PVC %q is missing from underlying storage", claim))
		}
		return worker.Seen(workerv1.Phase_PHASE_FAILED, fmt.Sprintf("external PVC %q was not found in workspace namespace", claim))
	}
	if pvc.managed {
		return worker.Seen(workerv1.Phase_PHASE_FAILED, fmt.Sprintf("PVC %q is already managed by IDEKube and cannot be adopted as external", claim))
	}
	if shared && !pvc.shared {
		return worker.Seen(workerv1.Phase_PHASE_FAILED, fmt.Sprintf("external PVC %q does not have ReadWriteMany access mode", claim))
	}
	return &workerv1.Observation{Phase: pvc.phase, CapacityMb: pvc.capacityMB}
}

func (f *fakeCluster) Apply(ctx context.Context, apply *workerv1.Apply) (*workerv1.Observation, error) {
	if vol := apply.GetVolume(); vol != nil && vol.GetExternalClaim() != "" {
		f.mu.Lock()
		simulated := f.extPVCs != nil
		var seen *workerv1.Observation
		if simulated {
			seen = f.observeExternalLocked(vol.ExternalClaim, vol.Shared, vol.Existing)
		}
		f.mu.Unlock()
		if simulated {
			return seen, nil
		}
	}
	return f.FakeDriver.Apply(ctx, apply)
}

func (f *fakeCluster) setExternalPVC(claim string, pvc fakeExternalPVC) {
	f.mu.Lock()
	if f.extPVCs == nil {
		f.extPVCs = map[string]fakeExternalPVC{}
	}
	f.extPVCs[claim] = pvc
	entry, watched := f.watchedExt[claim]
	notify := f.notify
	f.mu.Unlock()
	if watched && notify != nil {
		notify(worker.Ref(worker.Volume, entry.ID))
	}
}

func (f *fakeCluster) deleteExternalPVC(claim string) {
	f.mu.Lock()
	delete(f.extPVCs, claim)
	entry, watched := f.watchedExt[claim]
	notify := f.notify
	f.mu.Unlock()
	if watched && notify != nil {
		notify(worker.Ref(worker.Volume, entry.ID))
	}
}

func (f *fakeCluster) watchedExternalClaims() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, 0, len(f.watchedExt))
	for claim := range f.watchedExt {
		out = append(out, claim)
	}
	slices.Sort(out)
	return out
}

func (f *fakeCluster) Watch(ctx context.Context, changed func(...*workerv1.Object)) error {
	f.mu.Lock()
	f.notify = changed
	f.mu.Unlock()
	<-ctx.Done()
	f.mu.Lock()
	f.notify = nil
	f.mu.Unlock()
	return nil
}

// change reports, as an informer would, that a workspace's objects changed.
func (f *fakeCluster) change(id string) {
	f.mu.Lock()
	notify := f.notify
	f.mu.Unlock()
	notify(worker.Ref(worker.Workspace, id))
}

func (f *fakeCluster) Identify(string) {}

func (f *fakeCluster) Rollout(context.Context) (worker.Rollout, error) {
	return worker.Rollout{}, worker.ErrNoSelfUpgrade
}

func (f *fakeCluster) RollOut(context.Context, string) error { return worker.ErrNoSelfUpgrade }

// Lead: one agent per fake cluster, which leads.
func (f *fakeCluster) Lead(ctx context.Context, _ string, _ func() bool, leading func(bool)) {
	leading(true)
	<-ctx.Done()
}

func (f *fakeCluster) Recall(context.Context) (worker.Memory, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.memory, nil
}

func (f *fakeCluster) Remember(_ context.Context, m worker.Memory) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.memory = m
	return nil
}

func (f *fakeCluster) kept() worker.Memory {
	m, _ := f.Recall(context.Background())
	return m
}

// Statuses are what the fake holds: the workspaces it runs and the volumes,
// all ready, of the generation they were last applied from.
func (f *fakeCluster) Statuses() ([]*workerv1.ObjectStatus, error) {
	f.FakeDriver.mu.Lock()
	defer f.FakeDriver.mu.Unlock()
	var out []*workerv1.ObjectStatus
	for id, spec := range f.workspaces {
		if spec.Running {
			out = append(out, &workerv1.ObjectStatus{
				Object: worker.Ref(worker.Workspace, id), Generation: f.generations[id], Phase: workerv1.Phase_PHASE_READY,
			})
		}
	}
	for id, spec := range f.volumes {
		if spec.GetExternalClaim() != "" {
			continue
		}
		out = append(out, &workerv1.ObjectStatus{
			Object: worker.Ref(worker.Volume, id), Generation: f.generations[id], Phase: workerv1.Phase_PHASE_READY,
		})
	}
	f.mu.Lock()
	if f.extPVCs != nil {
		for claim, ext := range f.watchedExt {
			if _, ok := f.extPVCs[claim]; !ok {
				continue
			}
			seen := f.observeExternalLocked(claim, ext.Shared, false)
			out = append(out, &workerv1.ObjectStatus{
				Object:     worker.Ref(worker.Volume, ext.ID),
				Phase:      seen.Phase,
				CapacityMb: seen.CapacityMb,
				External:   true,
			})
		}
	}
	f.mu.Unlock()
	return out, nil
}

// lose drops a workspace's objects, as someone removing them by hand would.
func (f *fakeCluster) lose(id string) {
	f.FakeDriver.mu.Lock()
	defer f.FakeDriver.mu.Unlock()
	delete(f.workspaces, id)
}

func (f *fakeCluster) applied() int {
	f.FakeDriver.mu.Lock()
	defer f.FakeDriver.mu.Unlock()
	return f.commands
}

func (f *fakeCluster) Kinds() []string { return []string{worker.Workspace, worker.Volume} }
func (f *fakeCluster) Features() []worker.Feature {
	if f.features != nil {
		return f.features
	}
	return features
}

// What the agents of this release do, as the fakes say.
var features = append(slices.Clone(worker.Baseline), worker.ExistingVolumes, worker.VolumeClones, worker.VolumeTransfers, worker.Bandwidth, worker.MultiAccelerator, worker.SidecarMTLS, worker.TaskRoot, worker.ExternalVolumes, worker.ExternalVolumeWatch, worker.AcceleratorSlices, worker.MountSubPath, worker.Meter)

// wipe drops all the fake holds, as a cluster made anew would.
func (f *fakeCluster) wipe() {
	f.FakeDriver.mu.Lock()
	clear(f.workspaces)
	clear(f.volumes)
	f.FakeDriver.mu.Unlock()
	f.mu.Lock()
	f.memory = worker.Memory{}
	f.mu.Unlock()
}

// loseVolume drops a volume's claim, as someone removing it by hand would.
func (f *fakeCluster) loseVolume(id string) {
	f.FakeDriver.mu.Lock()
	defer f.FakeDriver.mu.Unlock()
	delete(f.volumes, id)
}

func (f *fakeCluster) Inventory(context.Context) (*workerv1.Inventory, error) {
	f.inventoryReports.Add(1)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.inventory != nil {
		return proto.CloneOf(f.inventory), nil
	}
	return &workerv1.Inventory{CpuM: 16000, MemoryMb: 65536, LargestCpuM: 8000, LargestMemoryMb: 32768,
		Accelerators: map[string]uint32{"t4": 2}}, nil
}

func (f *fakeCluster) CheckNetwork(context.Context) *workerv1.NetworkPolicyCheck {
	return &workerv1.NetworkPolicyCheck{State: "enforced", CheckedAt: time.Now().Unix()}
}

func (f *fakeCluster) Routes() ([]gateway.Route, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.routes, nil
}

// enrolled is a worker with a real agent on a real link, and a fake cluster.
type enrolled struct {
	*fakeCluster
	agent *agent.Agent
	id    string
	token string
	stop  func()
}

// enroll creates a worker and runs an agent for it that serves domain, until
// the test ends or stop is called.
func (e *env) enroll(name, domain string) enrolled {
	e.t.Helper()
	created := e.POST("/v1/workers", e.admin(), map[string]any{"name": name})
	expect(e.t, created.status, http.StatusCreated, created.body)
	token := created.get("token").(string)
	a, stop := e.runAgent(token, name, domain, &fakeCluster{FakeDriver: fakeDriver()})
	return enrolled{fakeCluster: a.Cluster.(*fakeCluster), agent: a, id: created.get("worker", "id").(string), token: token, stop: stop}
}

// runAgent runs an agent with token on cluster until the test ends or stop
// is called.
func (e *env) runAgent(token, instance, domain string, cluster *fakeCluster) (*agent.Agent, func()) {
	e.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	initial := cluster.inventoryReports.Load()
	journal := agent.NewJournal(slog.Default().Handler())
	a := agent.New(agent.Options{
		URL: e.server.URL, Insecure: true, Token: token, Domain: domain, Scheme: "https",
		Version: "test", Instance: instance, Cluster: cluster, Log: slog.New(journal), Journal: journal,
	})
	go func() {
		defer close(done)
		a.Run(ctx)
	}()
	stop := sync.OnceFunc(func() {
		cancel()
		<-done
	})
	e.t.Cleanup(stop)
	e.eventually("the agent completes its initial snapshot", func() bool {
		return a.Connected() && cluster.config() != nil && cluster.inventoryReports.Load() > initial
	})
	return a, stop
}

func (e *env) eventually(what string, ok func() bool) {
	e.t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if ok() {
			return
		}
	}
	e.t.Fatalf("timed out waiting until %s", what)
}

func mustUUID(t *testing.T, s string) uuid.UUID {
	t.Helper()
	id, err := uuid.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func (e *env) worker(id string) response {
	e.t.Helper()
	return e.GET("/v1/workers/"+id, e.admin())
}

func TestWorkers_EnrolledAgentRunsWorkspacesOverLink(t *testing.T) {
	e := setup(t)
	alice := e.alice()
	template := e.template()
	remote := e.enroll("remote", "ws.remote.example.org")
	cluster, id := remote.fakeCluster, remote.id

	seen := e.worker(id)
	expect(t, seen.get("online").(bool), true)
	expect(t, seen.get("agent_version").(string), "test")
	expect(t, seen.get("domain").(string), "ws.remote.example.org")
	e.eventually("the inventory arrives", func() bool {
		return e.worker(id).get("inventory", "cpu_m") != nil && num(e.worker(id).get("inventory", "cpu_m")) == 16000
	})
	e.eventually("the check of network policies arrives", func() bool {
		check, ok := e.worker(id).get("inventory").(map[string]any)["network_policies"].(map[string]any)
		return ok && check["state"] == "enforced"
	})
	// Classes the cluster has none of are listed as none.
	expect(t, len(e.worker(id).get("inventory", "runtime_classes").([]any)), 0)

	// The local worker has never been heard from: the online one is preferred.
	ws := e.workspace(alice, template, nil)
	wsID := ws["id"].(string)
	expect(t, ws["worker"].(map[string]any)["name"].(string), "remote")
	expect(t, ws["url"].(string), "https://"+wsID+".ws.remote.example.org/")
	e.reconcile()
	expect(t, e.GET("/v1/workspaces/"+wsID, alice).get("phase").(string), "running")
	if cluster.workspace(wsID) == nil || e.driver.workspace(wsID) != nil {
		t.Fatal("the workspace ran elsewhere than on its worker")
	}
	expect(t, num(e.worker(id).get("running")), 1)

	// A change in the cluster makes the row due again, where it was parked.
	e.exec("UPDATE workspaces SET reconcile_at = now() + interval '1 hour' WHERE id = $1", wsID)
	cluster.change(wsID)
	e.eventually("the change is reported", func() bool {
		var due bool
		_ = e.app.Deps.Pool.QueryRow(e.ctx, "SELECT reconcile_at <= now() FROM workspaces WHERE id = $1", wsID).Scan(&due)
		return due
	})
}

func TestWorkers_RunsOnlyWhatIsPlacedOnIt(t *testing.T) {
	e := setup(t)
	alice, template := e.alice(), e.template()
	enrolled := e.enroll("remote", "ws.remote.example.org")
	remote, id, stop := enrolled.fakeCluster, enrolled.id, enrolled.stop
	// The local worker takes the next workspace once the remote one is cordoned.
	e.exec("UPDATE workers SET seen_at = now() WHERE name = 'local'")
	expect(t, e.PATCH("/v1/workers/"+id, e.admin(), map[string]any{"state": "cordoned"}).status, http.StatusOK)
	local := e.workspace(alice, template, nil)["id"].(string)
	expect(t, e.PATCH("/v1/workers/"+id, e.admin(), map[string]any{"state": "active"}).status, http.StatusOK)
	e.exec("UPDATE workers SET seen_at = NULL WHERE name = 'local'")
	there := e.workspace(alice, template, map[string]any{"name": "there"})["id"].(string)
	e.reconcile()
	if e.driver.workspace(local) == nil || remote.workspace(there) == nil || remote.workspace(local) != nil {
		t.Fatal("a workspace ran on a worker it was not placed on")
	}

	// A volume of the remote worker does not mount on a workspace of the local one.
	volume := e.POST("/v1/volumes", alice, map[string]any{"name": "data", "size_mb": 1024, "worker_id": id})
	expect(t, volume.status, http.StatusCreated, volume.body)
	attach := e.PUT("/v1/workspaces/"+local+"/mounts", alice,
		map[string]any{"mounts": []any{map[string]any{"volume_id": volume.get("id"), "mount_path": "/data"}}})
	expect(t, attach.get("code").(string), "volume_elsewhere", attach.body)

	// Once its agent is gone, nothing of the remote worker is acted on here...
	stop()
	e.eventually("the link closes", func() bool { return !slices.Contains(e.fleet.Registry.Held(worker.Workspace), mustUUID(t, id)) })
	expect(t, e.POST("/v1/workspaces/"+there+"/stop", alice, nil).status, http.StatusOK)
	e.reconcile()
	expect(t, e.GET("/v1/workspaces/"+there, alice).get("phase").(string), "stopping")
	expect(t, remote.workspace(there).Running, true)

	// ...and what should run there stops being charged for once it was silent for a while.
	expect(t, e.POST("/v1/workspaces/"+there+"/start", alice, nil).status, http.StatusOK)
	e.exec("UPDATE workspaces SET phase = 'running' WHERE id = $1", there)
	e.exec("UPDATE workers SET seen_at = now() - interval '10 minutes' WHERE id = $1", id)
	e.exec("UPDATE workers SET seen_at = now() WHERE name = 'local'")
	e.run("workspace.mark_unreachable")
	expect(t, e.GET("/v1/workspaces/"+there, alice).get("phase").(string), "unreachable")
	expect(t, e.GET("/v1/workspaces/"+local, alice).get("phase").(string), "running")
}

func TestWorkers_RemovedOnlyEmptyUnlessForced(t *testing.T) {
	e := setup(t)
	root, alice := e.admin(), e.alice()
	remote := e.enroll("remote", "ws.remote.example.org")
	id, stop := remote.id, remote.stop
	ws := e.workspace(alice, e.template(), nil)["id"].(string)
	stop()

	refused := e.DELETE("/v1/workers/"+id, root)
	expect(t, refused.get("code").(string), "worker_in_use", refused.body)
	expect(t, e.DELETE("/v1/workspaces/"+ws, alice).status, http.StatusNoContent)
	refused = e.DELETE("/v1/workers/"+id, root)
	expect(t, refused.get("code").(string), "worker_in_use", refused.body)
	expect(t, e.DELETE("/v1/workers/"+id+"?force=true", root).status, http.StatusNoContent)
	expect(t, e.GET("/v1/workspaces/"+ws, alice).status, http.StatusNotFound)
	expect(t, e.GET("/v1/volumes?q=dev", alice).get("total").(json.Number).String(), "0")
	audit := e.GET("/v1/audit?action=worker.delete", root)
	expect(t, audit.get("items", 0, "detail", "force").(bool), true)
}

func TestWorkers_RotatedTokenEndsOldLinks(t *testing.T) {
	e := setup(t)
	root := e.admin()
	enrolled := e.enroll("remote", "ws.remote.example.org")
	remote := mustUUID(t, enrolled.id)
	rotated := e.POST("/v1/workers/"+remote.String()+"/token", root, nil)
	expect(t, rotated.status, http.StatusOK, rotated.body)
	if !strings.HasPrefix(rotated.get("token").(string), "idkw_") {
		t.Fatalf("got %v", rotated.body)
	}
	// The old token keeps working for a while, the time to hand out the new one...
	e.exec("UPDATE workers SET seen_at = NULL WHERE id = $1", remote)
	_ = e.app.Deps.Bus.Publish(e.ctx, "workers")
	e.eventually("the link beats again", func() bool { return e.worker(remote.String()).get("online").(bool) })
	if !slices.Contains(e.fleet.Registry.Held(worker.Workspace), remote) {
		t.Fatal("the old token stopped working at once")
	}
	// ...unless it is revoked.
	expect(t, e.POST("/v1/workers/"+remote.String()+"/token?revoke=true", root, nil).status, http.StatusOK)
	e.eventually("the old link closes", func() bool { return !slices.Contains(e.fleet.Registry.Held(worker.Workspace), remote) })
}

func TestWorkers_AgentsAuthenticatedAndServeDistinctDomains(t *testing.T) {
	e := setup(t)
	e.enroll("one", "ws.example.org")
	url := "ws" + strings.TrimPrefix(e.server.URL, "http") + "/v1/workers/connect"
	_, response, err := websocket.Dial(e.ctx, url, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": {"Bearer idkw_unknown"}},
	})
	if err == nil || response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("got %v, %v", response, err)
	}
	_ = response.Body.Close()

	created := e.POST("/v1/workers", e.admin(), map[string]any{"name": "two"})
	ws, upgraded, err := websocket.Dial(e.ctx, url, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": {"Bearer " + created.get("token").(string)}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if upgraded.Body != nil {
		_ = upgraded.Body.Close()
	}
	conn := link.New(e.ctx, ws, func(_ context.Context, in *workerv1.Frame) (*workerv1.Frame, error) {
		return nil, link.Unsupported(in)
	}, nil, slog.Default())
	go func() { _ = conn.Run() }()
	defer conn.Close(websocket.StatusNormalClosure, "")
	held := func(objects ...*workerv1.Object) *workerv1.Frame {
		statuses := &workerv1.Statuses{Last: true}
		for _, o := range objects {
			statuses.Objects = append(statuses.Objects, &workerv1.ObjectStatus{Object: o, Phase: workerv1.Phase_PHASE_READY})
		}
		return &workerv1.Frame{Body: &workerv1.Frame_Statuses{Statuses: statuses}}
	}
	if _, err := conn.Call(e.ctx, held(worker.Ref(worker.Workspace, "gone"))); err == nil || !strings.Contains(err.Error(), "hello") {
		t.Fatalf("a request before hello was served: %v", err)
	}
	hello := func(domain string) error {
		_, err := conn.Call(e.ctx, &workerv1.Frame{Body: &workerv1.Frame_Hello{Hello: &workerv1.Hello{
			Version: "test", Protocol: link.Protocol, Domain: domain, Scheme: "https", Kinds: []string{worker.Workspace, worker.Volume},
			Instance: "raw",
		}}})
		return err
	}
	// An agent of another protocol is refused, and told why.
	_, err = conn.Call(e.ctx, &workerv1.Frame{Body: &workerv1.Frame_Hello{Hello: &workerv1.Hello{
		Version: "old", Protocol: link.Oldest - 1, Domain: "ws.old.example.org", Scheme: "https",
	}}})
	if remote, ok := errors.AsType[link.RemoteError](err); !ok || remote.Code != workerv1.ErrorCode_ERROR_CODE_UNSUPPORTED {
		t.Fatalf("an agent of an earlier protocol was not refused: %v", err)
	}
	// So is one that lists a feature without its version.
	_, err = conn.Call(e.ctx, &workerv1.Frame{Body: &workerv1.Frame_Hello{Hello: &workerv1.Hello{
		Version: "test", Protocol: link.Protocol, Domain: "ws.two.example.org", Scheme: "https", Instance: "raw",
		Features: []string{"gang"},
	}}})
	if remote, ok := errors.AsType[link.RemoteError](err); !ok || remote.Code != workerv1.ErrorCode_ERROR_CODE_INVALID {
		t.Fatalf("a feature without its version was taken: %v", err)
	}
	if err := hello("WS.example.org."); err == nil || !strings.Contains(err.Error(), "another worker") {
		t.Fatalf("got %v", err)
	}
	if err := hello("ws.two.example.org"); err != nil {
		t.Fatal(err)
	}
	workerID := mustUUID(t, created.get("worker", "id").(string))
	if _, err := e.fleet.Registry.Get(workerID, worker.Workspace); !errors.Is(err, worker.ErrMaintenance) {
		t.Fatalf("worker before initial snapshot: %v", err)
	}
	if _, err := conn.Call(e.ctx, &workerv1.Frame{Body: &workerv1.Frame_Statuses{Statuses: &workerv1.Statuses{Page: 1, Last: true}}}); err == nil {
		t.Fatal("accepted an incomplete snapshot")
	}
	if slices.Contains(e.fleet.Registry.Held(worker.Workspace), workerID) {
		t.Fatal("incomplete snapshot released a worker")
	}
	// What a newer agent asks that this release cannot read is refused, not served.
	_, err = conn.Call(e.ctx, &workerv1.Frame{})
	if remote, ok := errors.AsType[link.RemoteError](err); !ok || remote.Code != workerv1.ErrorCode_ERROR_CODE_UNSUPPORTED {
		t.Fatalf("a request without a body was not refused as unsupported: %v", err)
	}
	// The control plane names the workspaces it no longer has, for the agent
	// to remove, and the volumes, for the agent to count.
	kept := e.POST("/v1/volumes", e.alice(), map[string]any{
		"name": "kept", "size_mb": 64, "worker_id": created.get("worker", "id"),
	})
	expect(t, kept.status, http.StatusCreated, kept.body)
	reply, err := conn.Call(e.ctx, held(worker.Ref(worker.Workspace, "gone"),
		worker.Ref(worker.Volume, kept.get("id").(string)), worker.Ref(worker.Volume, "lost"),
		// A kind this release does not know may be a newer one's: left alone.
		worker.Ref("archive", "unknown")))
	var orphans []string
	for _, o := range reply.GetOrphans().GetObjects() {
		orphans = append(orphans, o.Kind+"/"+o.Id)
	}
	if !slices.Contains(e.fleet.Registry.Held(worker.Workspace), workerID) {
		t.Fatal("complete snapshot did not release a worker")
	}
	slices.Sort(orphans)
	if err != nil || !slices.Equal(orphans, []string{"volume/lost", "workspace/gone"}) {
		t.Fatalf("got %v, %v", orphans, err)
	}

	// Each replica tells how many agents of each worker it holds, and what went over their links.
	request, _ := http.NewRequestWithContext(e.ctx, http.MethodGet, e.ops.URL+"/metrics", nil)
	response, err = e.client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	raw, _ := io.ReadAll(response.Body)
	for _, line := range []string{
		`idekube_worker_agents{worker="two"} 1`,
		// The agent of worker one told what its cluster holds as it connected.
		`idekube_link_requests_total{direction="served",kind="statuses",result="ok"} 2`,
		`idekube_link_requests_total{direction="served",kind="statuses",result="error"} 2`,
	} {
		if !strings.Contains(string(raw), line+"\n") {
			t.Errorf("no %s", line)
		}
	}
}

func TestWorkers_UserMayChooseWorker(t *testing.T) {
	e := setup(t)
	alice, template := e.alice(), e.template()
	remote := e.enroll("remote", "ws.remote.example.org")
	e.exec("UPDATE workers SET seen_at = now() WHERE name = 'local'")
	locations := e.GET("/v1/workers/locations", alice)
	expect(t, locations.status, http.StatusOK, locations.body)
	expect(t, len(locations.body.([]any)), 2, locations.body)
	local := locations.get(0, "id").(string)
	expect(t, locations.get(0, "name").(string), "local")

	for _, where := range []string{local, remote.id, local} {
		ws := e.workspace(alice, template, map[string]any{"name": "on " + where, "worker_id": where})
		expect(t, ws["worker"].(map[string]any)["id"].(string), where)
	}

	// A cordoned worker takes nothing new, even when asked by name.
	expect(t, e.PATCH("/v1/workers/"+remote.id, e.admin(), map[string]any{"state": "cordoned"}).status, http.StatusOK)
	refused := e.POST("/v1/workspaces", alice, map[string]any{"name": "x", "template_id": template, "worker_id": remote.id})
	expect(t, refused.get("code").(string), "worker_cordoned", refused.body)
	expect(t, e.GET("/v1/workers/locations", alice).get(1, "accepting").(bool), false)
	expect(t, e.PATCH("/v1/workers/"+remote.id, e.admin(), map[string]any{"state": "active"}).status, http.StatusOK)

	// A volume stays on the worker it was made on, and so do the workspaces that mount it.
	volume := e.POST("/v1/volumes", alice, map[string]any{"name": "data", "size_mb": 1024, "worker_id": remote.id})
	expect(t, volume.status, http.StatusCreated, volume.body)
	expect(t, volume.get("worker_id").(string), remote.id)
	mounts := []map[string]any{{"volume_id": volume.get("id"), "mount_path": "/data"}}
	apart := e.POST("/v1/workspaces", alice, map[string]any{
		"name": "y", "template_id": template, "worker_id": local, "volumes": mounts,
	})
	expect(t, apart.get("code").(string), "volumes_apart", apart.body)
	ws := e.workspace(alice, template, map[string]any{"name": "with data", "volumes": mounts})
	expect(t, ws["worker"].(map[string]any)["id"].(string), remote.id)

	missing := e.POST("/v1/volumes", alice, map[string]any{"name": "z", "size_mb": 64, "worker_id": uuid.NewString()})
	expect(t, missing.status, http.StatusNotFound, missing.body)
}

// dial links a bare agent of the worker whose token is given, without saying hello.
func (e *env) dial(token string) *link.Conn {
	e.t.Helper()
	url := "ws" + strings.TrimPrefix(e.server.URL, "http") + "/v1/workers/connect"
	ws, upgraded, err := websocket.Dial(e.ctx, url, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": {"Bearer " + token}},
	})
	if err != nil {
		e.t.Fatal(err)
	}
	if upgraded.Body != nil {
		_ = upgraded.Body.Close()
	}
	conn := link.New(e.ctx, ws, func(_ context.Context, in *workerv1.Frame) (*workerv1.Frame, error) {
		return nil, link.Unsupported(in)
	}, nil, slog.Default())
	go func() { _ = conn.Run() }()
	e.t.Cleanup(func() { conn.Close(websocket.StatusNormalClosure, "") })
	return conn
}

func hello(ctx context.Context, conn *link.Conn, instance string, protocol uint32) error {
	_, err := conn.Call(ctx, &workerv1.Frame{Body: &workerv1.Frame_Hello{Hello: &workerv1.Hello{
		Version: "test", Protocol: protocol, Domain: "ws.two.example.org", Scheme: "https",
		Kinds: []string{worker.Workspace}, Instance: instance, Boot: "b",
	}}})
	return err
}

// A newer link of an agent instance replaces its older one, which may not
// yet be noticed dead; links of other instances of the worker stay. Why an
// agent was refused is kept for the administrator.
func TestWorkers_NewerLinkOfAgentReplacesOlder(t *testing.T) {
	e := setup(t)
	root := e.admin()
	created := e.POST("/v1/workers", root, map[string]any{"name": "two"})
	token, id := created.get("token").(string), created.get("worker", "id").(string)

	stale, other := e.dial(token), e.dial(token)
	for conn, instance := range map[*link.Conn]string{stale: "agent-0", other: "agent-1"} {
		if err := hello(e.ctx, conn, instance, link.Protocol); err != nil {
			t.Fatal(err)
		}
	}
	fresh := e.dial(token)
	if err := hello(e.ctx, fresh, "agent-0", link.Protocol); err != nil {
		t.Fatal(err)
	}
	e.eventually("the older link of agent-0 ends", func() bool {
		select {
		case <-stale.Done():
			return true
		default:
			return false
		}
	})
	select {
	case <-other.Done():
		t.Fatal("the link of another instance ended")
	case <-fresh.Done():
		t.Fatal("the newer link ended")
	default:
	}

	// Two links of one instance accepted at once: the one the database holds
	// as current stays, the other ends.
	one, two := e.dial(token), e.dial(token)
	var wg sync.WaitGroup
	for _, conn := range []*link.Conn{one, two} {
		wg.Go(func() { _ = hello(e.ctx, conn, "agent-2", link.Protocol) })
	}
	wg.Wait()
	ended := func(c *link.Conn) bool {
		select {
		case <-c.Done():
			return true
		default:
			return false
		}
	}
	e.eventually("one of the two links ends", func() bool { return ended(one) || ended(two) })
	time.Sleep(200 * time.Millisecond)
	if ended(one) == ended(two) {
		t.Fatal("both links of agent-2 ended")
	}

	refused := e.dial(token)
	if err := hello(e.ctx, refused, "agent-old", link.Oldest-1); err == nil {
		t.Fatal("an agent of an earlier protocol was accepted")
	}
	agents := e.GET("/v1/workers/"+id, root).get("agents").([]any)
	got := map[string]map[string]any{}
	for _, a := range agents {
		got[a.(map[string]any)["instance"].(string)] = a.(map[string]any)
	}
	if len(got) != 4 || got["agent-0"]["connected"] != true || got["agent-1"]["connected"] != true || got["agent-2"]["connected"] != true ||
		got["agent-old"]["connected"] != false || !strings.Contains(got["agent-old"]["last_error"].(string), "protocol") {
		t.Fatalf("got %v", agents)
	}
}

// On every link the agent tells all its cluster holds, and the control plane
// catches up with what the link missed while it was down by looking again
// at only the resources that differ from their rows.
func TestWorkers_ReconnectAppliesOnlyWhatDiffers(t *testing.T) {
	e := setup(t)
	alice, template := e.alice(), e.template()
	remote := e.enroll("remote", "ws.remote.example.org")
	var ids []string
	for i := range 3 {
		ids = append(ids, e.workspace(alice, template, map[string]any{"name": fmt.Sprintf("ws%d", i)})["id"].(string))
	}
	e.reconcile()
	for _, id := range ids {
		expect(t, e.GET("/v1/workspaces/"+id, alice).get("phase").(string), "running")
	}

	remote.stop()
	e.eventually("the link closes", func() bool { return !slices.Contains(e.fleet.Registry.Held(worker.Workspace), mustUUID(t, remote.id)) })
	// While the link is down, one workspace's objects go, and the rows are
	// parked: nothing would look at them again on its own.
	remote.lose(ids[0])
	e.exec("UPDATE workspaces SET reconcile_at = NULL WHERE id = ANY($1)", ids)
	before := remote.applied()

	_, stop := e.runAgent(remote.token, "remote", "ws.remote.example.org", remote.fakeCluster)
	defer stop()
	e.eventually("the lost workspace is due", func() bool {
		var due bool
		e.scan(&due, "SELECT reconcile_at IS NOT NULL FROM workspaces WHERE id = $1", ids[0])
		return due
	})
	e.reconcile()
	if remote.workspace(ids[0]) == nil {
		t.Fatal("the lost workspace was not applied again")
	}
	if applied := remote.applied() - before; applied != 1 {
		t.Fatalf("%d commands after the reconnect, want the one that differed", applied)
	}
}

// A workspace that requests more than the largest node a worker's workspaces
// may run on would never be scheduled there: it is placed elsewhere, or
// refused.
func TestWorkers_WorkspaceGoesWhereNodeCanHoldIt(t *testing.T) {
	extended(t)
	e := setup(t)
	alice, template := e.alice(), e.template()
	e.exec(`UPDATE workers SET seen_at = now(), inventory = jsonb_build_object(
		'cpu_m', 64000, 'memory_mb', 262144, 'largest_cpu_m', 50, 'largest_memory_mb', 262144,
		'reported_at', now()) WHERE name = 'local'`)
	refused := e.POST("/v1/workspaces", alice, map[string]any{"name": "dev", "template_id": template})
	expect(t, refused.status, http.StatusUnprocessableEntity, refused.body)
	expect(t, refused.get("code").(string), "worker_unoffered")
	if !strings.Contains(refused.get("message").(string), "a node of") {
		t.Fatalf("got %v", refused.body)
	}
}

// When the control plane's database goes back, e.g. is restored, its agents
// hold their clusters as they are, applying and removing nothing, until an
// administrator resumes the worker; so does a worker put in maintenance.
func TestWorkers_RestoredDatabaseHoldsWorkersAsTheyAre(t *testing.T) {
	e := setup(t)
	alice, root := e.alice(), e.admin()
	e.exec("UPDATE worker_state SET epoch = 100")
	remote := e.enroll("remote", "ws.remote.example.org")
	id := e.workspace(alice, e.template(), nil)["id"].(string)
	e.reconcile()
	expect(t, e.GET("/v1/workspaces/"+id, alice).get("phase").(string), "running")
	seen := remote.kept().Epoch
	if seen == 0 {
		t.Fatal("the agent kept no epoch")
	}

	// The database is restored from before the agent last heard of it.
	remote.stop()
	e.exec("UPDATE worker_state SET epoch = epoch - 5")
	_, stop := e.runAgent(remote.token, "remote", "ws.remote.example.org", remote.fakeCluster)
	defer stop()
	e.eventually("the agent holds its cluster", func() bool { return remote.kept().Maintenance != "" })
	e.eventually("the control plane knows", func() bool {
		agents := e.worker(remote.id).get("agents").([]any)
		return len(agents) == 1 && agents[0].(map[string]any)["maintenance"] != ""
	})
	before := remote.applied()
	expect(t, e.POST("/v1/workspaces/"+id+"/stop", alice, nil).status, http.StatusOK)
	e.reconcile()
	if remote.applied() != before || !remote.workspace(id).Running {
		t.Fatal("a worker in maintenance was acted on")
	}

	// Resumed, it takes the database's state from now on.
	resumed := e.POST("/v1/workers/"+remote.id+"/resume", root, nil)
	expect(t, resumed.status, http.StatusOK, resumed.body)
	e.eventually("the agent leaves maintenance", func() bool { return remote.kept().Maintenance == "" })
	e.eventually("the stop is applied", func() bool {
		e.reconcile()
		return !remote.workspace(id).Running
	})
	expect(t, e.GET("/v1/audit?action=worker.resume", root).get("total").(json.Number).String(), "1")

	// A worker put in maintenance by hand is held the same way, and leaves it only by a resume.
	expect(t, e.PATCH("/v1/workers/"+remote.id, root, map[string]any{"state": "maintenance"}).status, http.StatusOK)
	e.eventually("the agent holds its cluster", func() bool { return remote.kept().Maintenance != "" })
	refused := e.PATCH("/v1/workers/"+remote.id, root, map[string]any{"state": "active"})
	expect(t, refused.status, http.StatusConflict, refused.body)
	expect(t, e.POST("/v1/workers/"+remote.id+"/resume", root, nil).status, http.StatusOK)
	e.eventually("the agent leaves maintenance", func() bool { return remote.kept().Maintenance == "" })
}

// Resuming a worker from maintenance accepts an optional target state ("active"
// or "cordoned"): resuming into cordoned releases the maintenance hold so
// existing resources reconcile, while continuing to block new placements.
func TestWorkers_ResumeToActiveOrCordoned(t *testing.T) {
	e := setup(t)
	alice, root := e.alice(), e.admin()
	template := e.template()
	remote := e.enroll("remote", "ws.remote.example.org")
	wsID := e.workspace(alice, template, map[string]any{"worker_id": remote.id})["id"].(string)
	e.reconcile()
	expect(t, e.GET("/v1/workspaces/"+wsID, alice).get("phase").(string), "running")

	// Put worker in maintenance with a safety reason to confirm resume clears it.
	expect(t, e.PATCH("/v1/workers/"+remote.id, root, map[string]any{"state": "maintenance"}).status, http.StatusOK)
	e.exec("UPDATE workers SET maintenance_reason = 'cluster check' WHERE id = $1", remote.id)
	e.eventually("the agent holds its cluster", func() bool { return remote.kept().Maintenance != "" })

	// Invalid resume target states are rejected.
	invalid := e.POST("/v1/workers/"+remote.id+"/resume", root, map[string]any{"state": "maintenance"})
	expect(t, invalid.status, http.StatusUnprocessableEntity, invalid.body)

	// Queue a stop while held in maintenance: it does not apply yet.
	before := remote.applied()
	expect(t, e.POST("/v1/workspaces/"+wsID+"/stop", alice, nil).status, http.StatusOK)
	e.reconcile()
	if remote.applied() != before || !remote.workspace(wsID).Running {
		t.Fatal("a worker in maintenance was acted on before resume")
	}

	// Resume directly into cordoned: maintenance hold clears and existing work reconciles...
	resumedCordoned := e.POST("/v1/workers/"+remote.id+"/resume", root, map[string]any{"state": "cordoned"})
	expect(t, resumedCordoned.status, http.StatusOK, resumedCordoned.body)
	expect(t, resumedCordoned.get("state").(string), "cordoned")
	expect(t, resumedCordoned.get("maintenance_reason").(string), "")
	e.eventually("the agent leaves maintenance", func() bool { return remote.kept().Maintenance == "" })
	e.eventually("existing workspace stop reconciles while cordoned", func() bool {
		e.reconcile()
		return !remote.workspace(wsID).Running
	})

	// ...while new placements remain blocked on the cordoned worker.
	refused := e.POST("/v1/workspaces", alice, map[string]any{"name": "blocked", "template_id": template, "worker_id": remote.id})
	expect(t, refused.status, http.StatusConflict, refused.body)
	expect(t, refused.get("code").(string), "worker_cordoned", refused.body)

	auditCordoned := e.GET("/v1/audit?action=worker.resume", root)
	expect(t, auditCordoned.get("items", 0, "detail", "state").(string), "cordoned")
	expect(t, auditCordoned.get("items", 0, "detail", "reason").(string), "cluster check")

	// Put back in maintenance and resume with explicit active (and verify omitted body defaults to active).
	expect(t, e.PATCH("/v1/workers/"+remote.id, root, map[string]any{"state": "maintenance"}).status, http.StatusOK)
	e.eventually("the agent holds its cluster again", func() bool { return remote.kept().Maintenance != "" })
	resumedActive := e.POST("/v1/workers/"+remote.id+"/resume", root, map[string]any{"state": "active"})
	expect(t, resumedActive.status, http.StatusOK, resumedActive.body)
	expect(t, resumedActive.get("state").(string), "active")
	e.eventually("the agent leaves maintenance again", func() bool { return remote.kept().Maintenance == "" })

	placed := e.POST("/v1/workspaces", alice, map[string]any{"name": "allowed", "template_id": template, "worker_id": remote.id})
	expect(t, placed.status, http.StatusCreated, placed.body)

	auditActive := e.GET("/v1/audit?action=worker.resume", root)
	expect(t, auditActive.get("items", 0, "detail", "state").(string), "active")
}

// A cluster holding resources of a later generation than their rows tells
// the control plane its database went back: the worker goes in maintenance.
func TestWorkers_ClusterAheadOfDatabasePutsWorkerInMaintenance(t *testing.T) {
	e := setup(t)
	alice := e.alice()
	remote := e.enroll("remote", "ws.remote.example.org")
	id := e.workspace(alice, e.template(), nil)["id"].(string)
	e.reconcile()
	remote.FakeDriver.mu.Lock()
	remote.generations[id] += 3
	remote.FakeDriver.mu.Unlock()
	remote.stop()
	_, stop := e.runAgent(remote.token, "remote", "ws.remote.example.org", remote.fakeCluster)
	defer stop()
	e.eventually("the worker is in maintenance", func() bool {
		w := e.worker(remote.id)
		return w.get("state") == "maintenance" && strings.Contains(w.get("maintenance_reason").(string), "later generation")
	})
	e.eventually("the agent holds its cluster", func() bool { return remote.kept().Maintenance != "" })
}

// An administrator sees how each agent fares and what it logged, without
// going to its cluster.
func TestWorkers_AgentsTellHowTheyFareAndWhatTheyLog(t *testing.T) {
	extended(t)
	e := setup(t)
	root := e.admin()
	remote := e.enroll("remote", "ws.remote.example.org")
	e.eventually("the agent tells it is synced", func() bool {
		agents := e.worker(remote.id).get("agents").([]any)
		return len(agents) == 1 && agents[0].(map[string]any)["synced_at"] != nil && agents[0].(map[string]any)["unready"] == ""
	})
	e.eventually("its log arrives", func() bool {
		lines, _ := e.GET("/v1/workers/"+remote.id+"/logs", root).body.([]any)
		for _, line := range lines {
			if strings.Contains(line.(map[string]any)["message"].(string), "connected to the control plane") {
				return true
			}
		}
		return false
	})
	expect(t, e.GET("/v1/workers/"+remote.id+"/logs", e.alice()).status, http.StatusForbidden)
	e.run("worker.trim_logs")
}

// Of a worker's two agents, the one that leaves, e.g. replaced by a rollout,
// says so and is sent no command while the other takes them; which one leads
// is shown.
func TestWorkers_AgentThatLeavesSentNoCommand(t *testing.T) {
	e := setup(t)
	alice := e.alice()
	template := e.template()
	remote := e.enroll("remote", "ws.remote.example.org")
	other := &fakeCluster{FakeDriver: fakeDriver()}
	_, stop := e.runAgent(remote.token, "other", "ws.remote.example.org", other)
	defer stop()
	standing := func() map[string]map[string]any {
		out := map[string]map[string]any{}
		for _, a := range e.worker(remote.id).get("agents").([]any) {
			agent := a.(map[string]any)
			out[agent["instance"].(string)] = agent
		}
		return out
	}
	e.eventually("both are shown leading", func() bool {
		agents := standing()
		return len(agents) == 2 && agents["remote"]["leading"] == true && agents["other"]["leading"] == true
	})

	remote.agent.Leave()
	e.eventually("the control plane knows it leaves", func() bool { return standing()["remote"]["leaving"] == true })
	for range 3 {
		ws := e.workspace(alice, template, nil)
		e.reconcile()
		if other.workspace(ws["id"].(string)) == nil || remote.workspace(ws["id"].(string)) != nil {
			t.Fatal("a command went to the agent that leaves")
		}
	}
}

// Control-plane-managed per-worker mTLS PKI lazily bootstraps a CA for a worker,
// mints per-workspace sidecar server certs for agents advertising sidecar.mtls.v1,
// omits SidecarTls for pre-upgrade agents lacking the feature, and keeps prior
// certificates trusted across CA rotation.
func TestWorkers_SidecarMTLSProvisioningAndRollingUpgrade(t *testing.T) {
	e := setup(t)
	alice := e.alice()
	template := e.template()

	// Enrolled worker with current agent (includes sidecar.mtls.v1).
	remote := e.enroll("mtls-worker", "ws.mtls.example.org")
	var caCert string
	var caKey []byte
	e.scan(&caCert, "SELECT ca_cert FROM workers WHERE id = $1", remote.id)
	e.scan(&caKey, "SELECT ca_key FROM workers WHERE id = $1", remote.id)
	if caCert == "" || len(caKey) == 0 {
		t.Fatalf("worker CA was not lazily bootstrapped on agent hello: cert=%d key=%d", len(caCert), len(caKey))
	}

	// Reconciled workspace receives per-workspace SidecarTls signed by the worker's CA.
	ws := e.workspace(alice, template, map[string]any{"worker_id": remote.id})
	wsID := ws["id"].(string)
	e.reconcile()
	spec := remote.workspace(wsID)
	if spec == nil || spec.SidecarTls == nil || spec.SidecarTls.CaCert == "" || spec.SidecarTls.Cert == "" || spec.SidecarTls.Key == "" {
		t.Fatalf("workspace spec missing SidecarTls: %+v", spec)
	}
	if spec.SidecarTls.CaCert != caCert {
		t.Fatal("workspace SidecarTls CA bundle does not match worker CA")
	}

	// Rotating the worker CA populates prev_ca_cert, nudges running workspaces
	// automatically, and delivers a dual-CA bundle without restarting them.
	if err := e.fleet.RotateCA(e.ctx, uuid.MustParse(remote.id)); err != nil {
		t.Fatalf("RotateCA failed: %v", err)
	}
	var newCACert, prevCACert string
	e.scan(&newCACert, "SELECT ca_cert FROM workers WHERE id = $1", remote.id)
	e.scan(&prevCACert, "SELECT prev_ca_cert FROM workers WHERE id = $1", remote.id)
	if newCACert == "" || newCACert == caCert || prevCACert != caCert {
		t.Fatalf("RotateCA state unexpected: changed=%v prevMatches=%v", newCACert != caCert, prevCACert == caCert)
	}
	// Reconciling runs without any user action because RotateCA nudged the worker's workspaces.
	e.reconcile()
	rotatedSpec := remote.workspace(wsID)
	if rotatedSpec == nil || rotatedSpec.SidecarTls == nil {
		t.Fatalf("workspace missing SidecarTls after RotateCA reconcile")
	}
	if !strings.Contains(rotatedSpec.SidecarTls.CaCert, newCACert) || !strings.Contains(rotatedSpec.SidecarTls.CaCert, caCert) {
		t.Fatal("nudged workspace did not receive dual-CA bundle after RotateCA")
	}
	if rotatedSpec.SidecarTls.Cert == spec.SidecarTls.Cert {
		t.Fatal("nudged workspace did not receive a newly signed certificate after RotateCA")
	}

	// Pre-upgrade agent without sidecar.mtls.v1 still reconciles workspaces without SidecarTls.
	legacyCreated := e.POST("/v1/workers", e.admin(), map[string]any{"name": "legacy-worker"})
	expect(t, legacyCreated.status, http.StatusCreated, legacyCreated.body)
	legacyID := legacyCreated.get("worker", "id").(string)
	legacyCluster := &fakeCluster{FakeDriver: fakeDriver(), features: slices.Clone(worker.Baseline)}
	_, stopLegacy := e.runAgent(legacyCreated.get("token").(string), "legacy-worker", "ws.legacy.example.org", legacyCluster)
	defer stopLegacy()

	legacyWS := e.workspace(alice, template, map[string]any{"worker_id": legacyID})
	e.reconcile()
	legacySpec := legacyCluster.workspace(legacyWS["id"].(string))
	if legacySpec == nil {
		t.Fatal("pre-upgrade worker failed to reconcile workspace")
	}
	if legacySpec.SidecarTls != nil {
		t.Fatal("pre-upgrade agent without sidecar.mtls.v1 unexpectedly received SidecarTls")
	}
}

// Adopting, mounting, or starting a workspace with an adopted external volume
// requires volume.external.v1 on the worker's agent; snapshot sync ignores
// external volumes so they never trigger stale/lost/wiped false alarms.
func TestWorkers_ExternalVolumeOutdatedAgentAndSnapshotSync(t *testing.T) {
	e := setup(t)
	root, alice, template := e.admin(), e.alice(), e.template()
	personal := e.personal(alice)

	// An outdated agent lacking volume.external.v1 rejects adoption immediately.
	oldCreated := e.POST("/v1/workers", root, map[string]any{"name": "old-ext"})
	expect(t, oldCreated.status, http.StatusCreated, oldCreated.body)
	oldID := oldCreated.get("worker", "id").(string)
	oldCluster := &fakeCluster{FakeDriver: fakeDriver(), features: slices.Clone(worker.Baseline)}
	_, stopOld := e.runAgent(oldCreated.get("token").(string), "old-ext", "ws.oldext.example.org", oldCluster)
	defer stopOld()

	rejected := e.POST("/v1/volumes", root, map[string]any{
		"name": "assets", "team_id": personal, "worker_id": oldID, "external_claim": "pvc-assets", "shared": true,
	})
	expect(t, rejected.status, http.StatusUnprocessableEntity, rejected.body)
	expect(t, rejected.get("code"), any("worker_outdated"), rejected.body)

	// Enroll a modern worker, adopt an external volume, and verify snapshot sync
	// (where Statuses() omits unmanaged external PVCs) never marks it lost or wipes the worker.
	modern := e.enroll("modern-ext", "ws.modext.example.org")
	adopted := e.POST("/v1/volumes", root, map[string]any{
		"name": "shared-assets", "team_id": personal, "worker_id": modern.id, "external_claim": "pvc-assets", "shared": true,
	})
	expect(t, adopted.status, http.StatusCreated, adopted.body)
	extID := adopted.get("id").(string)
	e.reconcile()
	expect(t, e.GET("/v1/volumes/"+extID, root).get("phase"), any("ready"))

	// Reconnect a fresh agent session so snapshot comparison runs against an empty cluster PVC list.
	modern.stop()
	beforeModern2 := modern.inventoryReports.Load()
	_, stopModern2 := e.runAgent(modern.token, "modern-ext", "ws.modext.example.org", modern.fakeCluster)
	defer stopModern2()
	e.eventually("modern2 finishes initial snapshot", func() bool {
		return modern.inventoryReports.Load() > beforeModern2
	})
	e.reconcile()
	expect(t, e.GET("/v1/volumes/"+extID, root).get("phase"), any("ready"))
	expect(t, e.worker(modern.id).get("state"), any("active"))

	// A v1-only agent (advertising volume.external.v1 without volume.external_watch.v1)
	// must interoperate cleanly without nudging, losing external volumes, or triggering maintenance.
	stopModern2()
	e.eventually("modern2 session detached", func() bool {
		return !e.fleet.Registry.HasFeature(mustUUID(t, modern.id), worker.Volume, worker.ExternalVolumeWatch)
	})
	v1Features := slices.DeleteFunc(slices.Clone(features), func(f worker.Feature) bool {
		return f == worker.ExternalVolumeWatch
	})
	v1Only := &fakeCluster{FakeDriver: fakeDriver(), features: v1Features}
	_, stopV1 := e.runAgent(modern.token, "modern-ext", "ws.modext.example.org", v1Only)
	defer stopV1()
	e.eventually("v1-only agent finishes initial snapshot", func() bool {
		return v1Only.inventoryReports.Load() > 0
	})
	var due bool
	e.scan(&due, "SELECT reconcile_at IS NOT NULL FROM volumes WHERE id = $1", extID)
	if due {
		t.Fatal("v1-only agent snapshot unexpectedly nudged external volume")
	}
	expect(t, e.GET("/v1/volumes/"+extID, root).get("phase"), any("ready"))
	expect(t, e.worker(modern.id).get("state"), any("active"))
	if len(v1Only.watchedExternalClaims()) != 0 {
		t.Fatalf("v1-only agent unexpectedly received external watch list: %v", v1Only.watchedExternalClaims())
	}

	// Create two stopped workspaces on modern: one mounting extID, one without it,
	// then replace the worker's agent with one lacking volume.external.v1.
	ws := e.workspace(alice, template, map[string]any{
		"start":   false,
		"volumes": []any{map[string]any{"volume_id": extID, "mount_path": "/data"}},
	})
	wsID := ws["id"].(string)
	wsPlain := e.workspace(alice, template, map[string]any{
		"name":      "plain",
		"start":     false,
		"worker_id": modern.id,
	})
	wsPlainID := wsPlain["id"].(string)

	stopV1()
	downgraded := &fakeCluster{FakeDriver: fakeDriver(), features: slices.Clone(worker.Baseline)}
	_, stopDown := e.runAgent(modern.token, "modern-ext", "ws.modext.example.org", downgraded)
	defer stopDown()
	e.eventually("downgraded agent replaces external volume capability", func() bool {
		return !e.fleet.Registry.HasFeature(mustUUID(t, modern.id), worker.Workspace, worker.ExternalVolumes)
	})

	// Creating another workspace mounting the external volume fails with worker_outdated.
	createFail := e.POST("/v1/workspaces", alice, map[string]any{
		"name": "blocked", "template_id": template,
		"volumes": []any{map[string]any{"volume_id": extID, "mount_path": "/data"}},
	})
	expect(t, createFail.status, http.StatusUnprocessableEntity, createFail.body)
	expect(t, createFail.get("code"), any("worker_outdated"), createFail.body)

	// Starting, updating, or remounting onto the external volume fails with worker_outdated.
	startFail := e.POST("/v1/workspaces/"+wsID+"/start", alice, nil)
	expect(t, startFail.status, http.StatusUnprocessableEntity, startFail.body)
	expect(t, startFail.get("code"), any("worker_outdated"), startFail.body)

	patchFail := e.PATCH("/v1/workspaces/"+wsID, alice, map[string]any{"name": "renamed"})
	expect(t, patchFail.status, http.StatusUnprocessableEntity, patchFail.body)
	expect(t, patchFail.get("code"), any("worker_outdated"), patchFail.body)

	remountFail := e.PUT("/v1/workspaces/"+wsPlainID+"/mounts", alice, map[string]any{
		"mounts": []any{map[string]any{"volume_id": extID, "mount_path": "/ext"}},
	})
	expect(t, remountFail.status, http.StatusUnprocessableEntity, remountFail.body)
	expect(t, remountFail.get("code"), any("worker_outdated"), remountFail.body)
}

// End-to-end verification of read-only external PVC watch and snapshot recovery:
// missing-to-ready convergence, live capacity resize, repeated ready->lost->ready->lost
// event emission without dedup loss or wiped maintenance alarms, offline reconnect
// catch-up, and unregister cleanup without touching underlying cluster PVCs.
func TestWorkspaces_ExternalVolumeRecoveryAndObservation(t *testing.T) {
	e := setup(t)
	root, alice, template := e.admin(), e.alice(), e.template()
	personal := e.personal(alice)

	// Enroll a worker with simulated external PVC state behind a real agent and link.
	created := e.POST("/v1/workers", root, map[string]any{"name": "ext-watch"})
	expect(t, created.status, http.StatusCreated, created.body)
	workerID := created.get("worker", "id").(string)
	token := created.get("token").(string)
	cluster := &fakeCluster{
		FakeDriver: fakeDriver(),
		extPVCs:    map[string]fakeExternalPVC{},
	}
	_, stopAgent := e.runAgent(token, "ext-watch", "ws.extwatch.example.org", cluster)
	defer stopAgent()

	// 1. Register external PVC while missing -> converges to failed without creating or mutating any PVC.
	adopted := e.POST("/v1/volumes", root, map[string]any{
		"name":           "dataset",
		"team_id":        personal,
		"worker_id":      workerID,
		"external_claim": "pvc-recovery",
		"shared":         true,
	})
	expect(t, adopted.status, http.StatusCreated, adopted.body)
	extID := adopted.get("id").(string)
	e.reconcile()
	expect(t, e.GET("/v1/volumes/"+extID, root).get("phase"), any("failed"))
	if cluster.volume(extID) != nil {
		t.Fatal("external volume unexpectedly created a managed PVC")
	}
	e.eventually("agent syncs newly registered external claim", func() bool {
		return slices.Equal(cluster.watchedExternalClaims(), []string{"pvc-recovery"})
	})

	// 2. Create and bind the underlying PVC -> WITHOUT recreate/rename/API nudge,
	// watch Changed notification automatically converges failed -> ready with capacity_mb.
	cluster.setExternalPVC("pvc-recovery", fakeExternalPVC{
		phase: workerv1.Phase_PHASE_READY, capacityMB: 10240, shared: true,
	})
	e.eventually("missing external PVC recovers failed -> ready", func() bool {
		e.reconcile()
		r := e.GET("/v1/volumes/"+extID, root)
		return r.get("phase") == "ready" && r.get("capacity_mb") != nil && num(r.get("capacity_mb")) == 10240
	})
	expect(t, e.GET("/v1/volumes/"+extID, root).get("status_message"), any(""))

	// 3. Resize PVC capacity -> capacity_mb updates automatically via watch event.
	cluster.setExternalPVC("pvc-recovery", fakeExternalPVC{
		phase: workerv1.Phase_PHASE_READY, capacityMB: 20480, shared: true,
	})
	e.eventually("resized external PVC updates capacity_mb", func() bool {
		e.reconcile()
		r := e.GET("/v1/volumes/"+extID, root)
		return r.get("phase") == "ready" && r.get("capacity_mb") != nil && num(r.get("capacity_mb")) == 20480
	})

	// Mount the external volume in a running workspace so we also verify volume.lost stops it.
	ws := e.workspace(alice, template, map[string]any{
		"name":    "ext-consumer",
		"start":   true,
		"volumes": []any{map[string]any{"volume_id": extID, "mount_path": "/data"}},
	})
	wsID := ws["id"].(string)
	e.reconcile()
	expect(t, e.GET("/v1/workspaces/"+wsID, alice).get("phase"), any("running"))

	// 4. Delete underlying PVC -> transitions ready -> lost, emits volume.lost,
	// stops mounting workspace, and does NOT put the worker into maintenance.
	cluster.deleteExternalPVC("pvc-recovery")
	e.eventually("deleted external PVC transitions ready -> lost", func() bool {
		e.reconcile()
		return e.GET("/v1/volumes/"+extID, root).get("phase") == "lost"
	})
	expect(t, e.worker(workerID).get("state"), any("active"))
	e.work()
	e.reconcile()
	expect(t, e.GET("/v1/workspaces/"+wsID, alice).get("desired"), any("stopped"))
	var lostEvents int
	e.scan(&lostEvents, "SELECT count(*) FROM events WHERE type = 'volume.lost' AND id LIKE $1", "volume.lost:"+extID+":%")
	expect(t, lostEvents, 1)

	// 5. Recreate underlying PVC -> recovers lost -> ready with updated capacity_mb.
	cluster.setExternalPVC("pvc-recovery", fakeExternalPVC{
		phase: workerv1.Phase_PHASE_READY, capacityMB: 25600, shared: true,
	})
	e.eventually("recreated external PVC recovers lost -> ready", func() bool {
		e.reconcile()
		r := e.GET("/v1/volumes/"+extID, root)
		return r.get("phase") == "ready" && r.get("capacity_mb") != nil && num(r.get("capacity_mb")) == 25600
	})
	// Restart workspace now that volume is ready again.
	expect(t, e.POST("/v1/workspaces/"+wsID+"/start", alice, nil).status, http.StatusOK)
	e.reconcile()
	expect(t, e.GET("/v1/workspaces/"+wsID, alice).get("phase"), any("running"))

	// 6. Delete underlying PVC a SECOND time -> transitions ready -> lost again and emits
	// a second volume.lost event (not silently dropped by 7-day event ID dedup).
	cluster.deleteExternalPVC("pvc-recovery")
	e.eventually("second deletion transitions ready -> lost", func() bool {
		e.reconcile()
		return e.GET("/v1/volumes/"+extID, root).get("phase") == "lost"
	})
	e.work()
	e.reconcile()
	expect(t, e.GET("/v1/workspaces/"+wsID, alice).get("desired"), any("stopped"))
	e.scan(&lostEvents, "SELECT count(*) FROM events WHERE type = 'volume.lost' AND id LIKE $1", "volume.lost:"+extID+":%")
	expect(t, lostEvents, 2)

	// Clean up workspace so extID can be deleted in step 8 (and won't interfere with offline wipe).
	expect(t, e.DELETE("/v1/workspaces/"+wsID, alice).status, http.StatusNoContent)
	e.reconcile()
	expect(t, e.DELETE("/v1/volumes/"+extID, root).status, http.StatusNoContent)
	e.eventually("deleting external volume drops it from watch set", func() bool {
		return len(cluster.watchedExternalClaims()) == 0
	})

	// 7. Offline reconnect scenario: create/resize/delete external PVCs while agent is
	// disconnected, wipe agent memory (fresh=true) to also prove missing external PVCs
	// NEVER trip the cluster-wiped maintenance guard, then reconnect.
	cluster.setExternalPVC("pvc-off-resize", fakeExternalPVC{
		phase: workerv1.Phase_PHASE_READY, capacityMB: 4096, shared: true,
	})
	cluster.setExternalPVC("pvc-off-delete", fakeExternalPVC{
		phase: workerv1.Phase_PHASE_READY, capacityMB: 6144, shared: true,
	})
	offAppear := e.POST("/v1/volumes", root, map[string]any{
		"name": "off-appear", "team_id": personal, "worker_id": workerID, "external_claim": "pvc-off-appear", "shared": true,
	})
	expect(t, offAppear.status, http.StatusCreated, offAppear.body)
	offAppearID := offAppear.get("id").(string)

	offResize := e.POST("/v1/volumes", root, map[string]any{
		"name": "off-resize", "team_id": personal, "worker_id": workerID, "external_claim": "pvc-off-resize", "shared": true,
	})
	expect(t, offResize.status, http.StatusCreated, offResize.body)
	offResizeID := offResize.get("id").(string)

	offDelete := e.POST("/v1/volumes", root, map[string]any{
		"name": "off-delete", "team_id": personal, "worker_id": workerID, "external_claim": "pvc-off-delete", "shared": true,
	})
	expect(t, offDelete.status, http.StatusCreated, offDelete.body)
	offDeleteID := offDelete.get("id").(string)

	e.reconcile()
	expect(t, e.GET("/v1/volumes/"+offAppearID, root).get("phase"), any("failed"))
	expect(t, e.GET("/v1/volumes/"+offResizeID, root).get("phase"), any("ready"))
	expect(t, num(e.GET("/v1/volumes/"+offResizeID, root).get("capacity_mb")), int64(4096))
	expect(t, e.GET("/v1/volumes/"+offDeleteID, root).get("phase"), any("ready"))

	// Disconnect agent and mutate underlying PVCs while disconnected (no live Changed sent).
	stopAgent()
	cluster.mu.Lock()
	cluster.memory = worker.Memory{} // simulate fresh=true reconnect
	cluster.mu.Unlock()
	cluster.setExternalPVC("pvc-off-appear", fakeExternalPVC{
		phase: workerv1.Phase_PHASE_READY, capacityMB: 8192, shared: true,
	})
	cluster.setExternalPVC("pvc-off-resize", fakeExternalPVC{
		phase: workerv1.Phase_PHASE_READY, capacityMB: 12288, shared: true,
	})
	cluster.deleteExternalPVC("pvc-off-delete")

	// Reconnect agent: initial syncExternalVolumes + snapshot catch-up converges all three
	// without tripping cluster-wiped maintenance.
	_, stopAgent2 := e.runAgent(token, "ext-watch", "ws.extwatch.example.org", cluster)
	defer stopAgent2()
	e.eventually("offline reconnect snapshot converges all three external volumes", func() bool {
		e.reconcile()
		a := e.GET("/v1/volumes/"+offAppearID, root)
		r := e.GET("/v1/volumes/"+offResizeID, root)
		d := e.GET("/v1/volumes/"+offDeleteID, root)
		return a.get("phase") == "ready" && a.get("capacity_mb") != nil && num(a.get("capacity_mb")) == 8192 &&
			r.get("phase") == "ready" && r.get("capacity_mb") != nil && num(r.get("capacity_mb")) == 12288 &&
			d.get("phase") == "lost"
	})
	expect(t, e.worker(workerID).get("state"), any("active"))

	// 8. Delete external volume -> removes from agent watch set without deleting underlying PVC.
	expect(t, e.DELETE("/v1/volumes/"+offAppearID, root).status, http.StatusNoContent)
	e.eventually("deleted external volume is removed from agent watch set", func() bool {
		return slices.Equal(cluster.watchedExternalClaims(), []string{"pvc-off-delete", "pvc-off-resize"})
	})
	cluster.mu.Lock()
	_, pvcStillExists := cluster.extPVCs["pvc-off-appear"]
	cluster.mu.Unlock()
	if !pvcStillExists {
		t.Fatal("deleting external volume unexpectedly deleted underlying PVC")
	}
	cluster.FakeDriver.mu.Lock()
	deletedExt := slices.Contains(cluster.deletedVolumes, extID) ||
		slices.Contains(cluster.deletedVolumes, offAppearID)
	deletedList := slices.Clone(cluster.deletedVolumes)
	cluster.FakeDriver.mu.Unlock()
	if deletedExt {
		t.Fatalf("FakeDriver.DeleteVolume was unexpectedly called for an external volume: %v", deletedList)
	}
}

func TestWorkers_MixedSliceAcceleratorsOpaqueGatedAndSharedCapacity(t *testing.T) {
	e := setup(t)
	root, alice := e.admin(), e.alice()

	ascend18 := worker.AcceleratorClass{
		Name: "ascend-910b3-1-8", Title: "Ascend 910B3 1/8", Description: "8 GB HBM",
		Resource:       "huawei.com/Ascend910B3",
		ExtraResources: map[string]int64{"huawei.com/Ascend910B3-memory": 8000},
		NodeSelector:   map[string]string{"accelerator": "ascend-910b3"},
		Tolerations:    []worker.Toleration{},
		Annotations:    map[string]string{},
	}
	ascend14 := worker.AcceleratorClass{
		Name: "ascend-910b3-1-4", Title: "Ascend 910B3 1/4", Description: "16 GB HBM",
		Resource:       "huawei.com/Ascend910B3",
		ExtraResources: map[string]int64{"huawei.com/Ascend910B3-memory": 16000},
		NodeSelector:   map[string]string{"accelerator": "ascend-910b3"},
		Tolerations:    []worker.Toleration{},
		Annotations:    map[string]string{},
	}
	ascend12 := worker.AcceleratorClass{
		Name: "ascend-910b3-1-2", Title: "Ascend 910B3 1/2", Description: "32 GB HBM",
		Resource:       "huawei.com/Ascend910B3",
		ExtraResources: map[string]int64{"huawei.com/Ascend910B3-memory": 32000},
		NodeSelector:   map[string]string{"accelerator": "ascend-910b3"},
		Tolerations:    []worker.Toleration{},
		Annotations:    map[string]string{},
	}
	cfg := worker.DefaultConfig()
	cfg.Accelerators = []worker.AcceleratorClass{ascend18, ascend14, ascend12}
	e.configure("worker", cfg)

	// Non-admin responses expose description and strip all underlying Kubernetes keys.
	lang := e.GET("/v1/template-language", alice)
	expect(t, lang.status, http.StatusOK, lang.body)
	langRaw, _ := json.Marshal(lang.body)
	for _, secret := range []string{"huawei.com/Ascend910B3", "extra_resources", "scheduler_name", "annotations"} {
		if strings.Contains(string(langRaw), secret) {
			t.Fatalf("/v1/template-language leaked %q: %s", secret, langRaw)
		}
	}
	if !strings.Contains(string(langRaw), "16 GB HBM") {
		t.Fatalf("/v1/template-language missing tier description: %s", langRaw)
	}

	// Pre-upgrade agent without accelerator.slices.v1 rejects sliced workspace creation.
	legacyCreated := e.POST("/v1/workers", root, map[string]any{"name": "legacy-slice"})
	expect(t, legacyCreated.status, http.StatusCreated, legacyCreated.body)
	legacyID := legacyCreated.get("worker", "id").(string)
	legacyCluster := &fakeCluster{
		FakeDriver: fakeDriver(),
		features:   slices.Clone(worker.Baseline),
		inventory: &workerv1.Inventory{
			CpuM: 16000, MemoryMb: 65536, LargestCpuM: 16000, LargestMemoryMb: 65536,
			Accelerators: map[string]uint32{"ascend-910b3-1-4": 4},
		},
	}
	_, stopLegacy := e.runAgent(legacyCreated.get("token").(string), "legacy-slice", "ws.legacy-slice.example.org", legacyCluster)
	defer stopLegacy()

	// Upgraded agent reports shared 64 GB Ascend physical pool.
	slicedCreated := e.POST("/v1/workers", root, map[string]any{"name": "sliced-npu"})
	expect(t, slicedCreated.status, http.StatusCreated, slicedCreated.body)
	slicedID := slicedCreated.get("worker", "id").(string)
	slicedCluster := &fakeCluster{
		FakeDriver: fakeDriver(),
		inventory: &workerv1.Inventory{
			CpuM: 32000, MemoryMb: 131072, LargestCpuM: 32000, LargestMemoryMb: 131072,
			Accelerators: map[string]uint32{"ascend-910b3-1-8": 8, "ascend-910b3-1-4": 4, "ascend-910b3-1-2": 2},
			ExtendedResources: map[string]uint64{
				"huawei.com/Ascend910B3":        8,
				"huawei.com/Ascend910B3-memory": 64000,
			},
			ResourcePools: []*workerv1.ResourcePool{{
				Selector: ascend14.PoolKey(),
				Resources: map[string]uint64{
					"huawei.com/Ascend910B3":        8,
					"huawei.com/Ascend910B3-memory": 64000,
				},
			}},
		},
	}
	_, stopSliced := e.runAgent(slicedCreated.get("token").(string), "sliced-npu", "ws.sliced.example.org", slicedCluster)
	defer stopSliced()

	e.eventually("legacy worker inventory reported", func() bool {
		acc, ok := e.worker(legacyID).get("inventory", "accelerators").(map[string]any)
		return ok && acc["ascend-910b3-1-4"] != nil
	})
	e.eventually("sliced worker inventory reported", func() bool {
		ext, ok := e.worker(slicedID).get("inventory", "extended_resources").(map[string]any)
		return ok && ext["huawei.com/Ascend910B3-memory"] != nil
	})

	tmpl := e.publish(root, "name: npu\nimage: nginx\nhealth: \"\"\nhome: \"\"\nresources:\n  cpu: 1\n  memory: 1Gi\n  accelerator: {classes: [ascend-910b3-1-8, ascend-910b3-1-4, ascend-910b3-1-2], count: 1}\n", "public")
	quota := map[string]any{"workspaces": 10, "cpu_m": 16000, "memory_mb": 32768, "storage_mb": 16384, "gpu": 10}
	expect(t, e.PATCH("/v1/teams/"+e.personal(alice), root, map[string]any{"quota": quota}).status, http.StatusOK)

	// Outdated agent refuses sliced tier with worker_outdated.
	outdated := e.POST("/v1/workspaces", alice, map[string]any{
		"name": "old", "template_id": tmpl, "worker_id": legacyID, "accelerator": "ascend-910b3-1-4",
	})
	expect(t, outdated.status, http.StatusUnprocessableEntity, outdated.body)
	expect(t, outdated.get("code").(string), "worker_outdated")

	// Start 1x 1/2 (32 GB) + 1x 1/4 (16 GB) on upgraded worker -> 16 GB left.
	half := e.workspace(alice, tmpl, map[string]any{"name": "half", "worker_id": slicedID, "accelerator": "ascend-910b3-1-2"})
	quarter := e.workspace(alice, tmpl, map[string]any{"name": "quarter", "worker_id": slicedID, "accelerator": "ascend-910b3-1-4"})
	e.reconcile()
	if spec := slicedCluster.workspace(half["id"].(string)); spec == nil || spec.Accelerator.GetClass() != "ascend-910b3-1-2" {
		t.Fatalf("half workspace did not reconcile to sliced worker: %+v", spec)
	}
	if spec := slicedCluster.workspace(quarter["id"].(string)); spec == nil || spec.Accelerator.GetClass() != "ascend-910b3-1-4" {
		t.Fatalf("quarter workspace did not reconcile to sliced worker: %+v", spec)
	}

	// Second 1/2 must be rejected (worker_full).
	oversell := e.POST("/v1/workspaces", alice, map[string]any{
		"name": "half-2", "template_id": tmpl, "worker_id": slicedID, "accelerator": "ascend-910b3-1-2",
	})
	expect(t, oversell.status, http.StatusConflict, oversell.body)
	expect(t, oversell.get("code").(string), "worker_full")

	// /v1/workers/locations reports 1/2: 0, 1/4: 1, 1/8: 2, exposes description, and never leaks K8s keys.
	locs := e.GET("/v1/workers/locations", alice)
	expect(t, locs.status, http.StatusOK, locs.body)
	locsRaw, _ := json.Marshal(locs.body)
	for _, secret := range []string{"huawei.com/Ascend910B3", "extra_resources", "scheduler_name", "annotations"} {
		if strings.Contains(string(locsRaw), secret) {
			t.Fatalf("/v1/workers/locations leaked %q: %s", secret, locsRaw)
		}
	}
	var found bool
	for _, item := range locs.body.([]any) {
		if dig(item, "id").(string) != slicedID {
			continue
		}
		found = true
		avail := map[string]int64{}
		descs := map[string]string{}
		for _, detail := range dig(item, "accelerator_details").([]any) {
			name := dig(detail, "name").(string)
			avail[name] = num(dig(detail, "available"))
			if d, ok := dig(detail, "description").(string); ok {
				descs[name] = d
			}
		}
		if avail["ascend-910b3-1-2"] != 0 || avail["ascend-910b3-1-4"] != 1 || avail["ascend-910b3-1-8"] != 2 {
			t.Fatalf("locations shared available = %v, want 1-2:0 1-4:1 1-8:2", avail)
		}
		if descs["ascend-910b3-1-4"] != "16 GB HBM" || descs["ascend-910b3-1-2"] != "32 GB HBM" {
			t.Fatalf("locations descriptions = %v", descs)
		}
	}
	if !found {
		t.Fatal("sliced worker not found in /v1/workers/locations")
	}
}

// Mount.SubPath requires worker feature mount.sub_path.v1; outdated agents that do
// not advertise it are rejected across create, start, update, restart, and remount.
func TestWorkers_MountSubPathOutdatedAgent(t *testing.T) {
	e := setup(t)
	cfg := worker.DefaultConfig()
	cfg.VolumeClasses = append(cfg.VolumeClasses, worker.VolumeClass{Name: "nfs", StorageClass: "nfs", Shared: true})
	e.configure("worker", cfg)
	alice, template := e.alice(), e.template()

	modern := e.enroll("modern-subpath", "ws.modsub.example.org")
	vol := e.POST("/v1/volumes", alice, map[string]any{
		"name": "course-shared", "size_mb": 1024, "class": "nfs", "worker_id": modern.id,
	})
	expect(t, vol.status, http.StatusCreated, vol.body)
	volID := vol.get("id").(string)
	e.reconcile()

	wsStopped := e.workspace(alice, template, map[string]any{
		"name": "stopped-sub", "start": false,
		"volumes": []any{map[string]any{"volume_id": volID, "mount_path": "/data", "sub_path": "c1/s1"}},
	})
	wsStoppedID := wsStopped["id"].(string)

	wsRunning := e.workspace(alice, template, map[string]any{
		"name": "running-sub", "start": true,
		"volumes": []any{map[string]any{"volume_id": volID, "mount_path": "/data", "sub_path": "c1/s2"}},
	})
	wsRunningID := wsRunning["id"].(string)

	wsPlain := e.workspace(alice, template, map[string]any{
		"name": "plain", "start": false, "worker_id": modern.id,
	})
	wsPlainID := wsPlain["id"].(string)

	wsLocal := e.workspace(alice, template, map[string]any{
		"name": "local-running", "start": true, "worker_id": e.local.String(),
	})
	wsLocalID := wsLocal["id"].(string)

	// Downgrade the worker's agent to one that lacks mount.sub_path.v1.
	modern.stop()
	modern.features = slices.Clone(worker.Baseline)
	_, stopDown := e.runAgent(modern.token, "modern-subpath", "ws.modsub.example.org", modern.fakeCluster)
	defer stopDown()
	e.eventually("downgraded agent drops mount.sub_path.v1", func() bool {
		return !e.fleet.Registry.HasFeature(mustUUID(t, modern.id), worker.Workspace, worker.MountSubPath)
	})

	createFail := e.POST("/v1/workspaces", alice, map[string]any{
		"name": "blocked", "template_id": template,
		"volumes": []any{map[string]any{"volume_id": volID, "mount_path": "/data", "sub_path": "c1/s3"}},
	})
	expect(t, createFail.status, http.StatusUnprocessableEntity, createFail.body)
	expect(t, createFail.get("code"), any("worker_outdated"), createFail.body)

	startFail := e.POST("/v1/workspaces/"+wsStoppedID+"/start", alice, nil)
	expect(t, startFail.status, http.StatusUnprocessableEntity, startFail.body)
	expect(t, startFail.get("code"), any("worker_outdated"), startFail.body)

	patchFail := e.PATCH("/v1/workspaces/"+wsStoppedID, alice, map[string]any{"name": "renamed"})
	expect(t, patchFail.status, http.StatusUnprocessableEntity, patchFail.body)
	expect(t, patchFail.get("code"), any("worker_outdated"), patchFail.body)

	restartBatch := e.POST("/v1/workspaces/batch", alice, map[string]any{
		"ids": []string{wsLocalID, wsRunningID}, "action": "restart",
	})
	expect(t, restartBatch.status, http.StatusOK, restartBatch.body)
	expect(t, restartBatch.get("succeeded", 0), any(wsLocalID), restartBatch.body)
	expect(t, restartBatch.get("failed", wsRunningID, "code"), any("worker_outdated"), restartBatch.body)

	remountFail := e.PUT("/v1/workspaces/"+wsPlainID+"/mounts", alice, map[string]any{
		"mounts": []any{map[string]any{"volume_id": volID, "mount_path": "/data", "sub_path": "c1/s4"}},
	})
	expect(t, remountFail.status, http.StatusUnprocessableEntity, remountFail.body)
	expect(t, remountFail.get("code"), any("worker_outdated"), remountFail.body)
}

func TestWorkers_RequestsRoundPerPodAndShortfallsRepeat(t *testing.T) {
	e := setup(t)
	root, alice := e.admin(), e.alice()
	id := e.GET("/v1/workers/locations", alice).get(0, "id").(string)
	e.exec(`UPDATE workers SET inventory = jsonb_set('{"cpu_m": 4000, "memory_mb": 16384, "largest_cpu_m": 4000,
		"largest_memory_mb": 8192}', '{reported_at}', to_jsonb(now())) WHERE id = $1`, id)
	set := func(cpu, memory int) string {
		t.Helper()
		r := e.PATCH("/v1/workers/"+id, root, map[string]any{"overrides": map[string]any{
			"cpu_overcommit": 10, "memory_overcommit": 4,
			"capacity": map[string]any{"cpu_m": cpu, "memory_mb": memory},
		}})
		expect(t, r.status, http.StatusOK, r.body)
		return r.get("shortfall").(string)
	}
	template := e.publish(root, "name: rounded\nimage: nginx\nhealth: \"\"\nhome: \"\"\nresources:\n  cpu: 1\n  memory: 1Gi\n", "public")
	create := func() response {
		return e.POST("/v1/workspaces", alice, map[string]any{"name": "pod", "template_id": template, "worker_id": id,
			"cpu_m": 101, "memory_mb": 129})
	}
	expect(t, set(32, 100), "")
	first := create()
	expect(t, first.status, http.StatusCreated, first.body)
	expect(t, create().status, http.StatusCreated)
	expect(t, create().get("code"), any("worker_full"))
	expect(t, set(33, 98), "")
	expect(t, create().get("code"), any("worker_full"))
	expect(t, set(33, 99), "")
	expect(t, create().status, http.StatusCreated)
	path := "/v1/workspaces/" + first.get("id").(string)
	expect(t, e.PATCH(path, alice, map[string]any{"cpu_m": 110, "memory_mb": 132}).status, http.StatusOK)
	expect(t, e.PATCH(path, alice, map[string]any{"cpu_m": 111}).get("code"), any("worker_full"))
	expect(t, e.PATCH(path, alice, map[string]any{"memory_mb": 133}).get("code"), any("worker_full"))
	for range 2 {
		lacks := set(32, 98)
		if !strings.Contains(lacks, "33 mCPU requested of 32") || !strings.Contains(lacks, "99 MiB requested of 98") {
			t.Fatalf("shortfall = %q", lacks)
		}
		expect(t, set(32, 98), lacks)
		expect(t, set(33, 99), "")
	}
	var notices int
	e.scan(&notices, "SELECT count(*) FROM events WHERE type = 'worker.short'")
	expect(t, notices, 2)
}

func TestWorkers_ConcurrentBatchesLockCapacityInWorkerOrder(t *testing.T) {
	e := setup(t)
	root := e.admin()
	workers := []string{}
	for _, name := range []string{"a", "b"} {
		out := e.POST("/v1/workers", root, map[string]any{"name": "batch-" + name})
		expect(t, out.status, http.StatusCreated, out.body)
		id := out.get("worker", "id").(string)
		workers = append(workers, id)
		expect(t, e.PATCH("/v1/workers/"+id, root, map[string]any{
			"overrides": map[string]any{"capacity": map[string]any{"cpu_m": 4000}},
		}).status, http.StatusOK)
	}
	slices.Sort(workers)
	template := e.publish(root, "name: batch\nimage: nginx\nhealth: \"\"\nhome: \"\"\nresources:\n  cpu: 1\n  memory: 1Gi\n", "public")
	users := []headers{e.alice(), e.user("bob")}
	batches := make([][]string, len(users))
	for i, user := range users {
		for _, id := range workers {
			ws := e.workspace(user, template, map[string]any{"start": false, "worker_id": id})
			batches[i] = append(batches[i], ws["id"].(string))
		}
		slices.Sort(batches[i])
		for j, id := range batches[i] {
			e.exec("UPDATE workspaces SET worker_id = $2 WHERE id = $1", id, workers[(i+j)%2])
		}
	}
	holder, err := e.app.Deps.Pool.Begin(e.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = holder.Rollback(e.ctx) }()
	if _, err := holder.Exec(e.ctx, "SELECT pg_advisory_xact_lock(hashtextextended('worker:capacity:' || $1::text, 0))", workers[0]); err != nil {
		t.Fatal(err)
	}
	results := make(chan response, len(users))
	for i, user := range users {
		go func() {
			results <- e.POST("/v1/workspaces/batch", user, map[string]any{"action": "start", "ids": batches[i]})
		}()
	}
	e.eventually("both teams wait for the same first worker", func() bool {
		var waiting int
		e.scan(&waiting, `SELECT count(*) FROM pg_locks g JOIN pg_locks w USING (locktype, database, classid, objid, objsubid)
			WHERE g.locktype = 'advisory' AND g.pid = $1 AND g.granted AND NOT w.granted`, holder.Conn().PgConn().PID())
		return waiting == 2
	})
	var free bool
	err = holder.QueryRow(e.ctx, "SELECT pg_try_advisory_xact_lock(hashtextextended('worker:capacity:' || $1::text, 0))", workers[1]).Scan(&free)
	if err != nil {
		t.Fatal(err)
	}
	expect(t, free, true)
	if err := holder.Commit(e.ctx); err != nil {
		t.Fatal(err)
	}
	for range users {
		done := <-results
		expect(t, done.status, http.StatusOK, done.body)
		expect(t, len(done.get("succeeded").([]any)), 2, done.body)
	}
}

func TestWorkers_LogicalCapacityLimitsOnSharedCluster(t *testing.T) {
	e := setup(t)
	root, alice := e.admin(), e.alice()

	// Disable overcommit and configure two accelerator classes for deterministic limits.
	cfg := worker.DefaultConfig()
	cfg.CPUOvercommit = 1
	cfg.MemoryOvercommit = 1
	cfg.Accelerators = []worker.AcceleratorClass{
		{
			Name: "nvidia", Title: "NVIDIA GPU", Resource: "nvidia.com/gpu",
			ExtraResources: map[string]int64{}, Annotations: map[string]string{},
			NodeSelector: map[string]string{}, Tolerations: []worker.Toleration{},
		},
		{
			Name: "h100", Title: "NVIDIA H100", Resource: "nvidia.com/h100",
			ExtraResources: map[string]int64{}, Annotations: map[string]string{},
			NodeSelector: map[string]string{}, Tolerations: []worker.Toleration{},
		},
	}
	e.configure("worker", cfg)

	// Two logical workers sharing one physical 64-core / 256 GiB / 8-GPU Kubernetes cluster.
	sharedInv := func() *workerv1.Inventory {
		return &workerv1.Inventory{
			CpuM: 64000, MemoryMb: 262144, LargestCpuM: 64000, LargestMemoryMb: 262144,
			Accelerators: map[string]uint32{"nvidia": 8, "h100": 4},
		}
	}

	w1Created := e.POST("/v1/workers", root, map[string]any{"name": "shared-a"})
	expect(t, w1Created.status, http.StatusCreated, w1Created.body)
	w1ID := w1Created.get("worker", "id").(string)
	w1Cluster := &fakeCluster{FakeDriver: fakeDriver(), inventory: sharedInv()}
	_, stopW1 := e.runAgent(w1Created.get("token").(string), "shared-a", "ws.shared-a.example.org", w1Cluster)
	defer stopW1()

	w2Created := e.POST("/v1/workers", root, map[string]any{"name": "shared-b"})
	expect(t, w2Created.status, http.StatusCreated, w2Created.body)
	w2ID := w2Created.get("worker", "id").(string)
	w2Cluster := &fakeCluster{FakeDriver: fakeDriver(), inventory: sharedInv()}
	_, stopW2 := e.runAgent(w2Created.get("token").(string), "shared-b", "ws.shared-b.example.org", w2Cluster)
	defer stopW2()

	// Cordon local worker so placement only considers shared-a and shared-b.
	e.exec("UPDATE workers SET state = 'cordoned' WHERE name = 'local'")

	e.eventually("shared workers report physical inventory", func() bool {
		return num(e.worker(w1ID).get("inventory", "cpu_m")) == 64000 &&
			num(e.worker(w2ID).get("inventory", "cpu_m")) == 64000
	})

	// Set tight logical capacity caps on shared-a (2 cores, 4 GiB, 6 GiB storage, 1 nvidia, 0 h100)
	// and larger caps on shared-b (4 cores, 8 GiB, 20 GiB storage, 2 nvidia, 1 h100).
	expect(t, e.PATCH("/v1/workers/"+w1ID, root, map[string]any{
		"overrides": map[string]any{
			"capacity": map[string]any{
				"cpu_m":        2000,
				"memory_mb":    4096,
				"storage_mb":   6144,
				"accelerators": map[string]any{"nvidia": 1, "h100": 0},
			},
		},
	}).status, http.StatusOK)
	expect(t, e.PATCH("/v1/workers/"+w2ID, root, map[string]any{
		"overrides": map[string]any{
			"capacity": map[string]any{
				"cpu_m":        4000,
				"memory_mb":    8192,
				"storage_mb":   20480,
				"accelerators": map[string]any{"nvidia": 2, "h100": 1},
			},
		},
	}).status, http.StatusOK)

	// Worker API exposes effective capped capacity alongside raw cluster inventory.
	w1 := e.worker(w1ID)
	expect(t, num(w1.get("capacity", "cpu_m")), int64(2000))
	expect(t, num(w1.get("capacity", "memory_mb")), int64(4096))
	expect(t, num(w1.get("capacity", "storage_mb")), int64(6144))
	expect(t, w1.get("capacity", "capped"), any(true))
	expect(t, num(w1.get("allocatable", "cpu_m")), int64(2000))
	expect(t, num(w1.get("allocatable", "memory_mb")), int64(4096))
	expect(t, num(w1.get("allocatable", "storage_mb")), int64(6144))

	// /v1/workers/locations reports capped accelerator totals (1 nvidia, 0 h100 on shared-a).
	locs := e.GET("/v1/workers/locations", alice)
	expect(t, locs.status, http.StatusOK, locs.body)
	for _, item := range locs.body.([]any) {
		if dig(item, "id").(string) != w1ID {
			continue
		}
		totals := map[string]int64{}
		for _, d := range dig(item, "accelerator_details").([]any) {
			totals[dig(d, "name").(string)] = num(dig(d, "total"))
		}
		if totals["nvidia"] != 1 || totals["h100"] != 0 {
			t.Fatalf("shared-a location totals = %v, want nvidia:1 h100:0", totals)
		}
	}

	// Generous team quota so worker logical caps are what bind.
	quota := map[string]any{"workspaces": 20, "cpu_m": 64000, "memory_mb": 262144, "storage_mb": 102400, "gpu": 16}
	expect(t, e.PATCH("/v1/teams/"+e.personal(alice), root, map[string]any{"quota": quota}).status, http.StatusOK)

	tmplPlain := e.publish(root, "name: plain\nimage: nginx\nhealth: \"\"\nhome: \"\"\nresources:\n  cpu: 1\n  memory: 1Gi\n", "public")
	tmplHome := e.publish(root, "name: with-home\nimage: nginx\nhealth: \"\"\nhome: /home/coder\nresources:\n  cpu: 1\n  memory: 1Gi\n  storage: 4Gi\n", "public")
	tmplGPU := e.publish(root, "name: gpu\nimage: nginx\nhealth: \"\"\nhome: \"\"\nresources:\n  cpu: 1\n  memory: 1Gi\n  accelerator: {classes: [nvidia, h100], count: 1}\n", "public")

	// 1. Disallowed accelerator (h100 capped at 0) is rejected on shared-a even though cluster reports 4.
	noH100 := e.POST("/v1/workspaces", alice, map[string]any{
		"name": "no-h100", "template_id": tmplGPU, "worker_id": w1ID, "accelerator": "h100",
	})
	expect(t, noH100.status, http.StatusConflict, noH100.body)
	expect(t, noH100.get("code"), any("worker_full"))

	// 2. Accelerator cap (1 nvidia on shared-a): first succeeds, second fails.
	gpu1 := e.POST("/v1/workspaces", alice, map[string]any{
		"name": "gpu-1", "template_id": tmplGPU, "worker_id": w1ID, "accelerator": "nvidia",
	})
	expect(t, gpu1.status, http.StatusCreated, gpu1.body)
	gpu2 := e.POST("/v1/workspaces", alice, map[string]any{
		"name": "gpu-2", "template_id": tmplGPU, "worker_id": w1ID, "accelerator": "nvidia",
	})
	expect(t, gpu2.status, http.StatusConflict, gpu2.body)
	expect(t, gpu2.get("code"), any("worker_full"))

	// Auto-placement with nvidia skips full shared-a and lands on shared-b.
	gpuAuto := e.POST("/v1/workspaces", alice, map[string]any{
		"name": "gpu-auto", "template_id": tmplGPU, "accelerator": "nvidia",
	})
	expect(t, gpuAuto.status, http.StatusCreated, gpuAuto.body)
	expect(t, gpuAuto.get("worker", "id"), any(w2ID))

	// 3. CPU/Memory cap on shared-a (2 cores / 4 GiB; gpu-1 uses 1 core / 1 GiB):
	//    1 core / 3 GiB fits; another 1 core fails.
	memFit := e.POST("/v1/workspaces", alice, map[string]any{
		"name": "mem-fit", "template_id": tmplPlain, "worker_id": w1ID, "cpu_m": 1000, "memory_mb": 3072,
	})
	expect(t, memFit.status, http.StatusCreated, memFit.body)
	cpuOver := e.POST("/v1/workspaces", alice, map[string]any{
		"name": "cpu-over", "template_id": tmplPlain, "worker_id": w1ID, "cpu_m": 1000, "memory_mb": 512,
	})
	expect(t, cpuOver.status, http.StatusConflict, cpuOver.body)
	expect(t, cpuOver.get("code"), any("worker_full"))

	// Stop both workspaces on shared-a to free compute while testing storage cap (6144 MiB).
	expect(t, e.POST("/v1/workspaces/"+gpu1.get("id").(string)+"/stop", alice, nil).status, http.StatusOK)
	expect(t, e.POST("/v1/workspaces/"+memFit.get("id").(string)+"/stop", alice, nil).status, http.StatusOK)

	// 4. Storage cap on shared-a (6144 MiB):
	//    Create 4096 MiB volume -> fits (4096 / 6144).
	vol1 := e.POST("/v1/volumes", alice, map[string]any{"name": "v1", "size_mb": 4096, "worker_id": w1ID})
	expect(t, vol1.status, http.StatusCreated, vol1.body)
	vol1ID := vol1.get("id").(string)

	//    Create another 3072 MiB volume -> exceeds 6144 -> rejected.
	volOver := e.POST("/v1/volumes", alice, map[string]any{"name": "v-over", "size_mb": 3072, "worker_id": w1ID})
	expect(t, volOver.status, http.StatusConflict, volOver.body)
	expect(t, volOver.get("code"), any("worker_full"))

	//    Resize v1 from 4096 -> 7168 exceeds 6144 -> rejected; 4096 -> 5120 fits.
	growOver := e.PATCH("/v1/volumes/"+vol1ID, alice, map[string]any{"size_mb": 7168})
	expect(t, growOver.status, http.StatusConflict, growOver.body)
	expect(t, growOver.get("code"), any("worker_full"))
	expect(t, e.PATCH("/v1/volumes/"+vol1ID, alice, map[string]any{"size_mb": 5120}).status, http.StatusOK)

	//    Workspace with 4096 MiB home volume on shared-a (5120 + 4096 > 6144) -> rejected.
	homeOver := e.POST("/v1/workspaces", alice, map[string]any{
		"name": "home-over", "template_id": tmplHome, "worker_id": w1ID, "storage_mb": 4096,
	})
	expect(t, homeOver.status, http.StatusConflict, homeOver.body)
	expect(t, homeOver.get("code"), any("worker_full"))

	//    Mounting an unbound 2048 MiB volume onto shared-a (5120 + 2048 > 6144) -> rejected.
	unbound := e.POST("/v1/volumes", alice, map[string]any{"name": "unbound-2g", "size_mb": 2048})
	expect(t, unbound.status, http.StatusCreated, unbound.body)
	bindOver := e.POST("/v1/workspaces", alice, map[string]any{
		"name": "bind-over", "template_id": tmplPlain, "worker_id": w1ID,
		"volumes": []any{map[string]any{"volume_id": unbound.get("id").(string), "mount_path": "/data"}},
	})
	expect(t, bindOver.status, http.StatusConflict, bindOver.body)
	expect(t, bindOver.get("code"), any("worker_full"))

	// 5. Lowering storage cap below currently allocated storage (5120 MiB) sets shortfall immediately.
	lowered := e.PATCH("/v1/workers/"+w1ID, root, map[string]any{
		"overrides": map[string]any{
			"capacity": map[string]any{
				"cpu_m":        2000,
				"memory_mb":    4096,
				"storage_mb":   2048,
				"accelerators": map[string]any{"nvidia": 1, "h100": 0},
			},
		},
	})
	expect(t, lowered.status, http.StatusOK, lowered.body)
	if sf, _ := lowered.get("shortfall").(string); !strings.Contains(sf, "5120 MiB storage allocated of 2048") {
		t.Fatalf("expected immediate storage shortfall after lowering cap, got %q", sf)
	}

	// 6. Concurrent admission against a capped worker must never oversubscribe its logical cap.
	w3Created := e.POST("/v1/workers", root, map[string]any{"name": "shared-race"})
	expect(t, w3Created.status, http.StatusCreated, w3Created.body)
	w3ID := w3Created.get("worker", "id").(string)
	// No agent connected (unreported inventory): logical caps must STILL be enforced!
	expect(t, e.PATCH("/v1/workers/"+w3ID, root, map[string]any{
		"overrides": map[string]any{
			"capacity": map[string]any{
				"cpu_m":        2000,
				"memory_mb":    4096,
				"storage_mb":   2048,
				"accelerators": map[string]any{"nvidia": 1},
			},
		},
	}).status, http.StatusOK)

	const callers = 6
	var wg sync.WaitGroup
	statuses := make([]int, callers)
	for i := range callers {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			res := e.POST("/v1/workspaces", alice, map[string]any{
				"name": fmt.Sprintf("race-%d", idx), "template_id": tmplGPU,
				"worker_id": w3ID, "accelerator": "nvidia",
			})
			statuses[idx] = res.status
		}(i)
	}
	wg.Wait()
	created := 0
	for _, code := range statuses {
		if code == http.StatusCreated {
			created++
		}
	}
	if created != 1 {
		t.Fatalf("concurrent capped-worker starts: %d succeeded (statuses=%v), want exactly 1", created, statuses)
	}
}
