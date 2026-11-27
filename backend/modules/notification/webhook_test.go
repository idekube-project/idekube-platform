package notification

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

func TestOnlyPublicAddressesAreReached(t *testing.T) {
	for address, public := range map[string]bool{
		"93.184.215.14:443": true, "[2606:4700::1111]:443": true,
		"127.0.0.1:80": false, "10.1.2.3:80": false, "192.168.1.1:80": false, "172.16.0.1:80": false,
		"169.254.169.254:80": false, "100.64.0.1:80": false, "[::1]:80": false, "[fd00::1]:80": false,
		"[::ffff:127.0.0.1]:80": false, "0.0.0.0:80": false,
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
