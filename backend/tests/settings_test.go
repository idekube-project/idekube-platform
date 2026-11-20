package tests

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
)

// The part of a JSON Schema the settings page renders forms from.
var rendered = map[string]bool{
	"type": true, "title": true, "description": true, "format": true, "enum": true, "items": true,
	"properties": true, "required": true, "additionalProperties": true, "$ref": true, "$defs": true,
}

func project(node any, key string) any {
	switch value := node.(type) {
	case map[string]any:
		out := map[string]any{}
		for k, v := range value {
			if key != "properties" && key != "$defs" && !rendered[k] {
				continue
			}
			switch {
			case k == "description":
				out[k] = strings.Join(strings.Fields(v.(string)), " ")
			case k == "additionalProperties" && reflect.DeepEqual(v, map[string]any{}):
				out[k] = true
			default:
				out[k] = project(v, k)
			}
		}
		return out
	case []any:
		out := make([]any, len(value))
		for i, v := range value {
			out[i] = project(v, key)
		}
		return out
	}
	return node
}

var update = flag.Bool("update", false, "rewrite the golden files in testdata")

// The settings page renders its forms from these schemas; a change to them
// is a change to the page. Review it, then run with -update.
func TestSettingsDescribeTheSameForms(t *testing.T) {
	e := setup(t)
	got := e.GET("/v1/settings", e.admin()).body.([]any)
	if *update {
		golden := make([]map[string]any, len(got))
		for i, g := range got {
			g := normalized(t, g).(map[string]any)
			golden[i] = map[string]any{"name": g["name"], "title": g["title"], "value": g["value"], "schema": g["json_schema"]}
		}
		raw, _ := json.MarshalIndent(golden, "", "  ")
		if err := os.WriteFile("testdata/settings.json", append(raw, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := os.ReadFile("testdata/settings.json")
	if err != nil {
		t.Fatal(err)
	}
	var want []map[string]any
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}
	if len(got) != len(want) {
		t.Fatalf("got %d sections, want %d", len(got), len(want))
	}
	for i, w := range want {
		g := normalized(t, got[i]).(map[string]any)
		expect(t, g["name"].(string), w["name"].(string))
		expect(t, g["title"].(string), w["title"].(string))
		if !reflect.DeepEqual(g["value"], w["value"]) {
			t.Errorf("%s: value\ngot:  %v\nwant: %v", w["name"], g["value"], w["value"])
		}
		gotSchema, wantSchema := project(g["json_schema"], ""), project(w["schema"], "")
		// The root title is the name of the type in either language; the page shows the section's title.
		delete(gotSchema.(map[string]any), "title")
		delete(wantSchema.(map[string]any), "title")
		if !reflect.DeepEqual(gotSchema, wantSchema) {
			gotJSON, _ := json.MarshalIndent(gotSchema, "", " ")
			wantJSON, _ := json.MarshalIndent(wantSchema, "", " ")
			t.Errorf("%s: schema\ngot:  %s\nwant: %s", w["name"], gotJSON, wantJSON)
		}
	}
}

// normalized decodes numbers as float64, like the golden file.
func normalized(t *testing.T, v any) any {
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// Settings that no longer validate, after an upgrade or a mistake in the
// deployment's file, leave their section as it was and say why, rather than
// keep replicas from starting.
func TestSettingsThatDoNotValidateAreReported(t *testing.T) {
	e := setup(t)
	e.exec(`INSERT INTO settings (name, value) VALUES ('teams', '{"max_owned_teams": -4}')
		ON CONFLICT (name) DO UPDATE SET value = excluded.value`)
	if err := e.app.Deps.Settings.Reload(e.ctx); err != nil {
		t.Fatal(err)
	}
	for _, s := range e.GET("/v1/settings", e.admin()).get().([]any) {
		if dig(s, "name") == "teams" {
			expect(t, strings.Contains(dig(s, "problem").(string), "max_owned_teams"), true, s)
			expect(t, dig(s, "value", "max_owned_teams").(json.Number).String(), "3")
		}
	}
}

// A section names the fields an operator set, and a reset hands one back.
func TestSettingsNameTheFieldsSetThroughTheAPI(t *testing.T) {
	e := setup(t)
	admin := e.admin()
	overridden := func() any {
		for _, s := range e.GET("/v1/settings", admin).get().([]any) {
			if dig(s, "name") == "audit" {
				return dig(s, "overridden")
			}
		}
		return nil
	}
	expect(t, fmt.Sprint(overridden()), "[]")
	set := e.PATCH("/v1/settings/audit", admin, map[string]any{"retention_days": 30})
	expect(t, set.status, 200, set.body)
	expect(t, fmt.Sprint(set.get("overridden")), "[retention_days]")
	expect(t, fmt.Sprint(overridden()), "[retention_days]")
	reset := e.PATCH("/v1/settings/audit", admin, map[string]any{"retention_days": nil})
	expect(t, fmt.Sprint(reset.get("overridden")), "[]")
	expect(t, fmt.Sprint(overridden()), "[]")
}
