package kubernetes

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	nodev1 "k8s.io/api/node/v1"
	storagev1 "k8s.io/api/storage/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/worker"
)

func TestWatchUpdatePredicateAllowlistAndNoOpFilter(t *testing.T) {
	t.Parallel()
	now := metav1.Now()
	one := int32(1)
	zero := int32(0)
	startedTrue := true
	startedFalse := false

	baseSTS := func() *appsv1.StatefulSet {
		return &appsv1.StatefulSet{
			ObjectMeta: metav1.ObjectMeta{
				Name: "ws-1", UID: types.UID("u1"), Generation: 2, ResourceVersion: "10",
				Labels:      map[string]string{WorkspaceLabel: "w1", "app.kubernetes.io/managed-by": "idekube"},
				Annotations: map[string]string{GenerationAnnotation: "2", HostAnnotation: "w1.ws.example.org"},
			},
			Spec:   appsv1.StatefulSetSpec{Replicas: &one},
			Status: appsv1.StatefulSetStatus{ObservedGeneration: 2, Replicas: 1, ReadyReplicas: 1, CurrentReplicas: 1, UpdatedReplicas: 1},
		}
	}
	stsNoOp := baseSTS()
	stsNoOp.ResourceVersion = "11"
	stsNoOp.Annotations["kubectl.kubernetes.io/last-applied-configuration"] = "{}"
	stsNoOp.Status.Conditions = []appsv1.StatefulSetCondition{{Type: "Noise", Status: corev1.ConditionTrue}}
	if relevantUpdate(baseSTS(), stsNoOp) {
		t.Error("StatefulSet no-op status/annotation tick should be filtered out")
	}

	stsMutations := map[string]func(*appsv1.StatefulSet){
		"Generation":          func(s *appsv1.StatefulSet) { s.Generation = 3 },
		"ObservedGeneration":  func(s *appsv1.StatefulSet) { s.Status.ObservedGeneration = 3 },
		"Spec.Replicas":       func(s *appsv1.StatefulSet) { s.Spec.Replicas = &zero },
		"Status.Replicas":     func(s *appsv1.StatefulSet) { s.Status.Replicas = 0 },
		"Status.Ready":        func(s *appsv1.StatefulSet) { s.Status.ReadyReplicas = 0 },
		"Status.Current":      func(s *appsv1.StatefulSet) { s.Status.CurrentReplicas = 0 },
		"Status.Updated":      func(s *appsv1.StatefulSet) { s.Status.UpdatedReplicas = 0 },
		"DeletionTimestamp":   func(s *appsv1.StatefulSet) { s.DeletionTimestamp = &now },
		"idekube annotation":  func(s *appsv1.StatefulSet) { s.Annotations[PortAnnotation] = "8080" },
		"removed idekube ann": func(s *appsv1.StatefulSet) { delete(s.Annotations, HostAnnotation) },
		"label change":        func(s *appsv1.StatefulSet) { s.Labels[WorkerLabel] = "worker-2" },
	}
	for name, mutate := range stsMutations {
		next := baseSTS()
		mutate(next)
		if !relevantUpdate(baseSTS(), next) {
			t.Errorf("StatefulSet change %q was unexpectedly dropped", name)
		}
	}

	basePod := func() *corev1.Pod {
		return &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name: "ws-1-0", UID: types.UID("p1"), ResourceVersion: "20",
				Labels:      map[string]string{WorkspaceLabel: "w1", "app.kubernetes.io/managed-by": "idekube"},
				Annotations: map[string]string{SidecarMTLSAnnotation: "1"},
			},
			Spec: corev1.PodSpec{NodeName: "node-a"},
			Status: corev1.PodStatus{
				Phase: corev1.PodRunning,
				PodIP: "10.0.0.5",
				Conditions: []corev1.PodCondition{
					{Type: corev1.PodScheduled, Status: corev1.ConditionTrue},
					{Type: corev1.PodReady, Status: corev1.ConditionTrue, LastProbeTime: now},
				},
				InitContainerStatuses: []corev1.ContainerStatus{{
					Name: sidecarDir, ContainerID: "c-side-1", Ready: true, Started: &startedTrue,
					State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}},
				}},
				ContainerStatuses: []corev1.ContainerStatus{{
					Name: "workspace", ContainerID: "c-ws-1", Ready: true, Started: &startedTrue,
					State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}},
				}},
			},
		}
	}
	podNoOp := basePod()
	podNoOp.ResourceVersion = "21"
	podNoOp.Annotations["cni.projectcalico.org/podIP"] = "10.0.0.5/32"
	podNoOp.Status.Conditions[1].LastProbeTime = metav1.NewTime(now.Add(time.Minute))
	if relevantUpdate(basePod(), podNoOp) {
		t.Error("Pod no-op probe timestamp/CNI annotation tick should be filtered out")
	}

	podMutations := map[string]func(*corev1.Pod){
		"Phase":             func(p *corev1.Pod) { p.Status.Phase = corev1.PodFailed },
		"PodIP":             func(p *corev1.Pod) { p.Status.PodIP = "10.0.0.9" },
		"NodeName":          func(p *corev1.Pod) { p.Spec.NodeName = "node-b" },
		"SchedulingGates":   func(p *corev1.Pod) { p.Spec.SchedulingGates = []corev1.PodSchedulingGate{{Name: "idekube.io/gang"}} },
		"DeletionTimestamp": func(p *corev1.Pod) { p.DeletionTimestamp = &now },
		"PodReady":          func(p *corev1.Pod) { p.Status.Conditions[1].Status = corev1.ConditionFalse },
		"PodScheduled reason": func(p *corev1.Pod) {
			p.Status.Conditions[0] = corev1.PodCondition{Type: corev1.PodScheduled, Status: corev1.ConditionFalse, Reason: corev1.PodReasonUnschedulable}
		},
		"InitContainer state": func(p *corev1.Pod) {
			p.Status.InitContainerStatuses[0].State = corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff"}}
		},
		"InitContainer ID":  func(p *corev1.Pod) { p.Status.InitContainerStatuses[0].ContainerID = "c-side-2" },
		"Container Ready":   func(p *corev1.Pod) { p.Status.ContainerStatuses[0].Ready = false },
		"Container Started": func(p *corev1.Pod) { p.Status.ContainerStatuses[0].Started = &startedFalse },
		"Container Waiting": func(p *corev1.Pod) {
			p.Status.ContainerStatuses[0].State = corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "ImagePullBackOff", Message: "denied"}}
		},
		"Container Terminated": func(p *corev1.Pod) {
			p.Status.ContainerStatuses[0].State = corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{Reason: "OOMKilled", ExitCode: 137}}
		},
		"idekube pod annotation": func(p *corev1.Pod) { p.Annotations[SidecarMTLSAnnotation] = "0" },
	}
	for name, mutate := range podMutations {
		next := basePod()
		mutate(next)
		if !relevantUpdate(basePod(), next) {
			t.Errorf("Pod change %q was unexpectedly dropped", name)
		}
	}

	basePVC := func() *corev1.PersistentVolumeClaim {
		return &corev1.PersistentVolumeClaim{
			ObjectMeta: metav1.ObjectMeta{
				Name: "vol-1", UID: types.UID("v1"), Generation: 1, ResourceVersion: "30",
				Labels:      map[string]string{VolumeLabel: "v1", "app.kubernetes.io/managed-by": "idekube"},
				Annotations: map[string]string{GenerationAnnotation: "1"},
			},
			Spec: corev1.PersistentVolumeClaimSpec{
				Resources: corev1.VolumeResourceRequirements{
					Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("10Gi")},
				},
			},
			Status: corev1.PersistentVolumeClaimStatus{
				Phase:    corev1.ClaimBound,
				Capacity: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("10Gi")},
			},
		}
	}
	pvcNoOp := basePVC()
	pvcNoOp.ResourceVersion = "31"
	pvcNoOp.Annotations["pv.kubernetes.io/bind-completed"] = "yes"
	if relevantUpdate(basePVC(), pvcNoOp) {
		t.Error("PVC no-op bind-completed annotation tick should be filtered out")
	}

	pvcMutations := map[string]func(*corev1.PersistentVolumeClaim){
		"Phase": func(c *corev1.PersistentVolumeClaim) { c.Status.Phase = corev1.ClaimLost },
		"Capacity": func(c *corev1.PersistentVolumeClaim) {
			c.Status.Capacity[corev1.ResourceStorage] = resource.MustParse("20Gi")
		},
		"Requested": func(c *corev1.PersistentVolumeClaim) {
			c.Spec.Resources.Requests[corev1.ResourceStorage] = resource.MustParse("20Gi")
		},
		"ResizeCondition": func(c *corev1.PersistentVolumeClaim) {
			c.Status.Conditions = []corev1.PersistentVolumeClaimCondition{{Type: corev1.PersistentVolumeClaimFileSystemResizePending, Status: corev1.ConditionTrue}}
		},
		"DeletionTimestamp": func(c *corev1.PersistentVolumeClaim) { c.DeletionTimestamp = &now },
	}
	for name, mutate := range pvcMutations {
		next := basePVC()
		mutate(next)
		if !relevantUpdate(basePVC(), next) {
			t.Errorf("PVC change %q was unexpectedly dropped", name)
		}
	}

	baseNP := func() *networkingv1.NetworkPolicy {
		return &networkingv1.NetworkPolicy{
			ObjectMeta: metav1.ObjectMeta{
				Name: "ws-1", UID: types.UID("n1"), Generation: 1, ResourceVersion: "40",
				Labels: map[string]string{WorkspaceLabel: "w1", "app.kubernetes.io/managed-by": "idekube"},
			},
			Spec: networkingv1.NetworkPolicySpec{PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress}},
		}
	}
	npNoOp := baseNP()
	npNoOp.ResourceVersion = "41"
	if relevantUpdate(baseNP(), npNoOp) {
		t.Error("NetworkPolicy ResourceVersion-only tick should be filtered out")
	}
	npChanged := baseNP()
	npChanged.Spec.PolicyTypes = append(npChanged.Spec.PolicyTypes, networkingv1.PolicyTypeEgress)
	if !relevantUpdate(baseNP(), npChanged) {
		t.Error("NetworkPolicy spec change was unexpectedly dropped")
	}
}

