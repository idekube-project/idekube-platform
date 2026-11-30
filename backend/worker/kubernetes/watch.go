package kubernetes

import (
	"context"
	"errors"
	"maps"
	"math"
	"net"
	"slices"
	"strconv"
	"strings"

	"google.golang.org/protobuf/proto"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/selection"
	"k8s.io/client-go/informers"
	appslisters "k8s.io/client-go/listers/apps/v1"
	corelisters "k8s.io/client-go/listers/core/v1"
	networkinglisters "k8s.io/client-go/listers/networking/v1"
	"k8s.io/client-go/tools/cache"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/worker"
	"github.com/idekube-project/idekube-platform/backend/worker/gateway"
)

// views are what the informers of a running Watch know.
type views struct {
	sets        appslisters.StatefulSetLister
	deployments appslisters.DeploymentLister
	pods        corelisters.PodLister
	policies    networkinglisters.NetworkPolicyLister
	claims      corelisters.PersistentVolumeClaimLister
	extClaims   corelisters.PersistentVolumeClaimLister
	secrets     corelisters.SecretLister
	changed     func(...*workerv1.Object)
}

// WatchExternalVolumes sets the worker's registered adopted external PVCs
// observed read-only by the namespace PVC informer and snapshot Statuses().
func (d *Driver) WatchExternalVolumes(volumes []worker.ExternalVolume) {
	next := make(map[string]worker.ExternalVolume, len(volumes))
	for _, vol := range volumes {
		if vol.ID == "" || worker.ValidateClaimName(vol.Claim) != nil {
			continue
		}
		next[vol.Claim] = vol
	}
	d.extMu.Lock()
	prev := d.extByClaim
	d.extByClaim = next
	d.extMu.Unlock()

	v := d.views.Load()
	if v == nil || v.extClaims == nil || v.changed == nil {
		return
	}
	// If a newly registered external PVC already exists in cache (e.g. created
	// between an initial verify failure and this sync), notify immediately so
	// recovery does not wait for the next periodic snapshot.
	var present []*workerv1.Object
	for claim, entry := range next {
		if old, ok := prev[claim]; ok && old == entry {
			continue
		}
		if _, err := v.extClaims.PersistentVolumeClaims(d.namespace).Get(claim); err == nil {
			present = append(present, worker.Ref(worker.Volume, entry.ID))
		}
	}
	if len(present) > 0 {
		v.changed(present...)
	}
}

func (d *Driver) externalLookup(claimName string) (worker.ExternalVolume, bool) {
	d.extMu.RLock()
	entry, ok := d.extByClaim[claimName]
	d.extMu.RUnlock()
	return entry, ok
}

// owned selects the objects this agent made: an agent not installed as a
// release owns those no release does.
func (d *Driver) owned() labels.Selector {
	owned := d.agent.Owned()
	selector := labels.SelectorFromSet(owned)
	if _, ok := owned[AgentLabel]; !ok {
		selector = selector.Add(requirement(AgentLabel, selection.DoesNotExist))
	}
	return selector
}

func exists(key string) labels.Requirement { return requirement(key, selection.Exists) }

func requirement(key string, op selection.Operator) labels.Requirement {
	r, err := labels.NewRequirement(key, op, nil)
	if err != nil {
		// Only a malformed key fails, and the keys are fixed.
		panic(err)
	}
	return *r
}

// stripManagedFields drops verbose server-side-apply ManagedFields from cached
// objects across all informers to keep agent watch-cache RAM low at high density.
func stripManagedFields(obj any) (any, error) {
	if accessor, err := meta.Accessor(obj); err == nil {
		accessor.SetManagedFields(nil)
	}
	return obj, nil
}

