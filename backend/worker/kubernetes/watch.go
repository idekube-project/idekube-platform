package kubernetes

import (
	"context"
	"errors"
	"maps"
	"math"
	"net"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"google.golang.org/protobuf/proto"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	nodev1 "k8s.io/api/node/v1"
	storagev1 "k8s.io/api/storage/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/selection"
	"k8s.io/client-go/informers"
	appslisters "k8s.io/client-go/listers/apps/v1"
	corelisters "k8s.io/client-go/listers/core/v1"
	networkinglisters "k8s.io/client-go/listers/networking/v1"
	nodelisters "k8s.io/client-go/listers/node/v1"
	storagelisters "k8s.io/client-go/listers/storage/v1"
	"k8s.io/client-go/tools/cache"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/worker"
	"github.com/idekube-project/idekube-platform/backend/worker/gateway"
)

const (
	clusterInformerSyncTimeout = 5 * time.Second
	// SidecarShardingAnnotation advertises on an agent pod that it participates
	// in Rendezvous-hashed sidecar pushing. Pre-upgrade pods lack it and are
	// excluded from the sharding ring so upgraded agents never leave an old
	// follower's shard unpushed during rolling upgrades.
	SidecarShardingAnnotation = "idekube.io/sidecar-sharding"
	SidecarShardingVersion    = "v1"
)

// informerState is the explicit availability state of an optional informer.
type informerState uint8

const (
	informerUnconfigured informerState = iota
	informerSyncing
	informerReady
	informerForbidden
)

type optionalInformer[L any] struct {
	lister    L
	synced    cache.InformerSynced
	forbidden *atomic.Bool
}

func (o optionalInformer[L]) state() informerState {
	if o.synced == nil || o.forbidden == nil {
		return informerUnconfigured
	}
	if o.forbidden.Load() {
		return informerForbidden
	}
	if o.synced() {
		return informerReady
	}
	return informerSyncing
}

func (o optionalInformer[L]) settled() bool {
	s := o.state()
	return s == informerReady || s == informerForbidden
}

// views are what the informers of a running Watch know.
type views struct {
	sets           appslisters.StatefulSetLister
	deployments    appslisters.DeploymentLister
	pods           corelisters.PodLister
	policies       networkinglisters.NetworkPolicyLister
	claims         corelisters.PersistentVolumeClaimLister
	extClaims      corelisters.PersistentVolumeClaimLister
	secrets        corelisters.SecretLister
	nodes          optionalInformer[corelisters.NodeLister]
	storageClasses optionalInformer[storagelisters.StorageClassLister]
	runtimeClasses optionalInformer[nodelisters.RuntimeClassLister]
	agentPods      optionalInformer[corelisters.PodLister]
	changed        func(...*workerv1.Object)
}

// OnSidecarPeersChanged registers a callback invoked whenever the set of ready
// sharding-capable agent peers in the agent namespace changes.
func (d *Driver) OnSidecarPeersChanged(fn func()) {
	if fn == nil {
		d.peersChanged.Store(nil)
		return
	}
	d.peersChanged.Store(&fn)
}

