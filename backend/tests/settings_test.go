package tests

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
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
			case k == "description" && key != "properties" && key != "$defs":
				out[k] = strings.Join(strings.Fields(v.(string)), " ")
			case k == "additionalProperties" && key != "properties" && key != "$defs" && reflect.DeepEqual(v, map[string]any{}):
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
// is a change to the page. Review it, then run with -update. Each section
// has a golden file of its own, so that a new one adds a file and changes
// none.
func TestCore_SettingsDescribeTheSameForms(t *testing.T) {
	e := setup(t)
	got := e.GET("/v1/settings", e.admin()).body.([]any)
	kept, err := filepath.Glob("testdata/settings/*.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, each := range got {
		g := normalized(t, each).(map[string]any)
		name := g["name"].(string)
		file := filepath.Join("testdata", "settings", name+".json")
		kept = slices.DeleteFunc(kept, func(k string) bool { return k == file })
		if *update {
			raw, _ := json.MarshalIndent(map[string]any{"name": name, "title": g["title"], "value": g["value"], "schema": g["json_schema"]}, "", "  ")
			if err := os.WriteFile(file, append(raw, '\n'), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Errorf("%s: a section without its golden file: run with -update", name)
			continue
		}
		var w map[string]any
		if err := json.Unmarshal(raw, &w); err != nil {
			t.Fatal(err)
		}
		expect(t, g["title"].(string), w["title"].(string))
		if !reflect.DeepEqual(g["value"], w["value"]) {
			t.Errorf("%s: value\ngot:  %v\nwant: %v", name, g["value"], w["value"])
		}
		gotSchema, wantSchema := project(g["json_schema"], ""), project(w["schema"], "")
		// The root title is the name of the type in either language; the page shows the section's title.
		delete(gotSchema.(map[string]any), "title")
		delete(wantSchema.(map[string]any), "title")
		if !reflect.DeepEqual(gotSchema, wantSchema) {
			gotJSON, _ := json.MarshalIndent(gotSchema, "", " ")
			wantJSON, _ := json.MarshalIndent(wantSchema, "", " ")
			t.Errorf("%s: schema\ngot:  %s\nwant: %s", name, gotJSON, wantJSON)
		}
	}
	for _, stale := range kept {
		if *update {
			if err := os.Remove(stale); err != nil {
				t.Fatal(err)
			}
			continue
		}
		t.Errorf("%s describes a section that is gone: run with -update", stale)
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
func TestCore_SettingsThatDoNotValidateAreReported(t *testing.T) {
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
func TestCore_SettingsNameTheFieldsSetThroughTheAPI(t *testing.T) {
	extended(t)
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
