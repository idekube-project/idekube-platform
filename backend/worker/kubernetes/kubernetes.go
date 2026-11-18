// Package kubernetes is how an agent drives the cluster it runs in.
package kubernetes

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync/atomic"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/worker"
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
	config    atomic.Pointer[worker.Config]
}

// Connect uses the in-cluster service account, or else the kubeconfig.
func Connect(namespace string) (*Driver, error) {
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
	return WithClient(client, namespace), nil
}

// WithClient uses a given client, e.g. a fake one, in namespace.
func WithClient(client kubernetes.Interface, namespace string) *Driver {
	return &Driver{client: client, namespace: namespace}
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

// ApplyWorkspace runs a workspace, or for a stopped one removes everything
// but its volumes, so that the cluster only holds objects for what runs.
func (d *Driver) ApplyWorkspace(ctx context.Context, spec *workerv1.WorkspaceSpec) (*workerv1.Observation, error) {
	client, ns := d.client, d.namespace
	if !spec.Running {
		gone, err := teardown(ctx, client, ns, spec.Id)
		if err != nil || !gone {
			return worker.Seen(workerv1.Phase_PHASE_PENDING, ""), err
		}
		return worker.Seen(workerv1.Phase_PHASE_STOPPED, ""), nil
	}
	objects, err := BuildWorkspace(spec, d.settings(), ns)
	if unoffered, ok := errors.AsType[Unoffered](err); ok {
		return worker.Seen(workerv1.Phase_PHASE_FAILED, unoffered.Error()), nil
	}
	_, err = client.CoreV1().Secrets(ns).Apply(ctx, objects.Secret, applyOptions)
	var deployment *appsv1.Deployment
	if err == nil {
		deployment, err = client.AppsV1().Deployments(ns).Apply(ctx, objects.Deployment, applyOptions)
	}
	if err == nil {
		_, err = client.CoreV1().Services(ns).Apply(ctx, objects.Service, applyOptions)
	}
	produced := map[string]bool{}
	for _, ingress := range objects.Ingresses {
		if err == nil {
			_, err = client.NetworkingV1().Ingresses(ns).Apply(ctx, ingress, applyOptions)
			produced[*ingress.Name] = true
		}
	}
	if rejected(err) {
		return worker.Seen(workerv1.Phase_PHASE_FAILED, err.Error()), nil
	}
	if err != nil {
		return nil, err
	}
	// Exposure objects the current spec no longer produces.
	name := WorkspaceName(spec.Id)
	for _, ingress := range []string{name, name + "-public"} {
		if !produced[ingress] {
			if err := ignoreNotFound(client.NetworkingV1().Ingresses(ns).Delete(ctx, ingress, metav1.DeleteOptions{})); err != nil {
				return nil, err
			}
		}
	}

	pods, err := client.CoreV1().Pods(ns).List(ctx, metav1.ListOptions{
		LabelSelector: fmt.Sprintf("%s=%s", WorkspaceLabel, spec.Id),
	})
	if err != nil {
		return nil, err
	}
	status := deployment.Status
	if status.ObservedGeneration >= deployment.Generation && status.UpdatedReplicas >= 1 && status.ReadyReplicas >= 1 {
		return worker.Seen(workerv1.Phase_PHASE_READY, ""), nil
	}
	for i := range pods.Items {
		if seen := PodState(&pods.Items[i]); seen != nil {
			return seen, nil
		}
	}
	return worker.Seen(workerv1.Phase_PHASE_PENDING, ""), nil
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
	deletes := []func() error{
		func() error {
			return client.NetworkingV1().Ingresses(ns).Delete(ctx, name+"-public", metav1.DeleteOptions{})
		},
		func() error { return client.NetworkingV1().Ingresses(ns).Delete(ctx, name, metav1.DeleteOptions{}) },
		func() error { return client.CoreV1().Services(ns).Delete(ctx, name, metav1.DeleteOptions{}) },
		func() error { return client.AppsV1().Deployments(ns).Delete(ctx, name, metav1.DeleteOptions{}) },
		func() error { return client.CoreV1().Secrets(ns).Delete(ctx, name, metav1.DeleteOptions{}) },
	}
	for _, del := range deletes {
		if err := ignoreNotFound(del()); err != nil {
			return false, err
		}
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
	return len(pods.Items) == 0 && apierrors.IsNotFound(err), nil
}

func (d *Driver) ApplyVolume(ctx context.Context, spec *workerv1.VolumeSpec) (*workerv1.Observation, error) {
	client, ns := d.client, d.namespace
	desired, err := BuildVolume(spec, d.settings(), ns)
	if unoffered, ok := errors.AsType[Unoffered](err); ok {
		return worker.Seen(workerv1.Phase_PHASE_FAILED, unoffered.Error()), nil
	}
	claim, err := client.CoreV1().PersistentVolumeClaims(ns).Apply(ctx, desired, applyOptions)
	if rejected(err) {
		return worker.Seen(workerv1.Phase_PHASE_FAILED, err.Error()), nil
	}
	if err != nil {
		return nil, err
	}
	switch claim.Status.Phase {
	case corev1.ClaimLost:
		return worker.Seen(workerv1.Phase_PHASE_FAILED, "the underlying volume was lost"), nil
	case corev1.ClaimBound:
		return worker.Seen(workerv1.Phase_PHASE_READY, ""), nil
	}
	return worker.Seen(workerv1.Phase_PHASE_PENDING, ""), nil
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
