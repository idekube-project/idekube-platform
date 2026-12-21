package team

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/google/uuid"
	"github.com/robfig/cron/v3"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	"github.com/idekube-project/idekube-platform/backend/core/text"
	"github.com/idekube-project/idekube-platform/backend/modules/team/store"
)

const (
	creditSchedulesJob    = "team.credit_schedules"
	creditScheduleRunJob  = "team.credit_schedule_run"
	scheduleDispatchBatch = 100
	scheduleGrantChunk    = 100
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

// PlanCreditScheduleIn defines one recurring cron credit grant rule owned by a plan.
type PlanCreditScheduleIn struct {
	ID           *uuid.UUID `json:"id,omitempty" required:"false" nullable:"true" doc:"Existing schedule ID to update in place (preserving run state); omit to create a new rule."`
	Name         string     `json:"name" minLength:"1" maxLength:"128"`
	Description  string     `json:"description" required:"false" maxLength:"1024"`
	Enabled      *bool      `json:"enabled,omitempty" required:"false" default:"true"`
	CronExpr     string     `json:"cron_expr" minLength:"1" maxLength:"128" doc:"Standard 5-field cron expression (minute hour day-of-month month day-of-week) or descriptor (@daily, @weekly, @monthly)."`
	Timezone     string     `json:"timezone" required:"false" maxLength:"64" default:"UTC" doc:"IANA time zone used to evaluate cron_expr, e.g. UTC or Asia/Shanghai."`
	Credits      float64    `json:"credits" minimum:"0.001" doc:"Positive credits granted to each matching team on every run."`
	ValiditySpec string     `json:"validity_spec,omitempty" required:"false" maxLength:"32" doc:"Optional relative expiration duration for each granted lot (e.g. 24h, 7d, 30d, 1m, 90d, 1y); empty grants permanent credits."`
	Note         string     `json:"note" required:"false" maxLength:"512" doc:"Ledger note recorded on each grant; defaults to the schedule name."`
}

// PlanCreditScheduleOut describes a configured recurring credit grant schedule owned by a plan.
type PlanCreditScheduleOut struct {
	ID               uuid.UUID  `json:"id"`
	Name             string     `json:"name"`
	Description      string     `json:"description"`
	Enabled          bool       `json:"enabled"`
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
	CreatedAt        time.Time  `json:"created_at"`
	UpdatedAt        time.Time  `json:"updated_at"`
}

// CreditSchedulePreview previews upcoming firing times of a cron expression.
type CreditSchedulePreview struct {
	CronExpr string      `json:"cron_expr"`
	Timezone string      `json:"timezone"`
	NextRuns []time.Time `json:"next_runs"`
}

func planScheduleOut(s store.CreditSchedule) PlanCreditScheduleOut {
	return PlanCreditScheduleOut{
		ID:               s.ID,
		Name:             s.Name,
		Description:      s.Description,
		Enabled:          s.Enabled,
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
		CreatedAt:        s.CreatedAt,
		UpdatedAt:        s.UpdatedAt,
	}
}

type validatedPlanSchedule struct {
	name         string
	description  string
	enabled      bool
	cronExpr     string
	timezone     string
	loc          *time.Location
	sched        cron.Schedule
	credits      int64
	validitySpec string
	note         string
}

func validatePlanSchedule(in PlanCreditScheduleIn) (validatedPlanSchedule, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return validatedPlanSchedule{}, apierr.Invalid("credit_schedules.name: must not be empty")
	}
	amount := millis(in.Credits)
	if amount <= 0 {
		return validatedPlanSchedule{}, apierr.Invalid("credit_schedules.credits: must be greater than zero")
	}
	sched, err := parseCron(in.CronExpr)
	if err != nil {
		return validatedPlanSchedule{}, err
	}
	tzName, loc, err := loadScheduleTimezone(in.Timezone)
	if err != nil {
		return validatedPlanSchedule{}, err
	}
	validitySpec, err := NormalizeValiditySpec(in.ValiditySpec)
	if err != nil {
		return validatedPlanSchedule{}, err
	}
	enabled := in.Enabled == nil || *in.Enabled
	return validatedPlanSchedule{
		name:         name,
		description:  in.Description,
		enabled:      enabled,
		cronExpr:     strings.TrimSpace(in.CronExpr),
		timezone:     tzName,
		loc:          loc,
		sched:        sched,
		credits:      amount,
		validitySpec: validitySpec,
		note:         in.Note,
	}, nil
}

