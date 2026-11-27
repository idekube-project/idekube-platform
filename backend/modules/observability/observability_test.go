package observability

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"

	"github.com/idekube-project/idekube-platform/backend/modules/observability/store"
)

func metricMap(t *testing.T, reg *prometheus.Registry) map[string]float64 {
	t.Helper()
	families, err := reg.Gather()
	if err != nil {
		t.Fatalf("gather failed: %v", err)
	}
	out := map[string]float64{}
	for _, f := range families {
		for _, m := range f.GetMetric() {
			out[f.GetName()] = m.GetGauge().GetValue()
		}
	}
	return out
}

func findMetric(t *testing.T, families []*dto.MetricFamily, name string, labels map[string]string) (float64, bool) {
	t.Helper()
	for _, f := range families {
		if f.GetName() != name {
			continue
		}
		for _, m := range f.GetMetric() {
			if len(m.GetLabel()) != len(labels) {
				continue
			}
			matched := true
			for _, lp := range m.GetLabel() {
				if labels[lp.GetName()] != lp.GetValue() {
					matched = false
					break
				}
			}
			if matched {
				return m.GetGauge().GetValue(), true
			}
		}
	}
	return 0, false
}

func TestCollectorCachesAndCoalescesScrapes(t *testing.T) {
	var mu sync.Mutex
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	getNow := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		mu.Lock()
		now = now.Add(d)
		mu.Unlock()
	}

	gate := make(chan struct{})
	started := make(chan struct{}, 1)
	var calls atomic.Int32
	var cpuVal atomic.Int64
	cpuVal.Store(500)
	var fail atomic.Bool

	c := newCollector(func(context.Context) ([]store.FreshRow, error) {
		n := calls.Add(1)
		if n == 1 {
			started <- struct{}{}
			<-gate
		}
		if fail.Load() {
			return nil, errors.New("postgres down")
		}
		return []store.FreshRow{
			{Kind: "workspace", ID: "ws-1", Worker: "w1", Team: "t1", A: cpuVal.Load(), B: 256, C: 100, D: 200, E: 65, F: 4096},
			{Kind: "volume", ID: "vol-1", Worker: "w1", Team: "t1", A: 512, B: 1024},
			{Kind: "node", ID: "node-1", Worker: "w1", A: 1500, B: 4096, C: 4000, D: 8192, E: 20480, F: 102400, G: 2, H: 1, I: 65, J: 4096, K: 16384},
			{Kind: "node", ID: "node-cpu", Worker: "w1", A: 500, B: 1024, C: 2000, D: 4096},
		}, nil
	}, func() bool { return true })
	c.now = getNow

	reg := prometheus.NewRegistry()
	reg.MustRegister(c)

	const workers = 20
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			families, err := reg.Gather()
			if err != nil {
				t.Errorf("gather failed: %v", err)
				return
			}
			v, ok := findMetric(t, families, "idekube_workspace_cpu_cores", map[string]string{
				"worker": "w1", "workspace": "ws-1", "team": "t1",
			})
			if !ok || v != 0.5 {
				t.Errorf("expected workspace cpu 0.5, got %v (ok=%v)", v, ok)
			}
			v, ok = findMetric(t, families, "idekube_volume_used_bytes", map[string]string{
				"worker": "w1", "volume": "vol-1", "team": "t1",
			})
			if !ok || v != 512*(1<<20) {
				t.Errorf("expected volume used 512MiB, got %v (ok=%v)", v, ok)
			}
			v, ok = findMetric(t, families, "idekube_node_allocatable_cpu_cores", map[string]string{
				"worker": "w1", "node": "node-1",
			})
			if !ok || v != 4 {
				t.Errorf("expected node allocatable cpu 4, got %v (ok=%v)", v, ok)
			}
			v, ok = findMetric(t, families, "idekube_node_fs_used_bytes", map[string]string{
				"worker": "w1", "node": "node-1",
			})
			if !ok || v != 20480*(1<<20) {
				t.Errorf("expected node fs used 20480MiB, got %v (ok=%v)", v, ok)
			}
			v, ok = findMetric(t, families, "idekube_node_gpu_busy_percent", map[string]string{
				"worker": "w1", "node": "node-1",
			})
			if !ok || v != 65 {
				t.Errorf("expected node gpu busy 65, got %v (ok=%v)", v, ok)
			}
			if _, ok := findMetric(t, families, "idekube_node_gpu_busy_percent", map[string]string{
				"worker": "w1", "node": "node-cpu",
			}); ok {
				t.Errorf("expected no GPU metric for CPU-only node")
			}
			v, ok = findMetric(t, families, "idekube_workspace_gpu_busy_percent", map[string]string{
				"worker": "w1", "workspace": "ws-1", "team": "t1",
			})
			if !ok || v != 65 {
				t.Errorf("expected workspace gpu busy 65, got %v (ok=%v)", v, ok)
			}
		})
	}
	<-started
	close(gate)
	wg.Wait()

	if got := calls.Load(); got != 1 {
		t.Fatalf("expected 1 Fresh DB query across %d concurrent scrapes, got %d", workers, got)
	}

	// Within 15s TTL: cached, no new DB query.
	cpuVal.Store(1000)
	advance(14 * time.Second)
	gotMetrics := metricMap(t, reg)
	if got := calls.Load(); got != 1 {
		t.Fatalf("expected cached collector hit within 15s, got %d calls", got)
	}
	if gotMetrics["idekube_workspace_cpu_cores"] != 0.5 {
		t.Fatalf("expected cached value 0.5, got %v", gotMetrics["idekube_workspace_cpu_cores"])
	}

	// After 15s TTL: refreshes from DB.
	advance(time.Second)
	gotMetrics = metricMap(t, reg)
	if got := calls.Load(); got != 2 {
		t.Fatalf("expected refresh after 15s TTL, got %d calls", got)
	}
	if gotMetrics["idekube_workspace_cpu_cores"] != 1.0 {
		t.Fatalf("expected refreshed value 1.0, got %v", gotMetrics["idekube_workspace_cpu_cores"])
	}

	// On DB error within stale window (2m), serves stale snapshot.
	fail.Store(true)
	advance(30 * time.Second)
	gotMetrics = metricMap(t, reg)
	if gotMetrics["idekube_workspace_cpu_cores"] != 1.0 {
		t.Fatalf("expected stale value 1.0 on DB error, got %v", gotMetrics["idekube_workspace_cpu_cores"])
	}

	// Past stale window (>2m), emits nothing on error.
	advance(2 * time.Minute)
	gotMetrics = metricMap(t, reg)
	if _, ok := gotMetrics["idekube_workspace_cpu_cores"]; ok {
		t.Fatalf("expected no metrics after stale TTL expiry on DB error")
	}
}

