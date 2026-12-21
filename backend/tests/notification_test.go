package tests

import (
	"bufio"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"net/mail"
	"slices"
	"strings"
	"sync"
	"testing"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
)

// sink is a mail server that keeps what it is sent.
type sink struct {
	mu   sync.Mutex
	sent []*mail.Message
	port int
}

func (e *env) sink() *sink {
	e.t.Helper()
	listener, err := new(net.ListenConfig).Listen(e.ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { _ = listener.Close() })
	s := &sink{port: listener.Addr().(*net.TCPAddr).Port}
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go s.serve(conn)
		}
	}()
	return s
}

func (s *sink) serve(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	r, w := bufio.NewReader(conn), bufio.NewWriter(conn)
	say := func(line string) {
		_, _ = w.WriteString(line + "\r\n")
		_ = w.Flush()
	}
	say("220 sink")
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		verb := strings.ToUpper(strings.Fields(line + " x")[0])
		switch verb {
		case "EHLO", "HELO":
			say("250 sink")
		case "DATA":
			say("354 go on")
			var data strings.Builder
			for {
				line, err := r.ReadString('\n')
				if err != nil {
					return
				}
				if line == ".\r\n" {
					break
				}
				data.WriteString(strings.TrimPrefix(line, "."))
			}
			if m, err := mail.ReadMessage(strings.NewReader(data.String())); err == nil {
				s.mu.Lock()
				s.sent = append(s.sent, m)
				s.mu.Unlock()
			}
			say("250 kept")
		case "QUIT":
			say("221 bye")
			return
		default:
			say("250 ok")
		}
	}
}

// received is what was sent to an address: its subject and its plain text.
func (s *sink) received(address string) [][2]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out [][2]string
	for _, m := range s.sent {
		if !strings.Contains(m.Header.Get("To"), address) {
			continue
		}
		subject, _ := new(mime.WordDecoder).DecodeHeader(m.Header.Get("Subject"))
		out = append(out, [2]string{subject, plainOf(m)})
	}
	return out
}

func plainOf(m *mail.Message) string {
	_, params, err := mime.ParseMediaType(m.Header.Get("Content-Type"))
	if err != nil {
		return ""
	}
	parts := multipart.NewReader(m.Body, params["boundary"])
	for {
		part, err := parts.NextPart()
		if err != nil {
			return ""
		}
		if strings.HasPrefix(part.Header.Get("Content-Type"), "text/plain") {
			raw, _ := io.ReadAll(part)
			return string(raw)
		}
	}
}

// mailing has notifications sent by email to the sink.
func (e *env) mailing() *sink {
	e.t.Helper()
	s := e.sink()
	set := e.PATCH("/v1/settings/notification", e.admin(), map[string]any{
		"smtp_host": "127.0.0.1", "smtp_port": s.port, "smtp_security": "none", "from": "IDEKube <noreply@example.org>",
	})
	expect(e.t, set.status, http.StatusOK, set.body)
	return s
}

func (e *env) addressed(h headers, address string) {
	e.t.Helper()
	id := e.GET("/v1/users/me", h).get("id").(string)
	expect(e.t, e.PATCH("/v1/users/"+id, e.admin(), map[string]any{"email": address}).status, http.StatusOK)
}

func TestOps_AnnouncementReachesAudience(t *testing.T) {
	e := setup(t)
	s := e.mailing()
	admin, alice := e.admin(), e.alice()
	e.addressed(alice, "alice@example.org")
	bob := e.POST("/v1/users", admin, map[string]any{"username": "bob", "password": "bob-password"})
	expect(t, bob.status, http.StatusCreated)

	announced := e.POST("/v1/announcements", admin, map[string]any{
		"title": "Maintenance", "body": "The platform restarts tonight.",
		"audience": map[string]any{"kind": "users", "ids": []string{e.GET("/v1/users/me", alice).get("id").(string)}},
		"email":    true,
	})
	expect(t, announced.status, http.StatusCreated, announced.body)
	expect(t, announced.get("status"), any("pending"))
	e.work()
	expect(t, e.GET("/v1/announcements", admin).get("items", 0, "status"), any("sent"))
	expect(t, e.GET("/v1/announcements", admin).get("items", 0, "recipients").(json.Number).String(), "1")
	expect(t, e.GET("/v1/notifications/unread", alice).get("count").(json.Number).String(), "1")
	expect(t, e.GET("/v1/notifications/unread", e.login("bob", "bob-password")).get("count").(json.Number).String(), "0")
	listed := e.GET("/v1/notifications", alice)
	expect(t, listed.get("items", 0, "title").(string), "Maintenance")
	expect(t, listed.get("items", 0, "kind").(string), "announcement")

	e.run("notification.email_bulk")
	got := s.received("alice@example.org")
	expect(t, len(got), 1, got)
	expect(t, got[0][0], "[IDEKube] Maintenance")
	expect(t, strings.Contains(got[0][1], "The platform restarts tonight."), true, got[0][1])
	e.run("notification.email_bulk")
	expect(t, len(s.received("alice@example.org")), 1)

	read := e.POST("/v1/notifications/read", alice, map[string]any{"all": true})
	expect(t, read.get("count").(json.Number).String(), "0")

	// Everyone, this time: bob too, and nobody twice.
	everyone := e.POST("/v1/announcements", admin, map[string]any{
		"title": "Welcome", "body": "Hello.", "audience": map[string]any{"kind": "all"}, "email": false,
	})
	expect(t, everyone.status, http.StatusCreated, everyone.body)
	e.work()
	allAnnouncements := e.GET("/v1/announcements", admin)
	expect(t, allAnnouncements.get("items", 0, "recipients").(json.Number).String(), "3")
	expect(t, allAnnouncements.get("total").(json.Number).String(), "2")
	expect(t, e.POST("/v1/announcements", alice, map[string]any{
		"title": "x", "body": "y", "audience": map[string]any{"kind": "all"},
	}).status, http.StatusForbidden)
}

