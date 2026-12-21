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
	IdleTimeoutS       *int32 `json:"idle_timeout_s" required:"false" nullable:"true" minimum:"0" doc:"Idle timeout of the team's new workspaces; null takes the platform's, 0 never stops them."`
	IdleTimeoutMaxS    *int32 `json:"idle_timeout_max_s" required:"false" nullable:"true" minimum:"0" doc:"The longest the team's workspaces may stay idle; null takes the platform's, 0 is no limit."`
	StrictIdle         bool   `json:"strict_idle" required:"false" doc:"Ignore sidecar traffic and track active user connections through the gateway."`
	DisconnectTimeoutS int32  `json:"disconnect_timeout_s" required:"false" minimum:"0" doc:"Seconds after all active user connections close before a workspace is stopped when strict_idle is on; 0 disables disconnect reclamation."`
	MaxRuntimeS        int32  `json:"max_runtime_s" required:"false" minimum:"0" doc:"Maximum continuous runtime in seconds from when a workspace starts; 0 is no limit."`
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
	PlatformDefaultS   int32 `json:"platform_default_s"`
	PlatformMaxS       int32 `json:"platform_max_s"`
	StrictIdle         bool  `json:"strict_idle" doc:"Whether sidecar traffic is ignored and active gateway connections are tracked."`
	DisconnectTimeoutS int32 `json:"disconnect_timeout_s" doc:"Seconds after all active user connections close before a workspace is stopped; 0 disables it."`
	MaxRuntimeS        int32 `json:"max_runtime_s" doc:"Maximum continuous runtime in seconds; 0 is no limit."`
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

func idleFromRow(cfg Settings, row *store.WorkspaceIdleLimit) IdleOut {
	out := IdleOut{
		DefaultS: cfg.IdleTimeoutS, MaxS: cfg.IdleTimeoutMaxS, CeilingS: cfg.TeamIdleTimeoutMaxS,
		PlatformDefaultS: cfg.IdleTimeoutS, PlatformMaxS: cfg.IdleTimeoutMaxS,
	}
	if row != nil {
		out.Team = IdleLimits{
			IdleTimeoutS:       row.IdleTimeoutS,
			IdleTimeoutMaxS:    row.IdleTimeoutMaxS,
			StrictIdle:         row.StrictIdle,
			DisconnectTimeoutS: row.DisconnectTimeoutS,
			MaxRuntimeS:        row.MaxRuntimeS,
		}
		if most := row.IdleTimeoutMaxS; most != nil {
			// The ceiling lowered since holds all the same.
			out.MaxS = shorter(*most, out.CeilingS)
		}
		if row.IdleTimeoutS != nil {
			out.DefaultS = *row.IdleTimeoutS
		}
		out.StrictIdle = row.StrictIdle
		if row.StrictIdle {
			out.DisconnectTimeoutS = row.DisconnectTimeoutS
		}
		out.MaxRuntimeS = row.MaxRuntimeS
	}
	if !within(out.DefaultS, out.MaxS) {
		out.DefaultS = out.MaxS
	}
	return out
}

func (s *Workspaces) idle(ctx context.Context, q db.DBTX, teamID uuid.UUID) (IdleOut, error) {
	cfg := Section.Of(s.d.Settings)
	rows, err := store.New(q).IdleLimits(ctx, teamID)
	if err != nil {
		return idleFromRow(cfg, nil), err
	}
	if len(rows) > 0 {
		return idleFromRow(cfg, &rows[0]), nil
	}
	return idleFromRow(cfg, nil), nil
}

func (s *Workspaces) idleByTeams(ctx context.Context, q db.DBTX, teamIDs []uuid.UUID) (map[uuid.UUID]IdleOut, error) {
	cfg := Section.Of(s.d.Settings)
	out := make(map[uuid.UUID]IdleOut, len(teamIDs))
	if len(teamIDs) == 0 {
		return out, nil
	}
	rows, err := store.New(q).IdleLimitsByTeams(ctx, teamIDs)
	if err != nil {
		return nil, err
	}
	byTeam := make(map[uuid.UUID]store.WorkspaceIdleLimit, len(rows))
	for _, row := range rows {
		byTeam[row.TeamID] = row
	}
	for _, id := range teamIDs {
		if row, ok := byTeam[id]; ok {
			out[id] = idleFromRow(cfg, &row)
		} else {
			out[id] = idleFromRow(cfg, nil)
		}
	}
	return out, nil
}

type lifecycleOut struct {
	EffectiveIdleTimeoutS int64
	IdleStopAt            *time.Time
	IdleStopReason        string
	StrictIdle            bool
	DisconnectTimeoutS    int64
	DisconnectedAt        *time.Time
	EffectiveMaxRuntimeS  int64
	MaxRuntimeStopAt      *time.Time
}

