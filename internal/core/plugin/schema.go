package plugin

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"
)

const (
	secretKeyword   = "x-idekube-secret"
	configSchemaURL = "mem:///plugin-config.schema.json"
)

// configSchema is a builtin's compiled configuration schema. Secret markers are read from the raw document because
// the compiled form drops unknown keywords.
type configSchema struct {
	document any
	compiled *jsonschema.Schema
}

type selfContainedLoader struct{}

func (selfContainedLoader) Load(url string) (any, error) {
	return nil, fmt.Errorf("plugin config schemas must be self-contained; refusing to load %s", url)
}

func compileConfigSchema(raw []byte) (*configSchema, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, errors.New("config schema is empty")
	}
	document, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("parse config schema: %w", err)
	}
	compiler := jsonschema.NewCompiler()
	compiler.UseLoader(selfContainedLoader{})
	if err := compiler.AddResource(configSchemaURL, document); err != nil {
		return nil, fmt.Errorf("add config schema: %w", err)
	}
	compiled, err := compiler.Compile(configSchemaURL)
	if err != nil {
		return nil, fmt.Errorf("compile config schema: %w", err)
	}
	return &configSchema{document: document, compiled: compiled}, nil
}

// prepare validates config and returns it without its secret properties. An absent config is an empty object.
func (s *configSchema) prepare(entry PluginConfig) (json.RawMessage, error) {
	prefix := entry.path() + ".config"
	raw := bytes.TrimSpace(entry.Config)
	if len(raw) == 0 || string(raw) == "null" {
		raw = []byte("{}")
	}
	instance, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("%w: %s: not valid JSON: %w", ErrConfigInvalid, prefix, err)
	}
	if err := s.compiled.Validate(instance); err != nil {
		var validationErr *jsonschema.ValidationError
		if !errors.As(err, &validationErr) {
			return nil, fmt.Errorf("%w: %s: %w", ErrConfigInvalid, prefix, err)
		}
		problems := s.problems(prefix, instance, validationErr)
		return nil, fmt.Errorf("%w:\n  %s", ErrConfigInvalid, strings.Join(problems, "\n  "))
	}
	stripped, err := json.Marshal(s.strip(instance, s.compiled))
	if err != nil {
		return nil, fmt.Errorf("%w: %s: encode: %w", ErrConfigInvalid, prefix, err)
	}
	return stripped, nil
}

func (s *configSchema) problems(prefix string, instance any, root *jsonschema.ValidationError) []string {
	var problems []string
	var visit func(*jsonschema.ValidationError)
	visit = func(node *jsonschema.ValidationError) {
		if len(node.Causes) > 0 {
			for _, cause := range node.Causes {
				visit(cause)
			}
			return
		}
		tokens := node.InstanceLocation
		switch k := node.ErrorKind.(type) {
		case *kind.Required:
			for _, name := range k.Missing {
				problems = append(problems, renderPath(prefix, instance, append(slices.Clip(tokens), name))+": required")
			}
		case *kind.AdditionalProperties:
			for _, name := range k.Properties {
				problems = append(problems, renderPath(prefix, instance, append(slices.Clip(tokens), name))+": unknown key")
			}
		default:
			message := "invalid value (" + strings.Join(k.KeywordPath(), "/") + ")"
			if !s.secretAt(tokens) {
				message = node.BasicOutput().Error.String()
			}
			problems = append(problems, renderPath(prefix, instance, tokens)+": "+message)
		}
	}
	visit(root)
	slices.Sort(problems)
	return slices.Compact(problems)
}

// renderPath turns instance tokens into plugins[3].config.storageClass or plugins[3].config.hosts[0].
func renderPath(prefix string, instance any, tokens []string) string {
	var builder strings.Builder
	builder.WriteString(prefix)
	node := instance
	for _, token := range tokens {
		switch typed := node.(type) {
		case []any:
			builder.WriteString("[" + token + "]")
			node = nil
			if index, err := strconv.Atoi(token); err == nil && index >= 0 && index < len(typed) {
				node = typed[index]
			}
		case map[string]any:
			builder.WriteString("." + token)
			node = typed[token]
		default:
			builder.WriteString("." + token)
			node = nil
		}
	}
	return builder.String()
}

// strip removes secret properties in place, following properties, additionalProperties, items, $ref, and allOf.
func (s *configSchema) strip(value any, schema *jsonschema.Schema) any {
	if schema == nil {
		return value
	}
	for _, applied := range appliedSchemas(schema) {
		value = s.strip(value, applied)
	}
	switch typed := value.(type) {
	case map[string]any:
		for name, child := range typed {
			sub, declared := schema.Properties[name]
			if !declared {
				sub, _ = schema.AdditionalProperties.(*jsonschema.Schema)
			}
			if sub == nil {
				continue
			}
			if s.isSecret(sub) {
				delete(typed, name)
				continue
			}
			typed[name] = s.strip(child, sub)
		}
	case []any:
		items := itemsSchema(schema)
		for i, child := range typed {
			typed[i] = s.strip(child, items)
		}
	}
	return value
}

func (s *configSchema) secretAt(tokens []string) bool {
	schemas := []*jsonschema.Schema{s.compiled}
	for _, token := range tokens {
		var next []*jsonschema.Schema
		for _, schema := range schemas {
			for _, candidate := range append([]*jsonschema.Schema{schema}, appliedSchemas(schema)...) {
				if sub := childSchema(candidate, token); sub != nil {
					if s.isSecret(sub) {
						return true
					}
					next = append(next, sub)
				}
			}
		}
		schemas = next
	}
	return false
}

func childSchema(schema *jsonschema.Schema, token string) *jsonschema.Schema {
	if sub, ok := schema.Properties[token]; ok {
		return sub
	}
	if _, err := strconv.Atoi(token); err == nil {
		if items := itemsSchema(schema); items != nil {
			return items
		}
	}
	sub, _ := schema.AdditionalProperties.(*jsonschema.Schema)
	return sub
}

func appliedSchemas(schema *jsonschema.Schema) []*jsonschema.Schema {
	applied := slices.Clone(schema.AllOf)
	if schema.Ref != nil {
		applied = append(applied, schema.Ref)
	}
	return applied
}

func itemsSchema(schema *jsonschema.Schema) *jsonschema.Schema {
	if schema.Items2020 != nil {
		return schema.Items2020
	}
	items, _ := schema.Items.(*jsonschema.Schema)
	return items
}

func (s *configSchema) isSecret(schema *jsonschema.Schema) bool {
	if object, ok := s.rawAt(schema.Location).(map[string]any); ok && object[secretKeyword] == true {
		return true
	}
	return schema.Ref != nil && s.isSecret(schema.Ref)
}

// rawAt resolves a compiled schema's location, such as mem:///plugin-config.schema.json#/properties/token, in the
// raw document.
func (s *configSchema) rawAt(location string) any {
	_, fragment, _ := strings.Cut(location, "#")
	node := s.document
	if fragment == "" {
		return node
	}
	for _, escaped := range strings.Split(strings.TrimPrefix(fragment, "/"), "/") {
		token, err := url.PathUnescape(escaped)
		if err != nil {
			return nil
		}
		token = strings.ReplaceAll(strings.ReplaceAll(token, "~1", "/"), "~0", "~")
		switch typed := node.(type) {
		case map[string]any:
			node = typed[token]
		case []any:
			index, err := strconv.Atoi(token)
			if err != nil || index < 0 || index >= len(typed) {
				return nil
			}
			node = typed[index]
		default:
			return nil
		}
	}
	return node
}