func TestWatchExternalPVCInformerExcludesManagedPVCs(t *testing.T) {
	t.Parallel()
	managedPVC := &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{
			Name: "vol-managed", Namespace: "ws",
			Labels: map[string]string{"app.kubernetes.io/managed-by": "idekube", VolumeLabel: "v1"},
		},
	}
	unmanagedPVC := &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{Name: "shared-dataset", Namespace: "ws"},
	}
	client := fake.NewClientset(managedPVC, unmanagedPVC)

	var seenSelectors []string
	var mu sync.Mutex
	client.PrependReactor("list", "persistentvolumeclaims", func(a ktesting.Action) (bool, runtime.Object, error) {
		listAction := a.(ktesting.ListAction)
		mu.Lock()
		seenSelectors = append(seenSelectors, listAction.GetListRestrictions().Labels.String())
		mu.Unlock()
		return false, nil, nil
	})

	driver := WithClient(client, "ws", "", Agent{})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	synced := make(chan struct{}, 1)
	go func() {
		_ = driver.Watch(ctx, func(objs ...*workerv1.Object) {
			if len(objs) == 0 {
				select {
				case synced <- struct{}{}:
				default:
				}
			}
		})
	}()
	select {
	case <-synced:
	case <-time.After(5 * time.Second):
		t.Fatal("Watch did not sync")
	}

	mu.Lock()
	selectors := slices.Clone(seenSelectors)
	mu.Unlock()
	if !slices.Contains(selectors, "app.kubernetes.io/managed-by!=idekube") {
		t.Fatalf("external PVC informer missing negation selector, saw %v", selectors)
	}
	v := driver.views.Load()
	if _, err := v.extClaims.PersistentVolumeClaims("ws").Get("vol-managed"); !apierrors.IsNotFound(err) {
		t.Fatalf("managed PVC leaked into extClaims informer cache: err=%v", err)
	}
	if _, err := v.extClaims.PersistentVolumeClaims("ws").Get("shared-dataset"); err != nil {
		t.Fatalf("unmanaged PVC missing from extClaims informer cache: err=%v", err)
	}
}

