package notification

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/audit"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/notice"
	"github.com/idekube-project/idekube-platform/backend/modules/notification/store"
)

type NotificationOut struct {
	ID        int64             `json:"id"`
	Kind      string            `json:"kind" doc:"What it is about, e.g. announcement or workspace.failed."`
	Params    map[string]string `json:"params" doc:"What the UI writes a kind's message from."`
	Title     string            `json:"title" doc:"An announcement's own words; empty for other kinds."`
	Body      string            `json:"body"`
	Link      string            `json:"link" doc:"A path of the platform's UI it is about; may be empty."`
	CreatedAt time.Time         `json:"created_at"`
	ReadAt    *time.Time        `json:"read_at"`
}

func notificationOut(row store.NotificationInbox) NotificationOut {
	params := map[string]string{}
	_ = json.Unmarshal(row.Params, &params)
	return NotificationOut{
		ID: row.ID, Kind: row.Kind, Params: params, Title: row.Title, Body: row.Body, Link: row.Link,
		CreatedAt: row.CreatedAt, ReadAt: row.ReadAt,
	}
}

type Unread struct {
	Count int64 `json:"count"`
}

type ReadIn struct {
	IDs []int64 `json:"ids,omitempty" maxItems:"500" required:"false"`
	All bool    `json:"all,omitempty" required:"false" doc:"Every notification, instead of those in ids."`
}

// Kind is one of the kinds of notification people choose about: an
// announcement, or what a module declares it tells them of. The API
// describes it as the enum of them all.
type Kind string

func (Kind) Schema(huma.Registry) *huma.Schema { return api.Ref("NotificationKind") }

type Preference struct {
	Kind  Kind `json:"kind"`
	Email bool `json:"email" doc:"Sent by email as well as to the inbox."`
}

type Audience struct {
	Kind string   `json:"kind" enum:"all,teams,roles,users"`
	IDs  []string `json:"ids,omitempty" required:"false" maxItems:"1000" doc:"Team or user IDs, or role names."`
}

type AnnouncementIn struct {
	Title    string   `json:"title" minLength:"1" maxLength:"200"`
	Body     string   `json:"body" minLength:"1" maxLength:"10000"`
	Audience Audience `json:"audience"`
	Email    bool     `json:"email" doc:"Also by email, to whoever has an address and wants announcements so."`
}

type AnnouncementOut struct {
	ID         uuid.UUID `json:"id"`
	AuthorName string    `json:"author_name"`
	Title      string    `json:"title"`
	Body       string    `json:"body"`
	Audience   Audience  `json:"audience"`
	Email      bool      `json:"email"`
	Recipients int32     `json:"recipients" doc:"How many people it reached."`
	CreatedAt  time.Time `json:"created_at"`
}

func announcementOut(row store.NotificationAnnouncement) AnnouncementOut {
	var audience Audience
	_ = json.Unmarshal(row.Audience, &audience)
	return AnnouncementOut{
		ID: row.ID, AuthorName: row.AuthorName, Title: row.Title, Body: row.Body, Audience: audience,
		Email: row.Email, Recipients: row.Recipients, CreatedAt: row.CreatedAt,
	}
}

type TestOut struct {
	Queued bool `json:"queued" doc:"Whether an email is on its way: the caller has an address and a mail server is set."`
}

// uuids reads the IDs of an audience of teams or users.
func uuids(ids []string) ([]uuid.UUID, error) {
	out := make([]uuid.UUID, len(ids))
	for i, id := range ids {
		parsed, err := uuid.Parse(id)
		if err != nil {
			return nil, apierr.Invalid("audience.ids.%d: not an ID", i)
		}
		out[i] = parsed
	}
	return out, nil
}

