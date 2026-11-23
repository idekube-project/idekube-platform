// Package notification tells people what concerns them:
// in an inbox in the platform and, for what matters, by email. It hears of
// what happens through events, and administrators announce what they want.
package notification

import (
	"context"
	"embed"
	"encoding/json"
	"slices"
	"time"

	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/events"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/notice"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
	"github.com/idekube-project/idekube-platform/backend/modules/notification/store"
	"github.com/idekube-project/idekube-platform/backend/modules/user"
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
	// People may set a webhook of their own.
	Webhooks bool `json:"webhooks" doc:"Whether people may have notifications posted to a webhook of their own."`
}

type Notifications struct {
	d *module.Deps
}

func New(d *module.Deps) *module.Module {
	n := &Notifications{d: d}
	d.Notices.Delivered(n.deliver)
	return &module.Module{
		Name:       Name,
		Actions:    []string{"notification.announce", "notification.webhook_set", "notification.webhook_delete"},
		Migrations: module.Migrations(migrations),
		Public: module.Tells(func(context.Context, db.DBTX) (Public, error) {
			cfg := Section.Of(d.Settings)
			return Public{Email: cfg.SMTPHost != "", Webhooks: cfg.UserWebhooks}, nil
		}),
		Routes:      n.routes,
		Settings:    []settings.Entry{Section},
		Permissions: []authz.Permission{{Name: Send, Description: "Make announcements and send test emails."}},
		Grants:      map[string][]string{"admin": {Send}, "operator": {Send}, "hr": {Send}},
		Jobs: []jobs.Kind{
			{Name: sender, Every: time.Minute, Run: n.send},
			{Name: hooker, Every: time.Minute, Run: n.hook},
			{Name: "notification.prune", Every: 24 * time.Hour, Run: n.prune},
		},
	}
}

// deliver tells people of an event by a notice of a kind, once per event,
// and has the emails they are owed sent.
func (n *Notifications) deliver(ctx context.Context, k notice.Kind, e events.Event, told notice.Notice) error {
	raw, err := json.Marshal(told.Params)
	if err != nil {
		return err
	}
	return db.In(ctx, n.d.Pool, func(tx *db.Tx) error {
		to := told.To
		if told.Holding != "" {
			holders, err := user.Holders(ctx, tx, told.Holding)
			if err != nil {
				return err
			}
			for _, id := range holders {
				if !slices.Contains(to, id) {
					to = append(to, id)
				}
			}
		}
		if len(to) == 0 && len(told.Addresses) == 0 {
			return n.hookAll(ctx, tx, k.Name, e.ID, raw, "", "", told.Link)
		}
		q := store.New(tx)
		if _, err := q.Notify(ctx, store.NotifyParams{
			Kind: k.Name, Source: e.ID, Params: raw, Link: told.Link, EmailByDefault: k.Email, Users: to,
			Title: "", Body: "",
		}); err != nil {
			return err
		}
		if err := q.Mail(ctx, store.MailParams{
			Kind: k.Name, Source: e.ID, Addresses: told.Addresses, Locale: told.Locale, Params: raw, Link: told.Link,
		}); err != nil {
			return err
		}
		if err := n.hookAll(ctx, tx, k.Name, e.ID, raw, "", "", told.Link); err != nil {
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

func (n *Notifications) prune(ctx context.Context, job *jobs.Job) error {
	deleted, err := store.New(n.d.Pool).PruneInbox(ctx, int32(Section.Of(n.d.Settings).RetentionDays))
	job.Result = map[string]int64{"deleted": deleted}
	return err
}