func TestClusterInformersEliminateLiveListsInInventoryAndUsage(t *testing.T) {
	t.Parallel()
	expandTrue := true
	expandFalse := false
	node := &corev1.Node{
		ObjectMeta: metav1.ObjectMeta{Name: "node-1"},
		Status: corev1.NodeStatus{
			Conditions: []corev1.NodeCondition{{Type: corev1.NodeReady, Status: corev1.ConditionTrue}},
			Allocatable: corev1.ResourceList{
				corev1.ResourceCPU:    resource.MustParse("8"),
				corev1.ResourceMemory: resource.MustParse("16Gi"),
			},
		},
	}
	scExpand := &storagev1.StorageClass{ObjectMeta: metav1.ObjectMeta{Name: "fast"}, AllowVolumeExpansion: &expandTrue}
	scFixed := &storagev1.StorageClass{ObjectMeta: metav1.ObjectMeta{Name: "fixed"}, AllowVolumeExpansion: &expandFalse}
	rc := &nodev1.RuntimeClass{ObjectMeta: metav1.ObjectMeta{Name: "kata"}}
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name: "ws-w1-0", Namespace: "ws", UID: types.UID("pod-uid-1"),
			Labels: map[string]string{WorkspaceLabel: "w1", "app.kubernetes.io/managed-by": "idekube"},
		},
		Spec:   corev1.PodSpec{NodeName: "node-1"},
		Status: corev1.PodStatus{Phase: corev1.PodRunning, PodIP: "10.0.0.5"},
	}
	client := fake.NewClientset(node, scExpand, scFixed, rc, pod)
	driver := WithClient(client, "ws", "", Agent{})
	driver.SampleUsage()
	if !slices.Contains(driver.Features(), worker.Meter) {
		t.Fatalf("Features() missing meter.v1 when SampleUsage enabled: %v", driver.Features())
	}

	var scraped atomic.Int32
	driver.scrapeNode = func(_ context.Context, _ *corev1.Node) ([]byte, error) {
		scraped.Add(1)
		return []byte(`{
			"node": {"cpu": {"usageNanoCores": 500000000}, "memory": {"workingSetBytes": 1073741824}},
			"pods": [{
				"podRef": {"name": "ws-w1-0", "namespace": "ws", "uid": "pod-uid-1"},
				"cpu": {"usageNanoCores": 250000000, "usageCoreNanoSeconds": 12000000000},
				"memory": {"workingSetBytes": 536870912},
				"network": {"rxBytes": 4096, "txBytes": 8192}
			}]
		}`), nil
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	synced := make(chan struct{}, 1)
	go func() {
		_ = driver.Watch(ctx, func(objs ...*workerv1.Object) {
			if len(objs) == 0 {
				select {
				case synced <- struct{}{}:
				default:
				}
			}
		})
	}()
	select {
	case <-synced:
	case <-time.After(5 * time.Second):
		t.Fatal("Watch did not sync")
	}

	client.ClearActions()

	inv, err := driver.Inventory(ctx)
	if err != nil {
		t.Fatalf("Inventory: %v", err)
	}
	if inv.CpuM != 8000 || inv.MemoryMb != 16384 || !slices.Equal(inv.StorageClasses, []string{"fast", "fixed"}) ||
		!slices.Equal(inv.FixedStorageClasses, []string{"fixed"}) || !slices.Equal(inv.RuntimeClasses, []string{"kata"}) {
		t.Fatalf("unexpected inventory from informers: %+v", inv)
	}

	usage, meters, err := driver.UsageAndMeter(ctx)
	if err != nil {
		t.Fatalf("UsageAndMeter: %v", err)
	}
	if scraped.Load() != 1 || len(usage.Workspaces) != 1 || len(meters) != 1 {
		t.Fatalf("unexpected usage/meters: scraped=%d usage=%+v meters=%+v", scraped.Load(), usage, meters)
	}
	if meters[0].Id != "w1" || meters[0].PodUid != "pod-uid-1" || meters[0].NetworkRxBytesTotal != 4096 ||
		meters[0].NetworkTxBytesTotal != 8192 || meters[0].CpuUsageMsTotal != 12000 {
		t.Fatalf("unexpected meter checkpoint: %+v", meters[0])
	}

	for _, action := range client.Actions() {
		if action.GetVerb() == "list" {
			t.Errorf("unexpected live API List during informer-backed Inventory/Usage: %s %s", action.GetVerb(), action.GetResource().Resource)
		}
	}
}