func TestCollectorDefaultAggregatesWithoutPerUUIDSeries(t *testing.T) {
	c := newCollector(func(context.Context) ([]store.FreshRow, error) {
		return []store.FreshRow{
			{Kind: "workspace", ID: "ws-1", Worker: "w1", Team: "t1", A: 500, B: 256, C: 100, D: 200, E: 65, F: 1024},
			{Kind: "workspace", ID: "ws-2", Worker: "w1", Team: "t1", A: 1500, B: 512, C: 300, D: 400, E: 0, F: 2048},
			{Kind: "volume", ID: "vol-1", Worker: "w1", Team: "t1", A: 512, B: 1024},
			{Kind: "volume", ID: "vol-2", Worker: "w1", Team: "t1", A: 256, B: 2048},
			{Kind: "node", ID: "node-1", Worker: "w1", A: 2000, B: 4096, C: 4000, D: 8192},
		}, nil
	}, nil)
	reg := prometheus.NewRegistry()
	reg.MustRegister(c)
	families, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := findMetric(t, families, "idekube_workspace_cpu_cores", map[string]string{"worker": "w1", "workspace": "ws-1", "team": "t1"}); ok {
		t.Fatal("default collector must not emit per-workspace UUID series")
	}
	if _, ok := findMetric(t, families, "idekube_volume_used_bytes", map[string]string{"worker": "w1", "volume": "vol-1", "team": "t1"}); ok {
		t.Fatal("default collector must not emit per-volume UUID series")
	}
	if v, ok := findMetric(t, families, "idekube_team_workspaces", map[string]string{"worker": "w1", "team": "t1"}); !ok || v != 2 {
		t.Fatalf("idekube_team_workspaces = (%v, %v), want (2, true)", v, ok)
	}
	if v, ok := findMetric(t, families, "idekube_team_cpu_cores", map[string]string{"worker": "w1", "team": "t1"}); !ok || v != 2.0 {
		t.Fatalf("idekube_team_cpu_cores = (%v, %v), want (2, true)", v, ok)
	}
	if v, ok := findMetric(t, families, "idekube_team_volume_used_bytes", map[string]string{"worker": "w1", "team": "t1"}); !ok || v != 768*(1<<20) {
		t.Fatalf("idekube_team_volume_used_bytes = (%v, %v), want (768MiB, true)", v, ok)
	}
	if v, ok := findMetric(t, families, "idekube_node_cpu_cores", map[string]string{"worker": "w1", "node": "node-1"}); !ok || v != 2.0 {
		t.Fatalf("idekube_node_cpu_cores = (%v, %v), want (2, true)", v, ok)
	}
}
