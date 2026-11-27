package kubernetes

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"time"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	appsv1ac "k8s.io/client-go/applyconfigurations/apps/v1"
	corev1ac "k8s.io/client-go/applyconfigurations/core/v1"
	metav1ac "k8s.io/client-go/applyconfigurations/meta/v1"
	networkingv1ac "k8s.io/client-go/applyconfigurations/networking/v1"

	"github.com/idekube-project/idekube-platform/backend/core/logging"
	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/worker"
)

const (
	// Labels the objects of a check with the agent that made them.
	checkLabel = "idekube.io/network-check"
	// A check's objects older than this were left by an agent that died.
	checkAbandoned = 15 * time.Minute
)

// How long a check waits: for its pod, for the pod to answer, and for a
// policy to cut it off, which networks take a moment to program.
var checkWaits = struct{ pod, answer, cut, each time.Duration }{3 * time.Minute, 15 * time.Second, 30 * time.Second, time.Second}

// checker is this agent's name for its check's objects: agents of a worker
// check apart.
func checker() string {
	host, _ := os.Hostname()
	sum := sha256.Sum256([]byte(host))
	return "idekube-netcheck-" + hex.EncodeToString(sum[:4])
}

// CheckNetwork tries whether the cluster enforces NetworkPolicy: a pod the
// agent reaches is given a policy that admits nothing, which cuts it off or
// does not.
func (d *Driver) CheckNetwork(ctx context.Context) *workerv1.NetworkPolicyCheck {
	out := &workerv1.NetworkPolicyCheck{State: worker.NetworkUnknown, CheckedAt: time.Now().Unix()}
	state, err := d.checkNetwork(ctx)
	if err != nil {
		out.Message = err.Error()
		return out
	}
	out.State = state
	return out
}

func (d *Driver) checkNetwork(ctx context.Context) (string, error) {
	cfg := d.settings()
	if cfg.Sidecar.Image == "" {
		return "", errors.New("worker configuration is not ready yet")
	}
	client, ns, name := d.client, d.namespace, checker()
	if err := d.abandoned(ctx); err != nil {
		logging.For("kubernetes").WarnContext(ctx, "cleaning up stale network isolation probes failed", "namespace", ns, "error", err)
		return "", errors.New("network isolation probe could not be started")
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		_ = client.NetworkingV1().NetworkPolicies(ns).Delete(ctx, name, metav1.DeleteOptions{})
		_ = client.AppsV1().Deployments(ns).Delete(ctx, name, metav1.DeleteOptions{})
	}()
	if _, err := client.AppsV1().Deployments(ns).Apply(ctx, checkDeployment(name, ns, cfg, d.checkLabels(name)), applyOptions); err != nil {
		logging.For("kubernetes").WarnContext(ctx, "applying network isolation probe failed", "namespace", ns, "name", name, "error", err)
		return "", errors.New("network isolation probe could not be started")
	}
	address, err := d.checkPod(ctx, name)
	if err != nil {
		return "", err
	}
	answers := func() bool { return d.dial(ctx, address) == nil }
	if !d.within(ctx, checkWaits.answer, answers) {
		if ctx.Err() != nil {
			return "", errors.New("network isolation check was interrupted")
		}
		logging.For("kubernetes").WarnContext(ctx, "network isolation probe could not be reached", "namespace", ns, "address", address)
		return "", errors.New("network isolation probe could not be reached")
	}
	isolated := networkingv1ac.NetworkPolicy(name, ns).WithLabels(d.checkLabels(name)).
		WithSpec(networkingv1ac.NetworkPolicySpec().
			WithPodSelector(metav1ac.LabelSelector().WithMatchLabels(map[string]string{checkLabel: name})).
			WithPolicyTypes(networkingv1.PolicyTypeIngress))
	if _, err := client.NetworkingV1().NetworkPolicies(ns).Apply(ctx, isolated, applyOptions); err != nil {
		logging.For("kubernetes").WarnContext(ctx, "applying network isolation test policy failed", "namespace", ns, "name", name, "error", err)
		return "", errors.New("network isolation policy could not be applied")
	}
	cut := d.within(ctx, checkWaits.cut, func() bool { return !answers() })
	switch {
	case ctx.Err() != nil:
		return "", errors.New("network isolation check was interrupted")
	case cut:
		return worker.NetworkEnforced, nil
	}
	return worker.NetworkUnenforced, nil
}

// within tells whether ok comes true, tried every second for how long.
func (d *Driver) within(ctx context.Context, how time.Duration, ok func() bool) bool {
	deadline := time.Now().Add(how)
	for !ok() {
		if time.Now().After(deadline) {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(checkWaits.each):
		}
	}
	return true
}

func dial(ctx context.Context, address string) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	conn, err := new(net.Dialer).DialContext(ctx, "tcp", address)
	if err == nil {
		_ = conn.Close()
	}
	return err
}

func (d *Driver) checkLabels(name string) map[string]string {
	labels := d.agent.Owned()
	labels[checkLabel] = name
	return labels
}

