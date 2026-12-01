package team

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"golang.org/x/sync/errgroup"

	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/events"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
	"github.com/idekube-project/idekube-platform/backend/modules/team/store"
)

const (
	BillingRead   = "billing:read"
	BillingCredit = "billing:credit"
	BillingQuota  = "billing:quota"

	// Ledger amounts are in millicredits.
	milli = 1000
	// Usage of an outage longer than this is not charged for active teams.
	maxMetered = 15 * time.Minute
	// Idle teams (no running compute or traffic) are re-checked on this
	// coarser cadence instead of every minute; their elapsed window is capped
	// at twice the cadence so minor scheduling jitter does not clip storage.
	idleMeterEvery = 15 * time.Minute
	maxIdleMetered = 2 * idleMeterEvery
	meterBatch     = 100
	meterChunk     = 5
	meterWorkers   = 4
	allowanceBatch = 100
	expireBatch    = 50
	pageSize       = 500
)

// Traffic is the dimension of what a team's workspaces send and receive,
// in bytes a second: it is charged, never held against a quota.
const Traffic = "network_bps"

// Prices are in credits per unit and hour.
type Prices struct {
	CPUCore    float64 `json:"cpu_core" minimum:"0" doc:"Per vCPU and hour, while running."`
	MemoryGiB  float64 `json:"memory_gib" minimum:"0" doc:"Per GiB of memory and hour, while running."`
	StorageGiB float64 `json:"storage_gib" minimum:"0" doc:"Per GiB of volume and hour, whether attached or not."`
	ArchiveGiB float64 `json:"archive_gib" minimum:"0" doc:"Per GiB an archived volume's archive holds, compressed, and hour."`
	GPU        float64 `json:"gpu" minimum:"0" doc:"Per device and hour, while running, for a class without a price of its own."`
	NetworkGiB float64 `json:"network_gib" minimum:"0" doc:"Per GiB a workspace sends or receives, as its worker measures it."`
	// Accelerator classes are the tiers of devices, each with its own price.
	Accelerators map[string]float64 `json:"accelerators" doc:"Per device of each accelerator class and hour, while running; a class not listed costs gpu."`
}

// of is the price of one unit of a usage dimension for an hour. Devices are
// charged by class; their total, gpu, only counts against the quota.
func (p Prices) of(dimension string) float64 {
	if class, ok := strings.CutPrefix(dimension, devicesOf); ok {
		if price, ok := p.Accelerators[class]; ok {
			return price
		}
		return p.GPU
	}
	return map[string]float64{
		"cpu_m": p.CPUCore / 1000, "memory_mb": p.MemoryGiB / 1024, "storage_mb": p.StorageGiB / 1024,
		"archive_mb": p.ArchiveGiB / 1024,
		// Traffic is held as a rate: an hour of a byte a second is 3600 bytes.
		Traffic: p.NetworkGiB * 3600 / (1 << 30),
	}[dimension]
}

type Allowance struct {
	Period  string  `json:"period" enum:"day,week,month"`
	Credits float64 `json:"credits" minimum:"0"`
}

type Limit struct {
	Period  string  `json:"period" enum:"day,week,month"`
	Credits float64 `json:"credits" minimum:"0" doc:"Most a team may spend in one period."`
}

// Policy is how a team is given credit and how fast it may spend it.
type Policy struct {
	Allowances []Allowance `json:"allowances" doc:"Credits granted at the start of every period; unspent credit carries over."`
	Limits     []Limit     `json:"limits" doc:"Spending caps per period, whatever the balance."`
}

