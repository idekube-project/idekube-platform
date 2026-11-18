package worker

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/util/intstr"
	appsv1ac "k8s.io/client-go/applyconfigurations/apps/v1"
	corev1ac "k8s.io/client-go/applyconfigurations/core/v1"
	metav1ac "k8s.io/client-go/applyconfigurations/meta/v1"
	networkingv1ac "k8s.io/client-go/applyconfigurations/networking/v1"

	"github.com/idekube-project/idekube-platform/backend/core/settings"
	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
)

const (
	WorkspaceLabel = "idekube.io/workspace"
	SessionCookie  = "idekube_ws"
	TicketParam    = "idekube_ticket"
	nginx          = "nginx.ingress.kubernetes.io/"
)

var managedBy = map[string]string{"app.kubernetes.io/managed-by": "idekube"}

type ClusterSettings struct {
	Namespace            string            `json:"namespace" doc:"Namespace workspaces run in; empty means the control plane's own."`
	IngressClass         string            `json:"ingress_class"`
	TLSSecret            string            `json:"tls_secret" doc:"TLS secret covering the workspace wildcard domain; empty serves plain HTTP."`
	AuthURL              string            `json:"auth_url" doc:"In-cluster URL of this API, called by the ingress to authorize each request. Use the fully qualified service name: the ingress does not apply search domains."`
	StorageClass         string            `json:"storage_class" doc:"Default storage class; empty defers to the cluster default."`
	ImagePullPolicy      string            `json:"image_pull_policy" enum:"Always,IfNotPresent"`
	ImagePullSecrets     []string          `json:"image_pull_secrets"`
	RegistryMirrors      map[string]string `json:"registry_mirrors" doc:"Registry host -> mirror prefix, for air-gapped clusters."`
	CPURequestPercent    int64             `json:"cpu_request_percent" doc:"Share of a workspace's CPU limit that is requested from the scheduler."`
	MemoryRequestPercent int64             `json:"memory_request_percent" doc:"Same, for memory."`
	NodeSelector         map[string]string `json:"node_selector"`
}

func DefaultClusterSettings() ClusterSettings {
	return ClusterSettings{
		IngressClass: "nginx", ImagePullPolicy: "IfNotPresent", ImagePullSecrets: []string{},
		RegistryMirrors: map[string]string{}, CPURequestPercent: 10, MemoryRequestPercent: 25,
		NodeSelector: map[string]string{},
	}
}

var Cluster = settings.New("cluster", "Cluster", DefaultClusterSettings)

func WorkspaceName(id string) string { return "ws-" + id }
func VolumeName(id string) string    { return "vol-" + id }

// Mirrored rewrites an image reference to the mirror configured for its registry.
func Mirrored(image string, mirrors map[string]string) string {
	head, rest, found := strings.Cut(image, "/")
	if !found || !strings.ContainsAny(head, ".:") && head != "localhost" {
		head, rest = "docker.io", image
		if !found {
			rest = "library/" + image
		}
	}
	mirror, ok := mirrors[head]
	if !ok {
		return image
	}
	return strings.TrimRight(mirror, "/") + "/" + rest
}

// WorkspaceObjects are what a workspace consists of, in the order they are applied.
type WorkspaceObjects struct {
	Deployment *appsv1ac.DeploymentApplyConfiguration
	Service    *corev1ac.ServiceApplyConfiguration
	// The authenticated ingress, then the public one, when the spec has them.
	Ingresses []*networkingv1ac.IngressApplyConfiguration
}

func quantity(format string, n any) resource.Quantity {
	return resource.MustParse(fmt.Sprintf(format, n))
}

