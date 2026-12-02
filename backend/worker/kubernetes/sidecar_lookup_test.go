package kubernetes

import (
	"fmt"
	"maps"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	appslisters "k8s.io/client-go/listers/apps/v1"
	corelisters "k8s.io/client-go/listers/core/v1"
	"k8s.io/client-go/tools/cache"

	"github.com/idekube-project/idekube-platform/backend/worker"
)

func newIndexedDriver(agent Agent, sets []*appsv1.StatefulSet, pods []*corev1.Pod) *Driver {
	setIdx := cache.NewIndexer(cache.MetaNamespaceKeyFunc, cache.Indexers{cache.NamespaceIndex: cache.MetaNamespaceIndexFunc})
	for _, s := range sets {
		_ = setIdx.Add(s)
	}
	podIdx := cache.NewIndexer(cache.MetaNamespaceKeyFunc, cache.Indexers{cache.NamespaceIndex: cache.MetaNamespaceIndexFunc})
	for _, p := range pods {
		_ = podIdx.Add(p)
	}
	d := &Driver{namespace: "workspaces", agent: agent}
	d.views.Store(&views{
		sets: appslisters.NewStatefulSetLister(setIdx),
		pods: corelisters.NewPodLister(podIdx),
	})
	return d
}

func makeSidecarObjects(id, ip, containerID string, replicasVal int32, owned map[string]string, mtls, ready, running, terminating, withToken bool) (*appsv1.StatefulSet, *corev1.Pod) {
	setLabels := map[string]string{WorkspaceLabel: id}
	maps.Copy(setLabels, owned)
	setAnns := map[string]string{TokenAnnotation: "acc-" + id}
	if withToken {
		setAnns[SidecarTokenAnnotation] = "tok-" + id
	}
	set := &appsv1.StatefulSet{
		ObjectMeta: metav1.ObjectMeta{
			Name:        WorkspaceName(id),
			Namespace:   "workspaces",
			Labels:      setLabels,
			Annotations: setAnns,
		},
		Spec: appsv1.StatefulSetSpec{Replicas: &replicasVal},
	}

	podAnns := map[string]string{}
	if mtls {
		podAnns[SidecarMTLSAnnotation] = "1"
	}
	started := ready
	initState := corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "PodInitializing"}}
	if running {
		initState = corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}
	}
	condStatus := corev1.ConditionFalse
	if ready {
		condStatus = corev1.ConditionTrue
	}
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:        set.Name + "-0",
			Namespace:   "workspaces",
			Labels:      setLabels,
			Annotations: podAnns,
		},
		Status: corev1.PodStatus{
			Phase: corev1.PodRunning,
			PodIP: ip,
			Conditions: []corev1.PodCondition{{
				Type:   corev1.PodReady,
				Status: condStatus,
			}},
			InitContainerStatuses: []corev1.ContainerStatus{{
				Name:        sidecarDir,
				ContainerID: containerID,
				Started:     &started,
				State:       initState,
			}},
			ContainerStatuses: []corev1.ContainerStatus{{
				Name:  "workspace",
				Ready: ready,
			}},
		},
	}
	if terminating {
		now := metav1.Now()
		pod.DeletionTimestamp = &now
	}
	return set, pod
}