type Billing struct {
	Enforce        bool    `json:"enforce" doc:"Refuse to start compute and stop running workspaces of teams without credit."`
	Prices         Prices  `json:"prices"`
	InitialCredits float64 `json:"initial_credits" minimum:"0" doc:"Granted once when a team is created."`
	PersonalPolicy Policy  `json:"personal_policy" doc:"Policy of a personal team that has none of its own, nor a plan that sets one."`
	TeamPolicy     Policy  `json:"team_policy" doc:"Policy of a shared team that has none of its own, nor a plan that sets one."`
	WarnHours      int32   `json:"warn_hours" unit:"hours" minimum:"0" doc:"Tell a team's owners when its credit lasts less than this at what it spends now; 0 tells nobody."`
	GraceDays      int32   `json:"storage_grace_days" unit:"days" minimum:"0" doc:"How long a team without credit keeps using its volumes; past that they are frozen, kept and charged, but neither made nor grown, until it has credit again. 0 never freezes them."`
}

// Validate rejects negative, non-finite, or empty-keyed prices.
func (b Billing) Validate() error {
	for name, price := range map[string]float64{
		"cpu_core":    b.Prices.CPUCore,
		"memory_gib":  b.Prices.MemoryGiB,
		"storage_gib": b.Prices.StorageGiB,
		"archive_gib": b.Prices.ArchiveGiB,
		"gpu":         b.Prices.GPU,
		"network_gib": b.Prices.NetworkGiB,
	} {
		if math.IsNaN(price) || math.IsInf(price, 0) || price < 0 {
			return fmt.Errorf("prices.%s must be a non-negative finite number", name)
		}
	}
	for class, price := range b.Prices.Accelerators {
		if strings.TrimSpace(class) == "" {
			return fmt.Errorf("prices.accelerators: accelerator class name must not be empty")
		}
		if math.IsNaN(price) || math.IsInf(price, 0) || price < 0 {
			return fmt.Errorf("prices.accelerators[%q] must be a non-negative finite number", class)
		}
	}
	return nil
}

var BillingSection = settings.New("billing", "Billing", func() Billing {
	return Billing{
		WarnHours: 24, GraceDays: 14,
		Prices:         Prices{Accelerators: map[string]float64{}},
		PersonalPolicy: Policy{Allowances: []Allowance{}, Limits: []Limit{}},
		TeamPolicy:     Policy{Allowances: []Allowance{}, Limits: []Limit{}},
	}
})

func millis(credits float64) int64 { return int64(math.Round(credits * milli)) }

func credits(millis int64) float64 { return float64(millis) / milli }

// periodStart is when the period containing at began, in UTC.
func periodStart(period string, at time.Time) time.Time {
	y, m, d := at.UTC().Date()
	day := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	switch period {
	case "week":
		return day.AddDate(0, 0, -(int(day.Weekday())+6)%7)
	case "month":
		return time.Date(y, m, 1, 0, 0, 0, 0, time.UTC)
	}
	return day
}

// policyOf is a team's credit policy: its own, its plan's, or the
// platform's for its kind.
func (t *Teams) policyOf(book plans, personal *uuid.UUID, plan *uuid.UUID, raw json.RawMessage) (Policy, error) {
	if set(raw) {
		var policy Policy
		err := json.Unmarshal(raw, &policy)
		return policy, err
	}
	if p := book.of(t, plan, personal != nil); p != nil && set(p.CreditPolicy) {
		var policy Policy
		err := json.Unmarshal(p.CreditPolicy, &policy)
		return policy, err
	}
	if personal != nil {
		return BillingSection.Of(t.d.Settings).PersonalPolicy, nil
	}
	return BillingSection.Of(t.d.Settings).TeamPolicy, nil
}

// Spent is what a team spent in the current period of one of its limits.
type Spent struct {
	Period  string  `json:"period"`
	Since   string  `json:"since" format:"date"`
	Spent   float64 `json:"spent"`
	Credits float64 `json:"credits"`
}

// Credit is a team's balance and how close it is to its limits.
type Credit struct {
	Balance         float64    `json:"balance"`
	ExpiringCredits float64    `json:"expiring_credits" doc:"Unspent credits from active time-limited grants."`
	NextExpiresAt   *time.Time `json:"next_expires_at" nullable:"true" doc:"When the earliest active expiring grant expires; null when none is active."`
	State           string     `json:"state" enum:"ok,low,exhausted,frozen" doc:"How it fares, as metering last found: low, it lasts less than billing.warn_hours; frozen, out of credit past billing.storage_grace_days, its volumes are neither made nor grown."`
	Policy          Policy     `json:"policy"`
	Custom          bool       `json:"custom" doc:"Whether the policy is the team's own rather than the platform default."`
	Limits          []Spent    `json:"limits"`
}

