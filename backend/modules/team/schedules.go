package team

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/google/uuid"
	"github.com/robfig/cron/v3"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/audit"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	"github.com/idekube-project/idekube-platform/backend/core/text"
	"github.com/idekube-project/idekube-platform/backend/modules/team/store"
)

const (
	creditSchedulesJob    = "team.credit_schedules"
	creditScheduleRunJob  = "team.credit_schedule_run"
	scheduleDispatchBatch = 100
	maxScheduleError      = 1000
)

var cronParser = cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor)

// parseCron validates a standard 5-field cron expression (or standard descriptor
// such as @hourly, @daily, @weekly, @monthly, @yearly), rejecting @every intervals.
func parseCron(expr string) (cron.Schedule, error) {
	trimmed := strings.TrimSpace(expr)
	if trimmed == "" {
		return nil, apierr.Invalid("cron_expr: must not be empty")
	}
	if strings.HasPrefix(strings.ToLower(trimmed), "@every") {
		return nil, apierr.Invalid("cron_expr: @every is not supported; use a 5-field cron expression or @hourly/@daily/@weekly/@monthly/@yearly")
	}
	sched, err := cronParser.Parse(trimmed)
	if err != nil {
		return nil, apierr.Invalid("cron_expr: %s", err.Error())
	}
	return sched, nil
}

func loadScheduleTimezone(tz string) (string, *time.Location, error) {
	name := cmp.Or(strings.TrimSpace(tz), "UTC")
	loc, err := time.LoadLocation(name)
	if err != nil {
		return "", nil, apierr.Invalid("timezone: invalid IANA time zone %q", tz)
	}
	return name, loc, nil
}

func nextCronRuns(sched cron.Schedule, loc *time.Location, after time.Time, count int) []time.Time {
	runs := make([]time.Time, 0, count)
	cursor := after.In(loc)
	for len(runs) < count {
		next := sched.Next(cursor)
		if next.IsZero() {
			break
		}
		runs = append(runs, next.UTC())
		cursor = next
	}
	return runs
}

// CreditScheduleIn defines a recurring cron-based credit grant rule.
type CreditScheduleIn struct {
	Name         string     `json:"name" minLength:"1" maxLength:"128"`
	Description  string     `json:"description" required:"false" maxLength:"1024"`
	Enabled      *bool      `json:"enabled,omitempty" required:"false" default:"true"`
	TargetKind   string     `json:"target_kind" enum:"team,plan,all_personal,all_shared,all_teams" doc:"Which teams receive credits on each run."`
	TargetTeamID *uuid.UUID `json:"target_team_id,omitempty" required:"false" nullable:"true" doc:"Required when target_kind is team."`
	TargetPlanID *uuid.UUID `json:"target_plan_id,omitempty" required:"false" nullable:"true" doc:"Required when target_kind is plan."`
	CronExpr     string     `json:"cron_expr" minLength:"1" maxLength:"128" doc:"Standard 5-field cron expression (minute hour day-of-month month day-of-week) or descriptor (@daily, @weekly, @monthly)."`
	Timezone     string     `json:"timezone" required:"false" maxLength:"64" default:"UTC" doc:"IANA time zone used to evaluate cron_expr, e.g. UTC or Asia/Shanghai."`
	Credits      float64    `json:"credits" minimum:"0.001" doc:"Positive credits granted to each matching team on every run."`
	ValiditySpec string     `json:"validity_spec,omitempty" required:"false" maxLength:"32" doc:"Optional relative expiration duration for each granted lot (e.g. 24h, 7d, 30d, 1m, 90d, 1y); empty grants permanent credits."`
	Note         string     `json:"note" required:"false" maxLength:"512" doc:"Ledger note recorded on each grant; defaults to the schedule name."`
}

