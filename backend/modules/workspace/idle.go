package workspace

import (
	"context"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/audit"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/modules/team"
	"github.com/idekube-project/idekube-platform/backend/modules/workspace/store"
)

// Idle timeouts are in seconds, 0 being never.

// IdleLimits is how long the workspaces of a team may stay idle, as its
// admins set it; unset takes the platform's.
type IdleLimits struct {
	IdleTimeoutS    *int32 `json:"idle_timeout_s" required:"false" nullable:"true" minimum:"0" doc:"Idle timeout of the team's new workspaces; null takes the platform's, 0 never stops them."`
	IdleTimeoutMaxS *int32 `json:"idle_timeout_max_s" required:"false" nullable:"true" minimum:"0" doc:"The longest the team's workspaces may stay idle; null takes the platform's, 0 is no limit."`
}

// IdleOut is a team's idle limits and what holds for its workspaces.
type IdleOut struct {
	Team IdleLimits `json:"team"`
	// What holds: the team's where it set them, else the platform's.
	DefaultS int32 `json:"default_s" doc:"Idle timeout of new workspaces."`
	MaxS     int32 `json:"max_s" doc:"The longest a workspace may stay idle; 0 is no limit."`
	// The most the team's admins may allow.
	CeilingS int32 `json:"ceiling_s" doc:"The longest the team's admins may let its workspaces stay idle; 0 is no limit."`
	// The platform's, which the team's take the place of.
	PlatformDefaultS int32 `json:"platform_default_s"`
	PlatformMaxS     int32 `json:"platform_max_s"`
}

// shorter is the shorter of two idle timeouts.
func shorter(a, b int32) int32 {
	if a == 0 || b != 0 && b < a {
		return b
	}
	return a
}

// within tells whether an idle timeout keeps to a most.
func within(timeout, most int32) bool { return most == 0 || timeout != 0 && timeout <= most }

func (s *Workspaces) idle(ctx context.Context, q db.DBTX, teamID uuid.UUID) (IdleOut, error) {
	cfg := Section.Of(s.d.Settings)
	out := IdleOut{
		DefaultS: cfg.IdleTimeoutS, MaxS: cfg.IdleTimeoutMaxS, CeilingS: cfg.TeamIdleTimeoutMaxS,
		PlatformDefaultS: cfg.IdleTimeoutS, PlatformMaxS: cfg.IdleTimeoutMaxS,
	}
	rows, err := store.New(q).IdleLimits(ctx, teamID)
	if err != nil {
		return out, err
	}
	for _, row := range rows {
		out.Team = IdleLimits{IdleTimeoutS: row.IdleTimeoutS, IdleTimeoutMaxS: row.IdleTimeoutMaxS}
		if most := row.IdleTimeoutMaxS; most != nil {
			// The ceiling lowered since holds all the same.
			out.MaxS = shorter(*most, out.CeilingS)
		}
		if row.IdleTimeoutS != nil {
			out.DefaultS = *row.IdleTimeoutS
		}
	}
	if !within(out.DefaultS, out.MaxS) {
		out.DefaultS = out.MaxS
	}
	return out, nil
}

// IdleTimeout is the idle timeout a workspace of a team is to have: the one
// asked for, which must keep to the team's most, or else the team's default.
func (s *Workspaces) IdleTimeout(ctx context.Context, q db.DBTX, teamID uuid.UUID, asked *int64) (int32, error) {
	limits, err := s.idle(ctx, q, teamID)
	if err != nil || asked == nil {
		return limits.DefaultS, err
	}
	if timeout := int32(*asked); !within(timeout, limits.MaxS) {
		return 0, apierr.New(http.StatusUnprocessableEntity, "idle_timeout_too_long",
			"the team's workspaces may stay idle for %s at most", time.Duration(limits.MaxS)*time.Second)
	}
	return int32(*asked), nil
}