func computeLifecycle(w store.Workspace, hasDomain bool, limits IdleOut) lifecycleOut {
	out := lifecycleOut{
		StrictIdle:           limits.StrictIdle,
		EffectiveMaxRuntimeS: int64(limits.MaxRuntimeS),
	}
	if hasDomain {
		out.EffectiveIdleTimeoutS = int64(shorter(w.IdleTimeoutS, limits.MaxS))
		if limits.StrictIdle {
			out.DisconnectTimeoutS = int64(limits.DisconnectTimeoutS)
		}
	}
	if w.Desired != "running" || w.DeletedAt != nil {
		return out
	}
	if hasDomain {
		if out.EffectiveIdleTimeoutS > 0 {
			t := w.LastActiveAt.Add(time.Duration(out.EffectiveIdleTimeoutS) * time.Second)
			out.IdleStopAt = &t
			out.IdleStopReason = ReasonIdle
		}
		if limits.StrictIdle && w.DisconnectedAt != nil {
			dt := *w.DisconnectedAt
			out.DisconnectedAt = &dt
			if out.DisconnectTimeoutS > 0 {
				stop := dt.Add(time.Duration(out.DisconnectTimeoutS) * time.Second)
				if out.IdleStopAt == nil || stop.Before(*out.IdleStopAt) {
					out.IdleStopAt = &stop
					out.IdleStopReason = ReasonDisconnected
				}
			}
		}
	}
	if out.EffectiveMaxRuntimeS > 0 && w.StartedAt != nil {
		t := w.StartedAt.Add(time.Duration(out.EffectiveMaxRuntimeS) * time.Second)
		out.MaxRuntimeStopAt = &t
	}
	return out
}

// IdleTimeout is the idle timeout a workspace of a team is to have: the one
// asked for, which must keep to the team's most, or else the team's default.
func (s *Workspaces) IdleTimeout(ctx context.Context, q db.DBTX, teamID uuid.UUID, asked *int64) (int32, error) {
	_, timeout, err := s.idleChecked(ctx, q, teamID, asked)
	return timeout, err
}

func (s *Workspaces) idleChecked(ctx context.Context, q db.DBTX, teamID uuid.UUID, asked *int64) (IdleOut, int32, error) {
	limits, err := s.idle(ctx, q, teamID)
	if err != nil || asked == nil {
		return limits, limits.DefaultS, err
	}
	if timeout := int32(*asked); !within(timeout, limits.MaxS) {
		return limits, 0, apierr.New(http.StatusUnprocessableEntity, "idle_timeout_too_long",
			"the team's workspaces may stay idle for %s at most", time.Duration(limits.MaxS)*time.Second)
	}
	return limits, int32(*asked), nil
}

// IdleAfter is how long a workspace of a team that asked for timeout stays
// idle before it is stopped: a team's most lowered since holds all the same.
func (s *Workspaces) IdleAfter(ctx context.Context, q db.DBTX, teamID uuid.UUID, timeout int32) (time.Duration, error) {
	limits, err := s.idle(ctx, q, teamID)
	return time.Duration(shorter(timeout, limits.MaxS)) * time.Second, err
}

func (s *Workspaces) setIdle(ctx context.Context, tx *db.Tx, actor *authz.Principal, teamID uuid.UUID, in IdleLimits) (IdleOut, error) {
	checkAdmin := func() error {
		level, err := team.LevelOf(ctx, tx, actor, teamID)
		switch {
		case err != nil:
			return err
		case level == team.None:
			return apierr.NotFound("not_found", "team not found")
		case level < team.Admin:
			return apierr.Forbidden("forbidden", "only the team's admins set how long its workspaces may stay idle")
		}
		return nil
	}
	if err := checkAdmin(); err != nil {
		return IdleOut{}, err
	}
	locked, err := s.teams.Lock(ctx, tx, teamID)
	if err != nil {
		return IdleOut{}, err
	}
	if err := checkAdmin(); err != nil {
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
		TeamID:             teamID,
		IdleTimeoutS:       in.IdleTimeoutS,
		IdleTimeoutMaxS:    in.IdleTimeoutMaxS,
		StrictIdle:         in.StrictIdle,
		DisconnectTimeoutS: in.DisconnectTimeoutS,
		MaxRuntimeS:        in.MaxRuntimeS,
	}); err != nil {
		return IdleOut{}, err
	}
	if !in.StrictIdle {
		if err := store.New(tx).ClearTeamDisconnected(ctx, teamID); err != nil {
			return IdleOut{}, err
		}
	}
	detail := audit.Detail{
		"idle_timeout_s":       in.IdleTimeoutS,
		"idle_timeout_max_s":   in.IdleTimeoutMaxS,
		"strict_idle":          in.StrictIdle,
		"disconnect_timeout_s": in.DisconnectTimeoutS,
		"max_runtime_s":        in.MaxRuntimeS,
	}
	if err := s.d.Audit.Record(audit.WithTeam(ctx, teamID), tx, actor, "workspace.set_idle_limits", teamID.String(), detail); err != nil {
		return IdleOut{}, err
	}
	return s.idle(ctx, tx, teamID)
}

func (s *Workspaces) idleRoutes(a *api.API) {
	op := func(method, id string) api.Op {
		return api.Operation(method, "/v1/teams/{team_id}/idle", id, "workspaces")
	}
	api.Register(a, op(http.MethodGet, "get_team_idle_limits"),
		api.Scoped("teams:read", "workspaces:read", team.Read, team.Manage, Read, Maintain, Manage),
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
	api.Register(a, op(http.MethodPut, "set_team_idle_limits"),
		api.Scoped("teams:write", "workspaces:write", team.Manage, Manage),
		func(ctx context.Context, r *api.Request, in *struct {
			team.TeamPath
			Body IdleLimits
		},
		) (*api.Body[IdleOut], error) {
			limits, err := s.setIdle(ctx, r.Tx, r.Actor, in.TeamID, in.Body)
			return api.Reply(limits), err
		})
}
