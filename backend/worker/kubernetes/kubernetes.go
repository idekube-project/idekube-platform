// Package kubernetes is how an agent drives the cluster it runs in.
package kubernetes

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync/atomic"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	corev1ac "k8s.io/client-go/applyconfigurations/core/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/worker"
	"github.com/idekube-project/idekube-platform/backend/worker/link"
)

const (
	fieldManager  = "idekube"
	namespaceFile = "/var/run/secrets/kubernetes.io/serviceaccount/namespace"
)

// Waiting reasons that do not resolve by waiting.
var fatal = map[string]bool{
	"ImagePullBackOff":           true,
	"ErrImagePull":               true,
	"InvalidImageName":           true,
	"CrashLoopBackOff":           true,
	"CreateContainerConfigError": true,
	"RunContainerError":          true,
}

type Driver struct {
	client    kubernetes.Interface
	namespace string
	// Where the sidecars of workspaces reach the agent.
	agentURL string
	agent    Agent
	// Tries a connection; tests replace it.
	dial   func(ctx context.Context, address string) error
	config atomic.Pointer[worker.Config]
	views  atomic.Pointer[views]
	// The worker served, once the control plane said.
	worker atomic.Pointer[string]
}

// Connect uses the in-cluster service account, or else the kubeconfig.
func Connect(namespace, agentURL string, agent Agent) (*Driver, error) {
	cfg, err := rest.InClusterConfig()
	if errors.Is(err, rest.ErrNotInCluster) {
		cfg, err = clientcmd.NewNonInteractiveDeferredLoadingClientConfig(
			clientcmd.NewDefaultClientConfigLoadingRules(), &clientcmd.ConfigOverrides{}).ClientConfig()
	}
	if err != nil {
		return nil, err
	}
	client, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return nil, err
	}
	return WithClient(client, namespace, agentURL, agent), nil
}

// WithClient uses a given client, e.g. a fake one, in namespace.
func WithClient(client kubernetes.Interface, namespace, agentURL string, agent Agent) *Driver {
	return &Driver{client: client, namespace: namespace, agentURL: agentURL, agent: agent, dial: dial}
}

// Namespace is the given one, or else the namespace the agent runs in.
func Namespace(given string) string {
	if given != "" {
		return given
	}
	if raw, err := os.ReadFile(namespaceFile); err == nil {
		return strings.TrimSpace(string(raw))
	}
	return "default"
}

func (d *Driver) Configure(cfg worker.Config) {
	d.config.Store(&cfg)
}

func (d *Driver) settings() worker.Config {
	if cfg := d.config.Load(); cfg != nil {
		return *cfg
	}
	return worker.DefaultConfig()
}

// rejected tells that the cluster refused the object itself; repeating the
// request will not help.
func rejected(err error) bool {
	return apierrors.IsBadRequest(err) || apierrors.IsForbidden(err) || apierrors.IsInvalid(err)
}

func ignoreNotFound(err error) error {
	if apierrors.IsNotFound(err) {
		return nil
	}
	return err
}

var applyOptions = metav1.ApplyOptions{FieldManager: fieldManager, Force: true}

// Apply makes the cluster hold what a resource of the kind needs.
func (d *Driver) Apply(ctx context.Context, apply *workerv1.Apply) (*workerv1.Observation, error) {
	switch spec := apply.GetSpec().(type) {
	case *workerv1.Apply_Workspace:
		return d.ApplyWorkspace(ctx, spec.Workspace, apply.Generation)
	case *workerv1.Apply_Volume:
		return d.ApplyVolume(ctx, spec.Volume, apply.Generation)
	}
	return nil, fmt.Errorf("%w resource %T", link.ErrUnsupported, apply.GetSpec())
}

// Delete removes what the cluster holds for a resource.
func (d *Driver) Delete(ctx context.Context, object *workerv1.Object) (*workerv1.Observation, error) {
	switch object.Kind {
	case worker.Workspace:
		return d.DeleteWorkspace(ctx, object.Id)
	case worker.Volume:
		return d.DeleteVolume(ctx, object.Id)
	}
	return nil, fmt.Errorf("%w resource of kind %q", link.ErrUnsupported, object.Kind)
}

// Kinds are the kinds of resources the driver applies.
func (d *Driver) Kinds() []string { return []string{worker.Workspace, worker.Volume} }

// Identify tells the driver which worker it serves, as the control plane
// said: the objects it makes carry it.
func (d *Driver) Identify(worker string) { d.worker.Store(&worker) }

// stamp is what a resource's objects carry besides what they are built
// from: the worker, and the generation of the row they were applied from.
func (d *Driver) stamp(generation uint64) (labels, annotations map[string]string) {
	labels = map[string]string{}
	if w := d.worker.Load(); w != nil && *w != "" {
		labels[WorkerLabel] = *w
	}
	return labels, map[string]string{GenerationAnnotation: strconv.FormatUint(generation, 10)}
}

