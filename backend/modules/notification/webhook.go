package notification

import (
	"bytes"
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"syscall"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	"github.com/idekube-project/idekube-platform/backend/core/logging"
	"github.com/idekube-project/idekube-platform/backend/core/platform"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
	"github.com/idekube-project/idekube-platform/backend/modules/notification/store"
)

const (
	// The job that calls the webhooks owed, enqueued as the mail sender is.
	hooker = "notification.webhook"
	// A call that failed this often, or that could not be made within a
	// day, is given up on.
	hookAttempts = 8
	hookMaxAge   = 24 * time.Hour
	// Calls a run makes at once, and how long one may take.
	hookParallel = 8
	hookTimeout  = 10 * time.Second
)

// Formats are what webhooks are sent as: the platform's own JSON, signed when
// the webhook has a secret, or the message of a chat service's incoming
// webhooks, which Mattermost, Rocket.Chat and Discord (at its /slack URL)
// take as Slack does.
var Formats = []string{"json", "slack", "feishu", "dingtalk"}

// Webhook is one of the platform's: it hears of the notifications of the
// kinds it asks for, whoever received them, once each.
type Webhook struct {
	Name string `json:"name" pattern:"^[a-z0-9][a-z0-9-]*$" maxLength:"64" patternDescription:"lower-case letters, digits and dashes, starting with a letter or digit"`
	// Chat services put their token in it.
	URL    settings.Secret `json:"url" doc:"Where to post, e.g. https://hooks.slack.com/services/..."`
	Format string          `json:"format" enum:"json,slack,feishu,dingtalk"`
	Secret settings.Secret `json:"secret" doc:"Signs what is posted: X-Idekube-Signature for json, the service's own signature for feishu and dingtalk. Empty signs nothing."`
	Kinds  []string        `json:"kinds" doc:"The kinds of notification it hears of, e.g. worker.offline or announcement; empty hears of all."`
	Locale string          `json:"locale" enum:"en,zh,fr" doc:"The language notifications are written in."`
}

func (w Webhook) hears(kind string) bool {
	return len(w.Kinds) == 0 || slices.Contains(w.Kinds, kind)
}

func validWebhooks(hooks []Webhook) error {
	seen := map[string]bool{}
	for _, w := range hooks {
		if seen[w.Name] {
			return fmt.Errorf("webhooks: %s is named twice", w.Name)
		}
		seen[w.Name] = true
		if _, err := hookURL(string(w.URL)); err != nil {
			return fmt.Errorf("webhooks: %s: %w", w.Name, err)
		}
	}
	return nil
}

// hookURL checks that raw is an http(s) URL; a masked one was checked when
// it was set.
func hookURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if raw == settings.Mask {
		return u, nil
	}
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return nil, errors.New("url: not an http(s) URL")
	}
	return u, nil
}

// hook is a notification written for a webhook.
type hook struct {
	Source, Kind, Title, Body, Link, Site string
	At                                    time.Time
}

// hookFrom writes what is owed in its language.
func (n *Notifications) hookFrom(row store.NotificationHooksDue, locale string) (hook, error) {
	title, body := row.Title, row.Body
	if kind, ok := n.d.Notices.Kind(row.Kind); ok {
		var params map[string]string
		if err := json.Unmarshal(row.Params, &params); err != nil {
			return hook{}, err
		}
		title, body = kind.Written(locale, params)
	}
	link := ""
	if base := platform.ExternalURL(n.d.Settings); row.Link != "" && base != "" {
		link = base + row.Link
	}
	return hook{
		Source: row.Source, Kind: row.Kind, Title: title, Body: body, Link: link,
		Site: platform.Section.Of(n.d.Settings).SiteName, At: row.CreatedAt,
	}, nil
}

