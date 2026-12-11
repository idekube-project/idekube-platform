// Package backup takes backups of the platform's database to the object
// store, on a Proxmox-style calendar schedule and on demand, and prunes old
// backups using a Proxmox-style retention policy. What a backup holds is
// restored with `idekube restore`, into a database of the release that took it.
package backup

import (
	"cmp"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/valkey-io/valkey-go"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/audit"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	"github.com/idekube-project/idekube-platform/backend/core/logging"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/objectstore"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
	"github.com/idekube-project/idekube-platform/backend/modules/backup/store"
)

const (
	Name   = "backup"
	Manage = "backup:manage"
	// The job that takes a backup.
	take = "backup.take"
	// The job that removes backups beyond the retention policy.
	prune = "backup.prune"
	// How long a link to download a backup lasts.
	downloadTTL = 15 * time.Minute
	// How long finishing a run or deleting a failed upload may take after cancellation.
	cleanupTimeout = 15 * time.Second
	// Grace window for a due scheduled slot so slight job jitter does not skip it,
	// while a restart hours later never backfills stale runs.
	scheduleWindow = 5 * time.Minute
	// Minimum age before an untracked object under backups/ is deleted as an orphan.
	orphanGrace = time.Hour
	// How long pruned/failed backup_runs history rows are retained.
	oldRunRetentionDays = 90
	// Long timeout for large database snapshots.
	takeTimeout = 2 * time.Hour
)

//go:embed migrations/*.sql
var migrations embed.FS

type Settings struct {
	SchedulePreset string    `json:"schedule_preset" enum:"off,hourly,daily,weekly,monthly,custom" doc:"When automatic backups run: a preset or a custom Proxmox/systemd OnCalendar schedule."`
	Schedule       string    `json:"schedule" when:"schedule_preset=custom" doc:"Proxmox/systemd OnCalendar expression, e.g. daily, 02:00, *:0/15, mon..fri 03:30, or *-*-01 00:00."`
	Timezone       string    `json:"timezone" doc:"IANA time zone for the backup schedule and retention buckets, e.g. UTC or Asia/Shanghai."`
	Retention      Retention `json:"retention" doc:"How many backups to keep in each time bucket (Proxmox prune-backups policy). All zeros keeps every backup."`
}

// EffectiveSchedule returns the active OnCalendar expression, or empty when disabled.
func (s Settings) EffectiveSchedule() string {
	switch s.SchedulePreset {
	case "", "off":
		return ""
	case "custom":
		return strings.TrimSpace(s.Schedule)
	default:
		return s.SchedulePreset
	}
}

// Location returns the configured IANA timezone, defaulting to UTC.
func (s Settings) Location() (*time.Location, error) {
	tz := strings.TrimSpace(s.Timezone)
	if tz == "" {
		return time.UTC, nil
	}
	return time.LoadLocation(tz)
}

func (s Settings) Validate() error {
	if _, err := s.Location(); err != nil {
		return fmt.Errorf("timezone: invalid IANA time zone %q", s.Timezone)
	}
	if s.SchedulePreset == "custom" {
		expr := strings.TrimSpace(s.Schedule)
		if expr == "" {
			return errors.New("schedule: expression is required when schedule_preset is custom")
		}
		if _, err := ParseSchedule(expr); err != nil {
			return err
		}
	} else if expr := s.EffectiveSchedule(); expr != "" {
		if _, err := ParseSchedule(expr); err != nil {
			return err
		}
	}
	return nil
}

func legacyScheduleFromHours(hours int) (preset, expr string) {
	switch {
	case hours <= 0:
		return "off", ""
	case hours == 1:
		return "hourly", ""
	case hours == 24:
		return "daily", ""
	case hours == 168:
		return "weekly", ""
	case hours < 24:
		return "custom", fmt.Sprintf("0/%d:00", hours)
	case hours%24 == 0:
		return "custom", fmt.Sprintf("*-*-1/%d 00:00", max(1, hours/24))
	default:
		return "daily", ""
	}
}

func intFromAny(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case int64:
		return int(n), true
	case float64:
		return int(n), true
	case json.Number:
		i, err := n.Int64()
		return int(i), err == nil
	default:
		return 0, false
	}
}

