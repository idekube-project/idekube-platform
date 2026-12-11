package notification

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"strings"
	"time"

	"github.com/wneessen/go-mail"

	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	"github.com/idekube-project/idekube-platform/backend/core/platform"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
	"github.com/idekube-project/idekube-platform/backend/modules/notification/store"
)

const (
	// An email that failed this often is given up on.
	emailAttempts = 5
	// An email that could not be sent within this long is no longer news.
	emailMaxAge = 24 * time.Hour
)

type Settings struct {
	SMTPHost        string          `json:"smtp_host" doc:"The mail server; empty sends no email."`
	SMTPPort        int             `json:"smtp_port" minimum:"1" maximum:"65535"`
	SMTPSecurity    string          `json:"smtp_security" enum:"starttls,tls,none" doc:"starttls upgrades a plain connection and refuses to go on without it; tls connects with TLS from the start, usually on port 465."`
	SMTPUsername    string          `json:"smtp_username" doc:"Empty sends without signing in."`
	SMTPPassword    settings.Secret `json:"smtp_password"`
	From            string          `json:"from" doc:"The sender, e.g. IDEKube <noreply@example.org>."`
	EmailsPerMinute int             `json:"emails_per_minute" advanced:"true" minimum:"1" maximum:"6000" doc:"At most this many emails go out each minute, across the replicas."`
	EmailOff        []string        `json:"email_off" doc:"The kinds of notification never sent by email, whatever people choose, e.g. team.invited, which also stops inviting people to teams by address."`
	RetentionDays   int             `json:"retention_days" unit:"days" advanced:"true" minimum:"1" doc:"Notifications older than this are deleted, read or not."`
	Webhooks        []Webhook       `json:"webhooks" doc:"Chat channels and services told of the notifications of the kinds they ask for."`
	UserWebhooks    bool            `json:"user_webhooks" doc:"Whether people may have what reaches their inbox posted to a webhook of their own, at a public address."`
	// Across the replicas, as emails are.
	WebhooksPerMinute int `json:"webhooks_per_minute" advanced:"true" minimum:"1" maximum:"6000" doc:"At most this many webhook calls are made each minute, across the replicas."`
}

func (s Settings) Validate() error {
	if s.SMTPHost != "" && s.From == "" {
		return errors.New("from: a mail server needs a sender")
	}
	return validWebhooks(s.Webhooks)
}

var Section = settings.New("notification", "Notifications", func() Settings {
	return Settings{
		SMTPPort: 587, SMTPSecurity: "starttls", EmailsPerMinute: 60, RetentionDays: 90,
		EmailOff: []string{}, Webhooks: []Webhook{}, WebhooksPerMinute: 600,
	}
})

func (s Settings) client() (*mail.Client, error) {
	options := []mail.Option{mail.WithPort(s.SMTPPort), mail.WithTimeout(30 * time.Second)}
	switch s.SMTPSecurity {
	case "tls":
		options = append(options, mail.WithSSL())
	case "none":
		options = append(options, mail.WithTLSPolicy(mail.NoTLS))
	default:
		options = append(options, mail.WithTLSPolicy(mail.TLSMandatory))
	}
	if s.SMTPUsername != "" {
		options = append(options, mail.WithSMTPAuth(mail.SMTPAuthAutoDiscover),
			mail.WithUsername(s.SMTPUsername), mail.WithPassword(string(s.SMTPPassword)))
	}
	return mail.NewClient(s.SMTPHost, options...)
}

// footers tell where to choose what arrives by email, in each language.
var footers = map[string]string{
	"en": "Choose which notifications reach you by email: %s",
	"zh": "选择哪些通知通过邮件发送给你：%s",
	"fr": "Choisissez les notifications que vous recevez par e-mail : %s",
}

// outgoing is an email owed: of a notification in someone's inbox, or to
// an address of no account.
type outgoing struct {
	Kind, Title, Body, Link, Locale string
	Params                          []byte
	Address                         *string
	// Of no account: nobody has preferences to point to.
	Unknown bool
}

