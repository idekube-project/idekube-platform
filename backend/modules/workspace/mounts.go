package workspace

import (
	"context"
	"slices"

	"github.com/idekube-project/idekube-platform/backend/core/audit"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	"github.com/idekube-project/idekube-platform/backend/modules/storage"
	"github.com/idekube-project/idekube-platform/backend/modules/workspace/store"
)

func mounter(w store.Workspace) storage.Mounter {
	return storage.Mounter{Workspace: w.ID, Team: w.TeamID, Worker: w.WorkerID}
}

// remount has a workspace mount exactly the volumes wanted, of which actor,
// unless the platform, may change those it did not mount yet. A running
// workspace restarts to mount them.
func (s *Workspaces) remount(ctx context.Context, tx *db.Tx, actor *authz.Principal, ws Workspace, want []storage.Mount) (Workspace, error) {
	w := &ws.Workspace
	current, err := storage.Mounts(ctx, tx, w.ID)
	if err != nil {
		return ws, err
	}
	for _, m := range want {
		known := slices.ContainsFunc(current, func(c storage.Mount) bool { return c.VolumeID == m.VolumeID })
		if actor != nil && !known {
			if _, err := s.volumes.Get(ctx, tx, actor, m.VolumeID, true); err != nil {
				return ws, err
			}
		}
	}
	mounted, unmounted, err := s.volumes.Remount(ctx, tx, mounter(*w), want)
	if err != nil || len(mounted)+len(unmounted) == 0 {
		return ws, err
	}
	if err := s.converge(ctx, tx, w); err != nil {
		return ws, err
	}
	for _, m := range mounted {
		detail := audit.Detail{"volume": m.VolumeID, "path": m.MountPath, "read_only": m.ReadOnly}
		if err := s.d.Audit.Record(ctx, tx, actor, "workspace.attach", w.ID, detail); err != nil {
			return ws, err
		}
	}
	for _, m := range unmounted {
		if err := s.d.Audit.Record(ctx, tx, actor, "workspace.detach", w.ID, audit.Detail{"volume": m.VolumeID}); err != nil {
			return ws, err
		}
	}
	return ws, nil
}

// markVolumesUsed records that the volumes of running workspaces are in use.
func (s *Workspaces) markVolumesUsed(ctx context.Context, _ *jobs.Job) error {
	return db.In(ctx, s.d.Pool, func(tx *db.Tx) error {
		running, err := store.New(tx).RunningWorkspaces(ctx)
		if err != nil {
			return err
		}
		return storage.MarkUsed(ctx, tx, running)
	})
}