func TestOps_WorkspaceEventsToldInReadersLanguage(t *testing.T) {
	e := setup(t)
	s := e.mailing()
	alice := e.alice()
	e.addressed(alice, "alice@example.org")
	e.PATCH("/v1/users/me", alice, map[string]any{"locale": "zh"})
	e.serve("ws.example.org")
	id := e.workspace(alice, e.template(), nil)["id"].(string)
	e.reconcile()

	e.exec("UPDATE workspaces SET idle_timeout_s = 60, last_active_at = now() - interval '1 hour' WHERE id = $1", id)
	e.run("access.sweep_idle")
	e.work()
	listed := e.GET("/v1/notifications", alice)
	expect(t, listed.get("items", 0, "kind").(string), "workspace.idle")
	expect(t, listed.get("items", 0, "params", "name").(string), "dev")
	expect(t, listed.get("items", 0, "link").(string), "/?ws="+id)
	e.run("notification.email")
	expect(t, len(s.received("alice@example.org")), 0)

	// Asked for by email, a failure arrives in Chinese, once however often it fails.
	set := e.PUT("/v1/notifications/preferences", alice, []map[string]any{{"kind": "workspace.failed", "email": true}})
	expect(t, set.status, http.StatusOK, set.body)
	e.reconcile()
	failing := &workerv1.Observation{Phase: workerv1.Phase_PHASE_FAILED, Message: "ImagePullBackOff"}
	e.driver.set(failing, nil)
	e.POST("/v1/workspaces/"+id+"/start", alice, nil)
	for _, seen := range []*workerv1.Observation{failing, {Phase: workerv1.Phase_PHASE_PENDING}, failing, failing} {
		e.driver.set(seen, nil)
		e.exec("UPDATE workspaces SET reconcile_at = now() WHERE id = $1", id)
		e.reconcile()
	}
	e.work()
	e.run("notification.email")
	got := s.received("alice@example.org")
	expect(t, len(got), 1, got)
	expect(t, got[0][0], "[IDEKube] 工作空间 dev 启动失败")
	expect(t, strings.Contains(got[0][1], "ImagePullBackOff"), true, got[0][1])
}

func TestOps_AuthorHearsHowReviewWent(t *testing.T) {
	extended(t)
	e := setup(t)
	admin, alice := e.admin(), e.alice()
	created := e.POST("/v1/templates", alice, map[string]any{"source": "name: mine\nimage: nginx\n"})
	expect(t, created.status, http.StatusCreated, created.body)
	revision := "/v1/templates/" + created.get("id").(string) + "/revisions/1/"
	e.POST(revision+"submit", alice, nil)
	expect(t, e.POST(revision+"reject", admin, map[string]any{"note": "pin the image"}).status, http.StatusOK)
	e.work()
	listed := e.GET("/v1/notifications", alice)
	expect(t, listed.get("items", 0, "kind").(string), "template.rejected")
	expect(t, listed.get("items", 0, "params", "note").(string), "pin the image")
	expect(t, listed.get("items", 0, "params", "revision").(string), "1")
}

