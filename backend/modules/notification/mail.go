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
	RetentionDays   int             `json:"retention_days" unit:"days" advanced:"true" minimum:"1" doc:"Notifications older than this are deleted, read or not."`
}

func (s Settings) Validate() error {
	if s.SMTPHost != "" && s.From == "" {
		return errors.New("from: a mail server needs a sender")
	}
	return nil
}

var Section = settings.New("notification", "Notifications", func() Settings {
	return Settings{SMTPPort: 587, SMTPSecurity: "starttls", EmailsPerMinute: 60, RetentionDays: 90}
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

// message writes a notification as an email in its reader's language.
func (n *Notifications) message(cfg Settings, row store.DueEmailsRow) (*mail.Msg, error) {
	subject, body := row.Title, row.Body
	if row.Kind != "announcement" && row.Kind != test {
		var params map[string]string
		if err := json.Unmarshal(row.Params, &params); err != nil {
			return nil, err
		}
		subject, body = written(row.Kind, row.Locale, params)
	}
	site, base := platform.Section.Of(n.d.Settings).SiteName, platform.ExternalURL(n.d.Settings)
	footer, ok := footers[row.Locale]
	if !ok {
		footer = footers["en"]
	}
	footer = fmt.Sprintf(footer, base+"/profile?tab=notifications")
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
	plain := strings.Join(nonEmpty(body, link, "--\n"+footer), "\n\n")
	m.SetBodyString(mail.TypeTextPlain, plain)
	var b strings.Builder
	b.WriteString(`<div style="font-family:sans-serif;font-size:14px;line-height:1.5">`)
	for paragraph := range strings.SplitSeq(body, "\n\n") {
		fmt.Fprintf(&b, "<p>%s</p>", strings.ReplaceAll(html.EscapeString(paragraph), "\n", "<br>"))
	}
	if link != "" {
		fmt.Fprintf(&b, `<p><a href="%s">%s</a></p>`, html.EscapeString(link), html.EscapeString(link))
	}
	fmt.Fprintf(&b, `<p style="color:#888;font-size:12px">%s</p></div>`, html.EscapeString(footer))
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

// send sends the emails owed, as many as a minute allows. One run at a time
// sends: a schedule's run is unique. A run that dies half-way sends the
// rest again, so an email is sent at least once.
func (n *Notifications) send(ctx context.Context, job *jobs.Job) error {
	cfg := Section.Of(n.d.Settings)
	q := store.New(n.d.Pool)
	if _, err := q.GiveUpOld(ctx, emailMaxAge.Seconds()); err != nil || cfg.SMTPHost == "" {
		return err
	}
	due, err := q.DueEmails(ctx, int32(cfg.EmailsPerMinute))
	if err != nil || len(due) == 0 {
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
	for _, row := range due {
		m, err := n.message(cfg, row)
		if err == nil {
			err = client.Send(m)
		}
		if err != nil {
			err = q.EmailFailed(ctx, store.EmailFailedParams{
				ID: row.ID, Error: cmp.Or(err.Error(), "failed"), Attempts: emailAttempts,
			})
		} else {
			sent++
			err = q.Emailed(ctx, row.ID)
		}
		if err != nil {
			return err
		}
	}
	job.Result = map[string]int{"sent": sent, "failed": len(due) - sent}
	return nil
}
