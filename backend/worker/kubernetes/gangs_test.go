package kubernetes

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/informers"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/idekube-project/idekube-platform/backend/worker"
)

func gangPod(name, gang string, size string, gates ...string) *corev1.Pod {
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{
		Name: name, Namespace: "ns", Labels: map[string]string{GangLabel: gang, "app.kubernetes.io/managed-by": "idekube"},
		Annotations: map[string]string{GangSizeAnnotation: size},
	}}
	for _, g := range gates {
		pod.Spec.SchedulingGates = append(pod.Spec.SchedulingGates, corev1.PodSchedulingGate{Name: g})
	}
	return pod
}

func TestAGangIsLetGoOnceAllOfItsPodsExist(t *testing.T) {
	ctx := context.Background()
	pods := []*corev1.Pod{
		gangPod("a-0", "a", "2", GangGate, "other"),
		gangPod("a-1", "a", "2"), // let go before, e.g. made again after its node failed
		gangPod("b-0", "b", "3", GangGate),
		gangPod("b-1", "b", "3", GangGate),
		// c grew from 2 to 4: its new members go once both exist.
		gangPod("c-0", "c", "2"),
		gangPod("c-1", "c", "2"),
		gangPod("c-2", "c", "4", GangGate),
		// d shrank from 3 to 2, and one of its members was made again.
		gangPod("d-0", "d", "3"),
		gangPod("d-1", "d", "2", GangGate),
	}
	client := fake.NewClientset()
	factory := informers.NewSharedInformerFactory(client, 0)
	lister := factory.Core().V1().Pods()
	for _, pod := range pods {
		if _, err := client.CoreV1().Pods("ns").Create(ctx, pod, metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
		if err := lister.Informer().GetIndexer().Add(pod); err != nil {
			t.Fatal(err)
		}
	}
	d := &Driver{client: client, namespace: "ns"}
	d.views.Store(&views{pods: lister.Lister()})
	if err := d.Ungate(ctx); err != nil {
		t.Fatal(err)
	}
	gates := func(name string) []corev1.PodSchedulingGate {
		pod, err := client.CoreV1().Pods("ns").Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return pod.Spec.SchedulingGates
	}
	if got := gates("a-0"); len(got) != 1 || got[0].Name != "other" {
		t.Errorf("a-0 keeps %v, want only the gate that is not the gang's", got)
	}
	for _, name := range []string{"b-0", "b-1", "c-2"} {
		if len(gates(name)) != 1 {
			t.Errorf("%s was let go before its gang was whole", name)
		}
	}
	if len(gates("d-1")) != 0 {
		t.Error("d-1 waits for a member its gang no longer has")
	}
}

// The pod of a member is the first of its StatefulSet, named in DNS by the
// headless Service of the same name, as the control plane tells the others.
func TestAMemberIsReachedAsTheControlPlaneSays(t *testing.T) {
	if want := WorkspaceName("abc") + "-0." + WorkspaceName("abc"); worker.MemberHost("abc") != want {
		t.Fatalf("got %s, want %s", worker.MemberHost("abc"), want)
	}
}
