// Package analysis is the plugin that keeps, day by day, what people do on
// the platform: who signs in, which workspaces start, how long they run and
// are used, by person, team and template; for those who study how a course
// or a lab uses it. Exports may name people by a pseudonym.
package analysis

import (
	"cmp"
	"context"
	"embed"
	"encoding/csv"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/audit"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/bus"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/events"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/plugin"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
	"github.com/idekube-project/idekube-platform/backend/modules"
	"github.com/idekube-project/idekube-platform/backend/plugins/analysis/store"
)

const (
	Name = "analysis"
	Read = "analysis:read"
	// How often what runs is sampled, which is also what a sample counts.
	step = 5 * time.Minute
	// The longest span asked for at once.
	maxSpan    = 366 * 24 * time.Hour
	pageRows   = 2000
	pruneBatch = 5000

	eventStream       = "analysis:events"
	eventGroup        = "analysis"
	eventStreamMaxLen = 100_000
	eventBatchSize    = 200
	eventFlushJob     = "analysis.flush"
	eventFlushEvery   = 15 * time.Second
	eventFlushArmTTL  = 5 * time.Second
	eventClaimIdle    = time.Minute
)

//go:embed migrations/*.sql
var migrations embed.FS

type Settings struct {
	RetentionDays int `json:"retention_days" unit:"days" minimum:"1" doc:"What is older is deleted."`
}

var Section = settings.New(Name, "Analysis", func() Settings { return Settings{RetentionDays: 730} })

type Analysis struct {
	d            *module.Deps
	claimIdle    time.Duration
	streamMaxLen int64
}

func (a *Analysis) claimIdleDuration() time.Duration {
	if a.claimIdle > 0 {
		return a.claimIdle
	}
	return eventClaimIdle
}

func (a *Analysis) maxStreamLen() int64 {
	if a.streamMaxLen > 0 {
		return a.streamMaxLen
	}
	return eventStreamMaxLen
}

func New(d *module.Deps, _ *modules.Platform) *module.Module {
	a := &Analysis{d: d}
	return &module.Module{
		Name:    Name,
		Actions: []string{"analysis.export"},
		Plugin: &plugin.Info{
			Title:       "Analysis",
			Description: "Keeps, day by day, who signs in and how workspaces are used, for those who study it.",
		},
		Migrations:  module.Migrations(migrations),
		Settings:    []settings.Entry{Section},
		Permissions: []authz.Permission{{Name: Read, Description: "See and export how people use the platform."}},
		Grants:      map[string][]string{"admin": {Read}},
		Handlers: []events.Handler{
			{On: "auth.login", Priority: jobs.PriorityLow, Run: a.heard("login")},
			// Each start that ran, whoever asked for it, of its creator.
			{On: "workspace.running", Priority: jobs.PriorityLow, Run: a.heard("start")},
		},
		Jobs: []jobs.Kind{
			{Name: eventFlushJob, Every: eventFlushEvery, Priority: jobs.PriorityLow, Run: a.flush},
			{Name: "analysis.sample", Every: step, Priority: jobs.PriorityLow, Run: a.sample},
			{Name: "analysis.prune", Every: 24 * time.Hour, Priority: jobs.PriorityLow, Run: a.prune},
		},
		Routes: a.routes,
	}
}

func date(t time.Time) pgtype.Date {
	return pgtype.Date{Time: t.UTC().Truncate(24 * time.Hour), Valid: true}
}

func (a *Analysis) consumerName() string {
	if a.d != nil && a.d.Config.Replica != "" {
		return a.d.Config.Replica
	}
	return "analysis"
}

func (a *Analysis) flushArmedKey() string {
	return a.d.Bus.Key("analysis", "flush", "armed")
}