func (d *Driver) notifyPeersChanged() {
	if p := d.peersChanged.Load(); p != nil && *p != nil {
		(*p)()
	}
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
	resource, ok := obj.(runtime.Object)
	if !ok {
		return obj, nil
	}
	accessor, err := meta.Accessor(resource)
	if err != nil || accessor.GetManagedFields() == nil {
		return obj, nil
	}
	cloned := resource.DeepCopyObject()
	metaCopy, err := meta.Accessor(cloned)
	if err != nil {
		return nil, err
	}
	metaCopy.SetManagedFields(nil)
	return cloned, nil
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
		AddFunc: report,
		UpdateFunc: func(oldObj, newObj any) {
			if !relevantUpdate(oldObj, newObj) {
				return
			}
			report(newObj)
		},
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
	// liveClaim, usage, or orphan detection). Exclude idekube-managed PVCs so
	// they are never cached twice across the two PVC informers.
	extFactory := informers.NewSharedInformerFactoryWithOptions(d.client, 0,
		informers.WithNamespace(d.namespace),
		informers.WithTransform(stripManagedFields),
		informers.WithTweakListOptions(func(o *metav1.ListOptions) { o.LabelSelector = "app.kubernetes.io/managed-by!=idekube" }))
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

	// Cluster-scoped read-only informers eliminate periodic live List() calls
	// for Nodes, StorageClasses, and RuntimeClasses during usage and inventory
	// collection. A worker whose chart withholds cluster RBAC marks the denied
	// informer forbidden rather than blocking startup or spamming watch logs.
	clusterFactory := informers.NewSharedInformerFactoryWithOptions(d.client, 0,
		informers.WithTransform(stripManagedFields))
	nodes := clusterFactory.Core().V1().Nodes()
	storageClasses := clusterFactory.Storage().V1().StorageClasses()
	runtimeClasses := clusterFactory.Node().V1().RuntimeClasses()
	nodesForbidden := &atomic.Bool{}
	storageClassesForbidden := &atomic.Bool{}
	runtimeClassesForbidden := &atomic.Bool{}
	attachOptionalWatchErrorHandler := func(inf cache.SharedIndexInformer, forbidden *atomic.Bool) {
		_ = inf.SetWatchErrorHandlerWithContext(func(wctx context.Context, r *cache.Reflector, err error) {
			if apierrors.IsForbidden(err) || apierrors.IsNotFound(err) {
				forbidden.Store(true)
				return
			}
			cache.DefaultWatchErrorHandler(wctx, r, err)
		})
	}
	attachOptionalWatchErrorHandler(nodes.Informer(), nodesForbidden)
	attachOptionalWatchErrorHandler(storageClasses.Informer(), storageClassesForbidden)
	attachOptionalWatchErrorHandler(runtimeClasses.Informer(), runtimeClassesForbidden)

	// Namespace-scoped read-only Pod informer for this worker's own agent pods
	// so active agents maintain a live Rendezvous hash ring for sidecar pushes.
	// If RBAC withholds pod watch in the agent namespace (e.g. before a chart
	// upgrade), the informer marks itself forbidden and the agent falls back to
	// leader-only pushing without error loops.
	var (
		agentFactory       informers.SharedInformerFactory
		agentPodsLister    corelisters.PodLister
		agentPodsSynced    cache.InformerSynced
		agentPodsForbidden *atomic.Bool
	)
	if d.agent.Namespace != "" && len(d.agent.Labels) > 0 {
		agentSel := labels.SelectorFromSet(d.agent.Labels)
		agentSelStr := agentSel.String()
		agentFactory = informers.NewSharedInformerFactoryWithOptions(d.client, 0,
			informers.WithNamespace(d.agent.Namespace),
			informers.WithTransform(stripManagedFields),
			informers.WithTweakListOptions(func(o *metav1.ListOptions) { o.LabelSelector = agentSelStr }))
		agentPods := agentFactory.Core().V1().Pods()
		agentPodsForbidden = &atomic.Bool{}
		_ = agentPods.Informer().SetWatchErrorHandlerWithContext(func(wctx context.Context, r *cache.Reflector, err error) {
			if apierrors.IsForbidden(err) || apierrors.IsNotFound(err) {
				if !agentPodsForbidden.Swap(true) {
					d.notifyPeersChanged()
				}
				return
			}
			cache.DefaultWatchErrorHandler(wctx, r, err)
		})
		matchesAgent := func(obj any) bool {
			if gone, ok := obj.(cache.DeletedFinalStateUnknown); ok {
				obj = gone.Obj
			}
			pod, ok := obj.(*corev1.Pod)
			return ok && agentSel.Matches(labels.Set(pod.Labels))
		}
		peerHandler := cache.ResourceEventHandlerFuncs{
			AddFunc: func(obj any) {
				if matchesAgent(obj) {
					d.notifyPeersChanged()
				}
			},
			UpdateFunc: func(oldObj, newObj any) {
				if !matchesAgent(newObj) && !matchesAgent(oldObj) {
					return
				}
				if !agentPeerRelevantUpdate(oldObj, newObj) {
					return
				}
				d.notifyPeersChanged()
			},
			DeleteFunc: func(obj any) {
				if matchesAgent(obj) {
					d.notifyPeersChanged()
				}
			},
		}
		if _, err := agentPods.Informer().AddEventHandler(peerHandler); err != nil {
			return err
		}
		agentPodsLister = agentPods.Lister()
		agentPodsSynced = agentPods.Informer().HasSynced
	}

	factory.Start(ctx.Done())
	extFactory.Start(ctx.Done())
	clusterFactory.Start(ctx.Done())
	if agentFactory != nil {
		agentFactory.Start(ctx.Done())
	}
	factory.WaitForCacheSync(ctx.Done())
	extFactory.WaitForCacheSync(ctx.Done())
	clusterSyncCtx, cancelClusterSync := context.WithTimeout(ctx, clusterInformerSyncTimeout)
	nodesOpt := optionalInformer[corelisters.NodeLister]{
		lister: nodes.Lister(), synced: nodes.Informer().HasSynced, forbidden: nodesForbidden,
	}
	storageClassesOpt := optionalInformer[storagelisters.StorageClassLister]{
		lister: storageClasses.Lister(), synced: storageClasses.Informer().HasSynced, forbidden: storageClassesForbidden,
	}
	runtimeClassesOpt := optionalInformer[nodelisters.RuntimeClassLister]{
		lister: runtimeClasses.Lister(), synced: runtimeClasses.Informer().HasSynced, forbidden: runtimeClassesForbidden,
	}
	var agentPodsOpt optionalInformer[corelisters.PodLister]
	if agentPodsSynced != nil {
		agentPodsOpt = optionalInformer[corelisters.PodLister]{
			lister: agentPodsLister, synced: agentPodsSynced, forbidden: agentPodsForbidden,
		}
	}

	syncChecks := []cache.InformerSynced{
		nodesOpt.settled,
		storageClassesOpt.settled,
		runtimeClassesOpt.settled,
	}
	if agentPodsSynced != nil {
		syncChecks = append(syncChecks, agentPodsOpt.settled)
	}
	cache.WaitForCacheSync(clusterSyncCtx.Done(), syncChecks...)
	cancelClusterSync()

	d.views.Store(&views{
		sets: sets.Lister(), deployments: deployments.Lister(), pods: pods.Lister(),
		policies: policies.Lister(), claims: claims.Lister(), extClaims: extClaims.Lister(),
		secrets:        secrets.Lister(),
		nodes:          nodesOpt,
		storageClasses: storageClassesOpt,
		runtimeClasses: runtimeClassesOpt,
		agentPods:      agentPodsOpt,
		changed:        changed,
	})
	// Whatever is cached by now is routable.
	changed()
	d.notifyPeersChanged()
	<-ctx.Done()
	d.views.Store(nil)
	factory.Shutdown()
	extFactory.Shutdown()
	clusterFactory.Shutdown()
	if agentFactory != nil {
		agentFactory.Shutdown()
	}
	return nil
}

