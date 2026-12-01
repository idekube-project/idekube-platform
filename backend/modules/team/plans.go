package team

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"github.com/google/uuid"
	"golang.org/x/sync/singleflight"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/audit"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/modules/team/store"
)

// BillingManage is the billing administrator's: plans, which team has
// which, and what teams ask for.
const (
	BillingManage   = "billing:manage"
	plansTopic      = "team.plans"
	planCacheTTL    = 30 * time.Second
	planLoadTimeout = 10 * time.Second
)

// plans are the plans there are, by id and by the kind of team they are
// the default of; few, read whole.
type plans struct {
	byID      map[uuid.UUID]*store.TeamPlan
	byDefault map[string]*store.TeamPlan
}

type planCache struct {
	mu    sync.RWMutex
	book  plans
	at    time.Time
	gen   uint64
	valid bool
	group singleflight.Group
	now   func() time.Time
	load  func(context.Context, db.DBTX) ([]store.TeamPlan, error)
}

func (c *planCache) clock() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}

func (t *Teams) invalidatePlans() {
	t.planCache.mu.Lock()
	t.planCache.valid = false
	t.planCache.gen++
	t.planCache.mu.Unlock()
	t.planCache.group.Forget("plans")
}

func (t *Teams) invalidatePlansOnCommit(tx *db.Tx) {
	tx.OnCommit(func(context.Context) { t.invalidatePlans() })
	if t.d != nil && t.d.Bus != nil {
		tx.OnCommit(t.d.Bus.PublishAfter(plansTopic))
	}
}

func buildPlans(rows []store.TeamPlan) plans {
	book := plans{byID: make(map[uuid.UUID]*store.TeamPlan, len(rows)), byDefault: map[string]*store.TeamPlan{}}
	for i := range rows {
		book.byID[rows[i].ID] = &rows[i]
		if rows[i].DefaultFor != nil {
			book.byDefault[*rows[i].DefaultFor] = &rows[i]
		}
	}
	return book
}

func (c *planCache) read(ctx context.Context, q db.DBTX) (plans, error) {
	load := c.load
	if load == nil {
		load = func(ctx context.Context, q db.DBTX) ([]store.TeamPlan, error) {
			return store.New(q).AllPlans(ctx)
		}
	}
	rows, err := load(ctx, q)
	return buildPlans(rows), err
}

// cachedPlans returns the warm in-memory plan snapshot when valid, avoiding
// per-transaction AllPlans queries on paths that do not mutate team_plans.
// On a cold miss it delegates to plans(ctx, q), staying on q if q is an active tx.
func (t *Teams) cachedPlans(ctx context.Context, q db.DBTX) (plans, error) {
	c := &t.planCache
	c.mu.RLock()
	if c.valid && c.clock().Sub(c.at) < planCacheTTL {
		book := c.book
		c.mu.RUnlock()
		return book, nil
	}
	c.mu.RUnlock()
	return t.plans(ctx, q)
}

func (t *Teams) plans(ctx context.Context, q db.DBTX) (plans, error) {
	c := &t.planCache
	// A transaction uses its own connection and never caches uncommitted plans.
	if tx, ok := q.(*db.Tx); ok && tx.Active() {
		return c.read(ctx, tx)
	}
	c.mu.RLock()
	if c.valid && c.clock().Sub(c.at) < planCacheTTL {
		book := c.book
		c.mu.RUnlock()
		return book, nil
	}
	c.mu.RUnlock()

	ch := c.group.DoChan("plans", func() (any, error) {
		c.mu.RLock()
		if c.valid && c.clock().Sub(c.at) < planCacheTTL {
			book := c.book
			c.mu.RUnlock()
			return book, nil
		}
		startGen := c.gen
		c.mu.RUnlock()

		var (
			source  = q
			loadCtx = ctx
			cancel  context.CancelFunc
		)
		if t.d != nil && t.d.Pool != nil {
			source = t.d.Pool
			loadCtx, cancel = context.WithTimeout(context.WithoutCancel(ctx), planLoadTimeout)
			defer cancel()
		}

		book, err := c.read(loadCtx, source)
		if err != nil {
			return nil, err
		}

		c.mu.Lock()
		if c.gen == startGen {
			c.book = book
			c.at = c.clock()
			c.valid = true
		}
		c.mu.Unlock()
		return book, nil
	})

	select {
	case <-ctx.Done():
		return plans{}, ctx.Err()
	case res := <-ch:
		if res.Err != nil {
			return plans{}, res.Err
		}
		return res.Val.(plans), nil
	}
}