// NormalizeDoc migrates legacy every_hours and keep settings into the
// Proxmox-style schedule and retention structure.
func (Settings) NormalizeDoc(doc settings.Doc) settings.Doc {
	if doc == nil {
		return nil
	}
	out := maps.Clone(doc)
	if raw, ok := out["every_hours"]; ok {
		if _, hasPreset := out["schedule_preset"]; !hasPreset {
			if hours, ok := intFromAny(raw); ok {
				preset, expr := legacyScheduleFromHours(hours)
				out["schedule_preset"] = preset
				out["schedule"] = expr
			}
		}
		delete(out, "every_hours")
	}
	if raw, ok := out["keep"]; ok {
		if _, hasRet := out["retention"]; !hasRet {
			if keep, ok := intFromAny(raw); ok && keep >= 0 {
				out["retention"] = settings.Doc{
					"keep_last":    keep,
					"keep_hourly":  0,
					"keep_daily":   0,
					"keep_weekly":  0,
					"keep_monthly": 0,
					"keep_yearly":  0,
				}
			}
		}
		delete(out, "keep")
	}
	return out
}

// UnmarshalJSON migrates legacy every_hours and keep fields on load.
func (s *Settings) UnmarshalJSON(data []byte) error {
	var doc settings.Doc
	if err := json.Unmarshal(data, &doc); err != nil {
		return err
	}
	if doc == nil {
		return nil
	}
	normalized, err := json.Marshal(Settings{}.NormalizeDoc(doc))
	if err != nil {
		return err
	}
	type plain Settings
	return json.Unmarshal(normalized, (*plain)(s))
}

var Section = settings.New(Name, "Backups", func() Settings {
	return Settings{
		SchedulePreset: "daily",
		Timezone:       "UTC",
		Retention:      Retention{KeepDaily: 7},
	}
})

type runStore interface {
	abandoned(ctx context.Context) error
	lastScheduled(ctx context.Context) (time.Time, error)
	startRun(ctx context.Context, actor string) (store.BackupRun, error)
	setRunName(ctx context.Context, id int64, name string) error
	finishDone(ctx context.Context, arg store.FinishRunParams) error
	finishFailed(ctx context.Context, arg store.FinishRunParams) error
	listDone(ctx context.Context) ([]store.BackupRun, error)
	listActiveNames(ctx context.Context) ([]string, error)
	listOrphanCandidateNames(ctx context.Context) ([]string, error)
	pruned(ctx context.Context, id int64) error
	pruneOldRuns(ctx context.Context, days int32) (int64, error)
}

type pgRunStore struct {
	d *module.Deps
}

func (p pgRunStore) abandoned(ctx context.Context) error { return store.New(p.d.Pool).Abandoned(ctx) }
func (p pgRunStore) lastScheduled(ctx context.Context) (time.Time, error) {
	return store.New(p.d.Pool).LastScheduledRun(ctx)
}
func (p pgRunStore) startRun(ctx context.Context, actor string) (store.BackupRun, error) {
	return store.New(p.d.Pool).StartRun(ctx, actor)
}

// RunStatus is the explicit lifecycle state of a backup_runs row.
type RunStatus string

const (
	StatusRunning RunStatus = "running"
	StatusDone    RunStatus = "done"
	StatusFailed  RunStatus = "failed"
	StatusPruned  RunStatus = "pruned"
)

var errRunNotRunning = errors.New("backup run is no longer in running state")

func (p pgRunStore) setRunName(ctx context.Context, id int64, name string) error {
	n, err := store.New(p.d.Pool).SetRunName(ctx, store.SetRunNameParams{ID: id, Name: name})
	if err != nil {
		return err
	}
	if n == 0 {
		return errRunNotRunning
	}
	return nil
}
func (p pgRunStore) finishFailed(ctx context.Context, arg store.FinishRunParams) error {
	_, err := store.New(p.d.Pool).FinishRun(ctx, arg)
	return err
}
func (p pgRunStore) finishDone(ctx context.Context, arg store.FinishRunParams) error {
	// Mark the run done and enqueue retention pruning atomically, so prune
	// failures retry independently without re-dumping the database.
	return db.In(ctx, p.d.Pool, func(tx *db.Tx) error {
		n, err := store.New(tx).FinishRun(ctx, arg)
		if err != nil {
			return err
		}
		if n == 0 {
			return errRunNotRunning
		}
		_, err = p.d.Jobs.Enqueue(ctx, tx, prune, nil, jobs.Options{Key: jobs.ScheduleKey(prune)})
		return err
	})
}
func (p pgRunStore) listDone(ctx context.Context) ([]store.BackupRun, error) {
	return store.New(p.d.Pool).ListDoneRuns(ctx)
}
func (p pgRunStore) listActiveNames(ctx context.Context) ([]string, error) {
	return store.New(p.d.Pool).ListActiveRunNames(ctx)
}
func (p pgRunStore) listOrphanCandidateNames(ctx context.Context) ([]string, error) {
	return store.New(p.d.Pool).ListOrphanCandidateNames(ctx)
}
func (p pgRunStore) pruned(ctx context.Context, id int64) error {
	return store.New(p.d.Pool).Pruned(ctx, id)
}
func (p pgRunStore) pruneOldRuns(ctx context.Context, days int32) (int64, error) {
	return store.New(p.d.Pool).PruneOldRuns(ctx, days)
}