// Watch reports the workspaces and volumes whose objects change, until ctx ends.
// Every object managed by idekube in the workspace namespace is watched so that
// resources left behind by an earlier worker can be discovered and pruned.
func (d *Driver) Watch(ctx context.Context, changed func(...*workerv1.Object)) error {
	factory := informers.NewSharedInformerFactoryWithOptions(d.client, 0,
		informers.WithNamespace(d.namespace),
		informers.WithTransform(stripManagedFields),
		informers.WithTweakListOptions(func(o *metav1.ListOptions) { o.LabelSelector = labels.SelectorFromSet(managedBy).String() }))
	report := func(obj any) {
		if gone, ok := obj.(cache.DeletedFinalStateUnknown); ok {
			obj = gone.Obj
		}
		object, err := meta.Accessor(obj)
		if err != nil {
			return
		}
		if d.foreignAgent(object) {
			return
		}
		switch l := object.GetLabels(); {
		case l[WorkspaceLabel] != "":
			changed(worker.Ref(worker.Workspace, l[WorkspaceLabel]))
		case l[VolumeLabel] != "":
			changed(worker.Ref(worker.Volume, l[VolumeLabel]))
		}
	}
	handler := cache.ResourceEventHandlerFuncs{
		AddFunc:    report,
		UpdateFunc: func(_, obj any) { report(obj) },
		DeleteFunc: report,
	}
	sets, deployments := factory.Apps().V1().StatefulSets(), factory.Apps().V1().Deployments()
	pods := factory.Core().V1().Pods()
	policies, claims := factory.Networking().V1().NetworkPolicies(), factory.Core().V1().PersistentVolumeClaims()
	secrets := factory.Core().V1().Secrets()
	// Start the managed-secrets informer for cached TLS checks without triggering
	// reconcile loops on routine Secret writes.
	_ = secrets.Informer()
	for _, informer := range []cache.SharedIndexInformer{
		sets.Informer(), deployments.Informer(), pods.Informer(), claims.Informer(), policies.Informer(),
	} {
		if _, err := informer.AddEventHandler(handler); err != nil {
			return err
		}
	}
	// Separate read-only namespace PVC informer solely for registered external
	// PVCs so unmanaged claims never leak into managed listers (Strangers,
	// liveClaim, usage, or orphan detection).
	extFactory := informers.NewSharedInformerFactoryWithOptions(d.client, 0,
		informers.WithNamespace(d.namespace),
		informers.WithTransform(stripManagedFields))
	extClaims := extFactory.Core().V1().PersistentVolumeClaims()
	unwrapClaim := func(obj any) *corev1.PersistentVolumeClaim {
		if gone, ok := obj.(cache.DeletedFinalStateUnknown); ok {
			obj = gone.Obj
		}
		claim, _ := obj.(*corev1.PersistentVolumeClaim)
		return claim
	}
	extHandler := cache.ResourceEventHandlerFuncs{
		AddFunc: func(obj any) {
			claim := unwrapClaim(obj)
			if claim == nil {
				return
			}
			if entry, ok := d.externalLookup(claim.Name); ok {
				changed(worker.Ref(worker.Volume, entry.ID))
			}
		},
		UpdateFunc: func(oldObj, newObj any) {
			newClaim := unwrapClaim(newObj)
			if newClaim == nil {
				return
			}
			entry, ok := d.externalLookup(newClaim.Name)
			if !ok {
				return
			}
			if oldClaim := unwrapClaim(oldObj); oldClaim != nil && oldClaim.UID == newClaim.UID &&
				proto.Equal(observeExternalClaim(oldClaim, newClaim.Name, entry.Shared), observeExternalClaim(newClaim, newClaim.Name, entry.Shared)) {
				return
			}
			changed(worker.Ref(worker.Volume, entry.ID))
		},
		DeleteFunc: func(obj any) {
			claim := unwrapClaim(obj)
			if claim == nil {
				return
			}
			if entry, ok := d.externalLookup(claim.Name); ok {
				changed(worker.Ref(worker.Volume, entry.ID))
			}
		},
	}
	if _, err := extClaims.Informer().AddEventHandler(extHandler); err != nil {
		return err
	}
	factory.Start(ctx.Done())
	extFactory.Start(ctx.Done())
	factory.WaitForCacheSync(ctx.Done())
	extFactory.WaitForCacheSync(ctx.Done())
	d.views.Store(&views{
		sets: sets.Lister(), deployments: deployments.Lister(), pods: pods.Lister(),
		policies: policies.Lister(), claims: claims.Lister(), extClaims: extClaims.Lister(),
		secrets: secrets.Lister(), changed: changed,
	})
	// Whatever is cached by now is routable.
	changed()
	<-ctx.Done()
	d.views.Store(nil)
	factory.Shutdown()
	extFactory.Shutdown()
	return nil
}

// Watched reports whether the informers of Watch have synced.
func (d *Driver) Watched() bool {
	return d.views.Load() != nil
}

