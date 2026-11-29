package kubernetes

import (
	"encoding/json"
	"errors"
	"flag"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	corev1ac "k8s.io/client-go/applyconfigurations/core/v1"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/worker"
)

var update = flag.Bool("update", false, "rewrite testdata/manifests.json with what is built now")

// The golden file holds the objects built for each spec and cluster settings;
// review its diff when regenerating it with -update.
type golden struct {
	Workspaces []struct {
		Name    string          `json:"name"`
		Spec    json.RawMessage `json:"spec"`
		Cluster json.RawMessage `json:"cluster"`
		Objects []any           `json:"objects"`
	} `json:"workspaces"`
	Volumes []struct {
		Name    string          `json:"name"`
		Spec    json.RawMessage `json:"spec"`
		Cluster json.RawMessage `json:"cluster"`
		Object  any             `json:"object"`
	} `json:"volumes"`
}

var agent = Agent{Namespace: "idekube", Labels: map[string]string{"app.kubernetes.io/component": "agent"}}

func cluster(t *testing.T, raw json.RawMessage) worker.Config {
	cfg := worker.DefaultConfig()
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	return cfg
}

func generic(t *testing.T, v any) any {
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// normalize removes what server-side apply treats as absent anyway (empty
// lists and maps), the namespace the API call carries, and spells
// quantities canonically.
func normalize(node any, key string) any {
	switch value := node.(type) {
	case map[string]any:
		out := map[string]any{}
		for k, v := range value {
			if key == "metadata" && k == "namespace" {
				continue
			}
			if (k == "limits" || k == "requests") && v != nil {
				quantities := map[string]any{}
				for name, q := range v.(map[string]any) {
					quantity := resource.MustParse(q.(string))
					quantities[name] = quantity.String()
				}
				out[k] = quantities
				continue
			}
			if n := normalize(v, k); n != nil {
				out[k] = n
			}
		}
		if len(out) == 0 {
			return nil
		}
		return out
	case []any:
		if len(value) == 0 {
			return nil
		}
		out := make([]any, len(value))
		for i, v := range value {
			out[i] = normalize(v, key)
		}
		return out
	}
	return node
}

func TestObjectsMatchTheGoldenFile(t *testing.T) {
	raw, err := os.ReadFile("testdata/manifests.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases golden
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	for i, c := range cases.Workspaces {
		t.Run(c.Name, func(t *testing.T) {
			spec := &workerv1.WorkspaceSpec{}
			if err := protojson.Unmarshal(c.Spec, spec); err != nil {
				t.Fatal(err)
			}
			objects, err := BuildWorkspace(spec, cluster(t, c.Cluster), "ns", "http://agent.ns.svc:8081", Agent{}.Owned())
			if err != nil {
				t.Fatal(err)
			}
			policy, err := BuildNetworkPolicy(spec, "ns", agent, cluster(t, c.Cluster).DNS)
			if err != nil {
				t.Fatal(err)
			}
			got := []any{generic(t, objects.StatefulSet)}
			if objects.Secret != nil {
				got = append([]any{generic(t, objects.Secret)}, got...)
			}
			if objects.Service != nil {
				got = append(got, generic(t, objects.Service))
			}
			if policy != nil {
				got = append([]any{generic(t, policy)}, got...)
			}
			cases.Workspaces[i].Objects = got
			compare(t, got, c.Objects)
		})
	}
	for i, c := range cases.Volumes {
		t.Run(c.Name, func(t *testing.T) {
			spec := &workerv1.VolumeSpec{}
			if err := protojson.Unmarshal(c.Spec, spec); err != nil {
				t.Fatal(err)
			}
			claim, err := BuildVolume(spec, cluster(t, c.Cluster), "ns", Agent{}.Owned())
			if err != nil {
				t.Fatal(err)
			}
			got := generic(t, claim)
			cases.Volumes[i].Object = got
			compare(t, []any{got}, []any{c.Object})
		})
	}
	if *update {
		raw, err := json.MarshalIndent(cases, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile("testdata/manifests.json", append(raw, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestASpecAsksOnlyForWhatTheClusterOffers(t *testing.T) {
	cfg := worker.DefaultConfig()
	for name, spec := range map[string]*workerv1.WorkspaceSpec{
		"class":   {Id: "a", Accelerator: &workerv1.Accelerator{Class: "tpu", Count: 1}},
		"runtime": {Id: "a", Runtime: "kata"},
	} {
		_, err := BuildWorkspace(spec, cfg, "ns", "", Agent{}.Owned())
		if _, ok := errors.AsType[Unoffered](err); !ok {
			t.Errorf("%s: got %v, want Unoffered", name, err)
		}
	}
	if _, err := BuildWorkspace(&workerv1.WorkspaceSpec{Id: "a", Networks: []string{"lab"}}, cfg, "ns", "", Agent{}.Owned()); err == nil {
		t.Error("network: an unoffered network was attached")
	}
	if _, err := BuildVolume(&workerv1.VolumeSpec{Id: "v", SizeMb: 1, Class: "gold"}, cfg, "ns", Agent{}.Owned()); err == nil {
		t.Error("volume class: an unoffered class was provisioned")
	}
	none := &workerv1.WorkspaceSpec{Id: "a", Accelerator: &workerv1.Accelerator{Class: "tpu"}}
	if _, err := BuildWorkspace(none, cfg, "ns", "", Agent{}.Owned()); err != nil {
		t.Errorf("no devices of an unknown class is no request at all: %v", err)
	}
}

func compare(t *testing.T, got, want []any) {
	t.Helper()
	if *update {
		return
	}
	if len(got) != len(want) {
		t.Fatalf("got %d objects, want %d", len(got), len(want))
	}
	for i := range got {
		g, w := normalize(got[i], ""), normalize(want[i], "")
		if !reflect.DeepEqual(g, w) {
			gotJSON, _ := json.MarshalIndent(g, "", " ")
			wantJSON, _ := json.MarshalIndent(w, "", " ")
			t.Fatalf("object %d differs\ngot:  %s\nwant: %s", i, gotJSON, wantJSON)
		}
	}
}

func TestMirrorsRewriteOnlyTheConfiguredRegistry(t *testing.T) {
	mirrors := map[string]string{"docker.io": "registry.local/hub", "ghcr.io": "registry.local/ghcr/"}
	for image, want := range map[string]string{
		"ubuntu:24.04":                 "registry.local/hub/library/ubuntu:24.04",
		"valkey/valkey:8":              "registry.local/hub/valkey/valkey:8",
		"ghcr.io/org/image@sha256:abc": "registry.local/ghcr/org/image@sha256:abc",
		"localhost:5000/image":         "localhost:5000/image",
		"quay.io/org/image":            "quay.io/org/image",
	} {
		if got := Mirrored(image, mirrors); got != want {
			t.Errorf("Mirrored(%q) = %q, want %q", image, got, want)
		}
	}
}

// What changes while a workspace runs leaves its pod be: the rules it is
// reached by, and how many members its gang has.
func TestTheDigestOfASpecLeavesOutWhatChangesWhileItRuns(t *testing.T) {
	spec := &workerv1.WorkspaceSpec{Id: "w", Image: "i", Gang: &workerv1.Gang{Name: "g", Size: 2, Rank: 1}}
	grown := proto.CloneOf(spec)
	grown.Gang.Size = 3
	grown.Network = &workerv1.NetworkPolicy{}
	grown.SidecarTls = &workerv1.SidecarTLS{CaCert: "ca", Cert: "cert", Key: "key"}
	if SpecDigest(spec) != SpecDigest(grown) {
		t.Error("a gang resize, network policy or sidecar TLS rotation restarts its members")
	}
	moved := proto.CloneOf(spec)
	moved.Gang.Rank = 0
	if SpecDigest(spec) == SpecDigest(moved) {
		t.Error("a member that took another rank keeps its pod")
	}
	if spec.Gang.Size != 2 {
		t.Error("the digest changed the spec")
	}
}

// A workspace limited in what it sends and receives tells the network's
// bandwidth plugin, each way; one not limited tells nothing.
func TestBandwidthIsToldToTheNetworkPlugin(t *testing.T) {
	annotations := func(mbps uint32) map[string]string {
		spec := &workerv1.WorkspaceSpec{Id: "w", Image: "nginx", Port: 80, CpuM: 500, MemoryMb: 512, BandwidthMbps: mbps}
		objects, err := BuildWorkspace(spec, cluster(t, json.RawMessage(`{}`)), "ns", "http://agent.ns.svc:8081", Agent{}.Owned())
		if err != nil {
			t.Fatal(err)
		}
		return objects.StatefulSet.Spec.Template.Annotations
	}
	got := annotations(100)
	if got["kubernetes.io/ingress-bandwidth"] != "100M" || got["kubernetes.io/egress-bandwidth"] != "100M" {
		t.Fatalf("got %v", got)
	}
	if got := annotations(0); got["kubernetes.io/ingress-bandwidth"] != "" {
		t.Fatalf("an unlimited workspace is limited: %v", got)
	}
}

func TestMultiAcceleratorMergesResourcesSelectorsAndTolerations(t *testing.T) {
	cfg := worker.DefaultConfig()
	cfg.NodeSelector = map[string]string{"pool": "compute"}
	cfg.Accelerators = []worker.AcceleratorClass{
		{
			Name: "a100", Resource: "nvidia.com/gpu", RuntimeClass: "nvidia",
			NodeSelector: map[string]string{"gpu-tier": "high", "zone": "a"},
			Tolerations: []worker.Toleration{
				{Key: "accelerator", Operator: "Exists", Effect: "NoSchedule"},
				{Key: "nvidia.com/gpu", Operator: "Exists", Effect: "NoSchedule"},
			},
		},
		{
			Name: "npu", Resource: "huawei.com/Ascend910",
			NodeSelector: map[string]string{"npu": "true", "zone": "a"},
			Tolerations: []worker.Toleration{
				{Key: "accelerator", Operator: "Exists", Effect: "NoSchedule"},
				{Key: "huawei.com/Ascend910", Operator: "Exists", Effect: "NoSchedule"},
			},
		},
		{
			Name: "a100-mig", Resource: "nvidia.com/gpu",
			NodeSelector: map[string]string{"mig": "enabled"},
		},
	}

	spec := &workerv1.WorkspaceSpec{
		Id: "multi", Image: "nginx", Port: 80, CpuM: 1000, MemoryMb: 1024,
		Accelerators: []*workerv1.Accelerator{
			{Class: "a100", Count: 2},
			{Class: "npu", Count: 1},
			{Class: "a100-mig", Count: 1},
		},
	}
	objects, err := BuildWorkspace(spec, cfg, "ns", "http://agent.ns.svc:8081", Agent{}.Owned())
	if err != nil {
		t.Fatalf("BuildWorkspace failed: %v", err)
	}
	pod := objects.StatefulSet.Spec.Template.Spec
	limits := pod.Containers[0].Resources.Limits
	if got := (*limits)["nvidia.com/gpu"]; got.Value() != 3 {
		t.Errorf("nvidia.com/gpu limit = %s, want 3", got.String())
	}
	if got := (*limits)["huawei.com/Ascend910"]; got.Value() != 1 {
		t.Errorf("huawei.com/Ascend910 limit = %s, want 1", got.String())
	}
	wantSelector := map[string]string{"pool": "compute", "gpu-tier": "high", "zone": "a", "npu": "true", "mig": "enabled"}
	if !reflect.DeepEqual(pod.NodeSelector, wantSelector) {
		t.Errorf("nodeSelector = %v, want %v", pod.NodeSelector, wantSelector)
	}
	if pod.RuntimeClassName == nil || *pod.RuntimeClassName != "nvidia" {
		t.Errorf("runtimeClassName = %v, want nvidia", pod.RuntimeClassName)
	}
	if len(pod.Tolerations) != 3 {
		t.Errorf("tolerations = %d (want 3 deduplicated)", len(pod.Tolerations))
	}
}

func TestMultiAcceleratorRejectsConflicts(t *testing.T) {
	cfg := worker.DefaultConfig()
	cfg.Runtimes = []string{"custom"}
	cfg.Accelerators = []worker.AcceleratorClass{
		{Name: "a", Resource: "r/a", RuntimeClass: "rt-a", NodeSelector: map[string]string{"arch": "x86"}},
		{Name: "b", Resource: "r/b", RuntimeClass: "rt-b", NodeSelector: map[string]string{"arch": "x86"}},
		{Name: "c", Resource: "r/c", NodeSelector: map[string]string{"arch": "arm"}},
	}

	// Conflicting NodeSelector values.
	_, err := BuildWorkspace(&workerv1.WorkspaceSpec{
		Id: "sel", Image: "nginx", Port: 80, CpuM: 500, MemoryMb: 512,
		Accelerators: []*workerv1.Accelerator{{Class: "a", Count: 1}, {Class: "c", Count: 1}},
	}, cfg, "ns", "", Agent{}.Owned())
	if _, ok := errors.AsType[Unoffered](err); !ok || err.Error() != worker.AcceleratorConflict {
		t.Errorf("nodeSelector conflict: got %v, want Unoffered(%q)", err, worker.AcceleratorConflict)
	}

	// Conflicting RuntimeClass values when template leaves runtime empty.
	_, err = BuildWorkspace(&workerv1.WorkspaceSpec{
		Id: "rt", Image: "nginx", Port: 80, CpuM: 500, MemoryMb: 512,
		Accelerators: []*workerv1.Accelerator{{Class: "a", Count: 1}, {Class: "b", Count: 1}},
	}, cfg, "ns", "", Agent{}.Owned())
	if _, ok := errors.AsType[Unoffered](err); !ok || err.Error() != worker.AcceleratorConflict {
		t.Errorf("runtime conflict: got %v, want Unoffered(%q)", err, worker.AcceleratorConflict)
	}

	// Explicit spec.Runtime resolves runtime conflict between accelerator classes.
	objs, err := BuildWorkspace(&workerv1.WorkspaceSpec{
		Id: "rt-explicit", Image: "nginx", Port: 80, CpuM: 500, MemoryMb: 512, Runtime: "custom",
		Accelerators: []*workerv1.Accelerator{{Class: "a", Count: 1}, {Class: "b", Count: 1}},
	}, cfg, "ns", "", Agent{}.Owned())
	if err != nil {
		t.Fatalf("explicit runtime should override class runtimes: %v", err)
	}
	if got := objs.StatefulSet.Spec.Template.Spec.RuntimeClassName; got == nil || *got != "custom" {
		t.Errorf("runtimeClassName = %v, want custom", got)
	}
}

func TestMountPathValidationAndSidecarIsolation(t *testing.T) {
	cfg := worker.DefaultConfig()
	rejectedPaths := []string{
		"/",
		"/bin",
		"/bin/sh",
		"/sbin",
		"/usr",
		"/usr/local/bin",
		"/lib",
		"/lib64",
		"/etc",
		"/etc/idekube/startup.bash",
		"/proc",
		"/proc/self",
		"/sys",
		"/dev",
		"/run",
		"/run/idekube",
		"/var/run",
		"/var/run/docker.sock",
		"/boot",
		"/root",
		"/root/.ssh",
		"relative/path",
		"/home/../etc",
		"/home/idekube/",
		"/mnt/x,/etc/idekube/tls",
	}
	for _, p := range rejectedPaths {
		spec := &workerv1.WorkspaceSpec{
			Id: "bad", Image: "nginx", Port: 80, CpuM: 500, MemoryMb: 512,
			Mounts: []*workerv1.Mount{{VolumeId: "v1", Path: p}},
		}
		_, err := BuildWorkspace(spec, cfg, "ns", "http://agent:8081", Agent{}.Owned())
		if err == nil {
			t.Errorf("BuildWorkspace accepted dangerous mount path %q", p)
			continue
		}
		if _, ok := errors.AsType[Unoffered](err); !ok {
			t.Errorf("BuildWorkspace(%q) returned %T, want Unoffered", p, err)
		}
	}

	spec := &workerv1.WorkspaceSpec{
		Id: "iso", Image: "nginx", Port: 80, CpuM: 500, MemoryMb: 512,
		Mounts: []*workerv1.Mount{
			{VolumeId: "v1", Path: "/home/idekube"},
			{VolumeId: "v2", Path: "/mnt/data"},
		},
	}
	objs, err := BuildWorkspace(spec, cfg, "ns", "http://agent:8081", Agent{}.Owned())
	if err != nil {
		t.Fatalf("BuildWorkspace valid mounts failed: %v", err)
	}
	podSpec := objs.StatefulSet.Spec.Template.Spec
	if podSpec.SecurityContext == nil || podSpec.SecurityContext.SeccompProfile == nil ||
		podSpec.SecurityContext.SeccompProfile.Type == nil || *podSpec.SecurityContext.SeccompProfile.Type != "RuntimeDefault" {
		t.Fatalf("pod seccompProfile = %+v, want RuntimeDefault", podSpec.SecurityContext)
	}
	wsContainer := podSpec.Containers[0]
	if wsContainer.SecurityContext == nil || wsContainer.SecurityContext.Capabilities == nil {
		t.Fatal("workspace container missing securityContext capabilities")
	}
	gotDrop := wsContainer.SecurityContext.Capabilities.Drop
	wantDrop := map[string]bool{"NET_RAW": true, "MKNOD": true, "AUDIT_WRITE": true}
	for _, capName := range gotDrop {
		delete(wantDrop, string(capName))
	}
	if len(wantDrop) != 0 {
		t.Fatalf("workspace container missing dropped capabilities: %v (got %v)", wantDrop, gotDrop)
	}

	sc := podSpec.InitContainers[0]
	if sc.StartupProbe == nil || sc.StartupProbe.FailureThreshold == nil || *sc.StartupProbe.FailureThreshold != 90 {
		t.Fatalf("sidecar startupProbe.FailureThreshold = %+v, want 90", sc.StartupProbe)
	}
	var gotJSON string
	for _, e := range sc.Env {
		if e.Name != nil && *e.Name == "IDEKUBE_MOUNTS" {
			t.Fatal("sidecar emitted legacy IDEKUBE_MOUNTS instead of IDEKUBE_MOUNTS_JSON")
		}
		if e.Name != nil && *e.Name == "IDEKUBE_MOUNTS_JSON" && e.Value != nil {
			gotJSON = *e.Value
		}
	}
	var mapped []worker.SidecarMount
	if err := json.Unmarshal([]byte(gotJSON), &mapped); err != nil {
		t.Fatalf("IDEKUBE_MOUNTS_JSON invalid (%q): %v", gotJSON, err)
	}
	wantMapped := []worker.SidecarMount{
		{Path: "/home/idekube", Disk: "/volumes/0"},
		{Path: "/mnt/data", Disk: "/volumes/1"},
	}
	if !reflect.DeepEqual(mapped, wantMapped) {
		t.Fatalf("IDEKUBE_MOUNTS_JSON = %+v, want %+v", mapped, wantMapped)
	}
	for _, vm := range sc.VolumeMounts {
		if vm.Name != nil && (*vm.Name == "vol-v1" || *vm.Name == "vol-v2") {
			if vm.MountPath == nil || (*vm.MountPath != "/volumes/0" && *vm.MountPath != "/volumes/1") {
				t.Fatalf("sidecar user volume %s mounted at %v, want /volumes/<index>", *vm.Name, vm.MountPath)
			}
		}
	}
}

func TestTaskRootFeatureAndSpecDigest(t *testing.T) {
	d := &Driver{}
	if !slices.Contains(d.Features(), worker.TaskRoot) {
		t.Fatalf("Driver.Features() = %v, missing %s", d.Features(), worker.TaskRoot)
	}
	base := &workerv1.WorkspaceSpec{Id: "ws1", Image: "nginx", Port: 80, CpuM: 500, MemoryMb: 512}
	withRoot := &workerv1.WorkspaceSpec{Id: "ws1", Image: "nginx", Port: 80, CpuM: 500, MemoryMb: 512, RootTasks: true}
	if SpecDigest(base) == SpecDigest(withRoot) {
		t.Fatal("SpecDigest must change when RootTasks flips so StatefulSet recreates cleanly")
	}
}

func TestBuildWorkspaceExternalVolumeClaimName(t *testing.T) {
	cfg := worker.DefaultConfig()
	base := &workerv1.WorkspaceSpec{
		Id: "ws1", Running: true, Image: "coder", Port: 8080, CpuM: 1000, MemoryMb: 1024,
		SidecarImage: "sidecar:latest",
		Mounts: []*workerv1.Mount{
			{VolumeId: "home000001", Path: "/home/idekube"},
			{VolumeId: "ext0000001", Path: "/data/assets", ReadOnly: true, ClaimName: "pvc-assets.shared-1"},
		},
	}
	objects, err := BuildWorkspace(base, cfg, "workspaces", "http://agent:8081", Agent{}.Owned())
	if err != nil {
		t.Fatal(err)
	}
	podSpec := objects.StatefulSet.Spec.Template.Spec
	claimsByVol := map[string]string{}
	for _, v := range podSpec.Volumes {
		if v.Name != nil && v.PersistentVolumeClaim != nil && v.PersistentVolumeClaim.ClaimName != nil {
			claimsByVol[*v.Name] = *v.PersistentVolumeClaim.ClaimName
		}
	}
	if claimsByVol["vol-home000001"] != "vol-home000001" {
		t.Fatalf("managed mount claim = %q, want vol-home000001", claimsByVol["vol-home000001"])
	}
	if claimsByVol["vol-ext0000001"] != "pvc-assets.shared-1" {
		t.Fatalf("external mount claim = %q, want pvc-assets.shared-1", claimsByVol["vol-ext0000001"])
	}
	// Both workspace and sidecar containers reference the volume by its bounded vol-<id> name.
	foundWS, foundSC := false, false
	for _, vm := range podSpec.Containers[0].VolumeMounts {
		if vm.Name != nil && *vm.Name == "vol-ext0000001" && vm.MountPath != nil && *vm.MountPath == "/data/assets" && vm.ReadOnly != nil && *vm.ReadOnly {
			foundWS = true
		}
	}
	for _, vm := range podSpec.InitContainers[0].VolumeMounts {
		if vm.Name != nil && *vm.Name == "vol-ext0000001" && vm.ReadOnly != nil && *vm.ReadOnly {
			foundSC = true
		}
	}
	if !foundWS || !foundSC {
		t.Fatalf("external mount missing from containers: workspace=%v sidecar=%v", foundWS, foundSC)
	}

	// Changing ClaimName changes SpecDigest so pods roll cleanly.
	other := proto.CloneOf(base)
	other.Mounts[1].ClaimName = "pvc-assets.shared-2"
	if SpecDigest(base) == SpecDigest(other) {
		t.Fatal("SpecDigest did not change when Mount.ClaimName changed")
	}

	// Invalid ClaimName is rejected with Unoffered.
	for _, bad := range []string{"vol-abc123", "BAD_NAME", "a..b"} {
		badSpec := proto.CloneOf(base)
		badSpec.Mounts[1].ClaimName = bad
		if _, err := BuildWorkspace(badSpec, cfg, "workspaces", "http://agent:8081", Agent{}.Owned()); err == nil {
			t.Fatalf("BuildWorkspace accepted invalid ClaimName %q", bad)
		} else if _, ok := errors.AsType[Unoffered](err); !ok {
			t.Fatalf("BuildWorkspace(%q) err = %v, want Unoffered", bad, err)
		}
	}
}

func TestSlicedAcceleratorsAscendAndHAMiManifests(t *testing.T) {
	cfg := worker.DefaultConfig()
	cfg.Networks = []string{"lab"}
	cfg.Accelerators = []worker.AcceleratorClass{
		{
			Name:           "ascend-910b3-1-4",
			Title:          "Ascend 910B3 1/4",
			Description:    "16 GB HBM",
			Resource:       "huawei.com/Ascend910B3",
			ExtraResources: map[string]int64{"huawei.com/Ascend910B3-memory": 16000},
			NodeSelector:   map[string]string{"accelerator": "ascend-910b3"},
		},
		{
			Name:           "a100-1-4",
			Title:          "NVIDIA A100 1/4",
			Description:    "20 GB VRAM",
			Resource:       "nvidia.com/gpu",
			ExtraResources: map[string]int64{"nvidia.com/gpumem": 20480, "nvidia.com/gpucores": 25},
			SchedulerName:  "hami-scheduler",
			Annotations: map[string]string{
				"nvidia.com/use-gputype":          "A100",
				"idekube.io/sidecar-mtls":         "0",
				"kubernetes.io/ingress-bandwidth": "999999M",
				"k8s.v1.cni.cncf.io/networks":     "evil",
			},
			NodeSelector: map[string]string{"gpu-model": "a100"},
		},
	}

	t.Run("Ascend 910B3 emits matching requests and limits multiplied by count", func(t *testing.T) {
		spec := &workerv1.WorkspaceSpec{
			Id: "ascend", Image: "nginx", Port: 80, CpuM: 1000, MemoryMb: 1024,
			Accelerator: &workerv1.Accelerator{Class: "ascend-910b3-1-4", Count: 2},
		}
		objs, err := BuildWorkspace(spec, cfg, "ns", "http://agent:8081", Agent{}.Owned())
		if err != nil {
			t.Fatalf("BuildWorkspace failed: %v", err)
		}
		res := objs.StatefulSet.Spec.Template.Spec.Containers[0].Resources
		for _, check := range []struct {
			key  corev1.ResourceName
			want int64
		}{
			{"huawei.com/Ascend910B3", 2},
			{"huawei.com/Ascend910B3-memory", 32000},
		} {
			if got := (*res.Limits)[check.key]; got.Value() != check.want {
				t.Errorf("limit %s = %s, want %d", check.key, got.String(), check.want)
			}
			if got := (*res.Requests)[check.key]; got.Value() != check.want {
				t.Errorf("request %s = %s, want %d", check.key, got.String(), check.want)
			}
		}
	})

	t.Run("HAMi vGPU applies schedulerName, extra resources, and safe annotations without overwriting platform ones", func(t *testing.T) {
		spec := &workerv1.WorkspaceSpec{
			Id: "hami", Image: "nginx", Port: 80, CpuM: 1000, MemoryMb: 1024,
			BandwidthMbps: 100,
			Networks:      []string{"lab"},
			SidecarTls:    &workerv1.SidecarTLS{CaCert: "ca", Cert: "cert", Key: "key"},
			Accelerator:   &workerv1.Accelerator{Class: "a100-1-4", Count: 1},
		}
		objs, err := BuildWorkspace(spec, cfg, "ns", "http://agent:8081", Agent{}.Owned())
		if err != nil {
			t.Fatalf("BuildWorkspace failed: %v", err)
		}
		tpl := objs.StatefulSet.Spec.Template
		pod := tpl.Spec
		if pod.SchedulerName == nil || *pod.SchedulerName != "hami-scheduler" {
			t.Fatalf("schedulerName = %v, want hami-scheduler", pod.SchedulerName)
		}
		res := pod.Containers[0].Resources
		for _, check := range []struct {
			key  corev1.ResourceName
			want int64
		}{
			{"nvidia.com/gpu", 1},
			{"nvidia.com/gpumem", 20480},
			{"nvidia.com/gpucores", 25},
		} {
			if got := (*res.Limits)[check.key]; got.Value() != check.want {
				t.Errorf("limit %s = %s, want %d", check.key, got.String(), check.want)
			}
			if got := (*res.Requests)[check.key]; got.Value() != check.want {
				t.Errorf("request %s = %s, want %d", check.key, got.String(), check.want)
			}
		}
		if tpl.Annotations["nvidia.com/use-gputype"] != "A100" {
			t.Errorf("nvidia.com/use-gputype = %q, want A100", tpl.Annotations["nvidia.com/use-gputype"])
		}
		if tpl.Annotations[SidecarMTLSAnnotation] != "1" {
			t.Errorf("platform annotation %s overwritten: %q", SidecarMTLSAnnotation, tpl.Annotations[SidecarMTLSAnnotation])
		}
		if tpl.Annotations[ingressBandwidth] != "100M" {
			t.Errorf("platform annotation %s overwritten: %q", ingressBandwidth, tpl.Annotations[ingressBandwidth])
		}
		if tpl.Annotations[multusNetworks] != "lab" {
			t.Errorf("platform annotation %s overwritten: %q", multusNetworks, tpl.Annotations[multusNetworks])
		}
	})
}

func TestBuildWorkspaceMountSubPathAndDedup(t *testing.T) {
	if !slices.Contains((&Driver{}).Features(), worker.MountSubPath) {
		t.Fatalf("Driver.Features() = %v, missing %s", (&Driver{}).Features(), worker.MountSubPath)
	}
	cfg := worker.DefaultConfig()
	spec := &workerv1.WorkspaceSpec{
		Id: "ws-sub", Running: true, Image: "coder", Port: 8080, CpuM: 1000, MemoryMb: 1024,
		SidecarImage: "sidecar:latest",
		Mounts: []*workerv1.Mount{
			{VolumeId: "home000001", Path: "/home/idekube"},
			{VolumeId: "shared0001", Path: "/home/idekube/lab", ClaimName: "pvc-course", SubPath: "cs101/lab1/stu42"},
			{VolumeId: "shared0001", Path: "/home/idekube/shared", ClaimName: "pvc-course", SubPath: "cs101/shared", ReadOnly: true},
		},
	}
	objects, err := BuildWorkspace(spec, cfg, "workspaces", "http://agent:8081", Agent{}.Owned())
	if err != nil {
		t.Fatalf("BuildWorkspace failed: %v", err)
	}
	podSpec := objects.StatefulSet.Spec.Template.Spec

	// Pod.Spec.Volumes must deduplicate vol-shared0001 to a single volume entry.
	volCounts := map[string]int{}
	claimsByVol := map[string]string{}
	for _, v := range podSpec.Volumes {
		if v.Name != nil {
			volCounts[*v.Name]++
			if v.PersistentVolumeClaim != nil && v.PersistentVolumeClaim.ClaimName != nil {
				claimsByVol[*v.Name] = *v.PersistentVolumeClaim.ClaimName
			}
		}
	}
	if volCounts["vol-shared0001"] != 1 {
		t.Fatalf("vol-shared0001 appeared %d times in pod.Spec.Volumes, want 1", volCounts["vol-shared0001"])
	}
	if claimsByVol["vol-shared0001"] != "pvc-course" {
		t.Fatalf("vol-shared0001 claim = %q, want pvc-course", claimsByVol["vol-shared0001"])
	}
	if volCounts["vol-home000001"] != 1 {
		t.Fatalf("vol-home000001 appeared %d times in pod.Spec.Volumes, want 1", volCounts["vol-home000001"])
	}

	type mountCheck struct {
		name     string
		subPath  string
		readOnly bool
	}
	collectMounts := func(vms []corev1ac.VolumeMountApplyConfiguration) map[string]mountCheck {
		out := make(map[string]mountCheck, len(vms))
		for _, vm := range vms {
			if vm.MountPath == nil || vm.Name == nil {
				continue
			}
			var sp string
			if vm.SubPath != nil {
				sp = *vm.SubPath
			}
			var ro bool
			if vm.ReadOnly != nil {
				ro = *vm.ReadOnly
			}
			out[*vm.MountPath] = mountCheck{name: *vm.Name, subPath: sp, readOnly: ro}
		}
		return out
	}

	// Workspace container receives both VolumeMounts with exact SubPath and ReadOnly flags.
	wsMounts := collectMounts(podSpec.Containers[0].VolumeMounts)
	wantWS := map[string]mountCheck{
		"/home/idekube":        {name: "vol-home000001", subPath: "", readOnly: false},
		"/home/idekube/lab":    {name: "vol-shared0001", subPath: "cs101/lab1/stu42", readOnly: false},
		"/home/idekube/shared": {name: "vol-shared0001", subPath: "cs101/shared", readOnly: true},
	}
	for p, want := range wantWS {
		if got, ok := wsMounts[p]; !ok || got != want {
			t.Fatalf("workspace mount %s = %+v (ok=%v), want %+v", p, got, ok, want)
		}
	}

	// Security fence: sidecar container MUST apply identical SubPath isolation on /volumes/<i>.
	scMounts := collectMounts(podSpec.InitContainers[0].VolumeMounts)
	wantSC := map[string]mountCheck{
		"/volumes/0": {name: "vol-home000001", subPath: "", readOnly: false},
		"/volumes/1": {name: "vol-shared0001", subPath: "cs101/lab1/stu42", readOnly: false},
		"/volumes/2": {name: "vol-shared0001", subPath: "cs101/shared", readOnly: true},
	}
	for p, want := range wantSC {
		if got, ok := scMounts[p]; !ok || got != want {
			t.Fatalf("sidecar mount %s = %+v (ok=%v), want %+v", p, got, ok, want)
		}
	}

	// Changing SubPath changes SpecDigest so StatefulSet safely recycles 1 -> 0 -> 1.
	edited := proto.CloneOf(spec)
	edited.Mounts[1].SubPath = "cs101/lab1/stu99"
	if SpecDigest(spec) == SpecDigest(edited) {
		t.Fatal("SpecDigest did not change when Mount.SubPath changed")
	}

	// Defense in depth: invalid SubPath is rejected with Unoffered.
	for _, bad := range []string{"/etc", "../sibling", "a/../b", "a/./b", `a\b`, "a,ro", "a b", "a/", strings.Repeat("a", 513)} {
		badSpec := proto.CloneOf(spec)
		badSpec.Mounts[1].SubPath = bad
		if _, err := BuildWorkspace(badSpec, cfg, "workspaces", "http://agent:8081", Agent{}.Owned()); err == nil {
			t.Fatalf("BuildWorkspace accepted invalid SubPath %q", bad)
		} else if _, ok := errors.AsType[Unoffered](err); !ok {
			t.Fatalf("BuildWorkspace(%q) err = %v, want Unoffered", bad, err)
		}
	}
}
