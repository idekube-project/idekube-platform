package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"net/netip"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/invopop/jsonschema"
	jsonvalidator "github.com/santhosh-tekuri/jsonschema/v6"
)

const (
	formatDuration = "go-duration"
	formatByteSize = "byte-size"
	formatCIDR     = "cidr"
	secretMarker   = "x-idekube-secret"
	envPrefix      = "IDEKUBE"
	schemaURL      = "mem:///idekube-platform.schema.json"
)

var (
	errNotDuration      = errors.New("is not a duration")
	errNegativeDuration = errors.New("is a negative duration")
	errNotCIDR          = errors.New("is not a CIDR prefix")
)

type enumerated interface {
	enumValues() []string
}

// Schema returns the JSON Schema of the platform configuration, as published in deploy/config/.
func Schema() ([]byte, error) {
	data, err := json.MarshalIndent(reflectSchema(), "", "  ")
	if err != nil {
		return nil, fmt.Errorf("marshal config schema: %w", err)
	}
	return append(data, '\n'), nil
}

func reflectSchema() *jsonschema.Schema {
	reflector := &jsonschema.Reflector{
		Anonymous:                  true,
		DoNotReference:             true,
		ExpandedStruct:             true,
		FieldNameTag:               "mapstructure",
		RequiredFromJSONSchemaTags: true,
		Mapper:                     mapType,
	}
	schema := reflector.Reflect(&PlatformConfig{})
	schema.Title = "IDEKube Platform configuration"
	return schema
}

func mapType(t reflect.Type) *jsonschema.Schema {
	switch t {
	case reflect.TypeFor[time.Duration]():
		return &jsonschema.Schema{Type: "string", Format: formatDuration}
	case reflect.TypeFor[ByteSize]():
		return &jsonschema.Schema{Type: "string", Format: formatByteSize}
	case reflect.TypeFor[netip.Prefix]():
		return &jsonschema.Schema{Type: "string", Format: formatCIDR}
	}
	if t.Implements(reflect.TypeFor[enumerated]()) {
		values := reflect.Zero(t).Interface().(enumerated).enumValues()
		enum := make([]any, 0, len(values))
		for _, value := range values {
			enum = append(enum, value)
		}
		return &jsonschema.Schema{Type: "string", Enum: enum}
	}
	return nil
}

func compileValidator(schema *jsonschema.Schema) (*jsonvalidator.Schema, error) {
	data, err := json.Marshal(schema)
	if err != nil {
		return nil, fmt.Errorf("marshal config schema: %w", err)
	}
	doc, err := jsonvalidator.UnmarshalJSON(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("decode config schema: %w", err)
	}
	compiler := jsonvalidator.NewCompiler()
	compiler.AssertFormat()
	compiler.RegisterFormat(&jsonvalidator.Format{Name: formatDuration, Validate: validateDuration})
	compiler.RegisterFormat(&jsonvalidator.Format{Name: formatByteSize, Validate: validateByteSize})
	compiler.RegisterFormat(&jsonvalidator.Format{Name: formatCIDR, Validate: validateCIDR})
	if err := compiler.AddResource(schemaURL, doc); err != nil {
		return nil, fmt.Errorf("add config schema: %w", err)
	}
	validator, err := compiler.Compile(schemaURL)
	if err != nil {
		return nil, fmt.Errorf("compile config schema: %w", err)
	}
	return validator, nil
}

func validateDuration(value any) error {
	text, ok := value.(string)
	if !ok {
		return nil
	}
	duration, err := time.ParseDuration(text)
	if err != nil {
		return errNotDuration
	}
	if duration < 0 {
		return errNegativeDuration
	}
	return nil
}

func validateByteSize(value any) error {
	text, ok := value.(string)
	if !ok {
		return nil
	}
	_, err := parseByteSize(text)
	return err
}

func validateCIDR(value any) error {
	text, ok := value.(string)
	if !ok {
		return nil
	}
	if _, err := netip.ParsePrefix(text); err != nil {
		return errNotCIDR
	}
	return nil
}

