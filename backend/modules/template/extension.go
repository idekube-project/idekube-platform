package template

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/idekube-project/idekube-platform/backend/core/schema"
)

// Extension is a top-level field of the template language that a plugin
// reads. While the plugin is off, the field is an unknown one again: kept,
// warned about and ignored.
type Extension struct {
	Plugin string
	Key    string
	// The field's JSON Schema, which editors complete and check against.
	Schema map[string]any
	check  func(raw json.RawMessage) []Problem
}

// Field declares the extension key of type T. check, if any, adds rules the
// type cannot state; its problems' paths are relative to the field. Fields
// are checked when a template is written, never when one is used: turning a
// stricter plugin on breaks no workspace.
func Field[T any](plugin, key string, check func(T) []Problem) Extension {
	return Extension{Plugin: plugin, Key: key, Schema: schemaOf[T](), check: func(raw json.RawMessage) []Problem {
		var generic any
		if err := json.Unmarshal(raw, &generic); err != nil {
			return []Problem{{Message: err.Error(), Severity: "error"}}
		}
		var problems []Problem
		for _, v := range schema.Validate[T](generic) {
			problems = append(problems, Problem{Path: strings.Join(v.Path, "."), Message: v.Message, Severity: "error"})
		}
		var value T
		if len(problems) > 0 || check == nil || json.Unmarshal(raw, &value) != nil {
			return problems
		}
		return check(value)
	}}
}

// Extract decodes the extension key of a stored document; false when the
// document has none.
func Extract[T any](document json.RawMessage, key string) (T, bool, error) {
	var value T
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(document, &fields); err != nil {
		return value, false, err
	}
	raw, ok := fields[key]
	if !ok {
		return value, false, nil
	}
	return value, true, json.Unmarshal(raw, &value)
}

func schemaOf[T any]() map[string]any {
	root, registry := schema.Of[T]()
	raw, _ := json.Marshal(root)
	out := map[string]any{}
	_ = json.Unmarshal(raw, &out)
	defs := map[string]any{}
	for name, def := range registry.Map() {
		if def != root {
			defs[name] = def
		}
	}
	if len(defs) > 0 {
		out["$defs"] = defs
	}
	return out
}

// extended checks the fields of extensions and forgets the warnings that
// they are unknown.
func extended(raw json.RawMessage, problems []Problem, extensions []Extension) []Problem {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return problems
	}
	for _, e := range extensions {
		problems = slices.DeleteFunc(problems, func(p Problem) bool {
			return p.Severity == "warning" && (p.Path == e.Key || strings.HasPrefix(p.Path, e.Key+"."))
		})
		value, ok := fields[e.Key]
		if !ok {
			continue
		}
		for _, problem := range e.check(value) {
			problem.Path = strings.TrimSuffix(e.Key+"."+problem.Path, ".")
			problems = append(problems, problem)
		}
	}
	return problems
}