func (c Credit) exhausted() string {
	if c.Balance <= 0 {
		return "the team has no credit left"
	}
	for _, limit := range c.Limits {
		if limit.Spent >= limit.Credits {
			return fmt.Sprintf("the team spent its %s limit of %g credits", limit.Period, limit.Credits)
		}
	}
	return ""
}

func (t *Teams) credit(ctx context.Context, tx db.DBTX, team store.Team) (Credit, error) {
	book, err := t.cachedPlans(ctx, tx)
	if err != nil {
		return Credit{}, err
	}
	return t.creditWith(ctx, tx, book, team)
}

func (t *Teams) creditWith(ctx context.Context, tx db.DBTX, book plans, team store.Team) (Credit, error) {
	q := store.New(tx)
	effPlanID, _, err := t.effectivePlanID(ctx, tx, team)
	if err != nil {
		return Credit{}, err
	}
	policy, err := t.policyOf(book, team.PersonalUserID, effPlanID, team.CreditPolicy)
	if err != nil {
		return Credit{}, err
	}
	balance, err := q.Balance(ctx, team.ID)
	if err != nil {
		return Credit{}, err
	}
	now := t.now()
	expiring, err := q.ExpiringSummary(ctx, store.ExpiringSummaryParams{TeamID: team.ID, At: now})
	if err != nil {
		return Credit{}, err
	}
	c := Credit{
		Balance: credits(balance), ExpiringCredits: credits(expiring.ExpiringMillis),
		NextExpiresAt: expiring.NextExpiresAt, State: team.CreditState, Policy: policy, Limits: []Spent{},
		Custom: set(team.CreditPolicy),
	}
	for _, limit := range policy.Limits {
		since := periodStart(limit.Period, now)
		spent, err := q.SpentSince(ctx, store.SpentSinceParams{TeamID: team.ID, Since: since})
		if err != nil {
			return Credit{}, err
		}
		c.Limits = append(c.Limits, Spent{
			Period: limit.Period, Since: since.Format(time.DateOnly), Spent: credits(spent), Credits: limit.Credits,
		})
	}
	return c, nil
}

func (t *Teams) grantInitial(ctx context.Context, tx *db.Tx, team store.Team) error {
	// Only personal teams receive initial credits so users cannot farm credits
	// by repeatedly creating, spending, and deleting shared teams.
	if team.PersonalUserID == nil {
		return nil
	}
	initial := millis(BillingSection.Of(t.d.Settings).InitialCredits)
	if initial == 0 {
		return nil
	}
	key := "initial"
	_, err := store.New(tx).AddCredit(ctx, store.AddCreditParams{
		TeamID: team.ID, At: t.now(), Kind: "grant", Amount: initial, Key: &key, Note: "initial credits",
		ActorName: "system",
	})
	return err
}