func TestClusterInformersHandleForbiddenRBACWithoutStalling(t *testing.T) {
	t.Parallel()
	client := fake.NewClientset()
	for _, res := range []string{"nodes", "storageclasses", "runtimeclasses"} {
		resourceName := res
		client.PrependReactor("list", resourceName, func(_ ktesting.Action) (bool, runtime.Object, error) {
			return true, nil, apierrors.NewForbidden(schema.GroupResource{Resource: resourceName}, "", nil)
		})
	}
	driver := WithClient(client, "ws", "", Agent{})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	synced := make(chan struct{}, 1)
	go func() {
		_ = driver.Watch(ctx, func(objs ...*workerv1.Object) {
			if len(objs) == 0 {
				select {
				case synced <- struct{}{}:
				default:
				}
			}
		})
	}()
	select {
	case <-synced:
	case <-time.After(3 * time.Second):
		t.Fatal("Watch stalled when cluster RBAC returned Forbidden")
	}

	client.ClearActions()
	inv, err := driver.Inventory(ctx)
	if err != nil {
		t.Fatalf("Inventory with forbidden cluster RBAC: %v", err)
	}
	if inv.CpuM != 0 || len(inv.StorageClasses) != 0 || len(inv.RuntimeClasses) != 0 {
		t.Fatalf("expected empty inventory under forbidden RBAC, got %+v", inv)
	}
	for _, action := range client.Actions() {
		if action.GetVerb() == "list" {
			t.Errorf("unexpected fallback live List after informer marked forbidden: %s", action.GetResource().Resource)
		}
	}
}