// request is what posting h to target as format is, signed with secret.
func request(ctx context.Context, target, format, secret string, h hook) (*http.Request, error) {
	text := fmt.Sprintf("[%s] %s", h.Site, h.Title)
	if h.Body != "" {
		text += "\n" + h.Body
	}
	if h.Link != "" {
		text += "\n" + h.Link
	}
	now := time.Now()
	headers := http.Header{"Content-Type": {"application/json"}, "User-Agent": {"IDEKube-Webhook"}}
	var payload any
	switch format {
	case "slack":
		payload = map[string]string{"text": text}
	case "feishu":
		message := map[string]any{"msg_type": "text", "content": map[string]string{"text": text}}
		if secret != "" {
			// Feishu signs with the timestamp and the secret as the key, and nothing as the message.
			ts := strconv.FormatInt(now.Unix(), 10)
			mac := hmac.New(sha256.New, []byte(ts+"\n"+secret))
			message["timestamp"], message["sign"] = ts, base64.StdEncoding.EncodeToString(mac.Sum(nil))
		}
		payload = message
	case "dingtalk":
		payload = map[string]any{"msgtype": "text", "text": map[string]string{"content": text}}
		if secret != "" {
			ts := strconv.FormatInt(now.UnixMilli(), 10)
			mac := hmac.New(sha256.New, []byte(secret))
			mac.Write([]byte(ts + "\n" + secret))
			u, err := url.Parse(target)
			if err != nil {
				return nil, err
			}
			q := u.Query()
			q.Set("timestamp", ts)
			q.Set("sign", base64.StdEncoding.EncodeToString(mac.Sum(nil)))
			u.RawQuery = q.Encode()
			target = u.String()
		}
	default:
		payload = map[string]any{
			"id": h.Source, "kind": h.Kind, "title": h.Title, "body": h.Body, "link": h.Link,
			"site": h.Site, "at": h.At.UTC().Format(time.RFC3339),
		}
		headers.Set("X-Idekube-Event", h.Kind)
		headers.Set("X-Idekube-Delivery", h.Source)
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	if format == "json" && secret != "" {
		// As Stripe and others do: the time is signed too, so that what was
		// heard once is not taken again later.
		ts := strconv.FormatInt(now.Unix(), 10)
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write([]byte(ts + "."))
		mac.Write(raw)
		headers.Set("X-Idekube-Timestamp", ts)
		headers.Set("X-Idekube-Signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	r.Header = headers
	return r, nil
}

// answered reads whether a post was taken: a 2xx, and for the chat services
// that answer 200 to what they refuse, no error code in what they say.
func answered(format string, r *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(r.Body, 4096))
	if r.StatusCode < 200 || r.StatusCode > 299 {
		return fmt.Errorf("answered %s", r.Status)
	}
	var said struct {
		Code    *int   `json:"code"`
		ErrCode *int   `json:"errcode"`
		Msg     string `json:"msg"`
		ErrMsg  string `json:"errmsg"`
	}
	if format != "feishu" && format != "dingtalk" {
		return nil
	}
	// What is not JSON says no error code.
	_ = json.Unmarshal(body, &said)
	if code := cmp.Or(said.Code, said.ErrCode); code != nil && *code != 0 {
		return fmt.Errorf("refused: %d %s", *code, cmp.Or(said.Msg, said.ErrMsg))
	}
	return nil
}

// Clients post without following redirects. People's webhooks reach only
// public addresses, so that nobody makes the platform call into its own
// network; the platform's are set by administrators, who may.
var (
	platformClient = &http.Client{Timeout: hookTimeout, CheckRedirect: noRedirect}
	peopleClient   = &http.Client{
		Timeout: hookTimeout, CheckRedirect: noRedirect,
		Transport: &http.Transport{
			Proxy:               nil,
			DialContext:         (&net.Dialer{Timeout: 5 * time.Second, Control: publicOnly}).DialContext,
			MaxIdleConns:        100,
			MaxIdleConnsPerHost: 10,
			IdleConnTimeout:     90 * time.Second,
			TLSHandshakeTimeout: 10 * time.Second,
		},
	}
)

func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

var (
	blockedPrefixes = []netip.Prefix{
		netip.MustParsePrefix("0.0.0.0/8"),
		netip.MustParsePrefix("100.64.0.0/10"),
		netip.MustParsePrefix("192.0.0.0/24"),
		netip.MustParsePrefix("198.18.0.0/15"),
		netip.MustParsePrefix("64:ff9b::/96"),
	}
	errNotPublic = errors.New("the webhook host is not a public address")
)

// publicOnly refuses to connect anywhere but a public address, checked once
// the name is resolved, so that a name that resolves inside is refused too.
func publicOnly(_, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return err
	}
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return errNotPublic
	}
	for _, prefix := range blockedPrefixes {
		if prefix.Contains(ip) {
			return errNotPublic
		}
	}
	return nil
}

