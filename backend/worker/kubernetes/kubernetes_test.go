package kubernetes

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/kubernetes/fake"
	appslisters "k8s.io/client-go/listers/apps/v1"
	corelisters "k8s.io/client-go/listers/core/v1"
	networkinglisters "k8s.io/client-go/listers/networking/v1"
	k8stesting "k8s.io/client-go/testing"
	"k8s.io/client-go/tools/cache"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/worker"
	"github.com/idekube-project/idekube-platform/backend/worker/gateway"
)

func TestARejectedObjectIsNotRetried(t *testing.T) {
	gr := schema.GroupResource{Group: "apps", Resource: "deployments"}
	if rejected(apierrors.NewNotFound(gr, "ws-1")) {
		t.Error("a missing object is not a rejection")
	}
	if !rejected(apierrors.NewInvalid(schema.GroupKind{Kind: "Deployment"}, "ws-1", nil)) {
		t.Error("an invalid object is a rejection")
	}
	if !rejected(apierrors.NewForbidden(gr, "ws-1", nil)) {
		t.Error("a forbidden object is a rejection")
	}

	// Rejected K8s applies sanitize resource/StorageClass names out of status_message.
	client := fake.NewClientset()
	driver := WithClient(client, "workspaces", "http://agent:8081", Agent{})
	ctx := t.Context()
	if _, err := driver.ApplyVolume(ctx, &workerv1.VolumeSpec{Id: "v1", SizeMb: 1024, Class: "standard"}, 1); err != nil {
		t.Fatal(err)
	}
	claim, _ := client.CoreV1().PersistentVolumeClaims("workspaces").Get(ctx, "vol-v1", metav1.GetOptions{})
	claim.Status.Phase = corev1.ClaimBound
	claim.Status.Capacity = corev1.ResourceList{corev1.ResourceStorage: *resource.NewQuantity(1024<<20, resource.BinarySI)}
	if _, err := client.CoreV1().PersistentVolumeClaims("workspaces").UpdateStatus(ctx, claim, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	client.PrependReactor("patch", "persistentvolumeclaims", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewForbidden(
			schema.GroupResource{Resource: "persistentvolumeclaims"}, "vol-v1",
			fmt.Errorf("only dynamically provisioned pvc can be resized and StorageClass \"local-path\" must allow expansion"),
		)
	})
	seen, err := driver.ApplyVolume(ctx, &workerv1.VolumeSpec{Id: "v1", SizeMb: 2048, Class: "standard"}, 2)
	if err != nil || seen.Phase != workerv1.Phase_PHASE_FAILED || seen.Message != "volume storage does not allow expansion" || seen.CapacityMb != 1024 {
		t.Fatalf("volume expansion rejection got %v, %v", seen, err)
	}

	client.PrependReactor("patch", "statefulsets", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewInvalid(schema.GroupKind{Group: "apps", Kind: "StatefulSet"}, "ws-bad", nil)
	})
	wsSeen, err := driver.ApplyWorkspace(ctx, &workerv1.WorkspaceSpec{Id: "bad", Running: true, Image: "coder", Port: 80, CpuM: 1000, MemoryMb: 1024}, 1)
	if err != nil || wsSeen.Phase != workerv1.Phase_PHASE_FAILED || wsSeen.Message != "workspace configuration was rejected; contact an administrator" {
		t.Fatalf("workspace rejection got %v, %v", wsSeen, err)
	}
}

func TestPodStateTellsWaitingFromStuck(t *testing.T) {
	if PodState(&corev1.Pod{Status: corev1.PodStatus{Phase: corev1.PodPending}}) != nil {
		t.Error("a pending pod without a reason is just waiting")
	}
	unschedulable := &corev1.Pod{Status: corev1.PodStatus{Conditions: []corev1.PodCondition{{
		Type: corev1.PodScheduled, Status: corev1.ConditionFalse, Reason: "Unschedulable", Message: "0/3 nodes are available: 3 Insufficient nvidia.com/gpu",
	}}}}
	if seen := PodState(unschedulable); seen.Phase != workerv1.Phase_PHASE_PENDING || seen.Message != "waiting for compute capacity" {
		t.Errorf("got %v", seen)
	}
	pulling := &corev1.Pod{Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{
		Name: "workspace", State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "ImagePullBackOff", Message: "denied"}},
	}}}}
	if seen := PodState(pulling); seen.Phase != workerv1.Phase_PHASE_FAILED || seen.Message != "failed to pull container image" {
		t.Errorf("got %v", seen)
	}
	crashing := &corev1.Pod{Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{
		Name: "workspace", State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff", Message: "back-off 5m0s restarting failed container=workspace pod=ws-1"}},
	}}}}
	if seen := PodState(crashing); seen.Phase != workerv1.Phase_PHASE_FAILED || seen.Message != "workspace exited unexpectedly and is restarting" {
		t.Errorf("got %v", seen)
	}
	sidecar := &corev1.Pod{Status: corev1.PodStatus{InitContainerStatuses: []corev1.ContainerStatus{{
		Name: "idekube", State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "ErrImagePull", Message: "not found"}},
	}}}}
	if seen := PodState(sidecar); seen.Phase != workerv1.Phase_PHASE_FAILED || seen.Message != "workspace service failed to start; contact an administrator" {
		t.Errorf("a sidecar that cannot start was not reported cleanly: %v", seen)
	}
}

func TestAWorkspaceIsAppliedAndRemoved(t *testing.T) {
	client := fake.NewClientset()
	driver := WithClient(client, "workspaces", "http://agent:8081", Agent{})
	spec := &workerv1.WorkspaceSpec{
		Id: "abc", Running: true, Image: "coder", Port: 80, CpuM: 1000, MemoryMb: 1024,
		Host: "abc.ws.example.org", PublicPaths: []string{"/ssh"}, AccessToken: "secret",
	}
	ctx := t.Context()
	seen, err := driver.ApplyWorkspace(ctx, spec, 1)
	if err != nil {
		t.Fatal(err)
	}
	if seen.Phase != workerv1.Phase_PHASE_PENDING {
		t.Errorf("a fresh deployment is pending, got %v", seen)
	}
	// What the gateway routes by is on the StatefulSet.
	deployment, err := client.AppsV1().StatefulSets("workspaces").Get(ctx, "ws-abc", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if deployment.Annotations[HostAnnotation] != "abc.ws.example.org" || deployment.Annotations[PublicPathsAnnotation] != "/ssh" {
		t.Fatalf("got %v", deployment.Annotations)
	}

	// A stopped workspace leaves nothing behind but its volumes.
	claim := &corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: "vol-home", Namespace: "workspaces"}}
	if _, err := client.CoreV1().PersistentVolumeClaims("workspaces").Create(ctx, claim, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	// It goes down to zero first, then once no pod is left, away.
	spec.Running = false
	if seen, err = driver.ApplyWorkspace(ctx, spec, 1); err != nil || seen.Phase != workerv1.Phase_PHASE_PENDING {
		t.Fatalf("got %v, %v", seen, err)
	}
	if set, _ := client.AppsV1().StatefulSets("workspaces").Get(ctx, "ws-abc", metav1.GetOptions{}); *set.Spec.Replicas != 0 {
		t.Fatalf("still %d replicas", *set.Spec.Replicas)
	}
	if seen, err = driver.ApplyWorkspace(ctx, spec, 1); err != nil || seen.Phase != workerv1.Phase_PHASE_STOPPED {
		t.Fatalf("got %v, %v", seen, err)
	}
	deployments, _ := client.AppsV1().StatefulSets("workspaces").List(ctx, metav1.ListOptions{})
	claims, _ := client.CoreV1().PersistentVolumeClaims("workspaces").List(ctx, metav1.ListOptions{})
	if len(deployments.Items) != 0 || len(claims.Items) != 1 {
		t.Fatalf("left %d statefulsets, %d claims", len(deployments.Items), len(claims.Items))
	}

	if seen, err = driver.DeleteWorkspace(ctx, "abc"); err != nil || seen.Phase != workerv1.Phase_PHASE_ABSENT {
		t.Fatalf("got %v, %v", seen, err)
	}
}

func TestAnUnofferedSpecFailsWithoutTouchingTheCluster(t *testing.T) {
	client := fake.NewClientset()
	seen, err := WithClient(client, "default", "", Agent{}).ApplyWorkspace(t.Context(), &workerv1.WorkspaceSpec{
		Id: "abc", Running: true, Image: "coder", Port: 80, CpuM: 1000, MemoryMb: 1024, Runtime: "kata",
	}, 1)
	if err != nil || seen.Phase != workerv1.Phase_PHASE_FAILED {
		t.Fatalf("got %v, %v", seen, err)
	}
	if len(client.Actions()) != 0 {
		t.Errorf("the cluster was called: %v", client.Actions())
	}
}