// CreditScheduleOut describes a configured recurring credit grant schedule.
type CreditScheduleOut struct {
	ID               uuid.UUID  `json:"id"`
	Name             string     `json:"name"`
	Description      string     `json:"description"`
	Enabled          bool       `json:"enabled"`
	TargetKind       string     `json:"target_kind" enum:"team,plan,all_personal,all_shared,all_teams"`
	TargetTeamID     *uuid.UUID `json:"target_team_id" nullable:"true"`
	TargetTeamName   *string    `json:"target_team_name" nullable:"true"`
	TargetPlanID     *uuid.UUID `json:"target_plan_id" nullable:"true"`
	TargetPlanName   *string    `json:"target_plan_name" nullable:"true"`
	CronExpr         string     `json:"cron_expr"`
	Timezone         string     `json:"timezone"`
	Credits          float64    `json:"credits"`
	ValiditySpec     string     `json:"validity_spec"`
	Note             string     `json:"note"`
	NextRunAt        *time.Time `json:"next_run_at" nullable:"true"`
	LastSlotAt       *time.Time `json:"last_slot_at" nullable:"true"`
	LastRunAt        *time.Time `json:"last_run_at" nullable:"true"`
	LastGrantedTeams int32      `json:"last_granted_teams"`
	LastError        string     `json:"last_error"`
	CreatedByName    string     `json:"created_by_name"`
	CreatedAt        time.Time  `json:"created_at"`
	UpdatedAt        time.Time  `json:"updated_at"`
}

// CreditSchedulePreview previews upcoming firing times of a cron expression.
type CreditSchedulePreview struct {
	CronExpr string      `json:"cron_expr"`
	Timezone string      `json:"timezone"`
	NextRuns []time.Time `json:"next_runs"`
}

type SchedulePath struct {
	ScheduleID uuid.UUID `path:"schedule_id"`
}

func scheduleOut(s store.CreditSchedule, teamName, planName *string) CreditScheduleOut {
	return CreditScheduleOut{
		ID:               s.ID,
		Name:             s.Name,
		Description:      s.Description,
		Enabled:          s.Enabled,
		TargetKind:       s.TargetKind,
		TargetTeamID:     s.TargetTeamID,
		TargetTeamName:   teamName,
		TargetPlanID:     s.TargetPlanID,
		TargetPlanName:   planName,
		CronExpr:         s.CronExpr,
		Timezone:         s.Timezone,
		Credits:          credits(s.Credits),
		ValiditySpec:     s.ValiditySpec,
		Note:             s.Note,
		NextRunAt:        s.NextRunAt,
		LastSlotAt:       s.LastSlotAt,
		LastRunAt:        s.LastRunAt,
		LastGrantedTeams: s.LastGrantedTeams,
		LastError:        s.LastError,
		CreatedByName:    s.CreatedName,
		CreatedAt:        s.CreatedAt,
		UpdatedAt:        s.UpdatedAt,
	}
}

func scheduleOutFromGet(row store.GetCreditScheduleRow) CreditScheduleOut {
	return scheduleOut(store.CreditSchedule{
		ID: row.ID, Name: row.Name, Description: row.Description, Enabled: row.Enabled,
		TargetKind: row.TargetKind, TargetTeamID: row.TargetTeamID, TargetPlanID: row.TargetPlanID,
		CronExpr: row.CronExpr, Timezone: row.Timezone, Credits: row.Credits, ValiditySpec: row.ValiditySpec,
		Note: row.Note, NextRunAt: row.NextRunAt, LastSlotAt: row.LastSlotAt, LastRunAt: row.LastRunAt,
		LastGrantedTeams: row.LastGrantedTeams, LastError: row.LastError, CreatedBy: row.CreatedBy,
		CreatedName: row.CreatedName, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
	}, row.TargetTeamName, row.TargetPlanName)
}

func scheduleOutFromList(row store.ListCreditSchedulesRow) CreditScheduleOut {
	return scheduleOut(store.CreditSchedule{
		ID: row.ID, Name: row.Name, Description: row.Description, Enabled: row.Enabled,
		TargetKind: row.TargetKind, TargetTeamID: row.TargetTeamID, TargetPlanID: row.TargetPlanID,
		CronExpr: row.CronExpr, Timezone: row.Timezone, Credits: row.Credits, ValiditySpec: row.ValiditySpec,
		Note: row.Note, NextRunAt: row.NextRunAt, LastSlotAt: row.LastSlotAt, LastRunAt: row.LastRunAt,
		LastGrantedTeams: row.LastGrantedTeams, LastError: row.LastError, CreatedBy: row.CreatedBy,
		CreatedName: row.CreatedName, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
	}, row.TargetTeamName, row.TargetPlanName)
}