// syncPlanSchedules reconciles a plan's cron credit grant schedules atomically
// inside tx. Existing schedules matched by ID keep their identity and run state
// (next_run_at, last_slot_at, last_run_at, last_granted_teams) whenever their
// cadence (cron_expr, timezone, enabled) did not change.
func (t *Teams) syncPlanSchedules(ctx context.Context, tx *db.Tx, actor *authz.Principal, planID uuid.UUID, inputs []PlanCreditScheduleIn) ([]PlanCreditScheduleOut, error) {
	q := store.New(tx)
	existing, err := q.ListPlanCreditSchedulesForUpdate(ctx, &planID)
	if err != nil {
		return nil, err
	}
	byID := make(map[uuid.UUID]store.CreditSchedule, len(existing))
	for _, s := range existing {
		byID[s.ID] = s
	}

	now := t.now().UTC()
	var actorID *uuid.UUID
	actorName := "system"
	if actor != nil {
		actorID = &actor.ID
		actorName = actor.Username
	}

	seen := make(map[uuid.UUID]struct{}, len(inputs))
	kept := make([]uuid.UUID, 0, len(inputs))
	out := make([]PlanCreditScheduleOut, 0, len(inputs))

	for _, in := range inputs {
		v, err := validatePlanSchedule(in)
		if err != nil {
			return nil, err
		}
		if in.ID != nil {
			if _, dup := seen[*in.ID]; dup {
				return nil, apierr.Invalid("credit_schedules: duplicate schedule id %s", *in.ID)
			}
			prev, ok := byID[*in.ID]
			if !ok {
				return nil, apierr.Invalid("credit_schedules: schedule %s does not belong to this plan", *in.ID)
			}
			seen[*in.ID] = struct{}{}

			var nextRunAt *time.Time
			if v.enabled {
				if prev.Enabled && prev.CronExpr == v.cronExpr && prev.Timezone == v.timezone && prev.NextRunAt != nil {
					nextRunAt = prev.NextRunAt
				} else if next := v.sched.Next(now.In(v.loc)).UTC(); !next.IsZero() {
					nextRunAt = &next
				}
			}
			updated, err := q.UpdatePlanCreditSchedule(ctx, store.UpdatePlanCreditScheduleParams{
				ID:           *in.ID,
				Name:         v.name,
				Description:  v.description,
				Enabled:      v.enabled,
				CronExpr:     v.cronExpr,
				Timezone:     v.timezone,
				Credits:      v.credits,
				ValiditySpec: v.validitySpec,
				Note:         v.note,
				NextRunAt:    nextRunAt,
				TargetPlanID: &planID,
			})
			if err != nil {
				return nil, err
			}
			kept = append(kept, updated.ID)
			out = append(out, planScheduleOut(updated))
			continue
		}

		var nextRunAt *time.Time
		if v.enabled {
			if next := v.sched.Next(now.In(v.loc)).UTC(); !next.IsZero() {
				nextRunAt = &next
			}
		}
		created, err := q.CreatePlanCreditSchedule(ctx, store.CreatePlanCreditScheduleParams{
			Name:         v.name,
			Description:  v.description,
			Enabled:      v.enabled,
			TargetPlanID: &planID,
			CronExpr:     v.cronExpr,
			Timezone:     v.timezone,
			Credits:      v.credits,
			ValiditySpec: v.validitySpec,
			Note:         v.note,
			NextRunAt:    nextRunAt,
			CreatedBy:    actorID,
			CreatedName:  actorName,
		})
		if err != nil {
			return nil, err
		}
		kept = append(kept, created.ID)
		out = append(out, planScheduleOut(created))
	}

	if err := q.DeletePlanCreditSchedulesExcept(ctx, store.DeletePlanCreditSchedulesExceptParams{
		PlanID:  &planID,
		KeepIds: kept,
	}); err != nil {
		return nil, err
	}
	return out, nil
}

func (t *Teams) scheduleRoutes(a *api.API) {
	op := func(method, path, id string) api.Op { return api.Operation(method, path, id, "billing") }
	readAccess := api.RequireAny(BillingRead, BillingManage, BillingCredit)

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
}

type creditScheduleRunPayload struct {
	ScheduleID uuid.UUID `json:"schedule_id"`
	SlotAt     time.Time `json:"slot_at"`
	// GrantAt is the effective grant timestamp (max(slot_at, dispatch_time)) so
	// recovery after downtime does not mint already-expired or backdated lots.
	GrantAt time.Time `json:"grant_at,omitzero"`
}

// DispatchCreditSchedules claims due enabled plan credit schedules across
// replicas, advances each schedule's next_run_at past now (without backfilling
// stale slots after an outage), and enqueues an idempotent per-slot run job in
// the same transaction.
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

