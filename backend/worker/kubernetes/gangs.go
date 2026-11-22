package kubernetes

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

// Ungate lets the pods of every gang whose members' pods all exist be
// scheduled, so that they start together or, when the cluster has no room
// for all of them, the control plane stops them all. A pod that is going
// away does not count.
func (d *Driver) Ungate(ctx context.Context) error {
	v := d.views.Load()
	if v == nil {
		return errors.New("the cluster is not watched yet")
	}
	pods, err := v.pods.Pods(d.namespace).List(d.owned().Add(exists(GangLabel)))
	if err != nil {
		return err
	}
	gangs := map[string][]*corev1.Pod{}
	for _, pod := range pods {
		if pod.DeletionTimestamp == nil {
			gangs[pod.Labels[GangLabel]] = append(gangs[pod.Labels[GangLabel]], pod)
		}
	}
	var errs []error
	for _, members := range gangs {
		for _, pod := range ungated(members) {
			errs = append(errs, d.release(ctx, pod))
		}
	}
	return errors.Join(errs...)
}

// ungated are the pods of a gang to let go: its gated ones, once there are as
// many pods as it has members. The gated ones are the latest, made as the
// gang is now: those that run may have been made before it grew or shrank.
func ungated(members []*corev1.Pod) []*corev1.Pod {
	waiting := slices.DeleteFunc(slices.Clone(members), func(pod *corev1.Pod) bool { return !gated(pod) })
	size := 0
	for _, pod := range waiting {
		n, err := strconv.Atoi(pod.Annotations[GangSizeAnnotation])
		if err != nil {
			return nil
		}
		size = max(size, n)
	}
	if len(members) < size {
		return nil
	}
	return waiting
}

func gated(pod *corev1.Pod) bool {
	return slices.ContainsFunc(pod.Spec.SchedulingGates, func(g corev1.PodSchedulingGate) bool { return g.Name == GangGate })
}

// release removes the gang's gate from a pod, and no other: the patch fails
// if its gates changed since they were read.
func (d *Driver) release(ctx context.Context, pod *corev1.Pod) error {
	rest := slices.DeleteFunc(slices.Clone(pod.Spec.SchedulingGates), func(g corev1.PodSchedulingGate) bool { return g.Name == GangGate })
	patch, err := json.Marshal([]map[string]any{
		{"op": "test", "path": "/spec/schedulingGates", "value": pod.Spec.SchedulingGates},
		{"op": "replace", "path": "/spec/schedulingGates", "value": rest},
	})
	if err != nil {
		return err
	}
	_, err = d.client.CoreV1().Pods(d.namespace).Patch(ctx, pod.Name, types.JSONPatchType, patch,
		metav1.PatchOptions{FieldManager: fieldManager})
	return ignoreNotFound(err)
}