type validatedSchedule struct {
	enabled      bool
	cronExpr     string
	timezone     string
	credits      int64
	validitySpec string
	nextRunAt    *time.Time
	targetTeamID *uuid.UUID
	targetPlanID *uuid.UUID
}

func (t *Teams) validateSchedule(ctx context.Context, tx *db.Tx, in CreditScheduleIn) (validatedSchedule, error) {
	if strings.TrimSpace(in.Name) == "" {
		return validatedSchedule{}, apierr.Invalid("name: must not be empty")
	}
	amount := millis(in.Credits)
	if amount <= 0 {
		return validatedSchedule{}, apierr.Invalid("credits: must be greater than zero")
	}
	sched, err := parseCron(in.CronExpr)
	if err != nil {
		return validatedSchedule{}, err
	}
	tzName, loc, err := loadScheduleTimezone(in.Timezone)
	if err != nil {
		return validatedSchedule{}, err
	}
	validitySpec, err := NormalizeValiditySpec(in.ValiditySpec)
	if err != nil {
		return validatedSchedule{}, err
	}
	q := store.New(tx)
	var teamID, planID *uuid.UUID
	switch in.TargetKind {
	case "team":
		if in.TargetTeamID == nil || in.TargetPlanID != nil {
			return validatedSchedule{}, apierr.Invalid("target_team_id: required when target_kind is team, and target_plan_id must be omitted")
		}
		row, err := q.GetTeam(ctx, *in.TargetTeamID)
		if db.IsNotFound(err) || err == nil && row.Status != "active" {
			return validatedSchedule{}, notFound()
		}
		if err != nil {
			return validatedSchedule{}, err
		}
		teamID = in.TargetTeamID
	case "plan":
		if in.TargetPlanID == nil || in.TargetTeamID != nil {
			return validatedSchedule{}, apierr.Invalid("target_plan_id: required when target_kind is plan, and target_team_id must be omitted")
		}
		if _, err := q.GetPlan(ctx, *in.TargetPlanID); db.IsNotFound(err) {
			return validatedSchedule{}, apierr.NotFound("plan_not_found", "plan not found")
		} else if err != nil {
			return validatedSchedule{}, err
		}
		planID = in.TargetPlanID
	case "all_personal", "all_shared", "all_teams":
		if in.TargetTeamID != nil || in.TargetPlanID != nil {
			return validatedSchedule{}, apierr.Invalid("target_team_id and target_plan_id must be omitted for target_kind %q", in.TargetKind)
		}
	default:
		return validatedSchedule{}, apierr.Invalid("target_kind: invalid target kind %q", in.TargetKind)
	}
	enabled := in.Enabled == nil || *in.Enabled
	var nextRunAt *time.Time
	if enabled {
		next := sched.Next(t.now().In(loc)).UTC()
		if !next.IsZero() {
			nextRunAt = &next
		}
	}
	return validatedSchedule{
		enabled:      enabled,
		cronExpr:     strings.TrimSpace(in.CronExpr),
		timezone:     tzName,
		credits:      amount,
		validitySpec: validitySpec,
		nextRunAt:    nextRunAt,
		targetTeamID: teamID,
		targetPlanID: planID,
	}, nil
}