func TestAVolumeIsReadyOnceBound(t *testing.T) {
	client := fake.NewClientset()
	driver := WithClient(client, "default", "", Agent{})
	ctx := t.Context()
	seen, err := driver.ApplyVolume(ctx, &workerv1.VolumeSpec{Id: "v1", SizeMb: 1024, Class: "standard"}, 1)
	if err != nil || seen.Phase != workerv1.Phase_PHASE_PENDING {
		t.Fatalf("got %v, %v", seen, err)
	}
	claim, _ := client.CoreV1().PersistentVolumeClaims("default").Get(ctx, "vol-v1", metav1.GetOptions{})
	claim.Status.Phase = corev1.ClaimBound
	if _, err := client.CoreV1().PersistentVolumeClaims("default").UpdateStatus(ctx, claim, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if seen, _ = driver.ApplyVolume(ctx, &workerv1.VolumeSpec{Id: "v1", SizeMb: 1024, Class: "standard"}, 1); seen.Phase != workerv1.Phase_PHASE_READY {
		t.Fatalf("got %v", seen)
	}
	if seen, _ = driver.DeleteVolume(ctx, "v1"); seen.Phase != workerv1.Phase_PHASE_ABSENT {
		t.Fatalf("got %v", seen)
	}
}

// A clone is pending while a job copies the volume it is cloned from into
// it, ready once the job is done, which then goes; one whose source is gone
// fails.
func TestACloneIsFilledByAJobBeforeItIsReady(t *testing.T) {
	client := fake.NewClientset()
	driver := WithClient(client, "default", "", Agent{})
	cfg := worker.DefaultConfig()
	cfg.Sidecar.Image = "sidecar:test"
	driver.Configure(cfg)
	ctx := t.Context()
	claims := client.CoreV1().PersistentVolumeClaims("default")
	bind := func(name string) {
		claim, _ := claims.Get(ctx, name, metav1.GetOptions{})
		claim.Status.Phase = corev1.ClaimBound
		if _, err := claims.UpdateStatus(ctx, claim, metav1.UpdateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	clone := &workerv1.VolumeSpec{Id: "v2", SizeMb: 1024, Class: "standard", CloneOf: "v1"}
	if seen, err := driver.ApplyVolume(ctx, clone, 1); err != nil || seen.Phase != workerv1.Phase_PHASE_FAILED {
		t.Fatalf("a clone of nothing: %v, %v", seen, err)
	}

	if _, err := driver.ApplyVolume(ctx, &workerv1.VolumeSpec{Id: "v1", SizeMb: 1024, Class: "standard"}, 1); err != nil {
		t.Fatal(err)
	}
	bind("vol-v1")
	seen, err := driver.ApplyVolume(ctx, clone, 1)
	if err != nil || seen.Phase != workerv1.Phase_PHASE_PENDING {
		t.Fatalf("got %v, %v", seen, err)
	}
	jobs := client.BatchV1().Jobs("default")
	job, err := jobs.Get(ctx, "clone-v2", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	pod := job.Spec.Template.Spec
	expect := func(got, want any) {
		t.Helper()
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
	expect(pod.Containers[0].Args, []string{"copy", "/from", "/to"})
	expect(pod.Volumes[0].PersistentVolumeClaim.ClaimName, "vol-v1")
	expect(pod.Volumes[0].PersistentVolumeClaim.ReadOnly, true)
	expect(pod.Volumes[1].PersistentVolumeClaim.ClaimName, "vol-v2")
	expect(job.OwnerReferences[0].Name, "vol-v2")

	bind("vol-v2")
	if seen, _ := driver.ApplyVolume(ctx, clone, 1); seen.Phase != workerv1.Phase_PHASE_PENDING {
		t.Fatalf("ready before the copy: %v", seen)
	}
	job.Status.Succeeded = 1
	if _, err := jobs.UpdateStatus(ctx, job, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	// The copy finished before the source disappeared. Observation may lag both.
	if _, err := driver.DeleteVolume(ctx, "v1"); err != nil {
		t.Fatal(err)
	}
	cfg.Sidecar.Image = ""
	driver.Configure(cfg)
	if seen, _ := driver.ApplyVolume(ctx, clone, 1); seen.Phase != workerv1.Phase_PHASE_READY {
		t.Fatalf("got %v", seen)
	}
	if _, err := jobs.Get(ctx, "clone-v2", metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("the job stayed: %v", err)
	}
	if seen, _ := driver.ApplyVolume(ctx, clone, 2); seen.Phase != workerv1.Phase_PHASE_READY {
		t.Fatalf("got %v", seen)
	}
}

// A volume that grows is pending until its claim holds what was asked,
// saying when it waits for its workspace to restart, and tells what it
// holds meanwhile.
func TestAGrowingVolumeTellsWhatItHolds(t *testing.T) {
	client := fake.NewClientset()
	driver := WithClient(client, "default", "", Agent{})
	ctx := t.Context()
	if _, err := driver.ApplyVolume(ctx, &workerv1.VolumeSpec{Id: "v1", SizeMb: 1024, Class: "standard"}, 1); err != nil {
		t.Fatal(err)
	}
	holds := func(mib int64, conditions ...corev1.PersistentVolumeClaimCondition) {
		claim, _ := client.CoreV1().PersistentVolumeClaims("default").Get(ctx, "vol-v1", metav1.GetOptions{})
		claim.Status.Phase = corev1.ClaimBound
		claim.Status.Capacity = corev1.ResourceList{corev1.ResourceStorage: *resource.NewQuantity(mib<<20, resource.BinarySI)}
		claim.Status.Conditions = conditions
		if _, err := client.CoreV1().PersistentVolumeClaims("default").UpdateStatus(ctx, claim, metav1.UpdateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	grow := func() *workerv1.Observation {
		seen, err := driver.ApplyVolume(ctx, &workerv1.VolumeSpec{Id: "v1", SizeMb: 2048, Class: "standard"}, 2)
		if err != nil {
			t.Fatal(err)
		}
		return seen
	}
	holds(1024)
	if seen := grow(); seen.Phase != workerv1.Phase_PHASE_PENDING || seen.CapacityMb != 1024 ||
		!strings.Contains(seen.Message, "growing from 1024 to 2048") {
		t.Fatalf("got %v", seen)
	}
	holds(1024, corev1.PersistentVolumeClaimCondition{
		Type: corev1.PersistentVolumeClaimFileSystemResizePending, Status: corev1.ConditionTrue,
	})
	if seen := grow(); seen.Phase != workerv1.Phase_PHASE_PENDING || !strings.Contains(seen.Message, "restarts") {
		t.Fatalf("got %v", seen)
	}
	holds(2048)
	if seen := grow(); seen.Phase != workerv1.Phase_PHASE_READY || seen.CapacityMb != 2048 {
		t.Fatalf("got %v", seen)
	}
}

// A claim keeps the storage class it was made with when its class names
// another later, as a claim's class cannot change; it still grows.
func TestAClaimKeepsWhatCannotChangeAndGrows(t *testing.T) {
	client := fake.NewClientset()
	driver := WithClient(client, "default", "", Agent{})
	configure := func(storageClass string) {
		cfg := worker.DefaultConfig()
		cfg.VolumeClasses = []worker.VolumeClass{{Name: "standard", StorageClass: storageClass, Expandable: true}}
		driver.Configure(cfg)
	}
	ctx := t.Context()
	configure("slow")
	if _, err := driver.ApplyVolume(ctx, &workerv1.VolumeSpec{Id: "v1", SizeMb: 1024, Class: "standard"}, 1); err != nil {
		t.Fatal(err)
	}
	configure("fast")
	if _, err := driver.ApplyVolume(ctx, &workerv1.VolumeSpec{Id: "v1", SizeMb: 2048, Class: "standard"}, 1); err != nil {
		t.Fatal(err)
	}
	claim, _ := client.CoreV1().PersistentVolumeClaims("default").Get(ctx, "vol-v1", metav1.GetOptions{})
	if *claim.Spec.StorageClassName != "slow" || claim.Spec.Resources.Requests.Storage().String() != "2Gi" {
		t.Fatalf("got class %s, size %s", *claim.Spec.StorageClassName, claim.Spec.Resources.Requests.Storage())
	}
	if _, err := driver.ApplyVolume(ctx, &workerv1.VolumeSpec{Id: "v2", SizeMb: 1024, Class: "standard"}, 1); err != nil {
		t.Fatal(err)
	}
	if claim, _ := client.CoreV1().PersistentVolumeClaims("default").Get(ctx, "vol-v2", metav1.GetOptions{}); *claim.Spec.StorageClassName != "fast" {
		t.Fatalf("a new claim got class %s", *claim.Spec.StorageClassName)
	}
}

func TestARestrictedWorkspaceIsNeverWithoutItsPolicy(t *testing.T) {
	client := fake.NewClientset()
	driver := WithClient(client, "workspaces", "http://agent:8081", Agent{Namespace: "idekube", Labels: map[string]string{"app": "agent"}})
	spec := &workerv1.WorkspaceSpec{
		Id: "abc", Running: true, Image: "coder", Port: 80, CpuM: 1000, MemoryMb: 1024,
		Network: &workerv1.NetworkPolicy{Ingress: []*workerv1.NetworkRule{{Peers: []*workerv1.NetworkPeer{
			{Peer: &workerv1.NetworkPeer_Workspaces{Workspaces: &workerv1.WorkspacesPeer{Team: "t1"}}},
		}}}},
	}
	ctx := t.Context()
	if _, err := driver.ApplyWorkspace(ctx, spec, 1); err != nil {
		t.Fatal(err)
	}
	var applied []string
	for _, action := range client.Actions() {
		if action.GetVerb() == "patch" {
			applied = append(applied, action.GetResource().Resource)
		}
	}
	if !slices.Equal(applied, []string{"networkpolicies", "statefulsets"}) {
		t.Fatalf("applied %v", applied)
	}

	// Without workspace network rules, a single shared namespace-wide sidecar
	// guard NetworkPolicy replaces the per-workspace policy.
	spec.Network = nil
	if _, err := driver.ApplyWorkspace(ctx, spec, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := client.NetworkingV1().NetworkPolicies("workspaces").Get(ctx, "ws-abc", metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("per-workspace policy remained when spec.Network is nil: %v", err)
	}
	defaultPolicy, err := client.NetworkingV1().NetworkPolicies("workspaces").Get(ctx, SharedSidecarGuardPolicy, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("shared sidecar guard policy missing when spec.Network is nil: %v", err)
	}
	if !slices.Equal(defaultPolicy.Spec.PolicyTypes, []networkingv1.PolicyType{networkingv1.PolicyTypeIngress}) {
		t.Fatalf("shared guard policy types = %v, want [Ingress]", defaultPolicy.Spec.PolicyTypes)
	}
	if len(defaultPolicy.Spec.Ingress) != 2 || len(defaultPolicy.Spec.Ingress[0].From) != 1 || len(defaultPolicy.Spec.Ingress[1].From) != 0 {
		t.Fatalf("unexpected shared guard policy ingress rules: %+v", defaultPolicy.Spec.Ingress)
	}

	// Stopped, it loses the policy once no pod of it is left.
	spec.Network = &workerv1.NetworkPolicy{}
	if _, err := driver.ApplyWorkspace(ctx, spec, 1); err != nil {
		t.Fatal(err)
	}
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "ws-abc-1", Namespace: "workspaces", Labels: map[string]string{WorkspaceLabel: "abc"}}}
	if _, err := client.CoreV1().Pods("workspaces").Create(ctx, pod, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	spec.Running = false
	if seen, _ := driver.ApplyWorkspace(ctx, spec, 1); seen.Phase != workerv1.Phase_PHASE_PENDING {
		t.Fatalf("got %v", seen)
	}
	if _, err := client.NetworkingV1().NetworkPolicies("workspaces").Get(ctx, "ws-abc", metav1.GetOptions{}); err != nil {
		t.Fatalf("the policy went before the pod: %v", err)
	}
	if err := client.CoreV1().Pods("workspaces").Delete(ctx, "ws-abc-1", metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	if seen, _ := driver.ApplyWorkspace(ctx, spec, 1); seen.Phase != workerv1.Phase_PHASE_STOPPED {
		t.Fatalf("got %v", seen)
	}
	if _, err := client.NetworkingV1().NetworkPolicies("workspaces").Get(ctx, "ws-abc", metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("the policy stayed: %v", err)
	}
}

func TestARestrictedWorkspaceFailsWhereTheAgentKnowsNotItsPods(t *testing.T) {
	client := fake.NewClientset()
	seen, err := WithClient(client, "default", "", Agent{}).ApplyWorkspace(t.Context(), &workerv1.WorkspaceSpec{
		Id: "abc", Running: true, Image: "coder", Port: 80, CpuM: 1000, MemoryMb: 1024, Network: &workerv1.NetworkPolicy{},
	}, 1)
	if err != nil || seen.Phase != workerv1.Phase_PHASE_FAILED {
		t.Fatalf("got %v, %v", seen, err)
	}
	if len(client.Actions()) != 0 {
		t.Errorf("the cluster was called: %v", client.Actions())
	}
}

func TestARunningWorkspaceRestartsOnlyWhenItsSpecChanges(t *testing.T) {
	client := fake.NewClientset()
	agent := Agent{Namespace: "workspaces", Labels: map[string]string{"app": "agent"}}
	driver := WithClient(client, "workspaces", "http://agent:8081", agent)
	ctx := t.Context()
	spec := &workerv1.WorkspaceSpec{Id: "abc", Running: true, Image: "coder", Port: 80, CpuM: 1000, MemoryMb: 1024}
	apply := func() *workerv1.Observation {
		t.Helper()
		seen, err := driver.ApplyWorkspace(ctx, spec, 1)
		if err != nil || seen.Phase == workerv1.Phase_PHASE_FAILED {
			t.Fatal(seen, err)
		}
		return seen
	}
	patches := func() int {
		n := 0
		for _, action := range client.Actions() {
			if action.Matches("patch", "statefulsets") {
				n++
			}
		}
		return n
	}
	// Once the informers know it, as they know what they list.
	listed := func(replicas int32) {
		t.Helper()
		eventually(t, fmt.Sprintf("the informers list the set at %d replicas", replicas), func() bool {
			v := driver.views.Load()
			if v == nil {
				return false
			}
			set, err := v.sets.StatefulSets("workspaces").Get("ws-abc")
			return err == nil && *set.Spec.Replicas == replicas
		})
	}
	apply()
	go func() { _ = driver.Watch(ctx, func(...*workerv1.Object) {}) }()
	listed(1)

	// The worker's settings change: the pod stays as it is.
	cfg := worker.DefaultConfig()
	cfg.CPUOvercommit = 2
	cfg.RegistryMirrors = map[string]string{"docker.io": "mirror.example.org"}
	driver.Configure(cfg)
	apply()
	if patches() != 1 {
		t.Fatalf("applied %d times", patches())
	}

	// So does a change of rules, which have an object of their own.
	spec.Network = &workerv1.NetworkPolicy{}
	apply()
	if patches() != 1 {
		t.Fatalf("applied %d times", patches())
	}

	// The workspace itself changes: it goes down to zero first, and starts
	// anew only once its pod is gone.
	spec.MemoryMb = 2048
	if seen := apply(); seen.Phase != workerv1.Phase_PHASE_PENDING || patches() != 2 {
		t.Fatalf("got %v after %d patches", seen, patches())
	}
	listed(0)
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "ws-abc-0", Namespace: "workspaces",
		Labels: map[string]string{WorkspaceLabel: "abc"}}}
	if _, err := client.CoreV1().Pods("workspaces").Create(ctx, pod, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if apply(); patches() != 2 {
		t.Fatal("started while the previous pod was there")
	}
	if err := client.CoreV1().Pods("workspaces").Delete(ctx, "ws-abc-0", metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	apply()
	set, _ := client.AppsV1().StatefulSets("workspaces").Get(ctx, "ws-abc", metav1.GetOptions{})
	if patches() != 3 || *set.Spec.Replicas != 1 || set.Annotations[SpecAnnotation] != SpecDigest(spec) {
		t.Fatalf("after %d patches: %d replicas of %s", patches(), *set.Spec.Replicas, set.Annotations[SpecAnnotation])
	}
}

// The objects of a resource carry the worker and the generation they were
// applied from; a new generation of the same spec reaches the StatefulSet
// without touching its pods, and what the cluster holds is reported so.
func TestObjectsCarryTheirGenerationAndAreReported(t *testing.T) {
	client := fake.NewClientset()
	driver := WithClient(client, "workspaces", "http://agent:8081", Agent{})
	driver.Identify("w-1")
	ctx := t.Context()
	spec := &workerv1.WorkspaceSpec{Id: "abc", Running: true, Image: "coder", Port: 80, CpuM: 1000, MemoryMb: 1024}
	if _, err := driver.ApplyWorkspace(ctx, spec, 1); err != nil {
		t.Fatal(err)
	}
	before, _ := client.AppsV1().StatefulSets("workspaces").Get(ctx, "ws-abc", metav1.GetOptions{})
	if _, err := driver.ApplyWorkspace(ctx, spec, 2); err != nil {
		t.Fatal(err)
	}
	after, _ := client.AppsV1().StatefulSets("workspaces").Get(ctx, "ws-abc", metav1.GetOptions{})
	if after.Annotations[GenerationAnnotation] != "2" || after.Labels[WorkerLabel] != "w-1" {
		t.Fatalf("got %v, %v", after.Labels, after.Annotations)
	}
	if _, stamped := after.Spec.Template.Labels[WorkerLabel]; stamped || !equality.Semantic.DeepEqual(before.Spec.Template, after.Spec.Template) {
		t.Fatal("a new generation changed the pods' template")
	}
	if _, err := driver.ApplyVolume(ctx, &workerv1.VolumeSpec{Id: "v1", SizeMb: 1024, Class: "standard"}, 7); err != nil {
		t.Fatal(err)
	}
	// Objects explicitly labeled for another worker ("w-2") must be reported ONLY
	// via Strangers and NEVER included in Statuses or deleted by "w-1" — including
	// companion Pods that do not carry idekube.io/worker.
	foreignPVC := &corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: "vol-v2", Namespace: "workspaces",
		Labels: map[string]string{VolumeLabel: "v2", WorkerLabel: "w-2", AgentLabel: "other-release", "app.kubernetes.io/managed-by": "idekube"}}}
	if _, err := client.CoreV1().PersistentVolumeClaims("workspaces").Create(ctx, foreignPVC, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	one := int32(1)
	foreignSet := &appsv1.StatefulSet{
		ObjectMeta: metav1.ObjectMeta{Name: "ws-other1", Namespace: "workspaces",
			Labels: map[string]string{WorkspaceLabel: "other1", WorkerLabel: "w-2", AgentLabel: "other-release", "app.kubernetes.io/managed-by": "idekube"}},
		Spec: appsv1.StatefulSetSpec{Replicas: &one},
	}
	if _, err := client.AppsV1().StatefulSets("workspaces").Create(ctx, foreignSet, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	// Companion pod of ws-other1 has no WorkerLabel, just like real workspace pods.
	foreignPod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "ws-other1-0", Namespace: "workspaces",
		Labels: map[string]string{WorkspaceLabel: "other1", "app.kubernetes.io/managed-by": "idekube"}}}
	if _, err := client.CoreV1().Pods("workspaces").Create(ctx, foreignPod, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	foreignDeploy := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "ws-other2", Namespace: "workspaces",
		Labels: map[string]string{WorkspaceLabel: "other2", WorkerLabel: "w-2", "app.kubernetes.io/managed-by": "idekube"}}}
	if _, err := client.AppsV1().Deployments("workspaces").Create(ctx, foreignDeploy, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	foreignPolicy := &networkingv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Name: "ws-other3", Namespace: "workspaces",
		Labels: map[string]string{WorkspaceLabel: "other3", WorkerLabel: "w-2", "app.kubernetes.io/managed-by": "idekube"}}}
	if _, err := client.NetworkingV1().NetworkPolicies("workspaces").Create(ctx, foreignPolicy, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}

	// Leftovers of THIS worker ("w-1") from an earlier chart release ARE reported
	// in Statuses and can be cleaned up cleanly.
	ownOldSet := &appsv1.StatefulSet{ObjectMeta: metav1.ObjectMeta{Name: "ws-old1", Namespace: "workspaces",
		Labels: map[string]string{WorkspaceLabel: "old1", WorkerLabel: "w-1", AgentLabel: "old-release", "app.kubernetes.io/managed-by": "idekube"}}}
	if _, err := client.AppsV1().StatefulSets("workspaces").Create(ctx, ownOldSet, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	ownOldDeploy := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "ws-old2", Namespace: "workspaces",
		Labels: map[string]string{WorkspaceLabel: "old2", WorkerLabel: "w-1", AgentLabel: "old-release", "app.kubernetes.io/managed-by": "idekube"}}}
	if _, err := client.AppsV1().Deployments("workspaces").Create(ctx, ownOldDeploy, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	ownOldPolicy := &networkingv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Name: "ws-old1", Namespace: "workspaces",
		Labels: map[string]string{WorkspaceLabel: "old1", WorkerLabel: "w-1", AgentLabel: "old-release", "app.kubernetes.io/managed-by": "idekube"}}}
	if _, err := client.NetworkingV1().NetworkPolicies("workspaces").Create(ctx, ownOldPolicy, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	ownOldStandalonePolicy := &networkingv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Name: "ws-old3", Namespace: "workspaces",
		Labels: map[string]string{WorkspaceLabel: "old3", WorkerLabel: "w-1", AgentLabel: "old-release", "app.kubernetes.io/managed-by": "idekube"}}}
	if _, err := client.NetworkingV1().NetworkPolicies("workspaces").Create(ctx, ownOldStandalonePolicy, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	ownOldPVC := &corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: "vol-v3", Namespace: "workspaces",
		Labels: map[string]string{VolumeLabel: "v3", WorkerLabel: "w-1", AgentLabel: "old-release", "app.kubernetes.io/managed-by": "idekube"}}}
	if _, err := client.CoreV1().PersistentVolumeClaims("workspaces").Create(ctx, ownOldPVC, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}

	go func() { _ = driver.Watch(ctx, func(...*workerv1.Object) {}) }()
	var got []string
	eventually(t, "all w-1 objects in namespace are reported without w-2 foreign objects", func() bool {
		statuses, err := driver.Statuses()
		got = nil
		for _, s := range statuses {
			got = append(got, fmt.Sprintf("%s/%s@%d:%s", s.Object.Kind, s.Object.Id, s.Generation, s.Phase))
		}
		return err == nil && len(got) == 6
	})
	slices.Sort(got)
	want := "volume/v1@7:PHASE_PENDING volume/v3@0:PHASE_PENDING workspace/abc@2:PHASE_PENDING workspace/old1@0:PHASE_PENDING workspace/old2@0:PHASE_PENDING workspace/old3@0:PHASE_PENDING"
	if strings.Join(got, " ") != want {
		t.Fatalf("got %v, want %s", got, want)
	}

	// Strangers still counts w-2's StatefulSet and PVC.
	strangers, err := driver.Strangers(ctx)
	if err != nil || strangers["w-2"] != 2 {
		t.Fatalf("Strangers = %v, %v; want w-2 count 2", strangers, err)
	}

	// Delete must REFUSE all w-2 objects and leave them completely intact.
	for _, wsID := range []string{"other1", "other2", "other3"} {
		if _, err := driver.DeleteWorkspace(ctx, wsID); !errors.Is(err, worker.ErrForeignObject) {
			t.Fatalf("DeleteWorkspace(%q) err = %v, want ErrForeignObject", wsID, err)
		}
	}
	if _, err := driver.DeleteVolume(ctx, "v2"); !errors.Is(err, worker.ErrForeignObject) {
		t.Fatalf("DeleteVolume(v2) err = %v, want ErrForeignObject", err)
	}
	gotOtherSet, err := client.AppsV1().StatefulSets("workspaces").Get(ctx, "ws-other1", metav1.GetOptions{})
	if err != nil || gotOtherSet.Spec.Replicas == nil || *gotOtherSet.Spec.Replicas != 1 {
		t.Fatalf("foreign StatefulSet ws-other1 was modified or deleted: %+v, %v", gotOtherSet, err)
	}
	if _, err := client.CoreV1().PersistentVolumeClaims("workspaces").Get(ctx, "vol-v2", metav1.GetOptions{}); err != nil {
		t.Fatalf("foreign PVC vol-v2 was deleted: %v", err)
	}
	if _, err := client.AppsV1().Deployments("workspaces").Get(ctx, "ws-other2", metav1.GetOptions{}); err != nil {
		t.Fatalf("foreign Deployment ws-other2 was deleted: %v", err)
	}
	if _, err := client.NetworkingV1().NetworkPolicies("workspaces").Get(ctx, "ws-other3", metav1.GetOptions{}); err != nil {
		t.Fatalf("foreign NetworkPolicy ws-other3 was deleted: %v", err)
	}

	// Deleting w-1's own unrecognized leftovers succeeds cleanly.
	if seen, err := driver.DeleteWorkspace(ctx, "old1"); err != nil || seen.Phase != workerv1.Phase_PHASE_PENDING {
		t.Fatalf("first delete of running own StatefulSet: %v, %v", seen, err)
	}
	if seen, err := driver.DeleteWorkspace(ctx, "old1"); err != nil || seen.Phase != workerv1.Phase_PHASE_ABSENT {
		t.Fatalf("second delete of own StatefulSet: %v, %v", seen, err)
	}
	if _, err := client.AppsV1().StatefulSets("workspaces").Get(ctx, "ws-old1", metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("own statefulset ws-old1 was not removed: %v", err)
	}
	if _, err := client.NetworkingV1().NetworkPolicies("workspaces").Get(ctx, "ws-old1", metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("own network policy ws-old1 was not removed: %v", err)
	}
	if seen, err := driver.DeleteWorkspace(ctx, "old2"); err != nil || seen.Phase != workerv1.Phase_PHASE_ABSENT {
		t.Fatalf("delete own Deployment: %v, %v", seen, err)
	}
	if _, err := client.AppsV1().Deployments("workspaces").Get(ctx, "ws-old2", metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("own deployment ws-old2 was not removed: %v", err)
	}
	if seen, err := driver.DeleteWorkspace(ctx, "old3"); err != nil || seen.Phase != workerv1.Phase_PHASE_ABSENT {
		t.Fatalf("delete standalone own NetworkPolicy: %v, %v", seen, err)
	}
	if _, err := client.NetworkingV1().NetworkPolicies("workspaces").Get(ctx, "ws-old3", metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("own network policy ws-old3 was not removed: %v", err)
	}
	if seen, err := driver.DeleteVolume(ctx, "v3"); err != nil || seen.Phase != workerv1.Phase_PHASE_ABSENT {
		t.Fatalf("delete own volume v3: %v, %v", seen, err)
	}
}

// A pod that ended keeps its address, which another pod may hold by now:
// requests go to the live pod, a ready one before one that is not.
func TestAWorkspaceIsRoutedToItsLivePod(t *testing.T) {
	client := fake.NewClientset()
	driver := WithClient(client, "workspaces", "http://agent:8081", Agent{})
	ctx := t.Context()
	spec := &workerv1.WorkspaceSpec{Id: "abc", Running: true, Image: "coder", Port: 80, CpuM: 1000, MemoryMb: 1024}
	if _, err := driver.ApplyWorkspace(ctx, spec, 1); err != nil {
		t.Fatal(err)
	}
	pod := func(name, ip string, phase corev1.PodPhase, ready bool) {
		p := &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "workspaces", Labels: Agent{}.Owned()},
			Status:     corev1.PodStatus{Phase: phase, PodIP: ip},
		}
		p.Labels[WorkspaceLabel] = "abc"
		if ready {
			p.Status.Conditions = []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}
		}
		if _, err := client.CoreV1().Pods("workspaces").Create(ctx, p, metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	pod("evicted", "10.0.0.1", corev1.PodFailed, false)
	pod("starting", "10.0.0.2", corev1.PodRunning, false)
	pod("serving", "10.0.0.3", corev1.PodRunning, true)
	go func() { _ = driver.Watch(ctx, func(...*workerv1.Object) {}) }()
	var routes []gateway.Route
	eventually(t, "a route comes", func() bool {
		var err error
		routes, err = driver.Routes()
		return err == nil && len(routes) == 1 && routes[0].Address != ""
	})
	if routes[0].Address != "10.0.0.3" || !routes[0].Ready {
		t.Fatalf("routed to %s, ready %v", routes[0].Address, routes[0].Ready)
	}
}

