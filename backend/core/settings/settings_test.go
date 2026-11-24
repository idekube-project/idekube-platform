package settings

import (
	"reflect"
	"sort"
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
		Doc{"name": "new", "client_secret": "given"},
	}}
	var lost []string
	got := unmask(incoming, stored, "auth", &lost)
	want := Doc{"providers": []any{
		Doc{"name": "other", "client_secret": "other", "display_name": "Other"},
		Doc{"name": "new", "client_secret": "given"},
	}}
	if !reflect.DeepEqual(got, want) || len(lost) > 0 {
		t.Errorf("got %v (lost %v), want %v", got, lost, want)
	}
}

func TestUnmaskTellsOfAMaskWithNothingBehindIt(t *testing.T) {
	stored := Doc{"providers": []any{Doc{"name": "sso", "client_secret": "s3cret"}}, "smtp": Doc{"password": ""}}
	// Matched by name, a renamed provider has no secret to keep; nor does
	// a password that was never set.
	incoming := Doc{"providers": []any{Doc{"name": "renamed", "client_secret": Mask}}, "smtp": Doc{"password": Mask}}
	var lost []string
	unmask(incoming, stored, "auth", &lost)
	sort.Strings(lost)
	if want := []string{"auth.providers[renamed].client_secret", "auth.smtp.password"}; !reflect.DeepEqual(lost, want) {
		t.Errorf("lost %v, want %v", lost, want)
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
