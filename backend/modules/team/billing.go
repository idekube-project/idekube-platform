package team

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/google/uuid"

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

	// Ledger amounts are in millicredits.
	milli = 1000
	// Usage of an outage longer than this is not charged.
	maxMetered = 15 * time.Minute
	meterBatch = 100
	pageSize   = 500

	// Credit validity periods for positive grants.
	ValidityPermanent = "permanent"
	Validity7Days     = "7d"
	Validity1Month    = "1m"
)

// normalizeValidity validates a credit validity option, defaulting empty to permanent.
func normalizeValidity(v string) (string, error) {
	switch v {
	case "", ValidityPermanent:
		return ValidityPermanent, nil
	case Validity7Days, Validity1Month:
		return v, nil
	default:
		return "", apierr.Invalid("validity: must be one of permanent, 7d, 1m")
	}
}

// expiryAt returns when a positive grant with a normalized validity expires,
// or nil when the grant is permanent.
func expiryAt(validity string, at time.Time) *time.Time {
	switch validity {
	case Validity7Days:
		exp := at.UTC().AddDate(0, 0, 7)
		return &exp
	case Validity1Month:
		exp := at.UTC().AddDate(0, 1, 0)
		return &exp
	default:
		return nil
	}
}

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
	book, err := t.plans(ctx, tx)
	if err != nil {
		return Credit{}, err
	}
	return t.creditWith(ctx, tx, book, team)
}

