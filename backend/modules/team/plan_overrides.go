package team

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
	"github.com/idekube-project/idekube-platform/backend/core/events"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	"github.com/idekube-project/idekube-platform/backend/modules/team/store"
)

const planOverrideExpiredEvent = "team.plan_override_expired"

// PlanOverrideOut describes an active temporary plan override on a team.
type PlanOverrideOut struct {
	ID            uuid.UUID `json:"id"`
	PlanID        uuid.UUID `json:"plan_id"`
	PlanName      string    `json:"plan_name"`
	Note          string    `json:"note"`
	StartsAt      time.Time `json:"starts_at"`
	ExpiresAt     time.Time `json:"expires_at"`
	CreatedByName string    `json:"created_by_name"`
	CreatedAt     time.Time `json:"created_at"`
}

func planOverrideOut(row store.TeamPlanOverride, planName string) *PlanOverrideOut {
	if row.PlanID == nil {
		return nil
	}
	name := planName
	if name == "" {
		name = row.PlanName
	}
	return &PlanOverrideOut{
		ID:            row.ID,
		PlanID:        *row.PlanID,
		PlanName:      name,
		Note:          row.Note,
		StartsAt:      row.StartsAt,
		ExpiresAt:     row.ExpiresAt,
		CreatedByName: row.CreatedName,
		CreatedAt:     row.CreatedAt,
	}
}

