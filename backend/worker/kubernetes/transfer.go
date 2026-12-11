package kubernetes

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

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

// A volume's contents move to and from the object store in a job that
// mounts its claim and has the sidecar's image stream them, asking the
// agent where each object goes. The job holds a token of its transfer; the
// claim holds its digest, against which the agents check it. Once done, the
// claim is marked so and the job goes.

const (
	// The transfer a claim is moved by, and the digest of its job's token:
	// "<transfer>:<digest>".
	TransferAnnotation = "idekube.io/transfer"
	// The transfer that is done with a claim.
	TransferredAnnotation = "idekube.io/transferred"
	// Marks the job of a transfer.
	TransferLabel = "idekube.io/transfer"
)

func transferJobName(volume string) string { return "transfer-" + volume }

func tokenDigest(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// TransferDigest is the transfer a volume's claim is moved by and the
// digest of the token of its job; empty when none.
func (d *Driver) TransferDigest(volume string) (transfer, digest string) {
	claim := d.claim(VolumeName(volume))
	if claim == nil {
		return "", ""
	}
	transfer, digest, _ = strings.Cut(claim.Annotations[TransferAnnotation], ":")
	return transfer, digest
}

// transferJob moves the contents of the claim of volume as t says.
func transferJob(volume, token, agentURL, namespace string, t *workerv1.Transfer, sizeMB uint64, cfg worker.Config, labels map[string]string,
	owner *corev1.PersistentVolumeClaim,
) *batchv1ac.JobApplyConfiguration {
	direction := "out"
	if t.Direction == workerv1.TransferDirection_TRANSFER_DIRECTION_IN {
		direction = "in"
	}
	env := []*corev1ac.EnvVarApplyConfiguration{
		corev1ac.EnvVar().WithName("IDEKUBE_AGENT").WithValue(agentURL),
		corev1ac.EnvVar().WithName("IDEKUBE_VOLUME").WithValue(volume),
		corev1ac.EnvVar().WithName("IDEKUBE_TRANSFER").WithValue(t.Id),
		corev1ac.EnvVar().WithName("IDEKUBE_TRANSFER_TOKEN").WithValue(token),
	}
	if direction == "in" && sizeMB > 0 {
		env = append(env, corev1ac.EnvVar().WithName("IDEKUBE_VOLUME_MAX_BYTES").WithValue(strconv.FormatUint(sizeMB<<20, 10)))
	}
	container := corev1ac.Container().
		WithName("transfer").
		WithImage(Mirrored(cfg.Sidecar.Image, cfg.RegistryMirrors)).
		WithImagePullPolicy(corev1.PullPolicy(cfg.ImagePullPolicy)).
		WithArgs("transfer", direction, "/data").
		WithEnv(env...).
		WithVolumeMounts(corev1ac.VolumeMount().WithName("data").WithMountPath("/data").WithReadOnly(direction == "out")).
		WithResources(corev1ac.ResourceRequirements().
			WithRequests(corev1.ResourceList{corev1.ResourceCPU: quantity("%dm", 50), corev1.ResourceMemory: quantity("%dMi", 96)}).
			WithLimits(corev1.ResourceList{corev1.ResourceCPU: quantity("%dm", 1000), corev1.ResourceMemory: quantity("%dMi", 384)})).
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
		WithVolumes(corev1ac.Volume().WithName("data").WithPersistentVolumeClaim(
			corev1ac.PersistentVolumeClaimVolumeSource().WithClaimName(VolumeName(volume)).WithReadOnly(direction == "out")))
	for _, secret := range cfg.ImagePullSecrets {
		pod.WithImagePullSecrets(corev1ac.LocalObjectReference().WithName(secret))
	}
	return batchv1ac.Job(transferJobName(volume), namespace).
		WithLabels(labels).
		WithOwnerReferences(metav1ac.OwnerReference().
			WithAPIVersion("v1").WithKind("PersistentVolumeClaim").
			WithName(owner.Name).WithUID(owner.UID).WithBlockOwnerDeletion(true)).
		WithSpec(batchv1ac.JobSpec().
			WithBackoffLimit(2).
			WithActiveDeadlineSeconds(jobActiveDeadline).
			WithTemplate(corev1ac.PodTemplateSpec().WithLabels(labels).WithSpec(pod)))
}

// transferState is the explicit phase of a volume's transfer job.
type transferState uint8

const (
	transferNone transferState = iota
	transferCleanCancelled
	transferCleanStale
	transferCleanupDone
	transferWaitingConfig
	transferCreateJob
	transferMarkDone
	transferFailed
	transferRunning
)

func classifyTransfer(t *workerv1.Transfer, claim *corev1.PersistentVolumeClaim, job *batchv1.Job, sidecarImage string) transferState {
	if t == nil {
		if claim.Annotations[TransferAnnotation] == "" {
			return transferNone
		}
		return transferCleanCancelled
	}
	if job != nil && job.Labels[TransferLabel] != t.Id {
		return transferCleanStale
	}
	if claim.Annotations[TransferredAnnotation] == t.Id {
		return transferCleanupDone
	}
	if sidecarImage == "" {
		return transferWaitingConfig
	}
	if job == nil {
		return transferCreateJob
	}
	if job.Status.Succeeded > 0 {
		return transferMarkDone
	}
	if slices.ContainsFunc(job.Status.Conditions, func(c batchv1.JobCondition) bool {
		return c.Type == batchv1.JobFailed && c.Status == corev1.ConditionTrue
	}) {
		return transferFailed
	}
	return transferRunning
}

// move has the claim of a volume moved as its spec's transfer says, and says
// how that goes: nil once done or when no transfer is requested so ApplyVolume
// uniformly evaluates claimState (including CapacityMb and resize checks).
func (d *Driver) move(ctx context.Context, spec *workerv1.VolumeSpec, claim *corev1.PersistentVolumeClaim) (*workerv1.Observation, error) {
	client, ns := d.client, d.namespace
	jobs := client.BatchV1().Jobs(ns)
	background := metav1.DeletePropagationBackground
	t := spec.Transfer
	clearTransfer := func() error {
		if claim.Annotations[TransferAnnotation] == "" {
			return nil
		}
		patch := fmt.Sprintf(`{"metadata":{"annotations":{%q:null}}}`, TransferAnnotation)
		_, err := client.CoreV1().PersistentVolumeClaims(ns).Patch(ctx, claim.Name, types.MergePatchType,
			[]byte(patch), metav1.PatchOptions{FieldManager: fieldManager})
		return err
	}
	var job *batchv1.Job
	if t != nil {
		got, err := jobs.Get(ctx, transferJobName(spec.Id), metav1.GetOptions{})
		if err == nil {
			job = got
		} else if !apierrors.IsNotFound(err) {
			return nil, err
		}
	}
	moving := "archiving"
	if t != nil && t.Direction == workerv1.TransferDirection_TRANSFER_DIRECTION_IN {
		moving = "restoring"
	}
	cfg := d.settings()
	annotate := func(key, value string) error {
		patch := fmt.Sprintf(`{"metadata":{"annotations":{%q:%q}}}`, key, value)
		_, err := client.CoreV1().PersistentVolumeClaims(ns).Patch(ctx, claim.Name, types.MergePatchType,
			[]byte(patch), metav1.PatchOptions{FieldManager: fieldManager})
		return err
	}

	switch classifyTransfer(t, claim, job, cfg.Sidecar.Image) {
	case transferNone:
		return nil, nil
	case transferCleanCancelled:
		if err := ignoreNotFound(jobs.Delete(ctx, transferJobName(spec.Id), metav1.DeleteOptions{PropagationPolicy: &background})); err != nil {
			return nil, err
		}
		return nil, clearTransfer()
	case transferCleanStale:
		// Wait for Kubernetes to finish deleting the superseded job before applying a new one.
		if err := ignoreNotFound(jobs.Delete(ctx, job.Name, metav1.DeleteOptions{PropagationPolicy: &background})); err != nil {
			return nil, err
		}
		return worker.Seen(workerv1.Phase_PHASE_PENDING, moving), nil
	case transferCleanupDone:
		if job != nil {
			if err := ignoreNotFound(jobs.Delete(ctx, job.Name, metav1.DeleteOptions{PropagationPolicy: &background})); err != nil {
				return nil, err
			}
		}
		return nil, clearTransfer()
	case transferWaitingConfig:
		return worker.Seen(workerv1.Phase_PHASE_PENDING, "initializing storage"), nil
	case transferCreateJob:
		// A token of its own, which only this job holds; the claim keeps
		// its digest for the agents to check it against.
		token := rand.Text()
		if err := annotate(TransferAnnotation, t.Id+":"+tokenDigest(token)); err != nil {
			return nil, err
		}
		labels := map[string]string{VolumeLabel: spec.Id, TransferLabel: t.Id}
		maps.Copy(labels, d.agent.Owned())
		if w := d.worker.Load(); w != nil && *w != "" {
			labels[WorkerLabel] = *w
		}
		if _, err := jobs.Apply(ctx, transferJob(spec.Id, token, d.agentURL, ns, t, spec.SizeMb, cfg, labels, claim), applyOptions); err != nil {
			return nil, err
		}
		return worker.Seen(workerv1.Phase_PHASE_PENDING, moving), nil
	case transferMarkDone:
		if err := annotate(TransferredAnnotation, t.Id); err != nil {
			return nil, err
		}
		return worker.Seen(workerv1.Phase_PHASE_PENDING, moving), nil
	case transferFailed:
		logging.For("kubernetes").WarnContext(ctx, "volume transfer job failed", "volume", spec.Id, "job", job.Name, "direction", moving)
		return worker.Seen(workerv1.Phase_PHASE_FAILED, moving+" failed; try again or contact an administrator"), nil
	default:
		return worker.Seen(workerv1.Phase_PHASE_PENDING, moving), nil
	}
}