func BuildWorkspace(spec *workerv1.WorkspaceSpec, cfg ClusterSettings, namespace string) WorkspaceObjects {
	name := WorkspaceName(spec.Id)
	selector := map[string]string{WorkspaceLabel: spec.Id}
	labels := map[string]string{}
	maps.Copy(labels, spec.Labels)
	maps.Copy(labels, managedBy)
	maps.Copy(labels, selector)

	limits := corev1.ResourceList{
		corev1.ResourceCPU:    quantity("%dm", spec.CpuM),
		corev1.ResourceMemory: quantity("%dMi", spec.MemoryMb),
	}
	requests := corev1.ResourceList{
		corev1.ResourceCPU:    quantity("%dm", max(1, int64(spec.CpuM)*cfg.CPURequestPercent/100)),
		corev1.ResourceMemory: quantity("%dMi", max(1, int64(spec.MemoryMb)*cfg.MemoryRequestPercent/100)),
	}
	if spec.Gpu > 0 {
		limits[corev1.ResourceName(spec.GpuResource)] = quantity("%d", spec.Gpu)
	}

	container := corev1ac.Container().
		WithName("workspace").
		WithImage(Mirrored(spec.Image, cfg.RegistryMirrors)).
		WithImagePullPolicy(corev1.PullPolicy(cfg.ImagePullPolicy)).
		WithPorts(corev1ac.ContainerPort().WithName("http").WithContainerPort(int32(spec.Port))).
		WithResources(corev1ac.ResourceRequirements().WithLimits(limits).WithRequests(requests)).
		WithReadinessProbe(corev1ac.Probe().
			WithTCPSocket(corev1ac.TCPSocketAction().WithPort(intstr.FromString("http"))).
			WithPeriodSeconds(5))
	for _, key := range slices.Sorted(maps.Keys(spec.Env)) {
		container.WithEnv(corev1ac.EnvVar().WithName(key).WithValue(spec.Env[key]))
	}
	if len(spec.Command) > 0 {
		container.WithCommand(spec.Command...)
	}
	if len(spec.Args) > 0 {
		container.WithArgs(spec.Args...)
	}

	pod := corev1ac.PodSpec().
		WithEnableServiceLinks(false).
		WithAutomountServiceAccountToken(false).
		WithNodeSelector(cfg.NodeSelector)
	for _, mount := range spec.Mounts {
		claim := VolumeName(mount.VolumeId)
		container.WithVolumeMounts(corev1ac.VolumeMount().WithName(claim).WithMountPath(mount.Path))
		pod.WithVolumes(corev1ac.Volume().WithName(claim).
			WithPersistentVolumeClaim(corev1ac.PersistentVolumeClaimVolumeSource().WithClaimName(claim)))
	}
	for _, secret := range cfg.ImagePullSecrets {
		pod.WithImagePullSecrets(corev1ac.LocalObjectReference().WithName(secret))
	}
	if spec.RuntimeClass != "" {
		pod.WithRuntimeClassName(spec.RuntimeClass)
	}
	pod.WithContainers(container)

	// Only a running workspace has objects; see the driver.
	replicas := int32(1)
	objects := WorkspaceObjects{
		Deployment: appsv1ac.Deployment(name, namespace).
			WithLabels(labels).
			WithSpec(appsv1ac.DeploymentSpec().
				WithReplicas(replicas).
				// Volumes are ReadWriteOnce: the old pod must be gone before the new one starts.
				WithStrategy(appsv1ac.DeploymentStrategy().WithType("Recreate")).
				WithSelector(metav1ac.LabelSelector().WithMatchLabels(selector)).
				WithTemplate(corev1ac.PodTemplateSpec().WithLabels(labels).WithSpec(pod))),
		Service: corev1ac.Service(name, namespace).
			WithLabels(labels).
			WithSpec(corev1ac.ServiceSpec().
				WithSelector(selector).
				WithPorts(corev1ac.ServicePort().WithName("http").WithPort(80).WithTargetPort(intstr.FromString("http")))),
	}
	if spec.Host == "" {
		return objects
	}

	proxy := map[string]string{
		nginx + "proxy-body-size":    "0",
		nginx + "proxy-read-timeout": "3600",
		nginx + "proxy-send-timeout": "3600",
	}
	auth := maps.Clone(proxy)
	if cfg.AuthURL != "" {
		maps.Copy(auth, map[string]string{
			nginx + "auth-url":               strings.TrimRight(cfg.AuthURL, "/") + "/v1/auth/workspace",
			nginx + "auth-always-set-cookie": "true",
			// The key must hold every credential the decision depends on.
			nginx + "auth-cache-key":      "$host$cookie_" + SessionCookie + "$arg_" + TicketParam,
			nginx + "auth-cache-duration": "200 1m",
		})
		if spec.SigninUrl != "" {
			auth[nginx+"auth-signin"] = spec.SigninUrl
		}
	}
	objects.Ingresses = append(objects.Ingresses, ingress(name, name, namespace, labels, auth, spec.Host, []string{"/"}, cfg))
	if len(spec.PublicPaths) > 0 {
		objects.Ingresses = append(objects.Ingresses,
			ingress(name+"-public", name, namespace, labels, proxy, spec.Host, spec.PublicPaths, cfg))
	}
	return objects
}

func ingress(name, service, namespace string, labels, annotations map[string]string, host string,
	paths []string, cfg ClusterSettings,
) *networkingv1ac.IngressApplyConfiguration {
	rule := networkingv1ac.HTTPIngressRuleValue()
	for _, path := range paths {
		rule.WithPaths(networkingv1ac.HTTPIngressPath().
			WithPath(path).
			WithPathType(networkingv1.PathTypePrefix).
			WithBackend(networkingv1ac.IngressBackend().WithService(networkingv1ac.IngressServiceBackend().
				WithName(service).
				WithPort(networkingv1ac.ServiceBackendPort().WithName("http")))))
	}
	spec := networkingv1ac.IngressSpec().
		WithIngressClassName(cfg.IngressClass).
		WithRules(networkingv1ac.IngressRule().WithHost(host).WithHTTP(rule))
	if cfg.TLSSecret != "" {
		spec.WithTLS(networkingv1ac.IngressTLS().WithHosts(host).WithSecretName(cfg.TLSSecret))
	}
	return networkingv1ac.Ingress(name, namespace).WithLabels(labels).WithAnnotations(annotations).WithSpec(spec)
}

func BuildVolume(spec *workerv1.VolumeSpec, cfg ClusterSettings, namespace string) *corev1ac.PersistentVolumeClaimApplyConfiguration {
	claim := corev1ac.PersistentVolumeClaimSpec().
		WithAccessModes(corev1.ReadWriteOnce).
		WithResources(corev1ac.VolumeResourceRequirements().WithRequests(corev1.ResourceList{
			corev1.ResourceStorage: quantity("%dMi", spec.SizeMb),
		}))
	if class := cmp.Or(spec.StorageClass, cfg.StorageClass); class != "" {
		claim.WithStorageClassName(class)
	}
	labels := map[string]string{"idekube.io/volume": spec.Id}
	maps.Copy(labels, managedBy)
	return corev1ac.PersistentVolumeClaim(VolumeName(spec.Id), namespace).WithLabels(labels).WithSpec(claim)
}
