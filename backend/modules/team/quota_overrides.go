package team

import (
	"context"
	"encoding/json"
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

const quotaOverrideExpiredEvent = "team.quota_override_expired"

// QuotaOverrideIn configures a temporary quota override for a team.
type QuotaOverrideIn struct {
	Quota         *Quota `json:"quota,omitempty" required:"false" doc:"Temporary resource quota replacing the team's baseline quota until expires_at; null leaves resource quota at baseline."`
	MaxOwnedTeams *int   `json:"max_owned_teams,omitempty" required:"false" nullable:"true" minimum:"0" doc:"Temporary shared-team ownership limit on a personal team until expires_at; null leaves it at baseline."`
	Note          string `json:"note" required:"false" maxLength:"512"`
	ExpirySpec
}

// QuotaOverrideOut describes an active temporary quota override on a team.
type QuotaOverrideOut struct {
	ID            uuid.UUID `json:"id"`
	Quota         *Quota    `json:"quota"`
	MaxOwnedTeams *int      `json:"max_owned_teams" nullable:"true"`
	Note          string    `json:"note"`
	StartsAt      time.Time `json:"starts_at"`
	ExpiresAt     time.Time `json:"expires_at"`
	CreatedByName string    `json:"created_by_name"`
	CreatedAt     time.Time `json:"created_at"`
}

func quotaOverrideOut(row store.TeamQuotaOverride) (*QuotaOverrideOut, error) {
	out := &QuotaOverrideOut{
		ID:            row.ID,
		MaxOwnedTeams: toIntPtr(row.MaxOwnedTeams),
		Note:          row.Note,
		StartsAt:      row.StartsAt,
		ExpiresAt:     row.ExpiresAt,
		CreatedByName: row.CreatedName,
		CreatedAt:     row.CreatedAt,
	}
	if set(row.Quota) {
		q := DefaultQuota()
		if err := json.Unmarshal(row.Quota, &q); err != nil {
			return nil, err
		}
		out.Quota = &q
	}
	return out, nil
}

// activeQuotaOverride returns the team's live temporary quota override at now,
// or nil when none is active.
func (t *Teams) activeQuotaOverride(ctx context.Context, q db.DBTX, teamID uuid.UUID) (*store.TeamQuotaOverride, error) {
	row, err := store.New(q).ActiveQuotaOverride(ctx, store.ActiveQuotaOverrideParams{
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

// setQuotaOverride replaces any active temporary override on team with a new
// one ending at expiresAt. The caller holds the team's lock.
func (t *Teams) setQuotaOverride(ctx context.Context, tx *db.Tx, actor *authz.Principal, team store.Team,
	rawQuota json.RawMessage, maxOwnedTeams *int32, note string, expiresAt time.Time, requestID *uuid.UUID,
) (store.TeamQuotaOverride, error) {
	if !set(rawQuota) && maxOwnedTeams == nil {
		return store.TeamQuotaOverride{}, apierr.Invalid("quota: specify quota or max_owned_teams for an override")
	}
	if maxOwnedTeams != nil {
		if team.PersonalUserID == nil {
			return store.TeamQuotaOverride{}, apierr.Invalid("max_owned_teams: only a personal team sets how many shared teams its owner may create")
		}
		if *maxOwnedTeams < 0 {
			return store.TeamQuotaOverride{}, apierr.Invalid("max_owned_teams: must be zero or more")
		}
	}
	now := t.now().UTC()
	exp := expiresAt.UTC()
	if !exp.After(now) {
		return store.TeamQuotaOverride{}, apierr.Invalid("expires_at: must be in the future")
	}
	var actorID *uuid.UUID
	actorName := "system"
	if actor != nil {
		actorID = &actor.ID
		actorName = actor.Username
	}
	if _, err := t.settleExpiredQuotaOverrides(ctx, tx, team, now); err != nil {
		return store.TeamQuotaOverride{}, err
	}
	q := store.New(tx)
	if _, err := q.RevokeActiveQuotaOverride(ctx, store.RevokeActiveQuotaOverrideParams{
		TeamID:    team.ID,
		EndedBy:   actorID,
		EndedName: actorName,
		At:        now,
	}); err != nil {
		return store.TeamQuotaOverride{}, err
	}
	return q.CreateQuotaOverride(ctx, store.CreateQuotaOverrideParams{
		TeamID:        team.ID,
		Quota:         rawQuota,
		MaxOwnedTeams: maxOwnedTeams,
		Note:          note,
		StartsAt:      now,
		ExpiresAt:     exp,
		CreatedBy:     actorID,
		CreatedName:   actorName,
		RequestID:     requestID,
	})
}

func (t *Teams) quotaOverrideRoutes(a *api.API) {
	op := func(method, path, id string) api.Op { return api.Operation(method, path, id, "billing") }

	setOp := op(http.MethodPut, "/v1/teams/{team_id}/quota-override", "set_team_quota_override")
	setOp.Description = "Set or replace a temporary quota override for a team; automatically reverts to baseline when it expires."
	api.Register(a, setOp, api.Require(BillingQuota),
		func(ctx context.Context, r *api.Request, in *struct {
			TeamPath
			Body QuotaOverrideIn
		},
		) (*api.Body[TeamDetail], error) {
			team, err := t.Lock(ctx, r.Tx, in.TeamID)
			if err != nil {
				return nil, err
			}
			expiresAt, err := in.Body.ResolveRequired(t.now())
			if err != nil {
				return nil, err
			}
			row, err := t.setQuotaOverride(ctx, r.Tx, r.Actor, team, jsonOrNull(in.Body.Quota),
				toInt32Ptr(in.Body.MaxOwnedTeams), in.Body.Note, expiresAt, nil)
			if err != nil {
				return nil, err
			}
			if err := t.d.Audit.Record(audit.WithTeam(ctx, team.ID), r.Tx, r.Actor, "team.quota_override_set", team.ID.String(), audit.Detail{
				"name":        team.Name,
				"override_id": row.ID.String(),
				"expires_at":  row.ExpiresAt.UTC().Format(time.RFC3339),
				"note":        row.Note,
			}); err != nil {
				return nil, err
			}
			return t.detail(ctx, r.Tx, r.Actor, team)
		})

	revokeOp := op(http.MethodDelete, "/v1/teams/{team_id}/quota-override", "revoke_team_quota_override")
	revokeOp.Description = "Revoke a team's active temporary quota override, immediately reverting to its baseline quota."
	api.Register(a, revokeOp, api.Require(BillingQuota),
		func(ctx context.Context, r *api.Request, in *TeamPath) (*api.Body[TeamDetail], error) {
			team, err := t.Lock(ctx, r.Tx, in.TeamID)
			if err != nil {
				return nil, err
			}
			now := t.now().UTC()
			if _, err := t.settleExpiredQuotaOverrides(ctx, r.Tx, team, now); err != nil {
				return nil, err
			}
			revoked, err := store.New(r.Tx).RevokeActiveQuotaOverride(ctx, store.RevokeActiveQuotaOverrideParams{
				TeamID:    team.ID,
				EndedBy:   &r.Actor.ID,
				EndedName: r.Actor.Username,
				At:        now,
			})
			if err != nil {
				return nil, err
			}
			if len(revoked) == 0 {
				return nil, apierr.NotFound("not_found", "no active quota override for this team")
			}
			if err := t.d.Audit.Record(audit.WithTeam(ctx, team.ID), r.Tx, r.Actor, "team.quota_override_revoke", team.ID.String(), audit.Detail{
				"name":        team.Name,
				"override_id": revoked[0].ID.String(),
			}); err != nil {
				return nil, err
			}
			return t.detail(ctx, r.Tx, r.Actor, team)
		})
}

// ExpireQuotaOverrides sweeps active temporary quota overrides whose expires_at
// has passed, marks them expired under each team's lock, and notifies team owners.
// Existing over-quota resources remain untouched; future growth is checked against baseline.
func (t *Teams) ExpireQuotaOverrides(ctx context.Context, job *jobs.Job) error {
	now := t.now().UTC()
	after := uuid.Nil
	expired := 0
	for {
		ids, err := store.New(t.d.Pool).TeamsWithExpiredQuotaOverrides(ctx, store.TeamsWithExpiredQuotaOverridesParams{
			At: now, After: after, Lim: pageSize,
		})
		if err != nil {
			return err
		}
		if len(ids) == 0 {
			break
		}
		for _, teamID := range ids {
			n, err := t.expireTeamQuotaOverrides(ctx, teamID, now)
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

func (t *Teams) settleExpiredQuotaOverrides(ctx context.Context, tx *db.Tx, team store.Team, now time.Time) (int, error) {
	rows, err := store.New(tx).ExpireDueQuotaOverrides(ctx, store.ExpireDueQuotaOverridesParams{
		At:     now,
		TeamID: team.ID,
	})
	if err != nil {
		return 0, err
	}
	for _, row := range rows {
		if t.d.Events != nil {
			if err := t.d.Events.Publish(ctx, tx, events.Event{
				ID:     quotaOverrideExpiredEvent + ":" + row.ID.String(),
				Type:   quotaOverrideExpiredEvent,
				Target: team.ID.String(),
				Detail: map[string]any{"name": team.Name, "override_id": row.ID.String()},
			}); err != nil {
				return 0, err
			}
		}
	}
	return len(rows), nil
}

func (t *Teams) expireTeamQuotaOverrides(ctx context.Context, teamID uuid.UUID, now time.Time) (int, error) {
	count := 0
	err := db.In(ctx, t.d.Pool, func(tx *db.Tx) error {
		team, err := t.Lock(ctx, tx, teamID)
		if apierr.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		count, err = t.settleExpiredQuotaOverrides(ctx, tx, team, now)
		return err
	})
	return count, err
}