// relevantUpdate filters out no-op informer ticks (e.g. ResourceVersion-only
// bumps or unrelated condition timestamps) while preserving every field that
// affects workspace, volume, routing, sidecar, or policy observation.
func relevantUpdate(oldObj, newObj any) bool {
	if oldObj == nil || newObj == nil {
		return true
	}
	switch oldVal := oldObj.(type) {
	case *appsv1.StatefulSet:
		newVal, ok := newObj.(*appsv1.StatefulSet)
		if !ok {
			return true
		}
		if metaChanged(oldVal, newVal) {
			return true
		}
		return oldVal.Generation != newVal.Generation ||
			oldVal.Status.ObservedGeneration != newVal.Status.ObservedGeneration ||
			replicas(oldVal) != replicas(newVal) ||
			oldVal.Status.Replicas != newVal.Status.Replicas ||
			oldVal.Status.ReadyReplicas != newVal.Status.ReadyReplicas ||
			oldVal.Status.CurrentReplicas != newVal.Status.CurrentReplicas ||
			oldVal.Status.UpdatedReplicas != newVal.Status.UpdatedReplicas
	case *appsv1.Deployment:
		newVal, ok := newObj.(*appsv1.Deployment)
		if !ok {
			return true
		}
		if metaChanged(oldVal, newVal) {
			return true
		}
		return oldVal.Generation != newVal.Generation ||
			oldVal.Status.ObservedGeneration != newVal.Status.ObservedGeneration ||
			deployReplicas(oldVal) != deployReplicas(newVal) ||
			oldVal.Status.Replicas != newVal.Status.Replicas ||
			oldVal.Status.ReadyReplicas != newVal.Status.ReadyReplicas ||
			oldVal.Status.UpdatedReplicas != newVal.Status.UpdatedReplicas
	case *corev1.Pod:
		newVal, ok := newObj.(*corev1.Pod)
		if !ok {
			return true
		}
		if metaChanged(oldVal, newVal) {
			return true
		}
		return oldVal.Status.Phase != newVal.Status.Phase ||
			oldVal.Status.PodIP != newVal.Status.PodIP ||
			oldVal.Spec.NodeName != newVal.Spec.NodeName ||
			len(oldVal.Spec.SchedulingGates) != len(newVal.Spec.SchedulingGates) ||
			podReady(oldVal) != podReady(newVal) ||
			podScheduledChanged(oldVal, newVal) ||
			!containerStatusesEqual(oldVal.Status.InitContainerStatuses, newVal.Status.InitContainerStatuses) ||
			!containerStatusesEqual(oldVal.Status.ContainerStatuses, newVal.Status.ContainerStatuses)
	case *corev1.PersistentVolumeClaim:
		newVal, ok := newObj.(*corev1.PersistentVolumeClaim)
		if !ok {
			return true
		}
		if metaChanged(oldVal, newVal) {
			return true
		}
		return oldVal.Generation != newVal.Generation ||
			oldVal.Status.Phase != newVal.Status.Phase ||
			capacityOf(oldVal) != capacityOf(newVal) ||
			requestedOf(oldVal) != requestedOf(newVal) ||
			!pvcConditionsEqual(oldVal.Status.Conditions, newVal.Status.Conditions)
	case *networkingv1.NetworkPolicy:
		newVal, ok := newObj.(*networkingv1.NetworkPolicy)
		if !ok {
			return true
		}
		if metaChanged(oldVal, newVal) {
			return true
		}
		return oldVal.Generation != newVal.Generation ||
			!reflect.DeepEqual(oldVal.Spec, newVal.Spec)
	default:
		return true
	}
}