func TestSidecarMTLSSecretLifecycleAndRotationWithoutRestart(t *testing.T) {
	client := fake.NewClientset()
	ag := Agent{Namespace: "idekube", Labels: map[string]string{"app": "agent"}}
	driver := WithClient(client, "workspaces", "http://agent:8081", ag)
	ctx := t.Context()

	spec := &workerv1.WorkspaceSpec{
		Id: "mtls1", Running: true, Image: "coder", Port: 80, CpuM: 1000, MemoryMb: 1024,
		AccessToken: "access-tok", SidecarToken: "sidecar-tok",
		SidecarTls: &workerv1.SidecarTLS{
			CaCert: "CA-V1", Cert: "CERT-V1", Key: "KEY-V1",
		},
	}
	if _, err := driver.ApplyWorkspace(ctx, spec, 1); err != nil {
		t.Fatal(err)
	}

	// Secret exists with expected keys and OwnerReference to the StatefulSet.
	set, err := client.AppsV1().StatefulSets("workspaces").Get(ctx, "ws-mtls1", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if set.Annotations[SidecarMTLSAnnotation] != "1" || set.Spec.Template.Annotations[SidecarMTLSAnnotation] != "1" {
		t.Fatalf("missing sidecar-mtls annotation on set=%v template=%v", set.Annotations, set.Spec.Template.Annotations)
	}
	secret, err := client.CoreV1().Secrets("workspaces").Get(ctx, "ws-mtls1-tls", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if string(secret.Data["ca.crt"]) != "CA-V1" || string(secret.Data["tls.crt"]) != "CERT-V1" || string(secret.Data["tls.key"]) != "KEY-V1" {
		t.Fatalf("unexpected secret data: %v", secret.Data)
	}
	if len(secret.OwnerReferences) != 1 || secret.OwnerReferences[0].Kind != "StatefulSet" || secret.OwnerReferences[0].Name != "ws-mtls1" {
		t.Fatalf("secret missing StatefulSet OwnerReference: %+v", secret.OwnerReferences)
	}

	// TLS volume must be mounted ONLY in the idekube sidecar container, NEVER in workspace.
	wsContainer := set.Spec.Template.Spec.Containers[0]
	for _, m := range wsContainer.VolumeMounts {
		if m.Name == sidecarTLSVol || m.MountPath == SidecarTLSDir {
			t.Fatalf("workspace container unexpectedly mounts sidecar TLS volume: %+v", m)
		}
	}
	sidecarContainer := set.Spec.Template.Spec.InitContainers[0]
	foundMount, foundPort := false, false
	for _, m := range sidecarContainer.VolumeMounts {
		if m.Name == sidecarTLSVol && m.MountPath == SidecarTLSDir && m.ReadOnly {
			foundMount = true
		}
	}
	for _, p := range sidecarContainer.Ports {
		if p.Name == "agent" && p.ContainerPort == worker.SidecarAgentPort {
			foundPort = true
		}
	}
	if !foundMount || !foundPort {
		t.Fatalf("sidecar container missing TLS mount (%v) or agent port 7071 (%v)", foundMount, foundPort)
	}

	// Rotating SidecarTls updates the Secret in-place without patching/restarting the StatefulSet.
	stsPatches := func() int {
		n := 0
		for _, a := range client.Actions() {
			if a.Matches("patch", "statefulsets") {
				n++
			}
		}
		return n
	}
	beforePatches := stsPatches()
	rotated := &workerv1.WorkspaceSpec{
		Id: "mtls1", Running: true, Image: "coder", Port: 80, CpuM: 1000, MemoryMb: 1024,
		AccessToken: "access-tok", SidecarToken: "sidecar-tok",
		SidecarTls: &workerv1.SidecarTLS{
			CaCert: "CA-V2", Cert: "CERT-V2", Key: "KEY-V2",
		},
	}
	if SpecDigest(spec) != SpecDigest(rotated) {
		t.Fatal("SpecDigest changed when only SidecarTls rotated")
	}
	if _, err := driver.ApplyWorkspace(ctx, rotated, 1); err != nil {
		t.Fatal(err)
	}
	if stsPatches() != beforePatches {
		t.Fatalf("cert rotation patched StatefulSet (%d -> %d)", beforePatches, stsPatches())
	}
	secret, err = client.CoreV1().Secrets("workspaces").Get(ctx, "ws-mtls1-tls", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if string(secret.Data["ca.crt"]) != "CA-V2" || string(secret.Data["tls.crt"]) != "CERT-V2" || string(secret.Data["tls.key"]) != "KEY-V2" {
		t.Fatalf("secret not updated on rotation: %v", secret.Data)
	}

	// Watch + Sidecars() detects mTLS pods on :7071 and keeps legacy pre-upgrade pods on :7070.
	mtlsPod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name: "ws-mtls1-0", Namespace: "workspaces",
			Labels:      set.Spec.Template.Labels,
			Annotations: set.Spec.Template.Annotations,
		},
		Spec: set.Spec.Template.Spec,
		Status: corev1.PodStatus{
			Phase: corev1.PodRunning,
			PodIP: "10.0.1.10",
			InitContainerStatuses: []corev1.ContainerStatus{{
				Name: "idekube", ContainerID: "c-mtls",
				State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}},
			}},
		},
	}
	if _, err := client.CoreV1().Pods("workspaces").Create(ctx, mtlsPod, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	// Pre-upgrade pod created without SidecarTls even after its StatefulSet carries SidecarMTLSAnnotation.
	legacySpec := &workerv1.WorkspaceSpec{
		Id: "legacy1", Running: true, Image: "coder", Port: 80, CpuM: 1000, MemoryMb: 1024,
		AccessToken: "a-leg", SidecarToken: "s-leg",
	}
	if _, err := driver.ApplyWorkspace(ctx, legacySpec, 1); err != nil {
		t.Fatal(err)
	}
	legacySet, _ := client.AppsV1().StatefulSets("workspaces").Get(ctx, "ws-legacy1", metav1.GetOptions{})
	legacyPod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name: "ws-legacy1-0", Namespace: "workspaces",
			Labels: legacySet.Spec.Template.Labels,
		},
		Spec: legacySet.Spec.Template.Spec,
		Status: corev1.PodStatus{
			Phase: corev1.PodRunning,
			PodIP: "10.0.1.11",
			InitContainerStatuses: []corev1.ContainerStatus{{
				Name: "idekube", ContainerID: "c-legacy",
				State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}},
			}},
		},
	}
	if _, err := client.CoreV1().Pods("workspaces").Create(ctx, legacyPod, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	// Simulate StatefulSet later gaining SidecarMTLSAnnotation on a generation bump while the old OnDelete pod stays live.
	legacySpec.SidecarTls = &workerv1.SidecarTLS{CaCert: "CA", Cert: "CERT", Key: "KEY"}
	if _, err := driver.ApplyWorkspace(ctx, legacySpec, 2); err != nil {
		t.Fatal(err)
	}

	go func() { _ = driver.Watch(ctx, func(...*workerv1.Object) {}) }()
	var targets []worker.SidecarTarget
	eventually(t, "both sidecar targets appear", func() bool {
		var err error
		targets, err = driver.Sidecars()
		return err == nil && len(targets) == 2
	})
	byID := map[string]worker.SidecarTarget{}
	for _, tgt := range targets {
		byID[tgt.Workspace] = tgt
	}
	if got := byID["mtls1"]; !got.MTLS || got.AgentAddress != "10.0.1.10:7071" || got.Address != "10.0.1.10:7070" {
		t.Fatalf("mTLS target unexpected: %+v", got)
	}
	if got := byID["legacy1"]; got.MTLS || got.AgentAddress != "" || got.Address != "10.0.1.11:7070" {
		t.Fatalf("pre-upgrade OnDelete pod was wrongly switched to mTLS: %+v", got)
	}

	// Stopping removes the TLS secret once the pod is gone.
	if err := client.CoreV1().Pods("workspaces").Delete(ctx, "ws-mtls1-0", metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	spec.Running = false
	if _, err := driver.ApplyWorkspace(ctx, spec, 2); err != nil {
		t.Fatal(err)
	}
	if seen, err := driver.ApplyWorkspace(ctx, spec, 2); err != nil || seen.Phase != workerv1.Phase_PHASE_STOPPED {
		t.Fatalf("stop got %v, %v", seen, err)
	}
	if _, err := client.CoreV1().Secrets("workspaces").Get(ctx, "ws-mtls1-tls", metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("TLS secret remained after stop: %v", err)
	}
}

func testSidecarTLS(t *testing.T, wsID, caCN string, ttl time.Duration) (caPEM string, tlsSpec *workerv1.SidecarTLS) {
	t.Helper()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	caTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: caCN},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(365 * 24 * time.Hour),
		KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign, BasicConstraintsValid: true, IsCA: true,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	caCert, err := x509.ParseCertificate(caDER)
	if err != nil {
		t.Fatal(err)
	}
	caPEM = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}))
	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	name := worker.SidecarServerName(wsID)
	leafTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: name}, DNSNames: []string{name},
		NotBefore: now.Add(-time.Minute), NotAfter: now.Add(ttl),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, leafTmpl, caCert, &leafKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	leafKeyDER, err := x509.MarshalPKCS8PrivateKey(leafKey)
	if err != nil {
		t.Fatal(err)
	}
	return caPEM, &workerv1.SidecarTLS{
		CaCert: caPEM,
		Cert:   string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: leafDER})),
		Key:    string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: leafKeyDER})),
	}
}

func TestSidecarTLSSecretNoChurnAndStaleDetection(t *testing.T) {
	client := fake.NewClientset()
	ag := Agent{Namespace: "idekube", Labels: map[string]string{"app": "agent"}}
	driver := WithClient(client, "workspaces", "http://agent:8081", ag)
	ctx := t.Context()

	ca1, tls1 := testSidecarTLS(t, "renew1", "ca-1", 30*24*time.Hour)
	spec := &workerv1.WorkspaceSpec{
		Id: "renew1", Running: true, Image: "coder", Port: 80, CpuM: 1000, MemoryMb: 1024,
		AccessToken: "a1", SidecarToken: "s1", SidecarTls: tls1,
	}
	if _, err := driver.ApplyWorkspace(ctx, spec, 1); err != nil {
		t.Fatal(err)
	}
	// Fake clientset does not auto-assign UIDs; stamp a realistic StatefulSet UID
	// and reconcile once so the Secret carries that OwnerReference.
	set, err := client.AppsV1().StatefulSets("workspaces").Get(ctx, "ws-renew1", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	set.UID = types.UID("sts-uid-1")
	if _, err := client.AppsV1().StatefulSets("workspaces").Update(ctx, set, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := driver.ApplyWorkspace(ctx, spec, 1); err != nil {
		t.Fatal(err)
	}
	initialSecret, err := client.CoreV1().Secrets("workspaces").Get(ctx, "ws-renew1-tls", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(initialSecret.OwnerReferences) != 1 || initialSecret.OwnerReferences[0].UID != types.UID("sts-uid-1") {
		t.Fatalf("unexpected OwnerReferences: %+v", initialSecret.OwnerReferences)
	}

	// Simulate repeated 2s PHASE_PENDING ticks with freshly minted certs under the
	// same CA: ApplyWorkspace must NOT churn the Secret in etcd.
	client.ClearActions()
	_, tlsFresh := testSidecarTLS(t, "renew1", "ca-1", 30*24*time.Hour)
	tlsFresh.CaCert = ca1
	specPending := &workerv1.WorkspaceSpec{
		Id: "renew1", Running: true, Image: "coder", Port: 80, CpuM: 1000, MemoryMb: 1024,
		AccessToken: "a1", SidecarToken: "s1", SidecarTls: tlsFresh,
	}
	if _, err := driver.ApplyWorkspace(ctx, specPending, 1); err != nil {
		t.Fatal(err)
	}
	for _, act := range client.Actions() {
		if act.Matches("patch", "secrets") || act.Matches("update", "secrets") || act.Matches("create", "secrets") {
			t.Fatalf("pending reconcile churned valid Secret: %v", act)
		}
	}
	stillSecret, _ := client.CoreV1().Secrets("workspaces").Get(ctx, "ws-renew1-tls", metav1.GetOptions{})
	if string(stillSecret.Data["tls.crt"]) != string(initialSecret.Data["tls.crt"]) {
		t.Fatal("valid non-expiring Secret data was needlessly overwritten")
	}

	// Start informers and create a live pod so StaleSidecarTLS inspects the Secret.
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name: "ws-renew1-0", Namespace: "workspaces",
			Labels: set.Spec.Template.Labels, Annotations: set.Spec.Template.Annotations,
		},
		Spec: set.Spec.Template.Spec,
		Status: corev1.PodStatus{
			Phase: corev1.PodRunning, PodIP: "10.0.2.5",
			InitContainerStatuses: []corev1.ContainerStatus{{
				Name: "idekube", ContainerID: "c-renew1",
				State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}},
			}},
		},
	}
	if _, err := client.CoreV1().Pods("workspaces").Create(ctx, pod, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	go func() { _ = driver.Watch(ctx, func(...*workerv1.Object) {}) }()
	eventually(t, "informers cache renew1 pod and secret", func() bool {
		v := driver.views.Load()
		if v == nil || v.secrets == nil {
			return false
		}
		_, err := v.secrets.Secrets("workspaces").Get("ws-renew1-tls")
		targets, err2 := driver.Sidecars()
		return err == nil && err2 == nil && len(targets) == 1
	})

	// Fresh cert + matching CA -> not stale.
	if stale, err := driver.StaleSidecarTLS(ca1, time.Now(), worker.SidecarCertRenewBefore); err != nil || len(stale) != 0 {
		t.Fatalf("fresh secret reported stale: %v, %v", stale, err)
	}
	// Approaching expiry (24 days later -> 6d left < 7d renew window) -> stale.
	if stale, err := driver.StaleSidecarTLS(ca1, time.Now().Add(24*24*time.Hour), worker.SidecarCertRenewBefore); err != nil || !slices.Equal(stale, []string{"renew1"}) {
		t.Fatalf("expiring secret not detected: %v, %v", stale, err)
	}
	// CA bundle changed after RotateCA -> stale.
	ca2, tls2 := testSidecarTLS(t, "renew1", "ca-2", 30*24*time.Hour)
	dualBundle := ca2 + ca1
	if stale, err := driver.StaleSidecarTLS(dualBundle, time.Now(), worker.SidecarCertRenewBefore); err != nil || !slices.Equal(stale, []string{"renew1"}) {
		t.Fatalf("CA bundle drift not detected: %v, %v", stale, err)
	}

	// Re-applying with rotated dual-CA bundle updates Secret in place with zero StatefulSet restart.
	tls2.CaCert = dualBundle
	specRotated := &workerv1.WorkspaceSpec{
		Id: "renew1", Running: true, Image: "coder", Port: 80, CpuM: 1000, MemoryMb: 1024,
		AccessToken: "a1", SidecarToken: "s1", SidecarTls: tls2,
	}
	client.ClearActions()
	if _, err := driver.ApplyWorkspace(ctx, specRotated, 1); err != nil {
		t.Fatal(err)
	}
	for _, act := range client.Actions() {
		if act.Matches("patch", "statefulsets") {
			t.Fatalf("CA rotation patched StatefulSet: %v", act)
		}
	}
	updatedSecret, _ := client.CoreV1().Secrets("workspaces").Get(ctx, "ws-renew1-tls", metav1.GetOptions{})
	if string(updatedSecret.Data["ca.crt"]) != dualBundle || string(updatedSecret.Data["tls.crt"]) != tls2.Cert {
		t.Fatal("Secret was not updated on CA rotation")
	}
	if len(updatedSecret.OwnerReferences) != 1 || updatedSecret.OwnerReferences[0].UID != types.UID("sts-uid-1") {
		t.Fatalf("duplicate or lost OwnerReferences after rotation: %+v", updatedSecret.OwnerReferences)
	}
}

func TestBuildNetworkPolicyCarvesSidecarPorts(t *testing.T) {
	ag := Agent{Namespace: "idekube", Labels: map[string]string{"app.kubernetes.io/component": "agent"}}
	dns := worker.DefaultConfig().DNS

	// Helper verifying no non-agent ingress rule admits port 7070 or 7071.
	assertSidecarPortsIsolated := func(t *testing.T, policy *networkingv1.NetworkPolicySpec) {
		t.Helper()
		for i, rule := range policy.Ingress {
			isAgent := len(rule.From) == 1 && rule.From[0].NamespaceSelector != nil &&
				rule.From[0].NamespaceSelector.MatchLabels[corev1.LabelMetadataName] == "idekube"
			if isAgent {
				continue
			}
			if len(rule.Ports) == 0 {
				t.Fatalf("non-agent ingress rule %d has empty Ports (would admit all ports including 7070/7071)", i)
			}
			for _, p := range rule.Ports {
				first := p.Port.IntVal
				last := first
				if p.EndPort != nil {
					last = *p.EndPort
				}
				if first <= worker.SidecarAgentPort && last >= worker.SidecarPort {
					t.Fatalf("non-agent ingress rule %d admits sidecar port in range %d..%d (%s)", i, first, last, *p.Protocol)
				}
			}
		}
	}

	applyAndGet := func(t *testing.T, spec *workerv1.WorkspaceSpec) *networkingv1.NetworkPolicy {
		t.Helper()
		built, err := BuildNetworkPolicy(spec, "workspaces", ag, dns)
		if err != nil {
			t.Fatalf("BuildNetworkPolicy failed: %v", err)
		}
		if built == nil {
			t.Fatal("BuildNetworkPolicy returned nil when agent identity is configured")
		}
		client := fake.NewClientset()
		got, err := client.NetworkingV1().NetworkPolicies("workspaces").Apply(t.Context(), built, applyOptions)
		if err != nil {
			t.Fatalf("Apply NetworkPolicy failed: %v", err)
		}
		return got
	}

	t.Run("unrestricted workspace delegates sidecar isolation to shared guard policy", func(t *testing.T) {
		built, err := BuildNetworkPolicy(&workerv1.WorkspaceSpec{Id: "open", Running: true}, "workspaces", ag, dns)
		if err != nil {
			t.Fatalf("BuildNetworkPolicy failed: %v", err)
		}
		if built != nil {
			t.Fatalf("expected nil per-workspace policy when spec.Network is nil, got %+v", built)
		}
		guard := BuildSharedSidecarGuardPolicy("workspaces", ag)
		if guard == nil {
			t.Fatal("BuildSharedSidecarGuardPolicy returned nil when agent identity is configured")
		}
		client := fake.NewClientset()
		got, err := client.NetworkingV1().NetworkPolicies("workspaces").Apply(t.Context(), guard, applyOptions)
		if err != nil {
			t.Fatalf("Apply shared guard NetworkPolicy failed: %v", err)
		}
		if !slices.Equal(got.Spec.PolicyTypes, []networkingv1.PolicyType{networkingv1.PolicyTypeIngress}) {
			t.Fatalf("policyTypes = %v, want [Ingress]", got.Spec.PolicyTypes)
		}
		if len(got.Spec.PodSelector.MatchExpressions) != 2 || got.Spec.PodSelector.MatchExpressions[0].Key != WorkspaceLabel ||
			got.Spec.PodSelector.MatchExpressions[1].Key != AgentLabel || got.Spec.PodSelector.MatchExpressions[1].Operator != metav1.LabelSelectorOpDoesNotExist {
			t.Fatalf("shared guard podSelector must scope to workspace pods only: %+v", got.Spec.PodSelector)
		}
		if len(got.Spec.Ingress) != 2 {
			t.Fatalf("ingress rules = %d, want 2", len(got.Spec.Ingress))
		}
		agentPorts := got.Spec.Ingress[0].Ports
		if len(agentPorts) != 1 || agentPorts[0].Port.IntVal != worker.SidecarPort || *agentPorts[0].EndPort != worker.SidecarAgentPort {
			t.Fatalf("agent ingress ports = %+v, want TCP 7070..7071", agentPorts)
		}
		assertSidecarPortsIsolated(t, &got.Spec)
	})

	t.Run("restricted workspace carves 7070 and 7071 from every non-agent ingress rule", func(t *testing.T) {
		peer := []*workerv1.NetworkPeer{{Peer: &workerv1.NetworkPeer_Workspaces{Workspaces: &workerv1.WorkspacesPeer{Team: "t1"}}}}
		got := applyAndGet(t, &workerv1.WorkspaceSpec{
			Id: "net1", Running: true,
			Network: &workerv1.NetworkPolicy{
				Ingress: []*workerv1.NetworkRule{
					// Empty ports = allow all -> must carve out 7070..7071.
					{Peers: peer},
					// Spanning range 7000..7100 -> must split into 7000..7069 and 7072..7100.
					{Peers: peer, Ports: []*workerv1.PortRange{{Protocol: workerv1.Protocol_PROTOCOL_TCP, First: 7000, Last: 7100}}},
					// Boundary range 7069..7072 -> must split into single ports 7069 and 7072.
					{Peers: peer, Ports: []*workerv1.PortRange{{Protocol: workerv1.Protocol_PROTOCOL_TCP, First: 7069, Last: 7072}}},
					// Exact 7070 only -> rule must be dropped entirely (NEVER emit empty Ports!).
					{Peers: peer, Ports: []*workerv1.PortRange{{Protocol: workerv1.Protocol_PROTOCOL_TCP, First: 7070, Last: 7070}}},
					// Exact 7071 only -> rule must be dropped entirely.
					{Peers: peer, Ports: []*workerv1.PortRange{{Protocol: workerv1.Protocol_PROTOCOL_TCP, First: 7071, Last: 7071}}},
					// Exact 7070..7071 -> rule must be dropped entirely.
					{Peers: peer, Ports: []*workerv1.PortRange{{Protocol: workerv1.Protocol_PROTOCOL_TCP, First: 7070, Last: 7071}}},
					// Regular port 80 -> kept untouched.
					{Peers: peer, Ports: []*workerv1.PortRange{{Protocol: workerv1.Protocol_PROTOCOL_TCP, First: 80, Last: 80}}},
				},
			},
		})
		// Agent rule (1) + 4 surviving non-agent rules (empty, 7000..7100, 7069..7072, 80) = 5.
		if len(got.Spec.Ingress) != 5 {
			t.Fatalf("ingress rules = %d, want 5 (3 sidecar-only rules should be dropped)", len(got.Spec.Ingress))
		}
		assertSidecarPortsIsolated(t, &got.Spec)

		// Verify 7000..7100 split into [7000..7069, 7072..7100].
		split := got.Spec.Ingress[2].Ports
		if len(split) != 2 || split[0].Port.IntVal != 7000 || *split[0].EndPort != 7069 || split[1].Port.IntVal != 7072 || *split[1].EndPort != 7100 {
			t.Fatalf("7000..7100 carved as %+v", split)
		}
		// Verify 7069..7072 split into single ports [7069, 7072] with nil EndPort.
		boundary := got.Spec.Ingress[3].Ports
		if len(boundary) != 2 || boundary[0].Port.IntVal != 7069 || boundary[0].EndPort != nil || boundary[1].Port.IntVal != 7072 || boundary[1].EndPort != nil {
			t.Fatalf("7069..7072 carved as %+v", boundary)
		}
		// Verify port 80 preserved.
		port80 := got.Spec.Ingress[4].Ports
		if len(port80) != 1 || port80[0].Port.IntVal != 80 || port80[0].EndPort != nil {
			t.Fatalf("port 80 carved as %+v", port80)
		}
	})
}

