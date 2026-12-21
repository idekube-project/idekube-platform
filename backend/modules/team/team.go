// Package team owns teams: who works together, what they may hold and what
// they spend. Every account has a personal team; anyone allowed to may
// create shared ones. Workspaces and volumes belong to a team, and the
// team's row is the lock that serializes changes to what it holds.
package team

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/audit"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
	"github.com/idekube-project/idekube-platform/backend/modules/team/store"
	"github.com/idekube-project/idekube-platform/backend/modules/user"
	userstore "github.com/idekube-project/idekube-platform/backend/modules/user/store"
)

//go:embed migrations/*.sql
var migrations embed.FS

const (
	Create = "team:create"
	Read   = "team:read"
	Manage = "team:manage"

	pruneBatch      = 5000
	retentionWindow = 180 * 24 * time.Hour
)

// Quota caps what a team holds at once. Compute counts only while it runs.
type Quota struct {
	Workspaces int64 `json:"workspaces" required:"false" minimum:"0"`
	CPUm       int64 `json:"cpu_m" unit:"millicores" required:"false" minimum:"0"`
	MemoryMB   int64 `json:"memory_mb" unit:"mebibytes" required:"false" minimum:"0"`
	StorageMB  int64 `json:"storage_mb" unit:"mebibytes" required:"false" minimum:"0"`
	GPU        int64 `json:"gpu" required:"false" minimum:"0"`
	// What its running workspaces may send and receive each way, together.
	BandwidthMbps int64 `json:"bandwidth_mbps" unit:"megabits" required:"false" minimum:"0" doc:"What its running workspaces may send and receive each way, together, where workspaces are limited."`
	// What archives of its volumes hold, apart from storage.
	ArchiveMB int64 `json:"archive_mb" unit:"mebibytes" required:"false" minimum:"0" doc:"What the archives of its volumes may hold, compressed."`
	// Devices of a class, within gpu; a class not listed is limited by gpu alone.
	Accelerators map[string]int64 `json:"accelerators" required:"false" doc:"Devices of each class a team may run at once, within gpu; a class not listed is limited by gpu alone."`
}

// Huma applies default tags to explicit zeros. Advertise the defaults in
// the schema and populate only absent fields while decoding the request.
func (Quota) TransformSchema(_ huma.Registry, s *huma.Schema) *huma.Schema {
	for field, value := range DefaultQuota().dimensions() {
		s.Properties[field].Default = value
	}
	return s
}

func (q *Quota) UnmarshalJSON(raw []byte) error {
	type plain Quota
	if reflect.ValueOf(*q).IsZero() {
		*q = DefaultQuota()
	}
	return json.Unmarshal(raw, (*plain)(q))
}

func DefaultQuota() Quota {
	return Quota{
		Workspaces: 10, CPUm: 8000, MemoryMB: 16384, StorageMB: 51200, ArchiveMB: 512000, BandwidthMbps: 10000,
		Accelerators: map[string]int64{},
	}
}

// Devices of one accelerator class are a dimension of their own, within gpu.
const devicesOf = "gpu:"

func Devices(class string) string { return devicesOf + class }

// of is the limit of a dimension; ok is false for one that is not limited.
func (q Quota) of(dimension string) (limit int64, ok bool) {
	if class, found := strings.CutPrefix(dimension, devicesOf); found {
		limit, ok = q.Accelerators[class]
		return limit, ok
	}
	return q.dimensions()[dimension], true
}

func (q Quota) dimensions() map[string]int64 {
	return map[string]int64{
		"workspaces": q.Workspaces, "cpu_m": q.CPUm, "memory_mb": q.MemoryMB,
		"storage_mb": q.StorageMB, "gpu": q.GPU, "archive_mb": q.ArchiveMB, "bandwidth_mbps": q.BandwidthMbps,
	}
}

func quotaOf(used map[string]int64) Quota {
	devices := map[string]int64{}
	for dimension, n := range used {
		if class, ok := strings.CutPrefix(dimension, devicesOf); ok {
			devices[class] = n
		}
	}
	return Quota{
		Workspaces: used["workspaces"], CPUm: used["cpu_m"], MemoryMB: used["memory_mb"],
		StorageMB: used["storage_mb"], GPU: used["gpu"], ArchiveMB: used["archive_mb"], BandwidthMbps: used["bandwidth_mbps"],
		Accelerators: devices,
	}
}

type Settings struct {
	PersonalQuota Quota `json:"personal_quota" doc:"Quota of a personal team that has none of its own."`
	TeamQuota     Quota `json:"team_quota" doc:"Quota of a shared team that has none of its own."`
	MaxOwnedTeams int   `json:"max_owned_teams" minimum:"0" doc:"Shared teams one account may own; administrators are not limited."`
}

var Section = settings.New("teams", "Teams", func() Settings {
	return Settings{PersonalQuota: DefaultQuota(), TeamQuota: DefaultQuota(), MaxOwnedTeams: 3}
})

// Level is what a member may do in a team; each level includes the ones below.
type Level int

const (
	None Level = iota
	// Sees the team and what it holds.
	Viewer
	// Creates resources and acts on its own.
	Member
	// Acts on every resource and manages members.
	Admin
	// Also deletes the team and appoints owners.
	Owner
)

var levels = map[string]Level{"viewer": Viewer, "member": Member, "admin": Admin, "owner": Owner}

// Override names the platform permissions that reach the resources of every team.
type Override struct {
	Read, Manage string
}

// Team is a team row, e.g. as Lock returns it for Admit.
type Team = store.Team

const meterLagTTL = 2 * time.Minute

var meterLagDesc = prometheus.NewDesc(
	"idekube_billing_meter_lag_seconds",
	"Age in seconds of the oldest active team awaiting billing metering.",
	nil,
	nil,
)

