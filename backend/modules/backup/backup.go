// Package backup takes backups of the platform's database to the object
// store, on a schedule and on demand, and keeps the latest of them. What a
// backup holds is restored with `idekube restore`, into a database of the
// release that took it.
package backup

import (
	"context"
	"embed"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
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
	// How long a link to download a backup lasts.
	downloadTTL = 15 * time.Minute
)

//go:embed migrations/*.sql
var migrations embed.FS

type Settings struct {
	EveryHours int `json:"every_hours" unit:"hours" minimum:"0" doc:"Take a backup this often; 0 takes none on its own."`
	Keep       int `json:"keep" minimum:"1" doc:"Keep this many of the latest backups; older ones are removed."`
}

var Section = settings.New(Name, "Backups", func() Settings { return Settings{EveryHours: 24, Keep: 7} })

type Backups struct {
	d *module.Deps
}

func New(d *module.Deps) *module.Module {
	b := &Backups{d: d}
	return &module.Module{
		Name:        Name,
		Migrations:  module.Migrations(migrations),
		Actions:     []string{"backup.take"},
		Settings:    []settings.Entry{Section},
		Permissions: []authz.Permission{{Name: Manage, Description: "Take backups of the database and download them."}},
		Grants:      map[string][]string{"admin": {Manage}},
		Routes:      b.routes,
		Jobs: []jobs.Kind{
			// Every hour it looks whether one is due.
			{Name: take, Every: time.Hour, Run: b.scheduled},
		},
	}
}

// scheduled takes a backup when the last one is older than the settings
// say, or at once when someone asked for one.
func (b *Backups) scheduled(ctx context.Context, job *jobs.Job) error {
	q := store.New(b.d.Pool)
	if err := q.Abandoned(ctx); err != nil {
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
		// An installation without an object store takes none, until it has one.
		if !b.d.Objects.Configured() {
			job.Result = map[string]string{"skipped": "no object store is configured"}
			return nil
		}
		last, err := q.LastDone(ctx)
		if err != nil {
			return err
		}
		if cfg.EveryHours == 0 || time.Since(last) < time.Duration(cfg.EveryHours)*time.Hour-time.Minute {
			return nil
		}
	}
	if !b.d.Objects.Configured() {
		return apierr.Permanent(objectstore.Unset())
	}
	run, err := q.StartRun(ctx, cmpOr(asked.By, "system"))
	if db.IsNotFound(err) {
		job.Result = map[string]string{"skipped": "another backup is being taken"}
		return nil
	}
	if err != nil {
		return err
	}
	name := fmt.Sprintf("backups/%s-%d.idekube.zst", run.StartedAt.UTC().Format("20060102T150405Z"), run.ID)
	counted := &counter{}
	r, w := io.Pipe()
	taken := make(chan error, 1)
	var manifest Manifest
	go func() {
		var err error
		manifest, err = Take(ctx, b.d.Pool, io.MultiWriter(w, counted))
		_ = w.CloseWithError(err)
		taken <- err
	}()
	err = b.d.Objects.Put(ctx, name, r)
	_ = r.CloseWithError(err)
	if takeErr := <-taken; err == nil {
		err = takeErr
	}
	finish := store.FinishRunParams{ID: run.ID, Status: "done", Name: name, Bytes: counted.n, Tables: int32(len(manifest.Tables))}
	if err != nil {
		finish.Status, finish.Name, finish.Error = "failed", "", err.Error()
		_ = b.d.Objects.Delete(ctx, name)
	}
	if err := q.FinishRun(ctx, finish); err != nil {
		return err
	}
	job.Result = map[string]any{"name": name, "bytes": counted.n, "status": finish.Status}
	if finish.Status == "failed" {
		return err
	}
	return b.prune(ctx, cfg.Keep)
}

// prune removes the backups beyond the latest keep.
func (b *Backups) prune(ctx context.Context, keep int) error {
	q := store.New(b.d.Pool)
	surplus, err := q.Surplus(ctx, int32(keep))
	if err != nil {
		return err
	}
	for _, run := range surplus {
		if err := b.d.Objects.Delete(ctx, run.Name); err != nil {
			return err
		}
		if err := q.Pruned(ctx, run.ID); err != nil {
			return err
		}
	}
	return nil
}

type counter struct{ n int64 }

func (c *counter) Write(p []byte) (int, error) {
	c.n += int64(len(p))
	return len(p), nil
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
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

func runOut(r store.BackupRun) RunOut {
	return RunOut{
		ID: r.ID, Name: r.Name, Status: r.Status, StartedAt: r.StartedAt, FinishedAt: r.FinishedAt, Bytes: r.Bytes,
		Tables: r.Tables, Error: r.Error, ActorName: r.ActorName,
	}
}

func (b *Backups) routes(a *api.API) {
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

	now := api.Created(op(http.MethodPost, "/v1/backups", "take_backup"))
	now.Description = "Take a backup now, as a job; one is taken at a time."
	api.Register(a, now, api.Require(Manage),
		func(ctx context.Context, r *api.Request, _ *struct{}) (*api.Body[struct {
			Job int64 `json:"job"`
		}], error) {
			if !b.d.Objects.Configured() {
				return nil, objectstore.Unset()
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
			run, err := store.New(r.Tx).GetRun(ctx, in.ID)
			if db.IsNotFound(err) || err == nil && run.Status != "done" {
				return nil, apierr.NotFound("not_found", "no such backup")
			}
			if err != nil {
				return nil, err
			}
			url, err := b.d.Objects.Presign(ctx, run.Name, downloadTTL, "")
			return api.Reply(struct {
				URL string `json:"url"`
			}{url}), err
		})
}