// sanitizeWebhookTransport maps raw dial, DNS and TLS errors to clean messages
// without echoing internal IP addresses or DNS server addresses.
func sanitizeWebhookTransport(err error) error {
	if errors.Is(err, errNotPublic) {
		return errNotPublic
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return errors.New("the webhook timed out")
	}
	if netErr, ok := errors.AsType[net.Error](err); ok && netErr.Timeout() {
		return errors.New("the webhook timed out")
	}
	if _, ok := errors.AsType[*net.DNSError](err); ok {
		return errors.New("could not resolve the webhook host")
	}
	if _, ok := errors.AsType[tls.RecordHeaderError](err); ok {
		return errors.New("webhook TLS verification failed")
	}
	if _, ok := errors.AsType[*tls.CertificateVerificationError](err); ok {
		return errors.New("webhook TLS verification failed")
	}
	if _, ok := errors.AsType[x509.UnknownAuthorityError](err); ok {
		return errors.New("webhook TLS verification failed")
	}
	if _, ok := errors.AsType[x509.HostnameError](err); ok {
		return errors.New("webhook TLS verification failed")
	}
	if _, ok := errors.AsType[x509.CertificateInvalidError](err); ok {
		return errors.New("webhook TLS verification failed")
	}
	if _, ok := errors.AsType[*net.OpError](err); ok {
		return errors.New("could not connect to the webhook host")
	}
	return errors.New("could not reach the webhook host")
}

// post calls a webhook.
func post(ctx context.Context, client *http.Client, target, format, secret string, h hook) error {
	r, err := request(ctx, target, format, secret, h)
	if err != nil {
		return err
	}
	response, err := client.Do(r)
	if err != nil {
		if u, ok := errors.AsType[*url.Error](err); ok {
			// Its message repeats the URL, which may hold a token.
			err = u.Err
		}
		if !errors.Is(err, errNotPublic) {
			logging.For("notification").WarnContext(ctx, "webhook delivery failed", "error", err)
		}
		return sanitizeWebhookTransport(err)
	}
	defer func() { _ = response.Body.Close() }()
	return answered(format, response)
}

// target is where a call owed goes: the URL, format and secret of the
// platform's webhook or the person's it is owed to, and how to post there.
// It is gone when that webhook is.
type target struct {
	url, format, secret, locale string
	client                      *http.Client
	user                        *store.NotificationUserWebhook
}

var errGone = errors.New("the webhook is gone")

func (n *Notifications) target(ctx context.Context, q *store.Queries, row store.NotificationHooksDue) (target, error) {
	if row.Webhook != nil {
		i := slices.IndexFunc(Section.Of(n.d.Settings).Webhooks, func(w Webhook) bool { return w.Name == *row.Webhook })
		if i < 0 {
			return target{}, errGone
		}
		w := Section.Of(n.d.Settings).Webhooks[i]
		return target{url: string(w.URL), format: w.Format, secret: string(w.Secret), locale: w.Locale, client: platformClient}, nil
	}
	if !Section.Of(n.d.Settings).UserWebhooks {
		return target{}, errGone
	}
	w, err := q.GetUserWebhook(ctx, *row.UserID)
	if db.IsNotFound(err) {
		return target{}, errGone
	}
	if err != nil {
		return target{}, err
	}
	raw, err := n.d.Signer.Open(w.UrlSealed)
	if err != nil {
		return target{}, err
	}
	return target{url: string(raw), format: w.Format, locale: row.Locale, client: peopleClient, user: &w}, nil
}

// hookPlatform queues a notification for every configured platform webhook
// that subscribes to kind, returning whether at least one row was queued.
func (n *Notifications) hookPlatform(ctx context.Context, tx *db.Tx, kind, source string, params []byte, title, body, link string) (bool, error) {
	q := store.New(tx)
	owed := false
	for _, w := range Section.Of(n.d.Settings).Webhooks {
		if !w.hears(kind) {
			continue
		}
		if err := q.HookPlatform(ctx, store.HookPlatformParams{
			Webhook: &w.Name, Kind: kind, Source: source, Locale: w.Locale, Params: params, Title: title, Body: body, Link: link,
		}); err != nil {
			return false, err
		}
		owed = true
	}
	return owed, nil
}