func TestApplyVolumeSkipsRedundantSSAWhenInformerMatches(t *testing.T) {
	t.Parallel()
	sc := "fast"
	existing := &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{
			Name: VolumeName("v1"), Namespace: "ws",
			Labels: map[string]string{
				"app.kubernetes.io/managed-by": "idekube",
				VolumeLabel:                    "v1",
				WorkerLabel:                    "worker-1",
			},
			Annotations: map[string]string{GenerationAnnotation: "3"},
		},
		Spec: corev1.PersistentVolumeClaimSpec{
			StorageClassName: &sc,
			AccessModes:      []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce},
			Resources: corev1.VolumeResourceRequirements{
				Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("1024Mi")},
			},
		},
		Status: corev1.PersistentVolumeClaimStatus{
			Phase:    corev1.ClaimBound,
			Capacity: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("1024Mi")},
		},
	}
	client := fake.NewClientset(existing)
	driver := WithClient(client, "ws", "", Agent{})
	driver.Identify("worker-1")
	cfg := worker.DefaultConfig()
	cfg.VolumeClasses = []worker.VolumeClass{{Name: "standard", StorageClass: "fast", Expandable: true}}
	driver.Configure(cfg)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	synced := make(chan struct{}, 1)
	go func() {
		_ = driver.Watch(ctx, func(objs ...*workerv1.Object) {
			if len(objs) == 0 {
				select {
				case synced <- struct{}{}:
				default:
				}
			}
		})
	}()
	select {
	case <-synced:
	case <-time.After(5 * time.Second):
		t.Fatal("Watch did not sync")
	}

	client.ClearActions()
	spec := &workerv1.VolumeSpec{Id: "v1", Class: "standard", SizeMb: 1024, Existing: true}
	obs, err := driver.ApplyVolume(ctx, spec, 3)
	if err != nil || obs.Phase != workerv1.Phase_PHASE_READY {
		t.Fatalf("no-op ApplyVolume = (%+v, %v), want READY", obs, err)
	}
	for _, action := range client.Actions() {
		if action.GetVerb() == "patch" || action.GetVerb() == "update" || action.GetVerb() == "create" {
			t.Fatalf("no-op ApplyVolume performed unexpected write %s on %s", action.GetVerb(), action.GetResource().Resource)
		}
	}

	// Growing the volume must issue a Server-Side Apply patch.
	specGrow := &workerv1.VolumeSpec{Id: "v1", Class: "standard", SizeMb: 2048, Existing: true}
	if _, err := driver.ApplyVolume(ctx, specGrow, 4); err != nil {
		t.Fatalf("grow ApplyVolume: %v", err)
	}
	patched := false
	for _, action := range client.Actions() {
		if action.GetVerb() == "patch" && action.GetResource().Resource == "persistentvolumeclaims" {
			patched = true
			break
		}
	}
	if !patched {
		t.Fatal("expected SSA patch when volume size/generation changed")
	}
}

func TestRemoveSharedSidecarGuardCoalescesAndPreservesAllThreeLiveLists(t *testing.T) {
	t.Parallel()
	one := int32(1)
	guard := &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Name: SharedSidecarGuardPolicy, Namespace: "ws",
			Labels: map[string]string{"app.kubernetes.io/managed-by": "idekube"},
		},
	}
	sts := &appsv1.StatefulSet{
		ObjectMeta: metav1.ObjectMeta{
			Name: WorkspaceName("w1"), Namespace: "ws",
			Labels: map[string]string{"app.kubernetes.io/managed-by": "idekube", WorkspaceLabel: "w1"},
		},
		Spec: appsv1.StatefulSetSpec{Replicas: &one},
	}
	np := &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Name: WorkspaceName("w1"), Namespace: "ws",
			Labels: map[string]string{"app.kubernetes.io/managed-by": "idekube", WorkspaceLabel: "w1"},
		},
	}
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name: WorkspaceName("w1") + "-0", Namespace: "ws",
			Labels: map[string]string{"app.kubernetes.io/managed-by": "idekube", WorkspaceLabel: "w1"},
		},
	}
	client := fake.NewClientset(guard, sts, np, pod)

	var listSTS, listNP, listPod atomic.Int32
	gate := make(chan struct{})
	firstEntered := make(chan struct{}, 1)
	client.PrependReactor("list", "statefulsets", func(_ ktesting.Action) (bool, runtime.Object, error) {
		if listSTS.Add(1) == 1 {
			select {
			case firstEntered <- struct{}{}:
			default:
			}
			<-gate
		}
		return false, nil, nil
	})
	client.PrependReactor("list", "networkpolicies", func(_ ktesting.Action) (bool, runtime.Object, error) {
		listNP.Add(1)
		return false, nil, nil
	})
	client.PrependReactor("list", "pods", func(_ ktesting.Action) (bool, runtime.Object, error) {
		listPod.Add(1)
		return false, nil, nil
	})

	driver := WithClient(client, "ws", "", Agent{})
	driver.guardState.Store(int32(guardPresent))

	var wg sync.WaitGroup
	const callers = 8
	for range callers {
		wg.Go(func() {
			if err := driver.removeSharedSidecarGuardIfCovered(t.Context(), "w1"); err != nil {
				t.Errorf("removeSharedSidecarGuardIfCovered: %v", err)
			}
		})
	}
	<-firstEntered
	time.Sleep(30 * time.Millisecond)
	close(gate)
	wg.Wait()

	if listSTS.Load() == 0 || listNP.Load() == 0 || listPod.Load() == 0 {
		t.Fatalf("all 3 live API Lists must remain mandatory before deleting shared guard: sts=%d np=%d pod=%d",
			listSTS.Load(), listNP.Load(), listPod.Load())
	}
	if listSTS.Load() >= callers {
		t.Fatalf("expected singleflight coalescing across %d concurrent callers, got %d statefulset lists", callers, listSTS.Load())
	}
	if _, err := client.NetworkingV1().NetworkPolicies("ws").Get(t.Context(), SharedSidecarGuardPolicy, metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("expected shared guard to be deleted once covered, err=%v", err)
	}
}