// eventually waits until ok, as the informers catch up.
func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting until %s", what)
		}
	}
}

// Only the nodes workspaces may run on count: those the worker's selector
// picks, whose taints workspaces tolerate, or a device class's do.
func TestTheInventoryCountsTheNodesWorkspacesMayRunOn(t *testing.T) {
	node := func(name string, cpu, memory string, labels map[string]string, taints ...corev1.Taint) *corev1.Node {
		return &corev1.Node{
			ObjectMeta: metav1.ObjectMeta{Name: name, Labels: labels},
			Spec:       corev1.NodeSpec{Taints: taints},
			Status: corev1.NodeStatus{
				Allocatable: corev1.ResourceList{
					corev1.ResourceCPU: resource.MustParse(cpu), corev1.ResourceMemory: resource.MustParse(memory),
					"nvidia.com/gpu": resource.MustParse("2"),
				},
				Conditions: []corev1.NodeCondition{{Type: corev1.NodeReady, Status: corev1.ConditionTrue}},
			},
		}
	}
	pool := map[string]string{"pool": "workspaces"}
	gpu := map[string]string{"pool": "workspaces", "gpu": "t4"}
	client := fake.NewClientset(
		node("small", "4", "8Gi", pool),
		node("large", "16", "64Gi", pool),
		node("control-plane", "64", "256Gi", nil),
		node("tainted", "32", "128Gi", pool, corev1.Taint{Key: "dedicated", Value: "db", Effect: corev1.TaintEffectNoSchedule}),
		node("gpu", "8", "32Gi", gpu, corev1.Taint{Key: "nvidia.com/gpu", Effect: corev1.TaintEffectNoSchedule}),
	)
	driver := WithClient(client, "workspaces", "", Agent{})
	cfg := worker.DefaultConfig()
	cfg.NodeSelector = pool
	cfg.Accelerators = []worker.AcceleratorClass{{
		Name: "t4", Resource: "nvidia.com/gpu", NodeSelector: map[string]string{"gpu": "t4"},
		Tolerations: []worker.Toleration{{Key: "nvidia.com/gpu", Operator: "Exists"}},
	}}
	driver.Configure(cfg)
	inv, err := driver.Inventory(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if inv.CpuM != 28000 || inv.MemoryMb != 104*1024 || inv.LargestCpuM != 16000 || inv.Accelerators["t4"] != 2 {
		t.Fatalf("got %v", inv)
	}
}

func TestInventorySharedPhysicalCapacityAndPools(t *testing.T) {
	makeNode := func(name string, labels map[string]string, alloc corev1.ResourceList) *corev1.Node {
		alloc[corev1.ResourceCPU] = resource.MustParse("16")
		alloc[corev1.ResourceMemory] = resource.MustParse("64Gi")
		return &corev1.Node{
			ObjectMeta: metav1.ObjectMeta{Name: name, Labels: labels},
			Status: corev1.NodeStatus{
				Allocatable: alloc,
				Conditions:  []corev1.NodeCondition{{Type: corev1.NodeReady, Status: corev1.ConditionTrue}},
			},
		}
	}

	ascend18 := worker.AcceleratorClass{
		Name: "ascend-910b3-1-8", Resource: "huawei.com/Ascend910B3",
		ExtraResources: map[string]int64{"huawei.com/Ascend910B3-memory": 8000},
		NodeSelector:   map[string]string{"accelerator": "ascend-910b3"},
	}
	ascend14 := worker.AcceleratorClass{
		Name: "ascend-910b3-1-4", Resource: "huawei.com/Ascend910B3",
		ExtraResources: map[string]int64{"huawei.com/Ascend910B3-memory": 16000},
		NodeSelector:   map[string]string{"accelerator": "ascend-910b3"},
	}
	ascend12 := worker.AcceleratorClass{
		Name: "ascend-910b3-1-2", Resource: "huawei.com/Ascend910B3",
		ExtraResources: map[string]int64{"huawei.com/Ascend910B3-memory": 32000},
		NodeSelector:   map[string]string{"accelerator": "ascend-910b3"},
	}
	a100 := worker.AcceleratorClass{
		Name: "a100-1-4", Resource: "nvidia.com/gpu",
		ExtraResources: map[string]int64{"nvidia.com/gpumem": 20000, "nvidia.com/gpucores": 25},
		NodeSelector:   map[string]string{"gpu-model": "a100"},
	}
	t4 := worker.AcceleratorClass{
		Name: "t4-1-2", Resource: "nvidia.com/gpu",
		ExtraResources: map[string]int64{"nvidia.com/gpumem": 8000, "nvidia.com/gpucores": 50},
		NodeSelector:   map[string]string{"gpu-model": "t4"},
	}

	client := fake.NewClientset(
		makeNode("npu-1", map[string]string{"accelerator": "ascend-910b3"}, corev1.ResourceList{
			"huawei.com/Ascend910B3":        resource.MustParse("8"),
			"huawei.com/Ascend910B3-memory": resource.MustParse("64000"),
		}),
		makeNode("a100-1", map[string]string{"gpu-model": "a100"}, corev1.ResourceList{
			"nvidia.com/gpu":      resource.MustParse("4"),
			"nvidia.com/gpumem":   resource.MustParse("80000"),
			"nvidia.com/gpucores": resource.MustParse("100"),
		}),
		makeNode("t4-1", map[string]string{"gpu-model": "t4"}, corev1.ResourceList{
			"nvidia.com/gpu":      resource.MustParse("4"),
			"nvidia.com/gpumem":   resource.MustParse("16000"),
			"nvidia.com/gpucores": resource.MustParse("100"),
		}),
	)

	driver := WithClient(client, "workspaces", "", Agent{})
	cfg := worker.DefaultConfig()
	cfg.Accelerators = []worker.AcceleratorClass{ascend18, ascend14, ascend12, a100, t4}
	driver.Configure(cfg)

	inv, err := driver.Inventory(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	// Per-class max schedulable units.
	wantAcc := map[string]uint32{
		"ascend-910b3-1-8": 8,
		"ascend-910b3-1-4": 4,
		"ascend-910b3-1-2": 2,
		"a100-1-4":         4,
		"t4-1-2":           2,
	}
	for cls, want := range wantAcc {
		if got := inv.Accelerators[cls]; got != want {
			t.Errorf("Accelerators[%s] = %d, want %d", cls, got, want)
		}
	}

	// Global physical extended resources counted once per node (no 3x double-counting across sibling slices).
	wantExt := map[string]uint64{
		"huawei.com/Ascend910B3":        8,
		"huawei.com/Ascend910B3-memory": 64000,
		"nvidia.com/gpu":                8,
		"nvidia.com/gpumem":             96000,
		"nvidia.com/gpucores":           200,
	}
	for res, want := range wantExt {
		if got := inv.ExtendedResources[res]; got != want {
			t.Errorf("ExtendedResources[%s] = %d, want %d", res, got, want)
		}
	}

	// Disjoint pools partitioned by PoolKey so A100 and T4 do not cross-subsidize.
	pools := map[string]map[string]uint64{}
	for _, p := range inv.ResourcePools {
		pools[p.Selector] = p.Resources
	}
	if len(pools) != 3 {
		t.Fatalf("got %d pools, want 3: %+v", len(pools), pools)
	}
	if got := pools[ascend14.PoolKey()]["huawei.com/Ascend910B3-memory"]; got != 64000 {
		t.Errorf("ascend pool memory = %d, want 64000", got)
	}
	if got := pools[a100.PoolKey()]["nvidia.com/gpumem"]; got != 80000 {
		t.Errorf("a100 pool gpumem = %d, want 80000", got)
	}
	if got := pools[t4.PoolKey()]["nvidia.com/gpumem"]; got != 16000 {
		t.Errorf("t4 pool gpumem = %d, want 16000", got)
	}
}

func TestApplyVolumeUsesInformerAndSkipsJobLookupWithoutTransfer(t *testing.T) {
	client := fake.NewClientset()
	driver := WithClient(client, "default", "", Agent{})
	ctx := t.Context()
	if _, err := driver.ApplyVolume(ctx, &workerv1.VolumeSpec{Id: "v1", SizeMb: 1024, Class: "standard"}, 1); err != nil {
		t.Fatal(err)
	}
	go func() { _ = driver.Watch(ctx, func(...*workerv1.Object) {}) }()
	eventually(t, "informer caches vol-v1", func() bool {
		return driver.Watched() && driver.claim("vol-v1") != nil
	})

	client.ClearActions()
	if _, err := driver.ApplyVolume(ctx, &workerv1.VolumeSpec{Id: "v1", SizeMb: 1024, Class: "standard", Existing: true}, 2); err != nil {
		t.Fatal(err)
	}
	for _, action := range client.Actions() {
		if action.Matches("get", "persistentvolumeclaims") {
			t.Errorf("unexpected direct PVC Get when cached: %v", action)
		}
		if action.GetResource().Resource == "jobs" {
			t.Errorf("unexpected Job API call when no transfer is active: %v", action)
		}
	}

	// An existing claim not yet in the informer cache must be verified against
	// the API server rather than reported as absent.
	uncached := &corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{
		Name: "vol-v2", Namespace: "default",
	}}
	if _, err := client.CoreV1().PersistentVolumeClaims("default").Create(ctx, uncached, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	seen, err := driver.ApplyVolume(ctx, &workerv1.VolumeSpec{Id: "v2", SizeMb: 1024, Class: "standard", Existing: true}, 1)
	if err != nil || seen.Phase == workerv1.Phase_PHASE_ABSENT {
		t.Fatalf("existing claim missing from informer was treated as absent: %v, %v", seen, err)
	}
	// A genuinely missing existing claim is still reported absent.
	seen, err = driver.ApplyVolume(ctx, &workerv1.VolumeSpec{Id: "missing", SizeMb: 1024, Class: "standard", Existing: true}, 1)
	if err != nil || seen.Phase != workerv1.Phase_PHASE_ABSENT {
		t.Fatalf("missing existing claim got %v, %v", seen, err)
	}
}

func TestTransferLifecycleAndCancellationCleanup(t *testing.T) {
	client := fake.NewClientset()
	driver := WithClient(client, "default", "http://agent:8081", Agent{})
	cfg := worker.DefaultConfig()
	cfg.Sidecar.Image = "sidecar:test"
	driver.Configure(cfg)
	ctx := t.Context()
	claims := client.CoreV1().PersistentVolumeClaims("default")
	jobs := client.BatchV1().Jobs("default")

	if _, err := driver.ApplyVolume(ctx, &workerv1.VolumeSpec{Id: "v1", SizeMb: 1024, Class: "standard"}, 1); err != nil {
		t.Fatal(err)
	}
	claim, _ := claims.Get(ctx, "vol-v1", metav1.GetOptions{})
	claim.Status.Phase = corev1.ClaimBound
	if _, err := claims.UpdateStatus(ctx, claim, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}

	// Start a transfer: creates the job and marks TransferAnnotation.
	transferring := &workerv1.VolumeSpec{
		Id: "v1", SizeMb: 1024, Class: "standard",
		Transfer: &workerv1.Transfer{Id: "t1", Direction: workerv1.TransferDirection_TRANSFER_DIRECTION_OUT},
	}
	if seen, err := driver.ApplyVolume(ctx, transferring, 2); err != nil || seen.Phase != workerv1.Phase_PHASE_PENDING {
		t.Fatalf("start transfer: %v, %v", seen, err)
	}
	if _, err := jobs.Get(ctx, "transfer-v1", metav1.GetOptions{}); err != nil {
		t.Fatalf("transfer job not created: %v", err)
	}
	claim, _ = claims.Get(ctx, "vol-v1", metav1.GetOptions{})
	if claim.Annotations[TransferAnnotation] == "" {
		t.Fatal("TransferAnnotation not set on claim")
	}

	// Cancel the transfer (Transfer == nil): deletes the job and clears TransferAnnotation.
	idle := &workerv1.VolumeSpec{Id: "v1", SizeMb: 1024, Class: "standard"}
	if seen, err := driver.ApplyVolume(ctx, idle, 3); err != nil || seen.Phase != workerv1.Phase_PHASE_READY {
		t.Fatalf("cancel transfer: %v, %v", seen, err)
	}
	if _, err := jobs.Get(ctx, "transfer-v1", metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("cancelled transfer job remained: %v", err)
	}
	claim, _ = claims.Get(ctx, "vol-v1", metav1.GetOptions{})
	if claim.Annotations[TransferAnnotation] != "" {
		t.Fatalf("TransferAnnotation not cleared after cancel: %q", claim.Annotations[TransferAnnotation])
	}

	// Subsequent applies without a transfer make zero Job API calls.
	client.ClearActions()
	if seen, err := driver.ApplyVolume(ctx, idle, 4); err != nil || seen.Phase != workerv1.Phase_PHASE_READY {
		t.Fatalf("idle apply: %v, %v", seen, err)
	}
	for _, action := range client.Actions() {
		if action.GetResource().Resource == "jobs" {
			t.Errorf("unexpected Job API call after cancellation cleanup: %v", action)
		}
	}

	// Complete a transfer: job succeeds -> TransferredAnnotation set -> job deleted and TransferAnnotation cleared.
	t2 := &workerv1.VolumeSpec{
		Id: "v1", SizeMb: 1024, Class: "standard",
		Transfer: &workerv1.Transfer{Id: "t2", Direction: workerv1.TransferDirection_TRANSFER_DIRECTION_IN},
	}
	if _, err := driver.ApplyVolume(ctx, t2, 5); err != nil {
		t.Fatal(err)
	}
	job, err := jobs.Get(ctx, "transfer-v1", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	job.Status.Succeeded = 1
	if _, err := jobs.UpdateStatus(ctx, job, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if seen, err := driver.ApplyVolume(ctx, t2, 5); err != nil || seen.Phase != workerv1.Phase_PHASE_PENDING {
		t.Fatalf("record completion: %v, %v", seen, err)
	}
	if seen, err := driver.ApplyVolume(ctx, t2, 5); err != nil || seen.Phase != workerv1.Phase_PHASE_READY {
		t.Fatalf("finish transfer: %v, %v", seen, err)
	}
	if _, err := jobs.Get(ctx, "transfer-v1", metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("completed transfer job remained: %v", err)
	}
	claim, _ = claims.Get(ctx, "vol-v1", metav1.GetOptions{})
	if claim.Annotations[TransferAnnotation] != "" {
		t.Fatalf("TransferAnnotation not cleared after completion: %q", claim.Annotations[TransferAnnotation])
	}
}

func TestWatchedAndSingleRouteLookup(t *testing.T) {
	client := fake.NewClientset()
	driver := WithClient(client, "workspaces", "http://agent:8081", Agent{})
	if driver.Watched() {
		t.Fatal("Watched reported true before Watch started")
	}
	if _, _, err := driver.Route("abc"); err == nil {
		t.Fatal("Route succeeded before Watch started")
	}
	ctx := t.Context()
	spec := &workerv1.WorkspaceSpec{
		Id: "abc", Running: true, Image: "coder", Port: 80, CpuM: 1000, MemoryMb: 1024,
		Host: "abc.ws.example.org", AccessToken: "tok",
	}
	if _, err := driver.ApplyWorkspace(ctx, spec, 1); err != nil {
		t.Fatal(err)
	}
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "ws-abc-0", Namespace: "workspaces", Labels: Agent{}.Owned()},
		Status: corev1.PodStatus{
			Phase:      corev1.PodRunning,
			PodIP:      "10.0.0.5",
			Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}},
		},
	}
	pod.Labels[WorkspaceLabel] = "abc"
	if _, err := client.CoreV1().Pods("workspaces").Create(ctx, pod, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	go func() { _ = driver.Watch(ctx, func(...*workerv1.Object) {}) }()
	eventually(t, "single route lookup succeeds", func() bool {
		if !driver.Watched() {
			return false
		}
		r, found, err := driver.Route("abc")
		return err == nil && found && r.Address == "10.0.0.5" && r.Ready && r.AccessToken == "tok"
	})
	if _, found, err := driver.Route("missing"); err != nil || found {
		t.Fatalf("missing workspace got found=%v, err=%v", found, err)
	}
}

func TestSidecarGuardsAreScopedAndUnofferedWorkspacesStayIsolated(t *testing.T) {
	ctx := t.Context()
	client := fake.NewClientset()
	policies := client.NetworkingV1().NetworkPolicies("ws")
	agent := func(instance string) *Driver {
		a := Agent{Namespace: "system", Labels: map[string]string{"app.kubernetes.io/instance": instance}}
		d := WithClient(client, "ws", "http://agent:8081", a)
		d.Identify(instance)
		return d
	}
	one, two := agent("first"), agent("second")
	if one.agent.guardName() == two.agent.guardName() {
		t.Fatal("guard names collide")
	}
	for _, d := range []*Driver{one, two} {
		id := d.agent.Owned()[AgentLabel]
		spec := &workerv1.WorkspaceSpec{Id: id, Running: true, Image: "coder", Port: 80, CpuM: 500, MemoryMb: 512}
		if _, err := d.ApplyWorkspace(ctx, spec, 1); err != nil {
			t.Fatal(err)
		}
		p, err := policies.Get(ctx, d.agent.guardName(), metav1.GetOptions{})
		if err != nil || p.Spec.PodSelector.MatchLabels[AgentLabel] != id {
			t.Fatalf("guard for agent %s: %+v, %v", id, p, err)
		}
	}
	spec := &workerv1.WorkspaceSpec{Id: "first", Running: true, Image: "coder", Port: 80, CpuM: 500, MemoryMb: 512, Network: &workerv1.NetworkPolicy{}, Runtime: "removed"}
	seen, err := one.ApplyWorkspace(ctx, spec, 2)
	if err != nil || seen.Phase != workerv1.Phase_PHASE_FAILED {
		t.Fatalf("unoffered workspace: %v, %v", seen, err)
	}
	if _, err := policies.Get(ctx, WorkspaceName(spec.Id), metav1.GetOptions{}); err != nil {
		t.Fatalf("isolation missing: %v", err)
	}
	if _, err := policies.Get(ctx, one.agent.guardName(), metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("first guard still permits unrestricted ingress: %v", err)
	}
	if _, err := policies.Get(ctx, two.agent.guardName(), metav1.GetOptions{}); err != nil {
		t.Fatalf("other guard removed: %v", err)
	}

	legacy := &networkingv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{
		Name: SharedSidecarGuardPolicy, Namespace: "ws", Labels: two.agent.Owned(),
	}}
	if _, err := policies.Create(ctx, legacy, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	for _, d := range []*Driver{one, two} {
		go func() { _ = d.Watch(ctx, func(...*workerv1.Object) {}) }()
		eventually(t, "informers synced", d.Watched)
		if err := d.migrateSharedGuard(ctx); err != nil {
			t.Fatal(err)
		}
		_, err := policies.Get(ctx, SharedSidecarGuardPolicy, metav1.GetOptions{})
		if d == one && err != nil || d == two && !apierrors.IsNotFound(err) {
			t.Fatalf("legacy policy must be removed only by its owner: %v", err)
		}
	}
	if _, err := policies.Get(ctx, two.agent.guardName(), metav1.GetOptions{}); err != nil {
		t.Fatalf("replacement guard missing: %v", err)
	}
}

func TestGuardMigrationVerifiesReplacementDespiteInformerLag(t *testing.T) {
	ctx := t.Context()
	agent := Agent{Namespace: "platform", Labels: map[string]string{"app.kubernetes.io/instance": "one"}}
	legacy := &networkingv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{
		Name: SharedSidecarGuardPolicy, Namespace: "ws", Labels: agent.Owned(),
	}}
	client := fake.NewClientset(legacy)
	policies := client.NetworkingV1().NetworkPolicies("ws")
	replacement, err := policies.Apply(ctx, BuildSharedSidecarGuardPolicy("ws", agent), applyOptions)
	if err != nil {
		t.Fatal(err)
	}
	idx := cache.NewIndexer(cache.MetaNamespaceKeyFunc, cache.Indexers{cache.NamespaceIndex: cache.MetaNamespaceIndexFunc})
	for _, p := range []*networkingv1.NetworkPolicy{legacy, replacement} {
		if err := idx.Add(p); err != nil {
			t.Fatal(err)
		}
	}
	if err := policies.Delete(ctx, replacement.Name, metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	driver := WithClient(client, "ws", "", agent)
	driver.Identify("one")
	driver.views.Store(&views{policies: networkinglisters.NewNetworkPolicyLister(idx)})
	if err := driver.migrateSharedGuard(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := policies.Get(ctx, replacement.Name, metav1.GetOptions{}); err != nil {
		t.Fatal("migration relied on stale guard coverage")
	}
	if _, err := policies.Get(ctx, legacy.Name, metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("legacy guard not retired: %v", err)
	}
}

func TestNetworkPolicyAgentPortHashCachingAndSharedGuard(t *testing.T) {
	ctx := t.Context()
	client := fake.NewClientset()
	ag := Agent{Namespace: "idekube", Labels: map[string]string{"app.kubernetes.io/component": "agent"}}
	driver := WithClient(client, "workspaces", "http://agent:8081", ag)
	go func() { _ = driver.Watch(ctx, func(...*workerv1.Object) {}) }()
	eventually(t, "informers synced", driver.Watched)

	// Unrestricted workspace creates ONLY the shared sidecar guard policy once.
	open1 := &workerv1.WorkspaceSpec{Id: "open1", Running: true, Image: "coder", Port: 80, CpuM: 500, MemoryMb: 512}
	if _, err := driver.ApplyWorkspace(ctx, open1, 1); err != nil {
		t.Fatal(err)
	}
	eventually(t, "shared guard in informer", func() bool {
		v := driver.views.Load()
		if v == nil {
			return false
		}
		_, err := v.policies.NetworkPolicies("workspaces").Get(SharedSidecarGuardPolicy)
		return err == nil
	})
	client.ClearActions()
	open2 := &workerv1.WorkspaceSpec{Id: "open2", Running: true, Image: "coder", Port: 80, CpuM: 500, MemoryMb: 512}
	if _, err := driver.ApplyWorkspace(ctx, open2, 1); err != nil {
		t.Fatal(err)
	}
	for _, a := range client.Actions() {
		if a.GetResource().Resource == "networkpolicies" && a.GetVerb() == "patch" {
			t.Fatalf("redundant NetworkPolicy Apply issued despite matching shared guard hash: %v", a)
		}
	}

	// Restricted workspace applies per-workspace policy with agent egress locked
	// to TCP 8081 only, but MUST KEEP idekube-sidecar-guard while open1 & open2
	// still lack per-workspace policies so their sidecar ports stay guarded.
	restricted := &workerv1.WorkspaceSpec{
		Id: "net1", Running: true, Image: "coder", Port: 80, CpuM: 500, MemoryMb: 512,
		Network: &workerv1.NetworkPolicy{},
	}
	if _, err := driver.ApplyWorkspace(ctx, restricted, 1); err != nil {
		t.Fatal(err)
	}
	pol, err := client.NetworkingV1().NetworkPolicies("workspaces").Get(ctx, "ws-net1", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("restricted policy missing: %v", err)
	}
	if pol.Annotations[NetworkSpecAnnotation] == "" {
		t.Fatal("restricted policy missing idekube.io/network-spec hash annotation")
	}
	if len(pol.Spec.Egress) == 0 || len(pol.Spec.Egress[0].Ports) != 1 || pol.Spec.Egress[0].Ports[0].Port.IntVal != worker.AgentPort {
		t.Fatalf("agent egress ports = %+v, want only TCP %d", pol.Spec.Egress[0].Ports, worker.AgentPort)
	}
	if _, err := client.NetworkingV1().NetworkPolicies("workspaces").Get(ctx, SharedSidecarGuardPolicy, metav1.GetOptions{}); err != nil {
		t.Fatalf("shared sidecar guard deleted prematurely while open1/open2 lacked policies: %v", err)
	}

	// Reconciling open1 with isolation still leaves open2 uncovered -> keep guard.
	open1.Network = &workerv1.NetworkPolicy{}
	if _, err := driver.ApplyWorkspace(ctx, open1, 2); err != nil {
		t.Fatal(err)
	}
	if _, err := client.NetworkingV1().NetworkPolicies("workspaces").Get(ctx, SharedSidecarGuardPolicy, metav1.GetOptions{}); err != nil {
		t.Fatalf("shared sidecar guard deleted prematurely while open2 lacked policy: %v", err)
	}

	// Once open2 also receives its per-workspace policy, every running workspace
	// is covered and the shared guard is removed so its non-sidecar allow-all
	// rule cannot weaken per-workspace ingress isolation.
	open2.Network = &workerv1.NetworkPolicy{}
	if _, err := driver.ApplyWorkspace(ctx, open2, 2); err != nil {
		t.Fatal(err)
	}
	if _, err := client.NetworkingV1().NetworkPolicies("workspaces").Get(ctx, SharedSidecarGuardPolicy, metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("shared sidecar guard remained after all running workspaces had isolation policies: %v", err)
	}
	eventually(t, "ws-net1 policy in informer and shared guard gone", func() bool {
		v := driver.views.Load()
		if v == nil {
			return false
		}
		_, err1 := v.policies.NetworkPolicies("workspaces").Get("ws-net1")
		_, err2 := v.policies.NetworkPolicies("workspaces").Get(SharedSidecarGuardPolicy)
		return err1 == nil && apierrors.IsNotFound(err2)
	})
	client.ClearActions()
	if _, err := driver.ApplyWorkspace(ctx, restricted, 2); err != nil {
		t.Fatal(err)
	}
	for _, a := range client.Actions() {
		if a.GetResource().Resource == "networkpolicies" && a.GetVerb() == "patch" {
			t.Fatalf("redundant per-workspace NetworkPolicy Apply issued despite matching hash: %v", a)
		}
	}
}

func TestInformersStripManagedFieldsTrackOrphanSecretsAndAvoidLiveLists(t *testing.T) {
	ctx := t.Context()
	client := fake.NewClientset()
	driver := WithClient(client, "workspaces", "http://agent:8081", Agent{})
	driver.Identify("w-1")

	// Pre-create objects with ManagedFields and an orphan TLS secret + stranger StatefulSet.
	strangerSet := &appsv1.StatefulSet{
		ObjectMeta: metav1.ObjectMeta{
			Name: "ws-stranger", Namespace: "workspaces",
			Labels: map[string]string{
				"app.kubernetes.io/managed-by": "idekube",
				WorkspaceLabel:                 "stranger",
				WorkerLabel:                    "other-worker",
			},
			ManagedFields: []metav1.ManagedFieldsEntry{{Manager: "kubectl"}},
		},
	}
	if _, err := client.AppsV1().StatefulSets("workspaces").Create(ctx, strangerSet, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	orphanSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name: SidecarTLSSecretName("orphan-ws"), Namespace: "workspaces",
			Labels: map[string]string{
				"app.kubernetes.io/managed-by": "idekube",
				WorkspaceLabel:                 "orphan-ws",
				WorkerLabel:                    "w-1",
			},
			ManagedFields: []metav1.ManagedFieldsEntry{{Manager: "idekube-agent"}},
		},
	}
	if _, err := client.CoreV1().Secrets("workspaces").Create(ctx, orphanSecret, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	go func() { _ = driver.Watch(ctx, func(...*workerv1.Object) {}) }()
	eventually(t, "informers synced with stranger and orphan secret", func() bool {
		v := driver.views.Load()
		if v == nil {
			return false
		}
		_, err1 := v.sets.StatefulSets("workspaces").Get("ws-stranger")
		_, err2 := v.secrets.Secrets("workspaces").Get(SidecarTLSSecretName("orphan-ws"))
		return err1 == nil && err2 == nil
	})

	// Verify ManagedFields were stripped by informer transform.
	v := driver.views.Load()
	cachedSet, _ := v.sets.StatefulSets("workspaces").Get("ws-stranger")
	cachedSec, _ := v.secrets.Secrets("workspaces").Get(SidecarTLSSecretName("orphan-ws"))
	if len(cachedSet.ManagedFields) != 0 || len(cachedSec.ManagedFields) != 0 {
		t.Fatalf("ManagedFields not stripped: set=%d secret=%d", len(cachedSet.ManagedFields), len(cachedSec.ManagedFields))
	}

	// Strangers() must read from synced informers with ZERO live API calls.
	client.ClearActions()
	strangers, err := driver.Strangers(ctx)
	if err != nil || strangers["other-worker"] != 1 {
		t.Fatalf("Strangers = %v, %v; want map[other-worker:1]", strangers, err)
	}
	if len(client.Actions()) != 0 {
		t.Fatalf("Strangers issued live API calls: %v", client.Actions())
	}

	// Statuses() must report the orphan ws-orphan-ws-tls Secret so GC cleans it up.
	statuses, err := driver.Statuses()
	if err != nil {
		t.Fatal(err)
	}
	foundOrphan := false
	for _, st := range statuses {
		if st.Object.Kind == worker.Workspace && st.Object.Id == "orphan-ws" {
			foundOrphan = true
		}
	}
	if !foundOrphan {
		t.Fatalf("orphan TLS secret workspace not reported in Statuses: %+v", statuses)
	}
	if _, err := driver.DeleteWorkspace(ctx, "orphan-ws"); err != nil {
		t.Fatal(err)
	}
	if _, err := client.CoreV1().Secrets("workspaces").Get(ctx, SidecarTLSSecretName("orphan-ws"), metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("orphan TLS secret was not deleted: %v", err)
	}

	// Brand-new workspace start with synced informers must skip legacy
	// Deployments.Delete and live Pods.List.
	client.ClearActions()
	fresh := &workerv1.WorkspaceSpec{Id: "fresh", Running: true, Image: "coder", Port: 80, CpuM: 500, MemoryMb: 512}
	if _, err := driver.ApplyWorkspace(ctx, fresh, 1); err != nil {
		t.Fatal(err)
	}
	for _, a := range client.Actions() {
		if a.GetResource().Resource == "deployments" && a.GetVerb() == "delete" {
			t.Fatalf("brand-new start issued unnecessary Deployments.Delete: %v", a)
		}
		if a.GetResource().Resource == "pods" && a.GetVerb() == "list" {
			t.Fatalf("brand-new start issued unnecessary live Pods.List: %v", a)
		}
	}
}

func TestVolumeJobsHaveDeadlineAndDeleteVolumeCleansThemUp(t *testing.T) {
	ctx := t.Context()
	client := fake.NewClientset()
	driver := WithClient(client, "workspaces", "http://agent:8081", Agent{})
	cfg := worker.DefaultConfig()
	cfg.Sidecar.Image = "sidecar:test"
	driver.Configure(cfg)

	// Clone job sets ActiveDeadlineSeconds.
	srcClaim := &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{Name: "vol-src", Namespace: "workspaces"},
		Status:     corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimBound},
	}
	if _, err := client.CoreV1().PersistentVolumeClaims("workspaces").Create(ctx, srcClaim, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	cloneSpec := &workerv1.VolumeSpec{Id: "vclone", SizeMb: 1024, Class: "standard", CloneOf: "src"}
	if _, err := driver.ApplyVolume(ctx, cloneSpec, 1); err != nil {
		t.Fatal(err)
	}
	dstClaim, _ := client.CoreV1().PersistentVolumeClaims("workspaces").Get(ctx, "vol-vclone", metav1.GetOptions{})
	dstClaim.Status.Phase = corev1.ClaimBound
	if _, err := client.CoreV1().PersistentVolumeClaims("workspaces").UpdateStatus(ctx, dstClaim, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := driver.ApplyVolume(ctx, cloneSpec, 1); err != nil {
		t.Fatal(err)
	}
	cJob, err := client.BatchV1().Jobs("workspaces").Get(ctx, "clone-vclone", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("clone job missing: %v", err)
	}
	if cJob.Spec.ActiveDeadlineSeconds == nil || *cJob.Spec.ActiveDeadlineSeconds != jobActiveDeadline {
		t.Fatalf("clone job ActiveDeadlineSeconds = %v, want %d", cJob.Spec.ActiveDeadlineSeconds, jobActiveDeadline)
	}
	if cJob.Spec.TTLSecondsAfterFinished != nil {
		t.Fatalf("clone job must not set TTLSecondsAfterFinished (got %d)", *cJob.Spec.TTLSecondsAfterFinished)
	}

	// Transfer-in job sets ActiveDeadlineSeconds and IDEKUBE_VOLUME_MAX_BYTES.
	tClaim := &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{Name: "vol-vtx", Namespace: "workspaces"},
		Status:     corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimBound},
	}
	if _, err := client.CoreV1().PersistentVolumeClaims("workspaces").Create(ctx, tClaim, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	txSpec := &workerv1.VolumeSpec{
		Id: "vtx", SizeMb: 512, Class: "standard",
		Transfer: &workerv1.Transfer{Id: "t1", Direction: workerv1.TransferDirection_TRANSFER_DIRECTION_IN},
	}
	if _, err := driver.ApplyVolume(ctx, txSpec, 1); err != nil {
		t.Fatal(err)
	}
	tJob, err := client.BatchV1().Jobs("workspaces").Get(ctx, "transfer-vtx", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("transfer job missing: %v", err)
	}
	if tJob.Spec.ActiveDeadlineSeconds == nil || *tJob.Spec.ActiveDeadlineSeconds != jobActiveDeadline {
		t.Fatalf("transfer job ActiveDeadlineSeconds = %v, want %d", tJob.Spec.ActiveDeadlineSeconds, jobActiveDeadline)
	}
	if tJob.Spec.TTLSecondsAfterFinished != nil {
		t.Fatalf("transfer job must not set TTLSecondsAfterFinished (got %d)", *tJob.Spec.TTLSecondsAfterFinished)
	}
	var gotMaxBytes string
	for _, e := range tJob.Spec.Template.Spec.Containers[0].Env {
		if e.Name == "IDEKUBE_VOLUME_MAX_BYTES" {
			gotMaxBytes = e.Value
		}
	}
	if gotMaxBytes != fmt.Sprintf("%d", int64(512)<<20) {
		t.Fatalf("IDEKUBE_VOLUME_MAX_BYTES = %q, want %d", gotMaxBytes, int64(512)<<20)
	}

	// DeleteVolume explicitly deletes both clone-<id> and transfer-<id> Jobs.
	extra := &batchv1.Job{ObjectMeta: metav1.ObjectMeta{Name: "clone-vtx", Namespace: "workspaces"}}
	if _, err := client.BatchV1().Jobs("workspaces").Create(ctx, extra, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := driver.DeleteVolume(ctx, "vtx"); err != nil {
		t.Fatal(err)
	}
	for _, jobName := range []string{"transfer-vtx", "clone-vtx"} {
		if _, err := client.BatchV1().Jobs("workspaces").Get(ctx, jobName, metav1.GetOptions{}); !apierrors.IsNotFound(err) {
			t.Fatalf("DeleteVolume left job %s behind: %v", jobName, err)
		}
	}
}

func TestMemoryRecallAndRememberUseOptimisticCAS(t *testing.T) {
	ctx := t.Context()
	client := fake.NewClientset(&corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: "agent-memory", Namespace: "idekube", ResourceVersion: "42"},
		Data:       map[string]string{memoryKey: `{"installation":"i1","worker":"w1","epoch":5}`},
	})
	driver := WithClient(client, "workspaces", "http://agent:8081", Agent{Namespace: "idekube", Memory: "agent-memory"})

	got, err := driver.Recall(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got.Epoch != 5 || got.Version != "42" {
		t.Fatalf("Recall = %+v, want Epoch=5 Version=42", got)
	}

	var patchBody []byte
	client.PrependReactor("patch", "configmaps", func(action k8stesting.Action) (bool, runtime.Object, error) {
		pa := action.(k8stesting.PatchAction)
		patchBody = pa.GetPatch()
		return false, nil, nil
	})
	got.Epoch = 6
	if err := driver.Remember(ctx, got); err != nil {
		t.Fatal(err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(patchBody, &parsed); err != nil {
		t.Fatal(err)
	}
	meta, _ := parsed["metadata"].(map[string]any)
	if meta["resourceVersion"] != "42" {
		t.Fatalf("Remember patch missing resourceVersion CAS: %s", patchBody)
	}

	// HTTP 409 Conflict maps to worker.ErrMemoryConflict.
	client.PrependReactor("patch", "configmaps", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewConflict(schema.GroupResource{Resource: "configmaps"}, "agent-memory", errors.New("stale"))
	})
	if err := driver.Remember(ctx, got); !errors.Is(err, worker.ErrMemoryConflict) {
		t.Fatalf("409 Conflict mapped to %v, want worker.ErrMemoryConflict", err)
	}
}

func TestTeardownInformerLagNeverDeletesNetworkPolicyWhilePodOrSetExists(t *testing.T) {
	newIndexer := func() cache.Indexer {
		return cache.NewIndexer(cache.MetaNamespaceKeyFunc, cache.Indexers{cache.NamespaceIndex: cache.MetaNamespaceIndexFunc})
	}
	newViews := func(policies ...*networkingv1.NetworkPolicy) (*views, cache.Indexer) {
		setsIdx := newIndexer()
		deploysIdx := newIndexer()
		podsIdx := newIndexer()
		policiesIdx := newIndexer()
		claimsIdx := newIndexer()
		secretsIdx := newIndexer()
		for _, p := range policies {
			if err := policiesIdx.Add(p); err != nil {
				t.Fatal(err)
			}
		}
		return &views{
			sets:        appslisters.NewStatefulSetLister(setsIdx),
			deployments: appslisters.NewDeploymentLister(deploysIdx),
			pods:        corelisters.NewPodLister(podsIdx),
			policies:    networkinglisters.NewNetworkPolicyLister(policiesIdx),
			claims:      corelisters.NewPersistentVolumeClaimLister(claimsIdx),
			secrets:     corelisters.NewSecretLister(secretsIdx),
		}, policiesIdx
	}

	t.Run("cached policy with uncached running StatefulSet and Pod keeps policy", func(t *testing.T) {
		ctx := t.Context()
		one := int32(1)
		pol := &networkingv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Name: "ws-race", Namespace: "workspaces", Labels: map[string]string{WorkspaceLabel: "race"}}}
		sts := &appsv1.StatefulSet{
			ObjectMeta: metav1.ObjectMeta{Name: "ws-race", Namespace: "workspaces", Labels: map[string]string{WorkspaceLabel: "race"}},
			Spec:       appsv1.StatefulSetSpec{Replicas: &one},
		}
		pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "ws-race-0", Namespace: "workspaces", Labels: map[string]string{WorkspaceLabel: "race"}}}

		client := fake.NewClientset(pol, sts, pod)
		driver := WithClient(client, "workspaces", "http://agent:8081", Agent{})
		v, _ := newViews(pol)
		driver.views.Store(v)

		// First pass: live StatefulSets.Get catches uncached replicas=1, scales to 0, keeps NetworkPolicy.
		seen, err := driver.ApplyWorkspace(ctx, &workerv1.WorkspaceSpec{Id: "race", Running: false}, 2)
		if err != nil || seen.Phase != workerv1.Phase_PHASE_PENDING {
			t.Fatalf("first stop got %v, %v; want PHASE_PENDING", seen, err)
		}
		gotSTS, err := client.AppsV1().StatefulSets("workspaces").Get(ctx, "ws-race", metav1.GetOptions{})
		if err != nil || gotSTS.Spec.Replicas == nil || *gotSTS.Spec.Replicas != 0 {
			t.Fatalf("StatefulSet not scaled to 0: %+v, %v", gotSTS, err)
		}
		if _, err := client.NetworkingV1().NetworkPolicies("workspaces").Get(ctx, "ws-race", metav1.GetOptions{}); err != nil {
			t.Fatalf("NetworkPolicy deleted while StatefulSet scaled down: %v", err)
		}

		// Second pass: replicas=0, Pod still uncached in v.pods -> live Pods.List sees Pod and keeps NetworkPolicy.
		seen, err = driver.ApplyWorkspace(ctx, &workerv1.WorkspaceSpec{Id: "race", Running: false}, 2)
		if err != nil || seen.Phase != workerv1.Phase_PHASE_PENDING {
			t.Fatalf("second stop while pod lives got %v, %v; want PHASE_PENDING", seen, err)
		}
		if _, err := client.NetworkingV1().NetworkPolicies("workspaces").Get(ctx, "ws-race", metav1.GetOptions{}); err != nil {
			t.Fatalf("NetworkPolicy deleted while Pod still exists: %v", err)
		}
	})

	t.Run("cached policy with absent StatefulSet and uncached non-zero Pod keeps policy", func(t *testing.T) {
		ctx := t.Context()
		pol := &networkingv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Name: "ws-podonly", Namespace: "workspaces", Labels: map[string]string{WorkspaceLabel: "podonly"}}}
		pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "ws-podonly-1", Namespace: "workspaces", Labels: map[string]string{WorkspaceLabel: "podonly"}}}

		client := fake.NewClientset(pol, pod)
		driver := WithClient(client, "workspaces", "http://agent:8081", Agent{})
		v, _ := newViews(pol)
		driver.views.Store(v)

		// policyExists=true forces live Pods.List, finding ws-podonly-1 even when StatefulSet is already gone.
		seen, err := driver.DeleteWorkspace(ctx, "podonly")
		if err != nil || seen.Phase != workerv1.Phase_PHASE_PENDING {
			t.Fatalf("delete with uncached pod got %v, %v; want PHASE_PENDING", seen, err)
		}
		if _, err := client.NetworkingV1().NetworkPolicies("workspaces").Get(ctx, "ws-podonly", metav1.GetOptions{}); err != nil {
			t.Fatalf("NetworkPolicy deleted while Pod ws-podonly-1 existed: %v", err)
		}

		// Once pod is gone, teardown removes the NetworkPolicy and reports ABSENT.
		if err := client.CoreV1().Pods("workspaces").Delete(ctx, "ws-podonly-1", metav1.DeleteOptions{}); err != nil {
			t.Fatal(err)
		}
		seen, err = driver.DeleteWorkspace(ctx, "podonly")
		if err != nil || seen.Phase != workerv1.Phase_PHASE_ABSENT {
			t.Fatalf("delete after pod gone got %v, %v; want PHASE_ABSENT", seen, err)
		}
		if _, err := client.NetworkingV1().NetworkPolicies("workspaces").Get(ctx, "ws-podonly", metav1.GetOptions{}); !apierrors.IsNotFound(err) {
			t.Fatalf("NetworkPolicy remained after pod gone: %v", err)
		}
	})

	t.Run("run confirms missing StatefulSet live before skipping scale-to-zero", func(t *testing.T) {
		ctx := t.Context()
		one := int32(1)
		oldSpec := &workerv1.WorkspaceSpec{Id: "lag", Running: true, Image: "coder:v1", Port: 80, CpuM: 500, MemoryMb: 512}
		newSpec := &workerv1.WorkspaceSpec{Id: "lag", Running: true, Image: "coder:v2", Port: 80, CpuM: 500, MemoryMb: 512}
		existing := &appsv1.StatefulSet{
			ObjectMeta: metav1.ObjectMeta{
				Name: "ws-lag", Namespace: "workspaces",
				Labels:      map[string]string{WorkspaceLabel: "lag", WorkerLabel: "w-1"},
				Annotations: map[string]string{SpecAnnotation: SpecDigest(oldSpec), GenerationAnnotation: "1"},
			},
			Spec: appsv1.StatefulSetSpec{Replicas: &one},
		}

		client := fake.NewClientset(existing)
		driver := WithClient(client, "workspaces", "http://agent:8081", Agent{})
		driver.Identify("w-1")
		// Synced views are empty (informer lag right after a timed-out Apply).
		v, _ := newViews()
		driver.views.Store(v)

		seen, err := driver.ApplyWorkspace(ctx, newSpec, 2)
		if err != nil || seen.Phase != workerv1.Phase_PHASE_PENDING {
			t.Fatalf("ApplyWorkspace with uncached prior STS got %v, %v; want PHASE_PENDING (scale-to-zero first)", seen, err)
		}
		got, err := client.AppsV1().StatefulSets("workspaces").Get(ctx, "ws-lag", metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if got.Spec.Replicas == nil || *got.Spec.Replicas != 0 {
			t.Fatalf("expected uncached StatefulSet to be scaled to 0 before replacing, got replicas=%v", got.Spec.Replicas)
		}
		if got.Annotations[SpecAnnotation] != SpecDigest(oldSpec) {
			t.Fatal("new spec was applied in place without scaling existing StatefulSet to zero")
		}

		// Also verify live Get rejects overwriting another worker's StatefulSet.
		foreign := existing.DeepCopy()
		foreign.Name = "ws-other"
		foreign.Labels = map[string]string{WorkspaceLabel: "other", WorkerLabel: "w-2"}
		if _, err := client.AppsV1().StatefulSets("workspaces").Create(ctx, foreign, metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
		otherSpec := &workerv1.WorkspaceSpec{Id: "other", Running: true, Image: "coder:v2", Port: 80, CpuM: 500, MemoryMb: 512}
		if _, err := driver.ApplyWorkspace(ctx, otherSpec, 1); !errors.Is(err, worker.ErrForeignObject) {
			t.Fatalf("ApplyWorkspace on foreign StatefulSet err = %v, want ErrForeignObject", err)
		}
	})

	t.Run("uncached pod-0 without STS or policy is caught by O(1) live Get without Pods.List", func(t *testing.T) {
		ctx := t.Context()
		pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "ws-orphan-0", Namespace: "workspaces", Labels: map[string]string{WorkspaceLabel: "orphan"}}}

		client := fake.NewClientset(pod)
		driver := WithClient(client, "workspaces", "http://agent:8081", Agent{})
		v, _ := newViews()
		driver.views.Store(v)

		client.ClearActions()
		seen, err := driver.DeleteWorkspace(ctx, "orphan")
		if err != nil || seen.Phase != workerv1.Phase_PHASE_PENDING {
			t.Fatalf("delete with uncached ws-orphan-0 got %v, %v; want PHASE_PENDING", seen, err)
		}
		for _, a := range client.Actions() {
			if a.GetResource().Resource == "pods" && a.GetVerb() == "list" {
				t.Fatalf("unexpected live Pods.List when STS/deploy/policy absent: %v", a)
			}
		}
	})

	t.Run("policy arriving after pod check snapshot is not deleted without live list", func(t *testing.T) {
		ctx := t.Context()
		pol := &networkingv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Name: "ws-toctou", Namespace: "workspaces", Labels: map[string]string{WorkspaceLabel: "toctou"}}}

		client := fake.NewClientset(pol)
		driver := WithClient(client, "workspaces", "http://agent:8081", Agent{})
		v, policiesIdx := newViews()
		driver.views.Store(v)

		// Simulate ws-toctou NetworkPolicy arriving in the informer right after policyExists was snapshotted false.
		client.PrependReactor("get", "pods", func(k8stesting.Action) (bool, runtime.Object, error) {
			_ = policiesIdx.Add(pol)
			return false, nil, nil
		})
		if _, err := driver.ApplyWorkspace(ctx, &workerv1.WorkspaceSpec{Id: "toctou", Running: false}, 1); err != nil {
			t.Fatal(err)
		}
		if _, err := client.NetworkingV1().NetworkPolicies("workspaces").Get(ctx, "ws-toctou", metav1.GetOptions{}); err != nil {
			t.Fatalf("concurrently created NetworkPolicy was deleted via TOCTOU: %v", err)
		}
	})

	t.Run("already-stopped workspace with synced informers avoids Pods.List and redundant deletes", func(t *testing.T) {
		ctx := t.Context()
		client := fake.NewClientset()
		driver := WithClient(client, "workspaces", "http://agent:8081", Agent{})
		go func() { _ = driver.Watch(ctx, func(...*workerv1.Object) {}) }()
		eventually(t, "informers synced", driver.Watched)

		client.ClearActions()
		seen, err := driver.ApplyWorkspace(ctx, &workerv1.WorkspaceSpec{Id: "stopped", Running: false}, 1)
		if err != nil || seen.Phase != workerv1.Phase_PHASE_STOPPED {
			t.Fatalf("already-stopped workspace got %v, %v; want PHASE_STOPPED", seen, err)
		}
		for _, a := range client.Actions() {
			if a.GetResource().Resource == "pods" && a.GetVerb() == "list" {
				t.Fatalf("already-stopped workspace issued live Pods.List: %v", a)
			}
			if a.GetVerb() == "delete" {
				t.Fatalf("already-stopped workspace issued redundant Delete: %v", a)
			}
		}
	})
}

