package team

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/audit"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/modules/team/store"
	"github.com/idekube-project/idekube-platform/backend/modules/user"
)

type TeamOut struct {
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Personal    bool      `json:"personal"`
	MyRole      *string   `json:"my_role" enum:"owner,admin,member,viewer" doc:"The caller's role in the team; null when the caller is not a member."`
	Members     int64     `json:"members"`
	CreatedAt   time.Time `json:"created_at"`
}

type TeamDetail struct {
	TeamOut
	Usage         Usage             `json:"usage"`
	BaselineQuota Quota             `json:"baseline_quota" doc:"The team's baseline resource quota without any active temporary override."`
	QuotaSource   string            `json:"quota_source" enum:"override,custom,plan,default" doc:"Where the effective resource quota comes from."`
	QuotaOverride *QuotaOverrideOut `json:"quota_override" doc:"Active temporary quota override, if any; automatically reverts to baseline when expires_at is reached."`
	Credit        Credit            `json:"credit"`
	CustomQuota   bool              `json:"custom_quota" doc:"Whether the team has its own permanent quota rather than inheriting its plan or the platform default."`
	// Effective plan (active temporary override, assigned baseline plan, or kind default); null when none.
	Plan          *PlanRef                `json:"plan" doc:"The team's effective plan: active temporary override, assigned baseline plan, or default of its kind; null when none."`
	BaselinePlan  *PlanRef                `json:"baseline_plan" doc:"The team's permanent baseline plan (assigned or default of its kind) that it reverts to when a temporary plan expires."`
	PlanOverride  *PlanOverrideOut        `json:"plan_override" doc:"Active temporary plan override, if any; automatically reverts to baseline_plan when expires_at is reached."`
	PlanSchedules []PlanCreditScheduleOut `json:"plan_schedules" doc:"Active recurring cron credit grant rules from the team's effective plan."`
	// What each member may make unless they have limits of their own.
	MemberQuota *Limits `json:"member_quota" doc:"What each member who is not an admin may make, unless they have limits of their own; null limits nobody."`
	// For personal teams: how many shared teams its owner has and may create.
	TeamLimit *TeamLimit `json:"team_limit" doc:"For personal teams: how many shared teams its owner has and may create; null for shared teams."`
}

type TeamCreate struct {
	Name        string `json:"name" minLength:"1" maxLength:"128"`
	Description string `json:"description" required:"false" maxLength:"1024"`
}

type TeamUpdate struct {
	Name          *string              `json:"name,omitempty" nullable:"true" minLength:"1" maxLength:"128"`
	Description   *string              `json:"description,omitempty" nullable:"true" maxLength:"1024"`
	Quota         api.Nullable[Quota]  `json:"quota,omitzero" doc:"Requires billing:quota or team:manage; null returns to its plan or the platform default."`
	CreditPolicy  api.Nullable[Policy] `json:"credit_policy,omitzero" doc:"Requires billing:quota or team:manage; null returns to its plan or the platform default."`
	MemberQuota   api.Nullable[Limits] `json:"member_quota,omitzero" doc:"What each member who is not an admin may make; null limits nobody."`
	MaxOwnedTeams api.Nullable[int]    `json:"max_owned_teams,omitzero" minimum:"0" doc:"Requires billing:quota or team:manage, personal teams only; null returns to its plan or the platform default."`
}

type MemberOut struct {
	UserID      uuid.UUID `json:"user_id"`
	Username    string    `json:"username"`
	DisplayName string    `json:"display_name"`
	Email       *string   `json:"email"`
	Role        string    `json:"role" enum:"owner,admin,member,viewer"`
	Since       time.Time `json:"since"`
	// Their own limits, which take the place of the team's default.
	Quota *Limits `json:"quota" doc:"Their own limits, in place of the team's member_quota; null takes that."`
	Used  Quota   `json:"used" doc:"What they made in the team, counted as its quota is."`
}

type MemberAdd struct {
	Username string `json:"username"`
	Role     string `json:"role" enum:"owner,admin,member,viewer"`
}

type MemberUpdate struct {
	Role string `json:"role" enum:"owner,admin,member,viewer"`
}

type CreditGrant struct {
	Credits float64 `json:"credits" doc:"Negative takes credit back."`
	Note    string  `json:"note" maxLength:"512"`
	ExpirySpec
}

