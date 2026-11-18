package kubernetes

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

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/worker"
)

const (
	WorkspaceLabel = "idekube.io/workspace"
	VolumeLabel    = "idekube.io/volume"
	nginx          = "nginx.ingress.kubernetes.io/"
	multusNetworks = "k8s.v1.cni.cncf.io/networks"
)

var managedBy = map[string]string{"app.kubernetes.io/managed-by": "idekube"}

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
	Secret     *corev1ac.SecretApplyConfiguration
	Deployment *appsv1ac.DeploymentApplyConfiguration
	Service    *corev1ac.ServiceApplyConfiguration
	// The authenticated ingress, then the public one, when the spec has them.
	Ingresses []*networkingv1ac.IngressApplyConfiguration
}

func quantity(format string, n any) resource.Quantity {
	return resource.MustParse(fmt.Sprintf(format, n))
}

// Unoffered is a spec asking for what the worker does not offer.
type Unoffered struct{ What string }

func (u Unoffered) Error() string { return u.What + " is not offered by this worker" }

// BuildWorkspace fails with Unoffered when the spec asks for a device class,
// runtime or network the worker's settings do not list.
func BuildWorkspace(spec *workerv1.WorkspaceSpec, cfg worker.Config, namespace string) (WorkspaceObjects, error) {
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
	if !cfg.Offers(spec.Runtime) {
		return WorkspaceObjects{}, Unoffered{What: fmt.Sprintf("runtime %q", spec.Runtime)}
	}
	for _, network := range spec.Networks {
		if !slices.Contains(cfg.Networks, network) {
			return WorkspaceObjects{}, Unoffered{What: fmt.Sprintf("network %q", network)}
		}
	}
	runtime := spec.Runtime
	nodeSelector := maps.Clone(cfg.NodeSelector)
	var tolerations []worker.Toleration
	if device := spec.Accelerator; device != nil && device.Count > 0 {
		class, ok := cfg.Accelerator(device.Class)
		if !ok {
			return WorkspaceObjects{}, Unoffered{What: fmt.Sprintf("accelerator class %q", device.Class)}
		}
		limits[corev1.ResourceName(class.Resource)] = quantity("%d", device.Count)
		runtime = cmp.Or(runtime, class.RuntimeClass)
		maps.Copy(nodeSelector, class.NodeSelector)
		tolerations = class.Tolerations
	}

	probe := corev1ac.Probe().WithPeriodSeconds(5)
	if spec.HealthPath != "" {
		probe.WithHTTPGet(corev1ac.HTTPGetAction().WithPath(spec.HealthPath).WithPort(intstr.FromString("http")))
	} else {
		probe.WithTCPSocket(corev1ac.TCPSocketAction().WithPort(intstr.FromString("http")))
	}
	container := corev1ac.Container().
		WithName("workspace").
		WithImage(Mirrored(spec.Image, cfg.RegistryMirrors)).
		WithImagePullPolicy(corev1.PullPolicy(cfg.ImagePullPolicy)).
		WithPorts(corev1ac.ContainerPort().WithName("http").WithContainerPort(int32(spec.Port))).
		WithResources(corev1ac.ResourceRequirements().WithLimits(limits).WithRequests(requests)).
		WithReadinessProbe(probe).
		WithEnvFrom(corev1ac.EnvFromSource().WithSecretRef(corev1ac.SecretEnvSource().WithName(name)))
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
		WithNodeSelector(nodeSelector)
	for _, t := range tolerations {
		toleration := corev1ac.Toleration().WithKey(t.Key).WithOperator(corev1.TolerationOperator(t.Operator))
		if t.Value != "" {
			toleration.WithValue(t.Value)
		}
		if t.Effect != "" {
			toleration.WithEffect(corev1.TaintEffect(t.Effect))
		}
		pod.WithTolerations(toleration)
	}
	for _, mount := range spec.Mounts {
		claim := VolumeName(mount.VolumeId)
		container.WithVolumeMounts(corev1ac.VolumeMount().WithName(claim).WithMountPath(mount.Path))
		pod.WithVolumes(corev1ac.Volume().WithName(claim).
			WithPersistentVolumeClaim(corev1ac.PersistentVolumeClaimVolumeSource().WithClaimName(claim)))
	}
	if spec.ShmMb > 0 {
		container.WithVolumeMounts(corev1ac.VolumeMount().WithName("shm").WithMountPath("/dev/shm"))
		pod.WithVolumes(corev1ac.Volume().WithName("shm").WithEmptyDir(corev1ac.EmptyDirVolumeSource().
			WithMedium(corev1.StorageMediumMemory).WithSizeLimit(quantity("%dMi", spec.ShmMb))))
	}
	for _, secret := range cfg.ImagePullSecrets {
		pod.WithImagePullSecrets(corev1ac.LocalObjectReference().WithName(secret))
	}
	if runtime != "" {
		pod.WithRuntimeClassName(runtime)
	}
	pod.WithContainers(container)
	podTemplate := corev1ac.PodTemplateSpec().WithLabels(labels).WithSpec(pod)
	if len(spec.Networks) > 0 {
		podTemplate.WithAnnotations(map[string]string{multusNetworks: strings.Join(spec.Networks, ",")})
	}

	secretData := map[string][]byte{}
	for key, value := range spec.SecretEnv {
		secretData[key] = []byte(value)
	}
	// Only a running workspace has objects; see the driver.
	replicas := int32(1)
	objects := WorkspaceObjects{
		Secret: corev1ac.Secret(name, namespace).WithLabels(labels).WithType(corev1.SecretTypeOpaque).WithData(secretData),
		Deployment: appsv1ac.Deployment(name, namespace).
			WithLabels(labels).
			WithSpec(appsv1ac.DeploymentSpec().
				WithReplicas(replicas).
				// Volumes are ReadWriteOnce: the old pod must be gone before the new one starts.
				WithStrategy(appsv1ac.DeploymentStrategy().WithType("Recreate")).
				WithSelector(metav1ac.LabelSelector().WithMatchLabels(selector)).
				WithTemplate(podTemplate)),
		Service: corev1ac.Service(name, namespace).
			WithLabels(labels).
			WithSpec(corev1ac.ServiceSpec().
				WithSelector(selector).
				WithPorts(corev1ac.ServicePort().WithName("http").WithPort(80).WithTargetPort(intstr.FromString("http")))),
	}
	if spec.Host == "" {
		return objects, nil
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
			nginx + "auth-cache-key":      "$host$cookie_" + worker.SessionCookie + "$arg_" + worker.TicketParam,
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
	return objects, nil
}

func ingress(name, service, namespace string, labels, annotations map[string]string, host string,
	paths []string, cfg worker.Config,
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

// BuildVolume fails with Unoffered when the spec names a class the worker's
// settings do not list.
func BuildVolume(spec *workerv1.VolumeSpec, cfg worker.Config, namespace string) (*corev1ac.PersistentVolumeClaimApplyConfiguration, error) {
	class, ok := cfg.VolumeClass(spec.Class)
	if !ok {
		return nil, Unoffered{What: fmt.Sprintf("volume class %q", spec.Class)}
	}
	claim := corev1ac.PersistentVolumeClaimSpec().
		WithAccessModes(corev1.ReadWriteOnce).
		WithResources(corev1ac.VolumeResourceRequirements().WithRequests(corev1.ResourceList{
			corev1.ResourceStorage: quantity("%dMi", spec.SizeMb),
		}))
	if class.StorageClass != "" {
		claim.WithStorageClassName(class.StorageClass)
	}
	labels := map[string]string{VolumeLabel: spec.Id}
	maps.Copy(labels, managedBy)
	return corev1ac.PersistentVolumeClaim(VolumeName(spec.Id), namespace).WithLabels(labels).WithSpec(claim), nil
}