func TestExternalVolumeVerifyReadOnlyAndSafetyGuards(t *testing.T) {
	ctx := t.Context()
	client := fake.NewClientset()
	driver := WithClient(client, "workspaces", "http://agent:8081", Agent{})
	if !slices.Contains(driver.Features(), worker.ExternalVolumes) {
		t.Fatalf("driver.Features() = %v, missing %s", driver.Features(), worker.ExternalVolumes)
	}

	claims := client.CoreV1().PersistentVolumeClaims("workspaces")
	original := &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{
			Name:        "pvc-assets",
			Namespace:   "workspaces",
			Labels:      map[string]string{"ops.example.org/dataset": "shared"},
			Annotations: map[string]string{"ops.example.org/owner": "platform-team"},
		},
		Spec: corev1.PersistentVolumeClaimSpec{
			AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteMany},
			Resources: corev1.VolumeResourceRequirements{
				Requests: corev1.ResourceList{corev1.ResourceStorage: *resource.NewQuantity(20<<40, resource.BinarySI)},
			},
		},
		Status: corev1.PersistentVolumeClaimStatus{
			Phase:    corev1.ClaimBound,
			Capacity: corev1.ResourceList{corev1.ResourceStorage: *resource.NewQuantity(20<<40, resource.BinarySI)},
		},
	}
	if _, err := claims.Create(ctx, original, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	before, err := claims.Get(ctx, "pvc-assets", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}

	// Verify read-only GET on valid external RWX PVC: zero mutations, exact capacity reported.
	client.ClearActions()
	seen, err := driver.ApplyVolume(ctx, &workerv1.VolumeSpec{
		Id: "ext0000001", Class: "standard", Shared: true, ExternalClaim: "pvc-assets",
	}, 1)
	if err != nil {
		t.Fatal(err)
	}
	if seen.Phase != workerv1.Phase_PHASE_READY || seen.CapacityMb != 20*1024*1024 {
		t.Fatalf("ApplyVolume(external) = %+v, want READY with 20TiB capacity", seen)
	}
	for _, a := range client.Actions() {
		if a.GetVerb() != "get" || a.GetResource().Resource != "persistentvolumeclaims" {
			t.Fatalf("ApplyVolume(external) performed non-read-only action: %s %s", a.GetVerb(), a.GetResource().Resource)
		}
	}
	after, err := claims.Get(ctx, "pvc-assets", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !equality.Semantic.DeepEqual(before, after) {
		t.Fatalf("external PVC mutated!\nbefore: %+v\nafter:  %+v", before, after)
	}

	// Bound PVC with empty status.capacity falls back to requested storage.
	reqOnly := &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{Name: "pvc-req-only", Namespace: "workspaces"},
		Spec: corev1.PersistentVolumeClaimSpec{
			AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce},
			Resources: corev1.VolumeResourceRequirements{
				Requests: corev1.ResourceList{corev1.ResourceStorage: *resource.NewQuantity(10<<30, resource.BinarySI)},
			},
		},
		Status: corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimBound},
	}
	if _, err := claims.Create(ctx, reqOnly, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	seen, err = driver.ApplyVolume(ctx, &workerv1.VolumeSpec{
		Id: "ext0000002", Class: "standard", Shared: false, ExternalClaim: "pvc-req-only",
	}, 1)
	if err != nil || seen.Phase != workerv1.Phase_PHASE_READY || seen.CapacityMb != 10240 {
		t.Fatalf("req-only external PVC got %+v, %v; want READY 10240 MiB", seen, err)
	}
	// Requesting Shared=true on an RWO PVC fails.
	seen, err = driver.ApplyVolume(ctx, &workerv1.VolumeSpec{
		Id: "ext0000002", Class: "standard", Shared: true, ExternalClaim: "pvc-req-only",
	}, 1)
	if err != nil || seen.Phase != workerv1.Phase_PHASE_FAILED || !strings.Contains(seen.Message, "ReadWriteMany") {
		t.Fatalf("RWO PVC with Shared=true got %+v, %v; want PHASE_FAILED mentioning ReadWriteMany", seen, err)
	}

	// Reject PVCs managed by IDEKube (either managed-by=idekube or idekube.io/volume label).
	for _, badPVC := range []*corev1.PersistentVolumeClaim{
		{ObjectMeta: metav1.ObjectMeta{Name: "managed-pvc", Namespace: "workspaces", Labels: map[string]string{"app.kubernetes.io/managed-by": "idekube"}}},
		{ObjectMeta: metav1.ObjectMeta{Name: "labeled-pvc", Namespace: "workspaces", Labels: map[string]string{VolumeLabel: "abc123"}}},
	} {
		if _, err := claims.Create(ctx, badPVC, metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
		seen, err := driver.ApplyVolume(ctx, &workerv1.VolumeSpec{
			Id: "ext0000003", Class: "standard", ExternalClaim: badPVC.Name,
		}, 1)
		if err != nil || seen.Phase != workerv1.Phase_PHASE_FAILED {
			t.Fatalf("managed PVC %q got %+v, %v; want PHASE_FAILED", badPVC.Name, seen, err)
		}
	}

	// Reject reserved "vol-" prefix and invalid names without touching the API server.
	client.ClearActions()
	for _, bad := range []string{"vol-abc1234567", "InvalidName", "a..b"} {
		seen, err := driver.ApplyVolume(ctx, &workerv1.VolumeSpec{
			Id: "ext0000004", Class: "standard", ExternalClaim: bad,
		}, 1)
		if err != nil || seen.Phase != workerv1.Phase_PHASE_FAILED {
			t.Fatalf("invalid claim %q got %+v, %v; want PHASE_FAILED", bad, seen, err)
		}
	}
	if len(client.Actions()) != 0 {
		t.Fatalf("invalid external_claim touched cluster: %v", client.Actions())
	}

	// Missing PVC: FAILED on initial adoption (Existing=false), ABSENT once previously bound (Existing=true).
	seen, err = driver.ApplyVolume(ctx, &workerv1.VolumeSpec{
		Id: "ext0000005", Class: "standard", ExternalClaim: "pvc-missing", Existing: false,
	}, 1)
	if err != nil || seen.Phase != workerv1.Phase_PHASE_FAILED {
		t.Fatalf("missing initial external PVC got %+v, %v; want PHASE_FAILED", seen, err)
	}
	seen, err = driver.ApplyVolume(ctx, &workerv1.VolumeSpec{
		Id: "ext0000005", Class: "standard", ExternalClaim: "pvc-missing", Existing: true,
	}, 2)
	if err != nil || seen.Phase != workerv1.Phase_PHASE_ABSENT {
		t.Fatalf("missing existing external PVC got %+v, %v; want PHASE_ABSENT", seen, err)
	}

	// DeleteVolume safety guard: refuses to delete an unmanaged PVC even if its name collides with vol-<id>.
	unmanaged := &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{Name: "vol-unmanaged", Namespace: "workspaces"},
	}
	if _, err := claims.Create(ctx, unmanaged, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	seen, err = driver.DeleteVolume(ctx, "unmanaged")
	if err != nil || seen.Phase != workerv1.Phase_PHASE_ABSENT {
		t.Fatalf("DeleteVolume on unmanaged PVC got %+v, %v; want PHASE_ABSENT no-op", seen, err)
	}
	if _, err := claims.Get(ctx, "vol-unmanaged", metav1.GetOptions{}); err != nil {
		t.Fatalf("DeleteVolume deleted an unmanaged PVC: %v", err)
	}
}

func TestCloneFromExternalVolumeUsesCloneOfClaim(t *testing.T) {
	ctx := t.Context()
	client := fake.NewClientset()
	driver := WithClient(client, "default", "", Agent{})
	cfg := worker.DefaultConfig()
	cfg.Sidecar.Image = "sidecar:test"
	driver.Configure(cfg)

	claims := client.CoreV1().PersistentVolumeClaims("default")
	ext := &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{Name: "pvc-course-template", Namespace: "default"},
		Spec:       corev1.PersistentVolumeClaimSpec{AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteMany}},
		Status:     corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimBound},
	}
	if _, err := claims.Create(ctx, ext, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}

	// Invalid clone_of_claim fails without creating a clone job.
	badClone := &workerv1.VolumeSpec{Id: "vbad", SizeMb: 1024, Class: "standard", CloneOf: "ext1", CloneOfClaim: "vol-forbidden"}
	if seen, err := driver.ApplyVolume(ctx, badClone, 1); err != nil || seen.Phase != workerv1.Phase_PHASE_FAILED {
		t.Fatalf("invalid clone_of_claim got %+v, %v; want PHASE_FAILED", seen, err)
	}

	clone := &workerv1.VolumeSpec{Id: "vclone", SizeMb: 1024, Class: "standard", CloneOf: "ext1", CloneOfClaim: "pvc-course-template"}
	seen, err := driver.ApplyVolume(ctx, clone, 1)
	if err != nil || seen.Phase != workerv1.Phase_PHASE_PENDING {
		t.Fatalf("clone of external PVC got %+v, %v; want PHASE_PENDING", seen, err)
	}
	job, err := client.BatchV1().Jobs("default").Get(ctx, "clone-vclone", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	pod := job.Spec.Template.Spec
	if pod.Volumes[0].PersistentVolumeClaim.ClaimName != "pvc-course-template" || !pod.Volumes[0].PersistentVolumeClaim.ReadOnly {
		t.Fatalf("clone job source volume = %+v, want ClaimName=pvc-course-template ReadOnly=true", pod.Volumes[0].PersistentVolumeClaim)
	}
	if pod.Volumes[1].PersistentVolumeClaim.ClaimName != "vol-vclone" {
		t.Fatalf("clone job target volume = %+v, want vol-vclone", pod.Volumes[1].PersistentVolumeClaim)
	}
}