type LedgerEntry struct {
	ID        int64              `json:"id"`
	At        time.Time          `json:"at"`
	Kind      string             `json:"kind" enum:"grant,allowance,usage,expire"`
	Credits   float64            `json:"credits"`
	Note      string             `json:"note"`
	Detail    map[string]float64 `json:"detail" doc:"Usage per dimension, in credits."`
	ActorName string             `json:"actor_name"`
	ExpiresAt *time.Time         `json:"expires_at" nullable:"true" doc:"When a time-limited grant expires; null for permanent grants and other entries."`
	Remaining *float64           `json:"remaining" nullable:"true" doc:"Unspent credits left on a time-limited grant; null for permanent grants and other entries."`
}

type TeamPath struct {
	TeamID uuid.UUID `path:"team_id"`
}

type MemberPath struct {
	TeamID uuid.UUID `path:"team_id"`
	UserID uuid.UUID `path:"user_id"`
}

func teamOut(t store.Team, role *string, members int64) TeamOut {
	return TeamOut{
		ID: t.ID, Name: t.Name, Description: t.Description, Personal: t.PersonalUserID != nil,
		MyRole: role, Members: members, CreatedAt: t.CreatedAt,
	}
}

// visible returns a team the actor may see, with the actor's level in it.
func visible(ctx context.Context, tx *db.Tx, actor *authz.Principal, id uuid.UUID, at Level) (store.Team, Level, error) {
	team, err := store.New(tx).GetTeam(ctx, id)
	if db.IsNotFound(err) || err == nil && team.Status != "active" {
		return team, None, notFound()
	}
	if err != nil {
		return team, None, err
	}
	level, err := LevelOf(ctx, tx, actor, id)
	if err != nil {
		return team, None, err
	}
	if level == None {
		return team, None, notFound()
	}
	if level < at {
		return team, level, apierr.Forbidden("forbidden", "your role in this team does not allow this")
	}
	return team, level, nil
}

// visibleForRead returns an active team readable by a team viewer, team:read
// holder, or any billing permission holder.
func visibleForRead(ctx context.Context, tx *db.Tx, actor *authz.Principal, id uuid.UUID) (store.Team, error) {
	if canReadBilling(actor) {
		team, err := store.New(tx).GetTeam(ctx, id)
		if db.IsNotFound(err) || err == nil && team.Status != "active" {
			return team, notFound()
		}
		return team, err
	}
	team, _, err := visible(ctx, tx, actor, id, Viewer)
	return team, err
}

func (t *Teams) detail(ctx context.Context, tx *db.Tx, actor *authz.Principal, team store.Team) (*api.Body[TeamDetail], error) {
	q := store.New(tx)
	var role *string
	if r, err := q.MemberRole(ctx, store.MemberRoleParams{TeamID: team.ID, UserID: actor.ID}); err == nil {
		role = &r
	} else if !db.IsNotFound(err) {
		return nil, err
	}
	members, err := q.CountAllMembers(ctx, team.ID)
	if err != nil {
		return nil, err
	}
	baseline, baselineSource, err := t.baselineQuota(ctx, tx, team)
	if err != nil {
		return nil, err
	}
	effectiveQuota, quotaSource := baseline, baselineSource
	var activeOverride *QuotaOverrideOut
	if ov, err := t.activeQuotaOverride(ctx, tx, team.ID); err != nil {
		return nil, err
	} else if ov != nil {
		activeOverride, err = quotaOverrideOut(*ov)
		if err != nil {
			return nil, err
		}
		if activeOverride.Quota != nil {
			effectiveQuota, quotaSource = *activeOverride.Quota, "override"
		}
	}
	used, err := t.d.Ownership.Usage(ctx, tx, team.ID, nil)
	if err != nil {
		return nil, err
	}
	usage := Usage{Quota: effectiveQuota, Used: quotaOf(used)}
	credit, err := t.credit(ctx, tx, team)
	if err != nil {
		return nil, err
	}
	limits, err := limitsOf(team.MemberQuota)
	if err != nil {
		return nil, err
	}
	plan, baselinePlan, planOverride, effPlanID, err := t.planRefs(ctx, tx, team)
	if err != nil {
		return nil, err
	}
	planSchedules := []PlanCreditScheduleOut{}
	if effPlanID != nil {
		schedRows, err := q.ListPlanCreditSchedules(ctx, effPlanID)
		if err != nil {
			return nil, err
		}
		for _, s := range schedRows {
			if s.Enabled {
				planSchedules = append(planSchedules, planScheduleOut(s))
			}
		}
	}
	var teamLimit *TeamLimit
	if team.PersonalUserID != nil {
		owned, err := q.CountOwnedSharedTeams(ctx, *team.PersonalUserID)
		if err != nil {
			return nil, err
		}
		limit, source, err := t.maxOwnedTeamsOf(ctx, tx, team)
		if err != nil {
			return nil, err
		}
		teamLimit = &TeamLimit{
			Owned:  owned,
			Limit:  limit,
			Source: source,
			Custom: toIntPtr(team.MaxOwnedTeams),
		}
	}
	return api.Reply(TeamDetail{
		TeamOut: teamOut(team, role, members), Usage: usage, BaselineQuota: baseline,
		QuotaSource: quotaSource, QuotaOverride: activeOverride, Credit: credit,
		CustomQuota: set(team.Quota), MemberQuota: limits,
		Plan: plan, BaselinePlan: baselinePlan, PlanOverride: planOverride, PlanSchedules: planSchedules,
		TeamLimit: teamLimit,
	}), nil
}