// message writes a notification as an email in its reader's language.
func (n *Notifications) message(cfg Settings, row outgoing) (*mail.Msg, error) {
	subject, body := row.Title, row.Body
	if kind, ok := n.d.Notices.Kind(row.Kind); ok {
		var params map[string]string
		if err := json.Unmarshal(row.Params, &params); err != nil {
			return nil, err
		}
		subject, body = kind.Written(row.Locale, params)
	}
	site, base := platform.Section.Of(n.d.Settings).SiteName, platform.ExternalURL(n.d.Settings)
	footer, ok := footers[row.Locale]
	if !ok {
		footer = footers["en"]
	}
	footer = fmt.Sprintf(footer, base+"/profile?tab=notifications")
	if row.Unknown {
		footer = ""
	}
	link := ""
	if row.Link != "" && base != "" {
		link = base + row.Link
	}

	m := mail.NewMsg()
	if err := m.From(cfg.From); err != nil {
		return nil, err
	}
	if err := m.To(*row.Address); err != nil {
		return nil, err
	}
	m.Subject(fmt.Sprintf("[%s] %s", site, subject))
	m.SetDate()
	m.SetMessageID()
	signed := ""
	if footer != "" {
		signed = "--\n" + footer
	}
	plain := strings.Join(nonEmpty(body, link, signed), "\n\n")
	m.SetBodyString(mail.TypeTextPlain, plain)
	var b strings.Builder
	b.WriteString(`<div style="font-family:sans-serif;font-size:14px;line-height:1.5">`)
	for paragraph := range strings.SplitSeq(body, "\n\n") {
		fmt.Fprintf(&b, "<p>%s</p>", strings.ReplaceAll(html.EscapeString(paragraph), "\n", "<br>"))
	}
	if link != "" {
		fmt.Fprintf(&b, `<p><a href="%s">%s</a></p>`, html.EscapeString(link), html.EscapeString(link))
	}
	if footer != "" {
		fmt.Fprintf(&b, `<p style="color:#888;font-size:12px">%s</p>`, html.EscapeString(footer))
	}
	b.WriteString(`</div>`)
	m.AddAlternativeString(mail.TypeTextHTML, b.String())
	return m, nil
}

func nonEmpty(parts ...string) []string {
	var kept []string
	for _, p := range parts {
		if p != "" {
			kept = append(kept, p)
		}
	}
	return kept
}

// budget is how many more a channel may send now: no minute sends more than
// perMinute, whenever and however often the sender runs. One run at a time
// sends, so what it counts is not spent meanwhile.
func budget(ctx context.Context, q *store.Queries, channel string, perMinute int) (int, error) {
	sent, err := q.SentLastMinute(ctx, channel)
	return max(perMinute-int(sent), 0), err
}

type owedEmail struct {
	outgoing
	sent   func() error
	failed func(error) error
}

// send sends transactional emails owed (direct-address mail first, then
// single-user notices), as many as a minute allows.
func (n *Notifications) send(ctx context.Context, job *jobs.Job) error {
	cfg := Section.Of(n.d.Settings)
	q := store.New(n.d.Pool)
	if _, err := q.GiveUpOld(ctx, emailMaxAge.Seconds()); err != nil {
		return err
	}
	if _, err := q.GiveUpMail(ctx, store.GiveUpMailParams{Attempts: emailAttempts, MaxAgeS: emailMaxAge.Seconds()}); err != nil || cfg.SMTPHost == "" {
		return err
	}
	left, err := budget(ctx, q, "email", cfg.EmailsPerMinute)
	if err != nil || left == 0 {
		return err
	}
	known := n.knownKinds()
	outbox, err := q.DueMail(ctx, store.DueMailParams{Known: known, Lim: int32(left)})
	if err != nil {
		return err
	}
	var due []store.DueTransactionalEmailsRow
	if rem := left - len(outbox); rem > 0 {
		due, err = q.DueTransactionalEmails(ctx, store.DueTransactionalEmailsParams{Known: known, Lim: int32(rem)})
		if err != nil {
			return err
		}
	}
	all := make([]owedEmail, 0, len(outbox)+len(due))
	for _, row := range outbox {
		if !n.canRender(row.Kind, "", "") {
			continue
		}
		all = append(all, owedEmail{
			outgoing: outgoing{
				Kind: row.Kind, Link: row.Link, Locale: row.Locale, Params: row.Params, Address: &row.Address, Unknown: true,
			},
			sent: func() error { return q.Mailed(ctx, row.ID) },
			failed: func(err error) error {
				return q.MailFailed(ctx, store.MailFailedParams{ID: row.ID, Error: cmp.Or(err.Error(), "failed")})
			},
		})
	}
	for _, row := range due {
		if !n.canRender(row.Kind, row.Title, row.Body) {
			continue
		}
		all = append(all, owedEmail{
			outgoing: outgoing{
				Kind: row.Kind, Title: row.Title, Body: row.Body, Link: row.Link, Locale: row.Locale, Params: row.Params,
				Address: row.Address,
			},
			sent: func() error { return q.Emailed(ctx, row.ID) },
			failed: func(err error) error {
				return q.EmailFailed(ctx, store.EmailFailedParams{ID: row.ID, Error: cmp.Or(err.Error(), "failed"), Attempts: emailAttempts})
			},
		})
	}
	return n.deliverEmails(ctx, job, cfg, q, all)
}