func (t *Teams) scheduleRoutes(a *api.API) {
	op := func(method, path, id string) api.Op { return api.Operation(method, path, id, "billing") }
	readAccess := api.RequireAny(BillingRead, BillingCredit, BillingManage)

	listOp := op(http.MethodGet, "/v1/billing/schedules", "list_credit_schedules")
	listOp.Description = "List recurring cron-scheduled credit grant rules."
	api.Register(a, listOp, readAccess,
		func(ctx context.Context, r *api.Request, _ *struct{}) (*api.Body[[]CreditScheduleOut], error) {
			rows, err := store.New(r.Tx).ListCreditSchedules(ctx)
			if err != nil {
				return nil, err
			}
			out := make([]CreditScheduleOut, len(rows))
			for i, row := range rows {
				out[i] = scheduleOutFromList(row)
			}
			return api.Reply(out), nil
		})

	previewOp := op(http.MethodGet, "/v1/billing/schedules/preview", "preview_credit_schedule")
	previewOp.Description = "Validate a 5-field cron expression and preview its upcoming run times in the chosen IANA time zone."
	api.Register(a, previewOp, readAccess,
		func(_ context.Context, _ *api.Request, in *struct {
			Cron     string `query:"cron" required:"true" doc:"5-field cron expression or descriptor (@hourly, @daily, @weekly, @monthly)."`
			Timezone string `query:"timezone" default:"UTC" doc:"IANA time zone, e.g. UTC or Asia/Shanghai."`
			Count    int    `query:"count" default:"5" minimum:"1" maximum:"20"`
		},
		) (*api.Body[CreditSchedulePreview], error) {
			sched, err := parseCron(in.Cron)
			if err != nil {
				return nil, err
			}
			tzName, loc, err := loadScheduleTimezone(in.Timezone)
			if err != nil {
				return nil, err
			}
			runs := nextCronRuns(sched, loc, t.now(), in.Count)
			return api.Reply(CreditSchedulePreview{
				CronExpr: strings.TrimSpace(in.Cron),
				Timezone: tzName,
				NextRuns: runs,
			}), nil
		})

	createOp := api.Created(op(http.MethodPost, "/v1/billing/schedules", "create_credit_schedule"))
	createOp.Description = "Create a recurring cron-scheduled credit grant rule."
	api.Register(a, createOp, api.Require(BillingCredit),
		func(ctx context.Context, r *api.Request, in *struct{ Body CreditScheduleIn }) (*api.Body[CreditScheduleOut], error) {
			v, err := t.validateSchedule(ctx, r.Tx, in.Body)
			if err != nil {
				return nil, err
			}
			q := store.New(r.Tx)
			created, err := q.CreateCreditSchedule(ctx, store.CreateCreditScheduleParams{
				Name:         strings.TrimSpace(in.Body.Name),
				Description:  in.Body.Description,
				Enabled:      v.enabled,
				TargetKind:   in.Body.TargetKind,
				TargetTeamID: v.targetTeamID,
				TargetPlanID: v.targetPlanID,
				CronExpr:     v.cronExpr,
				Timezone:     v.timezone,
				Credits:      v.credits,
				ValiditySpec: v.validitySpec,
				Note:         in.Body.Note,
				NextRunAt:    v.nextRunAt,
				CreatedBy:    &r.Actor.ID,
				CreatedName:  r.Actor.Username,
			})
			if err != nil {
				return nil, err
			}
			if err := t.d.Audit.Record(ctx, r.Tx, r.Actor, "team.credit_schedule_create", created.ID.String(), audit.Detail{
				"name":          created.Name,
				"target_kind":   created.TargetKind,
				"cron_expr":     created.CronExpr,
				"timezone":      created.Timezone,
				"credits":       credits(created.Credits),
				"validity_spec": created.ValiditySpec,
				"enabled":       created.Enabled,
			}); err != nil {
				return nil, err
			}
			row, err := q.GetCreditSchedule(ctx, created.ID)
			if err != nil {
				return nil, err
			}
			return api.Reply(scheduleOutFromGet(row)), nil
		})

	getOp := op(http.MethodGet, "/v1/billing/schedules/{schedule_id}", "get_credit_schedule")
	getOp.Description = "Get one recurring credit grant schedule."
	api.Register(a, getOp, readAccess,
		func(ctx context.Context, r *api.Request, in *SchedulePath) (*api.Body[CreditScheduleOut], error) {
			row, err := store.New(r.Tx).GetCreditSchedule(ctx, in.ScheduleID)
			if db.IsNotFound(err) {
				return nil, apierr.NotFound("not_found", "credit schedule not found")
			}
			if err != nil {
				return nil, err
			}
			return api.Reply(scheduleOutFromGet(row)), nil
		})

	updateOp := op(http.MethodPut, "/v1/billing/schedules/{schedule_id}", "update_credit_schedule")
	updateOp.Description = "Update a recurring credit grant schedule."
	api.Register(a, updateOp, api.Require(BillingCredit),
		func(ctx context.Context, r *api.Request, in *struct {
			SchedulePath
			Body CreditScheduleIn
		},
		) (*api.Body[CreditScheduleOut], error) {
			v, err := t.validateSchedule(ctx, r.Tx, in.Body)
			if err != nil {
				return nil, err
			}
			q := store.New(r.Tx)
			updated, err := q.UpdateCreditSchedule(ctx, store.UpdateCreditScheduleParams{
				ID:           in.ScheduleID,
				Name:         strings.TrimSpace(in.Body.Name),
				Description:  in.Body.Description,
				Enabled:      v.enabled,
				TargetKind:   in.Body.TargetKind,
				TargetTeamID: v.targetTeamID,
				TargetPlanID: v.targetPlanID,
				CronExpr:     v.cronExpr,
				Timezone:     v.timezone,
				Credits:      v.credits,
				ValiditySpec: v.validitySpec,
				Note:         in.Body.Note,
				NextRunAt:    v.nextRunAt,
			})
			if db.IsNotFound(err) {
				return nil, apierr.NotFound("not_found", "credit schedule not found")
			}
			if err != nil {
				return nil, err
			}
			if err := t.d.Audit.Record(ctx, r.Tx, r.Actor, "team.credit_schedule_update", updated.ID.String(), audit.Detail{
				"name":          updated.Name,
				"target_kind":   updated.TargetKind,
				"cron_expr":     updated.CronExpr,
				"timezone":      updated.Timezone,
				"credits":       credits(updated.Credits),
				"validity_spec": updated.ValiditySpec,
				"enabled":       updated.Enabled,
			}); err != nil {
				return nil, err
			}
			row, err := q.GetCreditSchedule(ctx, updated.ID)
			if err != nil {
				return nil, err
			}
			return api.Reply(scheduleOutFromGet(row)), nil
		})

	deleteOp := op(http.MethodDelete, "/v1/billing/schedules/{schedule_id}", "delete_credit_schedule")
	deleteOp.Description = "Delete a recurring credit grant schedule."
	api.Register(a, deleteOp, api.Require(BillingCredit),
		func(ctx context.Context, r *api.Request, in *SchedulePath) (*struct{}, error) {
			q := store.New(r.Tx)
			existing, err := q.GetCreditSchedule(ctx, in.ScheduleID)
			if db.IsNotFound(err) {
				return nil, apierr.NotFound("not_found", "credit schedule not found")
			}
			if err != nil {
				return nil, err
			}
			if _, err := q.DeleteCreditSchedule(ctx, in.ScheduleID); err != nil {
				return nil, err
			}
			return nil, t.d.Audit.Record(ctx, r.Tx, r.Actor, "team.credit_schedule_delete", in.ScheduleID.String(), audit.Detail{
				"name": existing.Name,
			})
		})
}