func (t *Teams) routes(a *api.API) {
	op := func(method, path, id string) api.Op { return api.Operation(method, path, id, "teams") }
	t.invitationRoutes(a)
	t.planRoutes(a)
	t.planOverrideRoutes(a)
	t.requestRoutes(a)
	t.quotaOverrideRoutes(a)
	t.scheduleRoutes(a)

	list := op(http.MethodGet, "/v1/teams", "list_teams")
	list.Description = "The caller's teams, personal team first; with `all` and team:read or any billing permission, every team."
	api.Register(a, list, api.Authenticated,
		func(ctx context.Context, r *api.Request, in *struct {
			api.Paging
			Q    string `query:"q"`
			All  bool   `query:"all"`
			Kind string `query:"kind" enum:"personal,shared,"`
		},
		) (*api.Body[api.Page[TeamOut]], error) {
			mine := !in.All || !canReadAllTeams(r.Actor)
			q := store.New(r.Tx)
			rows, err := q.ListTeams(ctx, store.ListTeamsParams{
				Actor: r.Actor.ID, Mine: mine, Q: in.Q, Kind: in.Kind, Lim: in.Limit, Off: in.Offset,
			})
			if err != nil {
				return nil, err
			}
			total, err := q.CountTeams(ctx, store.CountTeamsParams{Actor: r.Actor.ID, Mine: mine, Q: in.Q, Kind: in.Kind})
			page := api.Page[TeamOut]{Items: make([]TeamOut, len(rows)), Total: total}
			for i, row := range rows {
				page.Items[i] = teamOut(store.Team{
					ID: row.ID, Name: row.Name, Description: row.Description, PersonalUserID: row.PersonalUserID,
					CreatedAt: row.CreatedAt,
				}, row.MyRole, row.Members)
			}
			return api.Reply(page), err
		})

	api.Register(a, api.Created(op(http.MethodPost, "/v1/teams", "create_team")), api.Require(Create),
		func(ctx context.Context, r *api.Request, in *struct{ Body TeamCreate }) (*api.Body[TeamDetail], error) {
			if err := validateName(in.Body.Name); err != nil {
				return nil, err
			}
			// Lock order: users -> personal team; serializes the count of owned
			// shared teams with concurrent team creations, promotions, accepts
			// and succession.
			if _, err := user.Get(ctx, r.Tx, r.Actor.ID, true); err != nil {
				return nil, err
			}
			if personalID, ok, err := personalTeamID(ctx, r.Tx, r.Actor.ID); err != nil {
				return nil, err
			} else if ok {
				if _, err := t.Lock(ctx, r.Tx, personalID); err != nil {
					return nil, err
				}
			}
			if err := t.admitOwnedTeam(ctx, r.Tx, r.Actor.ID, r.Actor); err != nil {
				return nil, err
			}
			team, err := t.create(ctx, r.Tx, in.Body.Name, in.Body.Description, nil, r.Actor.ID)
			if err != nil {
				return nil, err
			}
			if err := t.d.Audit.Record(audit.WithTeam(ctx, team.ID), r.Tx, r.Actor, "team.create", team.ID.String(), audit.Detail{"name": team.Name}); err != nil {
				return nil, err
			}
			return t.detail(ctx, r.Tx, r.Actor, team)
		})

	api.Register(a, op(http.MethodGet, "/v1/teams/{team_id}", "get_team"), api.Authenticated,
		func(ctx context.Context, r *api.Request, in *TeamPath) (*api.Body[TeamDetail], error) {
			team, err := visibleForRead(ctx, r.Tx, r.Actor, in.TeamID)
			if err != nil {
				return nil, err
			}
			return t.detail(ctx, r.Tx, r.Actor, team)
		})

	api.Register(a, op(http.MethodPatch, "/v1/teams/{team_id}", "update_team"), api.Authenticated,
		func(ctx context.Context, r *api.Request, in *struct {
			TeamPath
			Body TeamUpdate
		},
		) (*api.Body[TeamDetail], error) {
			if in.Body.Name != nil {
				if err := validateName(*in.Body.Name); err != nil {
					return nil, err
				}
			}
			wantsTeamEdit := in.Body.Name != nil || in.Body.Description != nil || in.Body.MemberQuota.Set
			wantsQuotaEdit := in.Body.Quota.Set || in.Body.CreditPolicy.Set || in.Body.MaxOwnedTeams.Set
			if wantsQuotaEdit && !canManageQuota(r.Actor) {
				return nil, apierr.Forbidden("forbidden", "missing permission '%s'", BillingQuota)
			}
			checkTeamEdit := func() error {
				if _, _, err := visible(ctx, r.Tx, r.Actor, in.TeamID, Admin); err != nil {
					if apierr.IsNotFound(err) && canReadBilling(r.Actor) {
						if _, readErr := visibleForRead(ctx, r.Tx, r.Actor, in.TeamID); readErr == nil {
							return apierr.Forbidden("forbidden", "requires team admin")
						}
					}
					return err
				}
				return nil
			}
			if wantsTeamEdit || !wantsQuotaEdit {
				if !r.Actor.HasScope("teams:write") && !r.Actor.Can(Manage) {
					return nil, apierr.Forbidden("insufficient_scope", "this token does not have the scope required to edit team settings")
				}
				if err := checkTeamEdit(); err != nil {
					return nil, err
				}
			}
			team, err := t.Lock(ctx, r.Tx, in.TeamID)
			if err != nil {
				return nil, err
			}
			if wantsTeamEdit || !wantsQuotaEdit {
				if err := checkTeamEdit(); err != nil {
					return nil, err
				}
			}
			var fields []string
			if in.Body.Name != nil {
				team.Name, fields = *in.Body.Name, append(fields, "name")
			}
			if in.Body.Description != nil {
				team.Description, fields = *in.Body.Description, append(fields, "description")
			}
			if in.Body.Quota.Set {
				team.Quota, fields = nil, append(fields, "quota")
				if in.Body.Quota.Valid {
					team.Quota, _ = json.Marshal(in.Body.Quota.Value)
				}
			}
			if in.Body.CreditPolicy.Set {
				team.CreditPolicy, fields = nil, append(fields, "credit_policy")
				if in.Body.CreditPolicy.Valid {
					team.CreditPolicy, _ = json.Marshal(in.Body.CreditPolicy.Value)
				}
			}
			if in.Body.MemberQuota.Set {
				if team.PersonalUserID != nil {
					return nil, apierr.Forbidden("personal_team", "a personal team has no other members")
				}
				team.MemberQuota, fields = nil, append(fields, "member_quota")
				if in.Body.MemberQuota.Valid {
					team.MemberQuota, _ = json.Marshal(in.Body.MemberQuota.Value)
				}
			}
			if in.Body.MaxOwnedTeams.Set {
				if team.PersonalUserID == nil {
					return nil, apierr.Invalid("max_owned_teams: only a personal team sets how many shared teams its owner may create")
				}
				if in.Body.MaxOwnedTeams.Valid && in.Body.MaxOwnedTeams.Value < 0 {
					return nil, apierr.Invalid("max_owned_teams: must be zero or more")
				}
				team.MaxOwnedTeams, fields = nil, append(fields, "max_owned_teams")
				if in.Body.MaxOwnedTeams.Valid {
					team.MaxOwnedTeams = toInt32Ptr(&in.Body.MaxOwnedTeams.Value)
				}
			}
			if team, err = save(ctx, r.Tx, team); err != nil {
				return nil, err
			}
			if err := t.d.Audit.Record(audit.WithTeam(ctx, team.ID), r.Tx, r.Actor, "team.update", team.ID.String(),
				audit.Detail{"name": team.Name, "fields": fields}); err != nil {
				return nil, err
			}
			return t.detail(ctx, r.Tx, r.Actor, team)
		})

	api.Register(a, op(http.MethodDelete, "/v1/teams/{team_id}", "delete_team"), api.Authenticated,
		func(ctx context.Context, r *api.Request, in *TeamPath) (*struct{}, error) {
			return nil, t.deleteAs(ctx, r.Tx, r.Actor, in.TeamID)
		})

	batch := op(http.MethodPost, "/v1/teams/batch", "batch_teams")
	batch.Description = "Delete teams, each as alone: one that cannot be leaves the others deleted."
	api.Register(a, batch, api.Authenticated,
		func(ctx context.Context, r *api.Request, in *struct{ Body TeamBatch }) (*api.Body[api.BatchResult], error) {
			// In one order, as each locks its team: two batches never wait on each other in a cycle.
			ids := slices.Clone(in.Body.IDs)
			slices.SortFunc(ids, func(x, y uuid.UUID) int { return strings.Compare(x.String(), y.String()) })
			result, err := api.Batch(ctx, r.Tx, ids, uuid.UUID.String, func(tx *db.Tx, id uuid.UUID) error {
				return t.deleteAs(ctx, tx, r.Actor, id)
			})
			return api.Reply(result), err
		})

	api.Register(a, op(http.MethodGet, "/v1/teams/{team_id}/members", "list_team_members"), api.Authenticated,
		func(ctx context.Context, r *api.Request, in *struct {
			TeamPath
			Limit        int32 `query:"limit" default:"100" minimum:"1" maximum:"500"`
			Offset       int32 `query:"offset" default:"0" minimum:"0" maximum:"100000"`
			IncludeUsage bool  `query:"include_usage" default:"true" doc:"Include per-member resource usage."`
		},
		) (*api.Body[[]MemberOut], error) {
			if _, _, err := visible(ctx, r.Tx, r.Actor, in.TeamID, Viewer); err != nil {
				return nil, err
			}
			rows, err := store.New(r.Tx).ListMembers(ctx, store.ListMembersParams{
				TeamID: in.TeamID, Lim: in.Limit, Off: in.Offset,
			})
			if err != nil {
				return nil, err
			}
			// Query team-wide usage once so empty teams or teams whose resources
			// are already accounted for skip per-member aggregation queries.
			var remaining map[string]int64
			if in.IncludeUsage && len(rows) > 0 && t.d.Ownership != nil {
				teamUsed, err := t.d.Ownership.Usage(ctx, r.Tx, in.TeamID, nil)
				if err != nil {
					return nil, err
				}
				remaining = make(map[string]int64, len(teamUsed))
				for dim, n := range teamUsed {
					if n > 0 {
						remaining[dim] = n
					}
				}
			}
			out := make([]MemberOut, len(rows))
			for i, row := range rows {
				out[i] = MemberOut{
					UserID: row.UserID, Username: row.Username, DisplayName: row.DisplayName, Email: row.Email,
					Role: row.Role, Since: row.CreatedAt,
				}
				if out[i].Quota, err = limitsOf(row.Quota); err != nil {
					return nil, err
				}
				var used map[string]int64
				if len(remaining) > 0 {
					used, err = t.d.Ownership.Usage(ctx, r.Tx, in.TeamID, &row.UserID)
					if err != nil {
						return nil, err
					}
					for dim, n := range used {
						if n <= 0 {
							continue
						}
						if left, ok := remaining[dim]; ok {
							if left <= n {
								delete(remaining, dim)
							} else {
								remaining[dim] = left - n
							}
						}
					}
				}
				out[i].Used = quotaOf(used)
			}
			return api.Reply(out), nil
		})

	add := api.Created(op(http.MethodPost, "/v1/teams/{team_id}/members", "add_team_member"))
	add.Description = "Add an account to a team without asking it; needs team:manage. A team's admins invite people instead."
	api.Register(a, add, api.Require(Manage),
		func(ctx context.Context, r *api.Request, in *struct {
			TeamPath
			Body MemberAdd
		},
		) (*struct{}, error) {
			found, err := user.ByUsername(ctx, r.Tx, in.Body.Username)
			if err != nil {
				return nil, err
			}
			if found == nil {
				return nil, apierr.NotFound("not_found", "no account named '%s'", in.Body.Username)
			}
			lockedUser, err := user.Get(ctx, r.Tx, found.ID, true)
			if err != nil {
				return nil, err
			}
			if lockedUser.Username != found.Username {
				return nil, apierr.NotFound("not_found", "no account named '%s'", in.Body.Username)
			}
			var extraLock uuid.UUID
			if in.Body.Role == "owner" {
				if pID, ok, err := personalTeamID(ctx, r.Tx, found.ID); err != nil {
					return nil, err
				} else if ok {
					extraLock = pID
				}
			}
			team, err := t.manageMembersWith(ctx, r.Tx, r.Actor, in.TeamID, in.Body.Role, extraLock)
			if err != nil {
				return nil, err
			}
			if in.Body.Role == "owner" {
				if err := t.admitOwnedTeam(ctx, r.Tx, found.ID, nil); err != nil {
					return nil, err
				}
			}
			err = r.Tx.Nested(ctx, func(tx *db.Tx) error {
				return store.New(tx).AddMember(ctx, store.AddMemberParams{TeamID: team.ID, UserID: found.ID, Role: in.Body.Role})
			})
			if db.IsUniqueViolation(err) {
				return nil, apierr.Conflict("already_member", "'%s' is already a member", found.Username)
			}
			if err != nil {
				return nil, err
			}
			return nil, t.d.Audit.Record(audit.WithTeam(ctx, team.ID), r.Tx, r.Actor, "team.member_add", team.ID.String(),
				audit.Detail{"name": team.Name, "user": found.Username, "role": in.Body.Role})
		})

	api.Register(a, op(http.MethodPatch, "/v1/teams/{team_id}/members/{user_id}", "update_team_member"), api.Authenticated,
		func(ctx context.Context, r *api.Request, in *struct {
			MemberPath
			Body MemberUpdate
		},
		) (*struct{}, error) {
			var extraLock uuid.UUID
			if in.Body.Role == "owner" {
				if _, err := user.Get(ctx, r.Tx, in.UserID, true); err != nil {
					return nil, err
				}
				if pID, ok, err := personalTeamID(ctx, r.Tx, in.UserID); err != nil {
					return nil, err
				} else if ok {
					extraLock = pID
				}
			}
			team, err := t.manageMembersWith(ctx, r.Tx, r.Actor, in.TeamID, in.Body.Role, extraLock)
			if err != nil {
				return nil, err
			}
			current, err := t.memberRole(ctx, r.Tx, r.Actor, team, in.UserID)
			if err != nil {
				return nil, err
			}
			if current != "owner" && in.Body.Role == "owner" {
				if err := t.admitOwnedTeam(ctx, r.Tx, in.UserID, nil); err != nil {
					return nil, err
				}
			}
			if current == "owner" && in.Body.Role != "owner" {
				if err := lastOwner(ctx, r.Tx, team.ID); err != nil {
					return nil, err
				}
			}
			if err := store.New(r.Tx).SetMemberRole(ctx, store.SetMemberRoleParams{
				TeamID: team.ID, UserID: in.UserID, Role: in.Body.Role,
			}); err != nil {
				return nil, err
			}
			return nil, t.d.Audit.Record(audit.WithTeam(ctx, team.ID), r.Tx, r.Actor, "team.member_update", team.ID.String(),
				audit.Detail{"name": team.Name, "user": in.UserID.String(), "role": in.Body.Role})
		})

	limit := op(http.MethodPut, "/v1/teams/{team_id}/members/{user_id}/quota", "set_team_member_quota")
	limit.Description = "Give a member limits of their own, in place of the team's member_quota; null takes that again."
	api.Register(a, limit, api.Authenticated,
		func(ctx context.Context, r *api.Request, in *struct {
			MemberPath
			Body struct {
				Quota api.Nullable[Limits] `json:"quota" doc:"Null takes the team's member_quota."`
			}
		},
		) (*struct{}, error) {
			team, err := t.manageMembers(ctx, r.Tx, r.Actor, in.TeamID, "viewer")
			if err != nil {
				return nil, err
			}
			var raw []byte
			if in.Body.Quota.Valid {
				raw, _ = json.Marshal(in.Body.Quota.Value)
			}
			n, err := store.New(r.Tx).SetMembersQuota(ctx, store.SetMembersQuotaParams{TeamID: team.ID, UserID: in.UserID, Quota: raw})
			if err == nil && n == 0 {
				err = apierr.NotFound("not_found", "not a member of this team")
			}
			if err != nil {
				return nil, err
			}
			return nil, t.d.Audit.Record(audit.WithTeam(ctx, team.ID), r.Tx, r.Actor, "team.member_quota", team.ID.String(),
				audit.Detail{"name": team.Name, "user": in.UserID.String(), "quota": in.Body.Quota.Ptr()})
		})

	remove := op(http.MethodDelete, "/v1/teams/{team_id}/members/{user_id}", "remove_team_member")
	remove.Description = "Remove a member; any member may remove themselves, except the last owner."
	api.Register(a, remove, api.Authenticated,
		func(ctx context.Context, r *api.Request, in *MemberPath) (*struct{}, error) {
			level := Viewer
			if in.UserID != r.Actor.ID {
				level = Admin
			}
			if _, _, err := visible(ctx, r.Tx, r.Actor, in.TeamID, level); err != nil {
				return nil, err
			}
			team, err := t.Lock(ctx, r.Tx, in.TeamID)
			if err != nil {
				return nil, err
			}
			if _, _, err := visible(ctx, r.Tx, r.Actor, in.TeamID, level); err != nil {
				return nil, err
			}
			if team.PersonalUserID != nil {
				return nil, apierr.Forbidden("personal_team", "a personal team has no other members")
			}
			current, err := t.memberRole(ctx, r.Tx, r.Actor, team, in.UserID)
			if err != nil {
				return nil, err
			}
			if current == "owner" {
				if err := lastOwner(ctx, r.Tx, team.ID); err != nil {
					return nil, err
				}
			}
			if err := store.New(r.Tx).RemoveMember(ctx, store.RemoveMemberParams{TeamID: team.ID, UserID: in.UserID}); err != nil {
				return nil, err
			}
			return nil, t.d.Audit.Record(audit.WithTeam(ctx, team.ID), r.Tx, r.Actor, "team.member_remove", team.ID.String(),
				audit.Detail{"name": team.Name, "user": in.UserID.String()})
		})

	api.Register(a, op(http.MethodGet, "/v1/teams/{team_id}/ledger", "list_team_ledger"), api.Authenticated,
		func(ctx context.Context, r *api.Request, in *struct {
			TeamPath
			api.Paging
		},
		) (*api.Body[api.Page[LedgerEntry]], error) {
			if _, err := visibleForRead(ctx, r.Tx, r.Actor, in.TeamID); err != nil {
				return nil, err
			}
			q := store.New(r.Tx)
			rows, err := q.ListLedger(ctx, store.ListLedgerParams{TeamID: in.TeamID, Lim: in.Limit, Off: in.Offset})
			if err != nil {
				return nil, err
			}
			total, err := q.CountLedger(ctx, in.TeamID)
			page := api.Page[LedgerEntry]{Items: make([]LedgerEntry, len(rows)), Total: total}
			for i, row := range rows {
				detail := map[string]int64{}
				_ = json.Unmarshal(row.Detail, &detail)
				entry := LedgerEntry{
					ID: row.ID, At: row.At, Kind: row.Kind, Credits: credits(row.Amount), Note: row.Note,
					Detail: map[string]float64{}, ActorName: row.ActorName,
				}
				for dimension, amount := range detail {
					entry.Detail[dimension] = credits(amount)
				}
				if row.ExpiresAt != nil {
					rem := credits(row.Remaining)
					entry.ExpiresAt = row.ExpiresAt
					entry.Remaining = &rem
				}
				page.Items[i] = entry
			}
			return api.Reply(page), err
		})

	api.Register(a, op(http.MethodPost, "/v1/teams/{team_id}/credits", "grant_team_credits"), api.Require(BillingCredit),
		func(ctx context.Context, r *api.Request, in *struct {
			TeamPath
			Body CreditGrant
		},
		) (*api.Body[TeamDetail], error) {
			team, err := t.Lock(ctx, r.Tx, in.TeamID)
			if err != nil {
				return nil, err
			}
			expiresAt, err := t.Grant(ctx, r.Tx, r.Actor, team, in.Body.Credits, in.Body.Note, in.Body.ExpirySpec)
			if err != nil {
				return nil, err
			}
			detail := audit.Detail{"name": team.Name, "credits": in.Body.Credits, "note": in.Body.Note}
			if millis(in.Body.Credits) > 0 && expiresAt != nil {
				detail["expires_at"] = expiresAt.UTC().Format(time.RFC3339)
			}
			if err := t.d.Audit.Record(audit.WithTeam(ctx, team.ID), r.Tx, r.Actor, "team.credit", team.ID.String(), detail); err != nil {
				return nil, err
			}
			return t.detail(ctx, r.Tx, r.Actor, team)
		})
}