func TestDriverSidecarMatchesSidecarsAndHandlesEdgeCases(t *testing.T) {
	t.Parallel()

	// Unwatched driver returns an error consistently for Sidecar and Sidecars.
	unwatched := &Driver{namespace: "workspaces"}
	if _, _, err := unwatched.Sidecar("any"); err == nil {
		t.Fatal("unwatched Sidecar returned nil error")
	}
	if target, ok, err := unwatched.Sidecar(""); err != nil || ok || target != (worker.SidecarTarget{}) {
		t.Fatalf("Sidecar(\"\") = (%+v, %v, %v), want zero/false/nil", target, ok, err)
	}

	for _, tc := range []struct {
		name  string
		agent Agent
		other map[string]string
	}{
		{
			name:  "no_release_label",
			agent: Agent{},
			other: map[string]string{"app.kubernetes.io/managed-by": "idekube", AgentLabel: "other-release"},
		},
		{
			name:  "with_release_label",
			agent: Agent{Labels: map[string]string{"app.kubernetes.io/instance": "rel-a"}},
			other: map[string]string{"app.kubernetes.io/managed-by": "idekube", AgentLabel: "rel-b"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			owned := tc.agent.Owned()
			var sets []*appsv1.StatefulSet
			var pods []*corev1.Pod

			add := func(s *appsv1.StatefulSet, p *corev1.Pod) {
				if s != nil {
					sets = append(sets, s)
				}
				if p != nil {
					pods = append(pods, p)
				}
			}

			// Running targets (should be found by both Sidecar and Sidecars).
			add(makeSidecarObjects("mtls-start", "10.0.0.1", "c-1", 1, owned, true, false, true, false, true))
			add(makeSidecarObjects("mtls-ready", "10.0.0.2", "c-2", 1, owned, true, true, true, false, true))
			add(makeSidecarObjects("legacy-ready", "10.0.0.3", "c-3", 1, owned, false, true, true, false, true))

			// Non-targets (should NOT be found by either Sidecar or Sidecars).
			add(makeSidecarObjects("scaled-zero", "10.0.0.4", "c-4", 0, owned, true, true, true, false, true))
			add(makeSidecarObjects("no-token", "10.0.0.5", "c-5", 1, owned, true, true, true, false, false))
			add(makeSidecarObjects("terminating", "10.0.0.6", "c-6", 1, owned, true, true, true, true, true))
			add(makeSidecarObjects("no-ip", "", "c-7", 1, owned, true, false, true, false, true))
			add(makeSidecarObjects("init-waiting", "10.0.0.8", "c-8", 1, owned, true, false, false, false, true))
			sNoPod, _ := makeSidecarObjects("no-pod", "10.0.0.9", "c-9", 1, owned, true, true, true, false, true)
			add(sNoPod, nil)
			add(makeSidecarObjects("foreign-agent", "10.0.0.10", "c-10", 1, tc.other, true, true, true, false, true))

			d := newIndexedDriver(tc.agent, sets, pods)

			all, err := d.Sidecars()
			if err != nil {
				t.Fatalf("Sidecars: %v", err)
			}
			byID := make(map[string]worker.SidecarTarget, len(all))
			for _, tgt := range all {
				byID[tgt.Workspace] = tgt
			}
			if len(byID) != 3 {
				t.Fatalf("Sidecars returned %d targets (%+v), want 3", len(byID), byID)
			}

			probeIDs := []string{
				"mtls-start", "mtls-ready", "legacy-ready",
				"scaled-zero", "no-token", "terminating", "no-ip", "init-waiting", "no-pod", "foreign-agent", "does-not-exist",
			}
			for _, id := range probeIDs {
				got, found, err := d.Sidecar(id)
				if err != nil {
					t.Fatalf("Sidecar(%q) unexpected error: %v", id, err)
				}
				want, wantFound := byID[id]
				if found != wantFound {
					t.Fatalf("Sidecar(%q) found=%v, want %v (got=%+v)", id, found, wantFound, got)
				}
				if found && got != want {
					t.Fatalf("Sidecar(%q) = %+v, want %+v", id, got, want)
				}
			}

			if !byID["mtls-start"].Starting || !byID["mtls-start"].MTLS || byID["mtls-start"].AgentAddress != "10.0.0.1:7071" {
				t.Fatalf("unexpected mtls-start target: %+v", byID["mtls-start"])
			}
			if byID["mtls-ready"].Starting || !byID["mtls-ready"].MTLS {
				t.Fatalf("unexpected mtls-ready target: %+v", byID["mtls-ready"])
			}
			if byID["legacy-ready"].Starting || byID["legacy-ready"].MTLS || byID["legacy-ready"].AgentAddress != "" {
				t.Fatalf("unexpected legacy-ready target: %+v", byID["legacy-ready"])
			}
		})
	}
}

func BenchmarkDriverSidecar5000(b *testing.B) {
	const total = 5000
	agent := Agent{Labels: map[string]string{"app.kubernetes.io/instance": "idekube-agent"}}
	owned := agent.Owned()
	sets := make([]*appsv1.StatefulSet, total)
	pods := make([]*corev1.Pod, total)
	for i := range total {
		id := fmt.Sprintf("ws-%05d", i)
		ip := fmt.Sprintf("10.%d.%d.%d", (i>>16)&255, (i>>8)&255, i&255)
		sets[i], pods[i] = makeSidecarObjects(id, ip, "containerd://"+id, 1, owned, true, true, true, false, true)
	}
	d := newIndexedDriver(agent, sets, pods)

	b.Run("FullScan_Sidecars", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			targets, err := d.Sidecars()
			if err != nil || len(targets) != total {
				b.Fatalf("Sidecars() = (%d, %v), want %d", len(targets), err, total)
			}
		}
	})

	b.Run("SingleLookup_Sidecar", func(b *testing.B) {
		b.ReportAllocs()
		i := 0
		for b.Loop() {
			id := fmt.Sprintf("ws-%05d", i%total)
			i++
			tgt, ok, err := d.Sidecar(id)
			if err != nil || !ok || tgt.Workspace != id {
				b.Fatalf("Sidecar(%q) = (%+v, %v, %v)", id, tgt, ok, err)
			}
		}
	})
}
