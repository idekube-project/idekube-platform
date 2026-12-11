package kubernetes

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	"github.com/idekube-project/idekube-platform/backend/worker"
)

// agentContainer is the agent's container in its Deployment.
const agentContainer = "agent"

// Rollout reads the agents' own Deployment.
func (d *Driver) Rollout(ctx context.Context) (worker.Rollout, error) {
	if d.agent.Deployment == "" {
		return worker.Rollout{}, worker.ErrNoSelfUpgrade
	}
	deployment, err := d.client.AppsV1().Deployments(d.agent.Namespace).Get(ctx, d.agent.Deployment, metav1.GetOptions{})
	if err != nil {
		return worker.Rollout{}, err
	}
	i := slices.IndexFunc(deployment.Spec.Template.Spec.Containers, func(c corev1.Container) bool { return c.Name == agentContainer })
	if i < 0 {
		return worker.Rollout{}, errors.New("the agents' Deployment has no agent container")
	}
	out := worker.Rollout{Image: deployment.Spec.Template.Spec.Containers[i].Image, Status: worker.RolloutProgressing}
	status := deployment.Status
	for _, c := range status.Conditions {
		if c.Type == appsv1.DeploymentProgressing && c.Status == corev1.ConditionFalse && c.Reason == "ProgressDeadlineExceeded" {
			out.Status = worker.RolloutFailed
			return out, nil
		}
	}
	if status.ObservedGeneration >= deployment.Generation && status.UpdatedReplicas == status.Replicas &&
		status.AvailableReplicas == status.Replicas {
		out.Status = worker.RolloutComplete
	}
	return out, nil
}

// RollOut has the agents' Deployment run image: a new agent starts before
// an old one stops, so that the worker's gateway never pauses.
func (d *Driver) RollOut(ctx context.Context, image string) error {
	if d.agent.Deployment == "" {
		return worker.ErrNoSelfUpgrade
	}
	patch, err := json.Marshal(map[string]any{"spec": map[string]any{"template": map[string]any{"spec": map[string]any{
		"containers": []map[string]string{{"name": agentContainer, "image": image}},
	}}}})
	if err != nil {
		return err
	}
	_, err = d.client.AppsV1().Deployments(d.agent.Namespace).Patch(ctx, d.agent.Deployment, types.StrategicMergePatchType, patch,
		metav1.PatchOptions{FieldManager: fieldManager})
	return err
}
