package settings

import (
	"reflect"
	"testing"
)

func TestMergeIsShallow(t *testing.T) {
	merged := merge(Doc{"a": Doc{"x": 1.0, "y": 2.0}, "b": 1.0}, Doc{"a": Doc{"x": 3.0}})
	want := Doc{"a": Doc{"x": 3.0}, "b": 1.0}
	if !reflect.DeepEqual(merged, want) {
		t.Errorf("got %v, want %v", merged, want)
	}
}

func TestUnmaskKeepsStoredSecrets(t *testing.T) {
	stored := Doc{"providers": []any{
		Doc{"name": "sso", "client_secret": "s3cret"},
		Doc{"name": "other", "client_secret": "other"},
	}}
	incoming := Doc{"providers": []any{
		Doc{"name": "other", "client_secret": Mask, "display_name": "Other"},
		Doc{"name": "renamed", "client_secret": Mask},
	}}
	got := unmask(incoming, stored)
	want := Doc{"providers": []any{
		Doc{"name": "other", "client_secret": "other", "display_name": "Other"},
		// Matched by name: a renamed provider has no stored secret to keep.
		Doc{"name": "renamed", "client_secret": nil},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestTitlesFollowPydantic(t *testing.T) {
	for key, want := range map[string]string{"cpu_m": "Cpu M", "image_pull_policy": "Image Pull Policy", "domain": "Domain"} {
		if got := titleOf(key); got != want {
			t.Errorf("titleOf(%q) = %q, want %q", key, got, want)
		}
	}
}

func TestTheSchemaKeepsTheFormsHints(t *testing.T) {
	type turnstile struct {
		Mode   string `json:"mode" enum:"off,always"`
		Secret Secret `json:"secret" when:"mode=always"`
	}
	type section struct {
		Window    int       `json:"window_s" unit:"seconds" advanced:"true"`
		Turnstile turnstile `json:"turnstile"`
		Name      string    `json:"name"`
	}
	doc := jsonSchemaOf[section]()
	if got := doc["x-order"]; !reflect.DeepEqual(got, []any{"window_s", "turnstile", "name"}) {
		t.Errorf("x-order = %v, want the struct's order", got)
	}
	window := doc["properties"].(Doc)["window_s"].(Doc)
	if window["x-unit"] != "seconds" || window["x-advanced"] != true {
		t.Errorf("window_s = %v, want its unit and advanced", window)
	}
	secret := doc["$defs"].(Doc)["Turnstile"].(Doc)["properties"].(Doc)["secret"].(Doc)
	if !reflect.DeepEqual(secret["x-when"], Doc{"mode": []string{"always"}}) {
		t.Errorf("secret = %v, want shown when mode is always", secret)
	}
}