// manageMembers checks that actor may give role in a team, and locks it.
// Only owners appoint owners. What is checked before the lock is checked
// again under it: the actor's own role may have changed while it waited.
func (t *Teams) manageMembers(ctx context.Context, tx *db.Tx, actor *authz.Principal, id uuid.UUID, role string) (store.Team, error) {
	return t.manageMembersWith(ctx, tx, actor, id, role, uuid.Nil)
}

func (t *Teams) manageMembersWith(ctx context.Context, tx *db.Tx, actor *authz.Principal, id uuid.UUID, role string, extraTeam uuid.UUID) (store.Team, error) {
	may := func() error {
		_, level, err := visible(ctx, tx, actor, id, Admin)
		if err == nil && levels[role] > level {
			err = apierr.Forbidden("forbidden", "you cannot give a role above your own")
		}
		return err
	}
	if err := may(); err != nil {
		return store.Team{}, err
	}
	var (
		team store.Team
		err  error
	)
	if extraTeam != uuid.Nil && extraTeam != id {
		locked, lerr := LockAll(ctx, tx, id, extraTeam)
		if lerr != nil {
			return store.Team{}, lerr
		}
		var ok bool
		if team, ok = locked[id]; !ok {
			return store.Team{}, notFound()
		}
	} else {
		team, err = t.Lock(ctx, tx, id)
		if err != nil {
			return team, err
		}
	}
	if err := may(); err != nil {
		return team, err
	}
	if team.PersonalUserID != nil {
		return team, apierr.Forbidden("personal_team", "a personal team has no other members")
	}
	return team, nil
}