// heard buffers an analysis event into the bounded Valkey Stream so bursts
// coalesce into bulk SQL upserts; falls back to direct PostgreSQL writes when
// Valkey is unavailable or the stream is full.
func (a *Analysis) heard(kind string) func(context.Context, events.Event) error {
	return func(ctx context.Context, e events.Event) error {
		user := e.Actor
		if creator, err := uuid.Parse(fmt.Sprint(e.Detail["creator"])); err == nil {
			user = &creator
		}
		subject, _ := e.Detail["subject"].(string)
		if err := a.pushStream(ctx, e.ID, date(e.At), user, subject, kind); err == nil {
			a.armFlush(ctx)
			return nil
		} else if errors.Is(err, bus.ErrStreamFull) {
			slog.WarnContext(ctx, "analysis stream full; writing directly", "logger", Name, "max_len", a.maxStreamLen())
			a.armFlush(ctx)
		} else if !errors.Is(err, bus.ErrUnavailable) {
			slog.WarnContext(ctx, "analysis stream add failed; writing directly", "logger", Name, "error", err)
		}
		return store.New(a.d.Pool).Event(ctx, store.EventParams{ID: e.ID, Day: date(e.At), UserID: user, Subject: subject, Kind: kind})
	}
}

func (a *Analysis) pushStream(ctx context.Context, id string, dayVal pgtype.Date, user *uuid.UUID, subject, kind string) error {
	if a.d == nil || a.d.Bus == nil {
		return bus.ErrUnavailable
	}
	userStr := ""
	if user != nil {
		userStr = user.String()
	}
	_, err := a.d.Bus.StreamAddBounded(ctx, eventStream, a.maxStreamLen(), map[string]string{
		"id":      id,
		"day":     day(dayVal),
		"user_id": userStr,
		"subject": subject,
		"kind":    kind,
	})
	return err
}

// armFlush enqueues a single deduplicated analysis.flush job for the first
// event in a short window so micro-batches drain promptly without writing a
// PostgreSQL job row per event.
func (a *Analysis) armFlush(ctx context.Context) {
	if a.d == nil || a.d.Bus == nil || a.d.Bus.Client == nil || a.d.Jobs == nil || a.d.Pool == nil {
		return
	}
	c := a.d.Bus.Client
	if err := c.Do(ctx, c.B().Set().Key(a.flushArmedKey()).Value("1").Nx().Ex(eventFlushArmTTL).Build()).Error(); err != nil {
		return
	}
	_ = db.In(ctx, a.d.Pool, func(tx *db.Tx) error {
		_, err := a.d.Jobs.Enqueue(ctx, tx, eventFlushJob, nil, jobs.Options{Key: jobs.ScheduleKey(eventFlushJob)})
		return err
	})
}

