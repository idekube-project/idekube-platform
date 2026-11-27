package storage

import (
	"context"
	"net/http"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/audit"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/modules/storage/store"
	"github.com/idekube-project/idekube-platform/backend/modules/team"
)

// A clone is a new volume filled with a copy of another on the same worker:
// one of a team of the cloner's, or one shared with such a team. It belongs
// to the team the cloner chooses, which is charged for it, and is a volume
// like any other once filled.

// cloneOf is what a volume is filled from, until it was ready once.
func cloneOf(volume store.Volume) string {
	if volume.CloneOf == nil || volume.BoundAt != nil {
		return ""
	}
	return *volume.CloneOf
}

func (v *Volumes) clone(ctx context.Context, tx *db.Tx, actor *authz.Principal, id string, in VolumeClone) (store.Volume, error) {
	source, err := v.Get(ctx, tx, actor, id, false)
	if err != nil {
		return source, err
	}
	if err := team.Authorize(ctx, tx, actor, source.TeamID, source.CreatedBy, true, override); err != nil {
		shared, err := store.New(tx).SharedToMember(ctx, store.SharedToMemberParams{VolumeID: id, UserID: actor.ID})
		if err != nil {
			return source, err
		}
		if !shared {
			return source, apierr.Forbidden("forbidden", "you may not clone this volume")
		}
	}
	switch {
	case source.DeletedAt != nil:
		return source, apierr.NotFound("not_found", "volume %s not found", id)
	case source.Archive != nil:
		return source, apierr.Conflict("volume_archived", "cannot clone an archived volume; restore it first")
	case source.WorkerID == nil || source.BoundAt == nil:
		return source, apierr.Conflict("volume_empty", "the volume holds nothing yet to clone")
	}
	if !source.Shared {
		used, err := store.New(tx).InUse(ctx, source.ID)
		if err != nil {
			return source, err
		}
		if used {
			return source, apierr.Conflict("volume_clone_busy",
				"volume %s is in use by a running workspace and cannot be cloned while mounted; stop that workspace first", source.Name)
		}
	}
	teamID := in.TeamID.Value
	if !in.TeamID.Valid {
		if teamID, err = team.Personal(ctx, tx, actor.ID); err != nil {
			return source, err
		}
	}
	if err := team.MayCreate(ctx, tx, actor, teamID, Manage); err != nil {
		return source, err
	}
	size := source.SizeMB
	if in.SizeMB != nil {
		if *in.SizeMB < source.SizeMB {
			return source, apierr.New(http.StatusUnprocessableEntity, "volume_too_small",
				"a clone holds at least the %d MiB of the volume it is cloned from", source.SizeMB)
		}
		size = *in.SizeMB
	}
	locked, err := v.teams.Lock(ctx, tx, teamID)
	if err != nil {
		return source, err
	}
	if err := v.teams.Admit(ctx, tx, locked, &actor.ID, false, team.Delta{Dimension: "storage_mb", N: size}); err != nil {
		return source, err
	}
	made, err := v.Insert(ctx, tx, NewVolume{
		Team: teamID, Creator: &actor.ID, Name: in.Name, SizeMB: size, Class: source.Class,
		Worker: *source.WorkerID, CloneOf: source.ID,
	})
	if err != nil {
		return made, err
	}
	return made, v.d.Audit.Record(ctx, tx, actor, "volume.clone", made.ID,
		audit.Detail{"name": made.Name, "from": source.ID, "team": teamID.String()})
}

func (v *Volumes) cloneRoutes(a *api.API) {
	op := api.Created(api.Operation(http.MethodPost, "/v1/volumes/{volume_id}/clone", "clone_volume", "volumes"))
	op.Description = "A new volume on the same worker, filled with a copy of this one: pending while it is copied."
	api.Register(a, op, api.Scoped("volumes:write", Manage),
		func(ctx context.Context, r *api.Request, in *struct {
			VolumePath
			Body VolumeClone
		},
		) (*api.Body[VolumeOut], error) {
			made, err := v.clone(ctx, r.Tx, r.Actor, in.VolumeID, in.Body)
			return v.reply(ctx, r.Tx, made, err)
		})
}