type meterLagSnapshot struct {
	value float64
	at    time.Time
}

// meterLagCollector serves the cluster-scoped billing lag from an atomic
// snapshot and omits the series past ttl so replicas that stop winning the
// team.meter lease do not export stale peaks forever.
type meterLagCollector struct {
	ttl   time.Duration
	now   func() time.Time
	state atomic.Pointer[meterLagSnapshot]
}

func newMeterLagCollector(now func() time.Time) *meterLagCollector {
	return &meterLagCollector{ttl: meterLagTTL, now: now}
}

func (c *meterLagCollector) Describe(ch chan<- *prometheus.Desc) {
	ch <- meterLagDesc
}

func (c *meterLagCollector) Collect(ch chan<- prometheus.Metric) {
	snap := c.state.Load()
	if snap == nil || c.now().Sub(snap.at) > c.ttl {
		return
	}
	ch <- prometheus.MustNewConstMetric(meterLagDesc, prometheus.GaugeValue, snap.value)
}

func (c *meterLagCollector) Set(v float64) {
	c.state.Store(&meterLagSnapshot{value: v, at: c.now()})
}

type Teams struct {
	d             *module.Deps
	planCache     planCache
	clock         func() time.Time
	meterLag      *meterLagCollector
	gcLastSuccess *prometheus.GaugeVec
}

func (t *Teams) now() time.Time {
	if t != nil && t.clock != nil {
		return t.clock()
	}
	return time.Now()
}

func (t *Teams) registerMetrics() {
	if t.d == nil || t.d.Metrics == nil {
		return
	}
	lag := newMeterLagCollector(t.now)
	if err := t.d.Metrics.Register(lag); err != nil {
		if already, ok := errors.AsType[prometheus.AlreadyRegisteredError](err); ok {
			if existing, ok := already.ExistingCollector.(*meterLagCollector); ok {
				lag = existing
			}
		}
	}
	t.meterLag = lag

	gc := prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "idekube_gc_last_success_timestamp_seconds",
		Help: "Unix timestamp of the last successful run of a background maintenance job.",
	}, []string{"job"})
	if err := t.d.Metrics.Register(gc); err != nil {
		if already, ok := errors.AsType[prometheus.AlreadyRegisteredError](err); ok {
			if existing, ok := already.ExistingCollector.(*prometheus.GaugeVec); ok {
				gc = existing
			}
		}
	}
	t.gcLastSuccess = gc
}

func (t *Teams) recordGCSuccess(job string) {
	if t != nil && t.gcLastSuccess != nil {
		t.gcLastSuccess.WithLabelValues(job).Set(float64(t.now().Unix()))
	}
}

func New(d *module.Deps, users *user.Users) *Teams {
	t := &Teams{d: d}
	t.registerMetrics()
	if d != nil && d.Bus != nil {
		d.Bus.Subscribe(plansTopic, func(context.Context) error {
			t.invalidatePlans()
			return nil
		})
	}
	users.OnCreate(t.createPersonal)
	users.OnDelete(t.leaveAll)
	return t
}

func notFound() error { return apierr.NotFound("not_found", "team not found") }

func validateName(name string) error {
	for _, r := range name {
		if unicode.IsControl(r) {
			return apierr.Invalid("name: must not contain control characters")
		}
	}
	return nil
}

// Lock serializes changes to what a team holds. Every mutation of a team's
// resources starts here, and reads the resource again after it. Lock order
// is always users -> teams (ascending UUID) -> resource rows.
func Lock(ctx context.Context, tx *db.Tx, id uuid.UUID) (store.Team, error) {
	team, err := store.New(tx).LockTeam(ctx, id)
	if db.IsNotFound(err) || err == nil && team.Status != "active" {
		return team, notFound()
	}
	return team, err
}

