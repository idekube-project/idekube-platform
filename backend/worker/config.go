package worker

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
)

const (
	SessionCookie = "idekube_ws"
	TicketParam   = "idekube_ticket"
	// The label of a workspace's objects that names its team.
	TeamLabel = "idekube.io/team"
	// Where the worker's agent serves sidecar blob/transfer APIs.
	AgentPort = 8081
	// Where a sidecar run as `probe` accepts connections.
	ProbePort = 8080
	// Where a workspace's sidecar serves, for the gateway to reach it.
	SidecarPort = 7070
	// Where a workspace's sidecar serves the agent over mTLS.
	SidecarAgentPort = 7071
	// Renew a running workspace's sidecar TLS certificate when less than this
	// much validity remains so long-running workspaces never expire silently.
	SidecarCertRenewBefore = 7 * 24 * time.Hour
	// Reason recorded when an administrator puts a worker in maintenance by hand.
	ManualMaintenance = "an administrator put the worker in maintenance"
)

// SidecarMount maps a workspace volume's virtual mount path to where the
// sidecar container mounts it on disk under /volumes/<index>.
type SidecarMount struct {
	Path string `json:"path"`
	Disk string `json:"disk"`
}

var reservedMountPrefixes = []string{
	"/bin", "/sbin", "/usr", "/lib", "/lib64", "/etc",
	"/proc", "/sys", "/dev", "/run", "/var/run", "/boot", "/root",
}

// ValidateMountPath ensures a volume mount path is canonical, free of
// traversal or delimiter injection, and outside reserved system directories.
func ValidateMountPath(p string) error {
	if p == "" || p[0] != '/' {
		return fmt.Errorf("mount path %q must be an absolute path", p)
	}
	for _, r := range p {
		if r <= 0x20 || r == 0x7f || r == ',' {
			return fmt.Errorf("mount path %q contains invalid characters", p)
		}
	}
	if strings.Contains(p, "..") || path.Clean(p) != p {
		return fmt.Errorf("mount path %q must be canonical without '..'", p)
	}
	if p == "/" {
		return fmt.Errorf("mount path %q is reserved", p)
	}
	for _, prefix := range reservedMountPrefixes {
		if p == prefix || strings.HasPrefix(p, prefix+"/") {
			return fmt.Errorf("mount path %q is under reserved path %s", p, prefix)
		}
	}
	return nil
}

// ValidateSubPath ensures a volume mount sub_path is empty or a clean relative
// path free of leading/trailing slashes, traversal ('..', '.'), backslashes,
// whitespace, commas, or control characters.
func ValidateSubPath(p string) error {
	if p == "" {
		return nil
	}
	if len(p) > 512 {
		return fmt.Errorf("sub_path exceeds 512 bytes")
	}
	if p[0] == '/' || p[len(p)-1] == '/' {
		return fmt.Errorf("sub_path %q must be a relative path without leading or trailing '/'", p)
	}
	for _, r := range p {
		if r <= 0x20 || r == 0x7f || unicode.IsControl(r) || unicode.IsSpace(r) || r == ',' || r == '\\' {
			return fmt.Errorf("sub_path %q contains invalid characters", p)
		}
	}
	if path.Clean(p) != p {
		return fmt.Errorf("sub_path %q must be canonical", p)
	}
	for seg := range strings.SplitSeq(p, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return fmt.Errorf("sub_path %q must not contain '.' or '..' segments", p)
		}
	}
	return nil
}

