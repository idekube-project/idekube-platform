package config

import (
	"bytes"
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/invopop/jsonschema"
)

const (
	publishedSchemaPath = "../../deploy/config/idekube-platform.schema.json"
	exampleConfigPath   = "../../deploy/config/idekube-platform.example.yaml"
)

func TestPublishedSchemaIsUpToDate(t *testing.T) {
	want, err := Schema()
	if err != nil {
		t.Fatalf("Schema() error = %v", err)
	}
	got, err := os.ReadFile(publishedSchemaPath)
	if err != nil {
		t.Fatalf("read published schema: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("%s is stale; run 'make config-schema'", publishedSchemaPath)
	}
}

func TestExampleConfigIsValid(t *testing.T) {
	data, err := os.ReadFile(exampleConfigPath)
	if err != nil {
		t.Fatalf("read example config: %v", err)
	}
	source := fixture{
		file: string(data),
		env:  map[string]string{"IDEKUBE_DB_DSN": "postgres://example/db", "IDEKUBE_DB_LISTEN_DSN": "postgres://example/listen"},
	}.source()
	if _, err := Load(source); err != nil {
		t.Fatalf("example config does not validate: %v", err)
	}
}

func TestDefaultsAloneAreValidAndKeepTelemetryOff(t *testing.T) {
	config, err := Load(fixture{}.source())
	if err != nil {
		t.Fatalf("Load() with no sources error = %v", err)
	}
	if config.Observability.Tracing.Enabled {
		t.Fatal("tracing must be disabled by default: no outbound telemetry without explicit opt-in")
	}
}

func TestSchemaMarksSecretFields(t *testing.T) {
	schema := reflectSchema()
	for _, key := range []string{"db.dsn", "db.listenDsn"} {
		if !isSecret(schemaAt(schema, strings.Split(key, "."))) {
			t.Errorf("%s must carry %s: true", key, secretMarker)
		}
	}
	published, err := Schema()
	if err != nil {
		t.Fatalf("Schema() error = %v", err)
	}
	if !bytes.Contains(published, []byte(`"`+secretMarker+`": true`)) {
		t.Errorf("published schema lacks the %s marker", secretMarker)
	}
}

func TestSchemaClosesEveryModelObject(t *testing.T) {
	var visit func(path string, schema *jsonschema.Schema)
	visit = func(path string, schema *jsonschema.Schema) {
		switch schema.Type {
		case "array":
			visit(path+"[]", schema.Items)
		case "object":
			if schema.Properties == nil {
				return
			}
			closed, err := json.Marshal(schema.AdditionalProperties)
			if err != nil || string(closed) != "false" {
				t.Errorf("%s: additionalProperties must be false, got %s", path, closed)
			}
			for name, property := range properties(schema) {
				visit(strings.TrimPrefix(path+"."+name, "."), property)
			}
		}
	}
	visit("", reflectSchema())
}

func TestEnvName(t *testing.T) {
	tests := []struct {
		key  string
		want string
	}{
		{"db.dsn", "IDEKUBE_DB_DSN"},
		{"db.listenDsn", "IDEKUBE_DB_LISTEN_DSN"},
		{"observability.audit.localFile.dir", "IDEKUBE_OBSERVABILITY_AUDIT_LOCAL_FILE_DIR"},
		{"db.session.idleInTransactionSessionTimeout", "IDEKUBE_DB_SESSION_IDLE_IN_TRANSACTION_SESSION_TIMEOUT"},
		{"observability.tracing.otlpEndpoint", "IDEKUBE_OBSERVABILITY_TRACING_OTLP_ENDPOINT"},
		{"server.httpURL", "IDEKUBE_SERVER_HTTP_URL"},
		{"server.URLPath", "IDEKUBE_SERVER_URL_PATH"},
		{"server.listen2Port", "IDEKUBE_SERVER_LISTEN2_PORT"},
		{"crypto.dekCacheTTL", "IDEKUBE_CRYPTO_DEK_CACHE_TTL"},
	}
	for _, tt := range tests {
		if got := envName(strings.Split(tt.key, ".")); got != tt.want {
			t.Errorf("envName(%q) = %q, want %q", tt.key, got, tt.want)
		}
	}
}

func TestEnvMappingIsCollisionFreeAcrossTheModel(t *testing.T) {
	leaves := collectLeaves(reflectSchema(), nil, nil)
	if len(leaves) == 0 {
		t.Fatal("model has no environment-settable keys")
	}
	shape := regexp.MustCompile(`^IDEKUBE_[A-Z0-9]+(_[A-Z0-9]+)*$`)
	byEnv := map[string]string{}
	for _, leaf := range leaves {
		if !shape.MatchString(leaf.env) {
			t.Errorf("%s maps to malformed variable %q", leaf.key, leaf.env)
		}
		if other, taken := byEnv[leaf.env]; taken {
			t.Errorf("%s and %s both map to %s", other, leaf.key, leaf.env)
		}
		byEnv[leaf.env] = leaf.key
	}
	keys := make([]string, 0, len(leaves))
	for _, leaf := range leaves {
		keys = append(keys, leaf.key)
		if strings.HasPrefix(leaf.key, "plugins") {
			t.Errorf("%s: list-valued keys must stay file-only", leaf.key)
		}
	}
	if !slices.Contains(keys, "observability.audit.localFile.dir") {
		t.Error("observability.audit.localFile.dir must be settable from the environment")
	}
}