// hookAll owes what reached inboxes from source to the webhooks that hear
// of it: the platform's of its kind, and those of the people it reached.
func (n *Notifications) hookAll(ctx context.Context, tx *db.Tx, kind, source string, params []byte, title, body, link string) error {
	owed, err := n.hookPlatform(ctx, tx, kind, source, params, title, body, link)
	if err != nil {
		return err
	}
	if Section.Of(n.d.Settings).UserWebhooks {
		reached, err := store.New(tx).HookInbox(ctx, source)
		if err != nil {
			return err
		}
		owed = owed || reached > 0
	}
	if !owed {
		return nil
	}
	_, err = n.d.Jobs.Enqueue(ctx, tx, hooker, nil, jobs.Options{Key: jobs.ScheduleKey(hooker)})
	return err
}

// hook calls the webhooks owed, a few at a time. One run at a time calls: a
// schedule's run is unique. A run that dies half-way calls the rest again,
// so a call is made at least once; the id it carries tells it apart.
func (n *Notifications) hook(ctx context.Context, job *jobs.Job) error {
	q := store.New(n.d.Pool)
	if _, err := q.GiveUpHooks(ctx, store.GiveUpHooksParams{Attempts: hookAttempts, MaxAgeS: hookMaxAge.Seconds()}); err != nil {
		return err
	}
	left, err := budget(ctx, q, "webhook", Section.Of(n.d.Settings).WebhooksPerMinute)
	if err != nil || left == 0 {
		return err
	}
	rows, err := q.DueHooks(ctx, store.DueHooksParams{Known: n.knownKinds(), Lim: int32(left)})
	if err != nil || len(rows) == 0 {
		return err
	}
	due := make([]store.NotificationHooksDue, 0, len(rows))
	for _, row := range rows {
		if n.canRender(row.Kind, row.Title, row.Body) {
			due = append(due, row)
		}
	}
	if len(due) == 0 {
		return nil
	}
	if err := q.Sending(ctx, store.SendingParams{Channel: "webhook", N: int32(len(due))}); err != nil {
		return err
	}
	var g errgroup.Group
	g.SetLimit(hookParallel)
	results := make([]error, len(due))
	for i, row := range due {
		g.Go(func() error {
			t, err := n.target(ctx, q, row)
			if errors.Is(err, errGone) {
				return q.Hooked(ctx, row.ID)
			}
			if err != nil {
				return err
			}
			h, err := n.hookFrom(row, t.locale)
			if err != nil {
				return err
			}
			results[i] = post(ctx, t.client, t.url, t.format, t.secret, h)
			if t.user != nil {
				if err := q.UserWebhookTried(ctx, store.UserWebhookTriedParams{UserID: t.user.UserID, Error: errText(results[i])}); err != nil {
					return err
				}
			}
			if results[i] != nil {
				return q.HookFailed(ctx, store.HookFailedParams{ID: row.ID, Error: results[i].Error()})
			}
			return q.Hooked(ctx, row.ID)
		})
	}
	if err := g.Wait(); err != nil {
		return err
	}
	failed := 0
	for _, err := range results {
		if err != nil {
			failed++
		}
	}
	job.Result = map[string]int{"called": len(due) - failed, "failed": failed}
	return nil
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// tryHook calls a webhook at once with a notification of the test kind, to
// see that it works.
func (n *Notifications) tryHook(ctx context.Context, client *http.Client, url, format, secret, locale string) error {
	h, err := n.hookFrom(store.NotificationHooksDue{
		Kind: test, Source: "test:" + strconv.FormatInt(time.Now().UnixNano(), 36), CreatedAt: time.Now(), Link: "/notifications",
		Title: "Test", Body: "This is a test of the platform's notifications. They work.",
	}, locale)
	if err != nil {
		return err
	}
	if err := post(ctx, client, url, format, secret, h); err != nil {
		return apierr.New(http.StatusBadGateway, "webhook_failed", "%s", err.Error())
	}
	return nil
}
