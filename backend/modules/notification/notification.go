// Package notification tells people what concerns them:
// in an inbox in the platform and, for what matters, by email. It hears of
// what happens through events, and administrators announce what they want.
package notification

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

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
	// Transactional emails (password resets, invitations, single-user notices).
	sender = "notification.email"
	// Bulk announcement emails, separated so blasts cannot starve transactional mail.
	bulkSender = "notification.email_bulk"
	// Background fan-out for announcements.
	announcer     = "notification.announce"
	announceBatch = 1000
	pruneBatch    = 5000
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
			{Name: sender, Every: time.Minute, Priority: jobs.PriorityHigh, Run: n.send},
			{Name: bulkSender, Every: time.Minute, Priority: jobs.PriorityLow, Run: n.sendBulk},
			{Name: announcer, Priority: jobs.PriorityLow, Timeout: 30 * time.Minute, Run: n.fanOutAnnouncement},
			{Name: hooker, Every: time.Minute, Run: n.hook},
			{Name: "notification.prune", Every: 24 * time.Hour, Priority: jobs.PriorityLow, Run: n.prune},
		},
		Reseal: n.reseal,
	}
}

// isPrivateNotice reports whether a notice carries a direct-address or
// secret-link payload (such as password resets or team invitations) that must
// never be broadcast to webhooks.
func isPrivateNotice(kind string, to []uuid.UUID, told notice.Notice) bool {
	if kind == "auth.password_reset" || kind == "team.invited" {
		return true
	}
	if len(told.Addresses) > 0 && len(to) == 0 {
		return true
	}
	return strings.Contains(told.Link, "#")
}

// knownKinds lists the notice kinds registered on this replica so older
// replicas during a rolling upgrade skip future kinds they cannot render.
func (n *Notifications) knownKinds() []string {
	kinds := n.d.Notices.Kinds()
	out := make([]string, len(kinds))
	for i, k := range kinds {
		out[i] = k.Name
	}
	return out
}

// canRender reports whether this replica has text or a registered notice kind
// for a queued row; rows with neither belong to a newer release's kind.
func (n *Notifications) canRender(kind, title, body string) bool {
	if title != "" || body != "" {
		return true
	}
	_, ok := n.d.Notices.Kind(kind)
	return ok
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
		private := isPrivateNotice(k.Name, to, told)
		if len(to) == 0 && len(told.Addresses) == 0 {
			if private {
				return nil
			}
			return n.hookAll(ctx, tx, k.Name, e.ID, raw, "", "", told.Link)
		}
		q := store.New(tx)
		mailed := n.emails(k.Name)
		if len(to) > 0 {
			if _, err := q.Notify(ctx, store.NotifyParams{
				Kind: k.Name, Source: e.ID, Params: raw, Link: told.Link, EmailByDefault: k.Email, Users: to,
				Title: "", Body: "", Mailed: mailed,
			}); err != nil {
				return err
			}
		}
		if mailed && len(told.Addresses) > 0 {
			if err := q.Mail(ctx, store.MailParams{
				Kind: k.Name, Source: e.ID, Addresses: told.Addresses, Locale: told.Locale, Params: raw, Link: told.Link,
			}); err != nil {
				return err
			}
		}
		if !private {
			if err := n.hookAll(ctx, tx, k.Name, e.ID, raw, "", "", told.Link); err != nil {
				return err
			}
		}
		return n.flush(ctx, tx)
	})
}

// emails tells whether notifications of a kind may be sent by email: the
// administrators may turn it off for some, e.g. for invitations by address.
func (n *Notifications) emails(kind string) bool {
	return !slices.Contains(Section.Of(n.d.Settings).EmailOff, kind)
}

// flush has transactional emails owed sent now rather than at the next minute.
func (n *Notifications) flush(ctx context.Context, tx *db.Tx) error {
	_, err := n.d.Jobs.Enqueue(ctx, tx, sender, nil, jobs.Options{Key: jobs.ScheduleKey(sender)})
	return err
}

// flushBulk has bulk announcement emails sent on the low-priority queue.
func (n *Notifications) flushBulk(ctx context.Context, tx *db.Tx) error {
	_, err := n.d.Jobs.Enqueue(ctx, tx, bulkSender, nil, jobs.Options{Key: jobs.ScheduleKey(bulkSender)})
	return err
}

type announcePayload struct {
	ID uuid.UUID `json:"id"`
}