// Grant changes a team's balance by hand; a negative amount takes credit back.
// Positive grants may carry an optional ExpirySpec (relative duration or
// explicit expires_at); negative clawbacks deduct from active expiring lots
// first (FEFO) before permanent credit. It returns the expiration timestamp
// when time-limited, or nil. The caller holds the team's lock.
func (t *Teams) Grant(ctx context.Context, tx *db.Tx, actor *authz.Principal, team store.Team, amount float64, note string, expiry ExpirySpec) (*time.Time, error) {
	delta := millis(amount)
	if delta == 0 {
		return nil, apierr.Invalid("credits must not be zero")
	}
	if delta < 0 && !expiry.IsZero() {
		return nil, apierr.Invalid("expiration applies only to positive credit grants")
	}
	now := t.now()
	expiresAt, err := expiry.Resolve(now)
	if err != nil {
		return nil, err
	}
	if _, err := t.expireTeam(ctx, tx, team.ID, now); err != nil {
		return nil, err
	}
	q := store.New(tx)
	var actorID *uuid.UUID
	actorName := "system"
	if actor != nil {
		actorID = &actor.ID
		actorName = actor.Username
	}
	remaining := int64(0)
	if delta > 0 && expiresAt != nil {
		bal, err := q.Balance(ctx, team.ID)
		if err != nil {
			return nil, err
		}
		// Any accrued negative balance is paid off first so expiring credit never exceeds available balance.
		remaining = max(0, delta+min(0, bal))
	}
	if _, err := q.AddCredit(ctx, store.AddCreditParams{
		TeamID: team.ID, At: now, Kind: "grant", Amount: delta, Note: note,
		ActorID: actorID, ActorName: actorName, ExpiresAt: expiresAt, Remaining: remaining,
	}); err != nil {
		return nil, err
	}
	if delta < 0 {
		if err := t.consumeExpiringLots(ctx, tx, team.ID, -delta); err != nil {
			return nil, err
		}
		if team.MeteredIdle {
			if err := q.ClearTeamMeterIdle(ctx, team.ID); err != nil {
				return nil, err
			}
		}
	}
	return expiresAt, nil
}

// consumeExpiringLots deducts debitMillis from a team's active expiring lots in
// FEFO order (earliest expires_at first, then oldest id). Any remainder beyond
// active expiring lots comes from permanent balance. The caller holds the team lock.
func (t *Teams) consumeExpiringLots(ctx context.Context, tx *db.Tx, teamID uuid.UUID, debitMillis int64) error {
	if debitMillis <= 0 {
		return nil
	}
	q := store.New(tx)
	lots, err := q.ListExpiringLotsForUpdate(ctx, teamID)
	if err != nil {
		return err
	}
	for _, lot := range lots {
		if debitMillis <= 0 {
			break
		}
		take := min(lot.Remaining, debitMillis)
		if err := q.SetLotRemaining(ctx, store.SetLotRemainingParams{
			ID:        lot.ID,
			Remaining: lot.Remaining - take,
		}); err != nil {
			return err
		}
		debitMillis -= take
	}
	return nil
}

// expireTeam atomically zeroes all expired credit lots for teamID at now and
// writes a single negative 'expire' ledger entry. Idempotent under the team lock.
func (t *Teams) expireTeam(ctx context.Context, tx *db.Tx, teamID uuid.UUID, now time.Time) (int64, error) {
	q := store.New(tx)
	res, err := q.ExpireDueLots(ctx, store.ExpireDueLotsParams{TeamID: teamID, At: now})
	if err != nil || res.ExpiredMillis <= 0 {
		return 0, err
	}
	if _, err := q.AddCredit(ctx, store.AddCreditParams{
		TeamID: teamID, At: now, Kind: "expire", Amount: -res.ExpiredMillis, ActorName: "system",
	}); err != nil {
		return 0, err
	}
	return res.ExpiredMillis, nil
}

// ExpireCredits sweeps expired credit lots across all active teams in bounded,
// ID-sorted chunks so concurrent or repeated runs are idempotent and deadlock-free.
func (t *Teams) ExpireCredits(ctx context.Context, job *jobs.Job) error {
	now := t.now()
	billing := BillingSection.Of(t.d.Settings)
	var book plans
	if billing.Enforce {
		var err error
		if book, err = t.plans(ctx, t.d.Pool); err != nil {
			return err
		}
	}
	after := uuid.Nil
	expiredTeams, suspended := 0, 0
	expiredMillis := int64(0)
	for {
		ids, err := store.New(t.d.Pool).TeamsWithExpiredCredits(ctx, store.TeamsWithExpiredCreditsParams{
			At: now, After: after, Lim: pageSize,
		})
		if err != nil {
			return err
		}
		if len(ids) == 0 {
			break
		}
		for chunk := range slices.Chunk(ids, expireBatch) {
			teamsN, millisN, stopped, err := t.expireCreditsChunk(ctx, chunk, now, billing, book)
			if err != nil {
				return err
			}
			expiredTeams += teamsN
			expiredMillis += millisN
			suspended += stopped
			if job != nil {
				job.Result = map[string]any{
					"teams":     expiredTeams,
					"credits":   credits(expiredMillis),
					"suspended": suspended,
				}
			}
		}
		if len(ids) < pageSize {
			break
		}
		after = ids[len(ids)-1]
	}
	if job != nil && job.Result == nil {
		job.Result = map[string]any{"teams": 0, "credits": 0.0, "suspended": 0}
	}
	return nil
}