// memberRole is the role of a member that actor may change: never one above the actor's own.
func (t *Teams) memberRole(ctx context.Context, tx *db.Tx, actor *authz.Principal, team store.Team, member uuid.UUID) (string, error) {
	role, err := store.New(tx).MemberRole(ctx, store.MemberRoleParams{TeamID: team.ID, UserID: member})
	if db.IsNotFound(err) {
		return "", apierr.NotFound("not_found", "not a member of this team")
	}
	if err != nil {
		return "", err
	}
	level, err := LevelOf(ctx, tx, actor, team.ID)
	if err != nil {
		return "", err
	}
	if member != actor.ID && levels[role] > level {
		return "", apierr.Forbidden("forbidden", "you cannot change a member above your own role")
	}
	return role, nil
}

// lastOwner refuses to leave a team without an owner. The caller holds the team lock.
func lastOwner(ctx context.Context, tx *db.Tx, team uuid.UUID) error {
	owners, err := store.New(tx).CountOwners(ctx, team)
	if err != nil {
		return err
	}
	if owners <= 1 {
		return apierr.Conflict("last_owner", "a team needs at least one owner; appoint another one first")
	}
	return nil
}

// deleteAs deletes a team its owner, or one who manages every team, asks to.
// What is checked before the lock is checked again under it: the actor's role
// may have changed while it waited.
func (t *Teams) deleteAs(ctx context.Context, tx *db.Tx, actor *authz.Principal, id uuid.UUID) error {
	if _, _, err := visible(ctx, tx, actor, id, Owner); err != nil {
		return err
	}
	team, err := t.Lock(ctx, tx, id)
	if err != nil {
		return err
	}
	if _, _, err := visible(ctx, tx, actor, id, Owner); err != nil {
		return err
	}
	return t.delete(ctx, tx, actor, team)
}

type TeamBatch struct {
	IDs    []uuid.UUID `json:"ids" minItems:"1" maxItems:"500"`
	Action string      `json:"action" enum:"delete"`
}