func (n *Notifications) fanOutAnnouncement(ctx context.Context, job *jobs.Job) error {
	payload, err := jobs.Decode[announcePayload](job)
	if err != nil {
		return apierr.Permanent(err)
	}
	row, err := store.New(n.d.Pool).GetAnnouncement(ctx, payload.ID)
	if db.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var audience Audience
	if err := json.Unmarshal(row.Audience, &audience); err != nil {
		return apierr.Permanent(err)
	}
	filter := store.AnnounceAudienceBatchParams{
		Everyone: audience.Kind == "all",
		Users:    []uuid.UUID{},
		Teams:    []uuid.UUID{},
		Roles:    []string{},
		Tags:     []string{},
		Lim:      announceBatch,
	}
	switch audience.Kind {
	case "teams":
		filter.Teams, err = uuids(audience.IDs)
	case "users":
		filter.Users, err = uuids(audience.IDs)
	case "roles":
		filter.Roles = audience.IDs
	case "tags":
		filter.Tags = audience.IDs
	}
	if err != nil {
		return apierr.Permanent(err)
	}

	if err := store.New(n.d.Pool).SetAnnouncementDelivering(ctx, row.ID); err != nil {
		return err
	}
	source := "announcement:" + row.ID.String()
	userWebhooks := Section.Of(n.d.Settings).UserWebhooks
	userHooksQueued := false
	for {
		var batch []uuid.UUID
		err := db.In(ctx, n.d.Pool, func(tx *db.Tx) error {
			q := store.New(tx)
			var err error
			batch, err = q.AnnounceAudienceBatch(ctx, filter)
			if err != nil || len(batch) == 0 {
				return err
			}
			if _, err := q.AnnounceUsersBatch(ctx, store.AnnounceUsersBatchParams{ID: row.ID, Users: batch}); err != nil {
				return err
			}
			if userWebhooks {
				reached, err := q.HookInboxUsers(ctx, store.HookInboxUsersParams{Source: source, Users: batch})
				if err != nil {
					return err
				}
				userHooksQueued = userHooksQueued || reached > 0
			}
			return nil
		})
		if err != nil {
			return err
		}
		if len(batch) == 0 {
			break
		}
		filter.AfterID = batch[len(batch)-1]
		if len(batch) < announceBatch {
			break
		}
	}

	var recipients int64
	err = db.In(ctx, n.d.Pool, func(tx *db.Tx) error {
		q := store.New(tx)
		var err error
		recipients, err = q.CountInboxBySource(ctx, source)
		if err != nil {
			return err
		}
		if err := q.SetRecipients(ctx, store.SetRecipientsParams{ID: row.ID, Recipients: int32(recipients)}); err != nil {
			return err
		}
		platformHooksQueued, err := n.hookPlatform(ctx, tx, announcement, source, []byte("{}"), row.Title, row.Body, "/notifications")
		if err != nil {
			return err
		}
		if platformHooksQueued || userHooksQueued {
			if _, err := n.d.Jobs.Enqueue(ctx, tx, hooker, nil, jobs.Options{Key: jobs.ScheduleKey(hooker)}); err != nil {
				return err
			}
		}
		if row.Email && recipients > 0 {
			return n.flushBulk(ctx, tx)
		}
		return nil
	})
	job.Result = map[string]int64{"recipients": recipients}
	return err
}

func (n *Notifications) prune(ctx context.Context, job *jobs.Job) error {
	days := int32(Section.Of(n.d.Settings).RetentionDays)
	q := store.New(n.d.Pool)
	total := int64(0)
	announcements := int64(0)
	for {
		deleted, err := q.PruneInbox(ctx, store.PruneInboxParams{Days: days, Batch: pruneBatch})
		total += deleted
		job.Result = map[string]int64{"deleted": total, "announcements_deleted": announcements}
		if err != nil {
			return err
		}
		if deleted < pruneBatch {
			break
		}
	}
	for {
		deleted, err := q.PruneAnnouncements(ctx, store.PruneAnnouncementsParams{Days: days, Batch: pruneBatch})
		announcements += deleted
		job.Result = map[string]int64{"deleted": total, "announcements_deleted": announcements}
		if err != nil || deleted < pruneBatch {
			return err
		}
	}
}

const resealMaxRetries = 5

func (n *Notifications) reseal(ctx context.Context, tx *db.Tx) (int, error) {
	q := store.New(tx)
	rows, err := q.ListUserWebhooksForReseal(ctx)
	if err != nil {
		return 0, err
	}
	count := 0
	for _, row := range rows {
		current := row.UrlSealed
		for attempt := range resealMaxRetries {
			sealed, changed, err := n.d.Signer.Reseal(current)
			if err != nil {
				return count, err
			}
			if !changed {
				break
			}
			updated, err := q.UpdateUserWebhookSealed(ctx, store.UpdateUserWebhookSealedParams{
				UserID:    row.UserID,
				OldSealed: current,
				NewSealed: sealed,
			})
			if err != nil {
				return count, err
			}
			if updated == 1 {
				count++
				break
			}
			fresh, err := q.GetUserWebhook(ctx, row.UserID)
			if db.IsNotFound(err) {
				break
			}
			if err != nil {
				return count, err
			}
			if !n.d.Signer.Stale(fresh.UrlSealed) {
				break
			}
			if attempt == resealMaxRetries-1 {
				return count, fmt.Errorf("reseal user webhook for user %s: concurrent updates", row.UserID)
			}
			current = fresh.UrlSealed
		}
	}
	return count, nil
}
