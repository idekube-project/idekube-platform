package job

import (
	"encoding/json"
	"testing"

	"github.com/idekube-project/idekube-platform/backend/modules/job/store"
)

func TestJobOutRedactsSensitivePayloadKeysRecursively(t *testing.T) {
	t.Parallel()
	raw := json.RawMessage(`{
		"id": "auth.password_reset:1",
		"type": "auth.password_reset",
		"target": "user-123",
		"detail": {
			"address": "alice@example.org",
			"username": "alice",
			"token": "plain-secret",
			"token_sealed": "sealed-blob",
			"link": "/reset-password#plain-secret",
			"invite_link": "/invite#abc",
			"nested": {
				"password": "hunter2",
				"client_secret": "s3cr3t",
				"credentials": {"user": "x"},
				"safe": "ok"
			},
			"items": [
				{"access_token": "tok-1", "name": "item-1"}
			]
		}
	}`)
	got := out(store.Job{ID: 42, Kind: "notification.on.auth.password_reset", Payload: raw})
	if got.Payload["id"] != "auth.password_reset:1" || got.Payload["target"] != "user-123" {
		t.Fatalf("safe top-level fields modified: %+v", got.Payload)
	}
	detail := got.Payload["detail"].(map[string]any)
	if detail["address"] != "alice@example.org" || detail["username"] != "alice" {
		t.Fatalf("safe detail fields modified: %+v", detail)
	}
	for _, k := range []string{"token", "token_sealed", "link", "invite_link"} {
		if detail[k] != redactedMask {
			t.Errorf("detail[%q] = %#v, want %q", k, detail[k], redactedMask)
		}
	}
	nested := detail["nested"].(map[string]any)
	for _, k := range []string{"password", "client_secret", "credentials"} {
		if nested[k] != redactedMask {
			t.Errorf("nested[%q] = %#v, want %q", k, nested[k], redactedMask)
		}
	}
	if nested["safe"] != "ok" {
		t.Errorf("nested[safe] = %#v, want ok", nested["safe"])
	}
	item := detail["items"].([]any)[0].(map[string]any)
	if item["access_token"] != redactedMask || item["name"] != "item-1" {
		t.Errorf("items[0] = %+v", item)
	}
}