type Backups struct {
	d        *module.Deps
	runs     runStore
	readPool func() *pgxpool.Pool
	take     func(ctx context.Context, w io.Writer) (Manifest, error)
	now      func() time.Time
}

func newBackups(d *module.Deps) *Backups {
	b := &Backups{
		d:    d,
		runs: pgRunStore{d: d},
		now:  time.Now,
	}
	b.take = func(ctx context.Context, w io.Writer) (Manifest, error) {
		pool := d.Pool
		if b.readPool != nil {
			if rp := b.readPool(); rp != nil {
				pool = rp
			}
		}
		return Take(ctx, pool, w)
	}
	return b
}

func New(d *module.Deps) *module.Module {
	b := newBackups(d)
	return &module.Module{
		Name:        Name,
		Migrations:  module.Migrations(migrations),
		Actions:     []string{"backup.take", "backup.download"},
		Settings:    []settings.Entry{Section},
		Permissions: []authz.Permission{{Name: Manage, Description: "Create and download platform backups."}},
		Grants:      map[string][]string{"admin": {Manage}},
		Routes:      b.routes,
		Jobs: []jobs.Kind{
			// Every minute it checks whether a scheduled slot is due.
			{Name: take, Every: time.Minute, Timeout: takeTimeout, Priority: jobs.PriorityLow, Run: b.scheduled},
			{Name: prune, Every: time.Hour, Priority: jobs.PriorityLow, Run: b.pruneJob},
		},
	}
}