// Route returns the route for one workspace from the synced informers without
// listing the whole namespace.
func (d *Driver) Route(id string) (gateway.Route, bool, error) {
	v := d.views.Load()
	if v == nil {
		return gateway.Route{}, false, errors.New("the cluster is not watched yet")
	}
	set, err := v.sets.StatefulSets(d.namespace).Get(WorkspaceName(id))
	if apierrors.IsNotFound(err) {
		return gateway.Route{}, false, nil
	}
	if err != nil {
		return gateway.Route{}, false, err
	}
	if set.Labels[WorkspaceLabel] != id || !d.owned().Matches(labels.Set(set.Labels)) {
		return gateway.Route{}, false, nil
	}
	var live *corev1.Pod
	if pod, err := v.pods.Pods(d.namespace).Get(set.Name + "-0"); err == nil && livePod(pod) {
		live = pod
	}
	return buildRoute(id, set, live), true, nil
}

// Routes are the running workspaces as the gateway serves them, from what
// the informers of Watch know. A workspace without a ready pod has no address.
func (d *Driver) Routes() ([]gateway.Route, error) {
	v := d.views.Load()
	if v == nil {
		return nil, errors.New("the cluster is not watched yet")
	}
	selector := d.owned()
	sets, err := v.sets.StatefulSets(d.namespace).List(selector)
	if err != nil {
		return nil, err
	}
	pods, err := v.pods.Pods(d.namespace).List(selector)
	if err != nil {
		return nil, err
	}
	// A pod that ended, e.g. evicted, keeps its address, which another pod
	// may have by now: only a live one is routed to, a ready one first.
	live := map[string]*corev1.Pod{}
	for _, pod := range pods {
		if !livePod(pod) {
			continue
		}
		id := pod.Labels[WorkspaceLabel]
		if seen := live[id]; seen == nil || !podReady(seen) && podReady(pod) {
			live[id] = pod
		}
	}
	routes := make([]gateway.Route, 0, len(sets))
	for _, set := range sets {
		id := set.Labels[WorkspaceLabel]
		if id == "" {
			continue
		}
		routes = append(routes, buildRoute(id, set, live[id]))
	}
	return routes, nil
}

func livePod(pod *corev1.Pod) bool {
	ended := pod.Status.Phase == corev1.PodFailed || pod.Status.Phase == corev1.PodSucceeded
	return pod.DeletionTimestamp == nil && !ended && pod.Status.PodIP != ""
}

func buildRoute(id string, set *appsv1.StatefulSet, pod *corev1.Pod) gateway.Route {
	annotations := set.Annotations
	port, _ := strconv.ParseUint(annotations[PortAnnotation], 10, 32)
	route := gateway.Route{
		ID: id, Host: annotations[HostAnnotation], Port: uint32(port), AccessToken: annotations[TokenAnnotation],
	}
	if pod != nil {
		route.Address, route.Ready = pod.Status.PodIP, podReady(pod)
	}
	if paths := annotations[PublicPathsAnnotation]; paths != "" {
		route.PublicPaths = strings.Split(paths, ",")
	}
	return route
}

// Sidecars are the sidecars of running workspaces that run, from what the
// informers know: a sidecar runs before its startup probe passes, which
// waits for its configuration, so a running one is configured at once.
func (d *Driver) Sidecars() ([]worker.SidecarTarget, error) {
	v := d.views.Load()
	if v == nil {
		return nil, errors.New("the cluster is not watched yet")
	}
	selector := d.owned()
	sets, err := v.sets.StatefulSets(d.namespace).List(selector)
	if err != nil {
		return nil, err
	}
	var out []worker.SidecarTarget
	for _, set := range sets {
		id := set.Labels[WorkspaceLabel]
		if id == "" || replicas(set) == 0 || set.Annotations[SidecarTokenAnnotation] == "" {
			continue
		}
		pod, err := v.pods.Pods(d.namespace).Get(set.Name + "-0")
		if err != nil || pod.DeletionTimestamp != nil || pod.Status.PodIP == "" {
			continue
		}
		for _, status := range pod.Status.InitContainerStatuses {
			if status.Name == sidecarDir && status.State.Running != nil {
				mtls := pod.Annotations[SidecarMTLSAnnotation] == "1" || hasMTLSSidecar(pod)
				target := worker.SidecarTarget{
					Workspace: id, Address: net.JoinHostPort(pod.Status.PodIP, strconv.Itoa(worker.SidecarPort)),
					Token: set.Annotations[SidecarTokenAnnotation], AccessToken: set.Annotations[TokenAnnotation],
					Container: status.ContainerID,
				}
				if mtls {
					target.AgentAddress = net.JoinHostPort(pod.Status.PodIP, strconv.Itoa(worker.SidecarAgentPort))
					target.MTLS = true
				}
				out = append(out, target)
			}
		}
	}
	return out, nil
}