func TestExternalVolumeReadOnlyWatchAndStatuses(t *testing.T) {
	ctx := t.Context()
	client := fake.NewClientset()
	driver := WithClient(client, "workspaces", "http://agent:8081", Agent{})
	driver.Identify("worker-1")
	if !slices.Contains(driver.Features(), worker.ExternalVolumeWatch) {
		t.Fatalf("driver.Features() = %v, missing %s", driver.Features(), worker.ExternalVolumeWatch)
	}

	var mu sync.Mutex
	var events []*workerv1.Object
	changedCh := make(chan string, 32)
	go func() {
		_ = driver.Watch(ctx, func(objs ...*workerv1.Object) {
			mu.Lock()
			events = append(events, objs...)
			mu.Unlock()
			for _, o := range objs {
				select {
				case changedCh <- o.Kind + "/" + o.Id:
				default:
				}
			}
		})
	}()
	deadline := time.Now().Add(5 * time.Second)
	for !driver.Watched() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !driver.Watched() {
		t.Fatal("driver watch did not sync")
	}

	waitChanged := func(want string) {
		t.Helper()
		timer := time.NewTimer(5 * time.Second)
		defer timer.Stop()
		for {
			select {
			case got := <-changedCh:
				if got == want {
					return
				}
			case <-timer.C:
				t.Fatalf("timed out waiting for Changed(%s)", want)
			}
		}
	}
	assertNoChanged := func(wait time.Duration) {
		t.Helper()
		select {
		case got := <-changedCh:
			t.Fatalf("unexpected Changed event %q", got)
		case <-time.After(wait):
		}
	}

	claims := client.CoreV1().PersistentVolumeClaims("workspaces")
	// Register an external volume whose PVC is currently missing.
	driver.WatchExternalVolumes([]worker.ExternalVolume{
		{ID: "ext0000001", Claim: "pvc-ext-watch", Shared: true},
	})
	statuses, err := driver.Statuses()
	if err != nil {
		t.Fatal(err)
	}
	if len(statuses) != 0 {
		t.Fatalf("Statuses() while external PVC is missing = %+v, want empty", statuses)
	}

	// Unrelated unmanaged PVCs must NEVER trigger Changed, Statuses, or Strangers.
	unrelated := &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{Name: "pvc-unrelated", Namespace: "workspaces", UID: "uid-unrel"},
		Spec: corev1.PersistentVolumeClaimSpec{
			AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce},
		},
		Status: corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimBound},
	}
	if _, err := claims.Create(ctx, unrelated, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	unrelated.Annotations = map[string]string{"noise": "1"}
	if _, err := claims.Update(ctx, unrelated, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := claims.Delete(ctx, unrelated.Name, metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	assertNoChanged(150 * time.Millisecond)

	// 1. Add missing registered external PVC (initially Pending) -> emits Changed.
	extPVC := &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "pvc-ext-watch",
			Namespace: "workspaces",
			UID:       "uid-ext-1",
			Labels:    map[string]string{"ops.example.org/tier": "shared"},
		},
		Spec: corev1.PersistentVolumeClaimSpec{
			AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteMany},
			Resources: corev1.VolumeResourceRequirements{
				Requests: corev1.ResourceList{corev1.ResourceStorage: *resource.NewQuantity(10<<30, resource.BinarySI)},
			},
		},
		Status: corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimPending},
	}
	if _, err := claims.Create(ctx, extPVC, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	waitChanged("volume/ext0000001")

	// 2. Transition Pending -> Bound (10 GiB) -> emits Changed and accurate Statuses.
	extPVC.Status.Phase = corev1.ClaimBound
	extPVC.Status.Capacity = corev1.ResourceList{corev1.ResourceStorage: *resource.NewQuantity(10<<30, resource.BinarySI)}
	if _, err := claims.Update(ctx, extPVC, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	waitChanged("volume/ext0000001")

	findStatus := func(id string) *workerv1.ObjectStatus {
		t.Helper()
		list, err := driver.Statuses()
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range list {
			if s.GetObject().GetKind() == worker.Volume && s.GetObject().GetId() == id {
				return s
			}
		}
		return nil
	}
	got := findStatus("ext0000001")
	if got == nil || got.Phase != workerv1.Phase_PHASE_READY || got.CapacityMb != 10240 || !got.External || got.Generation != 0 {
		t.Fatalf("external Statuses() = %+v, want READY 10240MiB External=true Generation=0", got)
	}

	// 3. Metadata-only update with unchanged phase/capacity must NOT emit spurious Changed.
	extPVC.Annotations = map[string]string{"backup.example.org/last-run": "2026-11-30"}
	if _, err := claims.Update(ctx, extPVC, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	assertNoChanged(150 * time.Millisecond)

	// 4. Resize PVC capacity from 10 GiB -> 20 GiB -> emits Changed and updated CapacityMb.
	extPVC.Status.Capacity = corev1.ResourceList{corev1.ResourceStorage: *resource.NewQuantity(20<<30, resource.BinarySI)}
	if _, err := claims.Update(ctx, extPVC, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	waitChanged("volume/ext0000001")
	got = findStatus("ext0000001")
	if got == nil || got.Phase != workerv1.Phase_PHASE_READY || got.CapacityMb != 20480 || !got.External {
		t.Fatalf("resized external Statuses() = %+v, want READY 20480MiB External=true", got)
	}

	// Verify the driver never labeled or mutated the external PVC and Strangers ignores it.
	stored, err := claims.Get(ctx, "pvc-ext-watch", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for k := range stored.Labels {
		if k == "app.kubernetes.io/managed-by" || strings.HasPrefix(k, "idekube.io/") {
			t.Fatalf("external PVC unexpectedly carries IDEKube label %q: %v", k, stored.Labels)
		}
	}
	strangers, err := driver.Strangers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(strangers) != 0 {
		t.Fatalf("Strangers() leaked unmanaged/external PVCs: %v", strangers)
	}

	// 5. Delete external PVC -> emits Changed and disappears from Statuses.
	if err := claims.Delete(ctx, "pvc-ext-watch", metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	waitChanged("volume/ext0000001")
	if got := findStatus("ext0000001"); got != nil {
		t.Fatalf("deleted external PVC still in Statuses(): %+v", got)
	}

	// 6. Pre-existing PVC added to WatchExternalVolumes notifies immediately to close registration race.
	preexisting := &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{Name: "pvc-preexisting", Namespace: "workspaces", UID: "uid-pre"},
		Spec: corev1.PersistentVolumeClaimSpec{
			AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce},
			Resources: corev1.VolumeResourceRequirements{
				Requests: corev1.ResourceList{corev1.ResourceStorage: *resource.NewQuantity(4<<30, resource.BinarySI)},
			},
		},
		Status: corev1.PersistentVolumeClaimStatus{
			Phase:    corev1.ClaimBound,
			Capacity: corev1.ResourceList{corev1.ResourceStorage: *resource.NewQuantity(4<<30, resource.BinarySI)},
		},
	}
	if _, err := claims.Create(ctx, preexisting, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	// Wait until informer caches pvc-preexisting before registering it.
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if v := driver.views.Load(); v != nil {
			if _, err := v.extClaims.PersistentVolumeClaims("workspaces").Get("pvc-preexisting"); err == nil {
				break
			}
		}
	}
	// Registering pvc-preexisting as shared=true reports PHASE_FAILED because PVC is RWO.
	driver.WatchExternalVolumes([]worker.ExternalVolume{
		{ID: "ext0000002", Claim: "pvc-preexisting", Shared: true},
	})
	waitChanged("volume/ext0000002")
	got = findStatus("ext0000002")
	if got == nil || got.Phase != workerv1.Phase_PHASE_FAILED || !got.External {
		t.Fatalf("RWO external PVC with shared=true Statuses() = %+v, want PHASE_FAILED External=true", got)
	}

	// 7. Unregistering removes it from Statuses and stops subsequent watch events.
	driver.WatchExternalVolumes(nil)
	if got := findStatus("ext0000002"); got != nil {
		t.Fatalf("unregistered external PVC still in Statuses(): %+v", got)
	}
	if err := claims.Delete(ctx, "pvc-preexisting", metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	assertNoChanged(150 * time.Millisecond)
}

func TestSidecarsStartingFlagReflectsPodReadiness(t *testing.T) {
	client := fake.NewClientset()
	driver := WithClient(client, "workspaces", "http://agent:8081", Agent{})
	driver.Identify("w1")
	ctx := t.Context()

	makeWorkspace := func(id string) *appsv1.StatefulSet {
		t.Helper()
		spec := &workerv1.WorkspaceSpec{
			Id: id, Running: true, Image: "coder", Port: 80, CpuM: 1000, MemoryMb: 1024,
			AccessToken: "a-" + id, SidecarToken: "s-" + id,
		}
		if _, err := driver.ApplyWorkspace(ctx, spec, 1); err != nil {
			t.Fatal(err)
		}
		set, err := client.AppsV1().StatefulSets("workspaces").Get(ctx, WorkspaceName(id), metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return set
	}

	boolPtr := func(v bool) *bool { return &v }
	createPod := func(set *appsv1.StatefulSet, ip string, status corev1.PodStatus) {
		t.Helper()
		status.Phase = corev1.PodRunning
		status.PodIP = ip
		pod := &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name: set.Name + "-0", Namespace: "workspaces",
				Labels: set.Spec.Template.Labels, Annotations: set.Spec.Template.Annotations,
			},
			Spec:   set.Spec.Template.Spec,
			Status: status,
		}
		if _, err := client.CoreV1().Pods("workspaces").Create(ctx, pod, metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}

	// 1. Sidecar running while waiting on /healthz startupProbe (PodReady=False).
	setWaiting := makeWorkspace("start-healthz")
	createPod(setWaiting, "10.0.2.1", corev1.PodStatus{
		Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionFalse}},
		InitContainerStatuses: []corev1.ContainerStatus{{
			Name: sidecarDir, ContainerID: "c-1", Started: boolPtr(false), Ready: false,
			State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}},
		}},
	})

	// 2. Sidecar started, main workspace container still starting (PodReady=False).
	setMainStarting := makeWorkspace("start-main")
	createPod(setMainStarting, "10.0.2.2", corev1.PodStatus{
		Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionFalse}},
		InitContainerStatuses: []corev1.ContainerStatus{{
			Name: sidecarDir, ContainerID: "c-2", Started: boolPtr(true), Ready: true,
			State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}},
		}},
		ContainerStatuses: []corev1.ContainerStatus{{
			Name: "workspace", Ready: false,
			State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}},
		}},
	})

	// 3. Steady-state ready pod (PodReady=True, sidecar & workspace Ready).
	setReady := makeWorkspace("steady-ready")
	createPod(setReady, "10.0.2.3", corev1.PodStatus{
		Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}},
		InitContainerStatuses: []corev1.ContainerStatus{{
			Name: sidecarDir, ContainerID: "c-3", Started: boolPtr(true), Ready: true,
			State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}},
		}},
		ContainerStatuses: []corev1.ContainerStatus{{
			Name: "workspace", Ready: true,
			State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}},
		}},
	})

	// 4. Synthetic minimal steady pod (PodReady=True, no ContainerStatuses, Started=nil).
	setMinimalReady := makeWorkspace("steady-minimal")
	createPod(setMinimalReady, "10.0.2.4", corev1.PodStatus{
		Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}},
		InitContainerStatuses: []corev1.ContainerStatus{{
			Name: sidecarDir, ContainerID: "c-4",
			State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}},
		}},
	})

	go func() { _ = driver.Watch(ctx, func(...*workerv1.Object) {}) }()

	byID := func() map[string]worker.SidecarTarget {
		targets, err := driver.Sidecars()
		if err != nil {
			return nil
		}
		m := make(map[string]worker.SidecarTarget, len(targets))
		for _, tgt := range targets {
			m[tgt.Workspace] = tgt
		}
		return m
	}

	eventually(t, "all four sidecar targets synced", func() bool {
		return len(byID()) == 4
	})

	got := byID()
	if !got["start-healthz"].Starting {
		t.Fatalf("start-healthz Starting = false, want true")
	}
	if !got["start-main"].Starting {
		t.Fatalf("start-main Starting = false, want true")
	}
	if got["steady-ready"].Starting {
		t.Fatalf("steady-ready Starting = true, want false")
	}
	if got["steady-minimal"].Starting {
		t.Fatalf("steady-minimal Starting = true, want false")
	}

	// Transition start-healthz -> Ready: Starting flips true -> false.
	pod, err := client.CoreV1().Pods("workspaces").Get(ctx, setWaiting.Name+"-0", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	pod.Status.Conditions = []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}
	pod.Status.InitContainerStatuses[0].Started = boolPtr(true)
	pod.Status.InitContainerStatuses[0].Ready = true
	pod.Status.ContainerStatuses = []corev1.ContainerStatus{{
		Name: "workspace", Ready: true,
		State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}},
	}}
	if _, err := client.CoreV1().Pods("workspaces").UpdateStatus(ctx, pod, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "start-healthz becomes steady", func() bool {
		tgt, ok := byID()["start-healthz"]
		return ok && !tgt.Starting
	})

	// Simulate sidecar restart inside steady-ready: PodReady=False -> Starting flips back to true.
	pod2, err := client.CoreV1().Pods("workspaces").Get(ctx, setReady.Name+"-0", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	pod2.Status.Conditions = []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionFalse}}
	pod2.Status.InitContainerStatuses[0].ContainerID = "c-3-restarted"
	pod2.Status.InitContainerStatuses[0].Started = boolPtr(false)
	pod2.Status.InitContainerStatuses[0].Ready = false
	if _, err := client.CoreV1().Pods("workspaces").UpdateStatus(ctx, pod2, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "restarted sidecar becomes starting", func() bool {
		tgt, ok := byID()["steady-ready"]
		return ok && tgt.Starting && tgt.Container == "c-3-restarted"
	})
}