// RunCreditSchedule executes one scheduled firing slot across all active teams
// whose effective plan matches the schedule's owning plan. Every grant carries
// the deterministic ledger key "sched:<schedule_id>:<slot_unix>" under a unique
// constraint, and re-verifies the team's effective plan under the team lock so
// retries, crashes, or plan switches never double-credit any team.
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
	if row.TargetKind != "plan" || row.TargetPlanID == nil {
		job.Result = map[string]any{"skipped": "not a plan schedule"}
		return nil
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

	granted, err := t.applyPlanCreditSchedule(ctx, *row.TargetPlanID, row.Credits, grantAt, expiresAt, ledgerKey, note, func(total int) {
		if job != nil {
			job.Result = map[string]any{
				"schedule_id": row.ID.String(),
				"slot_at":     slot.Format(time.RFC3339),
				"granted":     total,
			}
		}
	})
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
	if job != nil {
		job.Result = map[string]any{
			"schedule_id": row.ID.String(),
			"slot_at":     slot.Format(time.RFC3339),
			"granted":     granted,
		}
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

func (t *Teams) applyPlanCreditSchedule(ctx context.Context, planID uuid.UUID, amountMillis int64,
	grantAt time.Time, expiresAt *time.Time, ledgerKey, note string, onProgress func(int),
) (int, error) {
	q := store.New(t.d.Pool)
	plan, err := q.GetPlan(ctx, planID)
	if db.IsNotFound(err) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	defaultFor := ""
	if plan.DefaultFor != nil {
		defaultFor = *plan.DefaultFor
	}
	granted := 0
	after := uuid.Nil
	for {
		ids, err := q.ActiveTeamIDsByPlanAfter(ctx, store.ActiveTeamIDsByPlanAfterParams{
			PlanID:     planID,
			DefaultFor: defaultFor,
			At:         t.now().UTC(),
			After:      after,
			Lim:        pageSize,
		})
		if err != nil {
			return granted, err
		}
		if len(ids) == 0 {
			break
		}
		for chunk := range slices.Chunk(ids, scheduleGrantChunk) {
			n, err := t.grantScheduledChunk(ctx, chunk, plan, amountMillis, grantAt, expiresAt, ledgerKey, note)
			if err != nil {
				return granted, err
			}
			granted += int(n)
			if onProgress != nil {
				onProgress(granted)
			}
		}
		if len(ids) < pageSize {
			break
		}
		after = ids[len(ids)-1]
	}
	return granted, nil
}

func teamMatchesPlan(team store.Team, effPlanID *uuid.UUID, plan store.TeamPlan) bool {
	if effPlanID != nil {
		return *effPlanID == plan.ID
	}
	if plan.DefaultFor == nil {
		return false
	}
	return (*plan.DefaultFor == "personal") == (team.PersonalUserID != nil)
}

func (t *Teams) grantScheduledChunk(ctx context.Context, ids []uuid.UUID, plan store.TeamPlan, amountMillis int64,
	slot time.Time, expiresAt *time.Time, ledgerKey, note string,
) (int64, error) {
	var added int64
	now := t.now().UTC()
	err := db.In(ctx, t.d.Pool, func(tx *db.Tx) error {
		q := store.New(tx)
		lockedTeams, err := q.LockActiveTeams(ctx, ids)
		if err != nil {
			return err
		}
		if len(lockedTeams) == 0 {
			return nil
		}
		lockedIDs := make([]uuid.UUID, len(lockedTeams))
		for i, team := range lockedTeams {
			lockedIDs[i] = team.ID
		}
		ovRows, err := q.ActivePlanOverridesForTeams(ctx, store.ActivePlanOverridesForTeamsParams{
			Ids: lockedIDs,
			At:  now,
		})
		if err != nil {
			return err
		}
		overrides := make(map[uuid.UUID]*uuid.UUID, len(ovRows))
		for _, ov := range ovRows {
			overrides[ov.TeamID] = ov.PlanID
		}
		for _, locked := range lockedTeams {
			// Re-verify effective plan under the team lock so mid-batch plan changes
			// or temporary plan expirations never grant credits for the wrong plan.
			effPlanID := locked.PlanID
			if ovPlanID, ok := overrides[locked.ID]; ok && ovPlanID != nil {
				effPlanID = ovPlanID
			}
			if !teamMatchesPlan(locked, effPlanID, plan) {
				continue
			}
			expired, err := t.expireTeam(ctx, tx, locked.ID, now)
			if err != nil {
				return err
			}
			remaining := int64(0)
			if expiresAt != nil {
				bal := locked.BalanceMillis - expired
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
			if err != nil {
				return err
			}
			added += n
			billing := BillingSection.Of(t.d.Settings)
			if n > 0 && billing.Enforce && CreditState(locked.CreditState) != CreditOK {
				book, err := t.plans(ctx, tx)
				if err != nil {
					return err
				}
				credit, err := t.creditWith(ctx, tx, book, locked)
				if err != nil {
					return err
				}
				if _, err := t.reconcileCreditState(ctx, tx, locked, credit, nil, billing, now); err != nil {
					return err
				}
			}
		}
		return nil
	})
	return added, err
}
