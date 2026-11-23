package agent

import (
	"testing"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
)

func TestASampleIsToldInPagesTheLastSayingSo(t *testing.T) {
	u := &workerv1.Usage{At: 7, WindowS: 60, Nodes: []*workerv1.NodeUsage{{Name: "n"}}}
	for range 5 {
		u.Workspaces = append(u.Workspaces, &workerv1.WorkspaceUsage{})
	}
	for range 3 {
		u.Volumes = append(u.Volumes, &workerv1.VolumeUsage{})
	}
	pages := usagePages(u, 2)
	if len(pages) != 3 {
		t.Fatalf("%d pages", len(pages))
	}
	workspaces, volumes, nodes := 0, 0, 0
	for i, p := range pages {
		workspaces, volumes, nodes = workspaces+len(p.Workspaces), volumes+len(p.Volumes), nodes+len(p.Nodes)
		if p.At != 7 || p.Last != (i == len(pages)-1) {
			t.Errorf("page %d: %v", i, p)
		}
	}
	if workspaces != 5 || volumes != 3 || nodes != 1 {
		t.Errorf("%d %d %d", workspaces, volumes, nodes)
	}
	if empty := usagePages(&workerv1.Usage{}, 2); len(empty) != 1 || !empty[0].Last {
		t.Errorf("an empty sample is one last page: %v", empty)
	}
}