// of is a team's plan: the one it was given, or the default of its kind;
// nil when it has none.
func (b plans) of(_ *Teams, given *uuid.UUID, personal bool) *store.TeamPlan {
	if given != nil {
		return b.byID[*given]
	}
	if personal {
		return b.byDefault["personal"]
	}
	return b.byDefault["shared"]
}

type PlanIn struct {
	Name        string `json:"name" minLength:"1" maxLength:"64"`
	Description string `json:"description" required:"false" maxLength:"1024"`
	// Null leaves it to the platform's default for the team's kind.
	Quota           *Quota                 `json:"quota,omitempty" required:"false" doc:"Left out, leaves the quota to the platform's default for the team's kind."`
	CreditPolicy    *Policy                `json:"credit_policy,omitempty" required:"false" doc:"Left out, leaves the credit policy to the platform's default."`
	MaxOwnedTeams   *int                   `json:"max_owned_teams,omitempty" required:"false" nullable:"true" minimum:"0" doc:"Shared teams an account on this plan may own (personal teams); null inherits the default personal plan or platform setting."`
	DefaultFor      string                 `json:"default_for,omitempty" required:"false" enum:"personal,shared," doc:"The kind of team that has it unless given another plan; it takes that place from any other plan."`
	CreditSchedules []PlanCreditScheduleIn `json:"credit_schedules,omitempty" required:"false" doc:"Recurring cron-based credit grant rules granted to teams on this plan."`
}

func (in PlanIn) defaultFor() *string {
	if in.DefaultFor == "" {
		return nil
	}
	return &in.DefaultFor
}

type PlanOut struct {
	ID            uuid.UUID `json:"id"`
	Name          string    `json:"name"`
	Description   string    `json:"description"`
	Quota         *Quota    `json:"quota"`
	CreditPolicy  *Policy   `json:"credit_policy"`
	MaxOwnedTeams *int      `json:"max_owned_teams" nullable:"true" doc:"Shared teams an account on this plan may own (personal teams); null inherits the default personal plan or platform setting."`
	DefaultFor    string    `json:"default_for" enum:"personal,shared," doc:"The kind of team that has it unless given another plan."`
	// Teams given it (permanently or via active temporary override); those that have it only by default are not counted.
	Teams           int64                   `json:"teams" doc:"Teams given it (permanently or via an active temporary override); those that have it as the default of their kind are not counted."`
	CreditSchedules []PlanCreditScheduleOut `json:"credit_schedules" doc:"Recurring cron-based credit grant rules granted to teams on this plan."`
	CreatedAt       time.Time               `json:"created_at"`
}

func planOut(p store.TeamPlan, teams int64, schedules []PlanCreditScheduleOut) (PlanOut, error) {
	if schedules == nil {
		schedules = []PlanCreditScheduleOut{}
	}
	out := PlanOut{
		ID: p.ID, Name: p.Name, Description: p.Description,
		MaxOwnedTeams: toIntPtr(p.MaxOwnedTeams), Teams: teams, CreditSchedules: schedules, CreatedAt: p.CreatedAt,
	}
	if p.DefaultFor != nil {
		out.DefaultFor = *p.DefaultFor
	}
	if set(p.Quota) {
		quota := DefaultQuota()
		if err := json.Unmarshal(p.Quota, &quota); err != nil {
			return out, err
		}
		out.Quota = &quota
	}
	if set(p.CreditPolicy) {
		out.CreditPolicy = &Policy{}
		if err := json.Unmarshal(p.CreditPolicy, out.CreditPolicy); err != nil {
			return out, err
		}
	}
	return out, nil
}

// PlanRef is the plan a team has, as its page shows it.
type PlanRef struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
	// Had as the default of its kind rather than given.
	Default bool `json:"default" doc:"Whether the team has it as the default of its kind rather than given."`
}

