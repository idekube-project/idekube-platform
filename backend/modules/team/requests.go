package team

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/audit"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/events"
	"github.com/idekube-project/idekube-platform/backend/core/notice"
	"github.com/idekube-project/idekube-platform/backend/modules/team/store"
)

// RequestIn is what a team asks of billing administrators: another plan, a
// quota of its own, or credits.
type RequestIn struct {
	Kind          string     `json:"kind" enum:"plan,quota,credits"`
	PlanID        *uuid.UUID `json:"plan_id,omitempty" required:"false" doc:"The plan asked for, with kind plan."`
	Quota         *Quota     `json:"quota,omitempty" required:"false" doc:"The quota asked for, with kind quota."`
	MaxOwnedTeams *int       `json:"max_owned_teams,omitempty" required:"false" nullable:"true" minimum:"0" doc:"Shared teams the account may own, asked for on a personal team with kind quota."`
	Credits       float64    `json:"credits,omitempty" required:"false" minimum:"0" doc:"The credits asked for, with kind credits."`
	Reason        string     `json:"reason" minLength:"1" maxLength:"2000"`
}

type RequestOut struct {
	ID       uuid.UUID  `json:"id"`
	TeamID   uuid.UUID  `json:"team_id"`
	TeamName string     `json:"team_name"`
	Kind     string     `json:"kind" enum:"plan,quota,credits"`
	PlanID   *uuid.UUID `json:"plan_id"`
	// Null once the plan is deleted.
	PlanName      *string    `json:"plan_name"`
	Quota         *Quota     `json:"quota"`
	MaxOwnedTeams *int       `json:"max_owned_teams" nullable:"true" doc:"Shared teams the account asked to own, with kind quota."`
	Credits       float64    `json:"credits"`
	ExpiresAt     *time.Time `json:"expires_at" nullable:"true" doc:"When approved expiring credits, temporary quota override, or temporary plan assignment expire; null when permanent or pending."`
	Reason        string     `json:"reason"`
	Status        string     `json:"status" enum:"pending,approved,rejected,withdrawn"`
	RequestedBy   string     `json:"requested_by"`
	DecidedBy     string     `json:"decided_by"`
	Note          string     `json:"note" doc:"What whoever decided said."`
	CreatedAt     time.Time  `json:"created_at"`
	DecidedAt     *time.Time `json:"decided_at"`
	RequestedByID *uuid.UUID `json:"requested_by_id"`
}

func requestOut(r store.TeamRequest, teamName string, planName *string) (RequestOut, error) {
	expiresAt := r.CreditExpiresAt
	switch r.Kind {
	case "quota":
		expiresAt = r.QuotaExpiresAt
	case "plan":
		expiresAt = r.PlanExpiresAt
	}
	out := RequestOut{
		ID: r.ID, TeamID: r.TeamID, TeamName: teamName, Kind: r.Kind, PlanID: r.PlanID, PlanName: planName,
		MaxOwnedTeams: toIntPtr(r.MaxOwnedTeams), ExpiresAt: expiresAt,
		Reason: r.Reason, Status: r.Status, RequestedBy: r.RequestedByName, DecidedBy: r.DecidedByName, Note: r.Note,
		CreatedAt: r.CreatedAt, DecidedAt: r.DecidedAt, RequestedByID: r.RequestedBy,
	}
	if r.Credits != nil {
		out.Credits = credits(*r.Credits)
	}
	if set(r.Quota) {
		quota := DefaultQuota()
		if err := json.Unmarshal(r.Quota, &quota); err != nil {
			return out, err
		}
		out.Quota = &quota
	}
	return out, nil
}

