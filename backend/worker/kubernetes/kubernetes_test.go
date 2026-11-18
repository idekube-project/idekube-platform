package kubernetes

import (
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/fake"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/worker"
)

func TestARejectedObjectIsNotRetried(t *testing.T) {
	resource := schema.GroupResource{Group: "apps", Resource: "deployments"}
	if rejected(apierrors.NewNotFound(resource, "ws-1")) {
		t.Error("a missing object is not a rejection")
	}
	if !rejected(apierrors.NewInvalid(schema.GroupKind{Kind: "Deployment"}, "ws-1", nil)) {
		t.Error("an invalid object is a rejection")
	}
	if !rejected(apierrors.NewForbidden(resource, "ws-1", nil)) {
		t.Error("a forbidden object is a rejection")
	}
}

func TestPodStateTellsWaitingFromStuck(t *testing.T) {
	if PodState(&corev1.Pod{Status: corev1.PodStatus{Phase: corev1.PodPending}}) != nil {
		t.Error("a pending pod without a reason is just waiting")
	}
	unschedulable := &corev1.Pod{Status: corev1.PodStatus{Conditions: []corev1.PodCondition{{
		Type: corev1.PodScheduled, Status: corev1.ConditionFalse, Reason: "Unschedulable", Message: "0/3 nodes",
	}}}}
	if seen := PodState(unschedulable); seen.Phase != workerv1.Phase_PHASE_PENDING || seen.Message != "Unschedulable: 0/3 nodes" {
		t.Errorf("got %v", seen)
	}
	pulling := &corev1.Pod{Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{
		State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "ImagePullBackOff", Message: "denied"}},
	}}}}
	if seen := PodState(pulling); seen.Phase != workerv1.Phase_PHASE_FAILED || seen.Message != "ImagePullBackOff: denied" {
		t.Errorf("got %v", seen)
	}
}

func TestAWorkspaceIsAppliedAndRemoved(t *testing.T) {
	cfg := worker.DefaultClusterSettings()
	cfg.Namespace = "workspaces"
	worker.Cluster.Set(cfg)
	t.Cleanup(func() { worker.Cluster.Set(worker.DefaultClusterSettings()) })
	client := fake.NewClientset()
	driver := WithClient(client)
	spec := &workerv1.WorkspaceSpec{
		Id: "abc", Running: true, Image: "coder", Port: 80, CpuM: 1000, MemoryMb: 1024,
		Host: "abc.ws.example.org", PublicPaths: []string{"/ssh"},
	}
	ctx := t.Context()
	seen, err := driver.ApplyWorkspace(ctx, spec)
	if err != nil {
		t.Fatal(err)
	}
	if seen.Phase != workerv1.Phase_PHASE_PENDING {
		t.Errorf("a fresh deployment is pending, got %v", seen)
	}
	ingresses, _ := client.NetworkingV1().Ingresses("workspaces").List(ctx, metav1.ListOptions{})
	if len(ingresses.Items) != 2 {
		t.Fatalf("got %d ingresses, want 2", len(ingresses.Items))
	}
	if _, err := client.CoreV1().Secrets("workspaces").Get(ctx, "ws-abc", metav1.GetOptions{}); err != nil {
		t.Fatalf("the environment kept out of the pod spec: %v", err)
	}

	// Exposure the spec no longer asks for is removed.
	spec.Host = ""
	if _, err = driver.ApplyWorkspace(ctx, spec); err != nil {
		t.Fatal(err)
	}
	ingresses, _ = client.NetworkingV1().Ingresses("workspaces").List(ctx, metav1.ListOptions{})
	if len(ingresses.Items) != 0 {
		t.Fatalf("got %d ingresses, want none", len(ingresses.Items))
	}

	// A stopped workspace leaves nothing behind but its volumes.
	claim := &corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: "vol-home", Namespace: "workspaces"}}
	if _, err := client.CoreV1().PersistentVolumeClaims("workspaces").Create(ctx, claim, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	spec.Running = false
	if seen, err = driver.ApplyWorkspace(ctx, spec); err != nil || seen.Phase != workerv1.Phase_PHASE_STOPPED {
		t.Fatalf("got %v, %v", seen, err)
	}
	deployments, _ := client.AppsV1().Deployments("workspaces").List(ctx, metav1.ListOptions{})
	services, _ := client.CoreV1().Services("workspaces").List(ctx, metav1.ListOptions{})
	secrets, _ := client.CoreV1().Secrets("workspaces").List(ctx, metav1.ListOptions{})
	claims, _ := client.CoreV1().PersistentVolumeClaims("workspaces").List(ctx, metav1.ListOptions{})
	if len(deployments.Items)+len(services.Items)+len(secrets.Items) != 0 || len(claims.Items) != 1 {
		t.Fatalf("left %d deployments, %d services, %d secrets, %d claims",
			len(deployments.Items), len(services.Items), len(secrets.Items), len(claims.Items))
	}

	if seen, err = driver.DeleteWorkspace(ctx, "abc"); err != nil || seen.Phase != workerv1.Phase_PHASE_ABSENT {
		t.Fatalf("got %v, %v", seen, err)
	}
}

func TestAnUnofferedSpecFailsWithoutTouchingTheCluster(t *testing.T) {
	client := fake.NewClientset()
	seen, err := WithClient(client).ApplyWorkspace(t.Context(), &workerv1.WorkspaceSpec{
		Id: "abc", Running: true, Image: "coder", Port: 80, CpuM: 1000, MemoryMb: 1024, Runtime: "kata",
	})
	if err != nil || seen.Phase != workerv1.Phase_PHASE_FAILED {
		t.Fatalf("got %v, %v", seen, err)
	}
	if len(client.Actions()) != 0 {
		t.Errorf("the cluster was called: %v", client.Actions())
	}
}

func TestAVolumeIsReadyOnceBound(t *testing.T) {
	client := fake.NewClientset()
	driver := WithClient(client)
	ctx := t.Context()
	seen, err := driver.ApplyVolume(ctx, &workerv1.VolumeSpec{Id: "v1", SizeMb: 1024, Class: "standard"})
	if err != nil || seen.Phase != workerv1.Phase_PHASE_PENDING {
		t.Fatalf("got %v, %v", seen, err)
	}
	claim, _ := client.CoreV1().PersistentVolumeClaims("default").Get(ctx, "vol-v1", metav1.GetOptions{})
	claim.Status.Phase = corev1.ClaimBound
	if _, err := client.CoreV1().PersistentVolumeClaims("default").UpdateStatus(ctx, claim, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if seen, _ = driver.ApplyVolume(ctx, &workerv1.VolumeSpec{Id: "v1", SizeMb: 1024, Class: "standard"}); seen.Phase != workerv1.Phase_PHASE_READY {
		t.Fatalf("got %v", seen)
	}
	if seen, _ = driver.DeleteVolume(ctx, "v1"); seen.Phase != workerv1.Phase_PHASE_ABSENT {
		t.Fatalf("got %v", seen)
	}
}
