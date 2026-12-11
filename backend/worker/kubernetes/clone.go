package kubernetes

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	batchv1ac "k8s.io/client-go/applyconfigurations/batch/v1"
	corev1ac "k8s.io/client-go/applyconfigurations/core/v1"
	metav1ac "k8s.io/client-go/applyconfigurations/meta/v1"

	"github.com/idekube-project/idekube-platform/backend/core/logging"
	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/worker"
)

// A volume cloned from another is filled by a job that mounts both and has
// the sidecar's image copy one into the other. Once it is done the claim is
// marked so, and the job goes: the clone is a volume like any other.

const (
	// Marks a claim a clone filled.
	ClonedAnnotation = "idekube.io/cloned"
	// Hard execution deadline for clone and transfer jobs (6h) so stuck jobs
	// never pin PVCs indefinitely.
	jobActiveDeadline int64 = 21600
)

func cloneJobName(id string) string { return "clone-" + id }

// cloneJob copies the claim fromClaim into the claim of id.
func cloneJob(id, fromClaim, namespace string, cfg worker.Config, labels map[string]string, owner *corev1.PersistentVolumeClaim) *batchv1ac.JobApplyConfiguration {
	container := corev1ac.Container().
		WithName("copy").
		WithImage(Mirrored(cfg.Sidecar.Image, cfg.RegistryMirrors)).
		WithImagePullPolicy(corev1.PullPolicy(cfg.ImagePullPolicy)).
		WithArgs("copy", "/from", "/to").
		WithVolumeMounts(
			corev1ac.VolumeMount().WithName("from").WithMountPath("/from").WithReadOnly(true),
			corev1ac.VolumeMount().WithName("to").WithMountPath("/to"),
		).
		WithResources(corev1ac.ResourceRequirements().
			WithRequests(corev1.ResourceList{corev1.ResourceCPU: quantity("%dm", 10), corev1.ResourceMemory: quantity("%dMi", 16)}).
			WithLimits(corev1.ResourceList{corev1.ResourceCPU: quantity("%dm", 500), corev1.ResourceMemory: quantity("%dMi", 128)})).
		WithSecurityContext(corev1ac.SecurityContext().
			WithAllowPrivilegeEscalation(false).
			WithReadOnlyRootFilesystem(true).
			WithRunAsNonRoot(true).
			WithRunAsUser(cfg.Sidecar.RunAsUser).
			WithCapabilities(corev1ac.Capabilities().WithDrop("ALL")).
			WithSeccompProfile(corev1ac.SeccompProfile().WithType(corev1.SeccompProfileTypeRuntimeDefault)))
	pod := corev1ac.PodSpec().
		WithRestartPolicy(corev1.RestartPolicyNever).
		WithEnableServiceLinks(false).
		WithAutomountServiceAccountToken(false).
		WithNodeSelector(cfg.NodeSelector).
		WithSecurityContext(corev1ac.PodSecurityContext().WithFSGroup(cfg.Sidecar.RunAsUser)).
		WithContainers(container).
		WithVolumes(
			corev1ac.Volume().WithName("from").WithPersistentVolumeClaim(
				corev1ac.PersistentVolumeClaimVolumeSource().WithClaimName(fromClaim).WithReadOnly(true)),
			corev1ac.Volume().WithName("to").WithPersistentVolumeClaim(
				corev1ac.PersistentVolumeClaimVolumeSource().WithClaimName(VolumeName(id))),
		)
	for _, secret := range cfg.ImagePullSecrets {
		pod.WithImagePullSecrets(corev1ac.LocalObjectReference().WithName(secret))
	}
	return batchv1ac.Job(cloneJobName(id), namespace).
		WithLabels(labels).
		// Deleting the claim deletes the job that fills it.
		WithOwnerReferences(metav1ac.OwnerReference().
			WithAPIVersion("v1").WithKind("PersistentVolumeClaim").
			WithName(owner.Name).WithUID(owner.UID).WithBlockOwnerDeletion(true)).
		WithSpec(batchv1ac.JobSpec().
			WithBackoffLimit(3).
			WithActiveDeadlineSeconds(jobActiveDeadline).
			WithTemplate(corev1ac.PodTemplateSpec().WithLabels(labels).WithSpec(pod)))
}

// cloneState is the explicit phase of a volume clone job.
type cloneState uint8