// checkDeployment runs the sidecar's image, which the namespace pulls for
// every workspace, as a pod that only accepts connections.
func checkDeployment(name, namespace string, cfg worker.Config, labels map[string]string) *appsv1ac.DeploymentApplyConfiguration {
	selector := map[string]string{checkLabel: name}
	container := corev1ac.Container().
		WithName("probe").
		WithImage(Mirrored(cfg.Sidecar.Image, cfg.RegistryMirrors)).
		WithImagePullPolicy(corev1.PullPolicy(cfg.ImagePullPolicy)).
		WithArgs("probe").
		WithPorts(corev1ac.ContainerPort().WithName("probe").WithContainerPort(worker.ProbePort)).
		WithReadinessProbe(corev1ac.Probe().WithPeriodSeconds(2).
			WithTCPSocket(corev1ac.TCPSocketAction().WithPort(intstr.FromString("probe")))).
		WithResources(corev1ac.ResourceRequirements().
			WithRequests(corev1.ResourceList{corev1.ResourceCPU: quantity("%dm", 1), corev1.ResourceMemory: quantity("%dMi", 8)}).
			WithLimits(corev1.ResourceList{corev1.ResourceCPU: quantity("%dm", 50), corev1.ResourceMemory: quantity("%dMi", 32)})).
		WithSecurityContext(corev1ac.SecurityContext().
			WithAllowPrivilegeEscalation(false).
			WithReadOnlyRootFilesystem(true).
			WithRunAsNonRoot(true).
			WithRunAsUser(cfg.Sidecar.RunAsUser).
			WithCapabilities(corev1ac.Capabilities().WithDrop("ALL")).
			WithSeccompProfile(corev1ac.SeccompProfile().WithType(corev1.SeccompProfileTypeRuntimeDefault)))
	pod := corev1ac.PodSpec().
		WithEnableServiceLinks(false).
		WithAutomountServiceAccountToken(false).
		WithNodeSelector(cfg.NodeSelector).
		WithContainers(container)
	for _, secret := range cfg.ImagePullSecrets {
		pod.WithImagePullSecrets(corev1ac.LocalObjectReference().WithName(secret))
	}
	return appsv1ac.Deployment(name, namespace).
		WithLabels(labels).
		WithSpec(appsv1ac.DeploymentSpec().
			WithReplicas(1).
			WithSelector(metav1ac.LabelSelector().WithMatchLabels(selector)).
			WithTemplate(corev1ac.PodTemplateSpec().WithLabels(labels).WithSpec(pod)))
}

// checkPod waits for the check's pod to be ready, and gives its address.
func (d *Driver) checkPod(ctx context.Context, name string) (string, error) {
	deadline := time.Now().Add(checkWaits.pod)
	for {
		pods, err := d.client.CoreV1().Pods(d.namespace).List(ctx, metav1.ListOptions{LabelSelector: checkLabel + "=" + name})
		if err != nil {
			logging.For("kubernetes").WarnContext(ctx, "listing network isolation probe pods failed", "namespace", d.namespace, "error", err)
			return "", errors.New("network isolation probe failed")
		}
		for i := range pods.Items {
			pod := &pods.Items[i]
			if pod.DeletionTimestamp == nil && pod.Status.PodIP != "" && podReady(pod) {
				return net.JoinHostPort(pod.Status.PodIP, strconv.Itoa(worker.ProbePort)), nil
			}
			if seen := PodState(pod); seen != nil && seen.Phase == workerv1.Phase_PHASE_FAILED {
				container, reason, detail, _ := podFailureDetail(pod)
				logging.For("kubernetes").WarnContext(ctx, "network isolation probe pod failed",
					"namespace", d.namespace, "pod", pod.Name, "container", container, "reason", reason, "detail", detail)
				return "", fmt.Errorf("network isolation probe failed: %s", seen.Message)
			}
		}
		if time.Now().After(deadline) {
			logging.For("kubernetes").WarnContext(ctx, "network isolation probe timed out", "namespace", d.namespace, "name", name, "timeout", checkWaits.pod)
			return "", errors.New("network isolation probe timed out")
		}
		select {
		case <-ctx.Done():
			return "", errors.New("network isolation check was interrupted")
		case <-time.After(checkWaits.each):
		}
	}
}

// abandoned removes the objects of checks whose agents died midway.
func (d *Driver) abandoned(ctx context.Context) error {
	options := metav1.ListOptions{LabelSelector: d.owned().Add(exists(checkLabel)).String()}
	stale := func(m metav1.ObjectMeta) bool { return time.Since(m.CreationTimestamp.Time) > checkAbandoned }
	deployments, err := d.client.AppsV1().Deployments(d.namespace).List(ctx, options)
	if err != nil {
		return err
	}
	for _, o := range deployments.Items {
		if stale(o.ObjectMeta) {
			if err := ignoreNotFound(d.client.AppsV1().Deployments(d.namespace).Delete(ctx, o.Name, metav1.DeleteOptions{})); err != nil {
				return err
			}
		}
	}
	policies, err := d.client.NetworkingV1().NetworkPolicies(d.namespace).List(ctx, options)
	if err != nil {
		return err
	}
	for _, o := range policies.Items {
		if stale(o.ObjectMeta) {
			if err := ignoreNotFound(d.client.NetworkingV1().NetworkPolicies(d.namespace).Delete(ctx, o.Name, metav1.DeleteOptions{})); err != nil {
				return err
			}
		}
	}
	return nil
}
