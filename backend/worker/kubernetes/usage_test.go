package kubernetes

import (
	"encoding/json"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/worker"
)

func TestBuildUsageCollectsStorageAndGPU(t *testing.T) {
	ctx := t.Context()
	client := fake.NewClientset()
	driver := WithClient(client, "workspaces", "http://agent:8081", Agent{})
	driver.Configure(worker.DefaultConfig())

	wsPod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name: "ws-w1-0", Namespace: "workspaces",
			Labels: map[string]string{WorkspaceLabel: "w1", "app.kubernetes.io/managed-by": "idekube"},
		},
		Spec: corev1.PodSpec{
			NodeName: "gpu-node-1",
			Containers: []corev1.Container{{
				Name: "workspace",
				Resources: corev1.ResourceRequirements{
					Limits: corev1.ResourceList{"nvidia.com/gpu": resource.MustParse("1")},
				},
			}},
		},
		Status: corev1.PodStatus{Phase: corev1.PodRunning, PodIP: "10.0.0.5"},
	}
	if _, err := client.CoreV1().Pods("workspaces").Create(ctx, wsPod, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	claim := &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{
			Name: "vol-v1", Namespace: "workspaces",
			Labels: map[string]string{VolumeLabel: "v1", "app.kubernetes.io/managed-by": "idekube"},
		},
	}
	if _, err := client.CoreV1().PersistentVolumeClaims("workspaces").Create(ctx, claim, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}

	go func() { _ = driver.Watch(ctx, func(...*workerv1.Object) {}) }()
	eventually(t, "informers synced for usage test", func() bool {
		return driver.Watched() && driver.pod("ws-w1-0") != nil && driver.claim("vol-v1") != nil
	})

	nodes := []corev1.Node{
		{
			ObjectMeta: metav1.ObjectMeta{Name: "gpu-node-1"},
			Status: corev1.NodeStatus{
				Allocatable: corev1.ResourceList{
					corev1.ResourceCPU:    resource.MustParse("8"),
					corev1.ResourceMemory: resource.MustParse("32Gi"),
					"nvidia.com/gpu":      resource.MustParse("2"),
				},
			},
		},
		{
			ObjectMeta: metav1.ObjectMeta{Name: "cpu-node-2"},
			Status: corev1.NodeStatus{
				Allocatable: corev1.ResourceList{
					corev1.ResourceCPU:    resource.MustParse("4"),
					corev1.ResourceMemory: resource.MustParse("16Gi"),
				},
			},
		},
	}

	var gpuSummary, cpuSummary summary
	if err := json.Unmarshal([]byte(`{
		"node": {
			"cpu": {"usageNanoCores": 2500000000},
			"memory": {"workingSetBytes": 8589934592},
			"fs": {"usedBytes": 53687091200, "capacityBytes": 107374182400}
		},
		"pods": [{
			"podRef": {"name": "ws-w1-0", "namespace": "workspaces", "uid": "uid-1"},
			"cpu": {"usageNanoCores": 1200000000},
			"memory": {"workingSetBytes": 2147483648},
			"network": {"rxBytes": 1000, "txBytes": 2000},
			"containers": [{
				"accelerators": [
					{"make": "nvidia", "model": "A100", "id": "gpu-0", "memoryTotal": 42949672960, "memoryUsed": 10737418240, "dutyCycle": 72}
				]
			}],
			"volume": [{
				"usedBytes": 1073741824, "capacityBytes": 10737418240,
				"pvcRef": {"name": "vol-v1", "namespace": "workspaces"}
			}]
		}]
	}`), &gpuSummary); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(`{
		"node": {
			"cpu": {"usageNanoCores": 500000000},
			"memory": {"workingSetBytes": 1073741824},
			"fs": {"usedBytes": 10737418240, "capacityBytes": 53687091200}
		},
		"pods": []
	}`), &cpuSummary); err != nil {
		t.Fatal(err)
	}

	got := driver.buildUsage(nodes, []*summary{&gpuSummary, &cpuSummary}, time.Unix(1700000000, 0))
	if len(got.Nodes) != 2 {
		t.Fatalf("got %d nodes, want 2", len(got.Nodes))
	}
	gNode := got.Nodes[0]
	if gNode.FsUsedMb != 51200 || gNode.FsCapacityMb != 102400 {
		t.Fatalf("gpu node fs: got %d/%d, want 51200/102400", gNode.FsUsedMb, gNode.FsCapacityMb)
	}
	if gNode.GpuCount != 2 || gNode.GpuUsed != 1 || gNode.GpuBusyPercent != 72 || gNode.GpuMemoryUsedMb != 10240 || gNode.GpuMemoryTotalMb != 40960 {
		t.Fatalf("gpu node gpu stats: %+v", gNode)
	}
	cNode := got.Nodes[1]
	if cNode.GpuCount != 0 || cNode.GpuUsed != 0 || cNode.GpuBusyPercent != 0 || cNode.FsUsedMb != 10240 || cNode.FsCapacityMb != 51200 {
		t.Fatalf("cpu node stats: %+v", cNode)
	}
	if len(got.Workspaces) != 1 || len(got.Workspaces[0].Accelerators) != 1 {
		t.Fatalf("workspace usage: %+v", got.Workspaces)
	}
	if got.Workspaces[0].Accelerators[0].BusyPercent != 72 || got.Workspaces[0].Accelerators[0].MemoryMb != 10240 {
		t.Fatalf("workspace gpu usage: %+v", got.Workspaces[0].Accelerators[0])
	}
	if len(got.Volumes) != 1 || got.Volumes[0].UsedMb != 1024 || got.Volumes[0].CapacityMb != 10240 {
		t.Fatalf("volume usage: %+v", got.Volumes)
	}
}
