// Package notification tells people what concerns them:
// in an inbox in the platform and, for what matters, by email. It hears of
// what happens through events, and administrators announce what they want.
package notification

import (
	"context"
	"embed"
	"encoding/json"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/events"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
	"github.com/idekube-project/idekube-platform/backend/modules/notification/store"
)

const (
	Name = "notification"
	Send = "notification:send"
	// The job that sends the emails owed; enqueued under its schedule's key
	// whenever some are, so that they leave within seconds.
	sender = "notification.email"
)

//go:embed migrations/*.sql
var migrations embed.FS

// Public is what the preferences are shown with.
type Public struct {
	Email bool `json:"email" doc:"Whether the platform sends email: without a mail server, notifications reach the inbox alone."`
}

type Notifications struct {
	d *module.Deps
}

func New(d *module.Deps) *module.Module {
	n := &Notifications{d: d}
	return &module.Module{
		Name:       Name,
		Actions:    []string{"notification.announce"},
		Migrations: module.Migrations(migrations),
		Public: module.Tells(func(context.Context, db.DBTX) (Public, error) {
			return Public{Email: Section.Of(d.Settings).SMTPHost != ""}, nil
		}),
		Routes:      n.routes,
		Settings:    []settings.Entry{Section},
		Permissions: []authz.Permission{{Name: Send, Description: "Make announcements and send test emails."}},
		Grants:      map[string][]string{"admin": {Send}, "operator": {Send}, "hr": {Send}},
		Jobs: []jobs.Kind{
			{Name: sender, Every: time.Minute, Run: n.send},
			{Name: "notification.prune", Every: 24 * time.Hour, Run: n.prune},
		},
		Handlers: []events.Handler{
			{On: "workspace.stop", Run: n.stopped},
			{On: "workspace.failed", Run: n.failed},
			{On: "template.approve", Run: n.reviewed("template.approved")},
			{On: "template.reject", Run: n.reviewed("template.rejected")},
		},
	}
}

// notify delivers a notification of kind to people, once per source, and
// has the emails they are owed sent.
func (n *Notifications) notify(ctx context.Context, kind, source, link string, params map[string]string, people ...uuid.UUID) error {
	k, _ := kindOf(kind)
	raw, err := json.Marshal(params)
	if err != nil {
		return err
	}
	return db.In(ctx, n.d.Pool, func(tx *db.Tx) error {
		if _, err := store.New(tx).Notify(ctx, store.NotifyParams{
			Kind: kind, Source: source, Params: raw, Link: link, EmailByDefault: k.Email, Users: people,
			Title: "", Body: "",
		}); err != nil {
			return err
		}
		return n.flush(ctx, tx)
	})
}

// flush has the emails owed sent now rather than at the next minute.
func (n *Notifications) flush(ctx context.Context, tx *db.Tx) error {
	_, err := n.d.Jobs.Enqueue(ctx, tx, sender, nil, jobs.Options{Key: jobs.ScheduleKey(sender)})
	return err
}

func field(detail map[string]any, key string) string {
	value, _ := detail[key].(string)
	return value
}

// stopped tells whoever created a workspace that the platform stopped it.
func (n *Notifications) stopped(ctx context.Context, e events.Event) error {
	kind, ok := map[string]string{"idle": "workspace.idle", "credit": "workspace.credit"}[field(e.Detail, "reason")]
	if !ok {
		return nil
	}
	creator, err := store.New(n.d.Pool).WorkspaceCreator(ctx, e.Target)
	if db.IsNotFound(err) || err == nil && creator == nil {
		return nil
	}
	if err != nil {
		return err
	}
	return n.notify(ctx, kind, e.ID, "/?ws="+e.Target, map[string]string{"name": field(e.Detail, "name")}, *creator)
}

// failed tells whoever created a workspace that it did not start.
func (n *Notifications) failed(ctx context.Context, e events.Event) error {
	named, ok := e.Detail["creator"].(string)
	if !ok {
		return nil
	}
	creator, err := uuid.Parse(named)
	if err != nil {
		return apierr.Permanent(err)
	}
	return n.notify(ctx, "workspace.failed", e.ID, "/?ws="+e.Target,
		map[string]string{"name": field(e.Detail, "name"), "message": field(e.Detail, "message")}, creator)
}

// reviewed tells the author of a template revision how its review went.
func (n *Notifications) reviewed(kind string) func(context.Context, events.Event) error {
	return func(ctx context.Context, e events.Event) error {
		template, err := uuid.Parse(e.Target)
		if err != nil {
			return apierr.Permanent(err)
		}
		number, _ := e.Detail["revision"].(float64)
		author, err := store.New(n.d.Pool).RevisionAuthor(ctx, store.RevisionAuthorParams{
			TemplateID: template, Number: int32(number),
		})
		if db.IsNotFound(err) || err == nil && author == nil {
			return nil
		}
		if err != nil {
			return err
		}
		params := map[string]string{
			"name": field(e.Detail, "name"), "revision": strconv.Itoa(int(number)), "note": field(e.Detail, "note"),
		}
		return n.notify(ctx, kind, e.ID, "/templates/"+e.Target, params, *author)
	}
}

func (n *Notifications) prune(ctx context.Context, job *jobs.Job) error {
	deleted, err := store.New(n.d.Pool).PruneInbox(ctx, int32(Section.Of(n.d.Settings).RetentionDays))
	job.Result = map[string]int64{"deleted": deleted}
	return err
}
