package settings

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"

	"github.com/danielgtaylor/huma/v2"
)

const defsPrefix = "#/$defs/"

func (Secret) Schema(huma.Registry) *huma.Schema {
	return &huma.Schema{Type: huma.TypeString, Format: "password", WriteOnly: true}
}

// jsonSchemaOf is the JSON Schema the UI renders a section's form from,
// generated from the Go type with the same struct tags the API uses. Titles
// follow pydantic's style, and only fields tagged required:"true" are
// required, since all others have defaults.
func jsonSchemaOf[T any]() Doc {
	t := reflect.TypeFor[T]()
	registry := huma.NewMapRegistry(defsPrefix, huma.DefaultSchemaNamer)
	document := presentable(registry.Schema(t, false, t.Name()), t, t.Name())
	defs := Doc{}
	for name, def := range registry.Map() {
		if name != t.Name() {
			defs[name] = presentable(def, registry.TypeFromRef(defsPrefix+name), name)
		}
	}
	if len(defs) > 0 {
		document["$defs"] = defs
	}
	return document
}

// Tags a settings field may carry, beyond the API's, for the form that
// edits it:
//
//	unit:"seconds"            the number is of a unit the form converts:
//	                          seconds, milliseconds, hours, days, bytes, mebibytes,
//	                          millicores or percent
//	advanced:"true"           left folded until asked for
//	when:"mode=failures|always" shown only while siblings have one of these values;
//	                          multiple conditions are comma-separated (AND)
var presentation = map[string]string{"unit": "x-unit", "advanced": "x-advanced", "when": "x-when"}

func presentable(s *huma.Schema, t reflect.Type, title string) Doc {
	raw, _ := json.Marshal(s)
	doc := Doc{}
	_ = json.Unmarshal(raw, &doc)
	tidy(doc)
	doc["title"] = title
	properties, _ := doc["properties"].(Doc)
	for key, property := range properties {
		property := property.(Doc)
		if _, ok := property["$ref"]; !ok && property["title"] == nil {
			property["title"] = titleOf(key)
		}
	}
	var required, order []any
	var fields []reflect.StructField
	if t.Kind() == reflect.Struct {
		fields = reflect.VisibleFields(t)
	}
	for _, field := range fields {
		name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
		property, ok := properties[name].(Doc)
		if !ok {
			continue
		}
		// The order of the struct is the order of the form; JSON keeps none.
		order = append(order, name)
		if field.Tag.Get("required") == "true" {
			required = append(required, name)
		}
		for tag, key := range presentation {
			value, ok := field.Tag.Lookup(tag)
			if !ok {
				continue
			}
			switch tag {
			case "advanced":
				property[key] = value == "true"
			case "when":
				cond := Doc{}
				for clause := range strings.SplitSeq(value, ",") {
					sibling, values, ok := strings.Cut(strings.TrimSpace(clause), "=")
					if ok && sibling != "" {
						cond[sibling] = strings.Split(values, "|")
					}
				}
				property[key] = cond
			default:
				property[key] = value
			}
		}
	}
	delete(doc, "required")
	if required != nil {
		doc["required"] = required
	}
	if order != nil {
		doc["x-order"] = order
	}
	return doc
}

// tidy drops what the UI does not read and pydantic would not write: closed
// objects, nullable arrays and integer widths.
func tidy(node any) {
	switch value := node.(type) {
	case Doc:
		if value["additionalProperties"] == false {
			delete(value, "additionalProperties")
		}
		if types, ok := value["type"].([]any); ok && slices.Contains(types, "null") {
			value["type"] = types[0]
		}
		if value["type"] == "integer" {
			delete(value, "format")
		}
		for _, child := range value {
			tidy(child)
		}
	case []any:
		for _, child := range value {
			tidy(child)
		}
	}
}

// titleOf names a field the way pydantic does: cpu_m -> "Cpu M".
func titleOf(key string) string {
	words := strings.Split(key, "_")
	for i, word := range words {
		if word != "" {
			words[i] = strings.ToUpper(word[:1]) + word[1:]
		}
	}
	return strings.Join(words, " ")
}

func cloneDoc(doc Doc) Doc {
	if doc == nil {
		return nil
	}
	out := make(Doc, len(doc))
	for k, v := range doc {
		out[k] = cloneValue(v)
	}
	return out
}

func cloneValue(v any) any {
	switch value := v.(type) {
	case Doc:
		return cloneDoc(value)
	case []any:
		out := make([]any, len(value))
		for i, item := range value {
			out[i] = cloneValue(item)
		}
		return out
	case []string:
		return slices.Clone(value)
	default:
		return v
	}
}
