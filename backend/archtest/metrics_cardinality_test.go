package archtest

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus"
	"go.yaml.in/yaml/v3"

	"github.com/idekube-project/idekube-platform/backend/core/metrics"
	"github.com/idekube-project/idekube-platform/backend/modules/observability"
)

type metricsRegistryFile struct {
	Version int `yaml:"version"`
	Budget  struct {
		MaxActiveSeriesPerReplica int `yaml:"max_active_series_per_replica"`
		MaxTopTeamsPerWorker      int `yaml:"max_top_teams_per_worker"`
		MaxDetailedWorkspaces     int `yaml:"max_detailed_workspaces"`
		MaxDetailedVolumes        int `yaml:"max_detailed_volumes"`
		MaxNodesPerWorker         int `yaml:"max_nodes_per_worker"`
		ForbiddenPatterns         []struct {
			Name  string `yaml:"name"`
			Regex string `yaml:"regex"`
		} `yaml:"forbidden_label_value_patterns"`
	} `yaml:"budget"`
	Metrics []metricSpec `yaml:"metrics"`
}

type metricSpec struct {
	Name        string   `yaml:"name"`
	Type        string   `yaml:"type"`
	Pillar      string   `yaml:"pillar"`
	Scope       string   `yaml:"scope"`
	Cardinality string   `yaml:"cardinality"`
	Owner       string   `yaml:"owner"`
	Labels      []string `yaml:"labels"`
	Description string   `yaml:"description"`
}

func loadMetricsRegistry(t *testing.T) (metricsRegistryFile, map[string]metricSpec, map[string]*regexp.Regexp) {
	t.Helper()
	path := filepath.Join(root, "..", "observability", "registry.yaml")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var reg metricsRegistryFile
	if err := yaml.Unmarshal(raw, &reg); err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	if reg.Version != 1 {
		t.Fatalf("registry.yaml version = %d, want 1", reg.Version)
	}
	if reg.Budget.MaxActiveSeriesPerReplica <= 0 || reg.Budget.MaxActiveSeriesPerReplica > 10000 {
		t.Fatalf("max_active_series_per_replica = %d, must be in (0, 10000]", reg.Budget.MaxActiveSeriesPerReplica)
	}
	if len(reg.Metrics) == 0 {
		t.Fatal("registry.yaml declares no metrics")
	}

	validTypes := []string{"counter", "gauge", "histogram"}
	validPillars := []string{"metrics", "logs", "traces", "audit", "meters"}
	validScopes := []string{"instance", "cluster", "agent"}
	validCards := []string{"low", "medium", "opt_in_high"}

	byName := make(map[string]metricSpec, len(reg.Metrics))
	for _, m := range reg.Metrics {
		if !strings.HasPrefix(m.Name, "idekube_") {
			t.Errorf("metric %q must start with idekube_", m.Name)
		}
		if _, dup := byName[m.Name]; dup {
			t.Errorf("duplicate metric %q in registry.yaml", m.Name)
		}
		if !slices.Contains(validTypes, m.Type) {
			t.Errorf("metric %q has invalid type %q", m.Name, m.Type)
		}
		if !slices.Contains(validPillars, m.Pillar) {
			t.Errorf("metric %q has invalid pillar %q", m.Name, m.Pillar)
		}
		if !slices.Contains(validScopes, m.Scope) {
			t.Errorf("metric %q has invalid scope %q", m.Name, m.Scope)
		}
		if !slices.Contains(validCards, m.Cardinality) {
			t.Errorf("metric %q has invalid cardinality %q", m.Name, m.Cardinality)
		}
		if strings.TrimSpace(m.Description) == "" {
			t.Errorf("metric %q is missing description", m.Name)
		}
		byName[m.Name] = m
	}

	patterns := make(map[string]*regexp.Regexp, len(reg.Budget.ForbiddenPatterns))
	for _, p := range reg.Budget.ForbiddenPatterns {
		re, err := regexp.Compile(p.Regex)
		if err != nil {
			t.Fatalf("invalid forbidden pattern %q (%q): %v", p.Name, p.Regex, err)
		}
		patterns[p.Name] = re
	}
	if len(patterns) == 0 {
		t.Fatal("registry.yaml must define forbidden_label_value_patterns")
	}
	return reg, byName, patterns
}

// metricDeclRe finds Prometheus metric names declared in Go source code via
// Name: "idekube_..." or prometheus.NewDesc("idekube_...", ...).
var metricDeclRe = regexp.MustCompile(`(?:Name:\s*|NewDesc\(\s*)"(idekube_[a-z0-9_]+)"`)

