// Package job shows the background jobs and lets people retry, cancel and
// start them, and tune the schedules.
package job

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/audit"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/modules/job/store"
)

const (
	Read   = "job:read"
	Manage = "job:manage"
)

type JobOut struct {
	ID            int64          `json:"id"`
	Kind          string         `json:"kind"`
	Payload       map[string]any `json:"payload"`
	Key           *string        `json:"key"`
	Status        string         `json:"status" enum:"queued,running,succeeded,failed,cancelled"`
	Attempts      int32          `json:"attempts"`
	MaxAttempts   int32          `json:"max_attempts"`
	RunAt         time.Time      `json:"run_at"`
	LeaseUntil    *time.Time     `json:"lease_until"`
	Worker        string         `json:"worker"`
	Error         string         `json:"error"`
	Result        any            `json:"result"`
	CreatedByName string         `json:"created_by_name"`
	CreatedAt     time.Time      `json:"created_at"`
	StartedAt     *time.Time     `json:"started_at"`
	FinishedAt    *time.Time     `json:"finished_at"`
}

func out(j store.Job) JobOut {
	o := JobOut{
		ID: j.ID, Kind: j.Kind, Key: j.Key, Status: j.Status, Attempts: j.Attempts, MaxAttempts: j.MaxAttempts,
		RunAt: j.RunAt, LeaseUntil: j.LeaseUntil, Worker: j.Worker, Error: j.Error, CreatedByName: j.CreatedByName,
		CreatedAt: j.CreatedAt, StartedAt: j.StartedAt, FinishedAt: j.FinishedAt, Payload: map[string]any{},
	}
	_ = json.Unmarshal(j.Payload, &o.Payload)
	if redacted, ok := redactValue(o.Payload).(map[string]any); ok {
		o.Payload = redacted
	}
	if len(j.Result) > 0 {
		_ = json.Unmarshal(j.Result, &o.Result)
	}
	return o
}

const redactedMask = "[REDACTED]"

func isSensitiveKey(key string) bool {
	k := strings.ToLower(key)
	switch k {
	case "token", "token_sealed", "secret", "password", "link", "credentials":
		return true
	}
	for _, part := range []string{"token", "secret", "password", "credential"} {
		if strings.Contains(k, part) {
			return true
		}
	}
	return strings.HasSuffix(k, "_link")
}

func redactValue(v any) any {
	switch val := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(val))
		for k, elem := range val {
			if isSensitiveKey(k) {
				out[k] = redactedMask
			} else {
				out[k] = redactValue(elem)
			}
		}
		return out
	case []any:
		out := make([]any, len(val))
		for i, elem := range val {
			out[i] = redactValue(elem)
		}
		return out
	default:
		return v
	}
}

type ScheduleOut struct {
	IntervalS int64     `json:"interval_s"`
	Default   int64     `json:"default_interval_s"`
	Enabled   bool      `json:"enabled"`
	NextRunAt time.Time `json:"next_run_at"`
	LastJobID *int64    `json:"last_job_id"`
}

type KindOut struct {
	Name        string       `json:"name"`
	Manual      bool         `json:"manual"`
	MaxAttempts int          `json:"max_attempts"`
	TimeoutS    int64        `json:"timeout_s"`
	Schedule    *ScheduleOut `json:"schedule" doc:"Null for kinds that only run when enqueued."`
}

type ScheduleUpdate struct {
	IntervalS api.Nullable[int32] `json:"interval_s,omitzero" minimum:"10" doc:"Null returns to the interval declared in code."`
	Enabled   *bool               `json:"enabled,omitempty" nullable:"true"`
}

type JobCreate struct {
	Kind    string         `json:"kind"`
	Payload map[string]any `json:"payload" required:"false"`
}

type JobPath struct {
	JobID int64 `path:"job_id"`
}

type KindPath struct {
	Kind string `path:"kind"`
}

type Jobs struct {
	d *module.Deps
}

func New(d *module.Deps) *Jobs {
	return &Jobs{d: d}
}

// kind is a kind that may be run by hand now: not one of a plugin that is off.
func (j *Jobs) kind(name string) (jobs.Kind, error) {
	kind, ok := j.d.Jobs.Kind(name)
	if !ok {
		return kind, apierr.NotFound("not_found", "unknown job kind '%s'", name)
	}
	if !j.d.Jobs.Active(name) {
		return kind, apierr.Conflict("plugin_disabled", "jobs of kind '%s' do not run while its plugin is turned off", name)
	}
	return kind, nil
}

func (j *Jobs) kinds(ctx context.Context, tx *db.Tx) ([]KindOut, error) {
	rows, err := store.New(tx).ListSchedules(ctx)
	if err != nil {
		return nil, err
	}
	schedules := map[string]store.JobSchedule{}
	for _, row := range rows {
		schedules[row.Kind] = row
	}
	var kinds []KindOut
	for _, kind := range j.d.Jobs.Kinds() {
		kinds = append(kinds, kindOut(kind, schedules[kind.Name]))
	}
	return kinds, nil
}