func (t *Teams) creditWith(ctx context.Context, tx db.DBTX, book plans, team store.Team) (Credit, error) {
	q := store.New(tx)
	policy, err := t.policyOf(book, team.PersonalUserID, team.PlanID, team.CreditPolicy)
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
// Positive grants may carry a validity ("permanent", "7d", or "1m"); negative
// clawbacks deduct from active expiring lots first (FEFO) before permanent
// credit. It returns the expiration timestamp when time-limited, or nil.
// The caller holds the team's lock.
func (t *Teams) Grant(ctx context.Context, tx *db.Tx, actor *authz.Principal, team store.Team, amount float64, note, validity string) (*time.Time, error) {
	delta := millis(amount)
	if delta == 0 {
		return nil, apierr.Invalid("credits must not be zero")
	}
	v, err := normalizeValidity(validity)
	if err != nil {
		return nil, err
	}
	if delta < 0 && v != ValidityPermanent {
		return nil, apierr.Invalid("validity: expiration applies only to positive credit grants")
	}
	now := t.now()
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
	expiresAt := expiryAt(v, now)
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

// ExpireCredits sweeps expired credit lots across all active teams. Each team
// is locked in its own transaction, so concurrent or repeated runs are idempotent.
func (t *Teams) ExpireCredits(ctx context.Context, job *jobs.Job) error {
	now := t.now()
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
		for _, teamID := range ids {
			n, stopped, err := t.expireTeamAndEnforce(ctx, teamID, now)
			if err != nil {
				return err
			}
			if n > 0 {
				expiredTeams++
				expiredMillis += n
			}
			suspended += stopped
		}
		if job != nil {
			job.Result = map[string]any{
				"teams":     expiredTeams,
				"credits":   credits(expiredMillis),
				"suspended": suspended,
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

func (t *Teams) expireTeamAndEnforce(ctx context.Context, teamID uuid.UUID, now time.Time) (int64, int, error) {
	var expired int64
	suspended := 0
	err := db.In(ctx, t.d.Pool, func(tx *db.Tx) error {
		team, err := t.Lock(ctx, tx, teamID)
		if apierr.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		expired, err = t.expireTeam(ctx, tx, team.ID, now)
		if err != nil || expired == 0 {
			return err
		}
		billing := BillingSection.Of(t.d.Settings)
		if !billing.Enforce {
			return nil
		}
		credit, err := t.credit(ctx, tx, team)
		if err != nil {
			return err
		}
		if credit.exhausted() == "" {
			return nil
		}
		if err := t.fare(ctx, tx, team, credit, 0, billing, now); err != nil {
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
				suspended = 1
			}
		}
		return nil
	})
	return expired, suspended, err
}

// Meter charges teams for what they held since they were last metered:
// volumes, and compute that runs, not compute waiting to be scheduled. It is
// sampled when a team is metered, so a change is charged from the previous
// metering on: the error is at most one interval per change.
// When credit is enforced, a team that ran out has its compute stopped.
func (t *Teams) Meter(ctx context.Context, job *jobs.Job) error {
	every := time.Minute
	if kind, ok := t.d.Jobs.Kind("team.meter"); ok {
		every = kind.Every
	}
	metered, suspended := 0, 0
	for {
		n, stopped, err := t.meterBatch(ctx, every)
		metered, suspended = metered+n, suspended+stopped
		job.Result = map[string]int{"metered": metered, "suspended": suspended}
		if err != nil || n < meterBatch {
			return err
		}
	}
}

func (t *Teams) meterBatch(ctx context.Context, every time.Duration) (int, int, error) {
	n, suspended := 0, 0
	err := db.In(ctx, t.d.Pool, func(tx *db.Tx) error {
		q := store.New(tx)
		teams, err := q.ClaimMetering(ctx, store.ClaimMeteringParams{Every: every.Seconds() / 2, Lim: meterBatch})
		if err != nil {
			return err
		}
		n = len(teams)
		if n == 0 {
			return nil
		}
		billing := BillingSection.Of(t.d.Settings)
		now := t.now()
		ids := make([]uuid.UUID, n)
		for i, team := range teams {
			ids[i] = team.ID
		}
		if err := q.SetMetered(ctx, store.SetMeteredParams{Ids: ids, MeteredAt: now}); err != nil {
			return err
		}
		var book plans
		if billing.Enforce {
			if book, err = t.plans(ctx, tx); err != nil {
				return err
			}
		}
		for _, team := range teams {
			if team.Status == "active" {
				if _, err := t.expireTeam(ctx, tx, team.ID, now); err != nil {
					return err
				}
			}
			hours := min(now.Sub(team.MeteredAt), maxMetered).Hours()
			charged, err := t.d.Ownership.Billable(ctx, tx, team.ID)
			if err != nil {
				return err
			}
			detail, total := map[string]int64{}, int64(0)
			for dimension, n := range charged {
				if cost := millis(float64(n) * billing.Prices.of(dimension) * hours); cost > 0 {
					detail[dimension], total = cost, total+cost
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
			if !billing.Enforce || team.Status != "active" {
				continue
			}
			credit, err := t.creditWith(ctx, tx, book, team)
			if err != nil {
				return err
			}
			if err := t.fare(ctx, tx, team, credit, float64(total)/milli/hours, billing, now); err != nil {
				return err
			}
			if credit.exhausted() != "" {
				// Suspended is what a team asked to run, whether it runs yet or not.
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
	return n, suspended, err
}

// fare records how a team fares with its credit, spending perHour now, and
// publishes it each time that comes to be worse than fine.
func (t *Teams) fare(ctx context.Context, tx *db.Tx, team store.Team, credit Credit, perHour float64, billing Billing, now time.Time) error {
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
		return nil
	}
	if err := store.New(tx).SetCreditState(ctx, store.SetCreditStateParams{ID: team.ID, CreditState: state, ExhaustedAt: since}); err != nil {
		return err
	}
	if state == "ok" || state == team.CreditState {
		return nil
	}
	hours := 0.0
	if perHour > 0 {
		hours = credit.Balance / perHour
	}
	return t.d.Events.Publish(ctx, tx, events.Event{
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

// Allowances grants every team the allowances of the periods that began.
// Each grant has a key per period, so a repeated run grants nothing twice.
func (t *Teams) Allowances(ctx context.Context, job *jobs.Job) error {
	granted := int64(0)
	after := uuid.Nil
	now := t.now()
	for {
		var page []store.ActiveTeamsAfterRow
		err := db.In(ctx, t.d.Pool, func(tx *db.Tx) error {
			q := store.New(tx)
			book, err := t.plans(ctx, tx)
			if err != nil {
				return err
			}
			if page, err = q.ActiveTeamsAfter(ctx, store.ActiveTeamsAfterParams{After: after, Lim: pageSize}); err != nil {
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
		job.Result = map[string]int64{"granted": granted}
		if err != nil || len(page) < pageSize {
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
