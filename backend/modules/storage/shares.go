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

// A volume that several workspaces may mount at once is shared with teams:
// its own, so that its members, not only its creator and admins, mount it,
// or another its sharer is in. Their members mount it, read-only if so
// shared; it stays its team's, which is charged for it.

type SharePath struct {
	VolumePath
	TeamID uuid.UUID `path:"team_id"`
}

type ShareIn struct {
	Access string `json:"access" enum:"ro,rw" doc:"ro: mounted read-only only."`
}

// MayMount checks that actor may have a workspace of a team mount a volume:
// one of the team that they may change, or one shared with the team, of
// which they make things.
func (v *Volumes) MayMount(ctx context.Context, tx *db.Tx, actor *authz.Principal, id string, teamID uuid.UUID) error {
	volume, err := store.New(tx).GetVolume(ctx, id)
	if db.IsNotFound(err) {
		return apierr.NotFound("not_found", "volume %s not found", id)
	}
	if err != nil {
		return err
	}
	if volume.TeamID == teamID {
		_, err := v.Get(ctx, tx, actor, id, true)
		return err
	}
	shared, err := store.New(tx).SharedWith(ctx, store.SharedWithParams{TeamID: teamID, Ids: []string{id}})
	if err != nil {
		return err
	}
	if len(shared) == 0 {
		return apierr.NotFound("not_found", "volume %s not found", id)
	}
	return team.MayCreate(ctx, tx, actor, teamID, Manage)
}

// share shares a volume actor may change with a team, or changes how. One
// shared read-only from then on is mounted read-only by the team's
// workspaces that mount it.
func (v *Volumes) share(ctx context.Context, tx *db.Tx, actor *authz.Principal, volume store.Volume, with uuid.UUID, access string) error {
	if !volume.Shared {
		return apierr.New(http.StatusUnprocessableEntity, "volume_not_shareable",
			"only a volume of a class several workspaces may mount at once is shared")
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
	if err := v.d.Audit.Record(ctx, tx, actor, "volume.share", volume.ID,
		audit.Detail{"name": volume.Name, "team": with.String(), "access": access}); err != nil {
		return err
	}
	if access == "ro" && with != volume.TeamID {
		return v.unmountFrom(ctx, tx, volume, with, true)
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
	if err := v.d.Audit.Record(ctx, tx, actor, "volume.unshare", volume.ID,
		audit.Detail{"name": volume.Name, "team": with.String()}); err != nil {
		return err
	}
	if with == volume.TeamID {
		return nil
	}
	return v.unmountFrom(ctx, tx, volume, with, false)
}

// unmountFrom takes a volume away from the workspaces of a team it is no
// longer shared with, or has them mount it read-only; they converge to it,
// which the event has their module see to.
func (v *Volumes) unmountFrom(ctx context.Context, tx *db.Tx, volume store.Volume, from uuid.UUID, readOnly bool) error {
	changed, err := store.New(tx).UnmountFrom(ctx, store.UnmountFromParams{VolumeID: volume.ID, TeamID: from, ReadOnly: readOnly})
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

	share := op(http.MethodPut, "/v1/volumes/{volume_id}/shares/{team_id}", "share_volume")
	share.Description = "Share a volume several workspaces may mount with its own team or another its sharer is in, read-only or read-write."
	api.Register(a, share, api.Authenticated,
		func(ctx context.Context, r *api.Request, in *struct {
			SharePath
			Body ShareIn
		},
		) (*api.Body[VolumeOut], error) {
			volume, err := v.Get(ctx, r.Tx, r.Actor, in.VolumeID, true)
			if err == nil {
				err = v.share(ctx, r.Tx, r.Actor, volume, in.TeamID, in.Body.Access)
			}
			return v.reply(ctx, r.Tx, volume, err)
		})

	unshare := op(http.MethodDelete, "/v1/volumes/{volume_id}/shares/{team_id}", "unshare_volume")
	unshare.Description = "Stop sharing a volume with a team; its workspaces that mount it no longer do."
	api.Register(a, unshare, api.Authenticated,
		func(ctx context.Context, r *api.Request, in *SharePath) (*struct{}, error) {
			volume, err := v.Get(ctx, r.Tx, r.Actor, in.VolumeID, true)
			if err != nil {
				return nil, err
			}
			return nil, v.unshare(ctx, r.Tx, r.Actor, volume, in.TeamID)
		})
}