func metaChanged(oldObj, newObj metav1.Object) bool {
	if oldObj.GetUID() != newObj.GetUID() {
		return true
	}
	if (oldObj.GetDeletionTimestamp() == nil) != (newObj.GetDeletionTimestamp() == nil) {
		return true
	}
	if !maps.Equal(oldObj.GetLabels(), newObj.GetLabels()) {
		return true
	}
	return !idekubeAnnotationsEqual(oldObj.GetAnnotations(), newObj.GetAnnotations())
}

func idekubeAnnotationsEqual(a, b map[string]string) bool {
	const prefix = "idekube.io/"
	for k, v := range a {
		if strings.HasPrefix(k, prefix) {
			if bv, ok := b[k]; !ok || bv != v {
				return false
			}
		}
	}
	for k := range b {
		if strings.HasPrefix(k, prefix) {
			if _, ok := a[k]; !ok {
				return false
			}
		}
	}
	return true
}

func deployReplicas(d *appsv1.Deployment) int32 {
	if d.Spec.Replicas == nil {
		return 1
	}
	return *d.Spec.Replicas
}

func podScheduledChanged(a, b *corev1.Pod) bool {
	find := func(pod *corev1.Pod) (corev1.ConditionStatus, string, bool) {
		for _, c := range pod.Status.Conditions {
			if c.Type == corev1.PodScheduled {
				return c.Status, c.Reason, true
			}
		}
		return "", "", false
	}
	as, ar, aok := find(a)
	bs, br, bok := find(b)
	return aok != bok || as != bs || ar != br
}

