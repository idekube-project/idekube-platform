package kubernetes

import (
	"context"
	"slices"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/client-go/informers"
	"k8s.io/client-go/tools/cache"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
)

var managed = labels.SelectorFromSet(managedBy).String()

// Watch reports the workspaces and volumes whose objects change, until ctx ends.
func (d *Driver) Watch(ctx context.Context, changed func(*workerv1.Changed)) error {
	factory := informers.NewSharedInformerFactoryWithOptions(d.client, 0,
		informers.WithNamespace(d.namespace),
		informers.WithTweakListOptions(func(o *metav1.ListOptions) { o.LabelSelector = managed }))
	report := func(obj any) {
		if gone, ok := obj.(cache.DeletedFinalStateUnknown); ok {
			obj = gone.Obj
		}
		object, err := meta.Accessor(obj)
		if err != nil {
			return
		}
		switch l := object.GetLabels(); {
		case l[WorkspaceLabel] != "":
			changed(&workerv1.Changed{Workspaces: []string{l[WorkspaceLabel]}})
		case l[VolumeLabel] != "":
			changed(&workerv1.Changed{Volumes: []string{l[VolumeLabel]}})
		}
	}
	handler := cache.ResourceEventHandlerFuncs{
		AddFunc:    report,
		UpdateFunc: func(_, obj any) { report(obj) },
		DeleteFunc: report,
	}
	for _, informer := range []cache.SharedIndexInformer{
		factory.Apps().V1().Deployments().Informer(),
		factory.Core().V1().Pods().Informer(),
		factory.Core().V1().PersistentVolumeClaims().Informer(),
	} {
		if _, err := informer.AddEventHandler(handler); err != nil {
			return err
		}
	}
	factory.Start(ctx.Done())
	<-ctx.Done()
	factory.Shutdown()
	return nil
}

// Known lists the workspaces that have a Deployment and the volumes that have a claim.
func (d *Driver) Known(ctx context.Context) (*workerv1.Changed, error) {
	options := metav1.ListOptions{LabelSelector: managed}
	deployments, err := d.client.AppsV1().Deployments(d.namespace).List(ctx, options)
	if err != nil {
		return nil, err
	}
	claims, err := d.client.CoreV1().PersistentVolumeClaims(d.namespace).List(ctx, options)
	if err != nil {
		return nil, err
	}
	known := &workerv1.Changed{}
	for _, deployment := range deployments.Items {
		if id := deployment.Labels[WorkspaceLabel]; id != "" {
			known.Workspaces = append(known.Workspaces, id)
		}
	}
	for _, claim := range claims.Items {
		if id := claim.Labels[VolumeLabel]; id != "" {
			known.Volumes = append(known.Volumes, id)
		}
	}
	return known, nil
}

// Inventory sums what the ready, schedulable nodes can allocate. Without
// permission to read nodes or classes, that part is left empty.
func (d *Driver) Inventory(ctx context.Context) (*workerv1.Inventory, error) {
	out := &workerv1.Inventory{Accelerators: map[string]uint32{}}
	cfg := d.settings()
	nodes, err := d.client.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err := allowed(err); err != nil {
		return nil, err
	}
	if nodes != nil {
		for i := range nodes.Items {
			node := &nodes.Items[i]
			if !schedulable(node) {
				continue
			}
			allocatable := node.Status.Allocatable
			out.CpuM += uint64(allocatable.Cpu().MilliValue())
			out.MemoryMb += uint64(allocatable.Memory().Value() >> 20)
			for _, class := range cfg.Accelerators {
				if !matches(node.Labels, cfg.NodeSelector) || !matches(node.Labels, class.NodeSelector) {
					continue
				}
				if devices, ok := allocatable[corev1.ResourceName(class.Resource)]; ok {
					out.Accelerators[class.Name] += uint32(devices.Value())
				}
			}
		}
	}
	storage, err := d.client.StorageV1().StorageClasses().List(ctx, metav1.ListOptions{})
	if err := allowed(err); err != nil {
		return nil, err
	}
	if storage != nil {
		for _, class := range storage.Items {
			out.StorageClasses = append(out.StorageClasses, class.Name)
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

func matches(have, want map[string]string) bool {
	for key, value := range want {
		if got, ok := have[key]; !ok || got != value {
			return false
		}
	}
	return true
}
