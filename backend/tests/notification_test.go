package tests

import (
	"bufio"
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"net/mail"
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

// mailing turns the notification plugin on, sending to the sink.
func (e *env) mailing() *sink {
	e.t.Helper()
	s := e.sink()
	expect(e.t, e.turn("notification", true).status, http.StatusOK)
	set := e.PATCH("/v1/settings/notification", e.admin(), map[string]any{
		"smtp_host": "127.0.0.1", "smtp_port": s.port, "smtp_security": "none", "from": "IDEKube <noreply@example.org>",
	})
	expect(e.t, set.status, http.StatusOK, set.body)
	return s
}

func (e *env) addressed(h headers, address string) {
	e.t.Helper()
	expect(e.t, e.PATCH("/v1/users/me", h, map[string]any{"email": address}).status, http.StatusOK)
}

func TestAnAnnouncementReachesItsAudience(t *testing.T) {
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
	expect(t, announced.get("recipients").(json.Number).String(), "1")
	expect(t, e.GET("/v1/notifications/unread", alice).get("count").(json.Number).String(), "1")
	expect(t, e.GET("/v1/notifications/unread", e.login("bob", "bob-password")).get("count").(json.Number).String(), "0")
	listed := e.GET("/v1/notifications", alice)
	expect(t, listed.get("items", 0, "title").(string), "Maintenance")
	expect(t, listed.get("items", 0, "kind").(string), "announcement")

	e.run("notification.email")
	got := s.received("alice@example.org")
	expect(t, len(got), 1, got)
	expect(t, got[0][0], "[IDEKube] Maintenance")
	expect(t, strings.Contains(got[0][1], "The platform restarts tonight."), true, got[0][1])
	e.run("notification.email")
	expect(t, len(s.received("alice@example.org")), 1)

	read := e.POST("/v1/notifications/read", alice, map[string]any{"all": true})
	expect(t, read.get("count").(json.Number).String(), "0")

	// Everyone, this time: bob too, and nobody twice.
	everyone := e.POST("/v1/announcements", admin, map[string]any{
		"title": "Welcome", "body": "Hello.", "audience": map[string]any{"kind": "all"}, "email": false,
	})
	expect(t, everyone.get("recipients").(json.Number).String(), "3")
	expect(t, e.GET("/v1/announcements", admin).get("total").(json.Number).String(), "2")
	expect(t, e.POST("/v1/announcements", alice, map[string]any{
		"title": "x", "body": "y", "audience": map[string]any{"kind": "all"},
	}).status, http.StatusForbidden)
}

func TestWhatHappensToAWorkspaceIsToldInTheReadersLanguage(t *testing.T) {
	e := setup(t)
	s := e.mailing()
	alice := e.alice()
	e.addressed(alice, "alice@example.org")
	e.PATCH("/v1/users/me", alice, map[string]any{"locale": "zh"})
	e.serve("ws.example.org")
	id := e.workspace(alice, e.template(), nil)["id"].(string)
	e.reconcile()

	e.exec("UPDATE workspaces SET idle_timeout_s = 60, last_active_at = now() - interval '1 hour' WHERE id = $1", id)
	e.run("workspace.sweep_idle")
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

func TestTheAuthorHearsHowAReviewWent(t *testing.T) {
	e := setup(t)
	e.mailing()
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

func TestNotificationsStopWhileThePluginIsOff(t *testing.T) {
	e := setup(t)
	alice := e.alice()
	expect(t, e.GET("/v1/notifications", alice).get("code").(string), "plugin_disabled")
	e.serve("ws.example.org")
	id := e.workspace(alice, e.template(), nil)["id"].(string)
	e.reconcile()
	e.exec("UPDATE workspaces SET idle_timeout_s = 60, last_active_at = now() - interval '1 hour' WHERE id = $1", id)
	e.run("workspace.sweep_idle")
	e.work()
	e.turn("notification", true)
	expect(t, e.GET("/v1/notifications", alice).get("total").(json.Number).String(), "0")
	tested := e.POST("/v1/notifications/test", e.admin(), nil)
	expect(t, tested.status, http.StatusOK, tested.body)
	expect(t, tested.get("queued").(bool), false)
}