// schemaAt walks object properties and array items; it returns nil below free-form objects and for unknown keys.
func schemaAt(schema *jsonschema.Schema, tokens []string) *jsonschema.Schema {
	for _, token := range tokens {
		if schema == nil {
			return nil
		}
		switch schema.Type {
		case "object":
			if schema.Properties == nil {
				return nil
			}
			schema, _ = schema.Properties.Get(token)
		case "array":
			schema = schema.Items
		default:
			return nil
		}
	}
	return schema
}

func isSecret(schema *jsonschema.Schema) bool {
	return schema != nil && schema.Extras[secretMarker] == true
}

func properties(schema *jsonschema.Schema) iter.Seq2[string, *jsonschema.Schema] {
	return func(yield func(string, *jsonschema.Schema) bool) {
		if schema == nil || schema.Properties == nil {
			return
		}
		for pair := schema.Properties.Oldest(); pair != nil; pair = pair.Next() {
			if !yield(pair.Key, pair.Value) {
				return
			}
		}
	}
}

func propertyNames(schema *jsonschema.Schema) []string {
	var names []string
	for name := range properties(schema) {
		names = append(names, name)
	}
	return names
}

// applyDefaults fills keys the document leaves unset with schema defaults, so defaults rank below every source.
func applyDefaults(schema *jsonschema.Schema, doc map[string]any) {
	if schema.Properties == nil {
		return
	}
	for name, property := range properties(schema) {
		value, present := doc[name]
		switch {
		case property.Type == "object" && property.Properties != nil:
			if !present {
				value = map[string]any{}
				doc[name] = value
			}
			if nested, ok := value.(map[string]any); ok {
				applyDefaults(property, nested)
				if !present && len(nested) == 0 {
					delete(doc, name)
				}
			}
		case property.Type == "array" && property.Items != nil && property.Items.Type == "object":
			items, _ := value.([]any)
			for _, item := range items {
				if nested, ok := item.(map[string]any); ok {
					applyDefaults(property.Items, nested)
				}
			}
		case !present && property.Default != nil:
			doc[name] = defaultValue(property.Default)
		}
	}
}

// Numeric tag defaults arrive as json.Number; documents carry int64 and float64 like decoded YAML.
func defaultValue(value any) any {
	number, ok := value.(json.Number)
	if !ok {
		return value
	}
	if integer, err := number.Int64(); err == nil {
		return integer
	}
	float, err := number.Float64()
	if err != nil {
		return value
	}
	return float
}

// leaf is a scalar key that the environment and --set can override; lists and free-form objects are file-only.
type leaf struct {
	key    string
	env    string
	schema *jsonschema.Schema
}

func collectLeaves(schema *jsonschema.Schema, path []string, leaves []leaf) []leaf {
	if schema.Properties == nil {
		return leaves
	}
	for name, property := range properties(schema) {
		keyPath := append(slices.Clip(path), name)
		switch property.Type {
		case "object":
			leaves = collectLeaves(property, keyPath, leaves)
		case "array":
		default:
			leaves = append(leaves, leaf{key: strings.Join(keyPath, "."), env: envName(keyPath), schema: property})
		}
	}
	return leaves
}

// envName maps a key path to IDEKUBE_<SEGMENT>_..., each camelCase segment in UPPER_SNAKE.
func envName(path []string) string {
	segments := []string{envPrefix}
	for _, segment := range path {
		segments = append(segments, upperSnake(segment))
	}
	return strings.Join(segments, "_")
}

func upperSnake(name string) string {
	runes := []rune(name)
	var builder strings.Builder
	for i, r := range runes {
		if i > 0 && isUpper(r) {
			previous := runes[i-1]
			nextIsLower := i+1 < len(runes) && isLower(runes[i+1])
			if isLower(previous) || isDigit(previous) || (isUpper(previous) && nextIsLower) {
				builder.WriteByte('_')
			}
		}
		builder.WriteString(strings.ToUpper(string(r)))
	}
	return builder.String()
}

func isUpper(r rune) bool { return r >= 'A' && r <= 'Z' }
func isLower(r rune) bool { return r >= 'a' && r <= 'z' }
func isDigit(r rune) bool { return r >= '0' && r <= '9' }