func hasMTLSSidecar(pod *corev1.Pod) bool {
	for _, c := range pod.Spec.InitContainers {
		if c.Name != sidecarDir {
			continue
		}
		for _, p := range c.Ports {
			if p.ContainerPort == worker.SidecarAgentPort {
				return true
			}
		}
	}
	return false
}

func podReady(pod *corev1.Pod) bool {
	return slices.ContainsFunc(pod.Status.Conditions, func(c corev1.PodCondition) bool {
		return c.Type == corev1.PodReady && c.Status == corev1.ConditionTrue
	})
}

// Strangers count the workspaces and volumes of the namespace that this
// release's agents did not make, by the worker whose agent did: another
// worker's, or this worker's under another release of its chart. Backed by
// the already-synced managed-by=idekube informers (zero live API List calls).
func (d *Driver) Strangers(ctx context.Context) (map[string]uint32, error) {
	w := d.worker.Load()
	if w == nil {
		return nil, nil
	}
	mine := d.owned()
	out := map[string]uint32{}
	count := func(o metav1.Object) {
		made := o.GetLabels()[WorkerLabel]
		if made != "" && (made != *w || !mine.Matches(labels.Set(o.GetLabels()))) {
			out[made]++
		}
	}
	if v := d.views.Load(); v != nil {
		selector := labels.SelectorFromSet(managedBy)
		sets, err := v.sets.StatefulSets(d.namespace).List(selector)
		if err != nil {
			return nil, err
		}
		claims, err := v.claims.PersistentVolumeClaims(d.namespace).List(selector)
		if err != nil {
			return nil, err
		}
		for _, set := range sets {
			count(set)
		}
		for _, claim := range claims {
			count(claim)
		}
		return out, nil
	}
	list := metav1.ListOptions{LabelSelector: labels.SelectorFromSet(managedBy).String()}
	sets, err := d.client.AppsV1().StatefulSets(d.namespace).List(ctx, list)
	if err != nil {
		return nil, err
	}
	claims, err := d.client.CoreV1().PersistentVolumeClaims(d.namespace).List(ctx, list)
	if err != nil {
		return nil, err
	}
	for i := range sets.Items {
		count(&sets.Items[i])
	}
	for i := range claims.Items {
		count(&claims.Items[i])
	}
	return out, nil
}

