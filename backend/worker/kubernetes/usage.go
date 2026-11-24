package kubernetes

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
)

// summary is the part of the kubelet's Summary API usage reads: what each
// node and pod use, and the volumes pods mount.
type summary struct {
	Node nodeStats `json:"node"`
	Pods []struct {
		PodRef struct {
			Name      string    `json:"name"`
			Namespace string    `json:"namespace"`
			UID       types.UID `json:"uid"`
		} `json:"podRef"`
		CPU     *cpuStats    `json:"cpu"`
		Memory  *memoryStats `json:"memory"`
		Network *struct {
			RxBytes *uint64 `json:"rxBytes"`
			TxBytes *uint64 `json:"txBytes"`
		} `json:"network"`
		Volumes []struct {
			UsedBytes     *uint64 `json:"usedBytes"`
			CapacityBytes *uint64 `json:"capacityBytes"`
			PVCRef        *struct {
				Name      string `json:"name"`
				Namespace string `json:"namespace"`
			} `json:"pvcRef"`
		} `json:"volume"`
	} `json:"pods"`
}

type nodeStats struct {
	CPU    *cpuStats    `json:"cpu"`
	Memory *memoryStats `json:"memory"`
}

type cpuStats struct {
	UsageNanoCores *uint64 `json:"usageNanoCores"`
}

type memoryStats struct {
	WorkingSetBytes *uint64 `json:"workingSetBytes"`
}

func value(v *uint64) uint64 {
	if v == nil {
		return 0
	}
	return *v
}

// counted is what a pod had received and sent when it was last sampled,
// to tell how much over the window.
type counted struct {
	rx, tx uint64
}

// sampler keeps what usage needs of the previous window.
type sampler struct {
	mu      sync.Mutex
	at      time.Time
	traffic map[types.UID]counted
}

const (
	// How many nodes are asked at once, and how long each has to answer.
	usageParallel    = 8
	nodeUsageTimeout = 10 * time.Second
)

// Usage samples what the worker's workspaces, the volumes they mount and the
// nodes they run on use now, from each node's kubelet through the API
// server. Traffic is what moved since the previous sample, none for the
// first a leader takes.
func (d *Driver) Usage(ctx context.Context) (*workerv1.Usage, error) {
	nodes, err := d.client.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	summaries := make([]*summary, len(nodes.Items))
	var g errgroup.Group
	g.SetLimit(usageParallel)
	for i := range nodes.Items {
		node := &nodes.Items[i]
		if !schedulable(node) {
			continue
		}
		g.Go(func() error {
			nodeCtx, cancel := context.WithTimeout(ctx, nodeUsageTimeout)
			defer cancel()
			raw, err := d.client.CoreV1().RESTClient().Get().
				AbsPath("/api/v1/nodes", node.Name, "proxy", "stats", "summary").DoRaw(nodeCtx)
			if err != nil {
				// A node that does not answer is left out of this window.
				return nil //nolint:nilerr
			}
			s := &summary{}
			if err := json.Unmarshal(raw, s); err == nil {
				summaries[i] = s
			}
			return nil
		})
	}
	_ = g.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	d.sample.mu.Lock()
	defer d.sample.mu.Unlock()
	now := time.Now()
	window := now.Sub(d.sample.at)
	first := d.sample.at.IsZero()
	traffic := map[types.UID]counted{}
	out := &workerv1.Usage{At: now.Unix(), WindowS: uint32(window.Seconds())}
	volumes := map[string]*workerv1.VolumeUsage{}
	for i, s := range summaries {
		if s == nil {
			continue
		}
		node := &nodes.Items[i]
		allocatable := node.Status.Allocatable
		out.Nodes = append(out.Nodes, &workerv1.NodeUsage{
			Name: node.Name, CpuM: value(s.Node.cpu()) / 1e6, MemoryMb: value(s.Node.memory()) >> 20,
			AllocatableCpuM:     uint64(allocatable.Cpu().MilliValue()),
			AllocatableMemoryMb: uint64(allocatable.Memory().Value() >> 20),
		})
		for _, pod := range s.Pods {
			if pod.PodRef.Namespace != d.namespace {
				continue
			}
			found := d.pod(pod.PodRef.Name)
			if found == nil || found.Labels[WorkspaceLabel] == "" {
				continue
			}
			// A pod that just started has no stats yet, or none of its
			// containers counted, which reads as no memory at all: it is not
			// using none.
			if pod.Memory == nil || value(pod.Memory.WorkingSetBytes) == 0 || pod.CPU == nil || pod.CPU.UsageNanoCores == nil {
				continue
			}
			w := &workerv1.WorkspaceUsage{
				Id: found.Labels[WorkspaceLabel], CpuM: value(pod.CPU.UsageNanoCores) / 1e6,
				MemoryMb: value(pod.Memory.WorkingSetBytes) >> 20,
			}
			if pod.Network != nil {
				now := counted{rx: value(pod.Network.RxBytes), tx: value(pod.Network.TxBytes)}
				traffic[pod.PodRef.UID] = now
				if before, ok := d.sample.traffic[pod.PodRef.UID]; ok && !first && now.rx >= before.rx && now.tx >= before.tx {
					w.NetworkRxBytes, w.NetworkTxBytes = now.rx-before.rx, now.tx-before.tx
				}
			}
			out.Workspaces = append(out.Workspaces, w)
			for _, v := range pod.Volumes {
				if v.PVCRef == nil || v.PVCRef.Namespace != d.namespace {
					continue
				}
				claim := d.claim(v.PVCRef.Name)
				if claim == nil || claim.Labels[VolumeLabel] == "" {
					continue
				}
				id := claim.Labels[VolumeLabel]
				volumes[id] = &workerv1.VolumeUsage{Id: id, UsedMb: value(v.UsedBytes) >> 20, CapacityMb: value(v.CapacityBytes) >> 20}
			}
		}
	}
	for _, v := range volumes {
		out.Volumes = append(out.Volumes, v)
	}
	d.sample.at, d.sample.traffic = now, traffic
	return out, nil
}

func (n nodeStats) cpu() *uint64 {
	if n.CPU == nil {
		return nil
	}
	return n.CPU.UsageNanoCores
}

func (n nodeStats) memory() *uint64 {
	if n.Memory == nil {
		return nil
	}
	return n.Memory.WorkingSetBytes
}

// pod and claim are what the watched cache holds of the worker's own.
func (d *Driver) pod(name string) *corev1.Pod {
	v := d.views.Load()
	if v == nil {
		return nil
	}
	pod, err := v.pods.Pods(d.namespace).Get(name)
	if err != nil {
		return nil
	}
	return pod
}

func (d *Driver) claim(name string) *corev1.PersistentVolumeClaim {
	v := d.views.Load()
	if v == nil {
		return nil
	}
	claim, err := v.claims.PersistentVolumeClaims(d.namespace).Get(name)
	if err != nil {
		return nil
	}
	return claim
}
