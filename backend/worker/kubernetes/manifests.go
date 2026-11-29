package kubernetes

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/util/intstr"
	appsv1ac "k8s.io/client-go/applyconfigurations/apps/v1"
	corev1ac "k8s.io/client-go/applyconfigurations/core/v1"
	metav1ac "k8s.io/client-go/applyconfigurations/meta/v1"
	networkingv1ac "k8s.io/client-go/applyconfigurations/networking/v1"

	"google.golang.org/protobuf/proto"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/worker"
)

const (
	WorkspaceLabel = "idekube.io/workspace"
	VolumeLabel    = "idekube.io/volume"
	multusNetworks = "k8s.v1.cni.cncf.io/networks"
	// Read by the CNI bandwidth plugin.
	ingressBandwidth = "kubernetes.io/ingress-bandwidth"
	egressBandwidth  = "kubernetes.io/egress-bandwidth"
	// What the gateway needs to route a workspace, on its StatefulSet rather
	// than its pod template, so that changing them restarts nothing.
	HostAnnotation        = "idekube.io/host"
	PortAnnotation        = "idekube.io/port"
	PublicPathsAnnotation = "idekube.io/public-paths"
	TokenAnnotation       = "idekube.io/access-token"
	// What the agent configures the sidecar with.
	SidecarTokenAnnotation = "idekube.io/sidecar-token"
	// Marks a workspace whose sidecar serves /agent/v1 over mTLS on SidecarAgentPort.
	SidecarMTLSAnnotation = "idekube.io/sidecar-mtls"
	// The digest of the spec a StatefulSet was applied from; see the driver.
	SpecAnnotation = "idekube.io/spec"
	// The generation of the resource's row the objects were applied from.
	GenerationAnnotation = "idekube.io/generation"
	// The worker whose agent made the objects; set on the objects, not on
	// pods, so that it reaches existing workspaces without restarting them.
	WorkerLabel = "idekube.io/worker"
	// A gang's pods carry its name and size, and are held back from
	// scheduling by the gate until every member's pod exists.
	GangLabel          = "idekube.io/gang"
	GangSizeAnnotation = "idekube.io/gang-size"
	GangGate           = "idekube.io/gang"
	// The environment variable the container's nginx checks the access token against.
	accessTokenEnv = "IDEKUBE_ACCESS_TOKEN"
)

var managedBy = map[string]string{"app.kubernetes.io/managed-by": "idekube"}

// SpecDigest identifies what a workspace's StatefulSet is built from in its
// spec. Its network policy and sidecar TLS secret are objects of their own,
// left out so updates and cert rotations never restart a running workspace.
func SpecDigest(spec *workerv1.WorkspaceSpec) string {
	deployed := proto.CloneOf(spec)
	// These change while it runs without restarting its pod: network rules and
	// TLS certificates are separate objects, and gang resizes leave members be.
	deployed.Network = nil
	deployed.SidecarTls = nil
	if deployed.Gang != nil {
		deployed.Gang.Size = 0
	}
	raw, err := proto.MarshalOptions{Deterministic: true}.Marshal(deployed)
	if err != nil {
		panic(err)
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:16])
}

func WorkspaceName(id string) string        { return "ws-" + id }
func SidecarTLSSecretName(id string) string { return WorkspaceName(id) + "-tls" }
func VolumeName(id string) string           { return "vol-" + id }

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
	// Nil when the agent does not know its own pod labels and the workspace has no policy.
	NetworkPolicy *networkingv1ac.NetworkPolicyApplyConfiguration
	// Per-workspace mTLS certificate, key and worker CA bundle mounted ONLY
	// into the idekube sidecar container; nil when SidecarTls is unset.
	Secret      *corev1ac.SecretApplyConfiguration
	StatefulSet *appsv1ac.StatefulSetApplyConfiguration
	// The headless Service that names a gang member's pod in DNS, as
	// ws-<id>-0.ws-<id>; nil for a workspace of no gang.
	Service *corev1ac.ServiceApplyConfiguration
}

func quantity(format string, n any) resource.Quantity {
	return resource.MustParse(fmt.Sprintf(format, n))
}

// Unoffered is a spec asking for what the worker does not offer.
type Unoffered struct {
	What   string
	Reason string
}

func (u Unoffered) Error() string {
	if u.Reason != "" {
		return u.Reason
	}
	return u.What + " is not available in this environment"
}