func (t *Teams) expireCreditsChunk(ctx context.Context, ids []uuid.UUID, now time.Time, billing Billing, book plans) (int, int64, int, error) {
	expiredTeams, suspended := 0, 0
	expiredMillis := int64(0)
	err := db.In(ctx, t.d.Pool, func(tx *db.Tx) error {
		teams, err := store.New(tx).LockActiveTeams(ctx, ids)
		if err != nil {
			return err
		}
		for _, team := range teams {
			expired, err := t.expireTeam(ctx, tx, team.ID, now)
			if err != nil {
				return err
			}
			if expired == 0 {
				continue
			}
			expiredTeams++
			expiredMillis += expired
			if !billing.Enforce {
				continue
			}
			credit, err := t.creditWith(ctx, tx, book, team)
			if err != nil {
				return err
			}
			if credit.exhausted() == "" {
				continue
			}
			if _, err := t.fare(ctx, tx, team, credit, 0, billing, now); err != nil {
				return err
			}
			if t.d.Ownership != nil {
				used, err := t.d.Ownership.Usage(ctx, tx, team.ID, nil)
				if err != nil {
					return err
				}
				if running(used) {
					if err := t.d.Ownership.Suspend(ctx, tx, team.ID); err != nil {
						return err
					}
					suspended++
				}
			}
		}
		return nil
	})
	return expiredTeams, expiredMillis, suspended, err
}

// Meter charges teams for what they held since they were last metered:
// volumes, and compute that runs, not compute waiting to be scheduled. It is
// sampled when a team is metered, so a change is charged from the previous
// metering on: the error is at most one interval per change.
// When credit is enforced, a team that ran out has its compute stopped.
func (t *Teams) Meter(ctx context.Context, job *jobs.Job) error {
	every := time.Minute
	if t.d.Jobs != nil {
		if kind, ok := t.d.Jobs.Kind("team.meter"); ok && kind.Every > 0 {
			every = kind.Every
		}
	}
	metered, suspended := 0, 0
	for {
		due, n, stopped, err := t.meterBatchDue(ctx, every)
		metered, suspended = metered+n, suspended+stopped
		if job != nil {
			job.Result = map[string]int{"metered": metered, "suspended": suspended}
		}
		if err != nil || due < meterBatch || n == 0 {
			if err == nil {
				t.updateMeterLag(ctx)
				t.recordGCSuccess("team.meter")
			}
			return err
		}
	}
}

func (t *Teams) updateMeterLag(ctx context.Context) {
	if t == nil || t.meterLag == nil || t.d == nil || t.d.Pool == nil {
		return
	}
	if lag, err := store.New(t.d.Pool).OldestActiveMeterLag(ctx, t.now()); err == nil {
		t.meterLag.Set(lag)
	}
}

func (t *Teams) meterBatch(ctx context.Context, every time.Duration) (int, int, error) {
	_, n, suspended, err := t.meterBatchDue(ctx, every)
	return n, suspended, err
}