// sendBulk sends announcement emails on the low-priority queue while reserving
// rate-limit headroom for transactional emails.
func (n *Notifications) sendBulk(ctx context.Context, job *jobs.Job) error {
	cfg := Section.Of(n.d.Settings)
	q := store.New(n.d.Pool)
	if _, err := q.GiveUpOld(ctx, emailMaxAge.Seconds()); err != nil || cfg.SMTPHost == "" {
		return err
	}
	left, err := budget(ctx, q, "email", cfg.EmailsPerMinute)
	if err != nil || left == 0 {
		return err
	}
	reserve := 0
	if cfg.EmailsPerMinute >= 5 {
		reserve = min(cfg.EmailsPerMinute/5, 10)
	}
	avail := left - reserve
	if avail <= 0 {
		return nil
	}
	due, err := q.DueBulkEmails(ctx, store.DueBulkEmailsParams{Known: n.knownKinds(), Lim: int32(avail)})
	if err != nil || len(due) == 0 {
		return err
	}
	all := make([]owedEmail, 0, len(due))
	for _, row := range due {
		if !n.canRender(row.Kind, row.Title, row.Body) {
			continue
		}
		all = append(all, owedEmail{
			outgoing: outgoing{
				Kind: row.Kind, Title: row.Title, Body: row.Body, Link: row.Link, Locale: row.Locale, Params: row.Params,
				Address: row.Address,
			},
			sent: func() error { return q.Emailed(ctx, row.ID) },
			failed: func(err error) error {
				return q.EmailFailed(ctx, store.EmailFailedParams{ID: row.ID, Error: cmp.Or(err.Error(), "failed"), Attempts: emailAttempts})
			},
		})
	}
	return n.deliverEmails(ctx, job, cfg, q, all)
}

func (n *Notifications) deliverEmails(ctx context.Context, job *jobs.Job, cfg Settings, q *store.Queries, all []owedEmail) error {
	if len(all) == 0 {
		return nil
	}
	if err := q.Sending(ctx, store.SendingParams{Channel: "email", N: int32(len(all))}); err != nil {
		return err
	}
	client, err := cfg.client()
	if err != nil {
		return apierr.Permanent(err)
	}
	if err := client.DialWithContext(ctx); err != nil {
		return fmt.Errorf("the mail server %s cannot be reached: %w", cfg.SMTPHost, err)
	}
	defer func() { _ = client.Close() }()
	sent := 0
	for _, email := range all {
		m, err := n.message(cfg, email.outgoing)
		if err == nil {
			err = client.Send(m)
		}
		if err != nil {
			err = email.failed(err)
		} else {
			sent++
			err = email.sent()
		}
		if err != nil {
			return err
		}
	}
	job.Result = map[string]int{"sent": sent, "failed": len(all) - sent}
	return nil
}