const (
	// Where the sidecar writes and the workspace reads.
	SidecarDir = "/run/idekube"
	// Where the workspace's tasks leave their output for the sidecar.
	TasksDir = "/run/idekube-tasks"
	// Where the sidecar's mTLS certificate, key and worker CA bundle are mounted.
	SidecarTLSDir = "/etc/idekube/tls"
	sidecarDir    = "idekube"
	tasksDir      = "idekube-tasks"
	sidecarTLSVol = "idekube-tls"
	// The image's startup.sh runs every script here as root before its services.
	hookPath = "/etc/idekube/startup.bash/50-idekube.sh"
)

// sidecar runs next to the workspace for as long as the pod does, and starts
// before it: its startup probe passes once the configuration is written.
func sidecar(spec *workerv1.WorkspaceSpec, cfg worker.Config, agentURL string) *corev1ac.ContainerApplyConfiguration {
	always := corev1.ContainerRestartPolicyAlways
	mounts := []*corev1ac.VolumeMountApplyConfiguration{
		corev1ac.VolumeMount().WithName(sidecarDir).WithMountPath(SidecarDir),
		// Read-write: the sidecar rotates the tasks' logs.
		corev1ac.VolumeMount().WithName(tasksDir).WithMountPath(TasksDir),
	}
	// Mount user PVCs inside the sidecar under an isolated fixed prefix so
	// user-chosen mount paths can never shadow sidecar binaries or config.
	mapped := make([]worker.SidecarMount, 0, len(spec.Mounts))
	for i, mount := range spec.Mounts {
		disk := fmt.Sprintf("/volumes/%d", i)
		mounts = append(mounts, sidecarVolumeMount(mount, disk))
		mapped = append(mapped, worker.SidecarMount{Path: mount.Path, Disk: disk})
	}
	mountsJSON, err := json.Marshal(mapped)
	if err != nil {
		panic(err)
	}
	env := []*corev1ac.EnvVarApplyConfiguration{
		corev1ac.EnvVar().WithName("IDEKUBE_AGENT_URL").WithValue(agentURL),
		corev1ac.EnvVar().WithName("IDEKUBE_WORKSPACE_ID").WithValue(spec.Id),
		corev1ac.EnvVar().WithName("IDEKUBE_ACCESS_TOKEN").WithValue(spec.AccessToken),
		corev1ac.EnvVar().WithName("IDEKUBE_SIDECAR_TOKEN").WithValue(spec.SidecarToken),
		corev1ac.EnvVar().WithName("IDEKUBE_MOUNTS_JSON").WithValue(string(mountsJSON)),
		corev1ac.EnvVar().WithName("IDEKUBE_LOG_JSON").WithValue("true"),
	}
	containerPorts := []*corev1ac.ContainerPortApplyConfiguration{
		corev1ac.ContainerPort().WithName("sidecar").WithContainerPort(worker.SidecarPort),
	}
	if spec.SidecarTls != nil {
		// Mounted ONLY in the sidecar container, never in the workspace container.
		mounts = append(mounts, corev1ac.VolumeMount().WithName(sidecarTLSVol).WithMountPath(SidecarTLSDir).WithReadOnly(true))
		env = append(env, corev1ac.EnvVar().WithName("IDEKUBE_TLS_DIR").WithValue(SidecarTLSDir))
		containerPorts = append(containerPorts, corev1ac.ContainerPort().WithName("agent").WithContainerPort(worker.SidecarAgentPort))
	}
	return corev1ac.Container().
		WithName("idekube").
		WithImage(Mirrored(spec.SidecarImage, cfg.RegistryMirrors)).
		WithImagePullPolicy(corev1.PullPolicy(cfg.ImagePullPolicy)).
		WithRestartPolicy(always).
		WithEnv(env...).
		WithPorts(containerPorts...).
		WithStartupProbe(corev1ac.Probe().
			WithHTTPGet(corev1ac.HTTPGetAction().WithPath("/healthz").WithPort(intstr.FromString("sidecar"))).
			WithPeriodSeconds(1).WithFailureThreshold(90)).
		WithResources(corev1ac.ResourceRequirements().
			WithRequests(corev1.ResourceList{corev1.ResourceCPU: quantity("%dm", 10), corev1.ResourceMemory: quantity("%dMi", 16)}).
			WithLimits(corev1.ResourceList{corev1.ResourceCPU: quantity("%dm", 200), corev1.ResourceMemory: quantity("%dMi", 64)})).
		WithSecurityContext(corev1ac.SecurityContext().
			WithRunAsUser(cfg.Sidecar.RunAsUser).WithRunAsNonRoot(true).
			WithAllowPrivilegeEscalation(false).WithReadOnlyRootFilesystem(true).
			WithCapabilities(corev1ac.Capabilities().WithDrop("ALL"))).
		WithVolumeMounts(mounts...)
}