// activePlanOverride returns the team's live temporary plan override at now,
// or nil when none is active.
func (t *Teams) activePlanOverride(ctx context.Context, q db.DBTX, teamID uuid.UUID) (*store.TeamPlanOverride, error) {
	row, err := store.New(q).ActivePlanOverride(ctx, store.ActivePlanOverrideParams{
		TeamID: teamID,
		At:     t.now().UTC(),
	})
	if db.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

// effectivePlanID returns the team's active temporary override plan ID if any,
// otherwise its permanent baseline plan_id (which may be nil for kind default).
func (t *Teams) effectivePlanID(ctx context.Context, q db.DBTX, team store.Team) (*uuid.UUID, *store.TeamPlanOverride, error) {
	ov, err := t.activePlanOverride(ctx, q, team.ID)
	if err != nil {
		return nil, nil, err
	}
	if ov != nil && ov.PlanID != nil {
		return ov.PlanID, ov, nil
	}
	return team.PlanID, nil, nil
}

// setPlanOverride replaces any active temporary plan override on team with a
// new one ending at expiresAt. Baseline teams.plan_id stays untouched.
// Locks the plan FOR SHARE so concurrent DeletePlan serializes cleanly.
// The caller holds the team's lock.
func (t *Teams) setPlanOverride(ctx context.Context, tx *db.Tx, actor *authz.Principal, team store.Team,
	planID uuid.UUID, note string, expiresAt time.Time, requestID *uuid.UUID,
) (store.TeamPlanOverride, error) {
	now := t.now().UTC()
	exp := expiresAt.UTC()
	if !exp.After(now) {
		return store.TeamPlanOverride{}, apierr.Invalid("expires_at: must be in the future")
	}
	q := store.New(tx)
	plan, err := q.LockPlanForShare(ctx, planID)
	if db.IsNotFound(err) {
		return store.TeamPlanOverride{}, apierr.NotFound("plan_not_found", "plan not found")
	}
	if err != nil {
		return store.TeamPlanOverride{}, err
	}
	var actorID *uuid.UUID
	actorName := "system"
	if actor != nil {
		actorID = &actor.ID
		actorName = actor.Username
	}
	if _, err := t.settleExpiredPlanOverrides(ctx, tx, team, now); err != nil {
		return store.TeamPlanOverride{}, err
	}
	if _, err := q.RevokeActivePlanOverride(ctx, store.RevokeActivePlanOverrideParams{
		TeamID:    team.ID,
		EndedBy:   actorID,
		EndedName: actorName,
		At:        now,
	}); err != nil {
		return store.TeamPlanOverride{}, err
	}
	return q.CreatePlanOverride(ctx, store.CreatePlanOverrideParams{
		TeamID:      team.ID,
		PlanID:      &plan.ID,
		PlanName:    plan.Name,
		Note:        note,
		StartsAt:    now,
		ExpiresAt:   exp,
		CreatedBy:   actorID,
		CreatedName: actorName,
		RequestID:   requestID,
	})
}

func (t *Teams) revokeActivePlanOverride(ctx context.Context, tx *db.Tx, actor *authz.Principal, teamID uuid.UUID) ([]store.TeamPlanOverride, error) {
	var actorID *uuid.UUID
	actorName := "system"
	if actor != nil {
		actorID = &actor.ID
		actorName = actor.Username
	}
	return store.New(tx).RevokeActivePlanOverride(ctx, store.RevokeActivePlanOverrideParams{
		TeamID:    teamID,
		EndedBy:   actorID,
		EndedName: actorName,
		At:        t.now().UTC(),
	})
}

func (t *Teams) planOverrideRoutes(a *api.API) {
	op := func(method, path, id string) api.Op { return api.Operation(method, path, id, "billing") }

	revokeOp := op(http.MethodDelete, "/v1/teams/{team_id}/plan-override", "revoke_team_plan_override")
	revokeOp.Description = "Revoke a team's active temporary plan override, immediately reverting to its baseline plan."
	api.Register(a, revokeOp, api.Require(BillingManage),
		func(ctx context.Context, r *api.Request, in *TeamPath) (*api.Body[TeamDetail], error) {
			team, err := t.Lock(ctx, r.Tx, in.TeamID)
			if err != nil {
				return nil, err
			}
			now := t.now().UTC()
			if _, err := t.settleExpiredPlanOverrides(ctx, r.Tx, team, now); err != nil {
				return nil, err
			}
			revoked, err := t.revokeActivePlanOverride(ctx, r.Tx, r.Actor, team.ID)
			if err != nil {
				return nil, err
			}
			if len(revoked) == 0 {
				return nil, apierr.NotFound("not_found", "no active temporary plan for this team")
			}
			if err := t.d.Audit.Record(audit.WithTeam(ctx, team.ID), r.Tx, r.Actor, "team.plan_override_revoke", team.ID.String(), audit.Detail{
				"name":        team.Name,
				"plan_name":   revoked[0].PlanName,
				"override_id": revoked[0].ID.String(),
			}); err != nil {
				return nil, err
			}
			return t.detail(ctx, r.Tx, r.Actor, team)
		})
}

// ExpirePlanOverrides sweeps active temporary plan overrides whose expires_at
// has passed, marks them expired under each team's lock, and notifies team owners.
// Existing workspaces, volumes and owned teams remain untouched; future admissions
// check against the reverted baseline plan.
func (t *Teams) ExpirePlanOverrides(ctx context.Context, job *jobs.Job) error {
	now := t.now().UTC()
	after := uuid.Nil
	expired := 0
	for {
		ids, err := store.New(t.d.Pool).TeamsWithExpiredPlanOverrides(ctx, store.TeamsWithExpiredPlanOverridesParams{
			At: now, After: after, Lim: pageSize,
		})
		if err != nil {
			return err
		}
		if len(ids) == 0 {
			break
		}
		for _, teamID := range ids {
			n, err := t.expireTeamPlanOverrides(ctx, teamID, now)
			if err != nil {
				return err
			}
			expired += n
		}
		if job != nil {
			job.Result = map[string]int{"expired": expired}
		}
		if len(ids) < pageSize {
			break
		}
		after = ids[len(ids)-1]
	}
	if job != nil && job.Result == nil {
		job.Result = map[string]int{"expired": 0}
	}
	return nil
}

func (t *Teams) settleExpiredPlanOverrides(ctx context.Context, tx *db.Tx, team store.Team, now time.Time) (int, error) {
	rows, err := store.New(tx).ExpireDuePlanOverrides(ctx, store.ExpireDuePlanOverridesParams{
		At:     now,
		TeamID: team.ID,
	})
	if err != nil {
		return 0, err
	}
	for _, row := range rows {
		if t.d.Events != nil {
			if err := t.d.Events.Publish(ctx, tx, events.Event{
				ID:     planOverrideExpiredEvent + ":" + row.ID.String(),
				Type:   planOverrideExpiredEvent,
				Target: team.ID.String(),
				Detail: map[string]any{
					"name":        team.Name,
					"plan":        row.PlanName,
					"override_id": row.ID.String(),
				},
			}); err != nil {
				return 0, err
			}
		}
	}
	return len(rows), nil
}

func (t *Teams) expireTeamPlanOverrides(ctx context.Context, teamID uuid.UUID, now time.Time) (int, error) {
	count := 0
	err := db.In(ctx, t.d.Pool, func(tx *db.Tx) error {
		team, err := t.Lock(ctx, tx, teamID)
		if apierr.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		count, err = t.settleExpiredPlanOverrides(ctx, tx, team, now)
		return err
	})
	return count, err
}
