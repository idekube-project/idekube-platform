package plugin

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"
)

const (
	secretKeyword       = "x-idekube-secret"
	configSchemaURL     = "mem:///plugin-config.schema.json"
	configVocabularyURL = "urn:idekube:plugin-config"
)

type configSchema struct {
	compiled *jsonschema.Schema
}

type schemaContext struct {
	*jsonschema.Schema
	conservative bool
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
	compiler.RegisterVocabulary(&jsonschema.Vocabulary{URL: configVocabularyURL, Compile: compileConfigKeywords})
	compiler.AssertVocabs()
	if err := compiler.AddResource(configSchemaURL, document); err != nil {
		return nil, fmt.Errorf("add config schema: %w", err)
	}
	compiled, err := compiler.Compile(configSchemaURL)
	if err != nil {
		return nil, fmt.Errorf("compile config schema: %w", err)
	}
	return &configSchema{compiled: compiled}, nil
}

type secretSchema struct{}

func (secretSchema) Validate(*jsonschema.ValidatorContext, any) {}

func compileConfigKeywords(ctx *jsonschema.CompilerContext, object map[string]any) (jsonschema.SchemaExt, error) {
	for _, keyword := range []string{"$dynamicRef", "$recursiveRef"} {
		if _, exists := object[keyword]; exists {
			return nil, fmt.Errorf("plugin config schemas do not support %s; use a static $ref", keyword)
		}
	}
	if _, reference := object["$ref"]; reference && ctx.Enqueue(nil).DraftVersion < 2019 {
		for _, keyword := range []string{"properties", "patternProperties", "additionalProperties", "unevaluatedProperties", "items", "additionalItems", "prefixItems", "unevaluatedItems", "allOf", "anyOf", "oneOf", "not", "if", "then", "else", "dependencies", "dependentSchemas", "contains", "propertyNames"} {
			if _, exists := object[keyword]; exists {
				return nil, fmt.Errorf("legacy $ref siblings cannot contain %s; move the reference and applicators into allOf", keyword)
			}
		}
	}
	value, exists := object[secretKeyword]
	if !exists {
		return nil, nil
	}
	secret, ok := value.(bool)
	if !ok {
		return nil, fmt.Errorf("%s must be a boolean", secretKeyword)
	}
	if secret {
		return secretSchema{}, nil
	}
	return nil, nil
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
	strippedConfig, _ := s.strip(instance, []schemaContext{{Schema: s.compiled}})
	stripped, err := json.Marshal(strippedConfig)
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
			if !s.secretAt(instance, tokens) {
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

func (s *configSchema) strip(value any, schemas []schemaContext) (any, bool) {
	schemas = applicableSchemas(value, schemas, true)
	if s.isSecret(schemas) {
		return nil, true
	}
	switch typed := value.(type) {
	case map[string]any:
		stripped := make(map[string]any, len(typed))
		for name, child := range typed {
			if clean, secret := s.strip(child, childSchemas(value, name, schemas, false)); !secret {
				stripped[name] = clean
			}
		}
		return stripped, false
	case []any:
		stripped := make([]any, len(typed))
		for i, child := range typed {
			stripped[i], _ = s.strip(child, childSchemas(value, strconv.Itoa(i), schemas, false))
		}
		return stripped, false
	}
	return value, false
}

func (s *configSchema) secretAt(value any, tokens []string) bool {
	schemas := []schemaContext{{Schema: s.compiled, conservative: true}}
	for {
		schemas = applicableSchemas(value, schemas, true)
		if s.isSecret(schemas) {
			return true
		}
		if len(tokens) == 0 {
			return false
		}
		token := tokens[0]
		tokens = tokens[1:]
		schemas = childSchemas(value, token, schemas, true)
		switch typed := value.(type) {
		case map[string]any:
			value = typed[token]
		case []any:
			index, err := strconv.Atoi(token)
			if err != nil || index < 0 || index >= len(typed) {
				return false
			}
			value = typed[index]
		default:
			value = nil
		}
	}
}

func applicableSchemas(value any, roots []schemaContext, selectors bool) []schemaContext {
	var result []schemaContext
	seen := map[*jsonschema.Schema]int{}
	var visit func(*jsonschema.Schema, bool)
	visit = func(schema *jsonschema.Schema, conservative bool) {
		if schema == nil {
			return
		}
		if previous, exists := seen[schema]; exists {
			if result[previous].conservative || !conservative {
				return
			}
			result[previous].conservative = true
		} else {
			seen[schema] = len(result)
			result = append(result, schemaContext{Schema: schema, conservative: conservative})
		}
		visit(schema.Ref, conservative)
		for _, sub := range schema.AllOf {
			visit(sub, conservative)
		}
		for _, sub := range append(slices.Clone(schema.AnyOf), schema.OneOf...) {
			if conservative || sub.Validate(value) == nil {
				visit(sub, conservative)
			}
		}
		if schema.If != nil {
			matches := !conservative && schema.If.Validate(value) == nil
			if selectors || conservative || matches {
				visit(schema.If, selectors || conservative)
			}
			if conservative || matches {
				visit(schema.Then, conservative)
			}
			if conservative || !matches {
				visit(schema.Else, conservative)
			}
		}
		if object, ok := value.(map[string]any); ok {
			for name, sub := range schema.DependentSchemas {
				if _, exists := object[name]; exists || conservative {
					visit(sub, conservative)
				}
			}
			for name, dependency := range schema.Dependencies {
				if sub, ok := dependency.(*jsonschema.Schema); ok {
					if _, exists := object[name]; exists || conservative {
						visit(sub, conservative)
					}
				}
			}
		}
	}
	for _, root := range roots {
		visit(root.Schema, root.conservative)
	}
	return result
}

func childSchemas(value any, token string, schemas []schemaContext, diagnostic bool) []schemaContext {
	var result []schemaContext
	for _, schema := range schemas {
		appendSchema := func(child *jsonschema.Schema) {
			result = append(result, schemaContext{Schema: child, conservative: schema.conservative})
		}
		switch typed := value.(type) {
		case map[string]any:
			matched := false
			if sub := schema.Properties[token]; sub != nil {
				appendSchema(sub)
				matched = true
			}
			for pattern, sub := range schema.PatternProperties {
				if pattern.MatchString(token) {
					appendSchema(sub)
					matched = true
				}
			}
			if !matched {
				if sub, ok := schema.AdditionalProperties.(*jsonschema.Schema); ok {
					appendSchema(sub)
				}
			}
			if schema.UnevaluatedProperties != nil && (diagnostic || !propertyEvaluated(value, token, schema.Schema)) {
				appendSchema(schema.UnevaluatedProperties)
			}
		case []any:
			index, err := strconv.Atoi(token)
			if err != nil || index < 0 || index >= len(typed) {
				continue
			}
			if schema.Contains != nil && (schema.conservative || schema.Contains.Validate(typed[index]) == nil) {
				appendSchema(schema.Contains)
			}
			if index < len(schema.PrefixItems) {
				appendSchema(schema.PrefixItems[index])
			} else if schema.Items2020 != nil {
				appendSchema(schema.Items2020)
			}
			switch items := schema.Items.(type) {
			case *jsonschema.Schema:
				appendSchema(items)
			case []*jsonschema.Schema:
				if index < len(items) {
					appendSchema(items[index])
				} else if schema.AdditionalItems != nil {
					if sub, ok := schema.AdditionalItems.(*jsonschema.Schema); ok {
						appendSchema(sub)
					}
				}
			}
			if schema.UnevaluatedItems != nil && (diagnostic || !itemEvaluated(typed, index, schema.Schema)) {
				appendSchema(schema.UnevaluatedItems)
			}
		}
	}
	return result
}

func propertyEvaluated(value any, token string, root *jsonschema.Schema) bool {
	for _, schema := range applicableSchemas(value, []schemaContext{{Schema: root}}, false) {
		if schema.Properties[token] != nil || schema.AdditionalProperties != nil || (schema.Schema != root && schema.UnevaluatedProperties != nil) {
			return true
		}
		for pattern := range schema.PatternProperties {
			if pattern.MatchString(token) {
				return true
			}
		}
	}
	return false
}

func itemEvaluated(value []any, index int, root *jsonschema.Schema) bool {
	for _, schema := range applicableSchemas(value, []schemaContext{{Schema: root}}, false) {
		if index < len(schema.PrefixItems) || schema.Items2020 != nil || (schema.Schema != root && schema.UnevaluatedItems != nil) {
			return true
		}
		if schema.DraftVersion >= 2020 && schema.Contains != nil && schema.Contains.Validate(value[index]) == nil {
			return true
		}
		switch items := schema.Items.(type) {
		case *jsonschema.Schema:
			return true
		case []*jsonschema.Schema:
			if index < len(items) || schema.AdditionalItems != nil {
				return true
			}
		}
	}
	return false
}

func (s *configSchema) isSecret(schemas []schemaContext) bool {
	for _, schema := range schemas {
		for _, extension := range schema.Extensions {
			if _, ok := extension.(secretSchema); ok {
				return true
			}
		}
	}
	return false
}
