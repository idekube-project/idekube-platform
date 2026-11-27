package kubernetes

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sync/errgroup"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"

	"github.com/idekube-project/idekube-platform/backend/core/logging"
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
		Containers []struct {
			Accelerators []acceleratorStats `json:"accelerators"`
		} `json:"containers"`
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
	Fs     *fsStats     `json:"fs"`
}

type cpuStats struct {
	UsageNanoCores *uint64 `json:"usageNanoCores"`
}

type memoryStats struct {
	WorkingSetBytes *uint64 `json:"workingSetBytes"`
}

type fsStats struct {
	UsedBytes     *uint64 `json:"usedBytes"`
	CapacityBytes *uint64 `json:"capacityBytes"`
}

type acceleratorStats struct {
	Make        string `json:"make"`
	Model       string `json:"model"`
	ID          string `json:"id"`
	MemoryTotal uint64 `json:"memoryTotal"`
	MemoryUsed  uint64 `json:"memoryUsed"`
	DutyCycle   uint64 `json:"dutyCycle"`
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
	usageParallel      = 8
	nodeUsageTimeout   = 10 * time.Second
	defaultKubeletPort = 10250
	maxSummaryBytes    = 32 << 20
)

// workspaceNodes returns the set of node names currently hosting live workspace
// pods from the synced Pod informer cache.
func (d *Driver) workspaceNodes() (map[string]bool, bool) {
	v := d.views.Load()
	if v == nil {
		return nil, false
	}
	pods, err := v.pods.Pods(d.namespace).List(labels.SelectorFromSet(managedBy))
	if err != nil {
		return nil, false
	}
	out := map[string]bool{}
	for _, pod := range pods {
		if pod.Labels[WorkspaceLabel] != "" && pod.Spec.NodeName != "" && livePod(pod) {
			out[pod.Spec.NodeName] = true
		}
	}
	return out, true
}

// kubeletEndpoint builds the direct kubelet Summary API URL for node, which
// authorizes via least-privilege nodes/stats RBAC instead of nodes/proxy.
func kubeletEndpoint(node *corev1.Node) string {
	var ip string
	for _, addr := range node.Status.Addresses {
		if addr.Type == corev1.NodeInternalIP && addr.Address != "" {
			ip = addr.Address
			break
		}
	}
	if ip == "" {
		for _, addr := range node.Status.Addresses {
			if addr.Type == corev1.NodeExternalIP && addr.Address != "" {
				ip = addr.Address
				break
			}
		}
	}
	if ip == "" {
		ip = node.Name
	}
	port := int(node.Status.DaemonEndpoints.KubeletEndpoint.Port)
	if port <= 0 {
		port = defaultKubeletPort
	}
	return "https://" + net.JoinHostPort(ip, strconv.Itoa(port)) + "/stats/summary"
}