// IdleAfter is how long a workspace of a team that asked for timeout stays
// idle before it is stopped: a team's most lowered since holds all the same.
func (s *Workspaces) IdleAfter(ctx context.Context, q db.DBTX, teamID uuid.UUID, timeout int32) (time.Duration, error) {
	limits, err := s.idle(ctx, q, teamID)
	return time.Duration(shorter(timeout, limits.MaxS)) * time.Second, err
}

func (s *Workspaces) setIdle(ctx context.Context, tx *db.Tx, actor *authz.Principal, teamID uuid.UUID, in IdleLimits) (IdleOut, error) {
	level, err := team.LevelOf(ctx, tx, actor, teamID)
	switch {
	case err != nil:
		return IdleOut{}, err
	case level == team.None:
		return IdleOut{}, apierr.NotFound("not_found", "team not found")
	case level < team.Admin:
		return IdleOut{}, apierr.Forbidden("forbidden", "only the team's admins set how long its workspaces may stay idle")
	}
	locked, err := s.teams.Lock(ctx, tx, teamID)
	if err != nil {
		return IdleOut{}, err
	}
	// Its owner is whom the platform's most holds to.
	if locked.PersonalUserID != nil && !actor.Can(team.Manage) {
		return IdleOut{}, apierr.Forbidden("personal_team", "a personal team keeps the platform's idle limits")
	}
	cfg := Section.Of(s.d.Settings)
	most := cfg.IdleTimeoutMaxS
	if in.IdleTimeoutMaxS != nil {
		if !within(*in.IdleTimeoutMaxS, cfg.TeamIdleTimeoutMaxS) {
			return IdleOut{}, apierr.New(http.StatusUnprocessableEntity, "idle_limit_too_long",
				"a team's workspaces may stay idle for %s at most", time.Duration(cfg.TeamIdleTimeoutMaxS)*time.Second)
		}
		most = *in.IdleTimeoutMaxS
	}
	if in.IdleTimeoutS != nil && !within(*in.IdleTimeoutS, most) {
		return IdleOut{}, apierr.New(http.StatusUnprocessableEntity, "idle_timeout_too_long",
			"the default cannot be longer than the most, %s", time.Duration(most)*time.Second)
	}
	if err := store.New(tx).SetIdleLimits(ctx, store.SetIdleLimitsParams{
		TeamID: teamID, IdleTimeoutS: in.IdleTimeoutS, IdleTimeoutMaxS: in.IdleTimeoutMaxS,
	}); err != nil {
		return IdleOut{}, err
	}
	detail := audit.Detail{"idle_timeout_s": in.IdleTimeoutS, "idle_timeout_max_s": in.IdleTimeoutMaxS}
	if err := s.d.Audit.Record(ctx, tx, actor, "workspace.set_idle_limits", teamID.String(), detail); err != nil {
		return IdleOut{}, err
	}
	return s.idle(ctx, tx, teamID)
}

func (s *Workspaces) idleRoutes(a *api.API) {
	op := func(method, id string) api.Op {
		return api.Operation(method, "/v1/teams/{team_id}/idle", id, "workspaces")
	}
	api.Register(a, op(http.MethodGet, "get_team_idle_limits"), api.Authenticated,
		func(ctx context.Context, r *api.Request, in *team.TeamPath) (*api.Body[IdleOut], error) {
			level, err := team.LevelOf(ctx, r.Tx, r.Actor, in.TeamID)
			if err == nil && level == team.None {
				err = apierr.NotFound("not_found", "team not found")
			}
			if err != nil {
				return nil, err
			}
			limits, err := s.idle(ctx, r.Tx, in.TeamID)
			return api.Reply(limits), err
		})
	api.Register(a, op(http.MethodPut, "set_team_idle_limits"), api.Authenticated,
		func(ctx context.Context, r *api.Request, in *struct {
			team.TeamPath
			Body IdleLimits
		},
		) (*api.Body[IdleOut], error) {
			limits, err := s.setIdle(ctx, r.Tx, r.Actor, in.TeamID, in.Body)
			return api.Reply(limits), err
		})
}