func TestOps_WithoutMailServerNotificationsStayInInbox(t *testing.T) {
	extended(t)
	e := setup(t)
	alice := e.alice()
	e.serve("ws.example.org")
	id := e.workspace(alice, e.template(), nil)["id"].(string)
	e.reconcile()
	e.exec("UPDATE workspaces SET idle_timeout_s = 60, last_active_at = now() - interval '1 hour' WHERE id = $1", id)
	e.run("access.sweep_idle")
	e.work()
	expect(t, e.GET("/v1/notifications", alice).get("items", 0, "kind").(string), "workspace.idle")
	tested := e.POST("/v1/notifications/test", e.admin(), nil)
	expect(t, tested.status, http.StatusOK, tested.body)
	expect(t, tested.get("queued").(bool), false)
}

// hooked is a webhook that keeps what it is posted, and answers with status.
type hooked struct {
	mu     sync.Mutex
	posts  []map[string]any
	header []http.Header
	status int
	url    string
}

func (e *env) hooked() *hooked {
	e.t.Helper()
	h := &hooked{status: http.StatusNoContent}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		h.mu.Lock()
		defer h.mu.Unlock()
		h.posts = append(h.posts, body)
		h.header = append(h.header, r.Header.Clone())
		// What was signed is checked as a receiver would.
		mac := hmac.New(sha256.New, []byte("hook-secret"))
		mac.Write([]byte(r.Header.Get("X-Idekube-Timestamp") + "."))
		mac.Write(raw)
		if r.Header.Get("X-Idekube-Signature") != "sha256="+hex.EncodeToString(mac.Sum(nil)) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.WriteHeader(h.status)
	}))
	e.t.Cleanup(server.Close)
	h.url = server.URL
	return h
}

// scanned is what a query of one value answers.
func scanned[T any](e *env, sql string) T {
	e.t.Helper()
	var v T
	e.scan(&v, sql)
	return v
}

func (h *hooked) received() []map[string]any {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.posts)
}

func TestOps_PlatformWebhooksHearWhatTheyAskFor(t *testing.T) {
	e := setup(t)
	admin, alice := e.admin(), e.alice()
	h := e.hooked()
	set := e.PATCH("/v1/settings/notification", admin, map[string]any{"webhooks": []map[string]any{
		{"name": "ops", "url": h.url, "format": "json", "secret": "hook-secret", "kinds": []string{"announcement"}, "locale": "en"},
	}})
	expect(t, set.status, http.StatusOK, set.body)
	expect(t, set.get("value", "webhooks", 0, "secret"), any("**********"))
	expect(t, set.get("value", "webhooks", 0, "url"), any("**********"))
	expect(t, e.POST("/v1/notifications/webhooks/ops/test", admin, nil).status, http.StatusNoContent)
	expect(t, len(h.received()), 1)

	announced := e.POST("/v1/announcements", admin, map[string]any{
		"title": "Maintenance", "body": "Tonight.", "audience": map[string]any{"kind": "all"}, "email": false,
	})
	expect(t, announced.status, http.StatusCreated, announced.body)
	e.work()
	e.run("notification.webhook")
	got := h.received()
	expect(t, len(got), 2, got)
	expect(t, got[1]["kind"], "announcement")
	expect(t, got[1]["title"], "Maintenance")
	expect(t, got[1]["body"], "Tonight.")
	// Once, however many it reached; and not of kinds it does not hear of.
	e.run("notification.webhook")
	expect(t, len(h.received()), 2)
	created := e.POST("/v1/templates", alice, map[string]any{"source": "name: mine\nimage: nginx\n"})
	revision := "/v1/templates/" + created.get("id").(string) + "/revisions/1/"
	e.POST(revision+"submit", alice, nil)
	e.POST(revision+"reject", admin, map[string]any{"note": "no"})
	e.work()
	e.run("notification.webhook")
	expect(t, len(h.received()), 2)

	// A webhook that fails is called again later, and the secret stays masked.
	h.mu.Lock()
	h.status = http.StatusServiceUnavailable
	h.mu.Unlock()
	e.POST("/v1/announcements", admin, map[string]any{"title": "Again", "body": "x", "audience": map[string]any{"kind": "all"}, "email": false})
	e.work()
	expect(t, len(h.received()), 3)
	expect(t, scanned[int32](e, "SELECT attempts FROM notification_hooks_due"), 1)
	e.exec("UPDATE notification_hooks_due SET due_at = now()")
	h.mu.Lock()
	h.status = http.StatusOK
	h.mu.Unlock()
	e.run("notification.webhook")
	expect(t, len(h.received()), 4)
	expect(t, scanned[int64](e, "SELECT count(*) FROM notification_hooks_due"), 0)
}