func TestRemoveSharedSidecarGuardRestartWithConcurrentTransition(t *testing.T) {
	t.Parallel()
	one := int32(1)
	guard := &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Name: SharedSidecarGuardPolicy, Namespace: "ws",
			Labels: map[string]string{"app.kubernetes.io/managed-by": "idekube"},
		},
	}
	sts1 := &appsv1.StatefulSet{
		ObjectMeta: metav1.ObjectMeta{
			Name: WorkspaceName("w1"), Namespace: "ws",
			Labels: map[string]string{"app.kubernetes.io/managed-by": "idekube", WorkspaceLabel: "w1"},
		},
		Spec: appsv1.StatefulSetSpec{Replicas: &one},
	}
	sts2 := &appsv1.StatefulSet{
		ObjectMeta: metav1.ObjectMeta{
			Name: WorkspaceName("w2"), Namespace: "ws",
			Labels: map[string]string{"app.kubernetes.io/managed-by": "idekube", WorkspaceLabel: "w2"},
		},
		Spec: appsv1.StatefulSetSpec{Replicas: &one},
	}
	np1 := &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Name: WorkspaceName("w1"), Namespace: "ws",
			Labels: map[string]string{"app.kubernetes.io/managed-by": "idekube", WorkspaceLabel: "w1"},
		},
	}
	client := fake.NewClientset(guard, sts1, sts2, np1)

	driver := WithClient(client, "ws", "", Agent{})
	// Simulate an agent restart while SharedSidecarGuardPolicy already exists in
	// the cluster: hasSharedGuard starts false, while the synced informer sees it.
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	synced := make(chan struct{}, 1)
	go func() {
		_ = driver.Watch(ctx, func(objs ...*workerv1.Object) {
			if len(objs) == 0 {
				select {
				case synced <- struct{}{}:
				default:
				}
			}
		})
	}()
	select {
	case <-synced:
	case <-time.After(5 * time.Second):
		t.Fatal("Watch did not sync")
	}
	if sharedGuardState(driver.guardState.Load()) != guardUnknown {
		t.Fatal("expected guardState to start guardUnknown after restart")
	}

	var listPasses atomic.Int32
	pass1Started := make(chan struct{}, 1)
	pass1Release := make(chan struct{})
	client.PrependReactor("list", "statefulsets", func(_ ktesting.Action) (bool, runtime.Object, error) {
		if listPasses.Add(1) == 1 {
			select {
			case pass1Started <- struct{}{}:
			default:
			}
			<-pass1Release
		}
		return false, nil, nil
	})

	var wg sync.WaitGroup
	wg.Go(func() {
		if err := driver.removeSharedSidecarGuardIfCovered(ctx, "w1"); err != nil {
			t.Errorf("caller w1 failed: %v", err)
		}
	})
	<-pass1Started

	// While pass 1 is mid-flight (and w2 is not covered yet), caller w2
	// concurrently signals coverage via coveredWorkspaceID + guardEpoch bump.
	// Note: never call fake client mutations while a reactor blocks inside
	// Fake.Invokes (which holds Fake.lock); coveredWorkspaceID carries w2's
	// coverage into pass 2's live check directly.
	wg.Go(func() {
		if err := driver.removeSharedSidecarGuardIfCovered(ctx, "w2"); err != nil {
			t.Errorf("caller w2 failed: %v", err)
		}
	})
	for driver.guardEpoch.Load() < 2 {
		time.Sleep(2 * time.Millisecond)
	}
	close(pass1Release)
	wg.Wait()

	if listPasses.Load() < 2 {
		t.Fatalf("expected re-check pass after concurrent w2 transition, got %d pass(es)", listPasses.Load())
	}
	if _, err := client.NetworkingV1().NetworkPolicies("ws").Get(ctx, SharedSidecarGuardPolicy, metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("SharedSidecarGuardPolicy was left behind after restart + concurrent transition: err=%v", err)
	}
}