func (n *Notifications) routes(a *api.API) {
	op := func(method, path, id string) api.Op { return api.Operation(method, path, id, "notifications") }
	var kinds []string
	for _, k := range n.preferred() {
		kinds = append(kinds, k.Name)
	}
	a.Enum("NotificationKind", "What people are told of, and choose whether by email too.", kinds)

	api.Register(a, op(http.MethodGet, "/v1/notifications", "list_notifications"), api.Authenticated,
		func(ctx context.Context, r *api.Request, in *struct {
			api.Paging
			Unread bool `query:"unread"`
		},
		) (*api.Body[api.Page[NotificationOut]], error) {
			q := store.New(r.Tx)
			rows, err := q.ListInbox(ctx, store.ListInboxParams{
				UserID: r.Actor.ID, Unread: in.Unread, Lim: in.Limit, Off: in.Offset,
			})
			if err != nil {
				return nil, err
			}
			total, err := q.CountInbox(ctx, store.CountInboxParams{UserID: r.Actor.ID, Unread: in.Unread})
			page := api.Page[NotificationOut]{Items: make([]NotificationOut, len(rows)), Total: total}
			for i, row := range rows {
				page.Items[i] = notificationOut(row)
			}
			return api.Reply(page), err
		})

	api.Register(a, op(http.MethodGet, "/v1/notifications/unread", "count_unread_notifications"), api.Authenticated,
		func(ctx context.Context, r *api.Request, _ *struct{}) (*api.Body[Unread], error) {
			count, err := store.New(r.Tx).CountInbox(ctx, store.CountInboxParams{UserID: r.Actor.ID, Unread: true})
			return api.Reply(Unread{Count: count}), err
		})

	api.Register(a, op(http.MethodPost, "/v1/notifications/read", "read_notifications"), api.Authenticated,
		func(ctx context.Context, r *api.Request, in *struct{ Body ReadIn }) (*api.Body[Unread], error) {
			q := store.New(r.Tx)
			if _, err := q.MarkRead(ctx, store.MarkReadParams{UserID: r.Actor.ID, Every: in.Body.All, Ids: in.Body.IDs}); err != nil {
				return nil, err
			}
			count, err := q.CountInbox(ctx, store.CountInboxParams{UserID: r.Actor.ID, Unread: true})
			return api.Reply(Unread{Count: count}), err
		})

	api.Register(a, op(http.MethodGet, "/v1/notifications/preferences", "list_notification_preferences"), api.Authenticated,
		func(ctx context.Context, r *api.Request, _ *struct{}) (*api.Body[[]Preference], error) {
			out, err := n.preferences(ctx, r.Tx, r.Actor.ID)
			return api.Reply(out), err
		})

	setting := op(http.MethodPut, "/v1/notifications/preferences", "update_notification_preferences")
	setting.Description = "Choose, kind by kind, which notifications are sent by email as well."
	api.Register(a, setting, api.Authenticated,
		func(ctx context.Context, r *api.Request, in *struct{ Body []Preference }) (*api.Body[[]Preference], error) {
			q := store.New(r.Tx)
			for _, p := range in.Body {
				if !slices.ContainsFunc(n.preferred(), func(k notice.Kind) bool { return k.Name == string(p.Kind) }) {
					return nil, apierr.Invalid("no notifications of kind %s", p.Kind)
				}
				if err := q.SetPreference(ctx, store.SetPreferenceParams{UserID: r.Actor.ID, Kind: string(p.Kind), Email: p.Email}); err != nil {
					return nil, err
				}
			}
			out, err := n.preferences(ctx, r.Tx, r.Actor.ID)
			return api.Reply(out), err
		})

	announce := api.Created(op(http.MethodPost, "/v1/announcements", "create_announcement"))
	announce.Description = "Deliver an announcement to the inbox of its audience, and by email if asked."
	api.Register(a, announce, api.Require(Send),
		func(ctx context.Context, r *api.Request, in *struct{ Body AnnouncementIn }) (*api.Body[AnnouncementOut], error) {
			body := in.Body
			target := store.AnnounceParams{Everyone: body.Audience.Kind == "all", Users: []uuid.UUID{}, Teams: []uuid.UUID{}, Roles: []string{}}
			var err error
			switch body.Audience.Kind {
			case "teams":
				target.Teams, err = uuids(body.Audience.IDs)
			case "users":
				target.Users, err = uuids(body.Audience.IDs)
			case "roles":
				target.Roles = body.Audience.IDs
			}
			if err != nil {
				return nil, err
			}
			audience, err := json.Marshal(body.Audience)
			if err != nil {
				return nil, err
			}
			q := store.New(r.Tx)
			row, err := q.CreateAnnouncement(ctx, store.CreateAnnouncementParams{
				AuthorID: &r.Actor.ID, AuthorName: r.Actor.Username, Title: body.Title, Body: body.Body,
				Audience: audience, Email: body.Email,
			})
			if err != nil {
				return nil, err
			}
			target.ID = row.ID
			reached, err := q.Announce(ctx, target)
			if err != nil {
				return nil, err
			}
			row.Recipients = int32(reached)
			if err := q.SetRecipients(ctx, store.SetRecipientsParams{ID: row.ID, Recipients: row.Recipients}); err != nil {
				return nil, err
			}
			if body.Email {
				if err := n.flush(ctx, r.Tx); err != nil {
					return nil, err
				}
			}
			err = n.d.Audit.Record(ctx, r.Tx, r.Actor, "notification.announce", row.ID.String(),
				audit.Detail{"title": body.Title, "audience": body.Audience.Kind, "recipients": reached, "email": body.Email})
			return api.Reply(announcementOut(row)), err
		})

	api.Register(a, op(http.MethodGet, "/v1/announcements", "list_announcements"), api.Require(Send),
		func(ctx context.Context, r *api.Request, in *api.Paging) (*api.Body[api.Page[AnnouncementOut]], error) {
			q := store.New(r.Tx)
			rows, err := q.ListAnnouncements(ctx, store.ListAnnouncementsParams{Lim: in.Limit, Off: in.Offset})
			if err != nil {
				return nil, err
			}
			total, err := q.CountAnnouncements(ctx)
			page := api.Page[AnnouncementOut]{Items: make([]AnnouncementOut, len(rows)), Total: total}
			for i, row := range rows {
				page.Items[i] = announcementOut(row)
			}
			return api.Reply(page), err
		})

	trial := op(http.MethodPost, "/v1/notifications/test", "test_notification")
	trial.Description = "Send the caller a notification by email, to try the mail server."
	api.Register(a, trial, api.Require(Send),
		func(ctx context.Context, r *api.Request, _ *struct{}) (*api.Body[TestOut], error) {
			q := store.New(r.Tx)
			source := "test:" + uuid.NewString()
			if _, err := q.Notify(ctx, store.NotifyParams{
				Kind: test, Source: source, Params: json.RawMessage("{}"), Link: "/notifications",
				Title: "Test", Body: "This is a test of the platform's notifications. They work.",
				EmailByDefault: true, Users: []uuid.UUID{r.Actor.ID},
			}); err != nil {
				return nil, err
			}
			owed, err := q.EmailOwed(ctx, store.EmailOwedParams{UserID: r.Actor.ID, Source: source})
			if err != nil || !owed {
				return api.Reply(TestOut{}), err
			}
			return api.Reply(TestOut{Queued: Section.Of(n.d.Settings).SMTPHost != ""}), n.flush(ctx, r.Tx)
		})
}

// preferences is what someone chose for each kind, or its default.
func (n *Notifications) preferences(ctx context.Context, tx *db.Tx, user uuid.UUID) ([]Preference, error) {
	rows, err := store.New(tx).ListPreferences(ctx, user)
	if err != nil {
		return nil, err
	}
	chosen := map[string]bool{}
	for _, row := range rows {
		chosen[row.Kind] = row.Email
	}
	kinds := n.preferred()
	out := make([]Preference, len(kinds))
	for i, k := range kinds {
		email, ok := chosen[k.Name]
		if !ok {
			email = k.Email
		}
		out[i] = Preference{Kind: Kind(k.Name), Email: email}
	}
	return out, nil
}