func containerStatusesEqual(a, b []corev1.ContainerStatus) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		x, y := a[i], b[i]
		if x.Name != y.Name || x.ContainerID != y.ContainerID || x.Ready != y.Ready || !boolPtrEqual(x.Started, y.Started) {
			return false
		}
		if (x.State.Running != nil) != (y.State.Running != nil) {
			return false
		}
		if !waitingEqual(x.State.Waiting, y.State.Waiting) || !terminatedEqual(x.State.Terminated, y.State.Terminated) {
			return false
		}
	}
	return true
}

func boolPtrEqual(a, b *bool) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func waitingEqual(a, b *corev1.ContainerStateWaiting) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Reason == b.Reason && a.Message == b.Message
}

func terminatedEqual(a, b *corev1.ContainerStateTerminated) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Reason == b.Reason && a.ExitCode == b.ExitCode
}

func pvcConditionsEqual(a, b []corev1.PersistentVolumeClaimCondition) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Type != b[i].Type || a[i].Status != b[i].Status || a[i].Reason != b[i].Reason {
			return false
		}
	}
	return true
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

var (
	_ worker.SidecarLookup = (*Driver)(nil)

	sidecarPortStr      = strconv.Itoa(worker.SidecarPort)
	sidecarAgentPortStr = strconv.Itoa(worker.SidecarAgentPort)
)

func (d *Driver) ownsLabels(lbls map[string]string) bool {
	if lbls["app.kubernetes.io/managed-by"] != "idekube" {
		return false
	}
	if instance := d.agent.Labels["app.kubernetes.io/instance"]; instance != "" {
		return lbls[AgentLabel] == instance
	}
	_, hasAgent := lbls[AgentLabel]
	return !hasAgent
}

func buildSidecarTarget(id string, set *appsv1.StatefulSet, pod *corev1.Pod) (worker.SidecarTarget, bool) {
	if id == "" || replicas(set) == 0 || set.Annotations[SidecarTokenAnnotation] == "" {
		return worker.SidecarTarget{}, false
	}
	if pod == nil || pod.DeletionTimestamp != nil || pod.Status.PodIP == "" {
		return worker.SidecarTarget{}, false
	}
	for _, status := range pod.Status.InitContainerStatuses {
		if status.Name != sidecarDir || status.State.Running == nil {
			continue
		}
		target := worker.SidecarTarget{
			Workspace:   id,
			Address:     net.JoinHostPort(pod.Status.PodIP, sidecarPortStr),
			Token:       set.Annotations[SidecarTokenAnnotation],
			AccessToken: set.Annotations[TokenAnnotation],
			Container:   status.ContainerID,
			Starting:    sidecarStarting(pod, status),
		}
		if pod.Annotations[SidecarMTLSAnnotation] == "1" || hasMTLSSidecar(pod) {
			target.AgentAddress = net.JoinHostPort(pod.Status.PodIP, sidecarAgentPortStr)
			target.MTLS = true
		}
		return target, true
	}
	return worker.SidecarTarget{}, false
}

