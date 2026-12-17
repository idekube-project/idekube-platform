package kubernetes

import (
	"fmt"
	"slices"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/worker"
)

// Cluster messages can include credentials or the rejected pod spec. Only
// report known signals, including when several scheduling constraints apply.
func signals(message string, known ...string) string {
	lower := strings.ToLower(message)
	var found []string
	for _, reason := range known {
		if strings.Contains(lower, strings.ToLower(reason)) {
			found = append(found, reason)
		}
	}
	if len(found) == 0 {
		return ""
	}
	return " (" + strings.Join(found, ", ") + ")"
}

func rejectedWorkspace(kind, message string, err error) *workerv1.Observation {
	seen := worker.Seen(workerv1.Phase_PHASE_FAILED, message)
	reason := "BadRequest"
	switch {
	case apierrors.IsForbidden(err):
		reason = "Forbidden"
	case apierrors.IsInvalid(err):
		reason = "Invalid"
	}
	seen.StartupDiagnostic = kind + " " + reason + signals(err.Error(),
		"exceeded quota", "admission webhook", "violates PodSecurity", "immutable")
	return seen
}

func containerDiagnostic(c corev1.ContainerStatus, reason string) string {
	name := c.Name
	if name != "workspace" && name != sidecarDir {
		name = "container"
	}
	detail := name + " " + reason
	if wait := c.State.Waiting; wait != nil {
		detail += signals(wait.Message, "unauthorized", "denied", "not found", "manifest unknown",
			"no matching manifest", "too many requests", "x509", "no such host", "connection refused",
			"i/o timeout", "no space left on device", "subPath", "failed to mount", "read-only file system")
	}
	exit := c.State.Terminated
	if exit == nil {
		exit = c.LastTerminationState.Terminated
	}
	if exit != nil {
		if exit.Reason == "OOMKilled" {
			detail += " OOMKilled"
		}
		detail += fmt.Sprintf(" exit=%d", exit.ExitCode)
	}
	if c.RestartCount > 0 {
		detail += fmt.Sprintf(" restarts=%d", c.RestartCount)
	}
	return detail
}

// PodState explains why a pod is not running. Its init containers count,
// including the workspace sidecar.
func PodState(pod *corev1.Pod) *workerv1.Observation {
	containers := slices.Concat(pod.Status.InitContainerStatuses, pod.Status.ContainerStatuses)
	for _, c := range containers {
		if wait := c.State.Waiting; wait != nil && fatal[wait.Reason] {
			seen := worker.Seen(workerv1.Phase_PHASE_FAILED, containerFailureMessage(c.Name, wait.Reason))
			seen.StartupDiagnostic = containerDiagnostic(c, wait.Reason)
			return seen
		}
	}
	for _, condition := range pod.Status.Conditions {
		if condition.Type != corev1.PodScheduled || condition.Status != corev1.ConditionFalse {
			continue
		}
		seen := worker.Seen(workerv1.Phase_PHASE_PENDING, "waiting to be scheduled")
		seen.StartupDiagnostic = "PodScheduled=False"
		switch condition.Reason {
		case corev1.PodReasonSchedulingGated:
			seen.Message = "waiting for the other members of its group"
			seen.StartupDiagnostic = "SchedulingGated"
		case corev1.PodReasonUnschedulable:
			if strings.Contains(condition.Message, "Insufficient ") || strings.Contains(condition.Message, "Too many pods") {
				seen.Message = "waiting for compute capacity"
			}
			seen.StartupDiagnostic = "Unschedulable" + signals(condition.Message,
				"Insufficient cpu", "Insufficient memory", "Insufficient ephemeral-storage",
				"Insufficient nvidia.com/gpu", "Insufficient amd.com/gpu", "Too many pods",
				"untolerated taint", "node affinity", "node selector", "volume node affinity conflict",
				"unbound immediate PersistentVolumeClaims", "persistentvolumeclaim", "not found")
		}
		return seen
	}
	if pod.Status.Reason == "Evicted" {
		return &workerv1.Observation{Phase: workerv1.Phase_PHASE_PENDING, StartupDiagnostic: "Pod Evicted"}
	}
	for _, c := range containers {
		reason := ""
		switch {
		case c.State.Terminated != nil && c.State.Terminated.ExitCode != 0:
			reason = "Terminated"
		case c.State.Waiting != nil:
			reason = "Waiting"
			switch c.State.Waiting.Reason {
			case "ContainerCreating", "PodInitializing":
				reason = c.State.Waiting.Reason
			}
		case c.State.Running != nil && !c.Ready:
			reason = "Ready=False"
		default:
			continue
		}
		return &workerv1.Observation{Phase: workerv1.Phase_PHASE_PENDING, StartupDiagnostic: containerDiagnostic(c, reason)}
	}
	return nil
}