func (t *Teams) meterBatchDue(ctx context.Context, every time.Duration) (int, int, int, error) {
	now := t.now()
	half := every / 2
	activeBefore := now.Add(-half)
	idleBefore := now.Add(-max(idleMeterEvery-half, half))

	dueRows, err := store.New(t.d.Pool).ListDueMetering(ctx, store.ListDueMeteringParams{
		ActiveBefore: activeBefore,
		IdleBefore:   idleBefore,
		Lim:          meterBatch,
	})
	if err != nil || len(dueRows) == 0 {
		return 0, 0, 0, err
	}

	// Sort team IDs ascending before locking so metering matches the global
	// team lock order used by allowances, schedules, and batch operations.
	ids := make([]uuid.UUID, len(dueRows))
	for i, row := range dueRows {
		ids[i] = row.ID
	}
	slices.SortFunc(ids, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })

	billing := BillingSection.Of(t.d.Settings)
	var book plans
	if billing.Enforce {
		if book, err = t.plans(ctx, t.d.Pool); err != nil {
			return len(dueRows), 0, 0, err
		}
	}

	if len(ids) <= meterChunk {
		n, stopped, err := t.meterChunk(ctx, ids, activeBefore, idleBefore, now, billing, book)
		return len(dueRows), n, stopped, err
	}

	var metered, suspended atomic.Int64
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(meterWorkers)
	// Chunks are disjoint slices of sorted team IDs so concurrent transactions
	// never contend on the same team row.
	for chunk := range slices.Chunk(ids, meterChunk) {
		g.Go(func() error {
			n, stopped, err := t.meterChunk(gctx, chunk, activeBefore, idleBefore, now, billing, book)
			metered.Add(int64(n))
			suspended.Add(int64(stopped))
			return err
		})
	}
	err = g.Wait()
	return len(dueRows), int(metered.Load()), int(suspended.Load()), err
}

