package workspace

import (
	"context"
	"fmt"
	"slices"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/audit"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/events"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	"github.com/idekube-project/idekube-platform/backend/modules/storage"
	workers "github.com/idekube-project/idekube-platform/backend/modules/worker"
	"github.com/idekube-project/idekube-platform/backend/modules/workspace/store"
)

func mounter(w store.Workspace, actor *authz.Principal) storage.Mounter {
	return storage.Mounter{Workspace: w.ID, Team: w.TeamID, Worker: w.WorkerID, Actor: actor}
}

// applyMounts authorizes any mounts actor does not already hold on w and
// applies want through storage.Remount in the caller's transaction.
func (s *Workspaces) applyMounts(ctx context.Context, tx *db.Tx, actor *authz.Principal, w store.Workspace, want []storage.Mount) (mounted, unmounted []storage.Mount, err error) {
	current, err := storage.Mounts(ctx, tx, w.ID)
	if err != nil {
		return nil, nil, err
	}
	for _, m := range want {
		// What the workspace mounts already, as much as before, was allowed
		// to whoever mounted it; more, e.g. read-write what was read-only or
		// a different sub_path, is asked of the actor.
		known := slices.ContainsFunc(current, func(c storage.Mount) bool {
			return c.VolumeID == m.VolumeID && c.SubPath == m.SubPath && (m.ReadOnly || !c.ReadOnly)
		})
		if actor != nil && !known {
			if err := s.volumes.MayMount(ctx, tx, actor, m.VolumeID, w.TeamID); err != nil {
				return nil, nil, err
			}
		}
	}
	return s.volumes.Remount(ctx, tx, mounter(w, actor), want)
}

func (s *Workspaces) auditMounts(ctx context.Context, tx *db.Tx, actor *authz.Principal, teamID uuid.UUID, workspaceID string, mounted, unmounted []storage.Mount) error {
	ctx = audit.WithTeam(ctx, teamID)
	for _, m := range mounted {
		detail := audit.Detail{"volume": m.VolumeID, "path": m.MountPath, "read_only": m.ReadOnly}
		if m.SubPath != "" {
			detail["sub_path"] = m.SubPath
		}
		if err := s.d.Audit.Record(ctx, tx, actor, "workspace.attach", workspaceID, detail); err != nil {
			return err
		}
	}
	for _, m := range unmounted {
		detail := audit.Detail{"volume": m.VolumeID, "path": m.MountPath}
		if m.SubPath != "" {
			detail["sub_path"] = m.SubPath
		}
		if err := s.d.Audit.Record(ctx, tx, actor, "workspace.detach", workspaceID, detail); err != nil {
			return err
		}
	}
	return nil
}

// remount has a workspace mount exactly the volumes wanted, of which actor,
// unless the platform, may change those it did not mount yet. A running
// workspace restarts to mount them.
func (s *Workspaces) remount(ctx context.Context, tx *db.Tx, actor *authz.Principal, ws Workspace, want []storage.Mount) (Workspace, error) {
	w := &ws.Workspace
	mounted, unmounted, err := s.applyMounts(ctx, tx, actor, *w, want)
	if err != nil || len(mounted)+len(unmounted) == 0 {
		return ws, err
	}
	extraFeatures, err := s.mountFeatures(ctx, tx, w.ID)
	if err != nil {
		return ws, err
	}
	if len(extraFeatures) > 0 {
		if _, err := s.workers.Offers(ctx, tx, w.WorkerID, workers.Need{Volume: true, Features: extraFeatures}); err != nil {
			return ws, err
		}
	}
	if err := s.converge(ctx, tx, w); err != nil {
		return ws, err
	}
	return ws, s.auditMounts(ctx, tx, actor, w.TeamID, w.ID, mounted, unmounted)
}

const markVolumesChunk = 500

// markVolumesUsed records that the volumes of running workspaces are in use,
// chunked into bounded per-batch transactions so large fleets never lock
// thousands of volume rows in one transaction.
func (s *Workspaces) markVolumesUsed(ctx context.Context, _ *jobs.Job) error {
	running, err := store.New(s.d.Pool).RunningWorkspaces(ctx)
	if err != nil {
		return err
	}
	for chunk := range slices.Chunk(running, markVolumesChunk) {
		if err := db.In(ctx, s.d.Pool, func(tx *db.Tx) error {
			return storage.MarkUsed(ctx, tx, chunk)
		}); err != nil {
			return err
		}
	}
	s.recordGCSuccess("workspace.mark_volumes_used")
	return nil
}

// volumeUnshared has the workspaces of a team a volume is no longer shared
// with, or shared read-only with, converge to what they now mount: those
// that run restart.
func (s *Workspaces) volumeUnshared(ctx context.Context, e events.Event) error {
	teamID, err := uuid.Parse(fmt.Sprint(e.Detail["team"]))
	if err != nil {
		return err
	}
	ids, _ := e.Detail["workspaces"].([]any)
	return db.In(ctx, s.d.Pool, func(tx *db.Tx) error {
		if _, err := s.teams.Lock(ctx, tx, teamID); err != nil {
			return err
		}
		for _, id := range ids {
			ws, err := read(ctx, tx, fmt.Sprint(id), true)
			if db.IsNotFound(err) {
				continue
			}
			if err != nil {
				return err
			}
			if err := storage.AcknowledgeUnshare(ctx, tx, e.Target, ws.Workspace.ID); err != nil {
				return err
			}
			if ws.Workspace.Phase == "stopped" {
				if err := s.volumes.Settled(ctx, tx, ws.Workspace.ID); err != nil {
					return err
				}
			}
			if ws.Workspace.Desired != "running" || ws.Workspace.DeletedAt != nil {
				continue
			}
			if err := s.converge(ctx, tx, &ws.Workspace); err != nil {
				return err
			}
		}
		return nil
	})
}
