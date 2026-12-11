// Package kubernetes is how an agent drives the cluster it runs in.
package kubernetes

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	otelcodes "go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	"golang.org/x/sync/singleflight"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	appsv1ac "k8s.io/client-go/applyconfigurations/apps/v1"
	corev1ac "k8s.io/client-go/applyconfigurations/core/v1"
	metav1ac "k8s.io/client-go/applyconfigurations/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/idekube-project/idekube-platform/backend/core/logging"
	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/worker"
	"github.com/idekube-project/idekube-platform/backend/worker/link"
)

const (
	fieldManager  = "idekube"
	namespaceFile = "/var/run/secrets/kubernetes.io/serviceaccount/namespace"
	// Reconciliations run in batches alongside usage scrapes and watches.
	clientQPS   = 200
	clientBurst = 400
)

// ConnectOptions configures Kubernetes API rate limits and kubelet scraping.
type ConnectOptions struct {
	QPS                float32
	Burst              int
	KubeletInsecureTLS bool
}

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
	client kubernetes.Interface
	// Dedicated client for leader election so lease renewals cannot be starved
	// by reconciliation bursts or usage scrapes.
	leadClient kubernetes.Interface
	// Direct kubelet HTTP client (bearer SA token + cluster CA, decoupled from
	// kube-apiserver reconcile QPS) for least-privilege nodes/stats scraping.
	kubeletClient *http.Client
	scrapeNode    func(ctx context.Context, node *corev1.Node) ([]byte, error)
	namespace     string
	// Where the sidecars of workspaces reach the agent.
	agentURL string
	agent    Agent
	// Tries a connection; tests replace it.
	dial func(ctx context.Context, address string) error
	// Clock for termination-timeout checks; tests replace it.
	now    func() time.Time
	config atomic.Pointer[worker.Config]
	views  atomic.Pointer[views]
	// The worker served, once the control plane said.
	worker              atomic.Pointer[string]
	hasSharedGuard      atomic.Bool
	guardGroup          singleflight.Group
	guardEpoch          atomic.Uint64
	guardMu             sync.Mutex
	guardPendingCovered map[string]struct{}
	kubeletTLSErrLogged atomic.Bool
	// Whether it reads what workspaces use, which its chart may not let it.
	usage  bool
	sample sampler
	// Registered adopted external PVCs (claim name -> volume metadata) observed
	// strictly read-only by Watch and Statuses.
	extMu      sync.RWMutex
	extByClaim map[string]worker.ExternalVolume
	// Notified when ready sharding-capable agent peers change.
	peersChanged atomic.Pointer[func()]
}

// SampleUsage has the driver tell what workspaces use: feature usage.
func (d *Driver) SampleUsage() { d.usage = true }

// Connect uses the in-cluster service account, or else the kubeconfig.
func Connect(namespace, agentURL string, agent Agent) (*Driver, error) {
	return ConnectWithOptions(namespace, agentURL, agent, ConnectOptions{})
}

// ConnectWithOptions connects to the cluster with explicit API rate-limit and
// kubelet TLS options; zero values use defaults (QPS=200, Burst=400).
func ConnectWithOptions(namespace, agentURL string, agent Agent, opts ConnectOptions) (*Driver, error) {
	cfg, err := rest.InClusterConfig()
	if errors.Is(err, rest.ErrNotInCluster) {
		cfg, err = clientcmd.NewNonInteractiveDeferredLoadingClientConfig(
			clientcmd.NewDefaultClientConfigLoadingRules(), &clientcmd.ConfigOverrides{}).ClientConfig()
	}
	if err != nil {
		return nil, err
	}
	qps, burst := opts.QPS, opts.Burst
	if qps <= 0 {
		qps = clientQPS
	}
	if burst <= 0 {
		burst = clientBurst
	}
	cfg.QPS = qps
	cfg.Burst = burst
	client, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return nil, err
	}
	leadClient, err := kubernetes.NewForConfig(rest.CopyConfig(cfg))
	if err != nil {
		return nil, err
	}
	kubeletCfg := rest.CopyConfig(cfg)
	kubeletCfg.QPS = -1
	if opts.KubeletInsecureTLS {
		kubeletCfg.Insecure = true
		kubeletCfg.CAFile = ""
		kubeletCfg.CAData = nil
	}
	kubeletTransport, err := rest.TransportFor(kubeletCfg)
	if err != nil {
		return nil, fmt.Errorf("configuring kubelet HTTP transport: %w", err)
	}
	d := WithClient(client, namespace, agentURL, agent)
	d.leadClient = leadClient
	d.kubeletClient = &http.Client{Transport: kubeletTransport}
	return d, nil
}