// Every idekube_* metric declared in backend Go code must be registered in
// observability/registry.yaml.
func TestMetricsRegistryCoversCodebase(t *testing.T) {
	_, byName, _ := loadMetricsRegistry(t)
	var unregistered []string
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		if entry.IsDir() && (rel == "gen" || entry.Name() == "store") {
			return filepath.SkipDir
		}
		if entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, m := range metricDeclRe.FindAllStringSubmatch(string(raw), -1) {
			if _, ok := byName[m[1]]; !ok {
				unregistered = append(unregistered, fmt.Sprintf("%s (%s)", m[1], filepath.ToSlash(rel)))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(unregistered) > 0 {
		slices.Sort(unregistered)
		t.Fatalf("unregistered idekube_* metrics found (add them to observability/registry.yaml):\n%s", strings.Join(unregistered, "\n"))
	}
}

// Gathers Prometheus metrics under adversarial high-cardinality inputs (UUIDs,
// emails, IPv4/IPv6, colliding names, 600+ objects) and enforces registry
// compliance, label allowlists, forbidden value regexes, and the <=10k series cap.
func TestMetricsCardinalityGate(t *testing.T) {
	regFile, byName, forbidden := loadMetricsRegistry(t)
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

	for _, tc := range []struct {
		name     string
		detailed bool
	}{
		{name: "default_low_cardinality", detailed: false},
		{name: "opt_in_capped_detailed", detailed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			coreM := metrics.New()
			coreM.Observe("GET", "/v1/workspaces/{workspace_id}", 200, 15*time.Millisecond)
			coreM.Observe("POST", "/v1/workspaces", 201, 45*time.Millisecond)
			coreM.Observe("GET", "__unmatched__", 404, 2*time.Millisecond)

			dropped := prometheus.NewCounterVec(prometheus.CounterOpts{
				Name: "idekube_observability_cardinality_dropped_total",
				Help: "Metric observations folded or dropped by runtime cardinality caps",
			}, []string{"metric", "reason"})
			if err := coreM.Registerer().Register(dropped); err != nil {
				if already, ok := errors.AsType[prometheus.AlreadyRegisteredError](err); ok {
					if existing, ok := already.ExistingCollector.(*prometheus.CounterVec); ok {
						dropped = existing
					} else {
						t.Fatalf("unexpected existing collector type for cardinality_dropped_total: %T", already.ExistingCollector)
					}
				} else {
					t.Fatalf("register cardinality_dropped_total: %v", err)
				}
			}

			col := observability.NewCollector("10.0.1.25", func() bool { return tc.detailed })
			coreM.Registerer().MustRegister(col)

			snap := observability.Snapshot{At: now}
			// 200 personal teams with UUID keys + emails -> collapse to __personal__.
			for i := range 200 {
				snap.Teams = append(snap.Teams, observability.TeamMetrics{
					Worker:     "worker-1",
					TeamKey:    uuid.NewString(),
					TeamName:   fmt.Sprintf("student%d@university.edu", i),
					Personal:   true,
					Workspaces: 1,
					CPUm:       100,
					MemoryMB:   256,
					HasVolume:  true,
					VolUsedMB:  50,
					VolCapMB:   500,
				})
			}
			// 120 shared teams with adversarial names (UUIDs, IPs, emails, duplicates) -> Top-50 + __other__.
			for i := range 120 {
				name := fmt.Sprintf("course-%03d", i)
				switch i % 5 {
				case 0:
					name = uuid.NewString()
				case 1:
					name = fmt.Sprintf("teacher%d@dept.edu", i)
				case 2:
					name = fmt.Sprintf("192.168.1.%d", (i%250)+1)
				case 3:
					name = "2001:db8::1"
				case 4:
					name = "duplicate-course"
				}
				snap.Teams = append(snap.Teams, observability.TeamMetrics{
					Worker:     "worker-1",
					TeamKey:    uuid.NewString(),
					TeamName:   name,
					Personal:   false,
					Workspaces: int64(i + 1),
					CPUm:       int64((i + 1) * 200),
					MemoryMB:   int64((i + 1) * 512),
					HasVolume:  true,
					VolUsedMB:  int64((i + 1) * 10),
					VolCapMB:   int64((i + 1) * 100),
				})
			}
			for i := range 50 {
				snap.Nodes = append(snap.Nodes, observability.NodeMetrics{
					Worker: "worker-1", Node: fmt.Sprintf("node-%02d", i),
					CPUm: 2000, MemoryMB: 8192, AllocatableCPUm: 8000, AllocatableMemoryMB: 32768,
					FsUsedMB: 10240, FsCapacityMB: 102400,
				})
			}
			snap.Storage = []observability.StorageClassMetrics{
				{Worker: "worker-1", StorageClass: "sfs-turbo", Shared: true, NominalMB: 100000, MountedMB: 20000, UnmountedMB: 80000, PhysicalUsedMB: 4000, PhysicalCapacityMB: 200000, HasPhysical: true},
				{Worker: "worker-1", StorageClass: "ebs-ssd", Shared: false, NominalMB: 50000, MountedMB: 40000, UnmountedMB: 10000, PhysicalUsedMB: 15000, PhysicalCapacityMB: 50000, HasPhysical: true},
			}
			snap.ActivityTiers = []observability.ActivityTierMetrics{
				{Worker: "worker-1", Tier: observability.TierInteractiveActive, Workspaces: 100, MemoryMB: 102400},
				{Worker: "worker-1", Tier: observability.TierAgentOutboundActive, Workspaces: 300, MemoryMB: 307200},
				{Worker: "worker-1", Tier: observability.TierComputeActive, Workspaces: 50, MemoryMB: 51200},
				{Worker: "worker-1", Tier: observability.TierIdleConnected, Workspaces: 40, MemoryMB: 40960},
				{Worker: "worker-1", Tier: observability.TierIdleZombie, Workspaces: 60, MemoryMB: 61440},
			}
			snap.Drift = []observability.DriftMetric{
				{Worker: "worker-1", Kind: observability.DriftDBRunningK8sMissing, Count: 0},
				{Worker: "worker-1", Kind: observability.DriftK8sRunningDBMissing, Count: 0},
				{Worker: "worker-1", Kind: observability.DriftOrphanUnmountedPVC, Count: 12},
				{Worker: "worker-1", Kind: observability.DriftUsageOpenSessionOrphan, Count: 0},
				{Worker: "worker-1", Kind: observability.DriftSoftDeletedNonTerminal, Count: 0},
			}
			for i := range 600 {
				snap.Workspaces = append(snap.Workspaces, observability.DetailedWorkspaceMetrics{
					Worker: "worker-1", Workspace: fmt.Sprintf("ws%06d", i),
					TeamKey: uuid.NewString(), TeamName: uuid.NewString(),
					CPUm: int64(i + 1), MemoryMB: 512,
				})
				snap.Volumes = append(snap.Volumes, observability.DetailedVolumeMetrics{
					Worker: "worker-1", Volume: fmt.Sprintf("vol%05d", i),
					TeamKey: uuid.NewString(), TeamName: uuid.NewString(),
					UsedMB: int64(i + 1), CapacityMB: 1024,
				})
			}
			snap.TotalWorkspaces = 600
			snap.TotalVolumes = 600

			// Apply snapshot via SetLeaderSnapshot (which enforces all caps and sanitizes labels).
			col.SetLeaderSnapshot(snap)
			dropped.WithLabelValues("idekube_team_workspaces", "cap_exceeded").Add(70)

			gatherer, ok := coreM.Registerer().(prometheus.Gatherer)
			if !ok {
				t.Fatal("metrics.Registerer() does not implement prometheus.Gatherer")
			}
			families, err := gatherer.Gather()
			if err != nil {
				t.Fatalf("Gather failed: %v", err)
			}

			totalSeries := 0
			teamSeries := 0
			for _, f := range families {
				name := f.GetName()
				if !strings.HasPrefix(name, "idekube_") {
					continue
				}
				spec, declared := byName[name]
				if !declared {
					t.Errorf("emitted metric %q is not declared in observability/registry.yaml", name)
					continue
				}
				if name == "idekube_team_workspaces" {
					teamSeries = len(f.GetMetric())
				}
				for _, m := range f.GetMetric() {
					totalSeries++
					for _, lp := range m.GetLabel() {
						if !slices.Contains(spec.Labels, lp.GetName()) {
							t.Errorf("metric %q emitted undeclared label %q (allowed: %v)", name, lp.GetName(), spec.Labels)
						}
						val := lp.GetValue()
						for patName, re := range forbidden {
							if re.MatchString(val) {
								t.Errorf("metric %q label %s=%q matched forbidden pattern %q", name, lp.GetName(), val, patName)
							}
						}
					}
				}
			}

			if totalSeries > regFile.Budget.MaxActiveSeriesPerReplica {
				t.Errorf("active idekube_* series = %d exceeds budget %d", totalSeries, regFile.Budget.MaxActiveSeriesPerReplica)
			}
			maxTeamSeries := regFile.Budget.MaxTopTeamsPerWorker + 2 // __personal__ + __other__
			if teamSeries > maxTeamSeries {
				t.Errorf("idekube_team_workspaces series = %d exceeds Top-K cap %d", teamSeries, maxTeamSeries)
			}
		})
	}
}