// planRefs resolves a team's effective plan, its permanent baseline plan, any
// active temporary plan override, and the effective plan's UUID.
func (t *Teams) planRefs(ctx context.Context, q db.DBTX, team store.Team) (effective, baseline *PlanRef, override *PlanOverrideOut, effPlanID *uuid.UUID, err error) {
	book, err := t.cachedPlans(ctx, q)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	if bp := book.of(t, team.PlanID, team.PersonalUserID != nil); bp != nil {
		baseline = &PlanRef{ID: bp.ID, Name: bp.Name, Default: team.PlanID == nil}
	}
	ov, err := t.activePlanOverride(ctx, q, team.ID)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	if ov != nil && ov.PlanID != nil {
		if ep := book.byID[*ov.PlanID]; ep != nil {
			effective = &PlanRef{ID: ep.ID, Name: ep.Name, Default: false}
			override = planOverrideOut(*ov, ep.Name)
			effPlanID = &ep.ID
			return effective, baseline, override, effPlanID, nil
		}
	}
	effective = baseline
	if baseline != nil {
		id := baseline.ID
		effPlanID = &id
	}
	return effective, baseline, nil, effPlanID, nil
}

func jsonOrNull[T any](v *T) []byte {
	if v == nil {
		return nil
	}
	raw, _ := json.Marshal(v)
	return raw
}

type PlanPath struct {
	PlanID uuid.UUID `path:"plan_id"`
}

