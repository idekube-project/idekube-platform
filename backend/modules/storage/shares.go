package storage

import (
	"context"
	"net/http"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/audit"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/events"
	"github.com/idekube-project/idekube-platform/backend/modules/storage/store"
	"github.com/idekube-project/idekube-platform/backend/modules/team"
)

// A volume created in a team is private to its creator (and team admins) by
// default. Its owner may share it with its own team or another team they belong
// to: read-only (ro) or read-write (rw) for volumes several workspaces may
// mount at once, or mount-by-clone (clone) for any volume, which creates a
// private copy for each workspace that mounts it.

const (
	accessOwner = "owner"
	accessRO    = "ro"
	accessRW    = "rw"
	accessClone = "clone"
)

type SharePath struct {
	VolumePath
	TeamID uuid.UUID `path:"team_id"`
}

type ShareIn struct {
	Access string `json:"access" enum:"ro,rw,clone" doc:"ro: mounted read-only; rw: mounted read-write; clone: each mount creates a private copy."`
}

// mountAccess determines how actor may mount volume onto a workspace of teamID:
// accessOwner (creator, team admin/owner, storage:manage, or legacy volume with
// no creator), or the share access ("ro", "rw", "clone") granted to teamID.
func (v *Volumes) mountAccess(ctx context.Context, tx *db.Tx, actor *authz.Principal, volume store.Volume, teamID uuid.UUID) (string, error) {
	if volume.DeletedAt != nil {
		return "", apierr.NotFound("not_found", "volume %s not found", volume.ID)
	}
	if volume.TeamID == teamID {
		if actor == nil {
			return accessOwner, nil
		}
		if err := team.Authorize(ctx, tx, actor, volume.TeamID, volume.CreatedBy, true, override); err == nil {
			return accessOwner, nil
		}
		if volume.CreatedBy == nil {
			if err := team.MayCreate(ctx, tx, actor, teamID, Manage); err != nil {
				return "", err
			}
			return accessOwner, nil
		}
	}
	shared, err := store.New(tx).SharedWith(ctx, store.SharedWithParams{TeamID: teamID, Ids: []string{volume.ID}})
	if err != nil {
		return "", err
	}
	if len(shared) == 0 {
		if volume.TeamID == teamID && actor != nil {
			// Check whether actor belongs to the team: viewers/non-members get
			// the standard team error, regular members get forbidden.
			if err := team.MayCreate(ctx, tx, actor, teamID, Manage); err != nil {
				return "", err
			}
			return "", apierr.Forbidden("forbidden", "only its creator or a team admin may mount this volume")
		}
		return "", apierr.NotFound("not_found", "volume %s not found", volume.ID)
	}
	if actor != nil {
		if err := team.MayCreate(ctx, tx, actor, teamID, Manage); err != nil {
			return "", err
		}
	}
	return shared[0].Access, nil
}

// CheckMount verifies that actor may have a workspace of teamID mount volume
// id, and returns the volume row.
func (v *Volumes) CheckMount(ctx context.Context, tx *db.Tx, actor *authz.Principal, id string, teamID uuid.UUID) (store.Volume, error) {
	volume, err := store.New(tx).GetVolume(ctx, id)
	if db.IsNotFound(err) {
		return volume, apierr.NotFound("not_found", "volume %s not found", id)
	}
	if err != nil {
		return volume, err
	}
	if _, err := v.mountAccess(ctx, tx, actor, volume, teamID); err != nil {
		return volume, err
	}
	return volume, nil
}

// MayMount checks that actor may have a workspace of a team mount a volume:
// one of the team that they may change, or one shared with the team, of
// which they make things.
func (v *Volumes) MayMount(ctx context.Context, tx *db.Tx, actor *authz.Principal, id string, teamID uuid.UUID) error {
	_, err := v.CheckMount(ctx, tx, actor, id, teamID)
	return err
}

// share shares a volume actor may change with a team, or changes how. Read-only
// and read-write require a shared (RWX) volume; clone works for any volume.
// Downgrading to ro forces read-only on existing non-owner mounts; changing to
// clone revokes direct non-owner mounts.
func (v *Volumes) share(ctx context.Context, tx *db.Tx, actor *authz.Principal, volume store.Volume, with uuid.UUID, access string) error {
	if access != accessClone && !volume.Shared {
		return apierr.New(http.StatusUnprocessableEntity, "volume_not_shareable",
			"only a volume of a class several workspaces may mount at once is shared read-only or read-write; use clone for this volume")
	}
	if with != volume.TeamID && !actor.Can(Manage) {
		level, err := team.LevelIn(ctx, tx, with, actor.ID)
		if err != nil {
			return err
		}
		if level == team.None {
			return apierr.NotFound("not_found", "team not found")
		}
	}
	if err := store.New(tx).Share(ctx, store.ShareParams{VolumeID: volume.ID, TeamID: with, Access: access, SharedBy: &actor.ID}); err != nil {
		return err
	}
	if err := v.d.Audit.Record(audit.WithTeam(ctx, volume.TeamID), tx, actor, "volume.share", volume.ID,
		audit.Detail{"name": volume.Name, "team": with.String(), "access": access}); err != nil {
		return err
	}
	switch access {
	case accessRO:
		return v.unmountFrom(ctx, tx, volume, with, true)
	case accessClone:
		return v.unmountFrom(ctx, tx, volume, with, false)
	}
	return nil
}