// flush drains buffered analysis events from the Valkey Stream in bounded
// micro-batches into bulk PostgreSQL upserts.
func (a *Analysis) flush(ctx context.Context, job *jobs.Job) error {
	if a.d == nil || a.d.Bus == nil {
		job.Result = map[string]int{"flushed": 0}
		return nil
	}
	if err := a.d.Bus.StreamGroupCreate(ctx, eventStream, eventGroup, "0"); err != nil {
		if errors.Is(err, bus.ErrUnavailable) {
			job.Result = map[string]int{"flushed": 0}
			return nil
		}
		return err
	}
	consumer := a.consumerName()
	flushed := 0
	persistAndAck := func(entries []bus.StreamEntry) error {
		if len(entries) == 0 {
			return nil
		}
		if err := a.persistEntries(ctx, entries); err != nil {
			return err
		}
		ackIDs := make([]string, len(entries))
		for i, e := range entries {
			ackIDs[i] = e.ID
		}
		if _, err := a.d.Bus.StreamAck(ctx, eventStream, eventGroup, ackIDs...); err != nil {
			return err
		}
		// The batch is already persisted and acknowledged; deleting frees
		// stream memory for unpersisted backlog, and a failed XDEL cannot
		// lose committed rows.
		if err := a.d.Bus.StreamDel(ctx, eventStream, ackIDs...); err != nil {
			slog.WarnContext(ctx, "analysis stream delete failed after ack", "logger", Name, "count", len(ackIDs), "error", err)
		}
		flushed += len(entries)
		return nil
	}
	drainStreamID := func(streamID string) error {
		for {
			entries, err := a.d.Bus.StreamReadGroup(ctx, eventStream, eventGroup, consumer, streamID, eventBatchSize, 0)
			if bus.IsNoGroup(err) {
				if err := a.d.Bus.StreamGroupCreate(ctx, eventStream, eventGroup, "0"); err != nil {
					return err
				}
				continue
			}
			if err != nil {
				return err
			}
			if len(entries) == 0 {
				return nil
			}
			if err := persistAndAck(entries); err != nil {
				return err
			}
			if len(entries) < eventBatchSize {
				return nil
			}
		}
	}
	// First finish any unacknowledged entries left by an earlier crashed attempt
	// on this consumer.
	if err := drainStreamID("0"); err != nil {
		return err
	}
	// Reclaim idle pending entries abandoned by crashed consumers on other replicas.
	cursor := "0-0"
	for {
		entries, next, err := a.d.Bus.StreamAutoClaim(ctx, eventStream, eventGroup, consumer, a.claimIdleDuration(), cursor, eventBatchSize)
		if bus.IsNoGroup(err) {
			if err := a.d.Bus.StreamGroupCreate(ctx, eventStream, eventGroup, "0"); err != nil {
				return err
			}
			break
		}
		if err != nil {
			return err
		}
		if err := persistAndAck(entries); err != nil {
			return err
		}
		if next == "" || next == "0-0" || (len(entries) == 0 && next == cursor) {
			break
		}
		cursor = next
	}
	// Finally drain new entries until the stream is caught up.
	if err := drainStreamID(">"); err != nil {
		return err
	}
	if a.d.Bus.Client != nil {
		_ = a.d.Bus.Client.Do(ctx, a.d.Bus.Client.B().Del().Key(a.flushArmedKey()).Build()).Error()
	}
	job.Result = map[string]int{"flushed": flushed}
	return nil
}

func (a *Analysis) persistEntries(ctx context.Context, entries []bus.StreamEntry) error {
	ids := make([]string, 0, len(entries))
	days := make([]pgtype.Date, 0, len(entries))
	userIDs := make([]string, 0, len(entries))
	subjects := make([]string, 0, len(entries))
	kinds := make([]string, 0, len(entries))
	for _, e := range entries {
		id := e.Values["id"]
		kind := e.Values["kind"]
		parsedDay, err := time.Parse(time.DateOnly, e.Values["day"])
		if id == "" || kind == "" || err != nil {
			continue
		}
		uid := e.Values["user_id"]
		if uid != "" {
			if _, err := uuid.Parse(uid); err != nil {
				uid = ""
			}
		}
		ids = append(ids, id)
		days = append(days, date(parsedDay))
		userIDs = append(userIDs, uid)
		subjects = append(subjects, e.Values["subject"])
		kinds = append(kinds, kind)
	}
	if len(ids) == 0 {
		return nil
	}
	return store.New(a.d.Pool).EventBatch(ctx, store.EventBatchParams{
		Ids:      ids,
		Days:     days,
		UserIds:  userIDs,
		Subjects: subjects,
		Kinds:    kinds,
	})
}

// sample adds the minutes of a step to every workspace that runs, once per
// step however often it runs.
func (a *Analysis) sample(ctx context.Context, job *jobs.Job) error {
	slot := time.Now().UTC().Truncate(step)
	q := store.New(a.d.Pool)
	fresh, err := q.Sample(ctx, slot)
	if err != nil || fresh == 0 {
		return err
	}
	return q.Count(ctx, store.CountParams{Day: date(slot), Step: int32(step.Minutes()), Since: slot.Add(-step)})
}