func TestSidecarPeersWatchDiscoveryRollingUpgradeAndRBACFallback(t *testing.T) {
	t.Run("discovers only ready non-terminating sharding-capable agent pods", func(t *testing.T) {
		client := fake.NewClientset()
		agentLabels := map[string]string{
			"app.kubernetes.io/name":      "idekube-worker",
			"app.kubernetes.io/instance":  "w1",
			"app.kubernetes.io/component": "agent",
		}
		driver := WithClient(client, "workspaces", "http://agent:8081", Agent{
			Namespace: "idekube",
			Labels:    agentLabels,
		})
		ctx := t.Context()

		peerEvents := make(chan struct{}, 32)
		driver.OnSidecarPeersChanged(func() {
			select {
			case peerEvents <- struct{}{}:
			default:
			}
		})

		now := metav1.Now()
		pods := []*corev1.Pod{
			{
				ObjectMeta: metav1.ObjectMeta{
					Name: "agent-a", Namespace: "idekube", UID: types.UID("uid-a"),
					Labels:      agentLabels,
					Annotations: map[string]string{SidecarShardingAnnotation: SidecarShardingVersion},
				},
				Status: corev1.PodStatus{
					Phase:      corev1.PodRunning,
					Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}},
				},
			},
			{
				ObjectMeta: metav1.ObjectMeta{
					Name: "agent-b", Namespace: "idekube", UID: types.UID("uid-b"),
					Labels:      agentLabels,
					Annotations: map[string]string{SidecarShardingAnnotation: SidecarShardingVersion},
				},
				Status: corev1.PodStatus{
					Phase:      corev1.PodRunning,
					Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}},
				},
			},
			{
				// Pre-upgrade pod without sidecar-sharding annotation: MUST be excluded.
				ObjectMeta: metav1.ObjectMeta{
					Name: "agent-old", Namespace: "idekube", UID: types.UID("uid-old"),
					Labels: agentLabels,
				},
				Status: corev1.PodStatus{
					Phase:      corev1.PodRunning,
					Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}},
				},
			},
			{
				// Unready sharded pod: MUST be excluded until Ready.
				ObjectMeta: metav1.ObjectMeta{
					Name: "agent-unready", Namespace: "idekube", UID: types.UID("uid-unready"),
					Labels:      agentLabels,
					Annotations: map[string]string{SidecarShardingAnnotation: SidecarShardingVersion},
				},
				Status: corev1.PodStatus{
					Phase:      corev1.PodRunning,
					Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionFalse}},
				},
			},
			{
				// Terminating sharded pod: MUST be excluded immediately.
				ObjectMeta: metav1.ObjectMeta{
					Name: "agent-term", Namespace: "idekube", UID: types.UID("uid-term"),
					Labels:            agentLabels,
					Annotations:       map[string]string{SidecarShardingAnnotation: SidecarShardingVersion},
					DeletionTimestamp: &now,
				},
				Status: corev1.PodStatus{
					Phase:      corev1.PodRunning,
					Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}},
				},
			},
			{
				// Unrelated pod in the same namespace: MUST be ignored.
				ObjectMeta: metav1.ObjectMeta{
					Name: "apiserver-0", Namespace: "idekube", UID: types.UID("uid-api"),
					Labels:      map[string]string{"app.kubernetes.io/component": "apiserver"},
					Annotations: map[string]string{SidecarShardingAnnotation: SidecarShardingVersion},
				},
				Status: corev1.PodStatus{
					Phase:      corev1.PodRunning,
					Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}},
				},
			},
		}
		for _, pod := range pods {
			if _, err := client.CoreV1().Pods("idekube").Create(ctx, pod, metav1.CreateOptions{}); err != nil {
				t.Fatal(err)
			}
		}

		go func() { _ = driver.Watch(ctx, func(...*workerv1.Object) {}) }()

		eventually(t, "initial sharding peers synced", func() bool {
			got, ok := driver.SidecarPeers()
			return ok && slices.Equal(got, []string{"uid-a", "uid-b"})
		})

		// Drain initial notifications before testing live Watch transitions.
		for len(peerEvents) > 0 {
			<-peerEvents
		}

		// Marking agent-b unready removes it and triggers peer change wakeup immediately.
		podB, err := client.CoreV1().Pods("idekube").Get(ctx, "agent-b", metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		podB.Status.Conditions = []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionFalse}}
		if _, err := client.CoreV1().Pods("idekube").UpdateStatus(ctx, podB, metav1.UpdateOptions{}); err != nil {
			t.Fatal(err)
		}
		select {
		case <-peerEvents:
		case <-time.After(2 * time.Second):
			t.Fatal("OnSidecarPeersChanged did not fire when agent-b became unready")
		}
		eventually(t, "agent-b dropped from sharding ring", func() bool {
			got, ok := driver.SidecarPeers()
			return ok && slices.Equal(got, []string{"uid-a"})
		})

		// Marking agent-unready Ready adds it into the ring immediately.
		podU, err := client.CoreV1().Pods("idekube").Get(ctx, "agent-unready", metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		podU.Status.Conditions = []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}
		if _, err := client.CoreV1().Pods("idekube").UpdateStatus(ctx, podU, metav1.UpdateOptions{}); err != nil {
			t.Fatal(err)
		}
		eventually(t, "agent-unready joined sharding ring", func() bool {
			got, ok := driver.SidecarPeers()
			return ok && slices.Equal(got, []string{"uid-a", "uid-unready"})
		})
	})

	t.Run("forbidden agent pod watch degrades gracefully to fallback", func(t *testing.T) {
		client := fake.NewClientset()
		client.PrependReactor("list", "pods", func(action k8stesting.Action) (bool, runtime.Object, error) {
			if action.GetNamespace() == "idekube" {
				return true, nil, apierrors.NewForbidden(schema.GroupResource{Resource: "pods"}, "", errors.New("denied"))
			}
			return false, nil, nil
		})
		client.PrependWatchReactor("pods", func(action k8stesting.Action) (bool, watch.Interface, error) {
			if action.GetNamespace() == "idekube" {
				return true, nil, apierrors.NewForbidden(schema.GroupResource{Resource: "pods"}, "", errors.New("denied"))
			}
			return false, nil, nil
		})
		driver := WithClient(client, "workspaces", "http://agent:8081", Agent{
			Namespace: "idekube",
			Labels:    map[string]string{"app.kubernetes.io/component": "agent"},
		})
		ctx := t.Context()
		go func() { _ = driver.Watch(ctx, func(...*workerv1.Object) {}) }()
		eventually(t, "watch finishes syncing despite forbidden agent pod RBAC", func() bool {
			return driver.Watched()
		})
		if peers, ok := driver.SidecarPeers(); ok || len(peers) != 0 {
			t.Fatalf("SidecarPeers() under forbidden RBAC = (%v, %v), want (nil, false)", peers, ok)
		}
	})
}