// Statuses are what the workspace namespace holds of every workspace and
// volume belonging to this worker, from what the informers of Watch know: the
// generation its objects were applied from and how they fare. Objects carrying
// an explicit idekube.io/worker label of another worker are excluded here and
// reported solely through Strangers so co-located workers never prune each
// other's resources.
func (d *Driver) Statuses() ([]*workerv1.ObjectStatus, error) {
	v := d.views.Load()
	if v == nil {
		return nil, errors.New("the cluster is not watched yet")
	}
	selector := labels.SelectorFromSet(managedBy)
	sets, err := v.sets.StatefulSets(d.namespace).List(selector)
	if err != nil {
		return nil, err
	}
	deployments, err := v.deployments.Deployments(d.namespace).List(selector)
	if err != nil {
		return nil, err
	}
	pods, err := v.pods.Pods(d.namespace).List(selector)
	if err != nil {
		return nil, err
	}
	policies, err := v.policies.NetworkPolicies(d.namespace).List(selector)
	if err != nil {
		return nil, err
	}
	claims, err := v.claims.PersistentVolumeClaims(d.namespace).List(selector)
	if err != nil {
		return nil, err
	}
	secrets, err := v.secrets.Secrets(d.namespace).List(selector)
	if err != nil {
		return nil, err
	}
	// Mark any workspace ID whose objects explicitly belong to another worker
	// so companion Pods (which do not carry idekube.io/worker) are never
	// mistaken for orphans of this worker.
	foreignWorkspaces := map[string]bool{}
	markForeign := func(o metav1.Object) bool {
		if _, foreign := d.foreignWorker(o); foreign {
			if id := o.GetLabels()[WorkspaceLabel]; id != "" {
				foreignWorkspaces[id] = true
			}
			return true
		}
		return false
	}
	for _, set := range sets {
		markForeign(set)
	}
	for _, deployment := range deployments {
		markForeign(deployment)
	}
	for _, policy := range policies {
		markForeign(policy)
	}
	for _, secret := range secrets {
		markForeign(secret)
	}
	podsOf := map[string][]*corev1.Pod{}
	for _, pod := range pods {
		if d.foreignAgent(pod) {
			continue
		}
		if id := pod.Labels[WorkspaceLabel]; id != "" && !foreignWorkspaces[id] {
			podsOf[id] = append(podsOf[id], pod)
		}
	}
	var out []*workerv1.ObjectStatus
	workspaces := map[string]bool{}
	for _, set := range sets {
		id := set.Labels[WorkspaceLabel]
		if id == "" || foreignWorkspaces[id] {
			continue
		}
		workspaces[id] = true
		status := &workerv1.ObjectStatus{Object: worker.Ref(worker.Workspace, id), Phase: workerv1.Phase_PHASE_PENDING}
		// One scaled to zero is on its way to another spec, or out.
		if replicas(set) > 0 {
			status.Generation, status.Phase = generationOf(set), workspaceState(set, podsOf[id]).Phase
		}
		out = append(out, status)
	}
	leftover := func(id string) {
		if id != "" && !workspaces[id] && !foreignWorkspaces[id] {
			workspaces[id] = true
			out = append(out, &workerv1.ObjectStatus{Object: worker.Ref(worker.Workspace, id), Phase: workerv1.Phase_PHASE_PENDING})
		}
	}
	for _, deployment := range deployments {
		if _, foreign := d.foreignWorker(deployment); !foreign {
			leftover(deployment.Labels[WorkspaceLabel])
		}
	}
	for _, policy := range policies {
		if _, foreign := d.foreignWorker(policy); !foreign {
			leftover(policy.Labels[WorkspaceLabel])
		}
	}
	for _, secret := range secrets {
		if _, foreign := d.foreignWorker(secret); !foreign {
			leftover(secret.Labels[WorkspaceLabel])
		}
	}
	for id := range podsOf {
		leftover(id)
	}
	for _, claim := range claims {
		if _, foreign := d.foreignWorker(claim); foreign {
			continue
		}
		if id := claim.Labels[VolumeLabel]; id != "" {
			out = append(out, &workerv1.ObjectStatus{
				Object: worker.Ref(worker.Volume, id), Generation: generationOf(claim), Phase: claimState(claim, requestedOf(claim)).Phase,
			})
		}
	}
	if v.extClaims != nil {
		d.extMu.RLock()
		externals := slices.Collect(maps.Values(d.extByClaim))
		d.extMu.RUnlock()
		for _, ext := range externals {
			claim, err := v.extClaims.PersistentVolumeClaims(d.namespace).Get(ext.Claim)
			if apierrors.IsNotFound(err) {
				continue
			}
			if err != nil {
				return nil, err
			}
			seen := observeExternalClaim(claim, ext.Claim, ext.Shared)
			out = append(out, &workerv1.ObjectStatus{
				Object:     worker.Ref(worker.Volume, ext.ID),
				Phase:      seen.Phase,
				CapacityMb: seen.CapacityMb,
				External:   true,
			})
		}
	}
	return out, nil
}

func generationOf(o metav1.Object) uint64 {
	generation, _ := strconv.ParseUint(o.GetAnnotations()[GenerationAnnotation], 10, 64)
	return generation
}