func (t *Teams) planRoutes(a *api.API) {
	op := func(method, path, id string) api.Op { return api.Operation(method, path, id, "billing") }

	list := op(http.MethodGet, "/v1/plans", "list_plans")
	list.Description = "The plans teams may have or ask for, including their recurring credit grant schedules."
	api.Register(a, list, api.Authenticated,
		func(ctx context.Context, r *api.Request, _ *struct{}) (*api.Body[[]PlanOut], error) {
			q := store.New(r.Tx)
			rows, err := q.ListPlans(ctx, t.now().UTC())
			if err != nil {
				return nil, err
			}
			allScheds, err := q.ListAllPlanCreditSchedules(ctx)
			if err != nil {
				return nil, err
			}
			byPlan := make(map[uuid.UUID][]PlanCreditScheduleOut, len(rows))
			for _, s := range allScheds {
				if s.TargetPlanID != nil {
					byPlan[*s.TargetPlanID] = append(byPlan[*s.TargetPlanID], planScheduleOut(s))
				}
			}
			out := make([]PlanOut, len(rows))
			for i, row := range rows {
				if out[i], err = planOut(store.TeamPlan{
					ID: row.ID, Name: row.Name, Description: row.Description, Quota: row.Quota,
					CreditPolicy: row.CreditPolicy, DefaultFor: row.DefaultFor,
					MaxOwnedTeams: row.MaxOwnedTeams, CreatedAt: row.CreatedAt,
				}, row.Teams, byPlan[row.ID]); err != nil {
					return nil, err
				}
			}
			return api.Reply(out), nil
		})

	getOp := op(http.MethodGet, "/v1/plans/{plan_id}", "get_plan")
	getOp.Description = "Get one billing plan with its recurring credit grant schedules."
	api.Register(a, getOp, api.Authenticated,
		func(ctx context.Context, r *api.Request, in *PlanPath) (*api.Body[PlanOut], error) {
			q := store.New(r.Tx)
			row, err := q.GetPlan(ctx, in.PlanID)
			if db.IsNotFound(err) {
				return nil, apierr.NotFound("not_found", "plan not found")
			}
			if err != nil {
				return nil, err
			}
			teamsCount, err := q.CountPlanTeams(ctx, store.CountPlanTeamsParams{
				At:     t.now().UTC(),
				PlanID: &row.ID,
			})
			if err != nil {
				return nil, err
			}
			schedRows, err := q.ListPlanCreditSchedules(ctx, &row.ID)
			if err != nil {
				return nil, err
			}
			scheds := make([]PlanCreditScheduleOut, len(schedRows))
			for i, s := range schedRows {
				scheds[i] = planScheduleOut(s)
			}
			out, err := planOut(row, teamsCount, scheds)
			return api.Reply(out), err
		})

	api.Register(a, api.Created(op(http.MethodPost, "/v1/plans", "create_plan")), api.Require(BillingManage),
		func(ctx context.Context, r *api.Request, in *struct{ Body PlanIn }) (*api.Body[PlanOut], error) {
			q := store.New(r.Tx)
			if in.Body.DefaultFor != "" {
				if err := q.ClearDefault(ctx, store.ClearDefaultParams{DefaultFor: in.Body.DefaultFor}); err != nil {
					return nil, err
				}
			}
			row, err := q.CreatePlan(ctx, store.CreatePlanParams{
				Name: in.Body.Name, Description: in.Body.Description,
				Quota: jsonOrNull(in.Body.Quota), CreditPolicy: jsonOrNull(in.Body.CreditPolicy),
				DefaultFor: in.Body.defaultFor(), MaxOwnedTeams: toInt32Ptr(in.Body.MaxOwnedTeams),
			})
			if err != nil {
				return nil, err
			}
			scheds, err := t.syncPlanSchedules(ctx, r.Tx, r.Actor, row.ID, in.Body.CreditSchedules)
			if err != nil {
				return nil, err
			}
			if err := t.d.Audit.Record(ctx, r.Tx, r.Actor, "team.plan_create", row.ID.String(), audit.Detail{
				"name":      row.Name,
				"schedules": len(scheds),
			}); err != nil {
				return nil, err
			}
			t.invalidatePlansOnCommit(r.Tx)
			out, err := planOut(row, 0, scheds)
			return api.Reply(out), err
		})

	update := op(http.MethodPut, "/v1/plans/{plan_id}", "update_plan")
	update.Description = "Change a plan and its recurring credit grant schedules: every team that has it has what it says at once."
	api.Register(a, update, api.Require(BillingManage),
		func(ctx context.Context, r *api.Request, in *struct {
			PlanPath
			Body PlanIn
		},
		) (*api.Body[PlanOut], error) {
			q := store.New(r.Tx)
			if in.Body.DefaultFor != "" {
				if err := q.ClearDefault(ctx, store.ClearDefaultParams{DefaultFor: in.Body.DefaultFor, ID: in.PlanID}); err != nil {
					return nil, err
				}
			}
			row, err := q.UpdatePlan(ctx, store.UpdatePlanParams{
				ID: in.PlanID, Name: in.Body.Name, Description: in.Body.Description,
				Quota: jsonOrNull(in.Body.Quota), CreditPolicy: jsonOrNull(in.Body.CreditPolicy),
				DefaultFor: in.Body.defaultFor(), MaxOwnedTeams: toInt32Ptr(in.Body.MaxOwnedTeams),
			})
			if db.IsNotFound(err) {
				return nil, apierr.NotFound("not_found", "plan not found")
			}
			if err != nil {
				return nil, err
			}
			scheds, err := t.syncPlanSchedules(ctx, r.Tx, r.Actor, row.ID, in.Body.CreditSchedules)
			if err != nil {
				return nil, err
			}
			teamsCount, err := q.CountPlanTeams(ctx, store.CountPlanTeamsParams{
				At:     t.now().UTC(),
				PlanID: &row.ID,
			})
			if err != nil {
				return nil, err
			}
			if err := t.d.Audit.Record(ctx, r.Tx, r.Actor, "team.plan_update", row.ID.String(), audit.Detail{
				"name":      row.Name,
				"schedules": len(scheds),
			}); err != nil {
				return nil, err
			}
			t.invalidatePlansOnCommit(r.Tx)
			out, err := planOut(row, teamsCount, scheds)
			return api.Reply(out), err
		})

	remove := op(http.MethodDelete, "/v1/plans/{plan_id}", "delete_plan")
	remove.Description = "Delete a plan no team was given; its embedded credit schedules are removed with it."
	api.Register(a, remove, api.Require(BillingManage),
		func(ctx context.Context, r *api.Request, in *PlanPath) (*struct{}, error) {
			q := store.New(r.Tx)
			plan, err := q.LockPlanForUpdate(ctx, in.PlanID)
			if db.IsNotFound(err) {
				return nil, apierr.NotFound("not_found", "plan not found")
			}
			if err != nil {
				return nil, err
			}
			activeOverrides, err := q.CountActivePlanOverridesForPlan(ctx, store.CountActivePlanOverridesForPlanParams{
				PlanID: &in.PlanID,
				At:     t.now().UTC(),
			})
			if err != nil {
				return nil, err
			}
			if activeOverrides > 0 {
				return nil, apierr.Conflict("plan_in_use", "teams were given this plan: give them another first")
			}
			if _, err := q.DeletePlan(ctx, in.PlanID); err != nil {
				return nil, err
			}
			if err := t.d.Audit.Record(ctx, r.Tx, r.Actor, "team.plan_delete", in.PlanID.String(), audit.Detail{"name": plan.Name}); err != nil {
				return nil, err
			}
			t.invalidatePlansOnCommit(r.Tx)
			return nil, nil
		})

	assign := op(http.MethodPut, "/v1/teams/{team_id}/plan", "set_team_plan")
	assign.Description = "Give a team a plan permanently (or with null the default plan of its kind), or temporarily with expires_in / expires_at to revert automatically to its baseline plan."
	api.Register(a, assign, api.Require(BillingManage),
		func(ctx context.Context, r *api.Request, in *struct {
			TeamPath
			Body struct {
				PlanID *uuid.UUID `json:"plan_id" nullable:"true"`
				Note   string     `json:"note" required:"false" maxLength:"512"`
				ExpirySpec
			}
		},
		) (*api.Body[TeamDetail], error) {
			team, err := t.Lock(ctx, r.Tx, in.TeamID)
			if err != nil {
				return nil, err
			}
			if !in.Body.IsZero() {
				if in.Body.PlanID == nil {
					return nil, apierr.Invalid("plan_id: a temporary plan assignment must name a plan")
				}
				exp, err := in.Body.ResolveRequired(t.now())
				if err != nil {
					return nil, err
				}
				row, err := t.setPlanOverride(ctx, r.Tx, r.Actor, team, *in.Body.PlanID, in.Body.Note, exp, nil)
				if err != nil {
					return nil, err
				}
				if err := t.d.Audit.Record(audit.WithTeam(ctx, team.ID), r.Tx, r.Actor, "team.plan_override_set", team.ID.String(), audit.Detail{
					"name":        team.Name,
					"plan":        row.PlanID,
					"plan_name":   row.PlanName,
					"override_id": row.ID.String(),
					"expires_at":  row.ExpiresAt.UTC().Format(time.RFC3339),
					"note":        row.Note,
				}); err != nil {
					return nil, err
				}
				return t.detail(ctx, r.Tx, r.Actor, team)
			}
			if err := t.setPlan(ctx, r.Tx, team.ID, in.Body.PlanID); err != nil {
				return nil, err
			}
			if _, err := t.revokeActivePlanOverride(ctx, r.Tx, r.Actor, team.ID); err != nil {
				return nil, err
			}
			if err := t.d.Audit.Record(audit.WithTeam(ctx, team.ID), r.Tx, r.Actor, "team.plan_assign", team.ID.String(),
				audit.Detail{"name": team.Name, "plan": in.Body.PlanID}); err != nil {
				return nil, err
			}
			team.PlanID = in.Body.PlanID
			return t.detail(ctx, r.Tx, r.Actor, team)
		})
}

// setPlan gives a team a baseline plan, or the default of its kind with nil.
// Locks the plan FOR SHARE so concurrent DeletePlan serializes cleanly.
func (t *Teams) setPlan(ctx context.Context, tx *db.Tx, team uuid.UUID, plan *uuid.UUID) error {
	q := store.New(tx)
	if plan != nil {
		if _, err := q.LockPlanForShare(ctx, *plan); db.IsNotFound(err) {
			return apierr.NotFound("plan_not_found", "plan not found")
		} else if err != nil {
			return err
		}
	}
	return q.SetTeamPlan(ctx, store.SetTeamPlanParams{ID: team, PlanID: plan})
}