func TestSharedStorageDeduplicationAndMeterCheckpoints(t *testing.T) {
	t.Parallel()
	cephSC := "cephfs"
	nfsSC := "nfs-csi"
	ssdSC := "local-ssd"

	claims := []runtime.Object{
		// Two RWX PVCs on shared cephfs reporting identical pool capacity (2000 GiB) & used (800 GiB).
		&corev1.PersistentVolumeClaim{
			ObjectMeta: metav1.ObjectMeta{Name: "vol-ceph1", Namespace: "ws", Labels: map[string]string{"app.kubernetes.io/managed-by": "idekube", VolumeLabel: "ceph1"}},
			Spec: corev1.PersistentVolumeClaimSpec{
				StorageClassName: &cephSC,
				AccessModes:      []corev1.PersistentVolumeAccessMode{corev1.ReadWriteMany},
				Resources:        corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("10Gi")}},
			},
		},
		&corev1.PersistentVolumeClaim{
			ObjectMeta: metav1.ObjectMeta{Name: "vol-ceph2", Namespace: "ws", Labels: map[string]string{"app.kubernetes.io/managed-by": "idekube", VolumeLabel: "ceph2"}},
			Spec: corev1.PersistentVolumeClaimSpec{
				StorageClassName: &cephSC,
				AccessModes:      []corev1.PersistentVolumeAccessMode{corev1.ReadWriteMany},
				Resources:        corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("10Gi")}},
			},
		},
		// Two RWO PVCs on shared nfs-csi where kubelet capacity (1000 GiB) > 2*requested (10 GiB).
		&corev1.PersistentVolumeClaim{
			ObjectMeta: metav1.ObjectMeta{Name: "vol-nfs1", Namespace: "ws", Labels: map[string]string{"app.kubernetes.io/managed-by": "idekube", VolumeLabel: "nfs1"}},
			Spec: corev1.PersistentVolumeClaimSpec{
				StorageClassName: &nfsSC,
				AccessModes:      []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce},
				Resources:        corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("10Gi")}},
			},
		},
		&corev1.PersistentVolumeClaim{
			ObjectMeta: metav1.ObjectMeta{Name: "vol-nfs2", Namespace: "ws", Labels: map[string]string{"app.kubernetes.io/managed-by": "idekube", VolumeLabel: "nfs2"}},
			Spec: corev1.PersistentVolumeClaimSpec{
				StorageClassName: &nfsSC,
				AccessModes:      []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce},
				Resources:        corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("10Gi")}},
			},
		},
		// Two dedicated RWO block PVCs on local-ssd (10 GiB each).
		&corev1.PersistentVolumeClaim{
			ObjectMeta: metav1.ObjectMeta{Name: "vol-ssd1", Namespace: "ws", Labels: map[string]string{"app.kubernetes.io/managed-by": "idekube", VolumeLabel: "ssd1"}},
			Spec: corev1.PersistentVolumeClaimSpec{
				StorageClassName: &ssdSC,
				AccessModes:      []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce},
				Resources:        corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("10Gi")}},
			},
		},
		&corev1.PersistentVolumeClaim{
			ObjectMeta: metav1.ObjectMeta{Name: "vol-ssd2", Namespace: "ws", Labels: map[string]string{"app.kubernetes.io/managed-by": "idekube", VolumeLabel: "ssd2"}},
			Spec: corev1.PersistentVolumeClaimSpec{
				StorageClassName: &ssdSC,
				AccessModes:      []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce},
				Resources:        corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("10Gi")}},
			},
		},
		&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: "ws-w1-0", Namespace: "ws", UID: types.UID("u-w1"), Labels: map[string]string{"app.kubernetes.io/managed-by": "idekube", WorkspaceLabel: "w1"}},
			Spec:       corev1.PodSpec{NodeName: "n1"},
		},
		&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: "ws-w2-0", Namespace: "ws", UID: types.UID("u-w2"), Labels: map[string]string{"app.kubernetes.io/managed-by": "idekube", WorkspaceLabel: "w2"}},
			Spec:       corev1.PodSpec{NodeName: "n1"},
		},
	}

	client := fake.NewClientset(claims...)
	driver := WithClient(client, "ws", "", Agent{})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	synced := make(chan struct{}, 1)
	go func() {
		_ = driver.Watch(ctx, func(objs ...*workerv1.Object) {
			if len(objs) == 0 {
				select {
				case synced <- struct{}{}:
				default:
				}
			}
		})
	}()
	select {
	case <-synced:
	case <-time.After(5 * time.Second):
		t.Fatal("Watch did not sync")
	}

	nodes := []corev1.Node{{ObjectMeta: metav1.ObjectMeta{Name: "n1"}}}
	rawSummary := `{
		"node": {},
		"pods": [
			{
				"podRef": {"name": "ws-w1-0", "namespace": "ws", "uid": "u-w1"},
				"cpu": {"usageNanoCores": 100000000, "usageCoreNanoSeconds": 5000000000},
				"memory": {"workingSetBytes": 268435456},
				"network": {"rxBytes": 1000, "txBytes": 2000},
				"volume": [
					{"pvcRef": {"name": "vol-ceph1", "namespace": "ws"}, "usedBytes": 858993459200, "capacityBytes": 2147483648000},
					{"pvcRef": {"name": "vol-nfs1", "namespace": "ws"}, "usedBytes": 322122547200, "capacityBytes": 1073741824000},
					{"pvcRef": {"name": "vol-ssd1", "namespace": "ws"}, "usedBytes": 3221225472, "capacityBytes": 10737418240}
				]
			},
			{
				"podRef": {"name": "ws-w2-0", "namespace": "ws", "uid": "u-w2"},
				"cpu": {"usageNanoCores": 200000000, "usageCoreNanoSeconds": 9000000000},
				"memory": {"workingSetBytes": 536870912},
				"network": {"rxBytes": 3000, "txBytes": 4000},
				"volume": [
					{"pvcRef": {"name": "vol-ceph2", "namespace": "ws"}, "usedBytes": 858993459200, "capacityBytes": 2147483648000},
					{"pvcRef": {"name": "vol-nfs2", "namespace": "ws"}, "usedBytes": 332859965440, "capacityBytes": 1073741824000},
					{"pvcRef": {"name": "vol-ssd2", "namespace": "ws"}, "usedBytes": 4294967296, "capacityBytes": 10737418240}
				]
			}
		]
	}`
	var parsed summary
	if err := json.Unmarshal([]byte(rawSummary), &parsed); err != nil {
		t.Fatal(err)
	}
	summaries := []*summary{&parsed}

	u, meters := driver.buildUsageAndMeter(nodes, summaries, time.Unix(1700000000, 0))
	if len(meters) != 2 || meters[0].Id != "w1" || meters[0].CpuUsageMsTotal != 5000 || meters[1].Id != "w2" || meters[1].CpuUsageMsTotal != 9000 {
		t.Fatalf("unexpected meters: %+v", meters)
	}
	byVol := map[string]*workerv1.VolumeUsage{}
	for _, v := range u.Volumes {
		byVol[v.Id] = v
	}
	if !byVol["ceph1"].Shared || byVol["ceph1"].StorageClass != "cephfs" {
		t.Errorf("ceph1 should be marked shared on cephfs: %+v", byVol["ceph1"])
	}
	if !byVol["nfs1"].Shared || byVol["nfs1"].StorageClass != "nfs-csi" {
		t.Errorf("nfs1 should be marked shared via capacity > 2*requested: %+v", byVol["nfs1"])
	}
	if byVol["ssd1"].Shared || byVol["ssd1"].StorageClass != "local-ssd" {
		t.Errorf("ssd1 should be marked dedicated on local-ssd: %+v", byVol["ssd1"])
	}

	bySC := map[string]*workerv1.StorageClassUsage{}
	for _, sc := range u.StorageClasses {
		bySC[sc.StorageClass] = sc
	}
	if sc := bySC["cephfs"]; sc == nil || !sc.Shared || sc.PhysicalUsedMb != 800*1024 || sc.PhysicalCapacityMb != 2000*1024 {
		t.Errorf("cephfs should deduplicate via max (800GiB / 2000GiB), got %+v", sc)
	}
	if sc := bySC["nfs-csi"]; sc == nil || !sc.Shared || sc.PhysicalUsedMb != 310*1024 || sc.PhysicalCapacityMb != 1000*1024 {
		t.Errorf("nfs-csi should deduplicate via max (310GiB / 1000GiB), got %+v", sc)
	}
	if sc := bySC["local-ssd"]; sc == nil || sc.Shared || sc.PhysicalUsedMb != 7*1024 || sc.PhysicalCapacityMb != 20*1024 {
		t.Errorf("local-ssd should sum dedicated RWO block PVCs (7GiB / 20GiB), got %+v", sc)
	}
}