// Inventory sums what the ready, schedulable nodes that workspaces may run
// on can allocate: those the worker's node selector picks and whose taints
// workspaces tolerate, or a device class's do. Without permission to read
// nodes or classes, that part is left empty.
func (d *Driver) Inventory(ctx context.Context) (*workerv1.Inventory, error) {
	out := &workerv1.Inventory{
		Accelerators:      map[string]uint32{},
		ExtendedResources: map[string]uint64{},
	}
	poolTotals := map[string]map[string]uint64{}
	cfg := d.settings()
	nodes, err := d.client.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err := allowed(err); err != nil {
		return nil, err
	}
	if nodes != nil {
		for i := range nodes.Items {
			node := &nodes.Items[i]
			if !schedulable(node) || !matches(node.Labels, cfg.NodeSelector) {
				continue
			}
			allocatable := node.Status.Allocatable
			eligible := tolerated(node.Spec.Taints, nil)
			nodeGlobalSeen := map[string]bool{}
			nodePoolSeen := map[string]map[string]bool{}
			for _, class := range cfg.Accelerators {
				if !matches(node.Labels, class.NodeSelector) || !tolerated(node.Spec.Taints, class.Tolerations) {
					continue
				}
				units := class.UnitResources()
				capUnits := int64(math.MaxInt64)
				if len(units) == 0 {
					capUnits = 0
				}
				for res, perUnit := range units {
					q, ok := allocatable[corev1.ResourceName(res)]
					if !ok || perUnit <= 0 || q.Value() < perUnit {
						capUnits = 0
						break
					}
					capUnits = min(capUnits, q.Value()/perUnit)
				}
				if capUnits > 0 {
					eligible = true
					out.Accelerators[class.Name] = uint32(min(uint64(out.Accelerators[class.Name])+uint64(capUnits), math.MaxUint32))
				}
				// Record the node's physical extended resources once per node
				// (global and per pool) so sibling slice classes never double-count.
				pk := class.PoolKey()
				if nodePoolSeen[pk] == nil {
					nodePoolSeen[pk] = map[string]bool{}
				}
				for res := range units {
					q, ok := allocatable[corev1.ResourceName(res)]
					if !ok || q.Value() <= 0 {
						continue
					}
					if !nodeGlobalSeen[res] {
						nodeGlobalSeen[res] = true
						out.ExtendedResources[res] += uint64(q.Value())
					}
					if !nodePoolSeen[pk][res] {
						nodePoolSeen[pk][res] = true
						if poolTotals[pk] == nil {
							poolTotals[pk] = map[string]uint64{}
						}
						poolTotals[pk][res] += uint64(q.Value())
					}
				}
			}
			if !eligible {
				continue
			}
			cpu, memory := uint64(allocatable.Cpu().MilliValue()), uint64(allocatable.Memory().Value()>>20)
			out.CpuM += cpu
			out.MemoryMb += memory
			out.LargestCpuM, out.LargestMemoryMb = max(out.LargestCpuM, cpu), max(out.LargestMemoryMb, memory)
		}
	}
	for _, pk := range slices.Sorted(maps.Keys(poolTotals)) {
		out.ResourcePools = append(out.ResourcePools, &workerv1.ResourcePool{
			Selector: pk, Resources: poolTotals[pk],
		})
	}
	storage, err := d.client.StorageV1().StorageClasses().List(ctx, metav1.ListOptions{})
	if err := allowed(err); err != nil {
		return nil, err
	}
	if storage != nil {
		for _, class := range storage.Items {
			out.StorageClasses = append(out.StorageClasses, class.Name)
			if class.AllowVolumeExpansion == nil || !*class.AllowVolumeExpansion {
				out.FixedStorageClasses = append(out.FixedStorageClasses, class.Name)
			}
		}
	}
	runtimes, err := d.client.NodeV1().RuntimeClasses().List(ctx, metav1.ListOptions{})
	if err := allowed(err); err != nil {
		return nil, err
	}
	if runtimes != nil {
		for _, class := range runtimes.Items {
			out.RuntimeClasses = append(out.RuntimeClasses, class.Name)
		}
	}
	slices.Sort(out.StorageClasses)
	slices.Sort(out.FixedStorageClasses)
	slices.Sort(out.RuntimeClasses)
	return out, nil
}

// allowed drops a refusal to read: the worker's chart may not grant it.
func allowed(err error) error {
	if apierrors.IsForbidden(err) {
		return nil
	}
	return err
}

func schedulable(node *corev1.Node) bool {
	if node.Spec.Unschedulable {
		return false
	}
	ready := slices.IndexFunc(node.Status.Conditions, func(c corev1.NodeCondition) bool {
		return c.Type == corev1.NodeReady && c.Status == corev1.ConditionTrue
	})
	return ready >= 0
}

// tolerated tells whether a pod with tolerations may be scheduled on a node
// with taints: those that keep pods off are all tolerated.
func tolerated(taints []corev1.Taint, tolerations []worker.Toleration) bool {
	for _, taint := range taints {
		if taint.Effect == corev1.TaintEffectPreferNoSchedule {
			continue
		}
		if !slices.ContainsFunc(tolerations, func(t worker.Toleration) bool {
			return (t.Effect == "" || t.Effect == string(taint.Effect)) &&
				(t.Operator == "Exists" && (t.Key == "" || t.Key == taint.Key) ||
					t.Operator != "Exists" && t.Key == taint.Key && t.Value == taint.Value)
		}) {
			return false
		}
	}
	return true
}

func matches(have, want map[string]string) bool {
	for key, value := range want {
		if got, ok := have[key]; !ok || got != value {
			return false
		}
	}
	return true
}