const (
	cloneNotNeeded cloneState = iota
	cloneWaitingConfig
	cloneCreateJob
	cloneSucceeded
	cloneFailed
	cloneRunning
)

func classifyClone(spec *workerv1.VolumeSpec, claim *corev1.PersistentVolumeClaim, job *batchv1.Job, sidecarImage string) cloneState {
	if spec.CloneOf == "" || claim.Annotations[ClonedAnnotation] == "true" {
		return cloneNotNeeded
	}
	if sidecarImage == "" {
		return cloneWaitingConfig
	}
	if job == nil {
		return cloneCreateJob
	}
	if job.Status.Succeeded > 0 {
		return cloneSucceeded
	}
	if slices.ContainsFunc(job.Status.Conditions, func(c batchv1.JobCondition) bool {
		return c.Type == batchv1.JobFailed && c.Status == corev1.ConditionTrue
	}) {
		return cloneFailed
	}
	return cloneRunning
}

// fill has the claim of a volume cloned from another filled, and says how
// that goes: nil once it is.
func (d *Driver) fill(ctx context.Context, spec *workerv1.VolumeSpec, claim *corev1.PersistentVolumeClaim) (*workerv1.Observation, error) {
	if spec.CloneOf == "" || claim.Annotations[ClonedAnnotation] == "true" {
		return nil, nil
	}
	if spec.CloneOfClaim != "" {
		if err := worker.ValidateClaimName(spec.CloneOfClaim); err != nil {
			return worker.Seen(workerv1.Phase_PHASE_FAILED, err.Error()), nil
		}
	}
	sourceClaim := cmp.Or(spec.CloneOfClaim, VolumeName(spec.CloneOf))
	client, ns := d.client, d.namespace
	cfg := d.settings()
	if cfg.Sidecar.Image == "" {
		return worker.Seen(workerv1.Phase_PHASE_PENDING, "initializing storage"), nil
	}
	if _, err := client.CoreV1().PersistentVolumeClaims(ns).Get(ctx, sourceClaim, metav1.GetOptions{}); apierrors.IsNotFound(err) {
		return worker.Seen(workerv1.Phase_PHASE_FAILED, "the volume it is cloned from is gone"), nil
	} else if err != nil {
		return nil, err
	}
	jobs := client.BatchV1().Jobs(ns)
	var job *batchv1.Job
	got, err := jobs.Get(ctx, cloneJobName(spec.Id), metav1.GetOptions{})
	if err == nil {
		job = got
	} else if !apierrors.IsNotFound(err) {
		return nil, err
	}

	switch classifyClone(spec, claim, job, cfg.Sidecar.Image) {
	case cloneNotNeeded:
		return nil, nil
	case cloneWaitingConfig:
		return worker.Seen(workerv1.Phase_PHASE_PENDING, "initializing storage"), nil
	case cloneCreateJob:
		labels := map[string]string{VolumeLabel: spec.Id}
		maps.Copy(labels, d.agent.Owned())
		if w := d.worker.Load(); w != nil && *w != "" {
			labels[WorkerLabel] = *w
		}
		if _, err := jobs.Apply(ctx, cloneJob(spec.Id, sourceClaim, ns, cfg, labels, claim), applyOptions); err != nil {
			return nil, err
		}
		return worker.Seen(workerv1.Phase_PHASE_PENDING, "copying data from source volume"), nil
	case cloneSucceeded:
		patch := fmt.Sprintf(`{"metadata":{"annotations":{%q:"true"}}}`, ClonedAnnotation)
		if _, err := client.CoreV1().PersistentVolumeClaims(ns).Patch(ctx, claim.Name, types.MergePatchType,
			[]byte(patch), metav1.PatchOptions{FieldManager: fieldManager}); err != nil {
			return nil, err
		}
		background := metav1.DeletePropagationBackground
		return nil, ignoreNotFound(jobs.Delete(ctx, job.Name, metav1.DeleteOptions{PropagationPolicy: &background}))
	case cloneFailed:
		logging.For("kubernetes").WarnContext(ctx, "volume clone job failed", "volume", spec.Id, "source", spec.CloneOf, "job", job.Name)
		return worker.Seen(workerv1.Phase_PHASE_FAILED, "copying data from source volume failed; delete the clone and try again"), nil
	default:
		return worker.Seen(workerv1.Phase_PHASE_PENDING, "copying data from source volume"), nil
	}
}
