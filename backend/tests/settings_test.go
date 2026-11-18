package tests

import (
	"encoding/json"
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

// The settings page must render the same forms as with the Python implementation.
func TestSettingsDescribeTheSameForms(t *testing.T) {
	e := setup(t)
	raw, err := os.ReadFile("testdata/settings.json")
	if err != nil {
		t.Fatal(err)
	}
	var want []map[string]any
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}
	got := e.GET("/v1/settings", e.admin()).body.([]any)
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