func (d *Driver) scrapeKubelet(ctx context.Context, node *corev1.Node) ([]byte, error) {
	if d.kubeletClient == nil {
		return nil, errors.New("kubelet HTTP client is not configured")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, kubeletEndpoint(node), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := d.kubeletClient.Do(req)
	if err != nil {
		var unknownAuth x509.UnknownAuthorityError
		var hostErr x509.HostnameError
		if (errors.As(err, &unknownAuth) || errors.As(err, &hostErr)) && d.kubeletTLSErrLogged.CompareAndSwap(false, true) {
			logging.For("kubernetes").WarnContext(ctx,
				"direct kubelet TLS verification failed; configure kubelet serving certificates signed by the cluster CA or set IDEKUBE_KUBELET_INSECURE_TLS=true",
				"node", node.Name, "error", err)
		}
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("kubelet %s answered %s", node.Name, resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, maxSummaryBytes))
}

// Usage samples what the worker's workspaces, the volumes they mount and the
// nodes hosting them use now, directly from each active node's kubelet Summary
// API using least-privilege nodes/stats RBAC. Partial results are returned when
// individual nodes time out so one slow node never discards the whole window.
func (d *Driver) Usage(ctx context.Context) (*workerv1.Usage, error) {
	activeNodes, synced := d.workspaceNodes()
	if !synced || len(activeNodes) == 0 {
		return d.buildUsage(nil, nil, time.Now()), nil
	}
	nodes, err := d.client.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	targetNodes := make([]corev1.Node, 0, len(activeNodes))
	for i := range nodes.Items {
		node := &nodes.Items[i]
		if activeNodes[node.Name] {
			targetNodes = append(targetNodes, *node)
		}
	}
	if len(targetNodes) == 0 {
		return d.buildUsage(nil, nil, time.Now()), nil
	}
	scrape := d.scrapeNode
	if scrape == nil {
		scrape = d.scrapeKubelet
	}
	summaries := make([]*summary, len(targetNodes))
	var collected atomic.Int64
	var g errgroup.Group
	g.SetLimit(usageParallel)
	for i := range targetNodes {
		node := &targetNodes[i]
		g.Go(func() error {
			nodeCtx, cancel := context.WithTimeout(ctx, nodeUsageTimeout)
			defer cancel()
			raw, err := scrape(nodeCtx, node)
			if err != nil {
				// A node that does not answer is left out of this window.
				return nil //nolint:nilerr
			}
			s := &summary{}
			if err := json.Unmarshal(raw, s); err == nil {
				summaries[i] = s
				collected.Add(1)
			}
			return nil
		})
	}
	_ = g.Wait()
	if err := ctx.Err(); err != nil && collected.Load() == 0 {
		return nil, err
	}

	return d.buildUsage(targetNodes, summaries, time.Now()), nil
}

// gpuResources returns the deduplicated set of Kubernetes extended resource
// names configured as accelerators on this worker.
func (d *Driver) gpuResources() []corev1.ResourceName {
	seen := map[corev1.ResourceName]bool{}
	var out []corev1.ResourceName
	for _, acc := range d.settings().Accelerators {
		name := corev1.ResourceName(acc.Resource)
		if name != "" && !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	return out
}

// nodeAllocatedGPUs counts GPUs requested by live workspace pods per node.
func (d *Driver) nodeAllocatedGPUs(resources []corev1.ResourceName) map[string]uint32 {
	out := map[string]uint32{}
	if len(resources) == 0 {
		return out
	}
	v := d.views.Load()
	if v == nil {
		return out
	}
	pods, err := v.pods.Pods(d.namespace).List(labels.SelectorFromSet(managedBy))
	if err != nil {
		return out
	}
	for _, pod := range pods {
		if pod.Spec.NodeName == "" || !livePod(pod) {
			continue
		}
		for _, c := range pod.Spec.Containers {
			for _, res := range resources {
				if q, ok := c.Resources.Limits[res]; ok && q.Value() > 0 {
					out[pod.Spec.NodeName] += uint32(q.Value())
				} else if q, ok := c.Resources.Requests[res]; ok && q.Value() > 0 {
					out[pod.Spec.NodeName] += uint32(q.Value())
				}
			}
		}
	}
	return out
}

func (d *Driver) buildUsage(nodes []corev1.Node, summaries []*summary, now time.Time) *workerv1.Usage {
	d.sample.mu.Lock()
	defer d.sample.mu.Unlock()
	window := now.Sub(d.sample.at)
	first := d.sample.at.IsZero()
	traffic := map[types.UID]counted{}
	out := &workerv1.Usage{At: now.Unix(), WindowS: uint32(max(window.Seconds(), 0))}
	volumes := map[string]*workerv1.VolumeUsage{}
	gpuResources := d.gpuResources()
	allocatedGPUs := d.nodeAllocatedGPUs(gpuResources)

	for i, s := range summaries {
		if s == nil {
			continue
		}
		node := &nodes[i]
		allocatable := node.Status.Allocatable
		var gpuCount uint32
		for _, res := range gpuResources {
			if q, ok := allocatable[res]; ok && q.Value() > 0 {
				gpuCount += uint32(q.Value())
			}
		}
		// Aggregate node-level GPU utilization and VRAM from all pods on the node
		// that report accelerator stats, deduplicated by device ID when set.
		seenAcc := map[string]bool{}
		var gpuBusySum, gpuBusyCount, gpuMemUsed, gpuMemTotal uint64

		for _, pod := range s.Pods {
			var podAccs []*workerv1.AcceleratorUsage
			for _, c := range pod.Containers {
				for _, acc := range c.Accelerators {
					busy := min(acc.DutyCycle, 100)
					podAccs = append(podAccs, &workerv1.AcceleratorUsage{
						BusyPercent: uint32(busy),
						MemoryMb:    acc.MemoryUsed >> 20,
					})
					if acc.ID != "" {
						if seenAcc[acc.ID] {
							continue
						}
						seenAcc[acc.ID] = true
					}
					gpuBusySum += busy
					gpuBusyCount++
					gpuMemUsed += acc.MemoryUsed
					gpuMemTotal += acc.MemoryTotal
				}
			}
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
				Id:           found.Labels[WorkspaceLabel],
				CpuM:         value(pod.CPU.UsageNanoCores) / 1e6,
				MemoryMb:     value(pod.Memory.WorkingSetBytes) >> 20,
				Accelerators: podAccs,
			}
			if pod.Network != nil {
				nowTraffic := counted{rx: value(pod.Network.RxBytes), tx: value(pod.Network.TxBytes)}
				traffic[pod.PodRef.UID] = nowTraffic
				if before, ok := d.sample.traffic[pod.PodRef.UID]; ok && !first && nowTraffic.rx >= before.rx && nowTraffic.tx >= before.tx {
					w.NetworkRxBytes, w.NetworkTxBytes = nowTraffic.rx-before.rx, nowTraffic.tx-before.tx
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

		gpuUsed := max(allocatedGPUs[node.Name], uint32(gpuBusyCount))
		if gpuCount == 0 && gpuUsed > 0 {
			gpuCount = gpuUsed
		}
		var gpuBusyPercent uint32
		if gpuBusyCount > 0 {
			gpuBusyPercent = uint32(gpuBusySum / gpuBusyCount)
		}
		out.Nodes = append(out.Nodes, &workerv1.NodeUsage{
			Name:                node.Name,
			CpuM:                value(s.Node.cpu()) / 1e6,
			MemoryMb:            value(s.Node.memory()) >> 20,
			AllocatableCpuM:     uint64(allocatable.Cpu().MilliValue()),
			AllocatableMemoryMb: uint64(allocatable.Memory().Value() >> 20),
			FsUsedMb:            value(s.Node.fsUsed()) >> 20,
			FsCapacityMb:        value(s.Node.fsCapacity()) >> 20,
			GpuCount:            gpuCount,
			GpuUsed:             gpuUsed,
			GpuBusyPercent:      gpuBusyPercent,
			GpuMemoryUsedMb:     gpuMemUsed >> 20,
			GpuMemoryTotalMb:    gpuMemTotal >> 20,
		})
	}
	for _, v := range volumes {
		out.Volumes = append(out.Volumes, v)
	}
	d.sample.at, d.sample.traffic = now, traffic
	return out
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

func (n nodeStats) fsUsed() *uint64 {
	if n.Fs == nil {
		return nil
	}
	return n.Fs.UsedBytes
}

func (n nodeStats) fsCapacity() *uint64 {
	if n.Fs == nil {
		return nil
	}
	return n.Fs.CapacityBytes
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