func (a *Analysis) prune(ctx context.Context, job *jobs.Job) error {
	before := date(time.Now().AddDate(0, 0, -Section.Of(a.d.Settings).RetentionDays))
	q := store.New(a.d.Pool)
	var total int64
	pruneLoop := func(fn func() (int64, error)) error {
		for {
			n, err := fn()
			total += n
			job.Result = map[string]int64{"deleted": total}
			if err != nil || n < pruneBatch {
				return err
			}
		}
	}
	if err := pruneLoop(func() (int64, error) {
		return q.PruneEvents(ctx, store.PruneEventsParams{Before: before, Batch: pruneBatch})
	}); err != nil {
		return err
	}
	if err := pruneLoop(func() (int64, error) {
		return q.PruneSamples(ctx, store.PruneSamplesParams{Before: before, Batch: pruneBatch})
	}); err != nil {
		return err
	}
	return pruneLoop(func() (int64, error) {
		return q.PruneMinutes(ctx, store.PruneMinutesParams{Before: before, Batch: pruneBatch})
	})
}

// Span is the days asked about, both included.
type Span struct {
	Since string `query:"since" format:"date" doc:"The first day, as YYYY-MM-DD; 30 days ago when empty."`
	Until string `query:"until" format:"date" doc:"The last day; today when empty."`
}

func (s Span) days() (pgtype.Date, pgtype.Date, error) {
	until, since := time.Now().UTC(), time.Now().UTC().AddDate(0, 0, -29)
	var err error
	if s.Until != "" {
		if until, err = time.Parse(time.DateOnly, s.Until); err != nil {
			return pgtype.Date{}, pgtype.Date{}, apierr.Invalid("until: not a day")
		}
	}
	if s.Since != "" {
		if since, err = time.Parse(time.DateOnly, s.Since); err != nil {
			return pgtype.Date{}, pgtype.Date{}, apierr.Invalid("since: not a day")
		}
	}
	if until.Before(since) || until.Sub(since) > maxSpan {
		return pgtype.Date{}, pgtype.Date{}, apierr.Invalid("a span of a day to a year")
	}
	return date(since), date(until), nil
}

type Day struct {
	Day            string `json:"day"`
	ActiveUsers    int64  `json:"active_users" doc:"People who signed in or used a workspace."`
	Logins         int64  `json:"logins"`
	Starts         int64  `json:"starts"`
	RunningMinutes int64  `json:"running_minutes" doc:"Of every workspace that ran."`
	ActiveMinutes  int64  `json:"active_minutes" doc:"Of every workspace someone used."`
}

type Share struct {
	ID             *uuid.UUID `json:"id"`
	Name           string     `json:"name" doc:"Empty once it is deleted."`
	RunningMinutes int64      `json:"running_minutes"`
	ActiveMinutes  int64      `json:"active_minutes"`
	Users          int64      `json:"users"`
}

type Summary struct {
	Since       string  `json:"since"`
	Until       string  `json:"until"`
	ActiveUsers int64   `json:"active_users" doc:"People who signed in or used a workspace in the span."`
	Workspaces  int64   `json:"workspaces" doc:"Workspaces that ran in the span."`
	Days        []Day   `json:"days"`
	Templates   []Share `json:"templates"`
	Teams       []Share `json:"teams"`
}

func day(d pgtype.Date) string { return d.Time.Format(time.DateOnly) }