// Sidecar returns the running sidecar target for one workspace from the synced
// informers without listing the whole namespace.
func (d *Driver) Sidecar(workspaceID string) (worker.SidecarTarget, bool, error) {
	if workspaceID == "" {
		return worker.SidecarTarget{}, false, nil
	}
	v := d.views.Load()
	if v == nil {
		return worker.SidecarTarget{}, false, errors.New("the cluster is not watched yet")
	}
	setName := WorkspaceName(workspaceID)
	set, err := v.sets.StatefulSets(d.namespace).Get(setName)
	if apierrors.IsNotFound(err) {
		return worker.SidecarTarget{}, false, nil
	}
	if err != nil {
		return worker.SidecarTarget{}, false, err
	}
	if set.Labels[WorkspaceLabel] != workspaceID || !d.ownsLabels(set.Labels) {
		return worker.SidecarTarget{}, false, nil
	}
	if replicas(set) == 0 || set.Annotations[SidecarTokenAnnotation] == "" {
		return worker.SidecarTarget{}, false, nil
	}
	pod, err := v.pods.Pods(d.namespace).Get(setName + "-0")
	if apierrors.IsNotFound(err) {
		return worker.SidecarTarget{}, false, nil
	}
	if err != nil {
		return worker.SidecarTarget{}, false, err
	}
	target, ok := buildSidecarTarget(workspaceID, set, pod)
	return target, ok, nil
}