// ApplyWorkspace runs a workspace, or for a stopped one removes everything
// but its volumes, so that the cluster only holds objects for what runs.
func (d *Driver) ApplyWorkspace(ctx context.Context, spec *workerv1.WorkspaceSpec, generation uint64) (*workerv1.Observation, error) {
	client, ns := d.client, d.namespace
	if !spec.Running {
		gone, err := teardown(ctx, client, ns, spec.Id)
		if err != nil || !gone {
			return worker.Seen(workerv1.Phase_PHASE_PENDING, ""), err
		}
		return worker.Seen(workerv1.Phase_PHASE_STOPPED, ""), nil
	}
	objects, err := BuildWorkspace(spec, d.settings(), ns, d.agentURL, d.agent.Owned())
	if err == nil {
		objects.NetworkPolicy, err = BuildNetworkPolicy(spec, ns, d.agent)
	}
	if unoffered, ok := errors.AsType[Unoffered](err); ok {
		return worker.Seen(workerv1.Phase_PHASE_FAILED, unoffered.Error()), nil
	}
	stamped, annotations := d.stamp(generation)
	objects.Deployment.WithLabels(stamped).WithAnnotations(annotations)
	if objects.NetworkPolicy != nil {
		objects.NetworkPolicy.WithLabels(stamped)
	}
	// The policy comes first: the pod never runs without it.
	if objects.NetworkPolicy == nil {
		err = d.unrestrict(ctx, spec.Id)
	} else {
		_, err = client.NetworkingV1().NetworkPolicies(ns).Apply(ctx, objects.NetworkPolicy, applyOptions)
	}
	if rejected(err) {
		return worker.Seen(workerv1.Phase_PHASE_FAILED, err.Error()), nil
	}
	if err != nil {
		return nil, err
	}
	deployment := d.applied(spec.Id, objects.Deployment.Annotations[SpecAnnotation], annotations[GenerationAnnotation])
	if deployment == nil {
		deployment, err = client.AppsV1().Deployments(ns).Apply(ctx, objects.Deployment, applyOptions)
		if rejected(err) {
			return worker.Seen(workerv1.Phase_PHASE_FAILED, err.Error()), nil
		}
		if err != nil {
			return nil, err
		}
	}
	pods, err := d.pods(ctx, spec.Id)
	if err != nil {
		return nil, err
	}
	return workspaceState(deployment, pods), nil
}

// workspaceState is how a running workspace fares, from its Deployment and pods.
func workspaceState(deployment *appsv1.Deployment, pods []*corev1.Pod) *workerv1.Observation {
	status := deployment.Status
	if status.ObservedGeneration >= deployment.Generation && status.UpdatedReplicas >= 1 && status.ReadyReplicas >= 1 {
		return worker.Seen(workerv1.Phase_PHASE_READY, "")
	}
	for _, pod := range pods {
		if seen := PodState(pod); seen != nil {
			return seen
		}
	}
	return worker.Seen(workerv1.Phase_PHASE_PENDING, "")
}

// applied is a workspace's Deployment as the informers know it, if it was
// applied from the same spec and generation. Its pods are then left alone:
// what changed since, the worker's settings or the agent itself, waits for
// the workspace's next start rather than restarting it.
func (d *Driver) applied(id, digest, generation string) *appsv1.Deployment {
	v := d.views.Load()
	if v == nil {
		return nil
	}
	deployment, err := v.deployments.Deployments(d.namespace).Get(WorkspaceName(id))
	if err != nil || deployment.Annotations[SpecAnnotation] != digest || deployment.Annotations[GenerationAnnotation] != generation {
		return nil
	}
	return deployment
}

// pods are a workspace's pods, from the informers when they run.
func (d *Driver) pods(ctx context.Context, id string) ([]*corev1.Pod, error) {
	selector := labels.SelectorFromSet(labels.Set{WorkspaceLabel: id})
	if v := d.views.Load(); v != nil {
		return v.pods.Pods(d.namespace).List(selector)
	}
	listed, err := d.client.CoreV1().Pods(d.namespace).List(ctx, metav1.ListOptions{LabelSelector: selector.String()})
	if err != nil {
		return nil, err
	}
	pods := make([]*corev1.Pod, len(listed.Items))
	for i := range listed.Items {
		pods[i] = &listed.Items[i]
	}
	return pods, nil
}