func (a *Analysis) routes(r *api.API) {
	op := func(method, path, id string) api.Op { return api.Operation(method, path, id, "analysis") }

	summary := op(http.MethodGet, "/v1/analysis/summary", "get_analysis_summary")
	summary.Description = "How the platform was used over a span: day by day, and by template and team."
	api.Register(r, summary, api.Require(Read),
		func(ctx context.Context, req *api.Request, in *Span) (*api.Body[Summary], error) {
			since, until, err := in.days()
			if err != nil {
				return nil, err
			}
			q := store.New(req.Tx)
			out := Summary{Since: day(since), Until: day(until), Days: []Day{}, Templates: []Share{}, Teams: []Share{}}
			days, err := q.Daily(ctx, store.DailyParams{Since: since, Until: until})
			if err != nil {
				return nil, err
			}
			for _, d := range days {
				out.Days = append(out.Days, Day{
					Day: day(d.Day), ActiveUsers: d.ActiveUsers, Logins: d.Logins, Starts: d.Starts,
					RunningMinutes: d.RunningMinutes, ActiveMinutes: d.ActiveMinutes,
				})
			}
			totals, err := q.Totals(ctx, store.TotalsParams{Since: since, Until: until})
			if err != nil {
				return nil, err
			}
			out.ActiveUsers, out.Workspaces = totals.ActiveUsers, totals.Workspaces
			templates, err := q.ByTemplate(ctx, store.ByTemplateParams{Since: since, Until: until, Lim: 10})
			if err != nil {
				return nil, err
			}
			for _, t := range templates {
				out.Templates = append(out.Templates, Share{ID: t.TemplateID, Name: t.Name, RunningMinutes: t.RunningMinutes, ActiveMinutes: t.ActiveMinutes, Users: t.Users})
			}
			teams, err := q.ByTeam(ctx, store.ByTeamParams{Since: since, Until: until, Lim: 10})
			if err != nil {
				return nil, err
			}
			for _, t := range teams {
				out.Teams = append(out.Teams, Share{ID: t.TeamID, Name: t.Name, RunningMinutes: t.RunningMinutes, ActiveMinutes: t.ActiveMinutes, Users: t.Users})
			}
			return api.Reply(out), nil
		})

	export := op(http.MethodGet, "/v1/analysis/export", "export_analysis")
	export.Description = "What each person did each day of a span, as CSV; with pseudonymous, people are named by a pseudonym the same in every export of this installation."
	api.Register(r, export, api.Require(Read),
		func(ctx context.Context, req *api.Request, in *struct {
			Span
			Pseudonymous bool `query:"pseudonymous" default:"true"`
		},
		) (*huma.StreamResponse, error) {
			since, until, err := in.days()
			if err != nil {
				return nil, err
			}
			if err := a.d.Audit.Record(ctx, req.Tx, req.Actor, "analysis.export", "", audit.Detail{
				"since": day(since), "until": day(until), "pseudonymous": in.Pseudonymous,
			}); err != nil {
				return nil, err
			}
			return &huma.StreamResponse{Body: func(hctx huma.Context) {
				hctx.SetHeader("Content-Type", "text/csv; charset=utf-8")
				hctx.SetHeader("Content-Disposition", fmt.Sprintf(`attachment; filename="usage-%s-%s.csv"`, day(since), day(until)))
				w := csv.NewWriter(hctx.BodyWriter())
				_ = w.Write([]string{"day", "person", "logins", "starts", "workspaces", "running_minutes", "active_minutes"})
				pool := cmp.Or(r.ReadPool(), a.d.Pool)
				params := store.PerPersonParams{Since: since, Until: until, Lim: pageRows, AfterDay: date(time.Time{})}
				for {
					rows, err := store.New(pool).PerPerson(hctx.Context(), params)
					if err != nil {
						// The status is sent: cut the stream so the client sees it incomplete.
						slog.ErrorContext(hctx.Context(), "analysis export failed", "logger", Name, "error", err)
						panic(http.ErrAbortHandler)
					}
					for _, row := range rows {
						person := row.Username
						if in.Pseudonymous {
							person = a.d.Signer.Derive("analysis", row.UserID.String())[:16]
						}
						_ = w.Write([]string{
							day(row.Day), person, strconv.FormatInt(row.Logins, 10), strconv.FormatInt(row.Starts, 10),
							strconv.FormatInt(row.Workspaces, 10), strconv.FormatInt(row.RunningMinutes, 10),
							strconv.FormatInt(row.ActiveMinutes, 10),
						})
					}
					w.Flush()
					if len(rows) < pageRows {
						return
					}
					last := rows[len(rows)-1]
					params.AfterDay, params.AfterUser = last.Day, last.UserID
				}
			}}, nil
		})
}