// LockAll locks all active teams among ids in ascending UUID order so
// operations spanning multiple teams never deadlock. Missing or inactive teams
// are omitted from the returned map.
func LockAll(ctx context.Context, tx *db.Tx, ids ...uuid.UUID) (map[uuid.UUID]store.Team, error) {
	unique := make([]uuid.UUID, 0, len(ids))
	for _, id := range ids {
		if id == uuid.Nil || slices.Contains(unique, id) {
			continue
		}
		unique = append(unique, id)
	}
	if len(unique) == 0 {
		return map[uuid.UUID]store.Team{}, nil
	}
	slices.SortFunc(unique, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	rows, err := store.New(tx).LockActiveTeams(ctx, unique)
	if err != nil {
		return nil, err
	}
	locked := make(map[uuid.UUID]store.Team, len(rows))
	for _, row := range rows {
		locked[row.ID] = row
	}
	return locked, nil
}

// Lock serializes changes to what a team holds. Every mutation of a team's
// resources starts here, and reads the resource again after it. Lock order
// is always team, then workspace, then volume.
func (t *Teams) Lock(ctx context.Context, tx *db.Tx, id uuid.UUID) (store.Team, error) {
	return Lock(ctx, tx, id)
}

// Personal returns the personal team of an account.
func Personal(ctx context.Context, tx *db.Tx, userID uuid.UUID) (uuid.UUID, error) {
	team, err := store.New(tx).PersonalTeam(ctx, &userID)
	if db.IsNotFound(err) {
		return uuid.Nil, notFound()
	}
	return team.ID, err
}

// LevelOf is what actor may do in a team, platform permissions included.
func LevelOf(ctx context.Context, tx *db.Tx, actor *authz.Principal, team uuid.UUID) (Level, error) {
	if actor.Can(Manage) {
		return Owner, nil
	}
	level, err := LevelIn(ctx, tx, team, actor.ID)
	if level == None && actor.Can(Read) {
		return Viewer, err
	}
	return level, err
}

// LevelIn is what membership alone lets a user do in a team.
func LevelIn(ctx context.Context, tx db.DBTX, team, user uuid.UUID) (Level, error) {
	role, err := store.New(tx).MemberRole(ctx, store.MemberRoleParams{TeamID: team, UserID: user})
	if db.IsNotFound(err) {
		return None, nil
	}
	return levels[role], err
}

// Authorize decides whether actor may see, or with write change, a resource
// of team that creator made. Platform permissions in override reach every team.
func Authorize(ctx context.Context, tx *db.Tx, actor *authz.Principal, team uuid.UUID, creator *uuid.UUID,
	write bool, override Override,
) error {
	if write && actor.Can(override.Manage) || !write && (actor.Can(override.Read) || actor.Can(override.Manage)) {
		return nil
	}
	level, err := LevelOf(ctx, tx, actor, team)
	if err != nil {
		return err
	}
	if level == None {
		return apierr.NotFound("not_found", "not found")
	}
	own := creator != nil && *creator == actor.ID
	mayWrite := level >= Admin || level == Member && own
	if write && !mayWrite {
		return apierr.Forbidden("forbidden", "only its creator or a team admin may change this")
	}
	return nil
}

// Held is who holds a resource of a team, as Fetch reads it.
type Held struct {
	Team    uuid.UUID
	Creator *uuid.UUID
	// Marked for deletion: still seen, no longer changed.
	Deleted bool
}

// Fetch reads a resource of a team for actor, as the API does: not found
// unless they may see it. With write, they must also be allowed to change
// it, and it is read again, locked, under the team's lock, so that what is
// changed is what holds now and nothing else changes it meanwhile; one
// marked for deletion meanwhile is not found.
func Fetch[T any](ctx context.Context, tx *db.Tx, teams *Teams, actor *authz.Principal, write bool, override Override,
	what string, read func(lock bool) (T, error), held func(T) Held,
) (T, error) {
	found, _, err := FetchWithTeam(ctx, tx, teams, actor, write, override, what, read, held)
	return found, err
}

// FetchWithTeam behaves like Fetch and also returns the locked team row when
// write is true so callers can pass it directly to Teams.Admit without taking
// the team row lock a second time.
func FetchWithTeam[T any](ctx context.Context, tx *db.Tx, teams *Teams, actor *authz.Principal, write bool, override Override,
	what string, read func(lock bool) (T, error), held func(T) Held,
) (T, store.Team, error) {
	var zero T
	var locked store.Team
	notFound := apierr.NotFound("not_found", "%s not found", what)
	found, err := read(false)
	if db.IsNotFound(err) {
		return zero, locked, notFound
	}
	if err != nil {
		return zero, locked, err
	}
	h := held(found)
	err = Authorize(ctx, tx, actor, h.Team, h.Creator, write, override)
	if apierr.IsNotFound(err) {
		return found, locked, notFound
	}
	if err != nil || !write {
		return found, locked, err
	}
	locked, err = teams.Lock(ctx, tx, h.Team)
	if err != nil {
		if apierr.IsNotFound(err) {
			return zero, store.Team{}, notFound
		}
		return zero, store.Team{}, err
	}
	if found, err = read(true); err != nil {
		if db.IsNotFound(err) {
			return zero, locked, notFound
		}
		return zero, locked, err
	}
	h = held(found)
	if h.Deleted {
		return found, locked, notFound
	}
	err = Authorize(ctx, tx, actor, h.Team, h.Creator, write, override)
	if apierr.IsNotFound(err) {
		return found, locked, notFound
	}
	return found, locked, err
}

// MayCreate checks that actor may create resources in team.
func MayCreate(ctx context.Context, tx *db.Tx, actor *authz.Principal, team uuid.UUID, override string) error {
	if actor.Can(override) {
		return nil
	}
	level, err := LevelOf(ctx, tx, actor, team)
	if err != nil {
		return err
	}
	if level == None {
		return notFound()
	}
	if level < Member {
		return apierr.Forbidden("forbidden", "viewers cannot create anything in this team")
	}
	return nil
}

func canReadBilling(actor *authz.Principal) bool {
	return actor.Can(BillingRead) || actor.Can(BillingManage) || actor.Can(BillingCredit) || actor.Can(BillingQuota)
}

func canReadAllTeams(actor *authz.Principal) bool {
	return actor.Can(Read) || canReadBilling(actor)
}

func canManageQuota(actor *authz.Principal) bool {
	return actor.Can(BillingQuota) || actor.Can(Manage)
}

// baselineQuota is a team's quota without any active temporary quota override:
// its own permanent quota, its effective plan's (temporary plan override,
// assigned baseline plan, or kind default), or the platform's for its kind.
func (t *Teams) baselineQuota(ctx context.Context, q db.DBTX, team store.Team) (Quota, string, error) {
	return t.baselineQuotaWith(ctx, q, team, t.cachedPlans)
}

func (t *Teams) baselineQuotaWith(ctx context.Context, q db.DBTX, team store.Team, loadPlans func(context.Context, db.DBTX) (plans, error)) (Quota, string, error) {
	raw := team.Quota
	source := "custom"
	if !set(raw) {
		source = "plan"
		effPlanID, _, err := t.effectivePlanID(ctx, q, team)
		if err != nil {
			return Quota{}, "", err
		}
		book, err := loadPlans(ctx, q)
		if err != nil {
			return Quota{}, "", err
		}
		if p := book.of(t, effPlanID, team.PersonalUserID != nil); p != nil {
			raw = p.Quota
		}
	}
	if !set(raw) {
		if team.PersonalUserID != nil {
			return Section.Of(t.d.Settings).PersonalQuota, "default", nil
		}
		return Section.Of(t.d.Settings).TeamQuota, "default", nil
	}
	quota := DefaultQuota()
	err := json.Unmarshal(raw, &quota)
	return quota, source, err
}

// quotaWithSource resolves a team's effective quota (active temporary override
// first, then baseline) along with where it comes from.
func (t *Teams) quotaWithSource(ctx context.Context, q db.DBTX, team store.Team) (Quota, string, error) {
	return t.quotaWithSourceUsing(ctx, q, team, t.cachedPlans)
}

func (t *Teams) quotaWithSourceUsing(ctx context.Context, q db.DBTX, team store.Team, loadPlans func(context.Context, db.DBTX) (plans, error)) (Quota, string, error) {
	ov, err := t.activeQuotaOverride(ctx, q, team.ID)
	if err != nil {
		return Quota{}, "", err
	}
	if ov != nil && set(ov.Quota) {
		quota := DefaultQuota()
		err := json.Unmarshal(ov.Quota, &quota)
		return quota, "override", err
	}
	return t.baselineQuotaWith(ctx, q, team, loadPlans)
}

// set tells whether a JSON column holds a value.
func set(raw json.RawMessage) bool { return len(raw) > 0 && string(raw) != "null" }

func toInt32Ptr(v *int) *int32 {
	if v == nil {
		return nil
	}
	n := int32(*v)
	return &n
}

func toIntPtr(v *int32) *int {
	if v == nil {
		return nil
	}
	n := int(*v)
	return &n
}

// TeamLimit is how many shared teams an account may own and where that limit comes from.
type TeamLimit struct {
	Owned  int64  `json:"owned" doc:"Shared teams the account currently owns."`
	Limit  int    `json:"limit" doc:"Shared teams the account may own; administrators are not limited."`
	Source string `json:"source" enum:"override,custom,plan,default" doc:"Where the limit comes from: override (an active temporary override), custom (on the personal team), plan (its assigned or default personal plan), or default (the platform setting)."`
	Custom *int   `json:"custom" nullable:"true" doc:"The personal team's own permanent override; null inherits its plan or the platform default."`
}

// resolveMaxOwnedTeams resolves an account's shared-team limit in order:
// personal team override -> assigned plan -> default personal plan -> platform setting.
func resolveMaxOwnedTeams(book plans, custom *int32, planID *uuid.UUID, fallback int) (int, string) {
	if custom != nil {
		return int(*custom), "custom"
	}
	if planID != nil {
		if p := book.byID[*planID]; p != nil && p.MaxOwnedTeams != nil {
			return int(*p.MaxOwnedTeams), "plan"
		}
	}
	if p := book.byDefault["personal"]; p != nil && p.MaxOwnedTeams != nil {
		return int(*p.MaxOwnedTeams), "plan"
	}
	return fallback, "default"
}

func (t *Teams) maxOwnedTeamsWith(ctx context.Context, q db.DBTX, personal store.Team, loadPlans func(context.Context, db.DBTX) (plans, error)) (int, string, error) {
	ov, err := t.activeQuotaOverride(ctx, q, personal.ID)
	if err != nil {
		return 0, "", err
	}
	if ov != nil && ov.MaxOwnedTeams != nil {
		return int(*ov.MaxOwnedTeams), "override", nil
	}
	effPlanID, _, err := t.effectivePlanID(ctx, q, personal)
	if err != nil {
		return 0, "", err
	}
	book, err := loadPlans(ctx, q)
	if err != nil {
		return 0, "", err
	}
	limit, source := resolveMaxOwnedTeams(book, personal.MaxOwnedTeams, effPlanID, Section.Of(t.d.Settings).MaxOwnedTeams)
	return limit, source, nil
}

func (t *Teams) maxOwnedTeamsOf(ctx context.Context, q db.DBTX, personal store.Team) (int, string, error) {
	return t.maxOwnedTeamsWith(ctx, q, personal, t.cachedPlans)
}

// effectiveMaxOwnedTeams resolves the shared-team ownership limit for userID
// via their personal team, reading plans directly from q (bypassing the
// in-memory plan cache) so ownership admission sees the latest plan.
func (t *Teams) effectiveMaxOwnedTeams(ctx context.Context, q db.DBTX, userID uuid.UUID) (int, string, error) {
	personal, err := store.New(q).PersonalTeam(ctx, &userID)
	if db.IsNotFound(err) {
		book, perr := t.planCache.read(ctx, q)
		if perr != nil {
			return 0, "", perr
		}
		limit, source := resolveMaxOwnedTeams(book, nil, nil, Section.Of(t.d.Settings).MaxOwnedTeams)
		return limit, source, nil
	}
	if err != nil {
		return 0, "", err
	}
	return t.maxOwnedTeamsWith(ctx, q, personal, t.planCache.read)
}

func personalTeamID(ctx context.Context, q db.DBTX, userID uuid.UUID) (uuid.UUID, bool, error) {
	personal, err := store.New(q).PersonalTeam(ctx, &userID)
	if db.IsNotFound(err) {
		return uuid.Nil, false, nil
	}
	if err != nil {
		return uuid.Nil, false, err
	}
	if personal.Status != "active" {
		return uuid.Nil, false, nil
	}
	return personal.ID, true, nil
}

// admitOwnedTeam enforces effectiveMaxOwnedTeams for userID becoming the owner
// of another shared team. Pass target when already resolved (e.g. actor == userID);
// otherwise it resolves userID's live grants on tx without rejecting disabled accounts.
func (t *Teams) admitOwnedTeam(ctx context.Context, tx *db.Tx, userID uuid.UUID, target *authz.Principal) error {
	if target == nil {
		u, err := user.Get(ctx, tx, userID, false)
		if err != nil && !apierr.IsNotFound(err) {
			return err
		}
		if err == nil {
			p, err := user.Principal(ctx, tx, u)
			if err != nil {
				return err
			}
			target = p
		}
	}
	if target != nil && target.Can(Manage) {
		return nil
	}
	owned, err := store.New(tx).CountOwnedSharedTeams(ctx, userID)
	if err != nil {
		return err
	}
	limit, _, err := t.effectiveMaxOwnedTeams(ctx, tx, userID)
	if err != nil {
		return err
	}
	if owned >= int64(limit) {
		return apierr.QuotaExceeded("teams", "you may own at most %d teams", limit)
	}
	return nil
}

// Delta is extra use of one quota dimension. Held, when positive, is what the
// resource already accounts for in the team's current usage (e.g. a running
// workspace being restarted), so re-admission checks the resource against the
// live quota without double-counting it.
type Delta struct {
	Dimension string
	N         int64
	Held      int64
}

// Admit fails if adding delta would exceed the team's quota, or the limits
// of the member who made what grows, reporting the first dimension in the
// order given, or if starting compute would spend credit the team does not
// have. Call it after Lock.
func (t *Teams) Admit(ctx context.Context, tx *db.Tx, team store.Team, creator *uuid.UUID, compute bool, delta ...Delta) error {
	var (
		planBook   plans
		loadedBook bool
	)
	strictPlans := func(ctx context.Context, q db.DBTX) (plans, error) {
		if loadedBook {
			return planBook, nil
		}
		var err error
		planBook, err = t.plans(ctx, q)
		if err != nil {
			return plans{}, err
		}
		loadedBook = true
		return planBook, nil
	}
	quota, _, err := t.quotaWithSourceUsing(ctx, tx, team, strictPlans)
	if err != nil {
		return err
	}
	used, err := t.d.Ownership.Usage(ctx, tx, team.ID, nil)
	if err != nil {
		return err
	}
	for _, extra := range delta {
		if extra.Dimension == "storage_mb" && extra.N > 0 && Frozen(team) && BillingSection.Of(t.d.Settings).Enforce {
			return apierr.New(402, "storage_frozen",
				"the team has had no credit for too long: its volumes are kept, but none is made or grown until it has credit again")
		}
		limit, limited := quota.of(extra.Dimension)
		requested := extra.Held + extra.N
		if limited && (extra.N > 0 || extra.Held > 0) && requested > 0 {
			base := max(0, used[extra.Dimension]-extra.Held)
			if requested > limit-base {
				return apierr.QuotaExceeded(extra.Dimension, "%s quota exceeded: %d used + %d requested > %d",
					extra.Dimension, base, requested, limit)
			}
		}
	}
	if err := t.admitMember(ctx, tx, team, creator, delta); err != nil {
		return err
	}
	if !compute || !BillingSection.Of(t.d.Settings).Enforce {
		return t.wakeIfIdle(ctx, tx, team, used, compute, delta)
	}
	if _, err := t.expireTeam(ctx, tx, team.ID, t.now()); err != nil {
		return err
	}
	book, err := strictPlans(ctx, tx)
	if err != nil {
		return err
	}
	credit, err := t.creditWith(ctx, tx, book, team)
	if err != nil {
		return err
	}
	if reason := credit.exhausted(); reason != "" {
		return apierr.New(402, "insufficient_credit", "%s", reason)
	}
	return t.wakeIfIdle(ctx, tx, team, used, compute, delta)
}

func (t *Teams) wakeIfIdle(ctx context.Context, tx *db.Tx, team store.Team, used map[string]int64, compute bool, delta []Delta) error {
	if !team.MeteredIdle {
		return nil
	}
	hasStorage := used["storage_mb"] > 0 || used["archive_mb"] > 0
	if hasStorage {
		// Teams with passive storage stay on the 15m idle cadence unless compute
		// starts; when compute starts, keep metered_at intact so accrued storage
		// is billed on the next active tick.
		if !compute {
			return nil
		}
		return store.New(tx).ClearTeamMeterIdle(ctx, team.ID)
	}
	growing := compute
	for _, extra := range delta {
		if extra.N > 0 {
			growing = true
			break
		}
	}
	if !growing {
		return nil
	}
	return store.New(tx).WakeTeamMetering(ctx, store.WakeTeamMeteringParams{
		ID:        team.ID,
		MeteredAt: t.now(),
	})
}

// Usage is what a team holds against its quota.
type Usage struct {
	Quota Quota `json:"quota"`
	Used  Quota `json:"used"`
}

func (t *Teams) create(ctx context.Context, tx *db.Tx, name, description string, personal *uuid.UUID, owner uuid.UUID) (store.Team, error) {
	q := store.New(tx)
	team, err := q.CreateTeam(ctx, store.CreateTeamParams{Name: name, Description: description, PersonalUserID: personal})
	if err != nil {
		return team, err
	}
	if err := q.AddMember(ctx, store.AddMemberParams{TeamID: team.ID, UserID: owner, Role: "owner"}); err != nil {
		return team, err
	}
	return team, t.grantInitial(ctx, tx, team)
}

// Create makes a shared team with its owner, e.g. for a course of an LMS.
func (t *Teams) Create(ctx context.Context, tx *db.Tx, name, description string, owner uuid.UUID) (store.Team, error) {
	return t.create(ctx, tx, name, description, nil, owner)
}

// Join makes someone a member of a team with a role, which changes the role
// of a member already; an owner stays one.
func (t *Teams) Join(ctx context.Context, tx *db.Tx, team, user uuid.UUID, role string) error {
	return store.New(tx).JoinTeam(ctx, store.JoinTeamParams{TeamID: team, UserID: user, Role: role})
}

// Members counts the members of a team with a role.
// Owners lists who owns a team, to be told what concerns it whole.
func Owners(ctx context.Context, q db.DBTX, team uuid.UUID) ([]uuid.UUID, error) {
	return store.New(q).ListOwners(ctx, team)
}

func (t *Teams) Members(ctx context.Context, tx *db.Tx, team uuid.UUID, role string) (int64, error) {
	return store.New(tx).CountMembers(ctx, store.CountMembersParams{TeamID: team, Role: role})
}

// SetQuota gives a team a quota of its own; the caller holds its lock.
func (t *Teams) SetQuota(ctx context.Context, tx *db.Tx, team uuid.UUID, quota Quota) error {
	raw, err := json.Marshal(quota)
	if err != nil {
		return err
	}
	return store.New(tx).SetTeamQuota(ctx, store.SetTeamQuotaParams{ID: team, Quota: raw})
}

func (t *Teams) createPersonal(ctx context.Context, tx *db.Tx, u userstore.User) error {
	_, err := t.create(ctx, tx, u.Username, "", &u.ID, u.ID)
	return err
}

// markDeleting schedules a team and everything it holds for deletion.
func (t *Teams) markDeleting(ctx context.Context, tx *db.Tx, team store.Team) error {
	if err := store.New(tx).MarkTeamDeleting(ctx, team.ID); err != nil {
		return err
	}
	return t.d.Ownership.Release(ctx, tx, team.ID)
}

func save(ctx context.Context, tx *db.Tx, team store.Team) (store.Team, error) {
	return store.New(tx).UpdateTeam(ctx, store.UpdateTeamParams{
		ID: team.ID, Name: team.Name, Description: team.Description, Quota: team.Quota,
		CreditPolicy: team.CreditPolicy, Status: team.Status, MemberQuota: team.MemberQuota,
		MaxOwnedTeams: team.MaxOwnedTeams,
	})
}

// leaveAll takes an account under deletion out of every team. Its personal
// team goes; a shared team it was the last owner of passes to the most
// senior remaining active member within their owned-team limit, or goes when
// nobody eligible remains.
func (t *Teams) leaveAll(ctx context.Context, tx *db.Tx, u userstore.User) error {
	q := store.New(tx)
	personal, personalErr := q.PersonalTeam(ctx, &u.ID)
	if personalErr != nil && !db.IsNotFound(personalErr) {
		return personalErr
	}
	memberships, err := q.SharedMembershipsOf(ctx, u.ID)
	if err != nil {
		return err
	}
	lockIDs := make([]uuid.UUID, 0, len(memberships)+1)
	if personalErr == nil && personal.Status == "active" {
		lockIDs = append(lockIDs, personal.ID)
	}
	// Pre-lock candidate successors' personal teams across all shared memberships
	// so a concurrent promotion of u to sole owner before LockAll still has its
	// candidates serialized in ascending UUID order.
	sharedIDs := make([]uuid.UUID, 0, len(memberships))
	for _, m := range memberships {
		lockIDs = append(lockIDs, m.TeamID)
		sharedIDs = append(sharedIDs, m.TeamID)
	}
	if len(sharedIDs) > 0 {
		candidates, err := q.CandidateMembersOfTeams(ctx, store.CandidateMembersOfTeamsParams{
			TeamIds: sharedIDs, UserID: u.ID,
		})
		if err != nil {
			return err
		}
		if len(candidates) > 0 {
			personalIDs, err := q.PersonalTeamsOf(ctx, candidates)
			if err != nil {
				return err
			}
			lockIDs = append(lockIDs, personalIDs...)
		}
	}
	locked, err := LockAll(ctx, tx, lockIDs...)
	if err != nil {
		return err
	}
	if personalErr == nil {
		if pt, ok := locked[personal.ID]; ok {
			if err := t.markDeleting(ctx, tx, pt); err != nil {
				return err
			}
		}
	}
	for _, m := range memberships {
		team, ok := locked[m.TeamID]
		if !ok {
			continue
		}
		if err := t.leaveLocked(ctx, tx, team, u.ID); err != nil {
			return err
		}
	}
	return nil
}

// leaveLocked removes a member from an already-locked team, handing the team on
// when it was the last owner to the most senior remaining active member within
// effectiveMaxOwnedTeams.
func (t *Teams) leaveLocked(ctx context.Context, tx *db.Tx, team store.Team, userID uuid.UUID) error {
	q := store.New(tx)
	role, err := q.MemberRole(ctx, store.MemberRoleParams{TeamID: team.ID, UserID: userID})
	if db.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if role == "owner" {
		owners, err := q.CountOwners(ctx, team.ID)
		if err != nil {
			return err
		}
		if owners == 1 {
			candidates, err := q.Successors(ctx, store.SuccessorsParams{TeamID: team.ID, UserID: userID})
			if err != nil {
				return err
			}
			promoted := false
			for _, successor := range candidates {
				u, err := user.Get(ctx, tx, successor, false)
				if apierr.IsNotFound(err) || err == nil && u.Status != "active" {
					continue
				}
				if err != nil {
					return err
				}
				p, err := user.Principal(ctx, tx, u)
				if err != nil {
					return err
				}
				err = t.admitOwnedTeam(ctx, tx, successor, p)
				if err == nil {
					if err := q.SetMemberRole(ctx, store.SetMemberRoleParams{TeamID: team.ID, UserID: successor, Role: "owner"}); err != nil {
						return err
					}
					promoted = true
					break
				}
				var apiErr *apierr.Error
				if errors.As(err, &apiErr) && apiErr.Status == http.StatusUnprocessableEntity {
					continue
				}
				return err
			}
			if !promoted {
				if err := t.markDeleting(ctx, tx, team); err != nil {
					return err
				}
			}
		}
	}
	return q.RemoveMember(ctx, store.RemoveMemberParams{TeamID: team.ID, UserID: userID})
}

func (t *Teams) delete(ctx context.Context, tx *db.Tx, actor *authz.Principal, team store.Team) error {
	if team.PersonalUserID != nil {
		return apierr.Forbidden("personal_team", "a personal team goes with its account")
	}
	if err := t.markDeleting(ctx, tx, team); err != nil {
		return err
	}
	return t.d.Audit.Record(audit.WithTeam(ctx, team.ID), tx, actor, "team.delete", team.ID.String(), audit.Detail{"name": team.Name})
}

// CollectDeleted removes teams under deletion once nothing they held remains.
func (t *Teams) CollectDeleted(ctx context.Context, job *jobs.Job) error {
	collected := 0
	err := db.In(ctx, t.d.Pool, func(tx *db.Tx) error {
		ids, err := store.New(tx).ListDeletingTeams(ctx)
		if err != nil {
			return err
		}
		for _, id := range ids {
			err := tx.Nested(ctx, func(tx *db.Tx) error { return store.New(tx).DeleteTeam(ctx, id) })
			if db.IsForeignKeyViolation(err) {
				continue
			}
			if err != nil {
				return err
			}
			collected++
		}
		return nil
	})
	if job != nil {
		job.Result = map[string]int{"collected": collected}
	}
	if err == nil {
		t.recordGCSuccess("team.collect_deleted")
	}
	return err
}

// Prune removes terminal team requests and expired/revoked quota and plan
// overrides older than retentionWindow in bounded batches.
func (t *Teams) Prune(ctx context.Context, job *jobs.Job) error {
	before := t.now().UTC().Add(-retentionWindow)
	q := store.New(t.d.Pool)
	pruneAll := func(step func() (int64, error)) (int64, error) {
		var total int64
		for {
			n, err := step()
			total += n
			if err != nil || n < pruneBatch {
				return total, err
			}
		}
	}
	qo, err := pruneAll(func() (int64, error) {
		return q.PruneQuotaOverrides(ctx, store.PruneQuotaOverridesParams{Before: before, Lim: pruneBatch})
	})
	if err != nil {
		return err
	}
	po, err := pruneAll(func() (int64, error) {
		return q.PrunePlanOverrides(ctx, store.PrunePlanOverridesParams{Before: before, Lim: pruneBatch})
	})
	if err != nil {
		return err
	}
	reqs, err := pruneAll(func() (int64, error) {
		return q.PruneRequests(ctx, store.PruneRequestsParams{Before: before, Lim: pruneBatch})
	})
	if job != nil {
		job.Result = map[string]int64{
			"quota_overrides": qo,
			"plan_overrides":  po,
			"requests":        reqs,
		}
	}
	if err == nil {
		t.recordGCSuccess("team.prune")
	}
	return err
}

var permissions = []authz.Permission{
	{Name: Create, Description: "Create shared teams, up to the configured number."},
	{Name: Read, Description: "See every team, its members and what it holds."},
	{Name: Manage, Description: "Act as an owner of every team, and manage team membership and deletion."},
	{Name: BillingRead, Description: "See the credits, spending, plans and requests of every team."},
	{Name: BillingCredit, Description: "Grant credits to a team or take them back."},
	{Name: BillingQuota, Description: "Set team resource quotas, credit policies, owned-team limits and temporary quota overrides."},
	{Name: BillingManage, Description: "Make plans with scheduled credit grants, give them to teams permanently or temporarily, and decide what teams ask for."},
}

func (t *Teams) Module() *module.Module {
	return &module.Module{
		Name:       "team",
		Migrations: module.Migrations(migrations),
		Actions: []string{
			"team.create", "team.update", "team.delete", "team.member_add", "team.member_update", "team.member_remove",
			"team.credit", "team.member_quota", "team.invite", "team.invitation_withdraw", "team.invitation_accept",
			"team.invitation_decline", "team.plan_create", "team.plan_update", "team.plan_delete", "team.plan_assign",
			"team.plan_override_set", "team.plan_override_revoke",
			"team.request", "team.request_withdraw", "team.request_approve", "team.request_reject",
			"team.quota_override_set", "team.quota_override_revoke",
		},
		Routes:   t.routes,
		Events:   []string{"team.credit_low", "team.credit_exhausted", "team.credit_frozen", quotaOverrideExpiredEvent, planOverrideExpiredEvent, "team.invited", requested, approved, rejected},
		Notices:  slices.Concat(notices, t.invitationNotices(), requestNotices),
		Settings: []settings.Entry{Section, BillingSection},
		Public: module.Tells(func(context.Context, db.DBTX) (Public, error) {
			return Public{
				Prices: t.PriceList(), CreditEnforced: BillingSection.Of(t.d.Settings).Enforce,
				InviteByEmail: t.d.Notices.Mailed(invitedKind),
				MaxOwnedTeams: Section.Of(t.d.Settings).MaxOwnedTeams,
			}, nil
		}),
		Permissions: permissions,
		Constraints: map[string]*apierr.Error{
			"uq_team_plans_name":          apierr.Conflict("plan_exists", "a plan of this name exists"),
			"fk_teams_plan_id_team_plans": apierr.Conflict("plan_in_use", "teams were given this plan: give them another first"),
			"uq_team_requests_pending":    apierr.Conflict("request_pending", "the team has a request waiting already"),
			"uq_team_plans_default_for":   apierr.Conflict("plan_default_taken", "another plan just became the default of this kind of team"),
		},
		Grants: map[string][]string{
			authz.Default:   {Create},
			"admin":         {Create, Read, Manage, BillingRead, BillingCredit, BillingQuota, BillingManage},
			"billing_admin": {Read, BillingRead, BillingCredit, BillingQuota, BillingManage},
			"operator":      {Read},
			"monitor":       {Read, BillingRead},
			"hr":            {Read},
			"auditor":       {Read, BillingRead},
		},
		Jobs: []jobs.Kind{
			{Name: "team.collect_deleted", Every: 30 * time.Second, Run: t.CollectDeleted},
			{Name: "team.meter", Every: time.Minute, Priority: jobs.PriorityHigh, Run: t.Meter},
			{Name: "team.allowances", Every: 10 * time.Minute, Timeout: 30 * time.Minute, Priority: jobs.PriorityHigh, Run: t.Allowances},
			{Name: "team.expire_credits", Every: time.Minute, Timeout: 30 * time.Minute, Priority: jobs.PriorityLow, Run: t.ExpireCredits},
			{Name: "team.expire_quota_overrides", Every: time.Minute, Run: t.ExpireQuotaOverrides},
			{Name: "team.expire_plan_overrides", Every: time.Minute, Run: t.ExpirePlanOverrides},
			{Name: creditSchedulesJob, Every: time.Minute, Run: t.DispatchCreditSchedules},
			{Name: creditScheduleRunJob, Timeout: 30 * time.Minute, Priority: jobs.PriorityLow, Run: t.RunCreditSchedule},
			{Name: "team.prune_invitations", Every: 24 * time.Hour, Priority: jobs.PriorityLow, Run: t.pruneInvitations},
			{Name: "team.prune", Every: 24 * time.Hour, Timeout: 30 * time.Minute, Priority: jobs.PriorityLow, Run: t.Prune},
		},
	}
}

// Public is what using the platform costs.
type Public struct {
	Prices         map[string]float64 `json:"prices" doc:"Credits per unit of each quota dimension and hour."`
	CreditEnforced bool               `json:"credit_enforced" doc:"Whether teams without credit cannot run compute."`
	InviteByEmail  bool               `json:"invite_by_email" doc:"Whether people are invited to teams by address: only while invitations are sent by email."`
	MaxOwnedTeams  int                `json:"max_owned_teams" doc:"Default shared teams one account may own unless overridden by a plan or personal team."`
}

// Belonging is the team a resource belongs to, as lists show it.
type Belonging struct {
	TeamName string `json:"team_name"`
	Personal bool   `json:"personal" doc:"Whether it belongs to its creator's personal team."`
}

// Belongings names the teams among ids.
func Belongings(ctx context.Context, q db.DBTX, ids []uuid.UUID) (map[uuid.UUID]Belonging, error) {
	rows, err := store.New(q).TeamNames(ctx, ids)
	out := make(map[uuid.UUID]Belonging, len(rows))
	for _, row := range rows {
		out[row.ID] = Belonging{TeamName: row.Name, Personal: row.Personal}
	}
	return out, err
}

// Limits caps what one member of a team makes; a dimension not set is not
// limited.
type Limits struct {
	Workspaces *int64 `json:"workspaces,omitempty" required:"false" minimum:"0"`
	CPUm       *int64 `json:"cpu_m,omitempty" required:"false" unit:"millicores" minimum:"0"`
	MemoryMB   *int64 `json:"memory_mb,omitempty" required:"false" unit:"mebibytes" minimum:"0"`
	StorageMB  *int64 `json:"storage_mb,omitempty" required:"false" unit:"mebibytes" minimum:"0"`
	GPU        *int64 `json:"gpu,omitempty" required:"false" minimum:"0"`
}

func (l Limits) of(dimension string) (int64, bool) {
	limit := map[string]*int64{
		"workspaces": l.Workspaces, "cpu_m": l.CPUm, "memory_mb": l.MemoryMB, "storage_mb": l.StorageMB, "gpu": l.GPU,
	}[dimension]
	if limit == nil {
		return 0, false
	}
	return *limit, true
}

func limitsOf(raw []byte) (*Limits, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var l Limits
	return &l, json.Unmarshal(raw, &l)
}

// memberLimits are what limit a member of a team: their own, or else the
// team's default; nil for one who is not limited.
func memberLimits(team store.Team, role string, own []byte) (*Limits, error) {
	if levels[role] >= Admin {
		return nil, nil
	}
	if l, err := limitsOf(own); l != nil || err != nil {
		return l, err
	}
	return limitsOf(team.MemberQuota)
}

// admitMember fails if adding delta would take what creator made in the
// team past their limits.
func (t *Teams) admitMember(ctx context.Context, tx *db.Tx, team store.Team, creator *uuid.UUID, delta []Delta) error {
	if creator == nil || team.PersonalUserID != nil {
		return nil
	}
	member, err := store.New(tx).MemberQuota(ctx, store.MemberQuotaParams{TeamID: team.ID, UserID: *creator})
	if db.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	limits, err := memberLimits(team, member.Role, member.Quota)
	if err != nil || limits == nil {
		return err
	}
	used, err := t.d.Ownership.Usage(ctx, tx, team.ID, creator)
	if err != nil {
		return err
	}
	for _, extra := range delta {
		limit, limited := limits.of(extra.Dimension)
		requested := extra.Held + extra.N
		if limited && (extra.N > 0 || extra.Held > 0) && requested > 0 {
			base := max(0, used[extra.Dimension]-extra.Held)
			if requested > limit-base {
				return apierr.New(http.StatusUnprocessableEntity, "member_quota_exceeded."+extra.Dimension,
					"your %s in this team would exceed what each member may have: %d used + %d requested > %d",
					extra.Dimension, base, requested, limit)
			}
		}
	}
	return nil
}