type creditScheduleRunPayload struct {
	ScheduleID uuid.UUID `json:"schedule_id"`
	SlotAt     time.Time `json:"slot_at"`
	// GrantAt is the effective grant timestamp (max(slot_at, dispatch_time)) so
	// recovery after downtime does not mint already-expired or backdated lots.
	GrantAt time.Time `json:"grant_at,omitzero"`
}

// DispatchCreditSchedules claims due enabled credit schedules across replicas,
// advances each schedule's next_run_at past now (without backfilling stale
// slots after an outage), and enqueues an idempotent per-slot run job in the
// same transaction.
func (t *Teams) DispatchCreditSchedules(ctx context.Context, job *jobs.Job) error {
	now := t.now().UTC()
	dispatched := 0
	for {
		n, err := t.dispatchCreditScheduleBatch(ctx, now)
		dispatched += n
		if job != nil {
			job.Result = map[string]int{"dispatched": dispatched}
		}
		if err != nil || n < scheduleDispatchBatch {
			return err
		}
	}
}

func (t *Teams) dispatchCreditScheduleBatch(ctx context.Context, now time.Time) (int, error) {
	dispatched := 0
	err := db.In(ctx, t.d.Pool, func(tx *db.Tx) error {
		q := store.New(tx)
		due, err := q.ClaimDueCreditSchedules(ctx, store.ClaimDueCreditSchedulesParams{
			At:  now,
			Lim: scheduleDispatchBatch,
		})
		if err != nil {
			return err
		}
		for _, s := range due {
			slot := now
			if s.NextRunAt != nil {
				slot = s.NextRunAt.UTC()
			}
			parsed, parseErr := parseCron(s.CronExpr)
			_, loc, tzErr := loadScheduleTimezone(s.Timezone)
			if parseErr != nil || tzErr != nil {
				errMsg := ""
				if parseErr != nil {
					errMsg = parseErr.Error()
				} else {
					errMsg = tzErr.Error()
				}
				if err := q.AdvanceCreditSchedule(ctx, store.AdvanceCreditScheduleParams{
					ID:        s.ID,
					NextRunAt: nil,
					LastError: text.Clip(errMsg, maxScheduleError),
				}); err != nil {
					return err
				}
				continue
			}
			// Advance past max(slot, now) so downtime never backfills stale grants.
			base := now
			if slot.After(base) {
				base = slot
			}
			var nextPtr *time.Time
			if next := parsed.Next(base.In(loc)).UTC(); !next.IsZero() {
				nextPtr = &next
			}
			key := fmt.Sprintf("credit_schedule:%s:%d", s.ID, slot.Unix())
			if _, err := t.d.Jobs.Enqueue(ctx, tx, creditScheduleRunJob, creditScheduleRunPayload{
				ScheduleID: s.ID,
				SlotAt:     slot,
				GrantAt:    base,
			}, jobs.Options{Key: key}); err != nil {
				return err
			}
			if err := q.AdvanceCreditSchedule(ctx, store.AdvanceCreditScheduleParams{
				ID:         s.ID,
				NextRunAt:  nextPtr,
				LastSlotAt: &slot,
				LastError:  "",
			}); err != nil {
				return err
			}
			dispatched++
		}
		return nil
	})
	return dispatched, err
}