// WithClient uses a given client, e.g. a fake one, in namespace.
func WithClient(client kubernetes.Interface, namespace, agentURL string, agent Agent) *Driver {
	d := &Driver{client: client, namespace: namespace, agentURL: agentURL, agent: agent, dial: dial}
	d.scrapeNode = d.scrapeKubelet
	return d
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

func (d *Driver) clock() time.Time {
	if d.now != nil {
		return d.now()
	}
	return time.Now()
}

// terminationStartedAt returns when Kubernetes initiated pod termination.
// Kubernetes sets DeletionTimestamp to request_time + DeletionGracePeriodSeconds.
func terminationStartedAt(pod *corev1.Pod) time.Time {
	if pod == nil || pod.DeletionTimestamp == nil {
		return time.Time{}
	}
	started := pod.DeletionTimestamp.Time
	if pod.DeletionGracePeriodSeconds != nil && *pod.DeletionGracePeriodSeconds > 0 {
		started = started.Add(-time.Duration(*pod.DeletionGracePeriodSeconds) * time.Second)
	}
	return started
}

// forceDeleteStuckPods force-deletes pods of workspaceID that have been
// terminating past the worker's configured stop_timeout_s. It never deletes
// foreign pods and tolerates missing pods:delete RBAC on un-upgraded clusters.
func (d *Driver) forceDeleteStuckPods(ctx context.Context, workspaceID string, pods []*corev1.Pod) (string, error) {
	for _, pod := range pods {
		if d.foreignAgent(pod) {
			return "", fmt.Errorf("%w: workspace %s pod belongs to another worker", worker.ErrForeignObject, workspaceID)
		}
	}
	timeout := time.Duration(d.settings().StopTimeoutS) * time.Second
	if timeout <= 0 {
		return "", nil
	}
	now := d.clock()
	var msg string
	for _, pod := range pods {
		started := terminationStartedAt(pod)
		if started.IsZero() {
			continue
		}
		elapsed := now.Sub(started)
		if elapsed < timeout {
			continue
		}
		zero := int64(0)
		opts := metav1.DeleteOptions{GracePeriodSeconds: &zero}
		if pod.UID != "" {
			uid := pod.UID
			opts.Preconditions = &metav1.Preconditions{UID: &uid}
		}
		err := d.client.CoreV1().Pods(d.namespace).Delete(ctx, pod.Name, opts)
		switch {
		case err == nil:
			logging.For("kubernetes").WarnContext(ctx, "force-deleted stuck terminating workspace pod",
				"workspace", workspaceID, "pod", pod.Name, "elapsed", elapsed.Round(time.Second), "timeout", timeout)
			if msg == "" {
				msg = "forcing unresponsive workspace pod to stop"
			}
		case apierrors.IsNotFound(err), apierrors.IsConflict(err):
			// Already removed or replaced by a pod with a different UID.
		case apierrors.IsForbidden(err):
			logging.For("kubernetes").WarnContext(ctx, "cannot force-delete stuck terminating workspace pod; agent RBAC lacks pods delete permission",
				"workspace", workspaceID, "pod", pod.Name, "elapsed", elapsed.Round(time.Second), "timeout", timeout)
			msg = "waiting for pod to terminate (agent lacks permission to force-delete)"
		default:
			return "", err
		}
	}
	return msg, nil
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

// Features are what the driver does besides applying its kinds.
func (d *Driver) Features() []worker.Feature {
	features := []worker.Feature{
		worker.Gang, worker.ReadOnlyMounts, worker.SharedVolumes, worker.ExistingVolumes, worker.VolumeClones,
		worker.VolumeTransfers, worker.Bandwidth, worker.StrictIdle, worker.MultiAccelerator, worker.SidecarMTLS,
		worker.TaskRoot, worker.ExternalVolumes, worker.ExternalVolumeWatch, worker.AcceleratorSlices, worker.MountSubPath,
	}
	if d.usage {
		features = append(features, worker.Usage, worker.Meter)
	}
	return features
}

// Healthy checks that cluster informers have synced and the Kubernetes API
// server answers a lightweight readiness probe.
func (d *Driver) Healthy(ctx context.Context) error {
	if !d.Watched() {
		return errors.New("cluster informers are not synced")
	}
	if d.client == nil {
		return errors.New("kubernetes client is not initialized")
	}
	if rc := d.client.Discovery().RESTClient(); rc != nil {
		return rc.Get().AbsPath("/readyz").Do(ctx).Error()
	}
	_, err := d.client.Discovery().ServerVersion()
	return err
}

// Routines are what its features have the leading agent do on its own.
func (d *Driver) Routines() []worker.Routine {
	return []worker.Routine{
		// A member's pod that is made again, e.g. after its node failed, finds
		// the others there and goes at once.
		{Name: worker.Gang.Name, Every: time.Minute, Do: d.Ungate},
	}
}

// Identify tells the driver which worker it serves, as the control plane
// said: the objects it makes carry it.
func (d *Driver) Identify(worker string) {
	if worker != "" {
		d.worker.Store(&worker)
	}
}

// stamp is what a resource's objects carry besides what they are built
// from: the worker, and the generation of the row they were applied from.
func (d *Driver) stamp(generation uint64) (labels, annotations map[string]string) {
	labels = map[string]string{}
	if w := d.worker.Load(); w != nil && *w != "" {
		labels[WorkerLabel] = *w
	}
	return labels, map[string]string{GenerationAnnotation: strconv.FormatUint(generation, 10)}
}

// foreignWorker reports whether obj carries an explicit idekube.io/worker
// label that does not belong to this worker. When this driver has not yet
// been identified, any explicit WorkerLabel fails closed as foreign.
func (d *Driver) foreignWorker(obj metav1.Object) (string, bool) {
	if obj == nil {
		return "", false
	}
	owner := obj.GetLabels()[WorkerLabel]
	if owner == "" {
		return "", false
	}
	self := d.worker.Load()
	if self == nil || *self == "" || owner != *self {
		return owner, true
	}
	return "", false
}

// foreignAgent reports whether obj belongs to another worker or (when it has
// no WorkerLabel, such as a Pod) another Helm agent installation.
func (d *Driver) foreignAgent(obj metav1.Object) bool {
	if obj == nil {
		return false
	}
	if _, foreign := d.foreignWorker(obj); foreign {
		return true
	}
	if obj.GetLabels()[WorkerLabel] != "" {
		return false
	}
	want := d.agent.Owned()[AgentLabel]
	got := obj.GetLabels()[AgentLabel]
	return want != "" && got != "" && got != want
}

// ApplyWorkspace runs a workspace, or for a stopped one removes everything
// but its volumes, so that the cluster only holds objects for what runs.
func (d *Driver) ApplyWorkspace(ctx context.Context, spec *workerv1.WorkspaceSpec, generation uint64) (obs *workerv1.Observation, err error) {
	ctx, span := otel.Tracer("idekube").Start(ctx, "kubernetes.ApplyWorkspace",
		trace.WithAttributes(
			attribute.String("workspace.id", spec.Id),
			attribute.Bool("workspace.running", spec.Running),
			attribute.Int64("generation", int64(generation)),
		),
	)
	defer func() {
		if err != nil {
			span.RecordError(err)
			span.SetStatus(otelcodes.Error, err.Error())
		} else if obs != nil {
			span.SetAttributes(attribute.String("observation.phase", obs.Phase.String()))
		}
		span.End()
	}()
	client, ns := d.client, d.namespace
	if !spec.Running {
		gone, msg, err := d.teardown(ctx, spec.Id)
		if err != nil || !gone {
			return worker.Seen(workerv1.Phase_PHASE_PENDING, msg), err
		}
		return worker.Seen(workerv1.Phase_PHASE_STOPPED, ""), nil
	}
	objects, err := BuildWorkspace(spec, d.settings(), ns, d.agentURL, d.agent.Owned())
	if err == nil {
		objects.NetworkPolicy, err = BuildNetworkPolicy(spec, ns, d.agent, d.settings().DNS)
	}
	if unoffered, ok := errors.AsType[Unoffered](err); ok {
		return worker.Seen(workerv1.Phase_PHASE_FAILED, unoffered.Error()), nil
	}
	if err != nil {
		return nil, err
	}
	stamped, annotations := d.stamp(generation)
	if existing, err := d.statefulSet(ctx, spec.Id); err != nil {
		return nil, err
	} else if existing != nil {
		if owner, foreign := d.foreignWorker(existing); foreign {
			return nil, fmt.Errorf("%w: workspace %s belongs to worker %s", worker.ErrForeignObject, spec.Id, owner)
		}
	}
	objects.StatefulSet.WithLabels(stamped).WithAnnotations(annotations)
	if objects.NetworkPolicy != nil {
		objects.NetworkPolicy.WithLabels(stamped)
	}
	// The policy comes first: the pod never runs without it.
	if objects.NetworkPolicy == nil {
		if err = d.ensureSharedSidecarGuard(ctx); err == nil {
			err = d.unrestrict(ctx, spec.Id)
		}
	} else {
		if err = d.applyNetworkPolicy(ctx, objects.NetworkPolicy); err == nil {
			err = d.removeSharedSidecarGuardIfCovered(ctx, spec.Id)
		}
	}
	if rejected(err) {
		logging.For("kubernetes").WarnContext(ctx, "cluster rejected workspace network policy", "workspace", spec.Id, "error", err)
		return worker.Seen(workerv1.Phase_PHASE_FAILED, "network isolation rules could not be applied; contact an administrator"), nil
	}
	if err != nil {
		return nil, err
	}
	var current *appsv1.StatefulSet
	var existingSecret *corev1.Secret
	keepExistingSecret := false
	if objects.Secret != nil {
		current, err = d.statefulSet(ctx, spec.Id)
		if err != nil {
			return nil, err
		}
		existingSecret, err = d.secret(ctx, spec.Id)
		if err != nil {
			return nil, err
		}
		objects.Secret.WithLabels(stamped)
		keepExistingSecret = secretCurrent(existingSecret, spec.Id, spec.SidecarTls.CaCert, time.Now(), worker.SidecarCertRenewBefore)
		if !keepExistingSecret {
			if current != nil && current.UID != "" {
				objects.Secret.OwnerReferences = nil
				objects.Secret.WithOwnerReferences(metav1ac.OwnerReference().
					WithAPIVersion("apps/v1").WithKind("StatefulSet").WithName(current.Name).WithUID(current.UID))
			}
			if _, err := client.CoreV1().Secrets(ns).Apply(ctx, objects.Secret, applyOptions); err != nil {
				if rejected(err) {
					logging.For("kubernetes").WarnContext(ctx, "cluster rejected workspace secret", "workspace", spec.Id, "error", err)
					return worker.Seen(workerv1.Phase_PHASE_FAILED, "workspace configuration was rejected; contact an administrator"), nil
				}
				return nil, err
			}
		}
	}
	set, waitMsg, err := d.run(ctx, spec.Id, objects.StatefulSet, annotations[GenerationAnnotation])
	if rejected(err) {
		logging.For("kubernetes").WarnContext(ctx, "cluster rejected workspace", "workspace", spec.Id, "error", err)
		return worker.Seen(workerv1.Phase_PHASE_FAILED, "workspace configuration was rejected; contact an administrator"), nil
	}
	if err != nil || set == nil {
		if waitMsg == "" {
			waitMsg = "waiting for the previous instance to stop"
		}
		return worker.Seen(workerv1.Phase_PHASE_PENDING, waitMsg), err
	}
	if objects.Secret != nil {
		needsOwnerRef := !keepExistingSecret && (current == nil || current.UID != set.UID)
		if keepExistingSecret && !hasStatefulSetOwnerRef(existingSecret, set) {
			// Keep the valid certificate data intact and only attach the OwnerReference.
			objects.Secret.Data = nil
			objects.Secret.WithData(existingSecret.Data)
			needsOwnerRef = true
		}
		if needsOwnerRef {
			// Owned by the StatefulSet so Kubernetes garbage-collects it on stop or delete.
			objects.Secret.OwnerReferences = nil
			objects.Secret.WithOwnerReferences(metav1ac.OwnerReference().
				WithAPIVersion("apps/v1").WithKind("StatefulSet").WithName(set.Name).WithUID(set.UID))
			if _, err := client.CoreV1().Secrets(ns).Apply(ctx, objects.Secret, applyOptions); err != nil {
				return nil, err
			}
		}
	}
	if objects.Service != nil {
		// Owned by the StatefulSet, it goes with it.
		objects.Service.WithLabels(stamped).WithOwnerReferences(metav1ac.OwnerReference().
			WithAPIVersion("apps/v1").WithKind("StatefulSet").WithName(set.Name).WithUID(set.UID))
		if _, err := client.CoreV1().Services(ns).Apply(ctx, objects.Service, applyOptions); err != nil {
			return nil, err
		}
	}
	pods, err := d.pods(ctx, spec.Id)
	if err != nil {
		return nil, err
	}
	obs = workspaceState(set, pods)
	if obs.Phase == workerv1.Phase_PHASE_FAILED {
		for _, pod := range pods {
			if container, reason, detail, ok := podFailureDetail(pod); ok {
				logging.For("kubernetes").WarnContext(ctx, "workspace pod failed to start",
					"workspace", spec.Id, "pod", pod.Name, "container", container, "reason", reason, "detail", detail)
				break
			}
		}
	}
	return obs, nil
}

// run brings a workspace's StatefulSet to desired, never with two pods at
// once, as volumes are ReadWriteOnce: one of another spec is scaled to zero
// first, and the new one starts only once the cluster holds no pod of the
// workspace. Of the same spec, only what changed in its metadata is
// applied, e.g. a new generation: its pod stays as it is, and what changed
// since, the worker's settings or the agent itself, waits for the
// workspace's next start. Nil while the previous pod is ending.
func (d *Driver) run(ctx context.Context, id string, desired *appsv1ac.StatefulSetApplyConfiguration, generation string,
) (*appsv1.StatefulSet, string, error) {
	sets := d.client.AppsV1().StatefulSets(d.namespace)
	name := WorkspaceName(id)
	current, err := d.statefulSet(ctx, id)
	if err != nil {
		return nil, "", err
	}
	// When synced informers report no StatefulSet, confirm directly against
	// the API server before skipping scale-to-zero and applying replicas=1:
	// a timed-out prior Apply may have created a StatefulSet not yet in cache.
	if current == nil && d.views.Load() != nil {
		live, err := sets.Get(ctx, name, metav1.GetOptions{})
		if err == nil {
			current = live
		} else if !apierrors.IsNotFound(err) {
			return nil, "", err
		}
	}
	if current != nil {
		if owner, foreign := d.foreignWorker(current); foreign {
			return nil, "", fmt.Errorf("%w: workspace %s belongs to worker %s", worker.ErrForeignObject, id, owner)
		}
	}
	same := current != nil && current.Annotations[SpecAnnotation] == desired.Annotations[SpecAnnotation]
	switch {
	case same && current.Annotations[GenerationAnnotation] == generation && replicas(current) > 0:
		return current, "", nil
	case same && replicas(current) > 0:
		applied, err := sets.Apply(ctx, desired, applyOptions)
		return applied, "", err
	case current != nil && replicas(current) > 0:
		return nil, "", d.scaleToZero(ctx, id)
	}
	// What an earlier release ran a workspace as goes first, skipping the
	// DELETE completely when synced informers show no legacy Deployment.
	v := d.views.Load()
	legacyExists := v == nil
	if v != nil {
		if _, err := v.deployments.Deployments(d.namespace).Get(name); err == nil {
			legacyExists = true
		} else if !apierrors.IsNotFound(err) {
			return nil, "", err
		}
	}
	if legacyExists {
		if err := ignoreNotFound(d.client.AppsV1().Deployments(d.namespace).Delete(ctx, name, metav1.DeleteOptions{})); err != nil {
			return nil, "", err
		}
	}
	// On a brand-new start (no existing StatefulSet or legacy Deployment) with
	// synced informers, trust the informer cache and skip the live Pods.List.
	// When replacing a scaled-to-zero StatefulSet or legacy Deployment, verify
	// directly against the API server so ReadWriteOnce volumes never
	// double-mount and a freshly deleted pod is observed immediately.
	if v != nil && current == nil && !legacyExists {
		cachedPods, err := v.pods.Pods(d.namespace).List(labels.SelectorFromSet(labels.Set{WorkspaceLabel: id}))
		if err != nil {
			return nil, "", err
		}
		if len(cachedPods) > 0 {
			msg, err := d.forceDeleteStuckPods(ctx, id, cachedPods)
			return nil, msg, err
		}
	} else {
		pods, err := d.client.CoreV1().Pods(d.namespace).List(ctx, metav1.ListOptions{LabelSelector: WorkspaceLabel + "=" + id})
		if err != nil {
			return nil, "", err
		}
		if len(pods.Items) > 0 {
			ptrs := make([]*corev1.Pod, len(pods.Items))
			for i := range pods.Items {
				ptrs[i] = &pods.Items[i]
			}
			msg, err := d.forceDeleteStuckPods(ctx, id, ptrs)
			return nil, msg, err
		}
	}
	applied, err := sets.Apply(ctx, desired, applyOptions)
	return applied, "", err
}

func replicas(set *appsv1.StatefulSet) int32 {
	if set.Spec.Replicas == nil {
		return 1
	}
	return *set.Spec.Replicas
}

func (d *Driver) scaleToZero(ctx context.Context, id string) error {
	_, err := d.client.AppsV1().StatefulSets(d.namespace).Patch(ctx, WorkspaceName(id), types.MergePatchType,
		[]byte(`{"spec":{"replicas":0}}`), metav1.PatchOptions{FieldManager: fieldManager})
	return ignoreNotFound(err)
}

// statefulSet is a workspace's StatefulSet, from the informers when they
// run; nil when there is none.
func (d *Driver) statefulSet(ctx context.Context, id string) (*appsv1.StatefulSet, error) {
	var set *appsv1.StatefulSet
	var err error
	if v := d.views.Load(); v != nil {
		set, err = v.sets.StatefulSets(d.namespace).Get(WorkspaceName(id))
	} else {
		set, err = d.client.AppsV1().StatefulSets(d.namespace).Get(ctx, WorkspaceName(id), metav1.GetOptions{})
	}
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	return set, err
}

// workspaceState is how a running workspace fares, from its StatefulSet and pods.
func workspaceState(set *appsv1.StatefulSet, pods []*corev1.Pod) *workerv1.Observation {
	status := set.Status
	if status.ObservedGeneration >= set.Generation && replicas(set) > 0 && status.ReadyReplicas >= 1 {
		return worker.Seen(workerv1.Phase_PHASE_READY, "")
	}
	for _, pod := range pods {
		if seen := PodState(pod); seen != nil {
			return seen
		}
	}
	return worker.Seen(workerv1.Phase_PHASE_PENDING, "")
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

// podFailureDetail returns the raw container name, reason, and message for the
// first fatally waiting container in pod, for agent-side diagnostic logging.
func podFailureDetail(pod *corev1.Pod) (container, reason, detail string, ok bool) {
	for _, c := range slices.Concat(pod.Status.InitContainerStatuses, pod.Status.ContainerStatuses) {
		if waiting := c.State.Waiting; waiting != nil && fatal[waiting.Reason] {
			return c.Name, waiting.Reason, waiting.Message, true
		}
	}
	return "", "", "", false
}

// PodState explains why a pod is not running, when the reason is worth
// reporting. Its init containers count, the sidecar among them: one that
// cannot start keeps the workspace from starting.
func PodState(pod *corev1.Pod) *workerv1.Observation {
	if container, reason, _, ok := podFailureDetail(pod); ok {
		return worker.Seen(workerv1.Phase_PHASE_FAILED, containerFailureMessage(container, reason))
	}
	for _, condition := range pod.Status.Conditions {
		switch {
		case condition.Type != corev1.PodScheduled || condition.Status != corev1.ConditionFalse:
		case condition.Reason == corev1.PodReasonSchedulingGated:
			return worker.Seen(workerv1.Phase_PHASE_PENDING, "waiting for the other members of its group")
		case condition.Reason == corev1.PodReasonUnschedulable:
			return worker.Seen(workerv1.Phase_PHASE_PENDING, "waiting for compute capacity")
		default:
			return worker.Seen(workerv1.Phase_PHASE_PENDING, "waiting to be scheduled")
		}
	}
	return nil
}

func containerFailureMessage(container, reason string) string {
	if container == sidecarDir {
		return "workspace service failed to start; contact an administrator"
	}
	switch reason {
	case "ImagePullBackOff", "ErrImagePull", "InvalidImageName":
		return "failed to pull container image"
	case "CrashLoopBackOff":
		return "workspace exited unexpectedly and is restarting"
	default:
		return "workspace failed to start; contact an administrator"
	}
}

func (d *Driver) DeleteWorkspace(ctx context.Context, id string) (*workerv1.Observation, error) {
	gone, msg, err := d.teardown(ctx, id)
	if err != nil || !gone {
		return worker.Seen(workerv1.Phase_PHASE_PENDING, msg), err
	}
	return worker.Seen(workerv1.Phase_PHASE_ABSENT, ""), nil
}

// teardown removes the objects a workspace runs as, scaling it to zero
// first; it reports whether they and the workspace's pods are gone. Volumes
// are separate and stay. StatefulSet existence is checked live and pod absence
// is verified live whenever any workload or NetworkPolicy exists, so informer
// lag can never delete a NetworkPolicy while a pod still runs.
func (d *Driver) teardown(ctx context.Context, id string) (bool, string, error) {
	client, ns, name := d.client, d.namespace, WorkspaceName(id)
	v := d.views.Load()
	sets := client.AppsV1().StatefulSets(ns)

	setExists := true
	set, err := sets.Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		setExists = false
	} else if err != nil {
		return false, "", err
	} else if owner, foreign := d.foreignWorker(set); foreign {
		return false, "", fmt.Errorf("%w: workspace %s belongs to worker %s", worker.ErrForeignObject, id, owner)
	}

	// Inspect legacy Deployment, NetworkPolicy, and TLS Secret ownership before
	// mutating or deleting anything so another worker's objects are never touched.
	deployExists := false
	if v != nil {
		if dep, err := v.deployments.Deployments(ns).Get(name); err == nil {
			if owner, foreign := d.foreignWorker(dep); foreign {
				return false, "", fmt.Errorf("%w: workspace %s deployment belongs to worker %s", worker.ErrForeignObject, id, owner)
			}
			deployExists = true
		} else if !apierrors.IsNotFound(err) {
			return false, "", err
		}
	} else {
		if dep, err := client.AppsV1().Deployments(ns).Get(ctx, name, metav1.GetOptions{}); err == nil {
			if owner, foreign := d.foreignWorker(dep); foreign {
				return false, "", fmt.Errorf("%w: workspace %s deployment belongs to worker %s", worker.ErrForeignObject, id, owner)
			}
			deployExists = true
		} else if !apierrors.IsNotFound(err) {
			return false, "", err
		}
	}

	// Snapshot policy existence once before the pod check so we never delete a
	// NetworkPolicy without first running a live Pods.List.
	policyExists := false
	if v != nil {
		if pol, err := v.policies.NetworkPolicies(ns).Get(name); err == nil {
			if owner, foreign := d.foreignWorker(pol); foreign {
				return false, "", fmt.Errorf("%w: workspace %s network policy belongs to worker %s", worker.ErrForeignObject, id, owner)
			}
			policyExists = true
		} else if !apierrors.IsNotFound(err) {
			return false, "", err
		}
	} else {
		if pol, err := client.NetworkingV1().NetworkPolicies(ns).Get(ctx, name, metav1.GetOptions{}); err == nil {
			if owner, foreign := d.foreignWorker(pol); foreign {
				return false, "", fmt.Errorf("%w: workspace %s network policy belongs to worker %s", worker.ErrForeignObject, id, owner)
			}
			policyExists = true
		} else if !apierrors.IsNotFound(err) {
			return false, "", err
		}
	}

	secretName := SidecarTLSSecretName(id)
	secretExists := false
	if v != nil && v.secrets != nil {
		if sec, err := v.secrets.Secrets(ns).Get(secretName); err == nil {
			if owner, foreign := d.foreignWorker(sec); foreign {
				return false, "", fmt.Errorf("%w: workspace %s secret belongs to worker %s", worker.ErrForeignObject, id, owner)
			}
			secretExists = true
		} else if !apierrors.IsNotFound(err) {
			return false, "", err
		}
	} else {
		if sec, err := client.CoreV1().Secrets(ns).Get(ctx, secretName, metav1.GetOptions{}); err == nil {
			if owner, foreign := d.foreignWorker(sec); foreign {
				return false, "", fmt.Errorf("%w: workspace %s secret belongs to worker %s", worker.ErrForeignObject, id, owner)
			}
			secretExists = true
		} else if !apierrors.IsNotFound(err) {
			return false, "", err
		}
	}

	if setExists && replicas(set) > 0 {
		_, err := sets.Patch(ctx, name, types.MergePatchType, []byte(`{"spec":{"replicas":0}}`),
			metav1.PatchOptions{FieldManager: fieldManager})
		return false, "", ignoreNotFound(err)
	}

	if deployExists {
		if err := ignoreNotFound(client.AppsV1().Deployments(ns).Delete(ctx, name, metav1.DeleteOptions{})); err != nil {
			return false, "", err
		}
	}

	if v == nil || setExists || deployExists || policyExists {
		pods, err := client.CoreV1().Pods(ns).List(ctx, metav1.ListOptions{LabelSelector: WorkspaceLabel + "=" + id})
		if err != nil {
			return false, "", err
		}
		if len(pods.Items) > 0 {
			ptrs := make([]*corev1.Pod, len(pods.Items))
			for i := range pods.Items {
				ptrs[i] = &pods.Items[i]
			}
			msg, err := d.forceDeleteStuckPods(ctx, id, ptrs)
			return false, msg, err
		}
	} else {
		cachedPods, err := v.pods.Pods(ns).List(labels.SelectorFromSet(labels.Set{WorkspaceLabel: id}))
		if err != nil {
			return false, "", err
		}
		if len(cachedPods) > 0 {
			msg, err := d.forceDeleteStuckPods(ctx, id, cachedPods)
			return false, msg, err
		}
		if pod, err := client.CoreV1().Pods(ns).Get(ctx, name+"-0", metav1.GetOptions{}); err == nil {
			msg, err := d.forceDeleteStuckPods(ctx, id, []*corev1.Pod{pod})
			return false, msg, err
		} else if !apierrors.IsNotFound(err) {
			return false, "", err
		}
	}
	if setExists {
		if err := ignoreNotFound(sets.Delete(ctx, name, metav1.DeleteOptions{})); err != nil {
			return false, "", err
		}
	}
	if secretExists {
		if err := ignoreNotFound(client.CoreV1().Secrets(ns).Delete(ctx, secretName, metav1.DeleteOptions{})); err != nil {
			return false, "", err
		}
	}
	// Only once no pod is left that it restricts.
	if policyExists {
		if err := ignoreNotFound(client.NetworkingV1().NetworkPolicies(ns).Delete(ctx, name, metav1.DeleteOptions{})); err != nil {
			return false, "", err
		}
	}
	if err := d.removeSharedSidecarGuardIfCovered(ctx, ""); err != nil {
		return false, "", err
	}
	return true, "", nil
}

func (d *Driver) ApplyVolume(ctx context.Context, spec *workerv1.VolumeSpec, generation uint64) (obs *workerv1.Observation, err error) {
	ctx, span := otel.Tracer("idekube").Start(ctx, "kubernetes.ApplyVolume",
		trace.WithAttributes(
			attribute.String("volume.id", spec.Id),
			attribute.Int64("volume.size_mb", int64(spec.SizeMb)),
			attribute.Int64("generation", int64(generation)),
		),
	)
	defer func() {
		if err != nil {
			span.RecordError(err)
			span.SetStatus(otelcodes.Error, err.Error())
		} else if obs != nil {
			span.SetAttributes(attribute.String("observation.phase", obs.Phase.String()))
		}
		span.End()
	}()
	if spec.ExternalClaim != "" {
		return d.verifyExternalVolume(ctx, spec)
	}
	client, ns := d.client, d.namespace
	claims := client.CoreV1().PersistentVolumeClaims(ns)
	live, err := d.liveClaim(ctx, spec.Id, spec.Existing)
	if err != nil {
		return nil, err
	}
	found := live != nil
	if found {
		if owner, foreign := d.foreignWorker(live); foreign {
			return nil, fmt.Errorf("%w: volume %s belongs to worker %s", worker.ErrForeignObject, spec.Id, owner)
		}
	}
	if !found && spec.Existing {
		// Made again, it would hold nothing, and the data would be lost
		// without a word.
		return worker.Seen(workerv1.Phase_PHASE_ABSENT, "the volume is missing from underlying storage, and its data was lost"), nil
	}
	desired, err := BuildVolume(spec, d.settings(), ns, d.agent.Owned())
	if unoffered, ok := errors.AsType[Unoffered](err); ok {
		return worker.Seen(workerv1.Phase_PHASE_FAILED, unoffered.Error()), nil
	}
	stamped, annotations := d.stamp(generation)
	desired.WithLabels(stamped).WithAnnotations(annotations)
	if found {
		keepImmutable(desired, live)
	}
	claim := live
	if !found || !claimMatchesDesired(live, desired, spec.SizeMb) {
		claim, err = claims.Apply(ctx, desired, applyOptions)
		if rejected(err) {
			logging.For("kubernetes").WarnContext(ctx, "cluster rejected volume", "volume", spec.Id, "error", err)
			// What it holds stays as it was, e.g. a grow its storage refuses.
			msg := "volume configuration was rejected; contact an administrator"
			if isExpansionRejection(found, live, spec.SizeMb, err) {
				msg = "volume storage does not allow expansion"
			}
			failed := worker.Seen(workerv1.Phase_PHASE_FAILED, msg)
			if found {
				failed.CapacityMb = capacityOf(live)
			}
			return failed, nil
		}
		if err != nil {
			return nil, err
		}
	}
	if filling, err := d.fill(ctx, spec, claim); filling != nil || err != nil {
		return filling, err
	}
	if moving, err := d.move(ctx, spec, claim); moving != nil || err != nil {
		return moving, err
	}
	return claimState(claim, spec.SizeMb), nil
}

// claimMatchesDesired reports whether an existing PVC already satisfies the
// requested size, generation annotation, and labels so no-op ApplyVolume calls
// skip redundant Server-Side Apply writes to the API server.
func claimMatchesDesired(live *corev1.PersistentVolumeClaim, desired *corev1ac.PersistentVolumeClaimApplyConfiguration, wantSizeMB uint64) bool {
	if live == nil || live.DeletionTimestamp != nil {
		return false
	}
	if requestedOf(live) < wantSizeMB {
		return false
	}
	if live.Annotations[GenerationAnnotation] != desired.Annotations[GenerationAnnotation] {
		return false
	}
	for k, v := range desired.Labels {
		if live.Labels[k] != v {
			return false
		}
	}
	return true
}

// verifyExternalVolume performs a strictly read-only check on an admin-adopted
// pre-existing PVC without ever creating, applying, or mutating cluster objects.
func (d *Driver) verifyExternalVolume(ctx context.Context, spec *workerv1.VolumeSpec) (*workerv1.Observation, error) {
	if err := worker.ValidateClaimName(spec.ExternalClaim); err != nil {
		return worker.Seen(workerv1.Phase_PHASE_FAILED, err.Error()), nil
	}
	claim, err := d.client.CoreV1().PersistentVolumeClaims(d.namespace).Get(ctx, spec.ExternalClaim, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		if spec.Existing {
			return worker.Seen(workerv1.Phase_PHASE_ABSENT,
				fmt.Sprintf("external PVC %q is missing from underlying storage", spec.ExternalClaim)), nil
		}
		return worker.Seen(workerv1.Phase_PHASE_FAILED,
			fmt.Sprintf("external PVC %q was not found in workspace namespace", spec.ExternalClaim)), nil
	}
	if err != nil {
		return nil, err
	}
	return observeExternalClaim(claim, spec.ExternalClaim, spec.Shared), nil
}

// observeExternalClaim evaluates a pre-existing PVC strictly read-only, shared
// between live ApplyVolume verification, watch filtering, and snapshot Statuses.
func observeExternalClaim(claim *corev1.PersistentVolumeClaim, claimName string, shared bool) *workerv1.Observation {
	if claim.Labels[VolumeLabel] != "" || claim.Labels["app.kubernetes.io/managed-by"] == "idekube" {
		return worker.Seen(workerv1.Phase_PHASE_FAILED,
			fmt.Sprintf("PVC %q is already managed by IDEKube and cannot be adopted as external", claimName))
	}
	if shared && !slices.Contains(claim.Spec.AccessModes, corev1.ReadWriteMany) {
		return worker.Seen(workerv1.Phase_PHASE_FAILED,
			fmt.Sprintf("external PVC %q does not have ReadWriteMany access mode", claimName))
	}
	// Pass size=0 so an adopted PVC is never marked "growing"; report actual capacity.
	seen := claimState(claim, 0)
	if seen.CapacityMb == 0 {
		seen.CapacityMb = requestedOf(claim)
	}
	return seen
}

// liveClaim returns a volume's claim from the synced informer cache when
// present; a missing existing claim is verified against the API server so
// informer lag never reports a volume as lost.
func (d *Driver) liveClaim(ctx context.Context, id string, existing bool) (*corev1.PersistentVolumeClaim, error) {
	name := VolumeName(id)
	if v := d.views.Load(); v != nil {
		claim, err := v.claims.PersistentVolumeClaims(d.namespace).Get(name)
		if err == nil {
			return claim, nil
		}
		if !apierrors.IsNotFound(err) {
			return nil, err
		}
		if !existing {
			return nil, nil
		}
	}
	claim, err := d.client.CoreV1().PersistentVolumeClaims(d.namespace).Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	return claim, err
}

// isExpansionRejection reports whether a rejected PVC apply was attempting to
// expand an existing claim.
func isExpansionRejection(found bool, live *corev1.PersistentVolumeClaim, sizeMB uint64, err error) bool {
	if !found {
		return false
	}
	if sizeMB > requestedOf(live) {
		return true
	}
	if held := capacityOf(live); held > 0 && sizeMB > held {
		return true
	}
	lower := strings.ToLower(err.Error())
	return strings.Contains(lower, "expansion") || strings.Contains(lower, "resize")
}

// requestedOf is what a claim asks to hold, in MiB.
func requestedOf(claim *corev1.PersistentVolumeClaim) uint64 {
	asked := claim.Spec.Resources.Requests[corev1.ResourceStorage]
	return uint64(asked.Value() >> 20)
}

// capacityOf is what a claim holds, in MiB.
func capacityOf(claim *corev1.PersistentVolumeClaim) uint64 {
	held, ok := claim.Status.Capacity[corev1.ResourceStorage]
	if !ok {
		return 0
	}
	return uint64(held.Value() >> 20)
}

// claimState is how a volume of size MiB fares, from its claim: one that
// grows is pending until it holds that much.
func claimState(claim *corev1.PersistentVolumeClaim, size uint64) *workerv1.Observation {
	var seen *workerv1.Observation
	switch claim.Status.Phase {
	case corev1.ClaimLost:
		seen = worker.Seen(workerv1.Phase_PHASE_FAILED, "the underlying volume was lost")
	case corev1.ClaimBound:
		seen = worker.Seen(workerv1.Phase_PHASE_READY, "")
		held := capacityOf(claim)
		switch {
		case held == 0 || held >= size:
			// A claim that says nothing of what it holds holds what it asked.
		case slices.ContainsFunc(claim.Status.Conditions, func(c corev1.PersistentVolumeClaimCondition) bool {
			return c.Type == corev1.PersistentVolumeClaimFileSystemResizePending && c.Status == corev1.ConditionTrue
		}):
			seen = worker.Seen(workerv1.Phase_PHASE_PENDING,
				fmt.Sprintf("grows to %d MiB once the workspace that mounts it restarts", size))
		default:
			seen = worker.Seen(workerv1.Phase_PHASE_PENDING, fmt.Sprintf("growing from %d to %d MiB", held, size))
		}
		seen.CapacityMb = held
	default:
		seen = worker.Seen(workerv1.Phase_PHASE_PENDING, "")
	}
	return seen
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
	claim, err := claims.Get(ctx, VolumeName(id), metav1.GetOptions{})
	claimExists := true
	if apierrors.IsNotFound(err) {
		claimExists = false
	} else if err != nil {
		return nil, err
	} else if claim.Labels[VolumeLabel] != id || claim.Labels["app.kubernetes.io/managed-by"] != "idekube" {
		// Never delete a PVC not managed by IDEKube (defense-in-depth for external/unmanaged claims).
		return worker.Seen(workerv1.Phase_PHASE_ABSENT, ""), nil
	} else if owner, foreign := d.foreignWorker(claim); foreign {
		return nil, fmt.Errorf("%w: volume %s belongs to worker %s", worker.ErrForeignObject, id, owner)
	}
	// Explicitly delete any transfer or clone Jobs first so a stuck Job pod
	// with BlockOwnerDeletion cannot deadlock PVC protection finalization.
	background := metav1.DeletePropagationBackground
	jobs := d.client.BatchV1().Jobs(d.namespace)
	for _, name := range []string{transferJobName(id), cloneJobName(id)} {
		if !claimExists {
			job, err := jobs.Get(ctx, name, metav1.GetOptions{})
			if apierrors.IsNotFound(err) {
				continue
			}
			if err != nil {
				return nil, err
			}
			if owner, foreign := d.foreignWorker(job); foreign {
				return nil, fmt.Errorf("%w: volume %s job %s belongs to worker %s", worker.ErrForeignObject, id, name, owner)
			}
		}
		if err := ignoreNotFound(jobs.Delete(ctx, name, metav1.DeleteOptions{PropagationPolicy: &background})); err != nil {
			return nil, err
		}
	}
	if claimExists {
		if err := ignoreNotFound(claims.Delete(ctx, VolumeName(id), metav1.DeleteOptions{})); err != nil {
			return nil, err
		}
	}
	// The protection finalizer holds the claim while a pod still uses it.
	_, err = claims.Get(ctx, VolumeName(id), metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return worker.Seen(workerv1.Phase_PHASE_ABSENT, ""), nil
	}
	if err != nil {
		return nil, err
	}
	return worker.Seen(workerv1.Phase_PHASE_PENDING, ""), nil
}