func kindOut(kind jobs.Kind, row store.JobSchedule) KindOut {
	k := KindOut{Name: kind.Name, Manual: kind.Manual, MaxAttempts: kind.Attempts(), TimeoutS: int64(kind.Deadline().Seconds())}
	if kind.Every > 0 {
		k.Schedule = schedule(kind, row)
	}
	return k
}

func schedule(kind jobs.Kind, row store.JobSchedule) *ScheduleOut {
	s := &ScheduleOut{
		Default: int64(kind.Every.Seconds()), IntervalS: int64(kind.Every.Seconds()), Enabled: true,
		NextRunAt: row.NextRunAt, LastJobID: row.LastJobID,
	}
	if row.Kind != "" {
		s.Enabled = row.Enabled
	}
	if row.IntervalS != nil {
		s.IntervalS = int64(*row.IntervalS)
	}
	return s
}

func get(ctx context.Context, tx *db.Tx, id int64) (store.Job, error) {
	row, err := store.New(tx).LockJob(ctx, id)
	if db.IsNotFound(err) {
		return row, apierr.NotFound("not_found", "job not found")
	}
	return row, err
}

func (j *Jobs) routes(a *api.API) {
	op := func(method, path, id string) api.Op { return api.Operation(method, path, id, "jobs") }
	read, manage := api.Require(Read), api.Require(Manage)

	api.Register(a, op(http.MethodGet, "/v1/jobs", "list_jobs"), read,
		func(ctx context.Context, r *api.Request, in *struct {
			api.Paging
			Status string `query:"status" enum:"queued,running,succeeded,failed,cancelled,"`
			Kind   string `query:"kind"`
			Q      string `query:"q" maxLength:"128" doc:"The job's number, or part of its kind, key or who asked for it."`
		},
		) (*api.Body[api.Page[JobOut]], error) {
			q := store.New(r.Tx)
			search := strings.TrimSpace(in.Q)
			rows, err := q.ListJobs(ctx, store.ListJobsParams{Status: in.Status, Kind: in.Kind, Q: search, Lim: in.Limit, Off: in.Offset})
			if err != nil {
				return nil, err
			}
			total, err := q.CountJobs(ctx, store.CountJobsParams{Status: in.Status, Kind: in.Kind, Q: search})
			page := api.Page[JobOut]{Items: make([]JobOut, len(rows)), Total: total}
			for i, row := range rows {
				page.Items[i] = out(row)
			}
			return api.Reply(page), err
		})

	api.Register(a, op(http.MethodGet, "/v1/jobs/{job_id}", "get_job"), read,
		func(ctx context.Context, r *api.Request, in *JobPath) (*api.Body[JobOut], error) {
			row, err := store.New(r.Tx).GetJob(ctx, in.JobID)
			if db.IsNotFound(err) {
				return nil, apierr.NotFound("not_found", "job not found")
			}
			return api.Reply(out(row)), err
		})

	create := api.Created(op(http.MethodPost, "/v1/jobs", "create_job"))
	create.Description = "Enqueue a job of a kind that allows it, with any payload."
	api.Register(a, create, manage,
		func(ctx context.Context, r *api.Request, in *struct{ Body JobCreate }) (*api.Body[JobOut], error) {
			kind, err := j.kind(in.Body.Kind)
			if err != nil {
				return nil, err
			}
			if !kind.Manual {
				return nil, apierr.BadRequest("not_manual", "job kind '%s' cannot be enqueued by hand", kind.Name)
			}
			id, err := j.d.Jobs.Enqueue(ctx, r.Tx, kind.Name, in.Body.Payload, jobs.Options{Actor: r.Actor})
			if err != nil {
				return nil, err
			}
			return j.recorded(ctx, r, id, "job.create")
		})

	run := op(http.MethodPost, "/v1/job-kinds/{kind}/run", "run_job_kind")
	run.Description = "Run a scheduled kind now. While a run is unfinished, this returns that run."
	api.Register(a, run, manage,
		func(ctx context.Context, r *api.Request, in *KindPath) (*api.Body[JobOut], error) {
			kind, err := j.kind(in.Kind)
			if err != nil {
				return nil, err
			}
			if kind.Every == 0 && !kind.Manual {
				return nil, apierr.BadRequest("not_manual", "job kind '%s' cannot be run by hand", kind.Name)
			}
			opts := jobs.Options{Actor: r.Actor}
			if kind.Every > 0 {
				opts.Key = jobs.ScheduleKey(kind.Name)
			}
			id, err := j.d.Jobs.Enqueue(ctx, r.Tx, kind.Name, nil, opts)
			if err != nil {
				return nil, err
			}
			return j.recorded(ctx, r, id, "job.run")
		})

	retry := op(http.MethodPost, "/v1/jobs/{job_id}/retry", "retry_job")
	retry.Description = "Queue a failed or cancelled job again, with all its attempts."
	api.Register(a, retry, manage,
		func(ctx context.Context, r *api.Request, in *JobPath) (*api.Body[JobOut], error) {
			row, err := get(ctx, r.Tx, in.JobID)
			if err != nil {
				return nil, err
			}
			if !jobs.Status(row.Status).CanTransition(jobs.StatusQueued) {
				return nil, apierr.Conflict("job_not_finished", "only a failed or cancelled job can be retried")
			}
			if _, err := j.kind(row.Kind); err != nil {
				return nil, err
			}
			var ok bool
			err = r.Tx.Nested(ctx, func(tx *db.Tx) error {
				var err error
				ok, err = j.d.Jobs.Requeue(ctx, tx, row.ID)
				return err
			})
			if db.IsUniqueViolation(err) {
				return nil, apierr.Conflict("job_pending", "another run of this job is already pending")
			}
			if err != nil {
				return nil, err
			}
			if !ok {
				return nil, apierr.Conflict("job_not_finished", "only a failed or cancelled job can be retried")
			}
			r.Tx.OnCommit(j.d.Jobs.Publish)
			return j.recorded(ctx, r, row.ID, "job.retry")
		})

	cancel := op(http.MethodPost, "/v1/jobs/{job_id}/cancel", "cancel_job")
	cancel.Description = "Cancel a queued or running job; a running one is interrupted as soon as its replica notices."
	api.Register(a, cancel, manage,
		func(ctx context.Context, r *api.Request, in *JobPath) (*api.Body[JobOut], error) {
			row, err := get(ctx, r.Tx, in.JobID)
			if err != nil {
				return nil, err
			}
			if !jobs.Status(row.Status).CanTransition(jobs.StatusCancelled) {
				return nil, apierr.Conflict("job_finished", "the job has already finished")
			}
			ok, err := j.d.Jobs.Cancel(ctx, r.Tx, row.ID, r.Actor.Username)
			if err != nil {
				return nil, err
			}
			if !ok {
				return nil, apierr.Conflict("job_finished", "the job has already finished")
			}
			// The replica running it stops it at once, not at its next renewal.
			r.Tx.OnCommit(j.d.Bus.PublishAfter(jobs.CheckTopic))
			return j.recorded(ctx, r, row.ID, "job.cancel")
		})

	api.Register(a, op(http.MethodGet, "/v1/job-kinds", "list_job_kinds"), read,
		func(ctx context.Context, r *api.Request, _ *struct{}) (*api.Body[[]KindOut], error) {
			kinds, err := j.kinds(ctx, r.Tx)
			return api.Reply(kinds), err
		})

	api.Register(a, op(http.MethodPatch, "/v1/job-kinds/{kind}", "update_job_schedule"), manage,
		func(ctx context.Context, r *api.Request, in *struct {
			KindPath
			Body ScheduleUpdate
		},
		) (*api.Body[KindOut], error) {
			kind, err := j.kind(in.Kind)
			if err != nil {
				return nil, err
			}
			if kind.Every == 0 {
				return nil, apierr.BadRequest("not_scheduled", "job kind '%s' has no schedule", kind.Name)
			}
			current, err := store.New(r.Tx).GetSchedule(ctx, kind.Name)
			if db.IsNotFound(err) {
				current, err = store.JobSchedule{Enabled: true}, nil
			}
			if err != nil {
				return nil, err
			}
			if in.Body.IntervalS.Set {
				current.IntervalS = in.Body.IntervalS.Ptr()
			}
			if in.Body.Enabled != nil {
				current.Enabled = *in.Body.Enabled
			}
			row, err := store.New(r.Tx).UpsertSchedule(ctx, store.UpsertScheduleParams{
				Kind: kind.Name, IntervalS: current.IntervalS, Enabled: current.Enabled,
				DefaultS: int32(kind.Every.Seconds()),
			})
			if err != nil {
				return nil, err
			}
			err = j.d.Audit.Record(ctx, r.Tx, r.Actor, "job.schedule", kind.Name,
				audit.Detail{"interval_s": row.IntervalS, "enabled": row.Enabled})
			return api.Reply(kindOut(kind, row)), err
		})
}

func (j *Jobs) recorded(ctx context.Context, r *api.Request, id int64, action string) (*api.Body[JobOut], error) {
	row, err := store.New(r.Tx).GetJob(ctx, id)
	if err != nil {
		return nil, err
	}
	return api.Reply(out(row)), j.d.Audit.Record(ctx, r.Tx, r.Actor, action, row.Kind, audit.Detail{"job": row.ID})
}

func (j *Jobs) Module() *module.Module {
	return &module.Module{
		Name:    "job",
		Actions: []string{"job.create", "job.run", "job.retry", "job.cancel", "job.schedule"},
		Routes:  j.routes,
		Permissions: []authz.Permission{
			{Name: Read, Description: "See background jobs and their schedules."},
			{Name: Manage, Description: "Retry, cancel and start jobs, and change their schedules."},
		},
		Grants: map[string][]string{"admin": {Read, Manage}, "operator": {Read, Manage}, "monitor": {Read}},
	}
}
