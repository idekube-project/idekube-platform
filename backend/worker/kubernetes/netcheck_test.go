package kubernetes

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/idekube-project/idekube-platform/backend/worker"
)

// checking is a driver whose check finds a ready pod at once, and a network
// that answers as reaches says, given whether the check's policy exists.
func checking(t *testing.T, pod *corev1.Pod, reaches func(policed bool) bool) (*Driver, *fake.Clientset) {
	t.Helper()
	saved := checkWaits
	checkWaits.answer, checkWaits.cut, checkWaits.pod, checkWaits.each = 40*time.Millisecond, 60*time.Millisecond, 60*time.Millisecond, 10*time.Millisecond
	t.Cleanup(func() { checkWaits = saved })
	client := fake.NewClientset()
	if pod != nil {
		if _, err := client.CoreV1().Pods("workspaces").Create(t.Context(), pod, metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	d := WithClient(client, "workspaces", "", Agent{})
	cfg := worker.DefaultConfig()
	cfg.Sidecar.Image = "sidecar:test"
	d.Configure(cfg)
	d.dial = func(ctx context.Context, _ string) error {
		_, err := client.NetworkingV1().NetworkPolicies("workspaces").Get(ctx, checker(), metav1.GetOptions{})
		if reaches(err == nil) {
			return nil
		}
		return errors.New("i/o timeout")
	}
	return d, client
}

func readyPod(conditions ...corev1.PodCondition) *corev1.Pod {
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "check", Namespace: "workspaces", Labels: map[string]string{checkLabel: checker()}},
		Status:     corev1.PodStatus{PodIP: "10.0.0.9", Conditions: conditions},
	}
}

var ready = corev1.PodCondition{Type: corev1.PodReady, Status: corev1.ConditionTrue}

func TestAPolicyThatCutsThePodOffIsEnforced(t *testing.T) {
	d, client := checking(t, readyPod(ready), func(policed bool) bool { return !policed })
	if got := d.CheckNetwork(t.Context()); got.State != worker.NetworkEnforced {
		t.Fatalf("got %v", got)
	}
	deployments, _ := client.AppsV1().Deployments("workspaces").List(t.Context(), metav1.ListOptions{})
	policies, _ := client.NetworkingV1().NetworkPolicies("workspaces").List(t.Context(), metav1.ListOptions{})
	if len(deployments.Items)+len(policies.Items) != 0 {
		t.Errorf("left %d deployments and %d policies", len(deployments.Items), len(policies.Items))
	}
}

func TestAPodThatKeepsAnsweringIsUnenforced(t *testing.T) {
	d, _ := checking(t, readyPod(ready), func(bool) bool { return true })
	if got := d.CheckNetwork(t.Context()); got.State != worker.NetworkUnenforced {
		t.Fatalf("got %v", got)
	}
}

func TestACheckThatCannotTellSaysWhy(t *testing.T) {
	for name, c := range map[string]struct {
		pod  *corev1.Pod
		want string
	}{
		"unreachable": {readyPod(ready), "network isolation probe could not be reached"},
		"never ready": {readyPod(), "network isolation probe timed out"},
		"failing": {func() *corev1.Pod {
			p := readyPod()
			p.Status.ContainerStatuses = []corev1.ContainerStatus{{State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "ImagePullBackOff", Message: "denied"}}}}
			return p
		}(), "network isolation probe failed: failed to pull container image"},
	} {
		t.Run(name, func(t *testing.T) {
			d, _ := checking(t, c.pod, func(bool) bool { return false })
			if got := d.CheckNetwork(t.Context()); got.State != worker.NetworkUnknown || !strings.Contains(got.Message, c.want) {
				t.Fatalf("got %v", got)
			}
		})
	}
}

// What a dead agent of the same installation left behind goes; another
// installation's checks in the same namespace are its own business.
func TestAChecksObjectsLeftByADeadAgentGo(t *testing.T) {
	d, client := checking(t, readyPod(ready), func(policed bool) bool { return !policed })
	left := func(name string, labels map[string]string) metav1.ObjectMeta {
		labels[checkLabel] = name
		meta := metav1.ObjectMeta{Name: name, Namespace: "workspaces", Labels: labels, CreationTimestamp: metav1.NewTime(time.Now().Add(-time.Hour))}
		if _, err := client.NetworkingV1().NetworkPolicies("workspaces").Create(t.Context(), &networkingv1.NetworkPolicy{ObjectMeta: meta}, metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
		return meta
	}
	dead := left("idekube-netcheck-dead", d.agent.Owned())
	other := left("idekube-netcheck-other", Agent{Labels: map[string]string{"app.kubernetes.io/instance": "other"}}.Owned())
	d.CheckNetwork(t.Context())
	if _, err := client.NetworkingV1().NetworkPolicies("workspaces").Get(t.Context(), dead.Name, metav1.GetOptions{}); err == nil {
		t.Error("the dead agent's policy stayed")
	}
	if _, err := client.NetworkingV1().NetworkPolicies("workspaces").Get(t.Context(), other.Name, metav1.GetOptions{}); err != nil {
		t.Error("another installation's policy was removed:", err)
	}
}
