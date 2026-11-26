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

	"github.com/idekube-project/idekube-platform/backend/core/apierr"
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
	d.Notices.Delivered(n.deliver, func(kind string) bool {
		return Section.Of(d.Settings).SMTPHost != "" && n.emails(kind)
	})
	// Populate the known notification kinds into the settings schema so the UI
	// renders searchable multi-tag selectors instead of raw text lists.
	d.Settings.OnSchema(Section.Name(), func(schema settings.Doc) {
		kinds := make([]any, 0, len(n.preferred()))
		for _, k := range n.preferred() {
			kinds = append(kinds, k.Name)
		}
		if props, ok := schema["properties"].(settings.Doc); ok {
			if field, ok := props["email_off"].(settings.Doc); ok {
				if items, ok := field["items"].(settings.Doc); ok {
					items["enum"] = kinds
				}
			}
		}
		if defs, ok := schema["$defs"].(settings.Doc); ok {
			if webhook, ok := defs["Webhook"].(settings.Doc); ok {
				if props, ok := webhook["properties"].(settings.Doc); ok {
					if field, ok := props["kinds"].(settings.Doc); ok {
						if items, ok := field["items"].(settings.Doc); ok {
							items["enum"] = slices.Clone(kinds)
						}
					}
				}
			}
		}
	})
	// The kinds email is turned off for are kinds there are.
	d.Settings.OnUpdate(Section.Name(), func(_ context.Context, _ *db.Tx, _, after any) error {
		for _, kind := range after.(Settings).EmailOff {
			if !slices.ContainsFunc(n.preferred(), func(k notice.Kind) bool { return k.Name == kind }) {
				return apierr.Invalid("email_off: there is no notification of the kind %s", kind)
			}
		}
		return nil
	})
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
		mailed := n.emails(k.Name)
		if _, err := q.Notify(ctx, store.NotifyParams{
			Kind: k.Name, Source: e.ID, Params: raw, Link: told.Link, EmailByDefault: k.Email, Users: to,
			Title: "", Body: "", Mailed: mailed,
		}); err != nil {
			return err
		}
		if mailed {
			if err := q.Mail(ctx, store.MailParams{
				Kind: k.Name, Source: e.ID, Addresses: told.Addresses, Locale: told.Locale, Params: raw, Link: told.Link,
			}); err != nil {
				return err
			}
		}
		if err := n.hookAll(ctx, tx, k.Name, e.ID, raw, "", "", told.Link); err != nil {
			return err
		}
		return n.flush(ctx, tx)
	})
}

// emails tells whether notifications of a kind may be sent by email: the
// administrators may turn it off for some, e.g. for invitations by address.
func (n *Notifications) emails(kind string) bool {
	return !slices.Contains(Section.Of(n.d.Settings).EmailOff, kind)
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
