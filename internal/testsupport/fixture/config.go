// Package fixture builds valid test data and seeds and inspects it: platform configuration documents, audit events,
// and outbox events. Each module adds the builders of its own entities in a file of its own.
package fixture

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/idekube-project/idekube-platform/internal/config"
)

const (
	configFileName = "idekube-platform.yaml"
	keyFileName    = "keys"
	kekBytes       = 32
)

// ConfigBuilder builds a platform configuration document with the keys of the configuration file. Keys it leaves out
// take their schema defaults when loaded. The document is written as JSON, which the YAML loader reads.
type ConfigBuilder struct {
	doc map[string]any
}

func Config() *ConfigBuilder {
	return &ConfigBuilder{doc: map[string]any{}}
}

// ProcessConfig is a complete configuration for a platform process in a test: loopback listeners on ephemeral ports,
// the database at dsn, the file KeyProvider with keyFile, the local audit log in auditDir, and intervals short enough
// that background loops act within a test.
func ProcessConfig(dsn, keyFile, auditDir string) *ConfigBuilder {
	return Config().
		Set("server.listen", "127.0.0.1:0").
		Set("server.shutdownTimeout", "5s").
		Set("auth.trustedProxies", []any{"127.0.0.0/8", "::1/128"}).
		Set("controller.globalLease", map[string]any{"ttl": "3s", "renewInterval": "100ms"}).
		Set("db.dsn", dsn).
		Set("db.listener", map[string]any{"reconnectMinBackoff": "100ms", "reconnectMaxBackoff": "1s", "pingInterval": "1s"}).
		Set("db.outbox", map[string]any{"cleanupInterval": "200ms", "sampleInterval": "200ms"}).
		Set("db.idempotency.purgeInterval", "200ms").
		Set("observability.metrics.listen", "127.0.0.1:0").
		Set("observability.audit.localFile.dir", auditDir).
		Set("observability.audit.dispatcher.interval", "100ms").
		FileKeyProvider(keyFile)
}

// Set puts value at a dotted key such as db.session.statementTimeout, the key syntax of --set.
func (b *ConfigBuilder) Set(key string, value any) *ConfigBuilder {
	parent, leaf := b.parent(key)
	parent[leaf] = normalize(value)
	return b
}

// Append adds value to the list at a dotted key such as plugins or observability.audit.sinks.
func (b *ConfigBuilder) Append(key string, value any) *ConfigBuilder {
	parent, leaf := b.parent(key)
	list, _ := parent[leaf].([]any)
	parent[leaf] = append(list, normalize(value))
	return b
}

// FileKeyProvider adds the builtin file KeyProvider reading keyFile.
func (b *ConfigBuilder) FileKeyProvider(keyFile string) *ConfigBuilder {
	return b.Append("plugins", map[string]any{
		"name": "file", "extensionPoint": "crypto.keyprovider.v1", "mode": "builtin", "required": true,
		"config": map[string]any{"keyFile": keyFile},
	})
}

func (b *ConfigBuilder) parent(key string) (map[string]any, string) {
	segments := strings.Split(key, ".")
	node := b.doc
	for _, segment := range segments[:len(segments)-1] {
		child, ok := node[segment].(map[string]any)
		if !ok {
			child = map[string]any{}
			node[segment] = child
		}
		node = child
	}
	return node, segments[len(segments)-1]
}

// Document returns a copy of the document, for example as the config value of the idekube-platform Helm chart.
func (b *ConfigBuilder) Document() map[string]any {
	return normalize(b.doc).(map[string]any)
}

func (b *ConfigBuilder) Marshal() ([]byte, error) {
	return json.MarshalIndent(b.doc, "", "  ")
}

// WriteFile writes the document as dir/idekube-platform.yaml and returns its path.
func (b *ConfigBuilder) WriteFile(t testing.TB, dir string) string {
	t.Helper()
	data, err := b.Marshal()
	if err != nil {
		t.Fatalf("fixture: encode config: %v", err)
	}
	path := filepath.Join(dir, configFileName)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("fixture: write config: %v", err)
	}
	return path
}

// Load validates and decodes the document as idekube-platform does, without environment variables or flags.
func (b *ConfigBuilder) Load() (*config.PlatformConfig, error) {
	data, err := b.Marshal()
	if err != nil {
		return nil, fmt.Errorf("fixture: encode config: %w", err)
	}
	return config.Load(&config.Source{
		File:      configFileName,
		LookupEnv: func(string) (string, bool) { return "", false },
		ReadFile: func(path string) ([]byte, error) {
			if path != configFileName {
				return nil, &fs.PathError{Op: "open", Path: path, Err: fs.ErrNotExist}
			}
			return data, nil
		},
	})
}

// normalize deep-copies value into the JSON data model, so the document never aliases the caller's maps and slices.
func normalize(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		copied := make(map[string]any, len(typed))
		for key, item := range typed {
			copied[key] = normalize(item)
		}
		return copied
	case []any:
		copied := make([]any, len(typed))
		for i, item := range typed {
			copied[i] = normalize(item)
		}
		return copied
	case []string:
		copied := make([]any, len(typed))
		for i, item := range typed {
			copied[i] = item
		}
		return copied
	case map[string]string:
		copied := make(map[string]any, len(typed))
		for key, item := range typed {
			copied[key] = item
		}
		return copied
	}
	return value
}

// WriteKeyFile writes a key file of the file KeyProvider with one fresh KEK, readable by the owner only, and returns
// its path.
func WriteKeyFile(t testing.TB, dir string) string {
	t.Helper()
	key := make([]byte, kekBytes)
	if _, err := rand.Read(key); err != nil {
		t.Fatalf("fixture: generate a KEK: %v", err)
	}
	path := filepath.Join(dir, keyFileName)
	if err := os.WriteFile(path, []byte("1:"+base64.StdEncoding.EncodeToString(key)+"\n"), 0o400); err != nil {
		t.Fatalf("fixture: write the key file: %v", err)
	}
	return path
}