// scheduled takes a backup when a scheduled OnCalendar slot is due (without
// double-firing or backfilling stale slots after downtime), or at once when
// someone asked for one manually.
func (b *Backups) scheduled(ctx context.Context, job *jobs.Job) error {
	if err := b.runs.abandoned(ctx); err != nil {
		return err
	}
	asked, err := jobs.Decode[struct {
		By string `json:"by"`
	}](job)
	if err != nil {
		return apierr.Permanent(err)
	}
	cfg := Section.Of(b.d.Settings)
	if asked.By == "" {
		expr := cfg.EffectiveSchedule()
		if expr == "" {
			return nil
		}
		// An installation without an object store takes none, until it has one.
		if !b.d.Objects.Configured() {
			job.Result = map[string]string{"skipped": "no object store is configured"}
			return nil
		}
		if !b.d.Objects.Available() {
			job.Result = map[string]string{"skipped": "object store is unreachable"}
			return nil
		}
		sched, err := ParseSchedule(expr)
		if err != nil {
			return apierr.Permanent(err)
		}
		loc, err := cfg.Location()
		if err != nil {
			return apierr.Permanent(err)
		}
		last, err := b.runs.lastScheduled(ctx)
		if err != nil {
			return err
		}
		now := b.now().In(loc)
		slot, ok := sched.LastAtOrBefore(now)
		if !ok || !slot.After(last) || now.Sub(slot) >= scheduleWindow {
			return nil
		}
	}
	if !b.d.Objects.Configured() {
		return apierr.Permanent(objectstore.Unset())
	}
	if !b.d.Objects.Available() {
		return objectstore.ErrUnavailable()
	}
	run, err := b.runs.startRun(ctx, cmp.Or(asked.By, "system"))
	if db.IsNotFound(err) || db.IsUniqueViolation(err) {
		job.Result = map[string]string{"skipped": "another backup is being taken"}
		return nil
	}
	if err != nil {
		return err
	}
	name := fmt.Sprintf("backups/%s-%d.idekube.zst", run.StartedAt.UTC().Format("20060102T150405Z"), run.ID)
	// Persist the object key before streaming to S3 so an OOM/crash mid-upload
	// leaves a traceable key for backup.prune to clean up.
	if err := b.runs.setRunName(ctx, run.ID, name); err != nil {
		finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
		_ = b.runs.finishFailed(finishCtx, store.FinishRunParams{ID: run.ID, Status: string(StatusFailed), Name: name, Error: err.Error()})
		cancel()
		return err
	}
	counted := &counter{}
	r, w := io.Pipe()
	taken := make(chan error, 1)
	var manifest Manifest
	go func() {
		var err error
		manifest, err = b.take(ctx, io.MultiWriter(w, counted))
		_ = w.CloseWithError(err)
		taken <- err
	}()
	err = b.d.Objects.Put(ctx, name, r)
	_ = r.CloseWithError(err)
	if takeErr := <-taken; err == nil {
		err = takeErr
	}
	// Preserve name on failed runs too so ListOrphanCandidateNames sweeps the
	// S3 object immediately if best-effort Delete fails or the store is down.
	finish := store.FinishRunParams{ID: run.ID, Status: string(StatusDone), Name: name, Bytes: counted.n, Tables: int32(len(manifest.Tables))}
	if err != nil {
		logging.For("backup").WarnContext(ctx, "backup failed", "run", run.ID, "error", err)
		errs := b.d.Errors
		if errs == nil {
			errs = apierr.NewErrors()
		}
		finish.Status, finish.Error = string(StatusFailed), errs.Classify(err).Message
	}
	// Detach from ctx so a job timeout or cancellation still transitions
	// backup_runs out of 'running' instead of blocking backups for 6 hours.
	finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
	defer cancel()
	if finish.Status == string(StatusDone) {
		if finishErr := b.runs.finishDone(finishCtx, finish); finishErr != nil {
			if errors.Is(finishErr, errRunNotRunning) && b.d.Objects.Available() {
				delCtx, delCancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
				_ = b.d.Objects.Delete(delCtx, name)
				delCancel()
			}
			return finishErr
		}
		job.Result = map[string]any{"name": name, "bytes": counted.n, "status": finish.Status}
		return nil
	}
	if finishErr := b.runs.finishFailed(finishCtx, finish); finishErr != nil {
		return finishErr
	}
	if b.d.Objects.Available() {
		delCtx, delCancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
		_ = b.d.Objects.Delete(delCtx, name)
		delCancel()
	}
	job.Result = map[string]any{"name": name, "bytes": counted.n, "status": finish.Status}
	return err
}

// pruneJob removes backups beyond the retention policy, sweeps unreferenced
// S3 objects under backups/, and cleans up old pruned/failed run records.
func (b *Backups) pruneJob(ctx context.Context, job *jobs.Job) error {
	cfg := Section.Of(b.d.Settings)
	done, err := b.runs.listDone(ctx)
	if err != nil {
		return err
	}
	loc, err := cfg.Location()
	if err != nil {
		return apierr.Permanent(err)
	}
	surplus := SelectSurplus(done, cfg.Retention, loc)
	var pruned, orphans int
	if !b.d.Objects.Configured() {
		if len(surplus) > 0 {
			job.Result = map[string]string{"skipped": "no object store is configured"}
			return nil
		}
	} else {
		if !b.d.Objects.Available() {
			if len(surplus) > 0 {
				return objectstore.ErrUnavailable()
			}
		} else {
			for _, run := range surplus {
				if err := b.d.Objects.Delete(ctx, run.Name); err != nil {
					job.Result = map[string]int{"pruned": pruned}
					return err
				}
				if err := b.runs.pruned(ctx, run.ID); err != nil {
					job.Result = map[string]int{"pruned": pruned}
					return err
				}
				pruned++
			}
			orphans, err = b.sweepOrphans(ctx)
			if err != nil {
				logging.For("backup").WarnContext(ctx, "sweeping orphaned backup objects failed", "error", err)
			}
		}
	}
	oldDeleted, err := b.runs.pruneOldRuns(ctx, oldRunRetentionDays)
	if err != nil {
		return err
	}
	job.Result = map[string]int{"pruned": pruned, "orphans": orphans, "runs_deleted": int(oldDeleted)}
	return nil
}