// BuildWorkspace fails with Unoffered when the spec asks for a device class,
// runtime or network the worker's settings do not list. agentURL is where the
// sidecar reaches the agent; every object gets the labels owned.
func BuildWorkspace(spec *workerv1.WorkspaceSpec, cfg worker.Config, namespace, agentURL string, owned map[string]string) (WorkspaceObjects, error) {
	name := WorkspaceName(spec.Id)
	selector := map[string]string{WorkspaceLabel: spec.Id}
	labels := map[string]string{}
	maps.Copy(labels, spec.Labels)
	maps.Copy(labels, owned)
	maps.Copy(labels, selector)

	limits := corev1.ResourceList{
		corev1.ResourceCPU:    quantity("%dm", spec.CpuM),
		corev1.ResourceMemory: quantity("%dMi", spec.MemoryMb),
	}
	cpu, memory := cfg.Requests(int64(spec.CpuM), int64(spec.MemoryMb))
	requests := corev1.ResourceList{
		corev1.ResourceCPU:    quantity("%dm", cpu),
		corev1.ResourceMemory: quantity("%dMi", memory),
	}
	if !cfg.Offers(spec.Runtime) {
		return WorkspaceObjects{}, Unoffered{What: fmt.Sprintf("runtime %q", spec.Runtime)}
	}
	for _, mount := range spec.Mounts {
		if err := worker.ValidateMountPath(mount.Path); err != nil {
			return WorkspaceObjects{}, Unoffered{Reason: err.Error()}
		}
		if err := worker.ValidateSubPath(mount.SubPath); err != nil {
			return WorkspaceObjects{}, Unoffered{Reason: err.Error()}
		}
		if mount.ClaimName != "" {
			if err := worker.ValidateClaimName(mount.ClaimName); err != nil {
				return WorkspaceObjects{}, Unoffered{Reason: err.Error()}
			}
		}
	}
	for _, network := range spec.Networks {
		if !slices.Contains(cfg.Networks, network) {
			return WorkspaceObjects{}, Unoffered{What: fmt.Sprintf("network %q", network)}
		}
	}
	var requested []*workerv1.Accelerator
	if len(spec.Accelerators) > 0 {
		requested = spec.Accelerators
	} else if spec.Accelerator != nil {
		requested = []*workerv1.Accelerator{spec.Accelerator}
	}
	var classNames []string
	for _, device := range requested {
		if device != nil && device.Count > 0 {
			classNames = append(classNames, device.Class)
		}
	}
	plan, problem := cfg.ResolveAccelerators(spec.Runtime, classNames)
	if problem != "" {
		if problem == worker.AcceleratorConflict {
			return WorkspaceObjects{}, Unoffered{Reason: problem}
		}
		return WorkspaceObjects{}, Unoffered{What: problem}
	}
	resourceCounts := map[string]uint64{}
	for _, device := range requested {
		if device == nil || device.Count == 0 {
			continue
		}
		class, _ := cfg.Accelerator(device.Class)
		for res, perUnit := range class.UnitResources() {
			if perUnit <= 0 {
				continue
			}
			resourceCounts[res] += uint64(perUnit) * uint64(device.Count)
		}
	}
	for _, res := range slices.Sorted(maps.Keys(resourceCounts)) {
		q := quantity("%d", resourceCounts[res])
		limits[corev1.ResourceName(res)] = q
		requests[corev1.ResourceName(res)] = q
	}
	runtime := plan.RuntimeClass
	nodeSelector := plan.NodeSelector
	tolerations := plan.Tolerations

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
		WithSecurityContext(corev1ac.SecurityContext().
			WithCapabilities(corev1ac.Capabilities().WithDrop("NET_RAW", "MKNOD", "AUDIT_WRITE"))).
		WithReadinessProbe(probe).
		WithVolumeMounts(
			// What the sidecar writes; read-only, so that nothing in the
			// workspace changes what its startup hook runs as root.
			corev1ac.VolumeMount().WithName(sidecarDir).WithMountPath(SidecarDir).WithReadOnly(true),
			corev1ac.VolumeMount().WithName(sidecarDir).WithMountPath(hookPath).WithSubPath("hook.sh").WithReadOnly(true),
			corev1ac.VolumeMount().WithName(tasksDir).WithMountPath(TasksDir),
		)
	for _, key := range slices.Sorted(maps.Keys(spec.Env)) {
		// The access token is the gateway's, never the template's.
		if key != accessTokenEnv {
			container.WithEnv(corev1ac.EnvVar().WithName(key).WithValue(spec.Env[key]))
		}
	}
	container.WithEnv(corev1ac.EnvVar().WithName(accessTokenEnv).WithValue(spec.AccessToken))
	if len(spec.Command) > 0 {
		container.WithCommand(spec.Command...)
	}
	if len(spec.Args) > 0 {
		container.WithArgs(spec.Args...)
	}

	pod := corev1ac.PodSpec().
		WithEnableServiceLinks(false).
		WithAutomountServiceAccountToken(false).
		WithSecurityContext(corev1ac.PodSecurityContext().
			WithSeccompProfile(corev1ac.SeccompProfile().WithType(corev1.SeccompProfileTypeRuntimeDefault))).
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
	addedVolumes := make(map[string]bool, len(spec.Mounts))
	for _, mount := range spec.Mounts {
		volName := VolumeName(mount.VolumeId)
		claimName := cmp.Or(mount.ClaimName, volName)
		container.WithVolumeMounts(volumeMount(mount))
		if !addedVolumes[volName] {
			addedVolumes[volName] = true
			pod.WithVolumes(corev1ac.Volume().WithName(volName).
				WithPersistentVolumeClaim(corev1ac.PersistentVolumeClaimVolumeSource().WithClaimName(claimName)))
		}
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
	if plan.SchedulerName != "" {
		pod.WithSchedulerName(plan.SchedulerName)
	}
	pod.WithContainers(container).
		WithInitContainers(sidecar(spec, cfg, agentURL)).
		WithVolumes(
			corev1ac.Volume().WithName(sidecarDir).WithEmptyDir(corev1ac.EmptyDirVolumeSource().
				WithMedium(corev1.StorageMediumMemory).WithSizeLimit(quantity("%dMi", 16))),
			corev1ac.Volume().WithName(tasksDir).WithEmptyDir(corev1ac.EmptyDirVolumeSource().
				WithSizeLimit(quantity("%dMi", 256))),
		)
	var secret *corev1ac.SecretApplyConfiguration
	if spec.SidecarTls != nil {
		secretName := SidecarTLSSecretName(spec.Id)
		pod.WithVolumes(corev1ac.Volume().WithName(sidecarTLSVol).
			WithSecret(corev1ac.SecretVolumeSource().WithSecretName(secretName)))
		secret = corev1ac.Secret(secretName, namespace).
			WithLabels(labels).
			WithType(corev1.SecretTypeOpaque).
			WithData(map[string][]byte{
				"ca.crt":  []byte(spec.SidecarTls.CaCert),
				"tls.crt": []byte(spec.SidecarTls.Cert),
				"tls.key": []byte(spec.SidecarTls.Key),
			})
	}
	podTemplate := corev1ac.PodTemplateSpec().WithLabels(labels).WithSpec(pod)
	if len(plan.Annotations) > 0 {
		classAnnotations := make(map[string]string, len(plan.Annotations))
		for k, v := range plan.Annotations {
			if !worker.IsReservedPodAnnotation(k) {
				classAnnotations[k] = v
			}
		}
		if len(classAnnotations) > 0 {
			podTemplate.WithAnnotations(classAnnotations)
		}
	}
	if spec.SidecarTls != nil {
		podTemplate.WithAnnotations(map[string]string{SidecarMTLSAnnotation: "1"})
	}
	if len(spec.Networks) > 0 {
		podTemplate.WithAnnotations(map[string]string{multusNetworks: strings.Join(spec.Networks, ",")})
	}
	// The CNI bandwidth plugin shapes the pod's traffic each way, where the
	// cluster's network has it.
	if mbps := spec.BandwidthMbps; mbps > 0 {
		limit := strconv.FormatUint(uint64(mbps), 10) + "M"
		podTemplate.WithAnnotations(map[string]string{ingressBandwidth: limit, egressBandwidth: limit})
	}
	var service *corev1ac.ServiceApplyConfiguration
	if gang := spec.Gang; gang != nil {
		podTemplate.WithLabels(map[string]string{GangLabel: gang.Name}).
			WithAnnotations(map[string]string{GangSizeAnnotation: strconv.FormatUint(uint64(gang.Size), 10)})
		pod.WithSchedulingGates(corev1ac.PodSchedulingGate().WithName(GangGate))
		// Its members find each other while they start, before they are ready.
		service = corev1ac.Service(name, namespace).WithLabels(labels).WithSpec(corev1ac.ServiceSpec().
			WithClusterIP(corev1.ClusterIPNone).
			WithPublishNotReadyAddresses(true).
			WithSelector(selector))
	}

	// Only a running workspace has objects; see the driver. Its one pod
	// keeps its name, so that the controller never starts a new one while
	// the old one exists, and is never replaced on its own: the driver
	// scales to zero first, as most volumes are ReadWriteOnce.
	replicas := int32(1)
	setAnnotations := map[string]string{
		HostAnnotation:         spec.Host,
		PortAnnotation:         strconv.FormatUint(uint64(spec.Port), 10),
		PublicPathsAnnotation:  strings.Join(spec.PublicPaths, ","),
		TokenAnnotation:        spec.AccessToken,
		SidecarTokenAnnotation: spec.SidecarToken,
		SpecAnnotation:         SpecDigest(spec),
	}
	if spec.SidecarTls != nil {
		setAnnotations[SidecarMTLSAnnotation] = "1"
	}
	return WorkspaceObjects{
		Secret: secret,
		StatefulSet: appsv1ac.StatefulSet(name, namespace).
			WithLabels(labels).
			WithAnnotations(setAnnotations).
			WithSpec(appsv1ac.StatefulSetSpec().
				WithReplicas(replicas).
				WithServiceName(name).
				WithUpdateStrategy(appsv1ac.StatefulSetUpdateStrategy().WithType(appsv1.OnDeleteStatefulSetStrategyType)).
				WithSelector(metav1ac.LabelSelector().WithMatchLabels(selector)).
				WithTemplate(podTemplate)),
		Service: service,
	}, nil
}

// volumeMount mounts a volume where the workspace expects it.
func volumeMount(mount *workerv1.Mount) *corev1ac.VolumeMountApplyConfiguration {
	m := corev1ac.VolumeMount().WithName(VolumeName(mount.VolumeId)).WithMountPath(mount.Path)
	if mount.SubPath != "" {
		m.WithSubPath(mount.SubPath)
	}
	if mount.ReadOnly {
		m.WithReadOnly(true)
	}
	return m
}

// sidecarVolumeMount mounts a volume at an isolated fixed path in the sidecar,
// preserving subPath isolation and read-only semantics.
func sidecarVolumeMount(mount *workerv1.Mount, diskPath string) *corev1ac.VolumeMountApplyConfiguration {
	m := corev1ac.VolumeMount().WithName(VolumeName(mount.VolumeId)).WithMountPath(diskPath)
	if mount.SubPath != "" {
		m.WithSubPath(mount.SubPath)
	}
	if mount.ReadOnly {
		m.WithReadOnly(true)
	}
	return m
}

// BuildVolume fails with Unoffered when the spec names a class the worker's
// settings do not list; the claim gets the labels owned.
func BuildVolume(spec *workerv1.VolumeSpec, cfg worker.Config, namespace string, owned map[string]string) (*corev1ac.PersistentVolumeClaimApplyConfiguration, error) {
	class, ok := cfg.VolumeClass(spec.Class)
	if !ok {
		return nil, Unoffered{What: fmt.Sprintf("volume class %q", spec.Class)}
	}
	access := corev1.ReadWriteOnce
	if spec.Shared {
		access = corev1.ReadWriteMany
	}
	claim := corev1ac.PersistentVolumeClaimSpec().
		WithAccessModes(access).
		WithResources(corev1ac.VolumeResourceRequirements().WithRequests(corev1.ResourceList{
			corev1.ResourceStorage: quantity("%dMi", spec.SizeMb),
		}))
	if class.StorageClass != "" {
		claim.WithStorageClassName(class.StorageClass)
	}
	labels := map[string]string{VolumeLabel: spec.Id}
	maps.Copy(labels, owned)
	return corev1ac.PersistentVolumeClaim(VolumeName(spec.Id), namespace).WithLabels(labels).WithSpec(claim), nil
}