var claimNamePattern = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$`)

// ValidateClaimName checks that name is a valid Kubernetes DNS subdomain PVC name
// and does not collide with platform-managed "vol-*" claim names.
func ValidateClaimName(name string) error {
	if name == "" || len(name) > 253 || !claimNamePattern.MatchString(name) {
		return fmt.Errorf("external_claim %q must be a valid Kubernetes PVC name", name)
	}
	if strings.HasPrefix(name, "vol-") {
		return fmt.Errorf("external_claim %q cannot start with reserved prefix 'vol-'", name)
	}
	return nil
}

// SidecarServerName is the DNS SAN on a workspace sidecar's mTLS server certificate.
func SidecarServerName(workspace string) string {
	return "ws-" + workspace + ".idekube.internal"
}

// What a check of whether the cluster enforces network policies finds.
const (
	NetworkEnforced   = "enforced"
	NetworkUnenforced = "unenforced"
	NetworkUnknown    = "unknown"
)

// AcceleratorClass is a kind of device workspaces may request, e.g. one GPU model
// or an opaque fractional slice tier.
type AcceleratorClass struct {
	Name           string            `json:"name" pattern:"^[a-z0-9]([-a-z0-9]*[a-z0-9])?$" maxLength:"63" doc:"What templates name the class by." patternDescription:"lower-case letters, digits and dashes, starting and ending with a letter or digit"`
	Title          string            `json:"title" doc:"Shown to users, e.g. NVIDIA A100 80 GB."`
	Description    string            `json:"description,omitempty" maxLength:"256" doc:"Optional tier description shown to users (e.g. workload suitability or slice size), never exposing raw Kubernetes resource names."`
	Resource       string            `json:"resource" minLength:"1" doc:"Extended resource the devices are requested under, e.g. nvidia.com/gpu."`
	ExtraResources map[string]int64  `json:"extra_resources,omitempty" advanced:"true" doc:"Additional Kubernetes extended resources requested per device unit (e.g. huawei.com/Ascend910B3-memory: 16000 or nvidia.com/gpumem: 16000)."`
	SchedulerName  string            `json:"scheduler_name,omitempty" advanced:"true" maxLength:"63" doc:"Optional Kubernetes pod schedulerName for this class, e.g. hami-scheduler."`
	Annotations    map[string]string `json:"annotations,omitempty" advanced:"true" doc:"Optional Pod template annotations for this class, e.g. nvidia.com/use-gputype: A100."`
	RuntimeClass   string            `json:"runtime_class" advanced:"true" doc:"RuntimeClass the devices need, unless the template names a runtime."`
	NodeSelector   map[string]string `json:"node_selector" doc:"Labels of the nodes that have the devices."`
	Tolerations    []Toleration      `json:"tolerations" advanced:"true" doc:"Taints of those nodes that workspaces tolerate."`
}

// UnitResources returns the Kubernetes extended resources requested per device
// unit of this class.
func (a AcceleratorClass) UnitResources() map[string]int64 {
	out := make(map[string]int64, 1+len(a.ExtraResources))
	if a.Resource != "" {
		out[a.Resource] = 1
	}
	for k, v := range a.ExtraResources {
		if v > 0 {
			// If ExtraResources repeats a.Resource, it explicitly sets the per-unit
			// quantity (supporting single-resource multi-unit plugins).
			out[k] = v
		}
	}
	return out
}

// NeedsSliceFeature reports whether this class relies on accelerator.slices.v1
// capabilities (extra resources, custom schedulerName, or pod annotations).
func (a AcceleratorClass) NeedsSliceFeature() bool {
	return len(a.ExtraResources) > 0 || a.SchedulerName != "" || len(a.Annotations) > 0
}

// PoolKey encodes this class's NodeSelector and Tolerations into a canonical
// string so sibling slice classes targeting the same node pool share physical
// resource capacity accounting. Empty when both are empty.
func (a AcceleratorClass) PoolKey() string {
	if len(a.NodeSelector) == 0 && len(a.Tolerations) == 0 {
		return ""
	}
	type poolSpec struct {
		S [][2]string  `json:"s,omitempty"`
		T []Toleration `json:"t,omitempty"`
	}
	var spec poolSpec
	if len(a.NodeSelector) > 0 {
		keys := slices.Sorted(maps.Keys(a.NodeSelector))
		spec.S = make([][2]string, len(keys))
		for i, k := range keys {
			spec.S[i] = [2]string{k, a.NodeSelector[k]}
		}
	}
	if len(a.Tolerations) > 0 {
		tols := slices.Clone(a.Tolerations)
		slices.SortFunc(tols, func(x, y Toleration) int {
			return cmp.Or(
				strings.Compare(x.Key, y.Key),
				strings.Compare(x.Operator, y.Operator),
				strings.Compare(x.Value, y.Value),
				strings.Compare(x.Effect, y.Effect),
			)
		})
		spec.T = slices.Compact(tols)
	}
	raw, err := json.Marshal(spec)
	if err != nil {
		panic(err)
	}
	return string(raw)
}

type Toleration struct {
	Key      string `json:"key"`
	Operator string `json:"operator" enum:"Exists,Equal"`
	Value    string `json:"value"`
	Effect   string `json:"effect" enum:",NoSchedule,PreferNoSchedule,NoExecute" doc:"Empty tolerates every effect."`
}

// VolumeClass is a kind of storage volumes may be created in.
type VolumeClass struct {
	Name         string `json:"name" pattern:"^[a-z0-9]([-a-z0-9]*[a-z0-9])?$" maxLength:"63" doc:"What users and templates name the class by." patternDescription:"lower-case letters, digits and dashes, starting and ending with a letter or digit"`
	Title        string `json:"title" doc:"Shown to users, e.g. Fast SSD."`
	StorageClass string `json:"storage_class" doc:"Kubernetes StorageClass of the claims; empty defers to the cluster default."`
	Expandable   bool   `json:"expandable" doc:"Whether the StorageClass allows volumes to grow."`
	Shared       bool   `json:"shared" doc:"Whether several workspaces may mount a volume at once, which the StorageClass must support (ReadWriteMany). Volumes keep what they were made with."`
}

// CapacityConfig caps the logical resources a worker may allocate, independent
// of what its cluster reports (for instance when several workers share one
// physical Kubernetes cluster). Zero or omitted leaves that resource uncapped.
type CapacityConfig struct {
	CPUm         int64            `json:"cpu_m" unit:"millicores" minimum:"0" doc:"Logical CPU ceiling (in millicores) for this worker's pod requests; workspace limits may reach this times cpu_overcommit. 0 trusts the cluster's reported CPU."`
	MemoryMB     int64            `json:"memory_mb" unit:"mebibytes" minimum:"0" doc:"Logical memory ceiling (in MiB) for this worker's pod requests; workspace limits may reach this times memory_overcommit. 0 trusts the cluster's reported memory."`
	StorageMB    int64            `json:"storage_mb" unit:"mebibytes" minimum:"0" doc:"Logical total volume storage ceiling (in MiB) placed on this worker. 0 imposes no limit."`
	Accelerators map[string]int64 `json:"accelerators" doc:"Logical device ceiling per accelerator class; omitted classes trust the cluster's reported capacity, 0 disallows the class on this worker."`
}

// HasLimits reports whether any logical capacity ceiling is configured.
func (c CapacityConfig) HasLimits() bool {
	return c.CPUm > 0 || c.MemoryMB > 0 || c.StorageMB > 0 || len(c.Accelerators) > 0
}

// Config is how a worker runs workspaces. The control plane keeps defaults for
// every worker and each worker's overrides, and sends the agent the result.
type Config struct {
	ImagePullPolicy  string             `json:"image_pull_policy" advanced:"true" enum:"Always,IfNotPresent"`
	ImagePullSecrets []string           `json:"image_pull_secrets" advanced:"true"`
	RegistryMirrors  map[string]string  `json:"registry_mirrors" advanced:"true" doc:"Registry host -> mirror prefix, for air-gapped clusters."`
	CPUOvercommit    float64            `json:"cpu_overcommit" minimum:"1" maximum:"100" doc:"How many times the cluster's CPU the limits of its workspaces may add up to: each requests its limit divided by this from the scheduler."`
	MemoryOvercommit float64            `json:"memory_overcommit" minimum:"1" maximum:"100" doc:"Same, for memory. Past 1 a workspace may be killed for memory another one uses."`
	Capacity         CapacityConfig     `json:"capacity" doc:"Logical resource limits for this worker, independent of the cluster's reported capacity (for workers sharing one physical cluster)."`
	StopTimeoutS     int32              `json:"stop_timeout_s" unit:"seconds" minimum:"0" maximum:"86400" doc:"Time before the agent force-deletes a terminating pod that has never been assigned to a node. Set to 0 to disable."`
	NodeSelector     map[string]string  `json:"node_selector" advanced:"true"`
	Accelerators     []AcceleratorClass `json:"accelerators" doc:"Device classes templates may request."`
	Runtimes         []string           `json:"runtimes" advanced:"true" doc:"RuntimeClasses templates may name, e.g. gvisor or kata."`
	VolumeClasses    []VolumeClass      `json:"volume_classes" minItems:"1" doc:"Kinds of storage volumes may be created in; the first is the default."`
	Networks         []string           `json:"networks" advanced:"true" doc:"Multus NetworkAttachmentDefinitions templates may attach workspaces to."`
	Sidecar          SidecarConfig      `json:"sidecar" advanced:"true"`
	DNS              DNSConfig          `json:"dns" advanced:"true" doc:"Where workspaces resolve names: a workspace whose network is restricted reaches it alone on port 53."`
	Agent            AgentConfig        `json:"agent" advanced:"true"`
	// Where the workspaces of the worker reach the object store, when not at
	// its endpoint, e.g. from another network.
	ObjectStorageEndpoint string `json:"object_storage_endpoint" advanced:"true" doc:"Where the workspaces of the worker reach the object store, when not at its endpoint; empty takes the endpoint."`
}

// AgentConfig is how a worker's agents follow the control plane's release.
type AgentConfig struct {
	AutoUpgrade bool   `json:"auto_upgrade" doc:"The agents roll themselves out to the control plane's release, where their chart allows it; otherwise the worker is upgraded with its chart."`
	Image       string `json:"image" doc:"The image they upgrade to; empty is theirs, of the control plane's release."`
}

// DNSConfig is the DNS servers of a worker's cluster, as network policies
// name them.
type DNSConfig struct {
	Namespace string            `json:"namespace" doc:"Namespace of the cluster's DNS pods."`
	PodLabels map[string]string `json:"pod_labels" doc:"Labels of the cluster's DNS pods."`
	CIDRs     []string          `json:"cidrs" doc:"Addresses of DNS servers outside the cluster's pods, e.g. a node-local cache at 169.254.20.10/32."`
}

// SidecarConfig is how the sidecar next to every workspace runs.
type SidecarConfig struct {
	Image     string `json:"image" doc:"Empty runs the sidecar matching the worker's agent release (or the control plane's when unknown). Applies to workspaces as they start."`
	RunAsUser int64  `json:"run_as_user" minimum:"1" doc:"User the sidecar runs as: that of the workspace image, so that the files it writes are the user's."`
}

// VolumeClass finds an offered volume class by name.
func (c Config) VolumeClass(name string) (VolumeClass, bool) {
	i := slices.IndexFunc(c.VolumeClasses, func(v VolumeClass) bool { return v.Name == name })
	if i < 0 {
		return VolumeClass{}, false
	}
	return c.VolumeClasses[i], true
}

// DefaultVolumeClass is the class of a volume that names none.
func (c Config) DefaultVolumeClass() string {
	return c.VolumeClasses[0].Name
}

const (
	maxExtraResourcePerUnit = int64(1) << 50
	maxAnnotationKeyLen     = 317
	maxAnnotationValueLen   = 4096
)

var (
	dnsLabelPattern  = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)
	builtinResources = map[string]bool{
		"cpu":               true,
		"memory":            true,
		"ephemeral-storage": true,
		"storage":           true,
	}
)

// IsReservedPodAnnotation reports whether key belongs to a platform- or
// cluster-managed annotation namespace that accelerator classes may not set.
func IsReservedPodAnnotation(key string) bool {
	lower := strings.ToLower(key)
	prefix, _, hasSlash := strings.Cut(lower, "/")
	if !hasSlash {
		return false
	}
	return prefix == "idekube.io" || strings.HasSuffix(prefix, ".idekube.io") ||
		prefix == "kubernetes.io" || strings.HasSuffix(prefix, ".kubernetes.io") ||
		prefix == "k8s.io" || strings.HasSuffix(prefix, ".k8s.io") ||
		prefix == "k8s.v1.cni.cncf.io"
}

func validateExtendedResourceName(name string) error {
	if name == "" {
		return fmt.Errorf("resource name must not be empty")
	}
	for _, r := range name {
		if r <= 0x20 || r == 0x7f {
			return fmt.Errorf("resource name %q contains invalid characters", name)
		}
	}
	lower := strings.ToLower(name)
	if builtinResources[lower] || strings.HasPrefix(lower, "requests.") || strings.HasPrefix(lower, "limits.") {
		return fmt.Errorf("resource %q cannot be a built-in Kubernetes resource", name)
	}
	return nil
}

// Validate enforces invariants on worker configuration that JSON Schema cannot
// express, including accelerator uniqueness, positive extended resource units,
// valid scheduler names, and reserved pod annotation guards.
func (c Config) Validate() error {
	seen := make(map[string]bool, len(c.Accelerators))
	for i, a := range c.Accelerators {
		if seen[a.Name] {
			return fmt.Errorf("accelerators[%d]: duplicate accelerator class %q", i, a.Name)
		}
		seen[a.Name] = true
		if err := validateExtendedResourceName(a.Resource); err != nil {
			return fmt.Errorf("accelerators[%q].resource: %w", a.Name, err)
		}
		for _, k := range slices.Sorted(maps.Keys(a.ExtraResources)) {
			v := a.ExtraResources[k]
			if err := validateExtendedResourceName(k); err != nil {
				return fmt.Errorf("accelerators[%q].extra_resources: %w", a.Name, err)
			}
			if v < 1 || v > maxExtraResourcePerUnit {
				return fmt.Errorf("accelerators[%q].extra_resources[%q]: quantity %d must be between 1 and %d",
					a.Name, k, v, maxExtraResourcePerUnit)
			}
		}
		if a.SchedulerName != "" && (len(a.SchedulerName) > 63 || !dnsLabelPattern.MatchString(a.SchedulerName)) {
			return fmt.Errorf("accelerators[%q].scheduler_name: %q must be a valid DNS label", a.Name, a.SchedulerName)
		}
		for _, k := range slices.Sorted(maps.Keys(a.Annotations)) {
			v := a.Annotations[k]
			if k == "" || len(k) > maxAnnotationKeyLen {
				return fmt.Errorf("accelerators[%q].annotations: invalid annotation key %q", a.Name, k)
			}
			for _, r := range k {
				if r <= 0x20 || r == 0x7f {
					return fmt.Errorf("accelerators[%q].annotations: key %q contains invalid characters", a.Name, k)
				}
			}
			if IsReservedPodAnnotation(k) {
				return fmt.Errorf("accelerators[%q].annotations: key %q uses a reserved prefix", a.Name, k)
			}
			if len(v) > maxAnnotationValueLen {
				return fmt.Errorf("accelerators[%q].annotations[%q]: value exceeds %d bytes", a.Name, k, maxAnnotationValueLen)
			}
			for _, r := range v {
				if r < 0x20 || r == 0x7f {
					return fmt.Errorf("accelerators[%q].annotations[%q]: value contains control characters", a.Name, k)
				}
			}
		}
	}
	if c.Capacity.CPUm < 0 {
		return fmt.Errorf("capacity.cpu_m: %d must be non-negative", c.Capacity.CPUm)
	}
	if c.Capacity.MemoryMB < 0 {
		return fmt.Errorf("capacity.memory_mb: %d must be non-negative", c.Capacity.MemoryMB)
	}
	if c.Capacity.StorageMB < 0 {
		return fmt.Errorf("capacity.storage_mb: %d must be non-negative", c.Capacity.StorageMB)
	}
	for _, k := range slices.Sorted(maps.Keys(c.Capacity.Accelerators)) {
		v := c.Capacity.Accelerators[k]
		if strings.TrimSpace(k) == "" {
			return fmt.Errorf("capacity.accelerators: accelerator class name must not be empty")
		}
		if v < 0 {
			return fmt.Errorf("capacity.accelerators[%q]: limit %d must be non-negative", k, v)
		}
	}
	return nil
}

// Accelerator finds an offered device class by name.
func (c Config) Accelerator(name string) (AcceleratorClass, bool) {
	i := slices.IndexFunc(c.Accelerators, func(a AcceleratorClass) bool { return a.Name == name })
	if i < 0 {
		return AcceleratorClass{}, false
	}
	return c.Accelerators[i], true
}

// NeedsSliceFeature reports whether any named accelerator class uses
// accelerator.slices.v1 fields (extra_resources, scheduler_name, annotations).
func (c Config) NeedsSliceFeature(classes []string) bool {
	for _, name := range classes {
		if class, ok := c.Accelerator(name); ok && class.NeedsSliceFeature() {
			return true
		}
	}
	return false
}

// AcceleratorPlan is the combined scheduling requirements of one or more
// accelerator classes on a worker.
type AcceleratorPlan struct {
	RuntimeClass  string
	SchedulerName string
	Annotations   map[string]string
	NodeSelector  map[string]string
	Tolerations   []Toleration
}

// AcceleratorConflict is reported when two requested accelerator classes cannot
// be scheduled together on a single workspace.
const AcceleratorConflict = "selected accelerator classes cannot be combined on one workspace"

// ResolveAccelerators checks that every named class is offered and that their
// node selectors, runtime classes, scheduler names, and annotations do not
// conflict. It returns an empty problem string when the combination is valid.
func (c Config) ResolveAccelerators(runtime string, classes []string) (AcceleratorPlan, string) {
	classSelector := map[string]string{}
	var chosenRuntime string
	var chosenScheduler string
	var annotations map[string]string
	var tolerations []Toleration
	for _, name := range classes {
		class, ok := c.Accelerator(name)
		if !ok {
			return AcceleratorPlan{}, fmt.Sprintf("accelerator class %q", name)
		}
		if runtime == "" && class.RuntimeClass != "" {
			if chosenRuntime != "" && chosenRuntime != class.RuntimeClass {
				return AcceleratorPlan{}, AcceleratorConflict
			}
			chosenRuntime = class.RuntimeClass
		}
		if class.SchedulerName != "" {
			if chosenScheduler != "" && chosenScheduler != class.SchedulerName {
				return AcceleratorPlan{}, AcceleratorConflict
			}
			chosenScheduler = class.SchedulerName
		}
		for _, k := range slices.Sorted(maps.Keys(class.Annotations)) {
			v := class.Annotations[k]
			if annotations == nil {
				annotations = map[string]string{}
			}
			if prev, exists := annotations[k]; exists && prev != v {
				return AcceleratorPlan{}, AcceleratorConflict
			}
			annotations[k] = v
		}
		for _, k := range slices.Sorted(maps.Keys(class.NodeSelector)) {
			v := class.NodeSelector[k]
			if prev, exists := classSelector[k]; exists && prev != v {
				return AcceleratorPlan{}, AcceleratorConflict
			}
			classSelector[k] = v
		}
		for _, t := range class.Tolerations {
			if !slices.Contains(tolerations, t) {
				tolerations = append(tolerations, t)
			}
		}
	}
	selector := maps.Clone(c.NodeSelector)
	if selector == nil && len(classSelector) > 0 {
		selector = map[string]string{}
	}
	maps.Copy(selector, classSelector)
	return AcceleratorPlan{
		RuntimeClass:  cmp.Or(runtime, chosenRuntime),
		SchedulerName: chosenScheduler,
		Annotations:   annotations,
		NodeSelector:  selector,
		Tolerations:   tolerations,
	}, ""
}

// Requests is what a workspace of these limits asks the scheduler for.
func (c Config) Requests(cpuM, memoryMB int64) (cpu, memory int64) {
	of := func(limit int64, overcommit float64) int64 {
		return max(1, int64(math.Ceil(float64(limit)/max(overcommit, 1))))
	}
	return of(cpuM, c.CPUOvercommit), of(memoryMB, c.MemoryOvercommit)
}

// Offers reports whether templates may name runtime.
func (c Config) Offers(runtime string) bool {
	return runtime == "" || slices.Contains(c.Runtimes, runtime)
}

func DefaultConfig() Config {
	return Config{
		ImagePullPolicy: "IfNotPresent", ImagePullSecrets: []string{},
		RegistryMirrors: map[string]string{}, CPUOvercommit: 10, MemoryOvercommit: 4,
		Capacity:     CapacityConfig{Accelerators: map[string]int64{}},
		StopTimeoutS: 60,
		NodeSelector: map[string]string{},
		Accelerators: []AcceleratorClass{{
			Name: "nvidia", Title: "NVIDIA GPU", Resource: "nvidia.com/gpu",
			ExtraResources: map[string]int64{}, Annotations: map[string]string{},
			NodeSelector: map[string]string{}, Tolerations: []Toleration{},
		}},
		Runtimes:      []string{},
		VolumeClasses: []VolumeClass{{Name: "standard", Title: "Standard", Expandable: true}},
		Networks:      []string{},
		Sidecar:       SidecarConfig{RunAsUser: 1000},
		DNS:           DNSConfig{Namespace: "kube-system", PodLabels: map[string]string{"k8s-app": "kube-dns"}, CIDRs: []string{}},
	}
}
