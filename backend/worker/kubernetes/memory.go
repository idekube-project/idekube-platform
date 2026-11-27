package kubernetes

import (
	"context"
	"encoding/json"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	"github.com/idekube-project/idekube-platform/backend/worker"
)

// memoryKey is where, in the agent's ConfigMap, its memory is kept.
const memoryKey = "memory"

// Recall reads what the agent kept of the control plane, from the ConfigMap
// the chart made for it; nothing when it kept nothing yet, or has nowhere
// to keep it.
func (d *Driver) Recall(ctx context.Context) (worker.Memory, error) {
	var m worker.Memory
	if d.agent.Memory == "" {
		return m, nil
	}
	held, err := d.client.CoreV1().ConfigMaps(d.agent.Namespace).Get(ctx, d.agent.Memory, metav1.GetOptions{})
	if err != nil {
		return m, ignoreNotFound(err)
	}
	if held.Data[memoryKey] != "" {
		if err := json.Unmarshal([]byte(held.Data[memoryKey]), &m); err != nil {
			return m, err
		}
	}
	m.Version = held.ResourceVersion
	return m, nil
}

// Remember keeps m in the agent's ConfigMap, where it outlives the agent.
// When m.Version is set from Recall, it includes metadata.resourceVersion in
// the patch so concurrent writes fail with worker.ErrMemoryConflict instead
// of clobbering another agent's update.
func (d *Driver) Remember(ctx context.Context, m worker.Memory) error {
	if d.agent.Memory == "" {
		return nil
	}
	raw, err := json.Marshal(m)
	if err != nil {
		return err
	}
	body := map[string]any{"data": map[string]string{memoryKey: string(raw)}}
	if m.Version != "" {
		body["metadata"] = map[string]any{"resourceVersion": m.Version}
	}
	patch, err := json.Marshal(body)
	if err != nil {
		return err
	}
	_, err = d.client.CoreV1().ConfigMaps(d.agent.Namespace).Patch(ctx, d.agent.Memory, types.MergePatchType, patch,
		metav1.PatchOptions{FieldManager: fieldManager})
	if apierrors.IsConflict(err) {
		return worker.ErrMemoryConflict
	}
	return err
}
