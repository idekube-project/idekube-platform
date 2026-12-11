package cluster

import (
	"testing"
	"time"

	"github.com/idekube-project/idekube-platform/backend/modules/cluster/store"
)

func TestDerivePhase(t *testing.T) {
	now := time.Now()
	cases := []struct {
		name  string
		c     store.ClusterCluster
		nodes []NodeOut
		want  Phase
	}{
		{
			name:  "deleting overrides nodes",
			c:     store.ClusterCluster{Desired: "stopped", DeletedAt: &now},
			nodes: []NodeOut{{Phase: "running"}},
			want:  PhaseDeleting,
		},
		{
			name:  "empty running cluster is degraded not running",
			c:     store.ClusterCluster{Desired: "running"},
			nodes: nil,
			want:  PhaseDegraded,
		},
		{
			name:  "empty stopped cluster is stopped",
			c:     store.ClusterCluster{Desired: "stopped"},
			nodes: nil,
			want:  PhaseStopped,
		},
		{
			name:  "partial stopped node while desired running is degraded",
			c:     store.ClusterCluster{Desired: "running"},
			nodes: []NodeOut{{Phase: "running"}, {Phase: "stopped"}},
			want:  PhaseDegraded,
		},
		{
			name:  "unreachable node while desired running is unreachable",
			c:     store.ClusterCluster{Desired: "running"},
			nodes: []NodeOut{{Phase: "running"}, {Phase: "unreachable"}},
			want:  PhaseUnreachable,
		},
		{
			name:  "failed node takes precedence",
			c:     store.ClusterCluster{Desired: "running"},
			nodes: []NodeOut{{Phase: "failed"}, {Phase: "stopped"}},
			want:  PhaseFailed,
		},
		{
			name:  "all running is running",
			c:     store.ClusterCluster{Desired: "running"},
			nodes: []NodeOut{{Phase: "running"}, {Phase: "running"}},
			want:  PhaseRunning,
		},
		{
			name:  "stopped unschedulable",
			c:     store.ClusterCluster{Desired: "stopped", StopReason: reasonUnschedulable},
			nodes: []NodeOut{{Phase: "stopped"}, {Phase: "stopped"}},
			want:  PhaseUnschedulable,
		},
	}
	for _, tc := range cases {
		if got := DerivePhase(tc.c, tc.nodes); got != tc.want {
			t.Errorf("%s: DerivePhase() = %q, want %q", tc.name, got, tc.want)
		}
	}
}
