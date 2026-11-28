package notification

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/events"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/notice"
)

func TestOnlyPublicAddressesAreReached(t *testing.T) {
	for address, public := range map[string]bool{
		"93.184.215.14:443": true, "[2606:4700::1111]:443": true,
		"127.0.0.1:80": false, "10.1.2.3:80": false, "192.168.1.1:80": false, "172.16.0.1:80": false,
		"169.254.169.254:80": false, "100.64.0.1:80": false, "[::1]:80": false, "[fd00::1]:80": false,
		"[::ffff:127.0.0.1]:80": false, "0.0.0.0:80": false,
		"0.1.2.3:80": false, "192.0.0.1:80": false, "198.18.0.1:80": false, "198.19.255.254:80": false,
		"[64:ff9b::1]:80": false,
		"240.0.0.1:80":    false, "[2002::1]:80": false, "[64:ff9b:1::1]:80": false, "[100::1]:80": false,
	} {
		err := publicOnly("tcp", address, nil)
		if got := err == nil; got != public {
			t.Errorf("%s: public %v, want %v", address, got, public)
		}
		if err != nil && (strings.Contains(err.Error(), "127.0.0.1") || strings.Contains(err.Error(), "10.1.2.3") || !strings.Contains(err.Error(), "not a public address")) {
			t.Errorf("%s: unexpected error %q", address, err.Error())
		}
	}
	opErr := &net.OpError{Op: "dial", Net: "tcp", Addr: &net.TCPAddr{IP: net.ParseIP("10.96.0.1"), Port: 80}, Err: errNotPublic}
	if got := sanitizeWebhookTransport(opErr).Error(); got != errNotPublic.Error() || strings.Contains(got, "10.96.0.1") {
		t.Errorf("sanitized publicOnly OpError = %q", got)
	}
	dnsErr := &net.DNSError{Err: "no such host", Name: "hook.internal", Server: "10.96.0.10:53"}
	if got := sanitizeWebhookTransport(dnsErr).Error(); strings.Contains(got, "10.96.0.10") || got != "could not resolve the webhook host" {
		t.Errorf("sanitized DNSError = %q", got)
	}
	dialErr := &net.OpError{Op: "dial", Net: "tcp", Addr: &net.TCPAddr{IP: net.ParseIP("10.96.0.5"), Port: 443}, Err: errors.New("connection refused")}
	if got := sanitizeWebhookTransport(dialErr).Error(); strings.Contains(got, "10.96.0.5") || got != "could not connect to the webhook host" {
		t.Errorf("sanitized dial OpError = %q", got)
	}
}

func TestEachFormatSaysTheNotification(t *testing.T) {
	h := hook{Source: "e1", Kind: "announcement", Title: "Maintenance", Body: "Tonight.", Link: "https://x/n", Site: "IDEKube", At: time.Now()}
	for format, says := range map[string]string{
		"json":     `"title":"Maintenance"`,
		"slack":    `"text":"[IDEKube] Maintenance\nTonight.\nhttps://x/n"`,
		"feishu":   `"msg_type":"text"`,
		"dingtalk": `"msgtype":"text"`,
	} {
		r, err := request(context.Background(), "https://example.org/hook", format, "s", h)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(raw), says) || !json.Valid(raw) {
			t.Errorf("%s: %s", format, raw)
		}
		signed := map[string]bool{
			"json":     r.Header.Get("X-Idekube-Signature") != "",
			"feishu":   strings.Contains(string(raw), `"sign"`),
			"dingtalk": r.URL.Query().Get("sign") != "",
			"slack":    true,
		}
		if !signed[format] {
			t.Errorf("%s: not signed", format)
		}
	}
}

func TestPrivateNoticesAndUnknownFutureKinds(t *testing.T) {
	if !isPrivateNotice("auth.password_reset", nil, notice.Notice{Addresses: []string{"a@b.c"}, Link: "/reset-password#tok"}) {
		t.Error("password reset must be private")
	}
	if !isPrivateNotice("team.invited", []uuid.UUID{uuid.New()}, notice.Notice{Link: "/invite"}) {
		t.Error("team.invited must be private")
	}
	if !isPrivateNotice("custom.direct", nil, notice.Notice{Addresses: []string{"a@b.c"}}) {
		t.Error("direct-address notice with no inbox recipients must be private")
	}
	if !isPrivateNotice("custom.link", []uuid.UUID{uuid.New()}, notice.Notice{Link: "/accept#secret"}) {
		t.Error("fragment token link notice must be private")
	}
	if isPrivateNotice("workspace.failed", []uuid.UUID{uuid.New()}, notice.Notice{Link: "/workspaces/1"}) {
		t.Error("normal workspace notice should not be private")
	}

	reg := &notice.Registry{}
	if err := reg.Add("worker", notice.Kind{
		Name:  "worker.offline",
		On:    "worker.offline",
		Texts: map[string]notice.Text{"en": {Subject: "Offline", Body: "Worker offline"}},
		Tell:  func(context.Context, db.DBTX, events.Event) (*notice.Notice, error) { return nil, nil },
	}); err != nil {
		t.Fatal(err)
	}
	n := &Notifications{d: &module.Deps{Notices: reg}}
	if !n.canRender("worker.offline", "", "") {
		t.Error("registered kind should be renderable")
	}
	if !n.canRender("announcement", "Hello", "World") {
		t.Error("pre-rendered announcement should be renderable")
	}
	if n.canRender("ticket.replied", "", "") {
		t.Error("unknown future kind with empty title/body must be skipped")
	}
}

func TestWebhookClientsRefuseRedirectsAndPrivateTargets(t *testing.T) {
	var hitTarget atomic.Bool
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hitTarget.Store(true)
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()

	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusFound)
	}))
	defer redirector.Close()

	h := hook{Source: "e1", Kind: "test", Title: "T", Body: "B", Site: "IDEKube", At: time.Now()}
	if err := post(t.Context(), platformClient, redirector.URL, "json", "", h); err == nil || !strings.Contains(err.Error(), "302") {
		t.Fatalf("platformClient redirect error = %v, want 302 rejection", err)
	}
	if hitTarget.Load() {
		t.Fatal("platformClient followed HTTP redirect to target")
	}
	if err := post(t.Context(), peopleClient, target.URL, "json", "", h); !errors.Is(err, errNotPublic) {
		t.Fatalf("peopleClient loopback error = %v, want %v", err, errNotPublic)
	}
	if hitTarget.Load() {
		t.Fatal("peopleClient dialed loopback target")
	}
}