func TestApplyEmitsOTelSpans(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	prev := otel.GetTracerProvider()
	otel.SetTracerProvider(tp)
	defer func() {
		otel.SetTracerProvider(prev)
		_ = tp.Shutdown(context.Background())
	}()

	client := fake.NewClientset()
	driver := WithClient(client, "ws", "", Agent{})
	cfg := worker.DefaultConfig()
	cfg.Sidecar.Image = "sidecar:test"
	driver.Configure(cfg)

	ctx, parent := tp.Tracer("test").Start(t.Context(), "parent")
	_, err := driver.ApplyVolume(ctx, &workerv1.VolumeSpec{Id: "v-otel", Class: "standard", SizeMb: 1024}, 1)
	if err != nil {
		t.Fatalf("ApplyVolume: %v", err)
	}
	_, err = driver.ApplyWorkspace(ctx, &workerv1.WorkspaceSpec{
		Id: "w-otel", Running: false, Image: "img:1", Port: 8080, CpuM: 500, MemoryMb: 512,
	}, 1)
	if err != nil {
		t.Fatalf("ApplyWorkspace: %v", err)
	}
	parent.End()

	var names []string
	for _, s := range recorder.Ended() {
		names = append(names, s.Name())
		if strings.HasPrefix(s.Name(), "kubernetes.") && s.Parent().TraceID() != parent.SpanContext().TraceID() {
			t.Errorf("span %q was not linked to parent trace", s.Name())
		}
	}
	if !slices.Contains(names, "kubernetes.ApplyVolume") || !slices.Contains(names, "kubernetes.ApplyWorkspace") {
		t.Fatalf("missing expected kubernetes OTel spans, got %v", names)
	}
}