func (t *Teams) meterChunk(ctx context.Context, ids []uuid.UUID, activeBefore, idleBefore, now time.Time, billing Billing, book plans) (int, int, error) {
	n, suspended := 0, 0
	var suspendIDs []uuid.UUID
	err := db.In(ctx, t.d.Pool, func(tx *db.Tx) error {
		q := store.New(tx)
		teams, err := q.LockTeamsForMetering(ctx, store.LockTeamsForMeteringParams{
			Ids:          ids,
			ActiveBefore: activeBefore,
			IdleBefore:   idleBefore,
		})
		if err != nil {
			return err
		}
		n = len(teams)
		if n == 0 {
			return nil
		}
		var activeIDs, idleIDs []uuid.UUID
		for _, team := range teams {
			if team.Status == "active" {
				if _, err := t.expireTeam(ctx, tx, team.ID, now); err != nil {
					return err
				}
			}
			maxWindow := maxMetered
			if team.MeteredIdle {
				maxWindow = maxIdleMetered
			}
			hours := min(max(now.Sub(team.MeteredAt), 0), maxWindow).Hours()
			var (
				charged map[string]int64
				settled map[string]float64
			)
			if t.d.Ownership != nil {
				if settled, err = t.d.Ownership.Settle(ctx, tx, team.ID, now); err != nil {
					return err
				}
				if charged, err = t.d.Ownership.Billable(ctx, tx, team.ID); err != nil {
					return err
				}
			}
			detail, total := map[string]int64{}, int64(0)
			for dimension, unitHours := range settled {
				if unitHours > 0 {
					if cost := millis(unitHours * billing.Prices.of(dimension)); cost > 0 {
						detail[dimension], total = detail[dimension]+cost, total+cost
					}
				}
			}
			if hours > 0 {
				for dimension, v := range charged {
					if settledDimension(settled, dimension) {
						continue
					}
					if cost := millis(float64(v) * billing.Prices.of(dimension) * hours); cost > 0 {
						detail[dimension], total = detail[dimension]+cost, total+cost
					}
				}
			}
			if total > 0 {
				raw, _ := json.Marshal(detail)
				day := periodStart("day", now)
				key := "usage:" + day.Format(time.DateOnly)
				if err := q.ChargeUsage(ctx, store.ChargeUsageParams{
					TeamID: team.ID, Day: day, Amount: -total, Key: &key, Detail: raw,
				}); err != nil {
					return err
				}
				if err := t.consumeExpiringLots(ctx, tx, team.ID, total); err != nil {
					return err
				}
			}
			state := team.CreditState
			exhausted := false
			usedChecked := false
			if billing.Enforce && team.Status == "active" {
				credit, err := t.creditWith(ctx, tx, book, team)
				if err != nil {
					return err
				}
				perHour := 0.0
				if hours > 0 {
					perHour = float64(total) / milli / hours
				}
				if state, err = t.fare(ctx, tx, team, credit, perHour, billing, now); err != nil {
					return err
				}
				if credit.exhausted() != "" {
					exhausted = true
					if t.d.Ownership != nil {
						// Suspended is what a team asked to run, whether it runs yet or not.
						used, err := t.d.Ownership.Usage(ctx, tx, team.ID, nil)
						if err != nil {
							return err
						}
						usedChecked = true
						if running(used) {
							suspendIDs = append(suspendIDs, team.ID)
						}
					}
				}
			}
			// Teams holding only passive storage/archives (no running compute or
			// traffic) enter the 15m idle cadence; elapsed hours still bill storage.
			canIdle := team.Status == "active" && state == "ok" && !exhausted && !hasActiveComputeOrTraffic(charged, settled)
			if canIdle && !team.MeteredIdle && !usedChecked && t.d.Ownership != nil {
				used, err := t.d.Ownership.Usage(ctx, tx, team.ID, nil)
				if err != nil {
					return err
				}
				if running(used) {
					canIdle = false
				}
			}
			if canIdle {
				idleIDs = append(idleIDs, team.ID)
			} else {
				activeIDs = append(activeIDs, team.ID)
			}
		}
		if len(activeIDs) > 0 {
			if err := q.SetMetered(ctx, store.SetMeteredParams{Ids: activeIDs, MeteredAt: now, Idle: false}); err != nil {
				return err
			}
		}
		if len(idleIDs) > 0 {
			if err := q.SetMetered(ctx, store.SetMeteredParams{Ids: idleIDs, MeteredAt: now, Idle: true}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil || len(suspendIDs) == 0 || t.d.Ownership == nil {
		return n, suspended, err
	}
	// Suspend exhausted teams in a second transaction after settlement commits so
	// row locks never invert against jobs locking workspaces -> usage_sessions.
	err = db.In(ctx, t.d.Pool, func(tx *db.Tx) error {
		q := store.New(tx)
		locked, err := q.LockActiveTeams(ctx, suspendIDs)
		if err != nil {
			return err
		}
		freshBook, err := t.plans(ctx, tx)
		if err != nil {
			return err
		}
		for _, team := range locked {
			credit, err := t.creditWith(ctx, tx, freshBook, team)
			if err != nil {
				return err
			}
			if credit.exhausted() == "" {
				continue
			}
			if err := t.d.Ownership.Suspend(ctx, tx, team.ID); err != nil {
				return err
			}
			suspended++
		}
		return nil
	})
	return n, suspended, err
}

// fare records how a team fares with its credit, spending perHour now, and
// publishes it each time that comes to be worse than fine.
func (t *Teams) fare(ctx context.Context, tx *db.Tx, team store.Team, credit Credit, perHour float64, billing Billing, now time.Time) (string, error) {
	state, since := "ok", (*time.Time)(nil)
	switch {
	case credit.Balance <= 0:
		since = cmp.Or(team.ExhaustedAt, &now)
		state = "exhausted"
		if billing.GraceDays > 0 && now.Sub(*since) >= time.Duration(billing.GraceDays)*24*time.Hour {
			state = "frozen"
		}
	case credit.exhausted() != "":
		state = "exhausted"
	case perHour > 0 && credit.Balance/perHour < float64(billing.WarnHours):
		state = "low"
	}
	if state == team.CreditState && (since == nil) == (team.ExhaustedAt == nil) {
		return state, nil
	}
	if err := store.New(tx).SetCreditState(ctx, store.SetCreditStateParams{ID: team.ID, CreditState: state, ExhaustedAt: since}); err != nil {
		return state, err
	}
	if state == "ok" || state == team.CreditState {
		return state, nil
	}
	hours := 0.0
	if perHour > 0 {
		hours = credit.Balance / perHour
	}
	return state, t.d.Events.Publish(ctx, tx, events.Event{
		ID: fmt.Sprintf("team.credit_%s:%s:%d", state, team.ID, now.UnixMicro()), Type: "team.credit_" + state, Target: team.ID.String(),
		Detail: map[string]any{"name": team.Name, "balance": fmt.Sprintf("%.2f", credit.Balance), "hours": fmt.Sprintf("%.0f", hours),
			"days": fmt.Sprint(billing.GraceDays)},
	})
}

// Frozen says whether a team's storage is frozen, for want of credit for
// longer than the grace it is given.
func Frozen(team store.Team) bool { return team.CreditState == "frozen" }

func running(used map[string]int64) bool {
	return used["cpu_m"] > 0 || used["memory_mb"] > 0 || used["gpu"] > 0
}

func isPassiveStorage(dimension string) bool {
	return dimension == "storage_mb" || dimension == "archive_mb"
}

func settledDimension(settled map[string]float64, dimension string) bool {
	if len(settled) == 0 {
		return false
	}
	if _, ok := settled[dimension]; ok {
		return true
	}
	if strings.HasPrefix(dimension, devicesOf) {
		_, hasCompute := settled["cpu_m"]
		return hasCompute
	}
	return false
}

func hasActiveComputeOrTraffic(charged map[string]int64, settled map[string]float64) bool {
	for dim, v := range charged {
		if v > 0 && !isPassiveStorage(dim) {
			return true
		}
	}
	for dim, v := range settled {
		if v > 0 && !isPassiveStorage(dim) {
			return true
		}
	}
	return false
}

// Allowances grants every team the allowances of the periods that began.
// Each grant has a key per period, so a repeated run grants nothing twice.
func (t *Teams) Allowances(ctx context.Context, job *jobs.Job) error {
	granted := int64(0)
	after := uuid.Nil
	now := t.now()
	book, err := t.plans(ctx, t.d.Pool)
	if err != nil {
		return err
	}
	for {
		var page []store.ActiveTeamsAfterRow
		err := db.In(ctx, t.d.Pool, func(tx *db.Tx) error {
			q := store.New(tx)
			if page, err = q.ActiveTeamsAfter(ctx, store.ActiveTeamsAfterParams{At: now, After: after, Lim: allowanceBatch}); err != nil {
				return err
			}
			for _, team := range page {
				policy, err := t.policyOf(book, team.PersonalUserID, team.PlanID, team.CreditPolicy)
				if err != nil {
					return err
				}
				for _, allowance := range policy.Allowances {
					start := periodStart(allowance.Period, now)
					key := fmt.Sprintf("allowance:%s:%s", allowance.Period, start.Format(time.DateOnly))
					n, err := q.AddCredit(ctx, store.AddCreditParams{
						TeamID: team.ID, At: start, Kind: "allowance", Amount: millis(allowance.Credits), Key: &key,
						Note: allowance.Period + " allowance", ActorName: "system",
					})
					if err != nil {
						return err
					}
					granted += n
				}
			}
			return nil
		})
		if job != nil {
			job.Result = map[string]int64{"granted": granted}
		}
		if err != nil || len(page) < allowanceBatch {
			return err
		}
		after = page[len(page)-1].ID
	}
}

// PriceList is what one unit of each dimension costs for an hour, devices
// of a class with a price of its own under gpu:<class>.
func (t *Teams) PriceList() map[string]float64 {
	prices := BillingSection.Of(t.d.Settings).Prices
	list := map[string]float64{"gpu": prices.GPU}
	for _, dimension := range []string{"cpu_m", "memory_mb", "storage_mb", "archive_mb", Traffic} {
		list[dimension] = prices.of(dimension)
	}
	for class := range prices.Accelerators {
		list[Devices(class)] = prices.of(Devices(class))
	}
	return list
}