func listedOut(rows []store.ListRequestsRow) ([]RequestOut, error) {
	out := make([]RequestOut, len(rows))
	for i, row := range rows {
		var err error
		if out[i], err = requestOut(store.TeamRequest{
			ID: row.ID, TeamID: row.TeamID, Kind: row.Kind, PlanID: row.PlanID, Quota: row.Quota,
			MaxOwnedTeams: row.MaxOwnedTeams, Credits: row.Credits,
			CreditExpiresAt: row.CreditExpiresAt, QuotaExpiresAt: row.QuotaExpiresAt, PlanExpiresAt: row.PlanExpiresAt,
			Reason: row.Reason, Status: row.Status, RequestedBy: row.RequestedBy, RequestedByName: row.RequestedByName,
			DecidedBy: row.DecidedBy, DecidedByName: row.DecidedByName, Note: row.Note, CreatedAt: row.CreatedAt,
			DecidedAt: row.DecidedAt,
		}, row.TeamName, row.PlanName); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// RequestFilter picks requests by status, a page at a time.
type RequestFilter struct {
	api.Paging
	Status string `query:"status" enum:"pending,approved,rejected,withdrawn,"`
}

type RequestPath struct {
	RequestID uuid.UUID `path:"request_id"`
}

type Decision struct {
	Note string `json:"note" required:"false" maxLength:"2000"`
}

type ApproveDecision struct {
	Note string `json:"note" required:"false" maxLength:"2000"`
	ExpirySpec
}

// The events of requests, which tell billing administrators of what is
// asked and the requester of what was decided.
const (
	requested = "team.requested"
	approved  = "team.request_approved"
	rejected  = "team.request_rejected"
)

var requestNotices = []notice.Kind{
	{Name: requested, Email: true, On: requested, Tell: toBilling, Texts: map[string]notice.Text{
		"en": {Subject: "The team {name} asks for more", Body: "{requester} asks, for the team {name}: {reason}"},
		"zh": {Subject: "团队 {name} 提交了资源申请", Body: "{requester} 为团队 {name} 提交了申请：{reason}"},
		"fr": {Subject: "L'équipe {name} demande plus de ressources", Body: "{requester} demande, pour l'équipe {name} : {reason}"},
	}},
	{Name: approved, Email: true, On: approved, Tell: toRequester, Texts: map[string]notice.Text{
		"en": {Subject: "Your request for the team {name} is approved", Body: "{decider} approved your request for the team {name}: it has what it asked for. {note}"},
		"zh": {Subject: "团队 {name} 的申请已批准", Body: "{decider} 批准了你为团队 {name} 提交的申请，申请的资源已生效。{note}"},
		"fr": {Subject: "Votre demande pour l'équipe {name} est acceptée", Body: "{decider} a accepté votre demande pour l'équipe {name} : elle a ce qu'elle demandait. {note}"},
	}},
	{Name: rejected, Email: true, On: rejected, Tell: toRequester, Texts: map[string]notice.Text{
		"en": {Subject: "Your request for the team {name} is rejected", Body: "{decider} rejected your request for the team {name}. {note}"},
		"zh": {Subject: "团队 {name} 的申请被拒绝", Body: "{decider} 拒绝了你为团队 {name} 提交的申请。{note}"},
		"fr": {Subject: "Votre demande pour l'équipe {name} est refusée", Body: "{decider} a refusé votre demande pour l'équipe {name}. {note}"},
	}},
}

func paramsOf(e events.Event) map[string]string {
	params := map[string]string{}
	for key, value := range e.Detail {
		if s, ok := value.(string); ok {
			params[key] = s
		}
	}
	return params
}

func toBilling(_ context.Context, _ db.DBTX, e events.Event) (*notice.Notice, error) {
	return &notice.Notice{Holding: BillingManage, Link: "/billing?tab=requests", Params: paramsOf(e)}, nil
}

func toRequester(_ context.Context, _ db.DBTX, e events.Event) (*notice.Notice, error) {
	requester, err := uuid.Parse(fmt.Sprint(e.Detail["requester_id"]))
	if err != nil {
		return nil, nil //nolint:nilerr // A requester whose account is gone is told nothing.
	}
	return &notice.Notice{To: []uuid.UUID{requester}, Link: "/teams/" + e.Target + "?tab=quota", Params: paramsOf(e)}, nil
}

func (t *Teams) requestRoutes(a *api.API) {
	op := func(method, path, id string) api.Op { return api.Operation(method, path, id, "billing") }

	ask := api.Created(op(http.MethodPost, "/v1/teams/{team_id}/requests", "create_team_request"))
	ask.Description = "Ask billing administrators for another plan, a quota of the team's own or credits. A team has one request waiting at a time."
	api.Register(a, ask, api.Authenticated,
		func(ctx context.Context, r *api.Request, in *struct {
			TeamPath
			Body RequestIn
		},
		) (*api.Body[RequestOut], error) {
			if _, _, err := visible(ctx, r.Tx, r.Actor, in.TeamID, Admin); err != nil {
				return nil, err
			}
			team, err := t.Lock(ctx, r.Tx, in.TeamID)
			if err != nil {
				return nil, err
			}
			if _, _, err := visible(ctx, r.Tx, r.Actor, in.TeamID, Admin); err != nil {
				return nil, err
			}
			made := store.CreateRequestParams{
				TeamID: team.ID, Kind: in.Body.Kind, Reason: in.Body.Reason, RequestedBy: &r.Actor.ID, RequestedByName: r.Actor.Username,
			}
			planName := ""
			switch in.Body.Kind {
			case "plan":
				if in.Body.PlanID == nil {
					return nil, apierr.Invalid("plan_id: a request for a plan names it")
				}
				plan, err := store.New(r.Tx).GetPlan(ctx, *in.Body.PlanID)
				if db.IsNotFound(err) {
					return nil, apierr.NotFound("plan_not_found", "plan not found")
				}
				if err != nil {
					return nil, err
				}
				made.PlanID, planName = &plan.ID, plan.Name
			case "quota":
				if in.Body.Quota == nil && in.Body.MaxOwnedTeams == nil {
					return nil, apierr.Invalid("quota: a request for a quota says a quota or max_owned_teams")
				}
				if in.Body.MaxOwnedTeams != nil {
					if team.PersonalUserID == nil {
						return nil, apierr.Invalid("max_owned_teams: only a personal team may ask to change the owned teams limit")
					}
					if *in.Body.MaxOwnedTeams < 0 {
						return nil, apierr.Invalid("max_owned_teams: must be zero or more")
					}
					made.MaxOwnedTeams = toInt32Ptr(in.Body.MaxOwnedTeams)
				}
				made.Quota = jsonOrNull(in.Body.Quota)
			case "credits":
				if in.Body.Credits <= 0 {
					return nil, apierr.Invalid("credits: a request for credits asks for some")
				}
				amount := millis(in.Body.Credits)
				made.Credits = &amount
			}
			row, err := store.New(r.Tx).CreateRequest(ctx, made)
			if err != nil {
				return nil, err
			}
			if err := t.d.Audit.Record(audit.WithTeam(ctx, team.ID), r.Tx, r.Actor, "team.request", team.ID.String(),
				audit.Detail{"name": team.Name, "kind": row.Kind, "request": row.ID.String()}); err != nil {
				return nil, err
			}
			if err := t.d.Events.Publish(ctx, r.Tx, events.Event{
				ID: "team.requested:" + row.ID.String(), Type: requested, Target: team.ID.String(),
				Detail: map[string]any{"name": team.Name, "requester": r.Actor.Username, "reason": row.Reason},
			}); err != nil {
				return nil, err
			}
			var plan *string
			if planName != "" {
				plan = &planName
			}
			out, err := requestOut(row, team.Name, plan)
			return api.Reply(out), err
		})

	mine := op(http.MethodGet, "/v1/teams/{team_id}/requests", "list_team_requests")
	mine.Description = "What a team asked for, newest first."
	api.Register(a, mine, api.Authenticated,
		func(ctx context.Context, r *api.Request, in *struct {
			TeamPath
			RequestFilter
		},
		) (*api.Body[api.Page[RequestOut]], error) {
			if _, err := visibleForRead(ctx, r.Tx, r.Actor, in.TeamID); err != nil {
				return nil, err
			}
			return t.listRequests(ctx, r.Tx, &in.TeamID, in.Status, in.Paging)
		})

	all := op(http.MethodGet, "/v1/requests", "list_requests")
	all.Description = "What every team asked for, newest first: those waiting with status pending."
	api.Register(a, all, api.RequireAny(BillingRead, BillingManage),
		func(ctx context.Context, r *api.Request, in *RequestFilter) (*api.Body[api.Page[RequestOut]], error) {
			return t.listRequests(ctx, r.Tx, nil, in.Status, in.Paging)
		})

	withdraw := op(http.MethodPost, "/v1/requests/{request_id}/withdraw", "withdraw_request")
	withdraw.Description = "Withdraw a request still waiting: its requester or an admin of its team."
	api.Register(a, withdraw, api.Authenticated,
		func(ctx context.Context, r *api.Request, in *RequestPath) (*api.Body[RequestOut], error) {
			return t.decide(ctx, r.Tx, r.Actor, in.RequestID, "withdrawn", "", ExpirySpec{})
		})

	approveOp := op(http.MethodPost, "/v1/requests/{request_id}/approve", "approve_request")
	approveOp.Description = "Approve a request: the team has what it asked for at once. Credit, quota and plan requests may optionally be time-limited."
	api.Register(a, approveOp, api.Require(BillingManage),
		func(ctx context.Context, r *api.Request, in *struct {
			RequestPath
			Body ApproveDecision
		},
		) (*api.Body[RequestOut], error) {
			return t.decide(ctx, r.Tx, r.Actor, in.RequestID, "approved", in.Body.Note, in.Body.ExpirySpec)
		})

	rejectOp := op(http.MethodPost, "/v1/requests/{request_id}/reject", "reject_request")
	rejectOp.Description = "Reject a request, saying why."
	api.Register(a, rejectOp, api.Require(BillingManage),
		func(ctx context.Context, r *api.Request, in *struct {
			RequestPath
			Body Decision
		},
		) (*api.Body[RequestOut], error) {
			return t.decide(ctx, r.Tx, r.Actor, in.RequestID, "rejected", in.Body.Note, ExpirySpec{})
		})
}

func (t *Teams) listRequests(ctx context.Context, tx *db.Tx, team *uuid.UUID, status string, paging api.Paging) (*api.Body[api.Page[RequestOut]], error) {
	q := store.New(tx)
	rows, err := q.ListRequests(ctx, store.ListRequestsParams{TeamID: team, Status: status, Lim: paging.Limit, Off: paging.Offset})
	if err != nil {
		return nil, err
	}
	total, err := q.CountRequests(ctx, store.CountRequestsParams{TeamID: team, Status: status})
	if err != nil {
		return nil, err
	}
	items, err := listedOut(rows)
	return api.Reply(api.Page[RequestOut]{Items: items, Total: total}), err
}

// decide ends a request that waits: approved, the team has what it asked
// for in the same transaction; rejected or withdrawn, nothing changes. The
// team's lock and the request's row keep two decisions from both holding.
func (t *Teams) decide(ctx context.Context, tx *db.Tx, actor *authz.Principal, id uuid.UUID, status, note string, expiry ExpirySpec) (*api.Body[RequestOut], error) {
	q := store.New(tx)
	initial, err := q.GetRequest(ctx, id)
	if db.IsNotFound(err) {
		return nil, apierr.NotFound("not_found", "request not found")
	}
	if err != nil {
		return nil, err
	}
	if status == "withdrawn" {
		if _, _, err := visible(ctx, tx, actor, initial.TeamID, Admin); err != nil {
			return nil, err
		}
	}
	// Lock order: teams -> team_requests.
	team, err := t.Lock(ctx, tx, initial.TeamID)
	if err != nil {
		return nil, err
	}
	request, err := q.LockRequest(ctx, id)
	if db.IsNotFound(err) {
		return nil, apierr.NotFound("not_found", "request not found")
	}
	if err != nil {
		return nil, err
	}
	if status == "withdrawn" {
		if _, _, err := visible(ctx, tx, actor, team.ID, Admin); err != nil {
			return nil, err
		}
	}
	if !RequestStatus(request.Status).CanDecide() {
		return nil, apierr.Conflict("request_decided", "the request is %s already", request.Status)
	}
	var planName *string
	if request.PlanID != nil {
		if plan, err := q.GetPlan(ctx, *request.PlanID); err == nil {
			planName = &plan.Name
		}
	}
	var creditExpiresAt, quotaExpiresAt, planExpiresAt *time.Time
	if status == "approved" {
		creditExpiresAt, quotaExpiresAt, planExpiresAt, err = t.grantRequest(ctx, tx, actor, team, request, note, expiry)
		if err != nil {
			return nil, err
		}
	}
	row, err := q.DecideRequest(ctx, store.DecideRequestParams{
		ID: id, Status: status, DecidedBy: &actor.ID, DecidedByName: actor.Username, Note: note,
		CreditExpiresAt: creditExpiresAt, QuotaExpiresAt: quotaExpiresAt, PlanExpiresAt: planExpiresAt,
	})
	if err != nil {
		return nil, err
	}
	action := map[string]string{"approved": "team.request_approve", "rejected": "team.request_reject", "withdrawn": "team.request_withdraw"}[status]
	detail := audit.Detail{"name": team.Name, "kind": row.Kind, "request": row.ID.String(), "note": note}
	if status == "approved" {
		if exp := cmp.Or(row.CreditExpiresAt, row.QuotaExpiresAt, row.PlanExpiresAt); exp != nil {
			detail["expires_at"] = exp.UTC().Format(time.RFC3339)
		}
	}
	if err := t.d.Audit.Record(audit.WithTeam(ctx, team.ID), tx, actor, action, team.ID.String(), detail); err != nil {
		return nil, err
	}
	if told := map[string]string{"approved": approved, "rejected": rejected}[status]; told != "" && row.RequestedBy != nil {
		if err := t.d.Events.Publish(ctx, tx, events.Event{
			ID: told + ":" + row.ID.String(), Type: told, Target: team.ID.String(),
			Detail: map[string]any{
				"name": team.Name, "decider": actor.Username, "note": note, "requester_id": row.RequestedBy.String(),
			},
		}); err != nil {
			return nil, err
		}
	}
	out, err := requestOut(row, team.Name, planName)
	return api.Reply(out), err
}

// grantRequest gives a team what it asked for. For credit, quota, or plan
// requests it returns the optional expiration timestamp set by the approver.
func (t *Teams) grantRequest(ctx context.Context, tx *db.Tx, actor *authz.Principal, team store.Team, r store.TeamRequest, note string, expiry ExpirySpec) (creditExpiresAt, quotaExpiresAt, planExpiresAt *time.Time, err error) {
	switch r.Kind {
	case "plan":
		if r.PlanID == nil {
			return nil, nil, nil, apierr.Conflict("plan_not_found", "the plan asked for is deleted")
		}
		if !expiry.IsZero() {
			exp, err := expiry.Resolve(t.now())
			if err != nil {
				return nil, nil, nil, err
			}
			reqID := r.ID
			ovNote := cmp.Or(note, "request approved")
			row, err := t.setPlanOverride(ctx, tx, actor, team, *r.PlanID, ovNote, *exp, &reqID)
			if apierr.IsNotFound(err) {
				return nil, nil, nil, apierr.Conflict("plan_not_found", "the plan asked for is deleted")
			}
			if err != nil {
				return nil, nil, nil, err
			}
			return nil, nil, &row.ExpiresAt, nil
		}
		if err := t.setPlan(ctx, tx, team.ID, r.PlanID); apierr.IsNotFound(err) {
			return nil, nil, nil, apierr.Conflict("plan_not_found", "the plan asked for is deleted")
		} else if err != nil {
			return nil, nil, nil, err
		}
		if _, err := t.revokeActivePlanOverride(ctx, tx, actor, team.ID); err != nil {
			return nil, nil, nil, err
		}
		return nil, nil, nil, nil
	case "quota":
		if !expiry.IsZero() {
			exp, err := expiry.Resolve(t.now())
			if err != nil {
				return nil, nil, nil, err
			}
			reqID := r.ID
			ovNote := cmp.Or(note, "request approved")
			var maxTeams *int32
			if r.MaxOwnedTeams != nil && team.PersonalUserID != nil {
				maxTeams = r.MaxOwnedTeams
			}
			row, err := t.setQuotaOverride(ctx, tx, actor, team, r.Quota, maxTeams, ovNote, *exp, &reqID)
			if err != nil {
				return nil, nil, nil, err
			}
			return nil, &row.ExpiresAt, nil, nil
		}
		q := store.New(tx)
		if set(r.Quota) {
			if err := q.SetTeamQuota(ctx, store.SetTeamQuotaParams{ID: team.ID, Quota: r.Quota}); err != nil {
				return nil, nil, nil, err
			}
		}
		if r.MaxOwnedTeams != nil && team.PersonalUserID != nil {
			return nil, nil, nil, q.SetTeamMaxOwnedTeams(ctx, store.SetTeamMaxOwnedTeamsParams{ID: team.ID, MaxOwnedTeams: r.MaxOwnedTeams})
		}
		return nil, nil, nil, nil
	default:
		exp, err := t.Grant(ctx, tx, actor, team, credits(*r.Credits), "request approved", expiry)
		if err != nil {
			return nil, nil, nil, err
		}
		return exp, nil, nil, nil
	}
}