// Sidecars are the sidecars of running workspaces that run, from what the
// informers know: a sidecar runs before its startup probe passes, which
// waits for its configuration, so a running one is configured at once.
func (d *Driver) Sidecars() ([]worker.SidecarTarget, error) {
	v := d.views.Load()
	if v == nil {
		return nil, errors.New("the cluster is not watched yet")
	}
	sets, err := v.sets.StatefulSets(d.namespace).List(d.owned())
	if err != nil {
		return nil, err
	}
	pods := v.pods.Pods(d.namespace)
	out := make([]worker.SidecarTarget, 0, len(sets))
	for _, set := range sets {
		id := set.Labels[WorkspaceLabel]
		if id == "" || replicas(set) == 0 || set.Annotations[SidecarTokenAnnotation] == "" {
			continue
		}
		pod, err := pods.Get(set.Name + "-0")
		if err != nil {
			continue
		}
		if target, ok := buildSidecarTarget(id, set, pod); ok {
			out = append(out, target)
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

func sidecarStarting(pod *corev1.Pod, sidecarStatus corev1.ContainerStatus) bool {
	if !podReady(pod) {
		return true
	}
	if sidecarStatus.Started != nil && !*sidecarStatus.Started {
		return true
	}
	for _, c := range pod.Status.ContainerStatuses {
		if c.Name == "workspace" && !c.Ready {
			return true
		}
	}
	return false
}

func podSupportsSidecarSharding(pod *corev1.Pod) bool {
	return pod.Annotations[SidecarShardingAnnotation] == SidecarShardingVersion ||
		pod.Labels[SidecarShardingAnnotation] == SidecarShardingVersion
}

func agentPeerRelevantUpdate(oldObj, newObj any) bool {
	oldPod, okOld := oldObj.(*corev1.Pod)
	newPod, okNew := newObj.(*corev1.Pod)
	if !okOld || !okNew {
		return true
	}
	return oldPod.UID != newPod.UID ||
		(oldPod.DeletionTimestamp == nil) != (newPod.DeletionTimestamp == nil) ||
		oldPod.Status.Phase != newPod.Status.Phase ||
		podReady(oldPod) != podReady(newPod) ||
		podSupportsSidecarSharding(oldPod) != podSupportsSidecarSharding(newPod)
}

// SidecarPeers returns the sorted pod UIDs of ready, non-terminating,
// sharding-capable agent pods in the agent's namespace, and reports whether
// active peer discovery is available and synced.
func (d *Driver) SidecarPeers() ([]string, bool) {
	v := d.views.Load()
	if v == nil || v.agentPods.state() != informerReady {
		return nil, false
	}
	pods, err := v.agentPods.lister.Pods(d.agent.Namespace).List(labels.SelectorFromSet(d.agent.Labels))
	if err != nil {
		return nil, false
	}
	peers := make([]string, 0, len(pods))
	for _, pod := range pods {
		if pod.UID == "" || pod.DeletionTimestamp != nil || pod.Status.Phase != corev1.PodRunning {
			continue
		}
		if !podReady(pod) || !podSupportsSidecarSharding(pod) {
			continue
		}
		peers = append(peers, string(pod.UID))
	}
	slices.Sort(peers)
	return slices.Compact(peers), true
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
	nodes, err := d.listNodes(ctx)
	if err != nil {
		return nil, err
	}
	for _, node := range nodes {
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
	for _, pk := range slices.Sorted(maps.Keys(poolTotals)) {
		out.ResourcePools = append(out.ResourcePools, &workerv1.ResourcePool{
			Selector: pk, Resources: poolTotals[pk],
		})
	}
	storageClasses, err := d.listStorageClasses(ctx)
	if err != nil {
		return nil, err
	}
	for _, class := range storageClasses {
		out.StorageClasses = append(out.StorageClasses, class.Name)
		if class.AllowVolumeExpansion == nil || !*class.AllowVolumeExpansion {
			out.FixedStorageClasses = append(out.FixedStorageClasses, class.Name)
		}
	}
	runtimeClasses, err := d.listRuntimeClasses(ctx)
	if err != nil {
		return nil, err
	}
	for _, class := range runtimeClasses {
		out.RuntimeClasses = append(out.RuntimeClasses, class.Name)
	}
	slices.Sort(out.StorageClasses)
	slices.Sort(out.FixedStorageClasses)
	slices.Sort(out.RuntimeClasses)
	return out, nil
}

func (d *Driver) listNodes(ctx context.Context) ([]*corev1.Node, error) {
	if v := d.views.Load(); v != nil {
		switch v.nodes.state() {
		case informerReady:
			return v.nodes.lister.List(labels.Everything())
		case informerForbidden:
			return nil, nil
		}
	}
	listed, err := d.client.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err := allowed(err); err != nil {
		return nil, err
	}
	if listed == nil {
		return nil, nil
	}
	out := make([]*corev1.Node, len(listed.Items))
	for i := range listed.Items {
		out[i] = &listed.Items[i]
	}
	return out, nil
}

func (d *Driver) listStorageClasses(ctx context.Context) ([]*storagev1.StorageClass, error) {
	if v := d.views.Load(); v != nil {
		switch v.storageClasses.state() {
		case informerReady:
			return v.storageClasses.lister.List(labels.Everything())
		case informerForbidden:
			return nil, nil
		}
	}
	listed, err := d.client.StorageV1().StorageClasses().List(ctx, metav1.ListOptions{})
	if err := allowed(err); err != nil {
		return nil, err
	}
	if listed == nil {
		return nil, nil
	}
	out := make([]*storagev1.StorageClass, len(listed.Items))
	for i := range listed.Items {
		out[i] = &listed.Items[i]
	}
	return out, nil
}

func (d *Driver) listRuntimeClasses(ctx context.Context) ([]*nodev1.RuntimeClass, error) {
	if v := d.views.Load(); v != nil {
		switch v.runtimeClasses.state() {
		case informerReady:
			return v.runtimeClasses.lister.List(labels.Everything())
		case informerForbidden:
			return nil, nil
		}
	}
	listed, err := d.client.NodeV1().RuntimeClasses().List(ctx, metav1.ListOptions{})
	if err := allowed(err); err != nil {
		return nil, err
	}
	if listed == nil {
		return nil, nil
	}
	out := make([]*nodev1.RuntimeClass, len(listed.Items))
	for i := range listed.Items {
		out[i] = &listed.Items[i]
	}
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