func (v *Volumes) unshare(ctx context.Context, tx *db.Tx, actor *authz.Principal, volume store.Volume, with uuid.UUID) error {
	n, err := store.New(tx).Unshare(ctx, store.UnshareParams{VolumeID: volume.ID, TeamID: with})
	if err == nil && n == 0 {
		err = apierr.NotFound("not_found", "the volume is not shared with that team")
	}
	if err != nil {
		return err
	}
	if err := v.d.Audit.Record(audit.WithTeam(ctx, volume.TeamID), tx, actor, "volume.unshare", volume.ID,
		audit.Detail{"name": volume.Name, "team": with.String()}); err != nil {
		return err
	}
	return v.unmountFrom(ctx, tx, volume, with, false)
}

// unmountFrom takes a volume away from the workspaces of a team it is no
// longer shared with, or has them mount it read-only; for same-team shares,
// workspaces of the volume's creator and team admins are spared. Affected
// workspaces converge via the volume.unshared event.
func (v *Volumes) unmountFrom(ctx context.Context, tx *db.Tx, volume store.Volume, from uuid.UUID, readOnly bool) error {
	changed, err := store.New(tx).UnmountFrom(ctx, store.UnmountFromParams{
		VolumeID: volume.ID, TeamID: from, ExemptOwner: from == volume.TeamID, Creator: volume.CreatedBy, ReadOnly: readOnly,
	})
	if err != nil || len(changed) == 0 {
		return err
	}
	return v.d.Events.Publish(ctx, tx, events.Event{
		ID: "volume.unshared:" + volume.ID + ":" + uuid.NewString(), Type: "volume.unshared", Target: volume.ID,
		Detail: map[string]any{"team": from.String(), "workspaces": changed},
	})
}

func (v *Volumes) shareRoutes(a *api.API) {
	op := func(method, path, id string) api.Op { return api.Operation(method, path, id, "volumes") }
	writeScope := api.Scoped("volumes:write", Manage)

	share := op(http.MethodPut, "/v1/volumes/{volume_id}/shares/{team_id}", "share_volume")
	share.Description = "Share a volume with its own team or another its sharer is in: read-only, read-write (for shared classes), or mount-by-clone."
	api.Register(a, share, writeScope,
		func(ctx context.Context, r *api.Request, in *struct {
			SharePath
			Body ShareIn
		},
		) (*api.Body[VolumeOut], error) {
			initial, err := v.Get(ctx, r.Tx, r.Actor, in.VolumeID, false)
			if err != nil {
				return nil, err
			}
			if initial.TeamID != in.TeamID && team.Authorize(ctx, r.Tx, r.Actor, initial.TeamID, initial.CreatedBy, true, override) == nil {
				// Lock source and target teams in ascending UUID order before v.Get locks volume.
				locked, lerr := team.LockAll(ctx, r.Tx, initial.TeamID, in.TeamID)
				if lerr != nil {
					return nil, lerr
				}
				if _, ok := locked[initial.TeamID]; !ok {
					return nil, apierr.NotFound("not_found", "volume not found")
				}
				if _, ok := locked[in.TeamID]; !ok {
					return nil, apierr.NotFound("not_found", "team not found")
				}
			}
			volume, err := v.Get(ctx, r.Tx, r.Actor, in.VolumeID, true)
			if err == nil {
				err = v.share(ctx, r.Tx, r.Actor, volume, in.TeamID, in.Body.Access)
			}
			return v.reply(ctx, r.Tx, r.Actor, volume, err)
		})

	unshare := op(http.MethodDelete, "/v1/volumes/{volume_id}/shares/{team_id}", "unshare_volume")
	unshare.Description = "Stop sharing a volume with a team; non-owner workspaces of that team that mount it directly no longer do."
	api.Register(a, unshare, writeScope,
		func(ctx context.Context, r *api.Request, in *SharePath) (*struct{}, error) {
			volume, err := v.Get(ctx, r.Tx, r.Actor, in.VolumeID, true)
			if err != nil {
				return nil, err
			}
			return nil, v.unshare(ctx, r.Tx, r.Actor, volume, in.TeamID)
		})
}
