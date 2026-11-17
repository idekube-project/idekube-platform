package plugin

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// INV-OBS-007: schema composition cannot pass a marked secret to the constructor or print it in a validation error.
func TestConfigSchemaContainsSecretsAcrossComposition(t *testing.T) {
	tests := []struct {
		name, schema, config, want string
	}{
		{"allOf marker", `{"properties":{"token":{"allOf":[{"x-idekube-secret":true}]}}}`, `{"token":"secret-value","keep":"value"}`, `{"keep":"value"}`},
		{"oneOf branch", `{"oneOf":[{"properties":{"kind":{"const":"token"},"token":{"x-idekube-secret":true}},"required":["kind","token"]},{"properties":{"kind":{"const":"public"},"token":{"type":"string"}},"required":["kind","token"]}]}`, `{"kind":"token","token":"secret-value"}`, `{"kind":"token"}`},
		{"inactive oneOf branch", `{"oneOf":[{"properties":{"kind":{"const":"token"},"token":{"x-idekube-secret":true}},"required":["kind","token"]},{"properties":{"kind":{"const":"public"},"token":{"type":"string"}},"required":["kind","token"]}]}`, `{"kind":"public","token":"public-value"}`, `{"kind":"public","token":"public-value"}`},
		{"patternProperties", `{"patternProperties":{"^secret_":{"x-idekube-secret":true}}}`, `{"secret_token":"secret-value","keep":"value"}`, `{"keep":"value"}`},
		{"if branch", `{"if":{"properties":{"kind":{"const":"token"}}},"then":{"properties":{"token":{"x-idekube-secret":true}}}}`, `{"kind":"token","token":"secret-value"}`, `{"kind":"token"}`},
		{"if without branches", `{"if":{"properties":{"token":{"x-idekube-secret":true}}}}`, `{"token":"secret-value","keep":"value"}`, `{"keep":"value"}`},
		{"root selector secret", `{"if":{"x-idekube-secret":true},"then":{},"else":{}}`, `{"token":"secret-value"}`, `null`},
		{"nested selector conditional match", `{"if":{"properties":{"auth":{"if":{"properties":{"kind":{"const":"a"}}},"then":{"properties":{"token":{"x-idekube-secret":true}}},"else":{"properties":{"password":{"x-idekube-secret":true}}}}}},"then":{},"else":{}}`, `{"auth":{"kind":"a","token":"token-secret","password":"password-secret","keep":"public"}}`, `{"auth":{"kind":"a","keep":"public"}}`},
		{"nested selector conditional mismatch", `{"if":{"properties":{"auth":{"if":{"properties":{"kind":{"const":"a"}}},"then":{"properties":{"token":{"x-idekube-secret":true}}},"else":{"properties":{"password":{"x-idekube-secret":true}}}}}},"then":{},"else":{}}`, `{"auth":{"kind":"b","token":"token-secret","password":"password-secret","keep":"public"}}`, `{"auth":{"kind":"b","keep":"public"}}`},
		{"failed selector does not evaluate properties", `{"if":{"properties":{"token":{"const":"public"}}},"unevaluatedProperties":{"x-idekube-secret":true}}`, `{"token":"secret-value"}`, `{}`},
		{"nested selector matching alternative", `{"if":{"properties":{"auth":{"oneOf":[{"properties":{"kind":{"const":"a"},"token":{"x-idekube-secret":true}},"required":["kind"]},{"properties":{"kind":{"const":"b"}},"required":["kind"]}]}}},"then":{},"else":{}}`, `{"auth":{"kind":"b","token":"sentinel-secret"}}`, `{"auth":{"kind":"b"}}`},
		{"nested selector no matching alternative", `{"if":{"properties":{"auth":{"oneOf":[{"properties":{"kind":{"const":"a"},"token":{"x-idekube-secret":true}},"required":["kind"]},{"properties":{"kind":{"const":"b"}},"required":["kind"]}]}}},"then":{},"else":{}}`, `{"auth":{"kind":"c","token":"sentinel-secret"}}`, `{"auth":{"kind":"c"}}`},
		{"nested selector array reference", `{"$defs":{"auth":{"oneOf":[{"properties":{"kind":{"const":"a"},"token":{"x-idekube-secret":true}},"required":["kind"]},{"properties":{"kind":{"const":"b"}},"required":["kind"]}]}},"if":{"properties":{"auth":{"items":{"$ref":"#/$defs/auth"}}}},"then":{},"else":{}}`, `{"auth":[{"kind":"b","token":"sentinel-secret"}]}`, `{"auth":[{"kind":"b"}]}`},
		{"nested selector failed contains", `{"if":{"properties":{"auth":{"contains":{"const":"expected","x-idekube-secret":true}}}},"then":{},"else":{}}`, `{"auth":["sentinel-secret"]}`, `{"auth":[null]}`},
		{"selector unevaluatedProperties preserves evaluated value", `{"if":{"properties":{"keep":{}},"unevaluatedProperties":{"x-idekube-secret":true}},"then":{}}`, `{"keep":"public","token":"secret"}`, `{"keep":"public"}`},
		{"selector unevaluatedItems preserves evaluated value", `{"properties":{"values":{"if":{"prefixItems":[{}],"unevaluatedItems":{"x-idekube-secret":true}},"then":{}}}}`, `{"values":["public","secret"]}`, `{"values":["public",null]}`},
		{"ordinary nested alternative preserves public value", `{"properties":{"auth":{"oneOf":[{"properties":{"kind":{"const":"a"},"token":{"x-idekube-secret":true}},"required":["kind"]},{"properties":{"kind":{"const":"b"}},"required":["kind"]}]}}}`, `{"auth":{"kind":"b","token":"public-value"}}`, `{"auth":{"kind":"b","token":"public-value"}}`},
		{"dependentSchemas", `{"dependentSchemas":{"kind":{"properties":{"token":{"x-idekube-secret":true}}}}}`, `{"kind":"token","token":"secret-value"}`, `{"kind":"token"}`},
		{"prefixItems", `{"properties":{"values":{"prefixItems":[{"x-idekube-secret":true},{}]}}}`, `{"values":["secret-value","keep"]}`, `{"values":[null,"keep"]}`},
		{"unevaluatedProperties", `{"allOf":[{"properties":{"keep":{}}}],"unevaluatedProperties":{"x-idekube-secret":true}}`, `{"keep":"value","token":"secret-value"}`, `{"keep":"value"}`},
		{"scoped unevaluatedProperties", `{"allOf":[{"properties":{"token":{}}},{"unevaluatedProperties":{"x-idekube-secret":true}}]}`, `{"token":"secret-value"}`, `{}`},
		{"unevaluatedItems", `{"properties":{"values":{"prefixItems":[{}],"unevaluatedItems":{"x-idekube-secret":true}}}}`, `{"values":["keep","secret-value"]}`, `{"values":["keep",null]}`},
		{"scoped unevaluatedItems", `{"properties":{"values":{"allOf":[{"items":{}},{"unevaluatedItems":{"x-idekube-secret":true}}]}}}`, `{"values":["secret-value"]}`, `{"values":[null]}`},
		{"draft2019 contains evaluation", `{"$schema":"https://json-schema.org/draft/2019-09/schema","properties":{"values":{"contains":{"type":"string"},"unevaluatedItems":{"x-idekube-secret":true}}}}`, `{"values":["secret-value"]}`, `{"values":[null]}`},
		{"recursive reference", `{"$defs":{"node":{"properties":{"token":{"x-idekube-secret":true},"next":{"$ref":"#/$defs/node"}}}},"$ref":"#/$defs/node"}`, `{"token":"secret-value","next":{"token":"nested-secret","keep":"value"}}`, `{"next":{"keep":"value"}}`},
		{"anchor reference", `{"$defs":{"secret":{"$anchor":"token","x-idekube-secret":true}},"properties":{"token":{"$ref":"#token"}}}`, `{"token":"secret-value","keep":"value"}`, `{"keep":"value"}`},
		{"nested resource", `{"$defs":{"secret":{"$id":"inner","x-idekube-secret":true}},"properties":{"token":{"$ref":"inner"}}}`, `{"token":"secret-value","keep":"value"}`, `{"keep":"value"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			schema, err := compileConfigSchema([]byte(tt.schema))
			if err != nil {
				t.Fatal(err)
			}
			got, err := schema.prepare(PluginConfig{Config: json.RawMessage(tt.config)})
			if err != nil {
				t.Fatal(err)
			}
			var actual, expected any
			if err := json.Unmarshal(got, &actual); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal([]byte(tt.want), &expected); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(actual, expected) {
				t.Fatalf("constructor config = %s, want %s", got, tt.want)
			}
		})
	}
}

func TestConfigSchemaPreservesSecretMetadataOnLegacyRefSiblings(t *testing.T) {
	for _, draft := range []string{"http://json-schema.org/draft-04/schema#", "http://json-schema.org/draft-06/schema#", "http://json-schema.org/draft-07/schema#"} {
		schema, err := compileConfigSchema([]byte(`{"$schema":"` + draft + `","definitions":{"value":{"type":"string"}},"properties":{"token":{"$ref":"#/definitions/value","x-idekube-secret":true}}}`))
		if err != nil {
			t.Fatal(err)
		}
		config, err := schema.prepare(PluginConfig{Config: json.RawMessage(`{"token":"secret-value"}`)})
		if err != nil {
			t.Fatal(err)
		}
		if string(config) != `{}` {
			t.Fatalf("draft %s reference sibling reached constructor: %s", draft, config)
		}
	}
}

func TestConfigSchemaLegacyRefSiblingsCannotHideNestedSecrets(t *testing.T) {
	for _, draft := range []string{"http://json-schema.org/draft-04/schema#", "http://json-schema.org/draft-06/schema#", "http://json-schema.org/draft-07/schema#"} {
		_, err := compileConfigSchema([]byte(`{"$schema":"` + draft + `","definitions":{"value":{"type":"object"}},"properties":{"auth":{"$ref":"#/definitions/value","properties":{"token":{"x-idekube-secret":true}}}}}`))
		if err == nil || !strings.Contains(err.Error(), "legacy $ref siblings") {
			t.Fatalf("ignored reference siblings were accepted by %s or failed without a useful error: %v", draft, err)
		}
	}
}

func TestConfigSchemaRejectsDynamicReferences(t *testing.T) {
	for _, keyword := range []string{"$dynamicRef", "$recursiveRef"} {
		schema := `{"$dynamicAnchor":"node","$ref":"tree","properties":{"token":{"x-idekube-secret":true}},"$defs":{"tree":{"$id":"tree","$dynamicAnchor":"node","properties":{"children":{"items":{"` + keyword + `":"#node"}}}}}}`
		if _, err := compileConfigSchema([]byte(schema)); err == nil || !strings.Contains(err.Error(), keyword) {
			t.Fatalf("compile schema with %s = %v, want rejection before constructing a plugin", keyword, err)
		}
	}
	if _, err := compileConfigSchema([]byte(`{"properties":{"token":{"x-idekube-secret":"true"}}}`)); err == nil {
		t.Fatal("compile schema accepted a malformed secret marker")
	}
}

func TestConfigSchemaDoesNotPrintComposedSecret(t *testing.T) {
	schema, err := compileConfigSchema([]byte(`{"allOf":[{"allOf":[{"properties":{"token":{"allOf":[{"x-idekube-secret":true,"const":"expected"}]}}}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	_, err = schema.prepare(PluginConfig{Config: json.RawMessage(`{"token":"secret-value"}`)})
	if err == nil || strings.Contains(err.Error(), "secret-value") || strings.Contains(err.Error(), "expected") {
		t.Fatalf("validation error leaks the secret or is missing: %v", err)
	}
}

func TestConfigSchemaDoesNotPrintIfSelectorSecrets(t *testing.T) {
	schema, err := compileConfigSchema([]byte(`{"if":{"properties":{"token":{"const":"selector-secret","x-idekube-secret":true}}},"then":{"properties":{"token":{"pattern":"^allowed$"}}},"else":{"properties":{"token":{"pattern":"^allowed$"}}}}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, token := range []string{"selector-secret", "unmatched-secret"} {
		config, err := json.Marshal(map[string]string{"token": token})
		if err != nil {
			t.Fatal(err)
		}
		_, err = schema.prepare(PluginConfig{Config: config})
		if err == nil || strings.Contains(err.Error(), token) {
			t.Fatalf("selector diagnostic leaks the secret or is missing: %v", err)
		}
	}
}

func TestConfigSchemaContainsDiagnosticsDoNotPrintFailedSecrets(t *testing.T) {
	schema, err := compileConfigSchema([]byte(`{"properties":{"tokens":{"contains":{"type":"string","pattern":"^expected$","x-idekube-secret":true}}}}`))
	if err != nil {
		t.Fatal(err)
	}
	_, err = schema.prepare(PluginConfig{Config: json.RawMessage(`{"tokens":["secret-value"]}`)})
	if err == nil || strings.Contains(err.Error(), "secret-value") || strings.Contains(err.Error(), "expected") {
		t.Fatalf("contains error leaks the secret or is missing: %v", err)
	}
}

func TestConfigSchemaAggregateDiagnosticsDoNotPrintDescendantSecrets(t *testing.T) {
	for _, aggregate := range []string{`"uniqueItems":true`, `"const":[]`, `"enum":[[]]`, `"not":{"minItems":1}`} {
		schema, err := compileConfigSchema([]byte(`{"properties":{"values":{"items":{"properties":{"token":{"x-idekube-secret":true}}},` + aggregate + `}}}`))
		if err != nil {
			t.Fatal(err)
		}
		_, err = schema.prepare(PluginConfig{Config: json.RawMessage(`{"values":[{"token":"secret-value"},{"token":"secret-value"}]}`)})
		if err == nil || strings.Contains(err.Error(), "secret-value") {
			t.Fatalf("aggregate %s leaks the secret or has no error: %v", aggregate, err)
		}
	}
}