func (b *Backups) sweepOrphans(ctx context.Context) (int, error) {
	activeList, err := b.runs.listActiveNames(ctx)
	if err != nil {
		return 0, err
	}
	active := make(map[string]struct{}, len(activeList))
	for _, name := range activeList {
		active[name] = struct{}{}
	}
	candidateList, err := b.runs.listOrphanCandidateNames(ctx)
	if err != nil {
		return 0, err
	}
	candidates := make(map[string]struct{}, len(candidateList))
	for _, name := range candidateList {
		candidates[name] = struct{}{}
	}
	now := b.now()
	var toDelete []string
	if err := b.d.Objects.WalkPrefix(ctx, "backups/", func(obj objectstore.Object) error {
		if _, keep := active[obj.Name]; keep {
			return nil
		}
		_, knownOrphan := candidates[obj.Name]
		if knownOrphan || now.Sub(obj.LastModified) >= orphanGrace {
			toDelete = append(toDelete, obj.Name)
		}
		return nil
	}); err != nil {
		return 0, err
	}
	deleted := 0
	for _, key := range toDelete {
		if err := b.d.Objects.Delete(ctx, key); err != nil {
			return deleted, err
		}
		deleted++
	}
	return deleted, nil
}

type counter struct{ n int64 }

func (c *counter) Write(p []byte) (int, error) {
	c.n += int64(len(p))
	return len(p), nil
}

type RunOut struct {
	ID         int64      `json:"id"`
	Name       string     `json:"name"`
	Status     string     `json:"status" enum:"running,done,failed,pruned"`
	StartedAt  time.Time  `json:"started_at"`
	FinishedAt *time.Time `json:"finished_at"`
	Bytes      int64      `json:"bytes" doc:"What it holds, compressed."`
	Tables     int32      `json:"tables"`
	Error      string     `json:"error"`
	ActorName  string     `json:"actor_name" doc:"Who asked for it; system for those taken on schedule."`
}

type SchedulePreview struct {
	Enabled  bool        `json:"enabled"`
	Schedule string      `json:"schedule"`
	Timezone string      `json:"timezone"`
	NextRuns []time.Time `json:"next_runs"`
}

func runOut(r store.BackupRun) RunOut {
	return RunOut{
		ID: r.ID, Name: r.Name, Status: r.Status, StartedAt: r.StartedAt, FinishedAt: r.FinishedAt, Bytes: r.Bytes,
		Tables: r.Tables, Error: r.Error, ActorName: r.ActorName,
	}
}

// confirmed requires a non-impersonated sign-in session that recently proved
// its identity via step-up confirmation (matching user.Users.Confirmed).
func (b *Backups) confirmed(ctx context.Context, actor *authz.Principal) error {
	if actor == nil {
		return apierr.Unauthorized("unauthorized", "missing bearer token")
	}
	if actor.Impersonator != nil {
		return apierr.Forbidden("impersonating", "only %s may do this, not someone acting as them", actor.Username)
	}
	if actor.Session == "" {
		return apierr.Forbidden("reauth_required", "sign in to do this; an API token cannot")
	}
	if b.d.Bus == nil || b.d.Bus.Client == nil {
		return apierr.Forbidden("reauth_required", "confirm who you are first")
	}
	key := b.d.Bus.Key("sessions", "confirmed", actor.Session)
	until, err := b.d.Bus.Client.Do(ctx, b.d.Bus.Client.B().Get().Key(key).Build()).AsInt64()
	if valkey.IsValkeyNil(err) || (err == nil && until <= b.now().Unix()) {
		return apierr.Forbidden("reauth_required", "confirm who you are first")
	}
	return err
}