// RunCreditSchedule executes one scheduled firing slot across all matching
// active teams. Every grant carries the deterministic ledger key
// "sched:<schedule_id>:<slot_unix>" under a unique constraint, so retries or
// partial crashes never double-credit any team.
func (t *Teams) RunCreditSchedule(ctx context.Context, job *jobs.Job) error {
	payload, err := jobs.Decode[creditScheduleRunPayload](job)
	if err != nil {
		return err
	}
	if payload.ScheduleID == uuid.Nil || payload.SlotAt.IsZero() {
		return apierr.Permanent(apierr.Invalid("invalid credit schedule run payload"))
	}
	row, err := store.New(t.d.Pool).GetCreditSchedule(ctx, payload.ScheduleID)
	if db.IsNotFound(err) {
		job.Result = map[string]any{"skipped": "schedule deleted"}
		return nil
	}
	if err != nil {
		return err
	}
	slot := payload.SlotAt.UTC()
	grantAt := payload.GrantAt.UTC()
	if grantAt.IsZero() {
		grantAt = slot
	}
	var expiresAt *time.Time
	if strings.TrimSpace(row.ValiditySpec) != "" {
		d, err := ParseRelativeDuration(row.ValiditySpec)
		if err != nil {
			t.recordScheduleError(ctx, row.ID, err)
			return apierr.Permanent(err)
		}
		exp := d.AddTo(grantAt)
		expiresAt = &exp
	}
	ledgerKey := fmt.Sprintf("sched:%s:%d", row.ID, slot.Unix())
	note := cmp.Or(strings.TrimSpace(row.Note), row.Name)

	granted, err := t.applyCreditSchedule(ctx, row, grantAt, expiresAt, ledgerKey, note)
	if err != nil {
		t.recordScheduleError(ctx, row.ID, err)
		return err
	}
	now := t.now().UTC()
	if err := store.New(t.d.Pool).RecordCreditScheduleRun(ctx, store.RecordCreditScheduleRunParams{
		ID:               row.ID,
		LastRunAt:        now,
		LastGrantedTeams: int32(granted),
		LastError:        "",
	}); err != nil {
		return err
	}
	job.Result = map[string]any{
		"schedule_id": row.ID.String(),
		"slot_at":     slot.Format(time.RFC3339),
		"granted":     granted,
	}
	return nil
}