// PodState explains why a pod is not running, when the reason is worth reporting.
func PodState(pod *corev1.Pod) *workerv1.Observation {
	for _, container := range pod.Status.ContainerStatuses {
		if waiting := container.State.Waiting; waiting != nil && fatal[waiting.Reason] {
			return worker.Seen(workerv1.Phase_PHASE_FAILED, waiting.Reason+": "+waiting.Message)
		}
	}
	for _, condition := range pod.Status.Conditions {
		if condition.Type == corev1.PodScheduled && condition.Status == corev1.ConditionFalse {
			return worker.Seen(workerv1.Phase_PHASE_PENDING, condition.Reason+": "+condition.Message)
		}
	}
	return nil
}

func (d *Driver) DeleteWorkspace(ctx context.Context, id string) (*workerv1.Observation, error) {
	gone, err := teardown(ctx, d.client, d.namespace, id)
	if err != nil || !gone {
		return worker.Seen(workerv1.Phase_PHASE_PENDING, ""), err
	}
	return worker.Seen(workerv1.Phase_PHASE_ABSENT, ""), nil
}

// teardown deletes the objects a workspace runs as; it reports whether they
// and the workspace's pods are gone. Volumes are separate and stay.
func teardown(ctx context.Context, client kubernetes.Interface, ns, id string) (bool, error) {
	name := WorkspaceName(id)
	if err := ignoreNotFound(client.AppsV1().Deployments(ns).Delete(ctx, name, metav1.DeleteOptions{})); err != nil {
		return false, err
	}
	pods, err := client.CoreV1().Pods(ns).List(ctx, metav1.ListOptions{
		LabelSelector: fmt.Sprintf("%s=%s", WorkspaceLabel, id),
	})
	if err != nil {
		return false, err
	}
	_, err = client.AppsV1().Deployments(ns).Get(ctx, name, metav1.GetOptions{})
	if err := ignoreNotFound(err); err != nil {
		return false, err
	}
	if len(pods.Items) > 0 || err == nil {
		return false, nil
	}
	// Only once no pod is left that it restricts.
	return true, ignoreNotFound(client.NetworkingV1().NetworkPolicies(ns).Delete(ctx, name, metav1.DeleteOptions{}))
}

func (d *Driver) ApplyVolume(ctx context.Context, spec *workerv1.VolumeSpec, generation uint64) (*workerv1.Observation, error) {
	client, ns := d.client, d.namespace
	desired, err := BuildVolume(spec, d.settings(), ns, d.agent.Owned())
	if unoffered, ok := errors.AsType[Unoffered](err); ok {
		return worker.Seen(workerv1.Phase_PHASE_FAILED, unoffered.Error()), nil
	}
	stamped, annotations := d.stamp(generation)
	desired.WithLabels(stamped).WithAnnotations(annotations)
	claims := client.CoreV1().PersistentVolumeClaims(ns)
	live, err := claims.Get(ctx, VolumeName(spec.Id), metav1.GetOptions{})
	switch {
	case err == nil:
		keepImmutable(desired, live)
	case !apierrors.IsNotFound(err):
		return nil, err
	}
	claim, err := claims.Apply(ctx, desired, applyOptions)
	if rejected(err) {
		return worker.Seen(workerv1.Phase_PHASE_FAILED, err.Error()), nil
	}
	if err != nil {
		return nil, err
	}
	return claimState(claim), nil
}

// claimState is how a volume fares, from its claim.
func claimState(claim *corev1.PersistentVolumeClaim) *workerv1.Observation {
	switch claim.Status.Phase {
	case corev1.ClaimLost:
		return worker.Seen(workerv1.Phase_PHASE_FAILED, "the underlying volume was lost")
	case corev1.ClaimBound:
		return worker.Seen(workerv1.Phase_PHASE_READY, "")
	}
	return worker.Seen(workerv1.Phase_PHASE_PENDING, "")
}

// keepImmutable carries what a claim cannot change once made from the live
// claim into the desired one: a class whose storage class changed applies to
// claims made from then on, and an existing claim only grows.
func keepImmutable(desired *corev1ac.PersistentVolumeClaimApplyConfiguration, live *corev1.PersistentVolumeClaim) {
	desired.Spec.AccessModes = live.Spec.AccessModes
	desired.Spec.StorageClassName = live.Spec.StorageClassName
}

func (d *Driver) DeleteVolume(ctx context.Context, id string) (*workerv1.Observation, error) {
	claims := d.client.CoreV1().PersistentVolumeClaims(d.namespace)
	if err := ignoreNotFound(claims.Delete(ctx, VolumeName(id), metav1.DeleteOptions{})); err != nil {
		return nil, err
	}
	// The protection finalizer holds the claim while a pod still uses it.
	_, err := claims.Get(ctx, VolumeName(id), metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return worker.Seen(workerv1.Phase_PHASE_ABSENT, ""), nil
	}
	if err != nil {
		return nil, err
	}
	return worker.Seen(workerv1.Phase_PHASE_PENDING, ""), nil
}