func (b *Backups) routes(a *api.API) {
	b.readPool = a.ReadPool
	op := func(method, path, id string) api.Op { return api.Operation(method, path, id, "backups") }

	api.Register(a, op(http.MethodGet, "/v1/backups", "list_backups"), api.Require(Manage),
		func(ctx context.Context, r *api.Request, in *api.Paging) (*api.Body[api.Page[RunOut]], error) {
			q := store.New(r.Tx)
			rows, err := q.ListRuns(ctx, store.ListRunsParams{Lim: in.Limit, Off: in.Offset})
			if err != nil {
				return nil, err
			}
			total, err := q.CountRuns(ctx)
			page := api.Page[RunOut]{Items: make([]RunOut, len(rows)), Total: total}
			for i, row := range rows {
				page.Items[i] = runOut(row)
			}
			return api.Reply(page), err
		})

	preview := op(http.MethodGet, "/v1/backups/schedule/preview", "preview_backup_schedule")
	preview.Description = "Show the active backup schedule (or a candidate expression) and its next upcoming runs."
	api.Register(a, preview, api.Require(Manage),
		func(_ context.Context, _ *api.Request, in *struct {
			Schedule string `query:"schedule" doc:"Optional OnCalendar expression to preview instead of the active setting."`
			Timezone string `query:"timezone" doc:"Optional IANA time zone to preview instead of the active setting."`
			Count    int    `query:"count" default:"5" minimum:"1" maximum:"20"`
		},
		) (*api.Body[SchedulePreview], error) {
			cfg := Section.Of(b.d.Settings)
			expr := strings.TrimSpace(in.Schedule)
			if expr == "" {
				expr = cfg.EffectiveSchedule()
			}
			tz := strings.TrimSpace(in.Timezone)
			if tz == "" {
				tz = cmp.Or(strings.TrimSpace(cfg.Timezone), "UTC")
			}
			loc, err := time.LoadLocation(tz)
			if err != nil {
				return nil, apierr.Invalid("timezone: invalid IANA time zone %q", tz)
			}
			if expr == "" {
				return api.Reply(SchedulePreview{Enabled: false, Timezone: tz, NextRuns: []time.Time{}}), nil
			}
			sched, err := ParseSchedule(expr)
			if err != nil {
				return nil, apierr.Invalid("%s", err.Error())
			}
			next := sched.NextN(b.now().In(loc), in.Count)
			return api.Reply(SchedulePreview{Enabled: true, Schedule: expr, Timezone: tz, NextRuns: next}), nil
		})

	now := api.Created(op(http.MethodPost, "/v1/backups", "take_backup"))
	now.Description = "Take a backup now, as a job; one is taken at a time."
	api.Register(a, now, api.Require(Manage),
		func(ctx context.Context, r *api.Request, _ *struct{}) (*api.Body[struct {
			Job int64 `json:"job"`
		}], error) {
			if !b.d.Objects.Configured() {
				return nil, objectstore.Unset()
			}
			if !b.d.Objects.Available() {
				return nil, objectstore.ErrUnavailable()
			}
			// Apart from the schedule's, which takes one only when it is due.
			id, err := b.d.Jobs.Enqueue(ctx, r.Tx, take, map[string]string{"by": r.Actor.Username},
				jobs.Options{Key: take + ":now", Actor: r.Actor})
			if err != nil {
				return nil, err
			}
			if err := b.d.Audit.Record(ctx, r.Tx, r.Actor, "backup.take", fmt.Sprint(id), nil); err != nil {
				return nil, err
			}
			return api.Reply(struct {
				Job int64 `json:"job"`
			}{id}), nil
		})

	download := op(http.MethodGet, "/v1/backups/{backup_id}/download", "download_backup")
	download.Description = "A link that reads a backup from the object store for a quarter of an hour."
	api.Register(a, download, api.Require(Manage),
		func(ctx context.Context, r *api.Request, in *struct {
			ID int64 `path:"backup_id"`
		},
		) (*api.Body[struct {
			URL string `json:"url"`
		}], error) {
			if err := b.confirmed(ctx, r.Actor); err != nil {
				return nil, err
			}
			run, err := store.New(r.Tx).GetRun(ctx, in.ID)
			if db.IsNotFound(err) || err == nil && run.Status != "done" {
				return nil, apierr.NotFound("not_found", "no such backup")
			}
			if err != nil {
				return nil, err
			}
			url, err := b.d.Objects.Presign(ctx, run.Name, downloadTTL, "")
			if err != nil {
				return nil, err
			}
			if err := b.d.Audit.Record(ctx, r.Tx, r.Actor, "backup.download", fmt.Sprint(run.ID), audit.Detail{"name": run.Name}); err != nil {
				return nil, err
			}
			return api.Reply(struct {
				URL string `json:"url"`
			}{url}), nil
		})
}