func TestStuckTerminatingPodForceDeletedAfterStopTimeout(t *testing.T) {
	base := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	zero := int32(0)
	grace30 := int64(30)

	makeStuckPod := func(name, id string, uid types.UID, deletedAt time.Time, grace *int64) *corev1.Pod {
		ts := metav1.NewTime(deletedAt)
		if grace != nil && *grace > 0 {
			ts = metav1.NewTime(deletedAt.Add(time.Duration(*grace) * time.Second))
		}
		return &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:                       name,
				Namespace:                  "workspaces",
				UID:                        uid,
				ResourceVersion:            "42",
				Labels:                     map[string]string{WorkspaceLabel: id},
				DeletionTimestamp:          &ts,
				DeletionGracePeriodSeconds: grace,
			},
			Status: corev1.PodStatus{
				Phase: corev1.PodPending,
				ContainerStatuses: []corev1.ContainerStatus{{
					Name:  "workspace",
					State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "ImagePullBackOff"}},
				}},
			},
		}
	}

	t.Run("waits within stop_timeout_s then force-deletes with grace 0 and UID precondition", func(t *testing.T) {
		ctx := t.Context()
		now := base
		sts := &appsv1.StatefulSet{
			ObjectMeta: metav1.ObjectMeta{Name: "ws-stuck", Namespace: "workspaces", Labels: map[string]string{WorkspaceLabel: "stuck"}},
			Spec:       appsv1.StatefulSetSpec{Replicas: &zero},
		}
		pol := &networkingv1.NetworkPolicy{
			ObjectMeta: metav1.ObjectMeta{Name: "ws-stuck", Namespace: "workspaces", Labels: map[string]string{WorkspaceLabel: "stuck"}},
		}
		// Pod deletion started at base with default 30s grace period (DeletionTimestamp = base + 30s).
		pod := makeStuckPod("ws-stuck-0", "stuck", "uid-stuck-1", base, &grace30)
		client := fake.NewClientset(sts, pol, pod)

		var deleteOpts []metav1.DeleteOptions
		client.PrependReactor("delete", "pods", func(action k8stesting.Action) (bool, runtime.Object, error) {
			da := action.(k8stesting.DeleteAction)
			deleteOpts = append(deleteOpts, da.GetDeleteOptions())
			return false, nil, nil
		})

		driver := WithClient(client, "workspaces", "http://agent:8081", Agent{})
		cfg := worker.DefaultConfig()
		cfg.StopTimeoutS = 60
		driver.Configure(cfg)
		driver.now = func() time.Time { return now }

		// 59s elapsed (< 60s timeout): wait gracefully, do not force-delete.
		now = base.Add(59 * time.Second)
		seen, err := driver.ApplyWorkspace(ctx, &workerv1.WorkspaceSpec{Id: "stuck", Running: false}, 2)
		if err != nil || seen.Phase != workerv1.Phase_PHASE_PENDING {
			t.Fatalf("at 59s got %v, %v; want PHASE_PENDING", seen, err)
		}
		if len(deleteOpts) != 0 {
			t.Fatalf("force-deleted too early at 59s: %+v", deleteOpts)
		}
		if _, err := client.CoreV1().Pods("workspaces").Get(ctx, "ws-stuck-0", metav1.GetOptions{}); err != nil {
			t.Fatalf("pod should still exist at 59s: %v", err)
		}

		// 60s elapsed (>= 60s timeout): force-delete with GracePeriodSeconds=0 and UID precondition,
		// keeping NetworkPolicy until the next pass observes zero pods.
		now = base.Add(60 * time.Second)
		seen, err = driver.ApplyWorkspace(ctx, &workerv1.WorkspaceSpec{Id: "stuck", Running: false}, 2)
		if err != nil || seen.Phase != workerv1.Phase_PHASE_PENDING {
			t.Fatalf("at 60s got %v, %v; want PHASE_PENDING", seen, err)
		}
		if !strings.Contains(seen.Message, "forcing unresponsive workspace pod") {
			t.Fatalf("expected force-delete status message, got %q", seen.Message)
		}
		if len(deleteOpts) != 1 {
			t.Fatalf("expected 1 force-delete, got %d", len(deleteOpts))
		}
		if deleteOpts[0].GracePeriodSeconds == nil || *deleteOpts[0].GracePeriodSeconds != 0 {
			t.Fatalf("expected GracePeriodSeconds=0, got %+v", deleteOpts[0].GracePeriodSeconds)
		}
		if deleteOpts[0].Preconditions == nil || deleteOpts[0].Preconditions.UID == nil || *deleteOpts[0].Preconditions.UID != "uid-stuck-1" {
			t.Fatalf("expected UID precondition uid-stuck-1, got %+v", deleteOpts[0].Preconditions)
		}
		if rv := deleteOpts[0].Preconditions.ResourceVersion; rv == nil || *rv != "42" {
			t.Fatalf("missing resource version fence: %+v", rv)
		}
		if _, err := client.NetworkingV1().NetworkPolicies("workspaces").Get(ctx, "ws-stuck", metav1.GetOptions{}); err != nil {
			t.Fatalf("NetworkPolicy must stay until pod absence is observed: %v", err)
		}

		// Next pass sees 0 pods, removes StatefulSet and NetworkPolicy, and reports PHASE_STOPPED.
		seen, err = driver.ApplyWorkspace(ctx, &workerv1.WorkspaceSpec{Id: "stuck", Running: false}, 2)
		if err != nil || seen.Phase != workerv1.Phase_PHASE_STOPPED {
			t.Fatalf("after force-delete got %v, %v; want PHASE_STOPPED", seen, err)
		}
		if _, err := client.NetworkingV1().NetworkPolicies("workspaces").Get(ctx, "ws-stuck", metav1.GetOptions{}); !apierrors.IsNotFound(err) {
			t.Fatalf("NetworkPolicy remained after pod gone: %v", err)
		}
	})

	t.Run("an assigned pod blocks both cleanup and replacement even after timeout", func(t *testing.T) {
		ctx := t.Context()
		pod := makeStuckPod("ws-remote-0", "remote", "uid-remote", base.Add(-time.Hour), &grace30)
		pod.Spec.NodeName = "partitioned"
		pod.Status = corev1.PodStatus{Phase: corev1.PodUnknown, Reason: "NodeLost"}
		meta := metav1.ObjectMeta{Name: "ws-remote", Namespace: "workspaces", Labels: pod.Labels}
		client := fake.NewClientset(pod, &appsv1.StatefulSet{ObjectMeta: meta, Spec: appsv1.StatefulSetSpec{Replicas: &zero}},
			&networkingv1.NetworkPolicy{ObjectMeta: meta})
		driver := WithClient(client, "workspaces", "http://agent:8081", Agent{})
		driver.now = func() time.Time { return base }
		for _, running := range []bool{false, true, false, true} {
			seen, err := driver.ApplyWorkspace(ctx, &workerv1.WorkspaceSpec{Id: "remote", Running: running, Image: "good:v2"}, 2)
			if err != nil || seen.Phase != workerv1.Phase_PHASE_PENDING || !strings.Contains(seen.Message, "confirm") {
				t.Fatalf("running=%v: got %v, %v", running, seen, err)
			}
			sts, err := client.AppsV1().StatefulSets("workspaces").Get(ctx, meta.Name, metav1.GetOptions{})
			if err != nil || replicas(sts) != 0 {
				t.Fatalf("unsafe replacement: %v, %v", sts, err)
			}
			if _, err := client.NetworkingV1().NetworkPolicies("workspaces").Get(ctx, meta.Name, metav1.GetOptions{}); err != nil {
				t.Fatalf("network policy removed: %v", err)
			}
		}
		for _, action := range client.Actions() {
			if action.Matches("delete", "pods") {
				t.Fatal("deleted an assigned pod")
			}
		}
	})

	t.Run("stop_timeout_s 0 disables force-delete", func(t *testing.T) {
		ctx := t.Context()
		sts := &appsv1.StatefulSet{
			ObjectMeta: metav1.ObjectMeta{Name: "ws-noforce", Namespace: "workspaces", Labels: map[string]string{WorkspaceLabel: "noforce"}},
			Spec:       appsv1.StatefulSetSpec{Replicas: &zero},
		}
		pod := makeStuckPod("ws-noforce-0", "noforce", "uid-noforce", base.Add(-2*time.Hour), &grace30)
		client := fake.NewClientset(sts, pod)

		driver := WithClient(client, "workspaces", "http://agent:8081", Agent{})
		cfg := worker.DefaultConfig()
		cfg.StopTimeoutS = 0
		driver.Configure(cfg)
		driver.now = func() time.Time { return base }

		seen, err := driver.DeleteWorkspace(ctx, "noforce")
		if err != nil || seen.Phase != workerv1.Phase_PHASE_PENDING {
			t.Fatalf("got %v, %v; want PHASE_PENDING", seen, err)
		}
		if _, err := client.CoreV1().Pods("workspaces").Get(ctx, "ws-noforce-0", metav1.GetOptions{}); err != nil {
			t.Fatalf("pod should not be deleted when stop_timeout_s=0: %v", err)
		}
	})

	t.Run("restart spec change force-deletes stuck old pod past stop_timeout_s", func(t *testing.T) {
		ctx := t.Context()
		oldSpec := &workerv1.WorkspaceSpec{Id: "rst", Running: true, Image: "broken:bad", Port: 80, CpuM: 500, MemoryMb: 512}
		newSpec := &workerv1.WorkspaceSpec{Id: "rst", Running: true, Image: "good:v2", Port: 80, CpuM: 500, MemoryMb: 512}
		sts := &appsv1.StatefulSet{
			ObjectMeta: metav1.ObjectMeta{
				Name:        "ws-rst",
				Namespace:   "workspaces",
				Labels:      map[string]string{WorkspaceLabel: "rst"},
				Annotations: map[string]string{SpecAnnotation: SpecDigest(oldSpec), GenerationAnnotation: "1"},
			},
			Spec: appsv1.StatefulSetSpec{Replicas: &zero},
		}
		pod := makeStuckPod("ws-rst-0", "rst", "uid-rst", base.Add(-90*time.Second), &grace30)
		client := fake.NewClientset(sts, pod)

		driver := WithClient(client, "workspaces", "http://agent:8081", Agent{})
		cfg := worker.DefaultConfig()
		cfg.StopTimeoutS = 60
		driver.Configure(cfg)
		driver.now = func() time.Time { return base }

		// First apply with newSpec force-deletes the stuck pod and returns PHASE_PENDING.
		seen, err := driver.ApplyWorkspace(ctx, newSpec, 2)
		if err != nil || seen.Phase != workerv1.Phase_PHASE_PENDING {
			t.Fatalf("restart force-delete pass got %v, %v; want PHASE_PENDING", seen, err)
		}
		if _, err := client.CoreV1().Pods("workspaces").Get(ctx, "ws-rst-0", metav1.GetOptions{}); !apierrors.IsNotFound(err) {
			t.Fatalf("stuck pod should have been force-deleted during restart: %v", err)
		}

		// Second apply sees 0 pods and applies the new StatefulSet with replicas=1.
		seen, err = driver.ApplyWorkspace(ctx, newSpec, 2)
		if err != nil || seen.Phase != workerv1.Phase_PHASE_PENDING {
			t.Fatalf("restart recreate pass got %v, %v; want PHASE_PENDING", seen, err)
		}
		gotSTS, err := client.AppsV1().StatefulSets("workspaces").Get(ctx, "ws-rst", metav1.GetOptions{})
		if err != nil || gotSTS.Spec.Replicas == nil || *gotSTS.Spec.Replicas != 1 {
			t.Fatalf("new StatefulSet not applied after force-delete: %+v, %v", gotSTS, err)
		}
	})

	t.Run("missing pods delete RBAC returns pending with clear message instead of error", func(t *testing.T) {
		ctx := t.Context()
		sts := &appsv1.StatefulSet{
			ObjectMeta: metav1.ObjectMeta{Name: "ws-rbac", Namespace: "workspaces", Labels: map[string]string{WorkspaceLabel: "rbac"}},
			Spec:       appsv1.StatefulSetSpec{Replicas: &zero},
		}
		pod := makeStuckPod("ws-rbac-0", "rbac", "uid-rbac", base.Add(-2*time.Minute), &grace30)
		client := fake.NewClientset(sts, pod)
		client.PrependReactor("delete", "pods", func(k8stesting.Action) (bool, runtime.Object, error) {
			return true, nil, apierrors.NewForbidden(schema.GroupResource{Resource: "pods"}, "ws-rbac-0", errors.New("denied"))
		})

		driver := WithClient(client, "workspaces", "http://agent:8081", Agent{})
		driver.now = func() time.Time { return base }

		seen, err := driver.ApplyWorkspace(ctx, &workerv1.WorkspaceSpec{Id: "rbac", Running: false}, 2)
		if err != nil {
			t.Fatalf("expected nil error on forbidden pods.delete, got %v", err)
		}
		if seen.Phase != workerv1.Phase_PHASE_PENDING || !strings.Contains(seen.Message, "lacks permission") {
			t.Fatalf("got %v, want PHASE_PENDING with permission message", seen)
		}
	})

	t.Run("never force-deletes foreign worker pod", func(t *testing.T) {
		ctx := t.Context()
		pod := makeStuckPod("ws-for-0", "for", "uid-for", base.Add(-2*time.Minute), &grace30)
		pod.Labels[WorkerLabel] = "other-worker"
		client := fake.NewClientset(pod)

		driver := WithClient(client, "workspaces", "http://agent:8081", Agent{})
		driver.Identify("this-worker")
		driver.now = func() time.Time { return base }

		_, err := driver.DeleteWorkspace(ctx, "for")
		if !errors.Is(err, worker.ErrForeignObject) {
			t.Fatalf("got %v, want worker.ErrForeignObject", err)
		}
		if _, err := client.CoreV1().Pods("workspaces").Get(ctx, "ws-for-0", metav1.GetOptions{}); err != nil {
			t.Fatalf("foreign pod was deleted: %v", err)
		}
	})
}

func TestStartupDiagnosticUsesOnlyKnownSignals(t *testing.T) {
	pod := &corev1.Pod{Status: corev1.PodStatus{
		InitContainerStatuses: []corev1.ContainerStatus{{
			Name: sidecarDir, RestartCount: 3,
			State:                corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff", Message: "private token"}},
			LastTerminationState: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{Reason: "OOMKilled", ExitCode: 137, Message: "private details"}},
		}},
	}}
	if seen := PodState(pod); seen.StartupDiagnostic != "idekube CrashLoopBackOff OOMKilled exit=137 restarts=3" || strings.Contains(seen.Message, "private") {
		t.Fatal(seen)
	}
	pod.Status.InitContainerStatuses[0] = corev1.ContainerStatus{Name: "private", State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "ErrImagePull", Message: "https://private:token@host unauthorized"}}}
	if seen := PodState(pod); seen.StartupDiagnostic != "container ErrImagePull (unauthorized)" {
		t.Fatal(seen)
	}
	pod.Status.Conditions = []corev1.PodCondition{{Type: corev1.PodScheduled, Status: corev1.ConditionFalse, Reason: corev1.PodReasonUnschedulable, Message: "private: 1 Insufficient memory, 2 Insufficient cpu"}}
	pod.Status.InitContainerStatuses = nil
	if seen := PodState(pod); seen.StartupDiagnostic != "Unschedulable (Insufficient cpu, Insufficient memory)" {
		t.Fatal(seen)
	}
	pod.Status.Conditions[0].Message = "0/1 nodes are available: 1 node(s) didn't match Pod's node affinity/selector"
	if seen := PodState(pod); seen.Message != "waiting to be scheduled" || seen.StartupDiagnostic != "Unschedulable (node affinity)" {
		t.Fatal(seen)
	}
}