func TestOps_PeoplesWebhooksReachOnlyPublicAddresses(t *testing.T) {
	e := setup(t)
	admin, alice := e.admin(), e.alice()
	h := e.hooked()
	off := e.PUT("/v1/notifications/webhook", alice, map[string]any{"url": h.url, "format": "json"})
	expect(t, off.status, http.StatusConflict, off.body)
	expect(t, e.PATCH("/v1/settings/notification", admin, map[string]any{"user_webhooks": true}).status, http.StatusOK)
	private := e.PUT("/v1/notifications/webhook", alice, map[string]any{"url": h.url, "format": "json"})
	expect(t, private.status, http.StatusBadGateway, private.body)
	expect(t, strings.Contains(private.get("message").(string), "not a public address"), true, private.body)
	expect(t, len(h.received()), 0)
	expect(t, e.GET("/v1/notifications/webhook", alice).status, http.StatusNotFound)

	// One that was set is told of what reaches the inbox, unless turned off for its kind.
	e.exec(`INSERT INTO notification_user_webhooks (user_id, url_sealed, host, format)
		SELECT id, '\x00', 'example.org', 'slack' FROM users WHERE username = 'alice'`)
	prefs := e.PUT("/v1/notifications/preferences", alice, []map[string]any{{"kind": "announcement", "email": true, "webhook": false}})
	expect(t, prefs.status, http.StatusOK, prefs.body)
	e.POST("/v1/announcements", admin, map[string]any{"title": "Quiet", "body": "x", "audience": map[string]any{"kind": "all"}, "email": false})
	e.work()
	expect(t, scanned[int64](e, "SELECT count(*) FROM notification_hooks_due"), 0)
	e.PUT("/v1/notifications/preferences", alice, []map[string]any{{"kind": "announcement", "email": true, "webhook": true}})
	e.POST("/v1/announcements", admin, map[string]any{"title": "Loud", "body": "x", "audience": map[string]any{"kind": "all"}, "email": false})
	e.work()
	expect(t, scanned[int64](e, "SELECT count(*) FROM notification_hooks_due WHERE user_id IS NOT NULL"), 1)
	expect(t, e.DELETE("/v1/notifications/webhook", alice).status, http.StatusNoContent)
	// Gone, what was owed to it is dropped.
	e.run("notification.webhook")
	expect(t, scanned[int64](e, "SELECT count(*) FROM notification_hooks_due"), 0)
}

func TestOps_AnnouncementReachesPeopleOfTag(t *testing.T) {
	extended(t)
	e := setup(t)
	admin, alice := e.admin(), e.alice()
	id := e.GET("/v1/users/me", alice).get("id").(string)
	expect(t, e.POST("/v1/users/batch", admin, map[string]any{"ids": []string{id}, "action": "tag", "tag": "cohort-2026"}).status, http.StatusOK)
	announced := e.POST("/v1/announcements", admin, map[string]any{
		"title": "Course", "body": "Starts Monday.", "email": false,
		"audience": map[string]any{"kind": "tags", "ids": []string{"cohort-2026", "nobody"}},
	})
	expect(t, announced.status, http.StatusCreated, announced.body)
	e.work()
	expect(t, e.GET("/v1/announcements", admin).get("items", 0, "recipients").(json.Number).String(), "1")
	expect(t, e.GET("/v1/notifications/unread", alice).get("count").(json.Number).String(), "1")
	expect(t, e.GET("/v1/notifications/unread", admin).get("count").(json.Number).String(), "0")
}

// No minute sends more emails than the settings allow, however often the
// sender runs, e.g. pulled forward by every new notification.
func TestOps_NoMinuteSendsMoreEmailsThanAllowed(t *testing.T) {
	extended(t)
	e := setup(t)
	s := e.mailing()
	admin, alice := e.admin(), e.alice()
	e.addressed(alice, "alice@example.org")
	expect(t, e.PATCH("/v1/settings/notification", admin, map[string]any{"emails_per_minute": 2}).status, http.StatusOK)
	aliceID := e.GET("/v1/users/me", alice).get("id").(string)
	for i := range 5 {
		expect(t, e.POST("/v1/announcements", admin, map[string]any{
			"title": fmt.Sprintf("News %d", i), "body": "b", "email": true,
			"audience": map[string]any{"kind": "users", "ids": []string{aliceID}},
		}).status, http.StatusCreated)
		e.work()
		e.run("notification.email_bulk")
	}
	expect(t, len(s.received("alice@example.org")), 2)
	// Once the minute passed, the rest follow as the allowance frees.
	e.exec(`UPDATE notification_sends SET at = at - interval '2 minutes'`)
	e.run("notification.email_bulk")
	expect(t, len(s.received("alice@example.org")), 4)
}