func (t *Teams) recordScheduleError(ctx context.Context, id uuid.UUID, runErr error) {
	recCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_ = store.New(t.d.Pool).RecordCreditScheduleError(recCtx, store.RecordCreditScheduleErrorParams{
		ID:        id,
		LastError: text.Clip(runErr.Error(), maxScheduleError),
	})
}

func (t *Teams) applyCreditSchedule(ctx context.Context, row store.GetCreditScheduleRow,
	slot time.Time, expiresAt *time.Time, ledgerKey, note string,
) (int, error) {
	if row.TargetKind == "team" {
		if row.TargetTeamID == nil {
			return 0, nil
		}
		n, err := t.grantScheduledTeam(ctx, *row.TargetTeamID, row.Credits, slot, expiresAt, ledgerKey, note)
		return int(n), err
	}
	granted := 0
	after := uuid.Nil
	for {
		ids, err := t.matchingScheduleTeams(ctx, row, after)
		if err != nil {
			return granted, err
		}
		if len(ids) == 0 {
			break
		}
		for _, teamID := range ids {
			n, err := t.grantScheduledTeam(ctx, teamID, row.Credits, slot, expiresAt, ledgerKey, note)
			if err != nil {
				return granted, err
			}
			granted += int(n)
		}
		if len(ids) < pageSize {
			break
		}
		after = ids[len(ids)-1]
	}
	return granted, nil
}

func (t *Teams) matchingScheduleTeams(ctx context.Context, row store.GetCreditScheduleRow, after uuid.UUID) ([]uuid.UUID, error) {
	q := store.New(t.d.Pool)
	switch row.TargetKind {
	case "plan":
		if row.TargetPlanID == nil {
			return nil, nil
		}
		return q.ActiveTeamIDsByPlanAfter(ctx, store.ActiveTeamIDsByPlanAfterParams{
			PlanID: *row.TargetPlanID,
			After:  after,
			Lim:    pageSize,
		})
	case "all_personal", "all_shared", "all_teams":
		return q.ActiveTeamIDsByKindAfter(ctx, store.ActiveTeamIDsByKindAfterParams{
			Kind:  row.TargetKind,
			After: after,
			Lim:   pageSize,
		})
	default:
		return nil, nil
	}
}

func (t *Teams) grantScheduledTeam(ctx context.Context, teamID uuid.UUID, amountMillis int64,
	slot time.Time, expiresAt *time.Time, ledgerKey, note string,
) (int64, error) {
	var added int64
	now := t.now().UTC()
	err := db.In(ctx, t.d.Pool, func(tx *db.Tx) error {
		locked, err := t.Lock(ctx, tx, teamID)
		if apierr.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if _, err := t.expireTeam(ctx, tx, locked.ID, now); err != nil {
			return err
		}
		q := store.New(tx)
		remaining := int64(0)
		if expiresAt != nil {
			bal, err := q.Balance(ctx, locked.ID)
			if err != nil {
				return err
			}
			remaining = max(0, amountMillis+min(0, bal))
		}
		n, err := q.AddCredit(ctx, store.AddCreditParams{
			TeamID:    locked.ID,
			At:        slot,
			Kind:      "allowance",
			Amount:    amountMillis,
			Key:       &ledgerKey,
			Note:      note,
			ActorName: "system",
			ExpiresAt: expiresAt,
			Remaining: remaining,
		})
		added = n
		return err
	})
	return added, err
}
