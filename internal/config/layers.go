package config

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/invopop/jsonschema"
	"github.com/spf13/viper"
)

// readFile uses viper's YAML codec only: viper's own key store lowercases every key, which breaks the case-sensitive
// schema and the plugin config objects that plugins validate themselves.
func readFile(source *Source) (map[string]any, error) {
	data, err := source.ReadFile(source.File)
	if err != nil {
		return nil, fmt.Errorf("read config file: %w", err)
	}
	decoder, err := viper.NewCodecRegistry().Decoder("yaml")
	if err != nil {
		return nil, fmt.Errorf("get yaml decoder: %w", err)
	}
	doc := map[string]any{}
	if err := decoder.Decode(data, doc); err != nil {
		return nil, fmt.Errorf("parse config file %s: %w", source.File, err)
	}
	return doc, nil
}

// normalize converts decoded YAML into the JSON data model the schema validator understands.
func normalize(value any, path string, problems *[]Problem) any {
	switch typed := value.(type) {
	case map[string]any:
		for key, item := range typed {
			typed[key] = normalize(item, path+"."+key, problems)
		}
	case map[any]any:
		converted := make(map[string]any, len(typed))
		for key, item := range typed {
			name := fmt.Sprint(key)
			converted[name] = normalize(item, path+"."+name, problems)
		}
		return converted
	case []any:
		for i, item := range typed {
			typed[i] = normalize(item, path+"["+strconv.Itoa(i)+"]", problems)
		}
	case time.Time:
		*problems = append(*problems, Problem{Path: path, Message: "is a YAML timestamp", Hint: "quote the value to use it as a string"})
		return nil
	}
	return value
}

func applyEnv(doc map[string]any, leaves []leaf, lookupEnv func(string) (string, bool), sets []string) []Problem {
	overrides := make(map[string]bool, len(sets))
	for _, set := range sets {
		if key, _, ok := strings.Cut(set, "="); ok {
			overrides[key] = true
		}
	}
	var problems []Problem
	for _, leaf := range leaves {
		if overrides[leaf.key] {
			continue
		}
		raw, ok := lookupEnv(leaf.env)
		if !ok {
			continue
		}
		value, ok := coerce(leaf.schema, raw)
		if !ok {
			problems = append(problems, coercionProblem(leaf, "environment variable "+leaf.env, raw))
			continue
		}
		setPath(doc, strings.Split(leaf.key, "."), value)
	}
	return problems
}

func applySets(doc map[string]any, schema *jsonschema.Schema, leaves []leaf, sets []string) []Problem {
	byKey := make(map[string]leaf, len(leaves))
	keys := make([]string, 0, len(leaves))
	for _, leaf := range leaves {
		byKey[leaf.key] = leaf
		keys = append(keys, leaf.key)
	}
	var problems []Problem
	for i, set := range sets {
		key, raw, ok := strings.Cut(set, "=")
		if !ok || key == "" {
			problems = append(problems, Problem{
				Path:    "--set",
				Message: fmt.Sprintf("argument %d is not of the form key=value", i+1),
				Hint:    "use a dotted key path, for example --set db.session.statementTimeout=30s",
			})
			continue
		}
		leaf, known := byKey[key]
		if !known {
			problems = append(problems, setKeyProblem(schema, key, keys))
			continue
		}
		value, ok := coerce(leaf.schema, raw)
		if !ok {
			problems = append(problems, coercionProblem(leaf, "--set", raw))
			continue
		}
		setPath(doc, strings.Split(key, "."), value)
	}
	return problems
}

func setKeyProblem(schema *jsonschema.Schema, key string, keys []string) Problem {
	path := "--set " + key
	node := schema
	for _, token := range strings.Split(key, ".") {
		name, _, indexed := strings.Cut(token, "[")
		node = schemaAt(node, []string{name})
		if node == nil {
			break
		}
		if indexed || node.Type == "array" || (node.Type == "object" && node.Properties == nil) {
			return Problem{Path: path, Message: "cannot be set with --set or the environment", Hint: "set lists and plugin settings in the config file"}
		}
	}
	if node != nil && node.Type == "object" {
		return Problem{Path: path, Message: "is a section, not a single key", Hint: "set one of its keys: " + strings.Join(propertyNames(node), ", ")}
	}
	hint := "see the published configuration schema for valid keys"
	if match, ok := closestKey(key, keys); ok {
		hint = fmt.Sprintf("did you mean %q?", match)
	}
	return Problem{Path: path, Message: "is not a configuration key", Hint: hint}
}

func coercionProblem(leaf leaf, origin, raw string) Problem {
	message := fmt.Sprintf("%s gives %s, which is not %s", origin, display(raw, isSecret(leaf.schema)), describeType(leaf.schema))
	return Problem{Path: leaf.key, Message: message, Hint: valueHint(leaf.schema)}
}

// coerce parses an environment or --set string into the JSON type the key's schema expects.
func coerce(schema *jsonschema.Schema, raw string) (any, bool) {
	switch schema.Type {
	case "boolean":
		value, err := strconv.ParseBool(raw)
		return value, err == nil
	case "integer":
		value, err := strconv.ParseInt(raw, 10, 64)
		return value, err == nil
	case "number":
		value, err := strconv.ParseFloat(raw, 64)
		return value, err == nil
	}
	return raw, true
}

// setPath leaves a non-mapping section untouched so that schema validation still reports it.
func setPath(doc map[string]any, keyPath []string, value any) {
	node := doc
	for _, segment := range keyPath[:len(keyPath)-1] {
		child, present := node[segment]
		if !present {
			created := map[string]any{}
			node[segment] = created
			node = created
			continue
		}
		section, ok := child.(map[string]any)
		if !ok {
			return
		}
		node = section
	}
	node[keyPath[len(keyPath)-1]] = value
}
